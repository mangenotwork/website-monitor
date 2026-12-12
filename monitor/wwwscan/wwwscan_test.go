package wwwscan

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeHost(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"example.com", "example.com", false},
		{"https://example.com/path?q=1", "example.com", false},
		{"http://example.com:8080/x", "example.com", false},
		{"example.com:443", "example.com", false},
		{"  10.0.0.8  ", "10.0.0.8", false},
		{"", "", true},
		{"a b", "", true},
		{"ftp://x", "", true}, // 非 http(s) 协议应拒绝
	}
	for _, c := range cases {
		got, err := NormalizeHost(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("NormalizeHost(%q) 应报错，实际 %q", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeHost(%q) 报错: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("NormalizeHost(%q) = %q want %q", c.in, got, c.want)
		}
	}
}

func TestParsePortsDelegates(t *testing.T) {
	ports, err := ParsePorts("80,443,8000-8002")
	if err != nil {
		t.Fatal(err)
	}
	if len(ports) != 5 {
		t.Fatalf("端口数=%d want 5", len(ports))
	}
	if _, err := ParsePorts("0"); err == nil {
		t.Fatal("非法端口应报错")
	}
}

func TestPreferHTTPS(t *testing.T) {
	for _, p := range []int{443, 8443, 9443} {
		if !preferHTTPS(p) {
			t.Errorf("端口 %d 应优先 HTTPS", p)
		}
	}
	for _, p := range []int{80, 8080, 3000} {
		if preferHTTPS(p) {
			t.Errorf("端口 %d 应优先 HTTP", p)
		}
	}
}

func TestEstimateWorstMsAndWarning(t *testing.T) {
	cfg := &Config{Ports: make([]int, 32), TimeoutMs: 1000, Concurrency: 8}
	// 32/8 = 4 批 * 2 轮 * 1000ms = 8s
	if got := EstimateWorstMs(cfg); got != 8000 {
		t.Fatalf("估算=%d want 8000", got)
	}
	if scanWarning(cfg) != "" {
		t.Fatalf("8s 不应提示: %q", scanWarning(cfg))
	}

	cfg2 := &Config{Ports: make([]int, 100), TimeoutMs: 3000, Concurrency: 8}
	// 100/8=12 * 2 * 3000 = 72s
	if w := scanWarning(cfg2); w == "" {
		t.Fatal("72s 应给出耗时提示")
	}
}

