// Package wwwscan WWW 服务扫描：在目标主机的常见 Web 端口上做 HTTP/HTTPS 探测，
// 识别站点是否提供 Web 服务，并采集服务指纹（状态码、Server、框架、标题、TLS 等）。
//
// 与端口扫描的区别：端口扫描只回答「端口开没开」，这里回答「这个端口上是不是 Web 服务、
// 是什么服务、证书是否正常」。master 本机与探针共用同一份实现。
package wwwscan

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gt "github.com/mangenotwork/gathertool"

	"website-monitor/monitor/portscan"
)

// 参数默认值与上限。
const (
	DefaultTimeoutMs   = 3000
	MinTimeoutMs       = 500
	MaxTimeoutMs       = 15000
	DefaultConcurrency = 16
	MaxConcurrency     = 64
	MaxPorts           = 200
	DefaultBodyLimit   = 256 << 10 // 读取正文上限，只为取 title 与服务特征
	DefaultPath        = "/"
)

// DefaultPorts 常见 Web 端口（HTTP + HTTPS + 常见控制台端口）。
var DefaultPorts = []int{80, 443, 8080, 8443, 8000, 8888, 3000, 9000}

// Config 一次 WWW 服务扫描的配置。
type Config struct {
	Host           string `json:"host"`
	Ports          []int  `json:"ports"`
	Path           string `json:"path"` // 请求路径，默认 /
	TimeoutMs      int64  `json:"timeoutMs"`
	Concurrency    int    `json:"concurrency"`
	InsecureTLS    bool   `json:"insecureTLS"`    // 保留字段：内部始终跳过证书校验以便读出指纹
	FollowRedirect bool   `json:"followRedirect"` // 跟随 3xx（默认不跟随，保留跳转地址）
}

