package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"
)

func subdomainTestCtx(t *testing.T, method, path, body string) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return &ginHelper.GinCtx{Context: c}, w
}

func TestSubdomainStartValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"IP 目标", `{"target":"1.2.3.4","mode":"quick","sources":["certspotter"],"confirmAuthorized":true}`},
		{"未知模式", `{"target":"example.com","mode":"turbo","sources":["certspotter"],"confirmAuthorized":true}`},
		{"未知字典", `{"target":"example.com","mode":"quick","sources":["certspotter"],"dict":"large","confirmAuthorized":true}`},
		{"非法数据源", `{"target":"example.com","mode":"quick","sources":["not-a-source"],"confirmAuthorized":true}`},
		{"主动源未授权", `{"target":"example.com","mode":"quick","sources":["dict"],"confirmAuthorized":false}`},
		{"爬虫未授权", `{"target":"example.com","mode":"standard","sources":["crawl"],"confirmAuthorized":false}`},
	}
	for _, c := range cases {
		ctx, rec := subdomainTestCtx(t, http.MethodPost, "/api/tool/subdomain/start", c.body)
		SubdomainStart(ctx)
		var out struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s 响应不是 JSON: %v body=%s", c.name, err, rec.Body.String())
		}
		if out.Code == 0 {
			t.Fatalf("%s 应被拒绝", c.name)
		}
		if out.Msg == "" {
			t.Fatalf("%s 缺少错误信息", c.name)
		}
	}
}

func TestSubdomainSourcesMeta(t *testing.T) {
	ctx, rec := subdomainTestCtx(t, http.MethodGet, "/api/tool/subdomain/sources", `{}`)
	SubdomainSources(ctx)

	body := rec.Body.Bytes()
	if !strings.Contains(string(body), `"certspotter"`) ||
		!strings.Contains(string(body), `"dict"`) ||
		!strings.Contains(string(body), `"crawl"`) {
		t.Fatalf("数据源元信息缺少关键源: %s", body)
	}
}

func TestNormalizeSubdomainSources(t *testing.T) {
	// 重复/非法/大小写混合只保留合法项。
	got := normalizeSubdomainSources([]string{"DICT", "dict", "not-a-source", "crawl"}, "quick")
	if len(got) != 2 || got[0] != "dict" || got[1] != "crawl" {
		t.Fatalf("normalize=%v", got)
	}

	quick := normalizeSubdomainSources(nil, "quick")
	if len(quick) != 5 {
		t.Fatalf("quick 默认源=%v", quick)
	}
	if !hasSource(quick, "dict") || !hasSource(quick, "crawl") || !hasSource(quick, "site-data") ||
		hasSource(quick, "records") || hasSource(quick, "crt") || hasSource(quick, "wayback") {
		t.Fatalf("quick 默认源不符合预期: %v", quick)
	}

	standard := normalizeSubdomainSources(nil, "standard")
	if len(standard) < 6 || !hasSource(standard, "records") {
		t.Fatalf("standard 默认源=%v", standard)
	}
}

func hasSource(list []string, key string) bool {
	for _, v := range list {
		if v == key {
			return true
		}
	}
	return false
}

func TestSubdomainClamp(t *testing.T) {
	if v := clampInt(0, 10, 200, 40); v != 40 {
		t.Fatalf("默认值=%d", v)
	}
	if v := clampInt(1, 10, 200, 40); v != 10 {
		t.Fatalf("下限=%d", v)
	}
	if v := clampInt(999, 10, 200, 40); v != 200 {
		t.Fatalf("上限=%d", v)
	}
	if v := clampInt64(0, 500, 5000, 1500); v != 1500 {
		t.Fatalf("默认 int64=%d", v)
	}
}