// 对真实 HTTP 服务采集指纹：状态码、Server、X-Powered-By、标题。
func TestScanFingerprintsRealServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "nginx/1.24.0")
		w.Header().Set("X-Powered-By", "PHP/8.2.1")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>示例站点</title></head><body>ok</body></html>`))
	}))
	defer srv.Close()

	port := 0
	if host, p, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://")); err == nil {
		_ = host
		if n, convErr := net.LookupPort("tcp", p); convErr == nil {
			port = n
		}
	}
	if port == 0 {
		t.Skip("无法解析测试端口")
	}

	cfg := &Config{
		Host:        "127.0.0.1",
		Ports:       []int{port},
		TimeoutMs:   3000,
		Concurrency: 1,
	}
	res := Scan(cfg)
	if res.Error != "" {
		t.Fatalf("扫描失败: %s", res.Error)
	}
	if len(res.Services) != 1 {
		t.Fatalf("服务数=%d", len(res.Services))
	}

	svc := res.Services[0]
	if svc.Port != port {
		t.Fatalf("端口=%d want %d", svc.Port, port)
	}
	if svc.Closed {
		t.Fatalf("端口应开放: %+v", svc)
	}
	if svc.Code != 200 {
		t.Fatalf("状态码=%d want 200", svc.Code)
	}
	if svc.Scheme != "http" {
		t.Fatalf("协议=%q want http", svc.Scheme)
	}
	if !strings.Contains(svc.Server, "nginx") {
		t.Fatalf("Server 未采集到: %q", svc.Server)
	}
	if !strings.Contains(svc.PoweredBy, "PHP") {
		t.Fatalf("X-Powered-By 未采集到: %q", svc.PoweredBy)
	}
	if svc.Title != "示例站点" {
		t.Fatalf("标题未采集到: %q", svc.Title)
	}
	if res.Open != 1 || res.Closed != 0 {
		t.Fatalf("统计异常: open=%d closed=%d", res.Open, res.Closed)
	}
}

// 关闭的端口要标记为 closed，而不是 error。
func TestScanClosedPort(t *testing.T) {
	// 先占一个端口再释放，得到一个确定关闭的端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg := &Config{Host: "127.0.0.1", Ports: []int{port}, TimeoutMs: 800, Concurrency: 1}
	res := Scan(cfg)
	if len(res.Services) != 1 {
		t.Fatalf("服务数=%d", len(res.Services))
	}
	if !res.Services[0].Closed {
		t.Fatalf("应标记为 closed: %+v", res.Services[0])
	}
	if res.Closed != 1 || res.Open != 0 {
		t.Fatalf("统计异常: %+v", res)
	}
}

// 3xx 跳转默认只记录地址，不跟随。
func TestScanRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/new", http.StatusFound)
	}))
	defer srv.Close()

	port := 0
	if _, p, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://")); err == nil {
		if n, convErr := net.LookupPort("tcp", p); convErr == nil {
			port = n
		}
	}
	if port == 0 {
		t.Skip("无法解析测试端口")
	}

	res := Scan(&Config{Host: "127.0.0.1", Ports: []int{port}, TimeoutMs: 3000, Concurrency: 1})
	if res.Error != "" {
		t.Fatalf("扫描失败: %s", res.Error)
	}
	if len(res.Services) != 1 || res.Services[0].Code != http.StatusFound {
		t.Fatalf("应拿到 302: %+v", res.Services)
	}
	if res.Services[0].Redirect == "" {
		t.Fatalf("应记录跳转地址: %+v", res.Services[0])
	}
}

// 主机名解析失败要整体报错，而不是逐个端口报错。
func TestScanUnresolvedHost(t *testing.T) {
	res := Scan(&Config{Host: "no-such-host-zzz.example.invalid", TimeoutMs: 500, Concurrency: 1})
	if res.Error == "" {
		t.Fatal("解析失败应整体报错")
	}
}

func TestScanInvalidConfig(t *testing.T) {
	if res := Scan(nil); res.Error == "" {
		t.Fatal("nil 配置应报错")
	}
	if res := Scan(&Config{Host: ""}); res.Error == "" {
		t.Fatal("空目标应报错")
	}
}

// 端口超过上限时截断（不报错）。
func TestScanClampsPorts(t *testing.T) {
	ports := make([]int, MaxPorts+50)
	for i := range ports {
		ports[i] = 10000 + i
	}
	original := probeFn
	t.Cleanup(func() { probeFn = original })
	var probed int64
	probeFn = func(port int, ip net.IP, path string, timeout time.Duration, cfg *Config) *Service {
		atomic.AddInt64(&probed, 1)
		return &Service{Port: port, Closed: true}
	}

	res := Scan(&Config{Host: "127.0.0.1", Ports: ports, TimeoutMs: 200, Concurrency: 8})
	if got := atomic.LoadInt64(&probed); got != MaxPorts {
		t.Fatalf("探测端口数=%d want %d", got, MaxPorts)
	}
	if len(res.Services) != MaxPorts {
		t.Fatalf("结果数=%d want %d", len(res.Services), MaxPorts)
	}
}

// 端口开放但不是 HTTP 服务时，给出明确说明。
func TestProbeNonHTTPService(t *testing.T) {
	// 起一个只接受连接、不响应的 TCP 服务
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	ip := net.ParseIP("127.0.0.1")
	svc := probeService(port, ip, "/", 500*time.Millisecond, &Config{Host: "127.0.0.1"})

	if svc.Closed {
		t.Fatalf("端口是开放的，不应标记 closed: %+v", svc)
	}
	if svc.Error == "" {
		t.Fatalf("应说明未识别到 HTTP 服务: %+v", svc)
	}
}

// Host 头要带原始域名，避免虚拟主机把请求打到默认站点。
func TestHostForRequest(t *testing.T) {
	if got := hostForRequest(&Config{Host: "https://example.com/x"}); got != "example.com" {
		t.Fatalf("Host 头=%q", got)
	}
	// 目标本身是 IP 时不需要额外 Host 头
	if got := hostForRequest(&Config{Host: "10.0.0.8"}); got != "" {
		t.Fatalf("IP 目标不应设置 Host: %q", got)
	}
	if got := hostForRequest(nil); got != "" {
		t.Fatalf("nil 配置应返回空: %q", got)
	}
}
