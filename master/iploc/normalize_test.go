package iploc

import "testing"

// 工具页可能直接粘整条 URL，必须先把协议/端口/路径/查询串清理掉。
func TestNormalizeTarget(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://www.ecosmos.vip", "www.ecosmos.vip"},
		{"https://www.ecosmos.vip/", "www.ecosmos.vip"},
		{"https://www.ecosmos.vip/cn", "www.ecosmos.vip"},
		{"http://www.ecosmos.vip/a/b?x=1#top", "www.ecosmos.vip"},
		{"  https://WWW.Example.COM/path  ", "www.example.com"},
		{"www.example.com/path", "www.example.com"},
		{"www.example.com:8080", "www.example.com"},
		{"http://www.example.com:8080/x", "www.example.com"},
		{"//example.com/x", "example.com"},
		{"example.com.", "example.com"},
		{`"https://example.com"`, "example.com"},

		{"8.8.8.8", "8.8.8.8"},
		{" http://8.8.8.8/x ", "8.8.8.8"},
		{"8.8.8.8:8080", "8.8.8.8"},
		{"127.0.0.1", "127.0.0.1"},

		{"::1", "::1"},
		{"[::1]", "::1"},
		{"[::1]:8080", "::1"},
		{"http://[2001:db8::1]:443/x", "2001:db8::1"},

		{"", ""},
		{"   ", ""},
		{"https://", ""},
	}
	for _, c := range cases {
		if got := NormalizeTarget(c.in); got != c.want {
			t.Fatalf("NormalizeTarget(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

// 带协议的输入要能解析出结果，而不是“无法解析该域名”。
func TestResolveURLInput(t *testing.T) {
	s := Default()
	if err := s.Configure(DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	for _, in := range []string{
		"http://127.0.0.1/",
		"http://127.0.0.1:8080/x?y=1",
		"https://127.0.0.1:1/abc",
	} {
		res := s.Resolve(in)
		if res.Address == "" {
			t.Fatalf("%q 没有解析出结果: %+v", in, res)
		}
		if res.IP != "127.0.0.1" {
			t.Fatalf("%q 解析出的 IP 异常: %+v", in, res)
		}
		if res.Message != "" {
			t.Fatalf("%q 不应带失败原因: %+v", in, res)
		}
	}
}

// 域名形式（localhost）也要能解析，且结果按 IP 缓存。
func TestResolveLocalhostDomain(t *testing.T) {
	s := Default()
	if err := s.Configure(DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	res := s.Resolve("http://localhost:8080/path")
	if res.Address == "" {
		t.Fatalf("localhost 解析失败: %+v", res)
	}
	if res.IP == "" || res.IP == "localhost" {
		t.Fatalf("应返回解析后的 IP，实际: %+v", res)
	}
}

// 非法输入仍然给出明确原因，不能崩。
func TestResolveGarbage(t *testing.T) {
	s := Default()
	_ = s.Configure(DefaultConfig())
	for _, in := range []string{"https://", "http://", "://x", "   "} {
		res := s.Resolve(in)
		if res == nil {
			t.Fatalf("%q 返回 nil", in)
		}
		if res.Address != "" {
			t.Fatalf("%q 不应有地址: %+v", in, res)
		}
		if res.Message == "" {
			t.Fatalf("%q 应给出原因", in)
		}
	}
}
