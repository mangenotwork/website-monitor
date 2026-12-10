package dao

import (
	"testing"

	"website-monitor/master/entity"
)

// Random 阶段的报警必须保留具体 URL：页面/邮件/Webhook 都要能说清“是哪条链接 404”。
func TestAddAlertKeepsRandomUri(t *testing.T) {
	withTempDB(t, "./_alert_uri_test.db")

	mLog := &entity.MonitorLog{
		LogType: "Alert", Time: "2026-12-09 17:34:53",
		HostId: "h-uri", Host: "https://example.com",
		UriType: "Random", Uri: "https://example.com/broken-page",
		UriCode: 404, UriMs: 146,
		Msg: "请求失败，状态码:404", AlertType: "code",
	}
	AddAlert(mLog)

	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("应写入 1 条报警，实际 %d", len(list))
	}
	if list[0].Uri != "https://example.com/broken-page" {
		t.Fatalf("报警 Uri 丢失: %+v", list[0])
	}
	if list[0].UriType != "Random" || list[0].UriCode != 404 || list[0].UriMs != 146 {
		t.Fatalf("报警字段异常: %+v", list[0])
	}

	// 详情接口（按 alertId 读）也要带 URI
	detail, err := NewAlert().Get(list[0].AlertId)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Uri != "https://example.com/broken-page" {
		t.Fatalf("详情 Uri 丢失: %+v", detail)
	}
}

// 恢复记录同样保留 URI，便于对照是哪条链路恢复。
func TestAddRecoveryAlertKeepsUri(t *testing.T) {
	withTempDB(t, "./_alert_recovery_uri_test.db")

	AddRecoveryAlert(&entity.MonitorLog{
		HostId: "h-recover", Host: "https://example.com",
		UriType: "Health", Uri: "https://example.com/", UriCode: 200, UriMs: 88,
		MonitorName: "node1",
	})

	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Uri != "https://example.com/" {
		t.Fatalf("恢复记录 Uri 异常: %+v", list)
	}
}
