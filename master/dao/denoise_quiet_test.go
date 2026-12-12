package dao

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/master/entity"
)

// 抖动窗口内的重复异常：写报警记录（带 RepeatCount），但不触发 Webhook。
func TestAddAlertQuietSkipsWebhook(t *testing.T) {
	allowPrivateForTest(t)
	cleanup := initWebhookTestDB(t, "_webhook_quiet_test")
	defer cleanup()

	got := make(chan WebhookPayload, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload WebhookPayload
		_ = json.Unmarshal(body, &payload)
		got <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if err := DB.Set(WebSiteTable, "h1", &entity.Website{
		Host: "https://site.example.com", HostID: "h1", WebhookURL: srv.URL,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 正常报警：应触发 Webhook，记录写入
	AddAlert(&entity.MonitorLog{
		LogType: "Alert", Time: "2026-12-12 10:00:00",
		HostId: "h1", Host: "https://site.example.com",
		UriType: "Health", Uri: "https://site.example.com", UriCode: 500, UriMs: 100,
		Msg: "请求失败，状态码:500", AlertType: "code", MonitorName: "p1",
		ConfirmCount: 3,
	})
	select {
	case payload := <-got:
		if payload.Event != "alert" {
			t.Fatalf("报警事件异常: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("正常报警应触发 Webhook")
	}

	// 2. 抖动静默报警：写记录、不触发 Webhook
	AddAlertQuiet(&entity.MonitorLog{
		LogType: "Alert", Time: "2026-12-12 10:05:00",
		HostId: "h1", Host: "https://site.example.com",
		UriType: "Health", Uri: "https://site.example.com", UriCode: 500, UriMs: 100,
		Msg: "请求失败，状态码:500", AlertType: "code", MonitorName: "p1",
		ConfirmCount: 3, RepeatCount: 1,
	})
	select {
	case payload := <-got:
		t.Fatalf("静默报警不应触发 Webhook: %+v", payload)
	case <-time.After(500 * time.Millisecond):
		// 预期：没有任何回调
	}

	// 3. 两条记录都应在报警表里，且静默那条带 RepeatCount
	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("应有 2 条报警记录（含静默记录），实际 %d", len(list))
	}
	var quiet *entity.AlertData
	for _, a := range list {
		if a.RepeatCount > 0 {
			quiet = a
		}
	}
	if quiet == nil || quiet.RepeatCount != 1 || quiet.ConfirmCount != 3 {
		t.Fatalf("静默记录缺少确认/重复次数: %+v", list)
	}
}
