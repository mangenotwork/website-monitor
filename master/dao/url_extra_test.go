package dao

import (
	"strings"
	"testing"
)

// urlStr 只应在缺少协议时补 https://，已有协议（含大写）必须原样保留。
func TestURLStr(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://example.com/a", "https://example.com/a"},
		{"http://example.com", "http://example.com"},
		{"http://a", "http://a"}, // 长度刚好 8，旧实现会拼成 https://http://a
		{"example.com", "https://example.com"},
		{"example.com:8080/x", "https://example.com:8080/x"},
		{"HTTPS://Example.COM/A", "HTTPS://Example.COM/A"},
	}
	for _, c := range cases {
		if got := urlStr(c.in); got != c.want {
			t.Errorf("urlStr(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestURLStrPanicsOnEmpty(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("空字符串应 panic，避免静默生成非法 URL")
		}
	}()
	urlStr("")
}

// IP 不能被当成多级域名截断，否则 whois 会去查 "3.4"
func TestRootDomainIPv4(t *testing.T) {
	for _, ip := range []string{"1.2.3.4", "223.5.5.5", "192.168.1.1"} {
		if got := rootDomain(ip); got != ip {
			t.Errorf("rootDomain(%q)=%q want %q", ip, got, ip)
		}
	}
}

func TestRootDomainCases(t *testing.T) {
	cases := map[string]string{
		"example.com":        "example.com",
		"www.example.com":    "example.com",
		"www.example.com.cn": "example.com.cn",
		"a.b.example.co.uk":  "example.co.uk",
		"localhost":          "localhost",
		"www.example.xyz":    "example.xyz",
	}
	for in, want := range cases {
		if got := rootDomain(in); got != want {
			t.Errorf("rootDomain(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNormalizeDomainCases(t *testing.T) {
	cases := map[string]string{
		"https://www.doubao.com/":         "www.doubao.com",
		"http://Example.COM":              "example.com",
		"example.com:8080/path":           "example.com",
		"  https://example.com/a?b=1#c  ": "example.com",
		"https://example.com.":            "example.com",
		"https://sub.example.com:443/x":   "sub.example.com",
		"":                                "",
		"   ":                             "",
		"https://user:pass@example.com/p": "example.com",
	}
	for in, want := range cases {
		if got := NormalizeDomain(in); got != want {
			t.Errorf("NormalizeDomain(%q)=%q want %q", in, got, want)
		}
	}
}

// 扩展名判断：gif 必须被识别，大写扩展名也应识别
func TestScanResourceExt(t *testing.T) {
	imgs := []string{
		"https://a.com/x.jpg", "https://a.com/x.png", "https://a.com/x.jpeg",
		"https://a.com/x.gif", "https://a.com/x.webp", "https://a.com/x.svg", "https://a.com/x.ico",
		"https://a.com/x.png?v=2",
	}
	for _, u := range imgs {
		if !isImg(u) {
			t.Errorf("isImg(%q) 应为 true", u)
		}
	}
	if isImg("https://a.com/x.git") {
		t.Error(".git 不是图片后缀")
	}
	if !isCss("https://a.com/a/b.css?v=1") {
		t.Error("css 未识别")
	}
	if !isJs("https://a.com/a/b.js") {
		t.Error("js 未识别")
	}
	if isJs("https://a.com/a/b.json") {
		t.Error("json 不应被当成 js")
	}
}

func TestCleanURL(t *testing.T) {
	cases := map[string]string{
		"https://a.com/x;": "https://a.com/x",
		"https://a.com/x":  "https://a.com/x",
		"":                 "",
		"https://a.com/;;": "https://a.com/;",
	}
	for in, want := range cases {
		if got := cleanUrl(in); got != want {
			t.Errorf("cleanUrl(%q)=%q want %q", in, got, want)
		}
	}
}

func TestSameStringSlice(t *testing.T) {
	if !sameStringSlice([]string{"a", "b"}, []string{"a", "b"}) {
		t.Error("相同切片应返回 true")
	}
	if sameStringSlice([]string{"a"}, []string{"a", "b"}) {
		t.Error("长度不同应返回 false")
	}
	if sameStringSlice([]string{"a"}, []string{"b"}) {
		t.Error("内容不同应返回 false")
	}
	if !sameStringSlice(nil, []string{}) {
		t.Error("nil 与空切片应视为相同")
	}
}

// CleanWebsiteUrls：保留站内、丢弃外链、去重、修正历史拼接
func TestCleanWebsiteUrlsFiltering(t *testing.T) {
	host := "https://www.baidu.com"
	in := []string{
		"https://www.baidu.com/duty",
		"https://www.baidu.com/duty",                // 重复
		"https://www.baidu.com//www.beian.gov.cn/x", // 历史脏数据：其实是外链
		"https://other.com/x",                       // 外链
		"mailto:a@b.com",
		"/s", // 根相对
		"",   // 空
	}
	got := CleanWebsiteUrls(host, in)
	want := map[string]bool{
		"https://www.baidu.com/duty": true,
		"https://www.baidu.com/s":    true,
	}
	if len(got) != len(want) {
		t.Fatalf("清洗结果=%v want %v", got, want)
	}
	for _, u := range got {
		if !want[u] {
			t.Fatalf("出现非预期 URL: %q (全部=%v)", u, got)
		}
		if strings.Contains(u, "//www.beian") {
			t.Fatalf("脏 URL 未被清除: %q", u)
		}
	}
}

// 站点本身不是合法 URL 时，不能把列表清空（避免一次错误配置抹掉采集数据）
func TestCleanWebsiteUrlsInvalidHost(t *testing.T) {
	in := []string{"https://a.com/x", "https://a.com/y"}
	got := CleanWebsiteUrls("not-a-url", in)
	if len(got) != len(in) {
		t.Fatalf("非法 host 应原样返回，got=%v", got)
	}
}
