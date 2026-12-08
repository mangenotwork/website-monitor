// Package iploc 提供统一的 IP 属地解析：默认使用内置离线库，可切换到
// 阿里云/腾讯云/百度云等 HTTP 接口，或完全自定义 HTTP 接口。
//
// 设计要点：
//   - 默认离线：内置 ipgeo 离线库（数据更新至 2026-12），不联网、无配额、毫秒级；
//   - 可切换 HTTP：URL/请求头/参数/提取路径全部可配置，页面可“测试”后保存；
//   - 统一入口：项目里所有“IP → 属地”的地方都走 Resolve，避免各功能各写一套；
//   - 失败兜底：HTTP 接口失败时回退离线库，并在结果里标注原因，页面不空白。
package iploc

import (
	"fmt"
	"net"
	"strings"
)

// 内置库数据版本：生成 ipgeo.ipdb 时的 bundle 版本。
// 更新离线库时同步修改这里与 README，页面会展示给用户。
const (
	OfflineDataVersion = "2026.12"
	OfflineDataNote    = "内置 IP 库更新至 2026 年 12 月；建议每半年到一年重新生成一次；" +
		"如需更高精度可在「IP 属地设置」里改用阿里云/腾讯云/百度云或自建 HTTP 接口。"
)

// Provider 取值。
const (
	ProviderOffline = "offline"
	ProviderAliyun  = "aliyun"
	ProviderTencent = "tencent"
	ProviderBaidu   = "baidu"
	ProviderCustom  = "custom"
)

// Config IP 属地解析配置。密钥字段在落库前由 dao 加密，iploc 只处理明文。
type Config struct {
	Provider string `json:"provider"` // offline / aliyun / tencent / baidu / custom

	// HTTP 接口：URL 模板支持 {ip} 与 {key} 占位符。
	URLTemplate  string            `json:"urlTemplate"`
	Method       string            `json:"method"`   // GET / POST
	KeyField     string            `json:"keyField"` // 密钥占位符名，默认 key
	Key          string            `json:"key"`      // 厂商 appcode / key / ak
	Headers      map[string]string `json:"header"`   // 自定义请求头，支持占位符
	Query        map[string]string `json:"query"`    // 额外查询参数，支持占位符
	BodyTemplate string            `json:"bodyTemplate"`
	ContentType  string            `json:"contentType"`

	// JSON 提取路径。AddressPath 优先；否则由 Country/Province/City/ISP 拼接。
	AddressPath  string `json:"addressPath"`
	CountryPath  string `json:"countryPath"`
	ProvincePath string `json:"provincePath"`
	CityPath     string `json:"cityPath"`
	ISPPath      string `json:"ispPath"`

	TimeoutMs int64 `json:"timeoutMs"`
}

// DefaultConfig 默认使用内置离线库。
func DefaultConfig() *Config {
	return &Config{
		Provider:  ProviderOffline,
		Method:    "GET",
		KeyField:  "key",
		Headers:   map[string]string{},
		Query:     map[string]string{},
		TimeoutMs: 5000,
	}
}

// Preset 厂商预设：只填模板与提取路径，密钥仍需用户自己填。
// 各厂商接口字段可能随版本调整，页面提供“测试”按钮，返回原始响应便于核对。
func Preset(provider string) *Config {
	cfg := DefaultConfig()
	cfg.Provider = provider
	switch provider {
	case ProviderAliyun:
		cfg.KeyField = "appcode"
		cfg.URLTemplate = "https://ipcity.market.aliyun.com/ip/city?appcode={appcode}&ip={ip}"
		cfg.AddressPath = "data.province"
		cfg.CountryPath = "data.country"
		cfg.ProvincePath = "data.province"
		cfg.CityPath = "data.city"
		cfg.ISPPath = "data.isp"
	case ProviderTencent:
		cfg.KeyField = "key"
		cfg.URLTemplate = "https://apis.map.qq.com/ws/location/v1/ip?ip={ip}&key={key}"
		cfg.CountryPath = "result.ad_info.nation"
		cfg.ProvincePath = "result.ad_info.province"
		cfg.CityPath = "result.ad_info.city"
	case ProviderBaidu:
		cfg.KeyField = "ak"
		cfg.URLTemplate = "https://api.map.baidu.com/location/ip?ip={ip}&ak={ak}&coordsys=bd09"
		cfg.AddressPath = "content.address"
		cfg.CountryPath = "content.address_detail.country"
		cfg.ProvincePath = "content.address_detail.province"
		cfg.CityPath = "content.address_detail.city"
	case ProviderCustom:
		cfg.URLTemplate = "https://your-api.example.com/ip?ip={ip}&key={key}"
		cfg.AddressPath = "data.address"
	default:
		cfg.Provider = ProviderOffline
	}
	return cfg
}

