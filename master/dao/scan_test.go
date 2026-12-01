package dao

import (
	"reflect"
	"testing"
)

func TestResolveScanUrl(t *testing.T) {
	cases := []struct {
		base     string
		raw      string
		want     string
		internal bool
		ok       bool
	}{
		{"https://www.baidu.com", "//www.beian.gov.cn/portal/x", "https://www.beian.gov.cn/portal/x", false, true},
		{"https://www.baidu.com", "/news", "https://www.baidu.com/news", true, true},
		{"https://www.baidu.com", "news", "https://www.baidu.com/news", true, true},
		{"https://www.baidu.com/a/b", "c.html", "https://www.baidu.com/a/c.html", true, true},
		{"https://www.baidu.com", "https://www.baidu.com//www.baidu.com/duty", "https://www.baidu.com/duty", true, true},
		{"https://www.baidu.com", "https://www.baidu.com//www.beian.gov.cn/x", "https://www.beian.gov.cn/x", false, true},
		{"https://www.baidu.com", "https://www.baidu.com.evil.com/x", "https://www.baidu.com.evil.com/x", false, true},
		{"https://www.baidu.com", "#top", "", false, false},
		{"https://www.baidu.com", "mailto:a@b.com", "", false, false},
		{"https://www.baidu.com", "", "", false, false},
	}

	for _, c := range cases {
		got, internal, ok := resolveScanUrl(c.base, c.raw)
		if ok != c.ok || internal != c.internal || got != c.want {
			t.Fatalf("resolveScanUrl(%q,%q)=%q,%v,%v want %q,%v,%v",
				c.base, c.raw, got, internal, ok, c.want, c.internal, c.ok)
		}
	}
}

func TestCleanWebsiteUrls(t *testing.T) {
	in := []string{
		"https://www.baidu.com//www.beian.gov.cn/x",
		"https://www.baidu.com//www.baidu.com/duty",
		"https://www.baidu.com/news",
		"https://www.baidu.com/news",
		"/about",
		"javascript:;",
	}
	want := []string{
		"https://www.baidu.com/duty",
		"https://www.baidu.com/news",
		"https://www.baidu.com/about",
	}

	got := CleanWebsiteUrls("https://www.baidu.com", in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CleanWebsiteUrls=%v want %v", got, want)
	}

	if len(CleanWebsiteUrls("https://www.baidu.com", nil)) != 0 {
		t.Fatal("空列表应返回空")
	}
}
