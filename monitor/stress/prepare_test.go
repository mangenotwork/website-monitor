package stress

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"website-monitor/monitor/stressmodel"
)

// withValidator 注入一个假的 SSRF 校验器，模拟 master 侧的 dao.CheckURLAllowed。
func withValidator(t *testing.T, fn func(string) error) {
	t.Helper()
	old := ValidateURL
	ValidateURL = fn
	t.Cleanup(func() { ValidateURL = old })
}

func allowAll(string) error { return nil }

// blockPrivate 只拒绝 127.0.0.1 的简易校验器。
func blockPrivate(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if strings.HasPrefix(u.Hostname(), "127.") {
		return fmt.Errorf("内网地址不允许: %s", u.Hostname())
	}
	return nil
}

func TestPrepareRejectsUnsafeTarget(t *testing.T) {
	withValidator(t, blockPrivate)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	if _, err := prepare(cfg); err == nil {
		t.Fatal("校验器拒绝时应返回错误")
	}
}

func TestPrepareRejectsBadConfig(t *testing.T) {
	withValidator(t, allowAll)

	cases := []*stressmodel.Config{
		nil,
		{URL: "", Method: "GET"},
		{URL: "ftp://example.com", Method: "GET"},
		{URL: "http://127.0.0.1", Method: "TRACE"},
		{URL: "http://127.0.0.1", Method: "GET", BodyType: "yaml"},
	}
	for _, cfg := range cases {
		if _, err := prepare(cfg); err == nil {
			t.Fatalf("非法配置应报错: %+v", cfg)
		}
	}
}

func TestPrepareHeaderAndQuery(t *testing.T) {
	withValidator(t, allowAll)

	cfg := &stressmodel.Config{
		URL: "http://127.0.0.1/api?existing=1",
		Header: map[string]string{
			"X-Token": "abc",
			"Host":    "virtual.example.com",
		},
		Query: map[string]string{"q": "a b"},
	}
	p, err := prepare(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p.method != http.MethodGet {
		t.Fatalf("默认方法=%q", p.method)
	}
	if p.header.Get("User-Agent") == "" || p.header.Get("X-Token") != "abc" {
		t.Fatalf("Header 未正确设置: %+v", p.header)
	}
	if p.host != "virtual.example.com" {
		t.Fatalf("Host 未单独保存: %q", p.host)
	}
	if p.url == "" || p.url == "http://127.0.0.1/api?existing=1" {
		t.Fatalf("Query 未合并: %s", p.url)
	}
}
