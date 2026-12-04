package dao

import (
	"strings"
	"testing"

	"website-monitor/master/entity"
)

func sampleAlertLog() *entity.MonitorLog {
	return &entity.MonitorLog{
		Time: "2026-12-05 10:00:00", Host: "https://a.com", Uri: "https://a.com/x",
		UriCode: 503, UriMs: 1200, Msg: "请求失败，状态码:503",
		ContrastUri: "https://www.baidu.com", ContrastUriMs: 50, Ping: "223.5.5.5", PingMs: 6,
		MonitorName: "p1", MonitorIP: "1.2.3.4", MonitorAddr: "中国 四川",
	}
}

func TestNewAlertBodyContainsFields(t *testing.T) {
	html := NewAlertBody(sampleAlertLog())

	for _, want := range []string{
		"https://a.com", "https://a.com/x", "503", "1200ms",
		"请求失败，状态码:503", "223.5.5.5", "p1", "中国 四川",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("邮件正文缺少 %q", want)
		}
	}
	if !strings.Contains(html, "<table") || !strings.Contains(html, "<thead>") {
		t.Error("邮件正文缺少表格结构")
	}
}

// 报警内容来自站点/探针，属于不可信输入，必须做 HTML 转义，
// 否则消息里的 </td><script> 会破坏邮件结构。
func TestAlertBodyEscapesHTML(t *testing.T) {
	m := sampleAlertLog()
	m.Msg = `<script>alert(1)</script>`
	m.Uri = `https://a.com/x?a=1&b=2`

	html := NewAlertBody(m)
	if strings.Contains(html, "<script>") {
		t.Fatalf("Msg 未转义，邮件中存在可执行脚本: %s", html)
	}
	if !strings.Contains(html, "&lt;script&gt;") {
		t.Errorf("Msg 应转义为 &lt;script&gt;")
	}
	// & 也要转义，否则 URL 参数会被浏览器解析成实体
	if strings.Contains(html, "a=1&b=2") {
		t.Errorf("URL 中的 & 未转义: %s", html)
	}
}

func TestNewAlertBodyAtList(t *testing.T) {
	if _, err := NewAlertBodyAtList(nil); err == nil {
		t.Fatal("空列表应返回错误")
	}

	a := sampleAlertLog()
	b := sampleAlertLog()
	b.Host = "https://b.com"
	b.Uri = "https://b.com/y"

	html, err := NewAlertBodyAtList([]*entity.MonitorLog{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if c := strings.Count(html, "<tr><td>"); c != 2 {
		t.Fatalf("应生成 2 行报警，实际 %d", c)
	}
	if !strings.Contains(html, "https://b.com/y") {
		t.Error("缺少第二条报警")
	}
}
