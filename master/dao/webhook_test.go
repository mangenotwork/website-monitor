package dao

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func initWebhookTestDB(t *testing.T, name string) func() {
	t.Helper()
	path := "./" + name + ".db"
	_ = os.Remove(path)
	DB.Path = path
	DB.Init()
	return func() {
		DB.Close()
		_ = os.Remove(path)
	}
}

// allowPrivateForTest 允许 Webhook 访问 httptest 的回环地址。
func allowPrivateForTest(t *testing.T) {
	t.Helper()
	SetAllowPrivateTargets(true)
	t.Cleanup(func() { SetAllowPrivateTargets(false) })
}

func TestCheckWebhookTargetBlocksPrivate(t *testing.T) {
	SetAllowPrivateTargets(false)
	if err := CheckWebhookTarget("http://127.0.0.1:9000/hook"); err == nil {
		t.Fatal("默认配置下回环地址应被拒绝")
	}
	if err := CheckWebhookTarget("http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("云元数据地址应始终被拒绝")
	}

	SetAllowPrivateTargets(true)
	t.Cleanup(func() { SetAllowPrivateTargets(false) })
	if err := CheckWebhookTarget("http://127.0.0.1:9000/hook"); err != nil {
		t.Fatalf("开启 allowPrivateTargets 后回环地址应允许: %v", err)
	}
}

func TestValidateWebhookURL(t *testing.T) {
	cases := []struct {
		url string
		ok  bool
	}{
		{"", true},
		{"https://example.com/hook", true},
		{"http://127.0.0.1:9000/hook", true},
		{"ftp://example.com", false},
		{"example.com", false},
		{"https://", false},
	}
	for _, c := range cases {
		err := ValidateWebhookURL(c.url)
		if c.ok && err != nil {
			t.Fatalf("%q 应通过校验: %v", c.url, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("%q 应校验失败", c.url)
		}
	}
}

func TestWebhookConfigSetGet(t *testing.T) {
	allowPrivateForTest(t)
	cleanup := initWebhookTestDB(t, "_webhook_conf_test")
	defer cleanup()

	dao := NewWebhook()
	if err := dao.Check(&entity.Webhook{Open: true}); err == nil {
		t.Fatal("开启 Webhook 但 URL 为空时应报错")
	}
	if err := dao.Check(&entity.Webhook{URL: "ftp://example.com"}); err == nil {
		t.Fatal("非 http/https 地址应报错")
	}

	cfg := &entity.Webhook{URL: "  http://127.0.0.1:9000/hook  ", Open: true}
	if err := dao.Check(cfg); err != nil {
		t.Fatal(err)
	}
	if err := dao.Set(cfg); err != nil {
		t.Fatal(err)
	}

	got, err := dao.Get()
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "http://127.0.0.1:9000/hook" || !got.Open {
		t.Fatalf("配置读取异常: %+v", got)
	}
	if !dao.IsOpen() {
		t.Fatal("配置应处于开启状态")
	}

	if err := dao.Set(&entity.Webhook{URL: "http://127.0.0.1:9000/hook", Open: false}); err != nil {
		t.Fatal(err)
	}
	if dao.IsOpen() {
		t.Fatal("关闭后 IsOpen 应为 false")
	}
}

func TestWebhookSendSync(t *testing.T) {
	allowPrivateForTest(t)
	var got WebhookPayload
	headerEvent := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s want POST", r.Method)
		}
		headerEvent = r.Header.Get("X-WM-Event")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("payload json: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	alert := &entity.AlertData{
		AlertId: "a1", HostId: "h1", Host: "https://example.com",
		AlertType: "timeout", Date: "2026-12-04 10:00:00",
		Uri: "https://example.com", UriCode: 0, UriMs: 0,
		UriType: "Health", Msg: "请求超时", MonitorName: "node2",
	}
	payload, err := json.Marshal(buildWebhookPayload(alert, "alert", "site"))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewWebhook().SendSync(srv.URL, payload); err != nil {
		t.Fatal(err)
	}

	if headerEvent != "alert" {
		t.Fatalf("X-WM-Event=%q", headerEvent)
	}
	if got.Event != "alert" || got.Scope != "site" || got.Host != alert.Host ||
		got.Msg != alert.Msg || got.AlertType != "timeout" || got.Source != "website-monitor" {
		t.Fatalf("payload 异常: %+v", got)
	}
}

