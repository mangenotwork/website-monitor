package iploc

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxHTTPBody     = 1 << 20
	httpMaxRedirect = 3
)

// URLValidator 由 dao 注入，复用项目既有的 SSRF 策略；iploc 不直接依赖 dao，避免循环引用。
var URLValidator = func(raw string) error { return nil }

// httpClient 复用连接，关闭跳转（接口地址由配置决定，跳转只会带来不确定性）。
var httpClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= httpMaxRedirect {
			return fmt.Errorf("跳转次数超过 %d 次", httpMaxRedirect)
		}
		return URLValidator(req.URL.String())
	},
}

// resolveHTTP 调用用户配置的 HTTP 接口。
func resolveHTTP(cfg *Config, rawIP string) *Result {
	out := &Result{IP: rawIP, Provider: cfg.Provider, Source: cfg.Provider, Version: ""}
	start := time.Now()

	ip := normalizeIP(rawIP)
	body, contentType, err := fetchHTTP(cfg, ip)
	out.Ms = time.Since(start).Milliseconds()
	if err != nil {
		out.Level = "unknown"
		out.Message = err.Error()
		return out
	}

	fields, err := extractFields(body, contentType, cfg)
	if err != nil {
		out.Level = "unknown"
		out.Message = err.Error()
		return out
	}

	out.Address = fields.address
	out.Country = fields.country
	out.Province = fields.province
	out.City = fields.city
	out.ISP = fields.isp
	if out.Address == "" {
		composeAddress(out)
		out.Address = composeAddress(out)
	}
	if out.Address == "" {
		out.Message = "接口返回成功但没有提取到属地，请检查提取路径"
		out.Level = "unknown"
		return out
	}
	out.Level = "province"
	if out.City != "" {
		out.Level = "city"
	}
	// HTTP 接口的地址来自厂商库，质量取决于厂商，这里统一给 80 分参考
	out.Confidence = 80
	return out
}

// fetchHTTP 按配置构造请求并读取响应体。
func fetchHTTP(cfg *Config, ip string) ([]byte, string, error) {
	rawURL := renderTemplate(cfg.URLTemplate, cfg, ip)
	if err := URLValidator(rawURL); err != nil {
		return nil, "", err
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("接口地址非法: %w", err)
	}
	q := u.Query()
	for k, v := range cfg.Query {
		if k = strings.TrimSpace(k); k == "" {
			continue
		}
		q.Set(k, renderTemplate(v, cfg, ip))
	}
	u.RawQuery = q.Encode()

	var bodyReader io.Reader
	if cfg.Method == http.MethodPost && cfg.BodyTemplate != "" {
		bodyReader = bytes.NewReader([]byte(renderTemplate(cfg.BodyTemplate, cfg, ip)))
	}
	req, err := http.NewRequestWithContext(context.Background(), cfg.Method, u.String(), bodyReader)
	if err != nil {
		return nil, "", fmt.Errorf("构造请求失败: %w", err)
	}
	for k, v := range cfg.Headers {
		if k = strings.TrimSpace(k); k == "" {
			continue
		}
		req.Header.Set(k, renderTemplate(v, cfg, ip))
	}
	if bodyReader != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", cfg.ContentType)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor-IPLoc/0.0.6")

	client := *httpClient
	client.Timeout = time.Duration(cfg.TimeoutMs) * time.Millisecond
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("请求 ip 属地接口失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBody))
	if readErr != nil {
		return nil, "", fmt.Errorf("读取接口响应失败: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("接口返回 HTTP %d: %s", resp.StatusCode, truncate(string(data), 120))
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// renderTemplate 替换 {ip} 与密钥占位符 {keyField}。
func renderTemplate(tpl string, cfg *Config, ip string) string {
	r := strings.NewReplacer(
		"{ip}", url.QueryEscape(ip),
		"{"+cfg.KeyField+"}", url.QueryEscape(cfg.Key),
		"{key}", url.QueryEscape(cfg.Key),
	)
	return r.Replace(tpl)
}

// extracted 提取结果。
type extracted struct {
	address  string
	country  string
	province string
	city     string
	isp      string
}

// extractFields 从响应中按路径提取字段。
// 没有任何路径且响应不是 JSON 时，按纯文本处理（方便自建接口直接返回一行地址）。
func extractFields(body []byte, contentType string, cfg *Config) (*extracted, error) {
	out := &extracted{}
	text := strings.TrimSpace(string(body))
	isJSON := strings.Contains(strings.ToLower(contentType), "json") ||
		strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[")

	if !isJSON {
		if text == "" {
			return out, fmt.Errorf("接口返回空响应")
		}
		out.address = truncate(text, 200)
		return out, nil
	}

	var root any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&root); err != nil {
		return out, fmt.Errorf("接口返回不是合法 JSON: %w", err)
	}

	get := func(path string) string {
		path = strings.TrimSpace(path)
		if path == "" {
			return ""
		}
		val, ok := jsonPath(root, path)
		if !ok {
			return ""
		}
		return jsonText(val)
	}

	out.address = get(cfg.AddressPath)
	out.country = get(cfg.CountryPath)
	out.province = get(cfg.ProvincePath)
	out.city = get(cfg.CityPath)
	out.isp = get(cfg.ISPPath)

	// 常见厂商返回 code/message 形式错误；提取不到内容时把原始响应截一段带出来便于排查
	if out.address == "" && out.province == "" && out.city == "" && out.country == "" && out.isp == "" {
		return out, fmt.Errorf("没有提取到属地字段，响应片段: %s", truncate(text, 160))
	}
	return out, nil
}

// jsonPath 支持 a.b.c 与数组下标 a[0].b。
func jsonPath(root any, path string) (any, bool) {
	path = strings.TrimPrefix(strings.TrimSpace(path), "$")
	path = strings.TrimPrefix(path, ".")
	if path == "" {
		return root, true
	}

	cur := root
	for len(path) > 0 {
		switch path[0] {
		case '.':
			path = path[1:]
		case '[':
			end := strings.IndexByte(path, ']')
			if end < 0 {
				return nil, false
			}
			idxStr := strings.Trim(path[1:end], "'\" ")
			path = path[end+1:]
			list, ok := cur.([]any)
			if !ok {
				// 兼容对象里的数字键
				if m, okMap := cur.(map[string]any); okMap {
					cur, ok = m[idxStr]
					if !ok {
						return nil, false
					}
					continue
				}
				return nil, false
			}
			idx := 0
			for _, ch := range idxStr {
				if ch < '0' || ch > '9' {
					return nil, false
				}
				idx = idx*10 + int(ch-'0')
			}
			if idx < 0 || idx >= len(list) {
				return nil, false
			}
			cur = list[idx]
			continue
		}

		end := strings.IndexAny(path, ".[")
		var key string
		if end < 0 {
			key, path = path, ""
		} else {
			key, path = path[:end], path[end:]
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func jsonText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprintf("%v", t)
		}
		s := string(b)
		if len(s) > 200 {
			s = s[:200]
		}
		return s
	}
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
