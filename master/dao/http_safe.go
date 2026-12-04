package dao

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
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