func TestWebhookSendSyncErrorStatus(t *testing.T) {
	allowPrivateForTest(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("webhook error"))
	}))
	defer srv.Close()

	err := NewWebhook().SendSync(srv.URL, []byte(`{"event":"test"}`))
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("非 2xx 应返回错误，got=%v", err)
	}
}

func TestAddAlertTriggersSiteWebhook(t *testing.T) {
	allowPrivateForTest(t)
	cleanup := initWebhookTestDB(t, "_webhook_alert_test")
	defer cleanup()

	got := make(chan WebhookPayload, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload WebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("payload json: %v", err)
		}
		got <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if err := DB.Set(WebSiteTable, "h1", &entity.Website{
		Host: "https://site.example.com", HostID: "h1", WebhookURL: srv.URL,
	}); err != nil {
		t.Fatal(err)
	}

	AddAlert(&entity.MonitorLog{
		LogType: "Alert", Time: "2026-12-04 11:00:00",
		HostId: "h1", Host: "https://site.example.com",
		UriType: "Health", Uri: "https://site.example.com", UriCode: 500, UriMs: 100,
		Msg: "请求失败，状态码:500", AlertType: "code", MonitorName: "node2",
	})

	select {
	case payload := <-got:
		if payload.Event != "alert" || payload.Scope != "site" || payload.HostID != "h1" ||
			payload.AlertType != "code" || payload.UriCode != 500 {
			t.Fatalf("报警 Webhook payload 异常: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("报警后没有调用站点级 Webhook")
	}
}

func TestAddRecoveryAlertTriggersWebhook(t *testing.T) {
	allowPrivateForTest(t)
	cleanup := initWebhookTestDB(t, "_webhook_recovery_test")
	defer cleanup()

	got := make(chan WebhookPayload, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload WebhookPayload
		_ = json.Unmarshal(body, &payload)
		got <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if err := NewWebhook().Set(&entity.Webhook{URL: srv.URL, Open: true}); err != nil {
		t.Fatal(err)
	}

	AddRecoveryAlert(&entity.MonitorLog{
		Time:   "2026-12-04 11:10:00",
		HostId: "h2", Host: "https://other.example.com",
		UriType: "Health", Uri: "https://other.example.com", UriCode: 200, UriMs: 80,
		Msg: "passed", MonitorName: "node2",
	})

	select {
	case payload := <-got:
		if payload.Event != "recovery" || payload.Scope != "global" || payload.HostID != "h2" {
			t.Fatalf("恢复 Webhook payload 异常: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("恢复后没有调用全局 Webhook")
	}
}

func TestResolveWebhookSiteOverridesGlobal(t *testing.T) {
	cleanup := initWebhookTestDB(t, "_webhook_resolve_test")
	defer cleanup()

	if err := NewWebhook().Set(&entity.Webhook{
		URL: "https://global.example.com/hook", Open: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(WebSiteTable, "h1", &entity.Website{
		Host: "https://site.example.com", HostID: "h1",
		WebhookURL: "https://site.example.com/hook",
	}); err != nil {
		t.Fatal(err)
	}

	url, scope := resolveWebhookURL("h1")
	if url != "https://site.example.com/hook" || scope != "site" {
		t.Fatalf("站点级 Webhook 应优先: url=%q scope=%q", url, scope)
	}

	// 站点未配置时回退到全局
	if err := DB.Set(WebSiteTable, "h2", &entity.Website{
		Host: "https://other.example.com", HostID: "h2",
	}); err != nil {
		t.Fatal(err)
	}
	url, scope = resolveWebhookURL("h2")
	if url != "https://global.example.com/hook" || scope != "global" {
		t.Fatalf("应回退到全局 Webhook: url=%q scope=%q", url, scope)
	}

	// 全局关闭后不再发送
	if err := NewWebhook().Set(&entity.Webhook{
		URL: "https://global.example.com/hook", Open: false,
	}); err != nil {
		t.Fatal(err)
	}
	url, scope = resolveWebhookURL("h2")
	if url != "" || scope != "" {
		t.Fatalf("全局关闭后不应有地址: url=%q scope=%q", url, scope)
	}
}