// Validate 校验配置；返回的 *Config 是补齐默认值后的副本。
func Validate(in *Config) (*Config, error) {
	out := DefaultConfig()
	if in != nil {
		*out = *in
	}
	out.Provider = strings.ToLower(strings.TrimSpace(out.Provider))
	switch out.Provider {
	case ProviderOffline:
		out.URLTemplate = ""
		return out, nil
	case ProviderAliyun, ProviderTencent, ProviderBaidu, ProviderCustom:
	default:
		return nil, fmt.Errorf("未知的 IP 属地来源: %s", out.Provider)
	}

	out.URLTemplate = strings.TrimSpace(out.URLTemplate)
	if out.URLTemplate == "" {
		return nil, fmt.Errorf("请填写接口地址模板")
	}
	if !strings.Contains(out.URLTemplate, "{ip}") {
		return nil, fmt.Errorf("接口地址模板必须包含 {ip} 占位符")
	}
	if !strings.HasPrefix(out.URLTemplate, "http://") && !strings.HasPrefix(out.URLTemplate, "https://") {
		return nil, fmt.Errorf("接口地址必须以 http:// 或 https:// 开头")
	}

	out.Method = strings.ToUpper(strings.TrimSpace(out.Method))
	if out.Method == "" {
		out.Method = "GET"
	}
	if out.Method != "GET" && out.Method != "POST" {
		return nil, fmt.Errorf("只支持 GET / POST")
	}

	out.KeyField = strings.TrimSpace(out.KeyField)
	if out.KeyField == "" {
		out.KeyField = "key"
	}
	if !isTemplateName(out.KeyField) {
		return nil, fmt.Errorf("密钥占位符不合法: %s", out.KeyField)
	}
	out.Key = strings.TrimSpace(out.Key)

	out.Headers = cleanMap(out.Headers)
	out.Query = cleanMap(out.Query)
	out.AddressPath = strings.TrimSpace(out.AddressPath)
	out.CountryPath = strings.TrimSpace(out.CountryPath)
	out.ProvincePath = strings.TrimSpace(out.ProvincePath)
	out.CityPath = strings.TrimSpace(out.CityPath)
	out.ISPPath = strings.TrimSpace(out.ISPPath)
	if out.AddressPath == "" && out.ProvincePath == "" && out.CityPath == "" &&
		out.CountryPath == "" && out.ISPPath == "" {
		return nil, fmt.Errorf("请至少填写一个提取路径（完整地址或省/市/运营商）")
	}

	out.TimeoutMs = clampTimeout(out.TimeoutMs)
	out.BodyTemplate = strings.TrimSpace(out.BodyTemplate)
	out.ContentType = strings.TrimSpace(out.ContentType)
	if out.ContentType == "" {
		out.ContentType = "application/json"
	}
	return out, nil
}

func isTemplateName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

func cleanMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func clampTimeout(ms int64) int64 {
	switch {
	case ms <= 0:
		return 5000
	case ms < 1000:
		return 1000
	case ms > 15000:
		return 15000
	default:
		return ms
	}
}

// MaskedKey 返回给页面的密钥掩码；空密钥返回空串。
func (c *Config) MaskedKey() string {
	if c == nil || c.Key == "" {
		return ""
	}
	if len(c.Key) <= 4 {
		return "****"
	}
	return c.Key[:2] + "****" + c.Key[len(c.Key)-2:]
}

// ToPublic 返回可下发给前端的配置（密钥掩码）。
func (c *Config) ToPublic() *Config {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Key = c.MaskedKey()
	return &cp
}

// ProviderLabel 展示名。
func ProviderLabel(p string) string {
	switch p {
	case ProviderAliyun:
		return "阿里云 IP 属地"
	case ProviderTencent:
		return "腾讯云 IP 属地"
	case ProviderBaidu:
		return "百度云 IP 属地"
	case ProviderCustom:
		return "自定义 HTTP 接口"
	default:
		return "内置离线库"
	}
}

// Result 统一的 IP 属地结果。
type Result struct {
	IP         string   `json:"ip"`
	Address    string   `json:"address"`
	Country    string   `json:"country"`
	Province   string   `json:"province"`
	City       string   `json:"city"`
	ISP        string   `json:"isp"`
	Level      string   `json:"level"`      // country / province / city / unknown
	Confidence int      `json:"confidence"` // 0-100
	Source     string   `json:"source"`     // offline / aliyun / tencent / baidu / custom / offline-fallback
	Provider   string   `json:"provider"`   // 当前配置的来源
	Version    string   `json:"version"`    // 离线库版本；HTTP 接口为空
	Ms         int64    `json:"ms"`
	Flags      []string `json:"flags"`
	Message    string   `json:"message"` // 失败/回退原因
	CacheHit   bool     `json:"cacheHit"`
}

// IPInfo 兼容旧接口：只暴露 IP 与属地文本。
type IPInfo struct {
	IP      string
	Address string
}

// Text 返回属地文本；结果为空时给出原因，避免页面只显示空白。
func (r *Result) Text() string {
	if r == nil {
		return ""
	}
	if r.Address != "" {
		return r.Address
	}
	return r.Message
}

// normalizeIP 把输入整理成可查询的 IP（去掉端口、IPv6 方括号）。
// 非 IP 输入（域名）也允许，交由上层解析。
func normalizeIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "[") && strings.Contains(s, "]") {
		if host, _, err := net.SplitHostPort(s); err == nil {
			return strings.Trim(host, "[]")
		}
		return strings.Trim(s, "[]")
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		return strings.Trim(host, "[]")
	}
	return s
}
