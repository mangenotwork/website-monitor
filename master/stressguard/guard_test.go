package stressguard

import (
	"testing"
	"time"
)

func TestNormalizeHost(t *testing.T) {
	cases := map[string]string{
		"":                             "",
		"https://Example.com/path?q=1": "example.com",
		"http://a.com:8080/x":          "a.com:8080",
		"https://a.com:443/x":          "a.com",
		"http://a.com:80/x":            "a.com",
		"http://a.com:443/x":           "a.com:443",
		"https://a.com:80/x":           "a.com:80",
		"https://a.com:8443/x":         "a.com:8443",
		"https://[::1]:443/x":          "::1",
		"https://[::1]/x":              "::1",
		"a.com":                        "a.com",
		"  a.com/path  ":               "a.com",
		"https://user:pass@a.com/x":    "a.com",
	}
	for raw, want := range cases {
		if got := NormalizeHost(raw); got != want {
			t.Errorf("NormalizeHost(%q)=%q want %q", raw, got, want)
		}
	}
}

// 压测目标带显式默认端口时，应与不带端口的站点视为同一目标；非默认端口仍要区分。
func TestAnalyzeMatchesDefaultPort(t *testing.T) {
	release := Begin("t-default-port", "https://a.com:443/x")
	defer release()

	if imp := Analyze("node1", "1.2.3.4", "https://a.com"); imp.Reason == "" || !imp.All {
		t.Fatalf("https 显式 443 未与站点匹配: %+v", imp)
	}
	if imp := Analyze("node1", "1.2.3.4", "https://a.com:443"); imp.Reason == "" || !imp.All {
		t.Fatalf("两端都写 443 未匹配: %+v", imp)
	}
	if imp := Analyze("node1", "1.2.3.4", "https://a.com:8443"); imp.Reason != "" {
		t.Fatalf("非默认端口不应匹配: %+v", imp)
	}

	// 站点侧写了默认端口，压测目标未写，也应匹配
	release2 := Begin("t-default-port-site", "https://b.com/x")
	defer release2()
	if imp := Analyze("node1", "1.2.3.4", "https://b.com:443"); imp.Reason == "" || !imp.All {
		t.Fatalf("站点侧显式 443 未匹配: %+v", imp)
	}
}

func TestBeginAnalyze(t *testing.T) {
	release := Begin("t-target", "https://Example.com/path?q=1")
	defer release()

	// 目标站点：不管哪个探针上报，所有报警都受影响
	if imp := Analyze("node1", "1.2.3.4", "https://example.com/"); imp.Reason == "" || !imp.All {
		t.Fatalf("压测目标站点应全量静默: %+v", imp)
	}

	// 端口不同视为不同目标，避免误伤同域名不同端口的其他服务
	if imp := Analyze("node1", "1.2.3.4", "https://example.com:8443"); imp.Reason != "" {
		t.Fatalf("端口不同不应受影响: %+v", imp)
	}

	// 内置探针与压测共享 master 资源：其他站点也受影响，但保留状态码报警（All=false）
	for _, name := range []string{"内置探针", "builtin"} {
		imp := Analyze(name, "", "https://other.com")
		if imp.Reason == "" || imp.All {
			t.Fatalf("%s 应部分静默: %+v", name, imp)
		}
	}
	if imp := Analyze("", "127.0.0.1", "https://other.com"); imp.Reason == "" || imp.All {
		t.Fatalf("按 MonitorIP 识别内置探针失败: %+v", imp)
	}

	// 外部探针监测其他站点：完全不受影响
	if imp := Analyze("node1", "1.2.3.4", "https://other.com"); imp.Reason != "" {
		t.Fatalf("外部探针+其他站点不应受影响: %+v", imp)
	}
}

func TestReleaseGrace(t *testing.T) {
	oldGrace := grace
	grace = 10 * time.Millisecond
	defer func() { grace = oldGrace }()

	release := Begin("t-grace", "https://a.com")
	if !Active() {
		t.Fatal("登记后应处于影响窗口")
	}
	release()

	// 结束后仍有 grace：压测收尾时在途的监测请求不应误报
	if !Active() {
		t.Fatal("grace 内应仍视为影响窗口")
	}
	if imp := Analyze("内置探针", "", "https://x.com"); imp.Reason == "" {
		t.Fatal("grace 内内置探针仍应受影响")
	}

	time.Sleep(30 * time.Millisecond)
	if Active() {
		t.Fatal("超过 grace 后应清理记录")
	}
	if imp := Analyze("内置探针", "", "https://x.com"); imp.Reason != "" {
		t.Fatalf("超过 grace 后不应再受影响: %+v", imp)
	}
}

func TestIsBuiltinProbe(t *testing.T) {
	cases := []struct {
		name, ip string
		want     bool
	}{
		{"内置探针", "1.2.3.4", true},
		{"builtin", "", true},
		{"", "127.0.0.1", true},
		{"node1", "127.0.0.1", false},
		{"node1", "1.2.3.4", false},
	}
	for _, c := range cases {
		if got := IsBuiltinProbe(c.name, c.ip); got != c.want {
			t.Errorf("IsBuiltinProbe(%q,%q)=%v want %v", c.name, c.ip, got, c.want)
		}
	}
}