// Service 一个 Web 服务的指纹。Node 只在多探针汇总时填充。
type Service struct {
	Port        int    `json:"port"`
	Scheme      string `json:"scheme"` // http / https
	URL         string `json:"url"`
	Code        int    `json:"code"`
	Ms          int64  `json:"ms"`
	Title       string `json:"title,omitempty"`
	Server      string `json:"server,omitempty"`
	PoweredBy   string `json:"poweredBy,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Size        int64  `json:"size"`
	Redirect    string `json:"redirect,omitempty"`
	TLSVersion  string `json:"tlsVersion,omitempty"`
	CertCN      string `json:"certCn,omitempty"`
	CertDays    int    `json:"certDays,omitempty"`
	Error       string `json:"error,omitempty"`
	Closed      bool   `json:"closed,omitempty"` // TCP 端口不通
	Node        string `json:"node,omitempty"`
}

// Result 一次 WWW 服务扫描的完整结果。
type Result struct {
	Host       string     `json:"host"`
	ResolvedIP string     `json:"resolvedIp"`
	Services   []*Service `json:"services"`
	Open       int        `json:"open"`   // 提供 Web 服务的端口数
	Closed     int        `json:"closed"` // 端口不通
	ErrorCount int        `json:"errorCount"`
	Probes     int        `json:"probes"`
	StartedAt  int64      `json:"startedAt"`
	DurationMs int64      `json:"durationMs"`
	Error      string     `json:"error,omitempty"`
	Note       string     `json:"note,omitempty"`
	Warning    string     `json:"warning,omitempty"`
}

// ParsePorts 复用端口扫描的端口解析（支持 80,443,8000-8100）。
func ParsePorts(spec string) ([]int, error) {
	return portscan.ParsePorts(spec)
}

// NormalizeHost 接受域名、IP、host:port 或完整 URL，统一成不带 scheme/路径的 host。
func NormalizeHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("目标 host 不能为空")
	}
	if len(raw) > 255 {
		return "", fmt.Errorf("目标过长")
	}

	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("目标地址非法")
		}
		raw = u.Host
	} else if strings.Contains(raw, "://") {
		// 只支持 http/https；ftp://、file:// 这类目标不是 Web 服务扫描对象
		return "", fmt.Errorf("只支持 http/https 地址或域名/IP")
	}

	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("目标 host 不能为空")
	}
	if strings.ContainsAny(raw, " \t") {
		return "", fmt.Errorf("目标不能包含空格")
	}
	return raw, nil
}

// preferHTTPS 端口是否优先按 HTTPS 探测。
func preferHTTPS(port int) bool {
	switch port {
	case 443, 8443, 9443, 4443:
		return true
	}
	return false
}

// EstimateWorstMs 估算最坏耗时（毫秒），用于任务 TTL 与界面提示。
func EstimateWorstMs(cfg *Config) int64 {
	if cfg == nil {
		return 0
	}
	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	conc := cfg.Concurrency
	if conc <= 0 {
		conc = DefaultConcurrency
	}
	ports := len(cfg.Ports)
	if ports <= 0 {
		ports = len(DefaultPorts)
	}
	// 每个端口最多两轮（先猜协议，失败换另一种）
	return int64(ports) / int64(conc) * 2 * timeout
}

// scanWarning 端口多时给出耗时提示（不拒绝）。
func scanWarning(cfg *Config) string {
	if len(cfg.Ports) <= 16 {
		return ""
	}
	est := EstimateWorstMs(cfg)
	if est < 10000 {
		return ""
	}
	return fmt.Sprintf("端口较多（%d 个），预计最坏耗时约 %d 秒；可提高并发或缩短单端口超时",
		len(cfg.Ports), est/1000)
}

// probeFn 探测单个端口，抽成变量便于测试注入。
var probeFn = probeService

// Scan 执行一次 WWW 服务扫描。
func Scan(cfg *Config) *Result {
	res := &Result{StartedAt: time.Now().UnixMilli()}
	if cfg == nil {
		res.Error = "扫描配置为空"
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}

	host, err := NormalizeHost(cfg.Host)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}
	res.Host = host

	ips, err := net.LookupHost(host)
	if err != nil || len(ips) == 0 {
		res.Error = "域名解析失败: " + host
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}
	ip := net.ParseIP(ips[0])
	if ip == nil {
		res.Error = "域名解析结果非法: " + host
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}
	res.ResolvedIP = ip.String()

	ports := cfg.Ports
	if len(ports) == 0 {
		ports = append([]int(nil), DefaultPorts...)
	}
	if len(ports) > MaxPorts {
		ports = ports[:MaxPorts]
	}

	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	if concurrency > MaxConcurrency {
		concurrency = MaxConcurrency
	}

	path := strings.TrimSpace(cfg.Path)
	if path == "" {
		path = DefaultPath
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	res.Warning = scanWarning(cfg)
	res.Note = "只在目标主机的指定端口上探测；不通的端口标记为 closed"

	services := make([]*Service, len(ports))
	var totalProbes int64

	var wg sync.WaitGroup
	slots := make(chan struct{}, concurrency)
	for i, p := range ports {
		wg.Add(1)
		slots <- struct{}{}
		go func(idx, port int) {
			defer wg.Done()
			defer func() { <-slots }()
			services[idx] = probeFn(port, ip, path, time.Duration(timeout)*time.Millisecond, cfg)
			atomic.AddInt64(&totalProbes, 1)
		}(i, p)
	}
	wg.Wait()

	sort.SliceStable(services, func(i, j int) bool { return services[i].Port < services[j].Port })

	res.Services = services
	res.Probes = int(atomic.LoadInt64(&totalProbes))
	for _, s := range services {
		switch {
		case s.Closed:
			res.Closed++
		case s.Error != "":
			res.ErrorCount++
		default:
			res.Open++
		}
	}
	res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
	return res
}

// probeService 探测一个端口：先 TCP 连通性，再按端口猜测协议做 HTTP 请求。
func probeService(port int, ip net.IP, path string, timeout time.Duration, cfg *Config) *Service {
	svc := &Service{Port: port}

	// 1. 先判断端口是否开放，避免对每个端口都等 HTTP 超时
	addr := net.JoinHostPort(ip.String(), fmt.Sprint(port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		svc.Closed = true
		return svc
	}
	_ = conn.Close()

	// 2. 按端口猜协议，失败换另一种（很多站点 8080 上跑的是 https，443 上也有 http）
	first, second := "http", "https"
	if preferHTTPS(port) {
		first, second = "https", "http"
	}

	if out := fetchService(ip, port, path, first, timeout, cfg); out != nil {
		return out
	}
	if out := fetchService(ip, port, path, second, timeout, cfg); out != nil {
		return out
	}

	// 端口开着但两种协议都没拿到响应：仍算「有服务」，但指纹缺失
	svc.Error = "端口开放但未识别到 HTTP/HTTPS 服务"
	return svc
}

// fetchService 用指定协议请求一次，成功返回指纹；失败返回 nil。
func fetchService(ip net.IP, port int, path, scheme string, timeout time.Duration, cfg *Config) *Service {
	rawURL := fmt.Sprintf("%s://%s%s", scheme, net.JoinHostPort(ip.String(), fmt.Sprint(port)), path)

	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: timeout}).DialContext,
		TLSHandshakeTimeout: timeout,
		DisableKeepAlives:   true,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // 自签证书也要能读出指纹；证书信息单独记录
		},
	}
	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if cfg != nil && cfg.FollowRedirect && len(via) < 5 {
				return nil
			}
			return http.ErrUseLastResponse
		},
	}

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "WebsiteMonitor-WWWScan/1.0")
	req.Header.Set("Accept", "*/*")
	// 用 IP 直连，但 Host 头带原始域名，避免虚拟主机把请求打到默认站点
	if host := hostForRequest(cfg); host != "" {
		req.Host = host
	}

	start := time.Now()
	resp, err := client.Do(req)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()

	svc := &Service{
		Port:        port,
		Scheme:      scheme,
		URL:         rawURL,
		Code:        resp.StatusCode,
		Ms:          ms,
		Server:      strings.TrimSpace(resp.Header.Get("Server")),
		PoweredBy:   strings.TrimSpace(resp.Header.Get("X-Powered-By")),
		ContentType: strings.TrimSpace(resp.Header.Get("Content-Type")),
	}
	if loc := resp.Header.Get("Location"); loc != "" {
		svc.Redirect = loc
	}

	body, _ := io.ReadAll(io.LimitReader(resp.Body, DefaultBodyLimit))
	svc.Size = int64(len(body))

	if resp.TLS != nil {
		svc.TLSVersion = tlsVersionName(resp.TLS.Version)
		if len(resp.TLS.PeerCertificates) > 0 {
			leaf := resp.TLS.PeerCertificates[0]
			svc.CertCN = leaf.Subject.CommonName
			svc.CertDays = int(time.Until(leaf.NotAfter).Hours() / 24)
		}
	}

	// 只从 HTML 里取标题
	if ct := strings.ToLower(svc.ContentType); strings.Contains(ct, "text/html") || ct == "" {
		if titles := gt.RegHtmlTitleTxt(string(body)); len(titles) > 0 {
			if title := strings.TrimSpace(titles[0]); title != "" {
				svc.Title = truncateRunes(title, 120)
			}
		}
	}
	return svc
}

// hostForRequest 返回要放进 Host 头的域名。
func hostForRequest(cfg *Config) string {
	if cfg == nil {
		return ""
	}
	h, err := NormalizeHost(cfg.Host)
	if err != nil {
		return ""
	}
	if net.ParseIP(h) != nil {
		return "" // 目标本身就是 IP，不需要额外 Host 头
	}
	return h
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS1.3"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS10:
		return "TLS1.0"
	}
	return fmt.Sprintf("0x%x", v)
}
