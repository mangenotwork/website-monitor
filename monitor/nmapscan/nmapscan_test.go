package nmapscan

import (
	"context"
	"strings"
	"testing"
	"time"

	nmap "github.com/Ullaakut/nmap/v4"
)

func TestValidate(t *testing.T) {
	old := AllowScripts
	AllowScripts = false
	t.Cleanup(func() { AllowScripts = old })

	base := &Config{Targets: []string{"example.com", "10.0.0.1", "192.168.1.0/24"},
		Ports: "80,443,8000-8100", Profile: ProfileService, Technique: TechniqueConnect, TimeoutMs: 300000}
	if err := Validate(base); err != nil {
		t.Fatalf("合法配置应通过: %v", err)
	}

	cases := []*Config{
		nil,
		{Targets: nil, Profile: ProfileService, Technique: TechniqueConnect},
		{Targets: []string{"example.com"}, Profile: "quick", Technique: TechniqueConnect},
		{Targets: []string{"example.com"}, Profile: ProfileService, Technique: "udp"},
		{Targets: []string{"-oN/x"}, Profile: ProfileService, Technique: TechniqueConnect},
		{Targets: []string{"example.com;rm"}, Profile: ProfileService, Technique: TechniqueConnect},
		{Targets: []string{"example.com"}, Ports: "80;rm", Profile: ProfileService, Technique: TechniqueConnect},
		{Targets: []string{"example.com"}, Profile: ProfileService, Technique: TechniqueConnect, TimeoutMs: 1000},
		{Targets: []string{"example.com"}, Profile: ProfileScript, Technique: TechniqueConnect, TimeoutMs: 300000},
	}
	for i, cfg := range cases {
		if err := Validate(cfg); err == nil {
			t.Fatalf("case %d 应拒绝: %+v", i, cfg)
		}
	}

	AllowScripts = true
	scriptCfg := &Config{Targets: []string{"example.com"}, Profile: ProfileScript,
		Technique: TechniqueConnect, TimeoutMs: 300000,
		Scripts: []string{"http-title", "http-headers"}}
	if err := Validate(scriptCfg); err != nil {
		t.Fatalf("白名单脚本应通过: %v", err)
	}
	badScript := *scriptCfg
	badScript.Scripts = []string{"-oN /tmp/x"}
	if err := Validate(&badScript); err == nil {
		t.Fatal("非法脚本名应拒绝")
	}
}

func TestAvailableNotInstalled(t *testing.T) {
	old := Binary
	Binary = "definitely-not-nmap-binary"
	t.Cleanup(func() { Binary = old })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Available(ctx); err == nil {
		t.Fatal("不存在的二进制应返回错误")
	} else if !strings.Contains(err.Error(), "nmap") {
		t.Fatalf("错误信息应明确: %v", err)
	}
}

func TestConvert(t *testing.T) {
	run := &nmap.Run{
		Args: "nmap -sV example.com",
		Hosts: []nmap.Host{
			{
				Addresses: []nmap.Address{{Addr: "1.2.3.4", AddrType: "ipv4"}},
				Hostnames: []nmap.Hostname{{Name: "www.example.com"}},
				OS: nmap.OS{Matches: []nmap.OSMatch{{Name: "Linux 5.x", Accuracy: 98}}},
				Ports: []nmap.Port{
					{
						ID: 80, Protocol: "tcp", State: nmap.State{State: "open"},
						Service: nmap.Service{Name: "http", Product: "nginx", Version: "1.25.3",
							CPEs: []nmap.CPE{"cpe:/a:nginx:nginx:1.25.3"}},
						Scripts: []nmap.Script{{ID: "http-title", Output: "Welcome"}},
					},
					{ID: 443, Protocol: "tcp", State: nmap.State{State: "filtered"}},
				},
			},
		},
	}
	res := &Result{}
	convert(run, res)
	if len(res.Hosts) != 1 {
		t.Fatalf("host 数异常: %+v", res.Hosts)
	}
	h := res.Hosts[0]
	if h.Address != "1.2.3.4" || h.OS != "Linux 5.x" || h.Accuracy != 98 {
		t.Fatalf("host 字段异常: %+v", h)
	}
	if len(h.Ports) != 2 {
		t.Fatalf("端口数异常: %+v", h.Ports)
	}
	p := h.Ports[0]
	if p.Port != 80 || p.State != "open" || p.Service != "http" || p.Product != "nginx" || p.Version != "1.25.3" {
		t.Fatalf("端口字段异常: %+v", p)
	}
	if len(p.CPEs) != 1 || p.CPEs[0] != "cpe:/a:nginx:nginx:1.25.3" {
		t.Fatalf("CPE 异常: %+v", p.CPEs)
	}
	if len(p.Scripts) != 1 || p.Scripts[0].ID != "http-title" {
		t.Fatalf("脚本异常: %+v", p.Scripts)
	}
}

func TestEstimateWorstMs(t *testing.T) {
	cfg := &Config{Targets: []string{"a", "b", "c"}, Profile: ProfileFull, TimeoutMs: MinTimeoutMs}
	got := EstimateWorstMs(cfg)
	if got < 120000 {
		t.Fatalf("full 档位估算过小: %d", got)
	}
	if EstimateWorstMs(&Config{Targets: []string{"a"}, Profile: ProfileService, TimeoutMs: 1800000}) < 1800000 {
		t.Fatal("超时大于估算时应取超时")
	}
}

func TestScanMissingBinary(t *testing.T) {
	old := Binary
	Binary = "definitely-not-nmap-binary"
	t.Cleanup(func() { Binary = old })

	cfg := &Config{Targets: []string{"127.0.0.1"}, Profile: ProfileService,
		Technique: TechniqueConnect, TimeoutMs: 30000}
	res := Scan(context.Background(), cfg)
	if res.Error == "" {
		t.Fatal("缺少 nmap 时应返回明确错误")
	}
}
