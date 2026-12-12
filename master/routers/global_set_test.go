package routers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"text/template"

	"github.com/gin-gonic/gin"
)

// loadViews 在测试里按线上方式加载全部模板（delims 与函数表保持一致）。
func loadViews(t *testing.T) {
	t.Helper()
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("routers") })

	old := Router
	gin.SetMode(gin.TestMode)
	Router = gin.New()
	Router.Delims("{[", "]}")
	Router.SetFuncMap(template.FuncMap{"SVG": SvgHtml})
	t.Cleanup(func() { Router = old })
	Router.LoadHTMLGlob("views/**/*")
}

// renderView 通过路由实际渲染一个页面模板，返回响应体。
func renderView(t *testing.T, page string, data gin.H) string {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/tpl/"+page, nil)

	// 注册一次性路由，让 gin 用 engine 上的模板渲染（CreateTestContext 没有 engine）
	Router.GET("/tpl/"+page, func(c *gin.Context) {
		c.HTML(http.StatusOK, page, data)
	})
	Router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("%s 渲染失败: status=%d body=%s", page, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// 全局设置弹窗必须被渲染进每个带侧栏的页面，否则「全局设置」入口点了没反应。
func TestGlobalSetModalRendered(t *testing.T) {
	loadViews(t)

	pages := []string{
		"home.html", "sites.html", "alert.html", "monitor.html",
		"requester.html", "test_api.html", "test_stress.html",
		"test_penetration.html", "tool.html", "instructions.html", "operation.html",
	}
	data := gin.H{
		"nav": "home", "Title": "网站监控平台", "Version": "v0.0.7",
		"TimeStamp": "0", "tool": "tdk",
	}

	for _, page := range pages {
		body := renderView(t, page, data)
		for _, want := range []string{
			"globalSetModal",                  // 弹窗容器
			`data-bs-target="#globalSetModal`, // 侧栏入口
			"全局设置",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s 缺少 %q", page, want)
			}
		}
		// 关键词配置已从「邮件与通知」移走
		if strings.Contains(body, "mail.keyword") {
			t.Errorf("%s 仍在「邮件与通知」里渲染关键词配置", page)
		}
	}
}

// 站点「监测设置」里要能看到生效的内置词，并能跳到全局设置。
func TestSiteModalShowsKeywordWords(t *testing.T) {
	loadViews(t)

	for _, page := range []string{"home.html", "sites.html"} {
		body := renderView(t, page, gin.H{
			"nav": "sites", "Title": "t", "Version": "v", "TimeStamp": "0",
		})
		for _, want := range []string{"生效的内置词", "keywordBuiltinWordsFor", "去全局设置修改"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s 站点设置里缺少 %q", page, want)
			}
		}
	}
}
