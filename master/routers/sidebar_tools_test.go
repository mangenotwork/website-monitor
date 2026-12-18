package routers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mangenotwork/common/conf"

	"website-monitor/master/handler"
)

// 侧栏必须为每个在线工具渲染一个入口。
// 之前新增 ICMP 扫描 / WWW 服务扫描 时只改了引擎和页面，忘了加侧栏与 slug，
// 结果界面上看不到工具——这条用例专门防这类「只做了一半」的遗漏。
func TestSidebarListsAllToolSlugs(t *testing.T) {
	loadViews(t)

	body := renderView(t, "sites.html", gin.H{
		"nav": "sites", "Title": "t", "Version": "v", "TimeStamp": "0",
	})

	// 与后端 slug 表同源的清单（handler 包内是小写私有表，这里按公开地址逐个校验）
	slugs := []string{
		"tdk", "site-info", "ip", "dns", "ping", "portscan", "macscan", "syn",
		"icmp", "wwwscan", "nmap", "subdomain", "whois", "icp", "ssl",
	}
	for _, slug := range slugs {
		href := fmt.Sprintf(`href="/tool/%s"`, slug)
		if !strings.Contains(body, href) {
			t.Errorf("侧栏缺少工具入口 %s", href)
		}
	}

	// 新增工具要有可读名称
	for _, name := range []string{"ICMP 扫描", "WWW 服务扫描", "子域名探索", "Nmap 深度扫描"} {
		if !strings.Contains(body, name) {
			t.Errorf("侧栏缺少工具名称 %q", name)
		}
	}
}

// 每个工具的独立地址都要真的渲染出对应工具，而不是被重定向到默认工具。
func TestToolPageBindsCorrectSlug(t *testing.T) {
	loadViews(t)
	// 页面渲染会读 app.yaml 的标题等信息
	conf.InitConf("./conf/")
	Router.GET("/tool/:tool", handler.ToolPageBySlug)

	for _, slug := range []string{"icmp", "wwwscan", "syn", "portscan", "tdk", "subdomain", "nmap"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/tool/"+slug, nil)
		Router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("/tool/%s 状态码=%d", slug, w.Code)
		}
		body := w.Body.String()
		if idx := strings.Index(body, "__WM_TOOL__"); idx >= 0 {
			end := idx + 60
			if end > len(body) {
				end = len(body)
			}
			t.Logf("/tool/%s 实际渲染: %q", slug, body[idx:end])
		} else {
			t.Logf("/tool/%s body 长度=%d，没有 __WM_TOOL__", slug, len(body))
		}
		want := fmt.Sprintf(`window.__WM_TOOL__ = "%s"`, slug)
		if !strings.Contains(body, want) {
			t.Errorf("/tool/%s 未绑定到对应工具（缺少 %s）", slug, want)
		}
	}
}
