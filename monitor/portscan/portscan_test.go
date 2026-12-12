package portscan

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func tcpPortOf(t *testing.T, rawURL string) int {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParsePorts(t *testing.T) {
	got, err := ParsePorts("80,443, 8000-8002，9000")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{80, 443, 8000, 8001, 8002, 9000}
	if len(got) != len(want) {
		t.Fatalf("ParsePorts=%v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ParsePorts=%v want %v", got, want)
		}
	}

	// 重复端口会去重
	got, err = ParsePorts("80,80,80")
	if err != nil || len(got) != 1 || got[0] != 80 {
		t.Fatalf("重复端口未去重: %v err=%v", got, err)
	}

	// 不再限制 200 个端口：300 个端口应正常解析
	got, err = ParsePorts("1-300")
	if err != nil || len(got) != 300 || got[0] != 1 || got[299] != 300 {
		t.Fatalf("大端口列表应被接受: n=%d err=%v", len(got), err)
	}

	bad := []string{"", "0", "65536", "80-", "-443", "9000-8000", "abc", "1-99999"}
	for _, spec := range bad {
		if _, err := ParsePorts(spec); err == nil {
			t.Errorf("ParsePorts(%q) 应报错", spec)
		}
	}
}

func TestEstimateWorstMs(t *testing.T) {
	cfg := &Config{Ports: []int{80, 81, 82, 83, 84, 85}, TimeoutMs: 1000, Concurrency: 3}
	if got := EstimateWorstMs(cfg); got != 2000 {
		t.Fatalf("EstimateWorstMs=%d want 2000", got)
	}
	if got := EstimateWorstMs(nil); got != 0 {
		t.Fatalf("空配置估算应为 0, got=%d", got)
	}
}

func TestScanTCP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	openPort := tcpPortOf(t, srv.URL)

	// 先监听再关闭，得到一个确定关闭的端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg := &Config{
		Host:        "127.0.0.1",
		Protocol:    ProtocolTCP,
		Ports:       []int{openPort, closedPort},
		TimeoutMs:   500,
		Concurrency: 2,
	}
	res := Scan(cfg)
	if res.Error != "" {
		t.Fatalf("扫描失败: %s", res.Error)
	}
	if res.ResolvedIP != "127.0.0.1" || res.Probes != 2 {
		t.Fatalf("扫描元信息异常: %+v", res)
	}

	var open, closed *PortResult
	for _, p := range res.Ports {
		switch p.Port {
		case openPort:
			open = p
		case closedPort:
			closed = p
		}
	}
	if open == nil || open.State != StateOpen {
		t.Fatalf("开放端口未识别: %+v", open)
	}
	if closed == nil || closed.State != StateClosed {
		t.Fatalf("关闭端口未识别: %+v", closed)
	}
	if res.Open != 1 || res.Closed != 1 {
		t.Fatalf("统计异常: %+v", res)
	}
	// 回环地址的扫描常常在 1ms 内完成，DurationMs 取整后为 0 是正常的，不能断言 > 0
	if res.DurationMs < 0 || res.Ports[0].Port > res.Ports[1].Port {
		t.Fatalf("结果未按端口排序/耗时异常: %+v", res)
	}
}

func TestScanUDPOpen(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	port := conn.LocalAddr().(*net.UDPAddr).Port
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()

	cfg := &Config{
		Host: "127.0.0.1", Protocol: ProtocolUDP,
		Ports: []int{port}, TimeoutMs: 500, Concurrency: 1,
	}
	res := Scan(cfg)
	if len(res.Ports) != 1 || res.Ports[0].State != StateOpen {
		t.Fatalf("UDP 有响应端口应为 open: %+v", res)
	}
}

func TestScanResolveFailure(t *testing.T) {
	res := Scan(&Config{Host: "256.256.256.256", Protocol: ProtocolTCP, Ports: []int{80}, TimeoutMs: 500})
	if res.Error == "" || len(res.Ports) != 0 {
		t.Fatalf("非法 host 应解析失败: %+v", res)
	}
}

func TestScanEmptyConfig(t *testing.T) {
	for _, cfg := range []*Config{nil, {}, {Host: "127.0.0.1", Protocol: "icmp"}, {Host: "127.0.0.1", Protocol: ProtocolTCP}} {
		res := Scan(cfg)
		if res.Error == "" {
			t.Fatalf("非法配置应返回错误: %+v", cfg)
		}
	}
}

func TestServiceName(t *testing.T) {
	if ServiceName(80) != "http" || ServiceName(3306) != "mysql" || ServiceName(12345) != "" {
		t.Fatal("端口服务名映射异常")
	}
}
