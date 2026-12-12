package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// 在线工具改成每个工具一个独立 URL 后，旧地址要能平滑跳转。
func TestToolPageRedirects(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		path     string
		query    string
		wantPath string
	}{
		{"/tool", "", "/tool/tdk"},
		{"/tool", "ipset=1", "/tool/tdk?ipset=1"}, // 保留查询参数
		{"/tool/not-a-tool", "", "/tool/tdk"},     // 未知工具回默认
		{"/tool/not-a-tool", "a=b", "/tool/tdk?a=b"},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		url := c.path
		if c.query != "" {
			url += "?" + c.query
		}
		ctx.Request = httptest.NewRequest(http.MethodGet, url, nil)

		if c.path == "/tool" {
			ToolPage(ctx)
		} else {
			ctx.Params = gin.Params{{Key: "tool", Value: "not-a-tool"}}
			ToolPageBySlug(ctx)
		}

		if w.Code != http.StatusFound {
			t.Fatalf("%s 应返回 302，实际 %d", url, w.Code)
		}
		if loc := w.Header().Get("Location"); loc != c.wantPath {
			t.Fatalf("%s Location=%q want %q", url, loc, c.wantPath)
		}
	}
}

// slug 表要覆盖前端 TOOLS 里的全部 11 个工具，避免侧栏出现 404。
func TestToolSlugsCoverAllTools(t *testing.T) {
	if len(toolSlugs) != 11 {
		t.Fatalf("工具 slug 数量=%d want 11", len(toolSlugs))
	}
	for slug, id := range toolSlugs {
		if slug == "" || id <= 0 {
			t.Fatalf("非法 slug 映射: %q → %d", slug, id)
		}
	}
	// 默认工具必须存在
	if _, ok := toolSlugs[defaultToolSlug]; !ok {
		t.Fatalf("默认工具 %q 不在 slug 表里", defaultToolSlug)
	}
}
