package subdomain

import (
	"strings"
	"testing"
)

func TestNormalizeRoot(t *testing.T) {
	cases := []struct {
		in   string
		want string
		bad  bool
	}{
		{"example.com", "example.com", false},
		{"https://www.example.com/path?q=1", "example.com", false},
		{"www.example.com.cn", "example.com.cn", false},
		{"foo.github.io", "foo.github.io", false},
		{"http://sub.example.co.uk:8443/a", "example.co.uk", false},
		{"1.2.3.4", "", true},
		{"http://1.2.3.4/", "", true},
		{"*.example.com", "", true},
		{"", "", true},
		{"not-a-domain", "", true},
	}
	for _, c := range cases {
		got, err := NormalizeRoot(c.in)
		if c.bad {
			if err == nil {
				t.Fatalf("%q 应失败，实际 %q", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q 失败: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("%q -> %q want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeHost(t *testing.T) {
	cases := []struct {
		host, root, want string
	}{
		{"api.example.com", "example.com", "api.example.com"},
		{"API.EXAMPLE.COM.", "example.com", "api.example.com"},
		{"*.dev.example.com", "example.com", "dev.example.com"},
		{"example.com", "example.com", ""},
		{"www.example.com.evil.com", "example.com", ""},
		{"a-b.example.com", "example.com", "a-b.example.com"},
		{"a_b.example.com", "example.com", "a_b.example.com"},
		{"-bad.example.com", "example.com", "-bad.example.com"},
	}
	for _, c := range cases {
		if got := NormalizeHost(c.host, c.root); got != c.want {
			t.Fatalf("NormalizeHost(%q,%q)=%q want %q", c.host, c.root, got, c.want)
		}
	}
}

func TestExtractHosts(t *testing.T) {
	text := `
		<a href="https://api.example.com/v1">api</a>
		<script src="//static.example.com/app.js"></script>
		<link rel="preconnect" href="https://mail.example.com">
		<a href="https://other.com/x">other</a>
		<p>cdn.example.com 和 example.com 都不是子域</p>
	`
	got := ExtractHosts(text, "example.com")
	want := []string{"api.example.com", "static.example.com", "mail.example.com", "cdn.example.com"}
	if len(got) != len(want) {
		t.Fatalf("ExtractHosts=%v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ExtractHosts=%v want %v", got, want)
		}
	}
}

func TestSplitLabels(t *testing.T) {
	got := SplitLabels("dev-api, api_test\nlegacy-old，bad/label\nhttp://x.example.com")
	want := []string{"dev-api", "api_test", "legacy-old"}
	if len(got) != len(want) {
		t.Fatalf("SplitLabels=%v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SplitLabels=%v want %v", got, want)
		}
	}
}

func TestDictLabels(t *testing.T) {
	small := DictLabels("small", nil)
	if len(small) < 100 {
		t.Fatalf("small 字典太少: %d", len(small))
	}
	if !hasLabel(small, "www") || !hasLabel(small, "mail") {
		t.Fatalf("small 缺少常用标签: %v", small[:10])
	}

	medium := DictLabels("medium", []string{"custom-label", "DEV-API"})
	if len(medium) <= len(small) {
		t.Fatalf("medium 应包含组合: small=%d medium=%d", len(small), len(medium))
	}
	if len(medium) > 4000 {
		t.Fatalf("medium 超过上限: %d", len(medium))
	}
	if !hasLabel(medium, "custom-label") || !hasLabel(medium, "dev-api") {
		t.Fatalf("额外标签未包含: %v", medium[:10])
	}

	// 去重：重复的额外标签只保留一次。
	dup := DictLabels("small", []string{"api", "API", "api"})
	count := 0
	for _, label := range dup {
		if strings.EqualFold(label, "api") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("api 数量=%d want 1", count)
	}
}

func hasLabel(list []string, label string) bool {
	for _, v := range list {
		if v == label {
			return true
		}
	}
	return false
}

func TestPermuteLabels(t *testing.T) {
	got := PermuteLabels([]string{"api-dev", "custom"}, 100)
	for _, want := range []string{"dev-api", "api-dev-test", "custom1", "test-custom", "custom-old"} {
		if !hasLabel(got, want) {
			t.Fatalf("缺少排列 %s: %v", want, got)
		}
	}
	// 上限必须生效，不能无限膨胀。
	limited := PermuteLabels([]string{"a", "b", "c"}, 5)
	if len(limited) > 5 {
		t.Fatalf("PermuteLabels 超过上限: %v", limited)
	}
}
