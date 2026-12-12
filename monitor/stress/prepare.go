package stress

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"website-monitor/monitor/stressmodel"
)

const (
	defaultTimeout = 10 * time.Second
	maxTimeout     = 60 * time.Second
	// stressBodyReadLimit 压测只读取这么长的响应体，避免大响应拖慢客户端；
	// 压测关心的是状态码与耗时，不需要完整 body。
	stressBodyReadLimit = 64 << 10
	// maxStressBody 请求体上限，防止一次压测把大 body 复制到每个并发请求。
	maxStressBody = 1 << 20
)

// Version 压测 UA 里使用的版本号；master 启动时写入 MasterVersion，探针写入自身版本。
var Version = "dev"

// ValidateURL 目标地址校验（SSRF）。由 master 注入 dao.CheckURLAllowed；
// 探针侧由 master 在创建任务前校验，这里允许为 nil。
var ValidateURL func(string) error

func validateTarget(rawURL string) error {
	if ValidateURL == nil {
		return nil
	}
	return ValidateURL(rawURL)
}

func defaultUA() string { return "WebsiteMonitor-Stress/" + Version }

// prepared 校验并预构造一次压测的请求模板与 HTTP 客户端。
// 校验只在启动时执行一次，不会在每次请求前重复 DNS/SSRF 检查——
// 否则压测测到的是本机 DNS 解析能力，而不是目标服务。
type prepared struct {
	method string
	url    string
	header http.Header
	host   string
	body   []byte
	client *http.Client
}

// prepare 校验配置并构造客户端/请求模板。
func prepare(cfg *stressmodel.Config) (*prepared, error) {
	if cfg == nil {
		return nil, fmt.Errorf("压力测试配置为空")
	}

	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
	default:
		return nil, fmt.Errorf("不支持的请求方法: %s", method)
	}

	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, fmt.Errorf("请求地址为空")
	}
	// 启动时做一次完整的 SSRF/TLS 前置校验（master 注入校验函数；探针侧由 master 预先校验）
	if err := validateTarget(rawURL); err != nil {
		return nil, err
	}

	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("仅支持 http/https 地址")
	}
	if u.Fragment != "" {
		return nil, fmt.Errorf("请求地址不要带 Fragment")
	}
	q := u.Query()
	for k, v := range cfg.Query {
		if strings.TrimSpace(k) == "" {
			continue
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	fullURL := u.String()

	header := make(http.Header)
	host := ""
	for k, v := range cfg.Header {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if strings.EqualFold(k, "Host") {
			// Host 要写在 req.Host 上，放进 Header 不会生效
			host = v
			continue
		}
		header.Set(k, v)
	}

	body, contentType, err := buildBody(cfg)
	if err != nil {
		return nil, err
	}
	if len(body) > maxStressBody {
		return nil, fmt.Errorf("请求体超过 %d 字节", maxStressBody)
	}
	if contentType != "" && header.Get("Content-Type") == "" {
		header.Set("Content-Type", contentType)
	}
	if header.Get("User-Agent") == "" {
		header.Set("User-Agent", defaultUA())
	}

	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}

	concurrency := cfg.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 200 {
		concurrency = 200
	}

	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        concurrency * 2,
		MaxIdleConnsPerHost: concurrency * 2,
		IdleConnTimeout:     30 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: cfg.InsecureTLS},
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// 压测不跟随跳转：3xx 计入状态码分布。
		// 跟随跳转会让每次请求变成多条目标请求，也会绕过启动时的 SSRF 校验。
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &prepared{
		method: method,
		url:    fullURL,
		header: header,
		host:   host,
		body:   body,
		client: client,
	}, nil
}

// newRequest 构造一次请求；body 每次新建 Reader，可安全并发重复使用。
func (p *prepared) newRequest(ctx context.Context) (*http.Request, error) {
	// 注意：不能用 var reader *bytes.Reader 后直接传，typed nil 会变成非 nil 接口，
	// net/http 在判断 body 时会调用 Len 并 panic。
	var bodyReader io.Reader
	if len(p.body) > 0 {
		bodyReader = bytes.NewReader(p.body)
	}
	req, err := http.NewRequestWithContext(ctx, p.method, p.url, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header = p.header.Clone()
	if p.host != "" {
		req.Host = p.host
	}
	return req, nil
}

// close 释放连接池。
func (p *prepared) close() {
	if p.client != nil {
		p.client.CloseIdleConnections()
	}
	if tr, ok := p.client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

// buildBody 按 BodyType 构造请求体与 Content-Type。
func buildBody(cfg *stressmodel.Config) ([]byte, string, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.BodyType)) {
	case "", "none":
		return nil, "", nil
	case "json":
		if cfg.BodyJSON == "" {
			return nil, "application/json", nil
		}
		return []byte(cfg.BodyJSON), "application/json", nil
	case "text":
		return []byte(cfg.BodyText), "text/plain; charset=utf-8", nil
	case "xml":
		return []byte(cfg.BodyText), "application/xml; charset=utf-8", nil
	case "x-www-form-urlencoded":
		values := url.Values{}
		for k, v := range cfg.BodyForm {
			if strings.TrimSpace(k) == "" {
				continue
			}
			values.Set(k, v)
		}
		return []byte(values.Encode()), "application/x-www-form-urlencoded", nil
	default:
		return nil, "", fmt.Errorf("不支持的请求体类型: %s", cfg.BodyType)
	}
}

// statusMatches 判断状态码是否符合期望。
// 默认 2xx；支持 200、2xx、200,201,204。
func statusMatches(expect string, code int) bool {
	expect = strings.TrimSpace(expect)
	if expect == "" {
		expect = "2xx"
	}
	for _, token := range strings.Split(expect, ",") {
		token = strings.ToLower(strings.TrimSpace(token))
		if token == "" {
			continue
		}
		if len(token) == 3 && strings.HasSuffix(token, "xx") {
			d, err := strconv.Atoi(token[:1])
			if err == nil && code >= d*100 && code <= d*100+99 {
				return true
			}
			continue
		}
		n, err := strconv.Atoi(token)
		if err == nil && code == n {
			return true
		}
	}
	return false
}
