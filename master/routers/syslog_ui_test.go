package routers

import (
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// 站点抽屉要有「系统日志」标签页与表格，数据源 / 文案 / 字段都要对得上。
func TestSiteDrawerHasSystemLogTab(t *testing.T) {
	loadViews(t)

	for _, page := range []string{"sites.html", "home.html"} {
		body := renderView(t, page, gin.H{"nav": "sites", "Title": "t", "Version": "v", "TimeStamp": "0"})
		for _, want := range []string{
			"switchTab('syslog')", // 标签页入口
			"系统日志",                // 可读名称
			"site.systemLogs",     // 列表数据源
			"site.sysLogClass",    // 状态样式
			"site.sysLogText",     // 状态文案（连续 N 次 / 恢复）
			"site.sysLogTime(l)",  // 时间列（优先 timeUnix，按浏览器时区展示）
			"l.msg",               // 说明列
			"l.monitorName",       // 探针列
			"连续第 N 次",             // 文案里说明连续性
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s 缺少 %q", page, want)
			}
		}
	}
}

// 前端取数与渲染的方法/字段必须齐全，且接口路径正确。
func TestSystemLogFrontendWiring(t *testing.T) {
	jsBody, err := os.ReadFile("../static/js/public.js")
	if err != nil {
		t.Fatalf("读取 public.js 失败: %v", err)
	}
	js := string(jsBody)

	for _, want := range []string{
		"/api/website/syslog/", // 接口路径
		"systemLogs:",          // 数据字段
		"loadSystemLogs:",      // 取数方法
		"sysLogClass:",         // 状态样式
		"sysLogText:",          // 状态文案
		"item.recovery",        // 恢复标记
		"item.streak",          // 连续次数
	} {
		if !strings.Contains(js, want) {
			t.Errorf("public.js 缺少 %q（系统日志前端接线不完整）", want)
		}
	}

	// 切换标签页时必须触发取数
	if !strings.Contains(js, "tab === 'syslog'") {
		t.Error("switchTab 未处理 syslog 标签页")
	}
}
