// Package requester 实现请求器的 HTTP 执行逻辑。
// master 本机执行与 monitor 远程执行共用同一份代码，保证两端行为一致。
// SSRF/授权范围校验由 master 在创建任务前完成；本包只负责实际发请求。
package requester

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultTimeout = 15 * time.Second
	MaxTimeout     = 60 * time.Second
	MinTimeout     = time.Second
	MaxBodyBytes   = 2 << 20 // 响应最多读取 2MB
	MaxRequestBody = 1 << 20 // 请求体最多 1MB
	DefaultUA      = "WebsiteMonitor-Requester/0.0.6"
)

// Request 一次请求器任务的请求配置。
// 同时用于 master 本机执行、下发给 monitor 的任务，以及保存的请求。
type Request struct {
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Header       map[string]string `json:"header"`
	Query        map[string]string `json:"query"`
	BodyType     string            `json:"bodyType"` // none/json/form-data/x-www-form-urlencoded/xml/text
	BodyJSON     string            `json:"bodyJson"`
	BodyText     string            `json:"bodyText"`
	BodyXML      string            `json:"bodyXml"`
	BodyFormData map[string]string `json:"bodyFormData"`
	BodyXWWWForm map[string]string `json:"bodyXWWWForm"`
	UserAgent    string            `json:"userAgent"`
	TimeoutMs    int64             `json:"timeoutMs"`
	InsecureTLS  bool              `json:"insecureTLS"`
}

// Result 一次请求器的执行结果。Error 非空表示请求未拿到完整响应。
type Result struct {
	Code          int                 `json:"code"`
	Ms            int64               `json:"ms"`
	Header        map[string][]string `json:"header"`
	Cookies       []*http.Cookie      `json:"cookies"`
	Body          string              `json:"body"`
	BodyTruncated bool                `json:"bodyTruncated"`
	RequestHeader map[string][]string `json:"requestHeader"`
	RemoteAddr    string              `json:"remoteAddr"`
	FinalURL      string              `json:"finalUrl"`
	Error         string              `json:"error"`
}

// Execute 执行请求。validate 用于 master 本机执行时的 SSRF/重定向校验；
// monitor 远程执行传 nil（目标已在 master 创建任务时校验）。
func Execute(req *Request, validate func(string) error) *Result {
	result := &Result{
		Header:        map[string][]string{},
		Cookies:       []*http.Cookie{},
		RequestHeader: map[string][]string{},
	}
	if req == nil {
		result.Error = "请求配置为空"
		return result
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	if !validMethod(method) {
		result.Error = "不支持的请求方法: " + method
		return result
	}

	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		result.Error = "请求地址为空"
		return result
	}
	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		result.Error = "请求地址必须是合法的 http/https URL"
		return result
	}
	if validate != nil {
		if err := validate(rawURL); err != nil {
			result.Error = err.Error()
			return result
		}
	}

	q := u.Query()
	for k, v := range req.Query {
		if strings.TrimSpace(k) == "" {
			continue
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	finalURL := u.String()

	body, contentType, err := buildBody(req)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if len(body) > MaxRequestBody {
		result.Error = fmt.Sprintf("请求体超过 %d 字节", MaxRequestBody)
		return result
	}

	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	httpReq, err := http.NewRequest(method, finalURL, bodyReader)
	if err != nil {
		result.Error = "构造请求失败: " + err.Error()
		return result
	}
	for k, v := range req.Header {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		httpReq.Header.Set(k, v)
	}
	if contentType != "" && httpReq.Header.Get("Content-Type") == "" {
		httpReq.Header.Set("Content-Type", contentType)
	}
	if req.UserAgent != "" {
		httpReq.Header.Set("User-Agent", req.UserAgent)
	} else if httpReq.Header.Get("User-Agent") == "" {
		httpReq.Header.Set("User-Agent", DefaultUA)
	}

	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if timeout < MinTimeout {
		timeout = MinTimeout
	}
	if timeout > MaxTimeout {
		timeout = MaxTimeout
	}

	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: req.InsecureTLS},
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("跳转次数超过 5 次")
			}
			if next.URL.Scheme != "http" && next.URL.Scheme != "https" {
				return fmt.Errorf("跳转地址协议不支持")
			}
			if validate != nil {
				return validate(next.URL.String())
			}
			return nil
		},
	}

	start := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		result.Ms = time.Since(start).Milliseconds()
		result.Error = err.Error()
		return result
	}
	defer func() { _ = resp.Body.Close() }()
	defer client.CloseIdleConnections()
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}

	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	result.Code = resp.StatusCode
	result.Ms = time.Since(start).Milliseconds()
	result.Header = map[string][]string(resp.Header)
	result.Cookies = resp.Cookies()
	result.Body = string(bodyBytes)
	result.BodyTruncated = len(bodyBytes) >= MaxBodyBytes
	result.RequestHeader = map[string][]string(httpReq.Header)
	result.FinalURL = resp.Request.URL.String()
	result.RemoteAddr = resp.Request.URL.Host
	if readErr != nil {
		result.Error = "读取响应失败: " + readErr.Error()
	}
	return result
}

func validMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

// buildBody 按 BodyType 构造请求体与默认 Content-Type。
func buildBody(req *Request) ([]byte, string, error) {
	bodyType := NormalizeBodyType(req.BodyType)
	switch bodyType {
	case "", "none":
		return nil, "", nil
	case "json":
		return []byte(req.BodyJSON), "application/json", nil
	case "text":
		return []byte(req.BodyText), "text/plain; charset=utf-8", nil
	case "xml":
		xml := req.BodyXML
		if xml == "" {
			xml = req.BodyText
		}
		return []byte(xml), "application/xml; charset=utf-8", nil
	case "x-www-form-urlencoded":
		values := url.Values{}
		for k, v := range req.BodyXWWWForm {
			if strings.TrimSpace(k) == "" {
				continue
			}
			values.Set(k, v)
		}
		return []byte(values.Encode()), "application/x-www-form-urlencoded", nil
	case "form-data":
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		for k, v := range req.BodyFormData {
			if strings.TrimSpace(k) == "" {
				continue
			}
			if err := writer.WriteField(k, v); err != nil {
				_ = writer.Close()
				return nil, "", fmt.Errorf("构造 form-data 失败: %w", err)
			}
		}
		if err := writer.Close(); err != nil {
			return nil, "", fmt.Errorf("构造 form-data 失败: %w", err)
		}
		return buf.Bytes(), writer.FormDataContentType(), nil
	default:
		return nil, "", fmt.Errorf("未知的请求体类型: %s", req.BodyType)
	}
}

// NormalizeBodyType 兼容旧前端字段写法。
func NormalizeBodyType(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "none":
		return "none"
	case "json":
		return "json"
	case "form-data", "from-data", "formdata":
		return "form-data"
	case "x-www-form-urlencoded", "x-www-from-urlencoded", "xwww":
		return "x-www-form-urlencoded"
	case "xml":
		return "xml"
	case "text", "plain", "text/plain":
		return "text"
	default:
		return strings.ToLower(strings.TrimSpace(v))
	}
}
