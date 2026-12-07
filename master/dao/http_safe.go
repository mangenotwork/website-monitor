package dao

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"website-monitor/master/constname"
)

const (
	// maxSafeBody 用户触发的请求最多读取 2MB，避免被超大响应拖垮内存。
	maxSafeBody = 2 << 20
	// safeRequestTimeout 用户触发的请求总超时。
	safeRequestTimeout = 15 * time.Second
	// safeMaxRedirects 最多跟随的跳转次数。
	safeMaxRedirects = 5
)

// 复用 Transport，避免每次请求新建连接池（旧证书采集代码每次 new Transport）。
// 两种客户端仅 TLS 校验策略不同：
//   - strict：请求器使用，校验证书；
//   - target：监测目标使用，允许过期/自签证书（否则这类站点根本无法添加，
//     证书到期告警也就永远不会触发），但仍然做 SSRF 校验与响应体限制。
var (
	safeStrictClient = newSafeClient(false)
	safeTargetClient = newSafeClient(true)
)

func newSafeClient(insecureTLS bool) *http.Client {
	return &http.Client{
		Timeout: safeRequestTimeout,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     30 * time.Second,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: insecureTLS},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= safeMaxRedirects {
				return fmt.Errorf("跳转次数超过 %d 次", safeMaxRedirects)
			}
			// 重定向后的地址同样要做 SSRF 校验，否则可以用 302 绕过首次检查
			if err := CheckURLAllowed(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

// SafeRequestResult 是一次安全请求的结果。
type SafeRequestResult struct {
	Code        int
	Ms          time.Duration
	Header      http.Header
	Cookies     []*http.Cookie
	Body        []byte
	RequestHead http.Header
	RemoteAddr  string
	FinalURL    string
}

// SafeGet 严格模式：校验 TLS 证书，供请求器这类“用户任意 URL”场景使用。
func SafeGet(rawURL string) (*SafeRequestResult, error) {
	return safeGetWith(safeStrictClient, rawURL)
}

// SafeGetTarget 监测目标模式：允许过期/自签证书，但仍然限制 SSRF、超时与响应体大小。
func SafeGetTarget(rawURL string) (*SafeRequestResult, error) {
	return safeGetWith(safeTargetClient, rawURL)
}

func safeGetWith(client *http.Client, rawURL string) (*SafeRequestResult, error) {
	if err := CheckURLAllowed(rawURL); err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("请求地址错误: %w", err)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor/"+constname.MasterVersion)

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSafeBody))
	if readErr != nil {
		return nil, fmt.Errorf("读取响应失败: %w", readErr)
	}

	out := &SafeRequestResult{
		Code:        resp.StatusCode,
		Ms:          time.Since(start),
		Header:      resp.Header,
		Cookies:     resp.Cookies(),
		Body:        body,
		RequestHead: req.Header,
		RemoteAddr:  "",
		FinalURL:    resp.Request.URL.String(),
	}
	if resp.Request != nil && resp.Request.URL != nil {
		out.RemoteAddr = resp.Request.URL.Host
	}
	return out, nil
}

// SafeRequestOptions 一次用户触发的任意方法请求参数。
// 接口测试需要 POST/PUT/PATCH 与请求体，SafeGet 只能覆盖 GET。
type SafeRequestOptions struct {
	Method      string            // 请求方法，空值按 GET
	URL         string            // 请求地址
	Header      map[string]string // 附加请求头
	Body        []byte            // 请求体
	ContentType string            // 未在 Header 设置 Content-Type 时使用
	Timeout     time.Duration     // 0 表示使用默认 15s
}

// SafeRequest 严格模式（校验 TLS 证书）执行任意方法的请求。
// 与 SafeGet 共用 Transport 与 SSRF/重定向/响应体限制，只是方法、请求体和超时可控。
func SafeRequest(opt *SafeRequestOptions) (*SafeRequestResult, error) {
	if opt == nil {
		return nil, fmt.Errorf("请求参数为空")
	}

	method := strings.ToUpper(strings.TrimSpace(opt.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
	default:
		return nil, fmt.Errorf("不支持的请求方法: %s", method)
	}

	if err := CheckURLAllowed(opt.URL); err != nil {
		return nil, err
	}

	var reader io.Reader
	if len(opt.Body) > 0 {
		reader = bytes.NewReader(opt.Body)
	}

	req, err := http.NewRequest(method, opt.URL, reader)
	if err != nil {
		return nil, fmt.Errorf("请求地址错误: %w", err)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor/"+constname.MasterVersion)
	for k, v := range opt.Header {
		if k = strings.TrimSpace(k); k != "" {
			req.Header.Set(k, v)
		}
	}
	if opt.ContentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", opt.ContentType)
	}

	// 复用连接池，只把超时换成调用方要求的值
	client := *safeStrictClient
	if opt.Timeout > 0 {
		client.Timeout = opt.Timeout
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSafeBody))
	if readErr != nil {
		return nil, fmt.Errorf("读取响应失败: %w", readErr)
	}

	out := &SafeRequestResult{
		Code:        resp.StatusCode,
		Ms:          time.Since(start),
		Header:      resp.Header,
		Cookies:     resp.Cookies(),
		Body:        body,
		RequestHead: req.Header,
	}
	if resp.Request != nil && resp.Request.URL != nil {
		out.FinalURL = resp.Request.URL.String()
		out.RemoteAddr = resp.Request.URL.Host
	}
	return out, nil
}

// SafeStatusCode 只关心状态码时的快捷方法（严格 TLS）。
func SafeStatusCode(rawURL string) (int, error) {
	res, err := SafeGet(rawURL)
	if err != nil {
		return 0, err
	}
	return res.Code, nil
}

// SafeTargetStatusCode 监测目标的状态码（允许坏证书）。
func SafeTargetStatusCode(rawURL string) (int, error) {
	res, err := SafeGetTarget(rawURL)
	if err != nil {
		return 0, err
	}
	return res.Code, nil
}
