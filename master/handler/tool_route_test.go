package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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

// slug 表要覆盖前端 TOOLS 里的全部工具，避免侧栏出现「点了跳到别的工具」。
// 这里直接读 tool.js 的 slug 列表做交叉校验：新增工具只改 JS 忘了改后端时会立刻失败。
func TestToolSlugsCoverAllTools(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "static", "js", "tool.js"))
	if err != nil {
		t.Fatalf("读取 tool.js 失败: %v", err)
	}

	// 匹配形如 slug: "icmp"
	re := regexp.MustCompile(`slug:\s*"([a-z0-9-]+)"`)
	matches := re.FindAllStringSubmatch(string(raw), -1)
	if len(matches) == 0 {
		t.Fatal("tool.js 里没有解析到任何 slug")
	}

	jsSlugs := make(map[string]bool, len(matches))
	for _, m := range matches {
		jsSlugs[m[1]] = true
	}

	if len(toolSlugs) != len(jsSlugs) {
		t.Fatalf("后端 slug 数量=%d，前端工具=%d，两边必须一致", len(toolSlugs), len(jsSlugs))
	}
	for slug, id := range toolSlugs {
		if slug == "" || id <= 0 {
			t.Fatalf("非法 slug 映射: %q → %d", slug, id)
		}
		if !jsSlugs[slug] {
			t.Errorf("后端登记了 slug %q，但前端 TOOLS 里没有这个工具", slug)
		}
	}
	for slug := range jsSlugs {
		if _, ok := toolSlugs[slug]; !ok {
			t.Errorf("前端新增了工具 slug %q，但后端 toolSlugs 没登记（/tool/%s 会被重定向到默认工具）", slug, slug)
		}
	}

	// 默认工具必须存在
	if _, ok := toolSlugs[defaultToolSlug]; !ok {
		t.Fatalf("默认工具 %q 不在 slug 表里", defaultToolSlug)
	}
}

// 每个工具 ID 必须唯一，且与 slug 一一对应。
func TestToolSlugsUniqueIDs(t *testing.T) {
	seen := map[int]string{}
	for slug, id := range toolSlugs {
		if prev, ok := seen[id]; ok {
			t.Fatalf("工具 ID %d 被 %q 和 %q 同时占用", id, prev, slug)
		}
		seen[id] = slug
	}
}
