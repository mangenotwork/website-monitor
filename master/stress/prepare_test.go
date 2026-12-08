package stress

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func TestPrepareRejectsUnsafeTarget(t *testing.T) {
	dao.SetAllowPrivateTargets(false)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	if _, err := prepare(cfg); err == nil {
		t.Fatal("默认配置下内网目标应被拒绝")
	}
}

func TestPrepareRejectsBadConfig(t *testing.T) {
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	cases := []*entity.StressTestConfig{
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
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	cfg := &entity.StressTestConfig{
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
