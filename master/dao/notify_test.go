package dao

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func setupNotifyDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_notify_test.db"
	_ = os.Remove(dbPath)
	if DB.Conn != nil {
		DB.Close()
	}
	DB.Path = dbPath
	DB.Init()
	t.Cleanup(func() {
		DB.Close()
		_ = os.Remove(dbPath)
	})
}

func clearNotifyPending() {
	notifyPendingMu.Lock()
	for k := range notifyPending {
		delete(notifyPending, k)
	}
	notifyPendingMu.Unlock()
}

func TestNotifyDelayBackoff(t *testing.T) {
	if got := notifyDelay(1); got != 30*time.Second {
		t.Fatalf("第 1 次重试延迟=%v want 30s", got)
	}
	if got := notifyDelay(2); got != 60*time.Second {
		t.Fatalf("第 2 次重试延迟=%v want 60s", got)
	}
	if got := notifyDelay(8); got != notifyRetryMax {
		t.Fatalf("多次重试应封顶 %v，实际 %v", notifyRetryMax, got)
	}
	if got := notifyDelay(0); got != 30*time.Second {
		t.Fatalf("非法 attempt 应退回 30s，实际 %v", got)
	}
}

func TestNotifyTargetSummary(t *testing.T) {
	if got := notifyTargetSummaryMail("a@example.com;b@test.cn"); got != "a***@example.com;b***@test.cn" {
		t.Fatalf("邮件目标脱敏异常: %q", got)
	}
	long := "https://example.com/" + strings.Repeat("x", 120)
	got := notifyTargetSummaryWebhook(long)
	if len([]rune(got)) > 110 || !strings.HasSuffix(got, "...") {
		t.Fatalf("长 Webhook 地址应截断: %q", got)
	}
}

func TestNotifyRecordCRUDAndStats(t *testing.T) {
	setupNotifyDB(t)

	success := &entity.NotifyRecord{Channel: entity.NotifyChannelMail, Event: "alert", HostID: "h1", Host: "https://a.com", Target: "a***@example.com", Title: "t"}
	if err := notifyCreate(success); err != nil {
		t.Fatal(err)
	}
	success.Status = entity.NotifyStatusSuccess
	success.Attempt = 1
	if err := UpdateNotifyRecord(success); err != nil {
		t.Fatal(err)
	}

	failed := &entity.NotifyRecord{Channel: entity.NotifyChannelWebhook, Event: "alert", HostID: "h2", Host: "https://b.com", Target: "https://hook.example/x"}
	if err := notifyCreate(failed); err != nil {
		t.Fatal(err)
	}
	failed.Status = entity.NotifyStatusFailed
	failed.Attempt = 3
	failed.LastError = "HTTP 500"
	if err := UpdateNotifyRecord(failed); err != nil {
		t.Fatal(err)
	}

	page, err := ListNotifyRecords(NotifyFilter{Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Summary.Total != 2 || page.Summary.Success != 1 || page.Summary.Failed != 1 {
		t.Fatalf("统计异常: %+v", page.Summary)
	}
	if page.Summary.Mail != 1 || page.Summary.Webhook != 1 {
		t.Fatalf("渠道统计异常: %+v", page.Summary)
	}

	wh, err := ListNotifyRecords(NotifyFilter{Channel: entity.NotifyChannelWebhook, Page: 1, Size: 10})
	if err != nil || wh.Total != 1 || wh.List[0].HostID != "h2" {
		t.Fatalf("渠道筛选异常: %+v err=%v", wh, err)
	}

	kw, err := ListNotifyRecords(NotifyFilter{Kw: "500", Page: 1, Size: 10})
	if err != nil || kw.Total != 1 {
		t.Fatalf("关键字筛选异常: %+v err=%v", kw, err)
	}
}

func TestNotifyDeliveryRetryThenSuccess(t *testing.T) {
	setupNotifyDB(t)
	clearNotifyPending()
	allowPrivateForTest(t)

	var attempts int32
	var statuses []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		statuses = append(statuses, int(n))
		if n == 1 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	rec := &entity.NotifyRecord{
		Channel: entity.NotifyChannelWebhook, Event: "alert", Host: "https://a.com",
		Target: "hook", URL: srv.URL, Method: http.MethodPost, ContentType: "application/json",
		Body: `{"msg":"hi"}`, MaxTry: 2,
	}
	if err := notifyCreate(rec); err != nil {
		t.Fatal(err)
	}

	// 第一次投递应失败并进入 pending
	deliverNotifyRecord(rec.ID)
	got, err := GetNotifyRecord(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != entity.NotifyStatusPending || got.Attempt != 1 || got.LastError == "" {
		t.Fatalf("首次失败后的状态异常: %+v", got)
	}
	if got.HTTPCode != http.StatusInternalServerError {
		t.Fatalf("HTTP 状态码未记录: %+v", got)
	}

	// 第二次（手动重试路径）应成功
	if err := ManualRetryNotify(rec.ID); err != nil {
		t.Fatalf("手动重试失败: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, _ = GetNotifyRecord(rec.ID)
		if got.Status == entity.NotifyStatusSuccess {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got.Status != entity.NotifyStatusSuccess {
		t.Fatalf("重试后应成功: %+v", got)
	}
	if got.Attempt != 2 || got.LastError != "" {
		t.Fatalf("成功后状态异常: %+v", got)
	}
	if atomic.LoadInt32(&attempts) < 2 {
		t.Fatalf("接收端应收到至少 2 次请求，实际 %d", attempts)
	}
}

func TestNotifyDeliveryExhausted(t *testing.T) {
	setupNotifyDB(t)
	clearNotifyPending()
	allowPrivateForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "always down", http.StatusBadGateway)
	}))
	defer srv.Close()

	rec := &entity.NotifyRecord{
		Channel: entity.NotifyChannelWebhook, Event: "alert",
		URL: srv.URL, Method: http.MethodPost, Body: `{"msg":"x"}`, MaxTry: 2,
	}
	if err := notifyCreate(rec); err != nil {
		t.Fatal(err)
	}

	// 直接调投递两次（不等待真实退避），第二次达到 MaxTry 后应标记 failed
	deliverNotifyRecord(rec.ID)
	got, _ := GetNotifyRecord(rec.ID)
	if got.Status != entity.NotifyStatusPending {
		t.Fatalf("首次失败应 pending: %+v", got)
	}
	deliverNotifyRecord(rec.ID)
	got, _ = GetNotifyRecord(rec.ID)
	if got.Status != entity.NotifyStatusFailed || got.Attempt != 2 || got.FinishedAt <= 0 {
		t.Fatalf("重试耗尽应 failed: %+v", got)
	}
	if got.LastError == "" {
		t.Fatalf("失败原因应保留: %+v", got)
	}
}

func TestNotifyManualRetrySuccessNoop(t *testing.T) {
	setupNotifyDB(t)

	rec := &entity.NotifyRecord{Channel: entity.NotifyChannelMail, Event: "test", Status: entity.NotifyStatusSuccess, Attempt: 1}
	if err := notifyCreate(rec); err != nil {
		t.Fatal(err)
	}
	rec.Status = entity.NotifyStatusSuccess
	if err := UpdateNotifyRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := ManualRetryNotify(rec.ID); err == nil {
		t.Fatal("已成功的记录不应允许重试")
	}
	if err := ManualRetryNotify("not-exists"); err == nil {
		t.Fatal("不存在的记录应报错")
	}
}

func TestClearFinishedAndPurgeNotifyRecords(t *testing.T) {
	setupNotifyDB(t)

	oldDone := &entity.NotifyRecord{Channel: entity.NotifyChannelMail, Status: entity.NotifyStatusSuccess}
	if err := notifyCreate(oldDone); err != nil {
		t.Fatal(err)
	}
	oldDone.Status = entity.NotifyStatusSuccess
	oldDone.CreatedAt = time.Now().AddDate(0, 0, -40).Unix()
	if err := UpdateNotifyRecord(oldDone); err != nil {
		t.Fatal(err)
	}

	pending := &entity.NotifyRecord{Channel: entity.NotifyChannelWebhook, Status: entity.NotifyStatusPending, NextRetry: time.Now().Add(time.Minute).Unix()}
	if err := notifyCreate(pending); err != nil {
		t.Fatal(err)
	}

	n, err := PurgeOldNotifyRecords(30)
	if err != nil || n != 1 {
		t.Fatalf("按时间清理异常: n=%d err=%v", n, err)
	}
	if _, err := GetNotifyRecord(pending.ID); err != nil {
		t.Fatalf("pending 记录不应被按时间清理: %v", err)
	}

	n, err = ClearFinishedNotifyRecords()
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("已结束记录已被清理，剩余应为 0 条，实际 %d", n)
	}
}

func TestNotifyAlertDeliveryCreatesMailRecord(t *testing.T) {
	setupNotifyDB(t)
	clearNotifyPending()
	SetConfigSecret("notify-test-secret")
	t.Cleanup(func() { SetConfigSecret("") })

	// 配置一个不可达的 SMTP：记录应创建、投递失败并进入待重试
	if err := NewMail().SetMail(&entity.Mail{
		Host: "127.0.0.1", Port: 1, From: "alert@example.com",
		AuthCode: "secret", ToList: "ops@example.com", Open: true,
	}); err != nil {
		t.Fatal(err)
	}

	alert := &entity.AlertData{AlertId: "a-mail", HostId: "h1", Host: "https://a.com", Msg: "请求超时", AlertType: "timeout"}
	ids := NotifyAlertDelivery(alert, "alert", "监测报警通知!", "<p>报警</p>")
	if len(ids) != 1 {
		t.Fatalf("应创建 1 条邮件记录，实际 %d", len(ids))
	}

	deadline := time.Now().Add(5 * time.Second)
	var rec *entity.NotifyRecord
	for time.Now().Before(deadline) {
		rec, _ = GetNotifyRecord(ids[0])
		if rec != nil && rec.Attempt >= 1 && rec.Status != entity.NotifyStatusPending {
			break
		}
		if rec != nil && rec.Attempt >= 1 && rec.LastError != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rec == nil {
		t.Fatal("邮件记录未创建")
	}
	if rec.Channel != entity.NotifyChannelMail || rec.Title == "" || rec.Body == "" {
		t.Fatalf("邮件记录字段异常: %+v", rec)
	}
	if rec.Target == "" || strings.Contains(rec.Target, "ops@example.com") {
		t.Fatalf("收件人应脱敏: %q", rec.Target)
	}
	if rec.Attempt < 1 || rec.LastError == "" {
		t.Fatalf("不可达 SMTP 应记录失败原因: %+v", rec)
	}
	if rec.Status != entity.NotifyStatusPending && rec.Status != entity.NotifyStatusFailed {
		t.Fatalf("失败后应进入重试或最终失败: %+v", rec)
	}
}

func TestNotifyAlertDeliveryCreatesRecords(t *testing.T) {
	setupNotifyDB(t)
	clearNotifyPending()
	allowPrivateForTest(t)

	// Webhook 用本地 mock 接收端，验证记录被创建且能送达
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`ok`))
	}))
	defer srv.Close()

	if err := DB.Set(WebhookTable, WebhookConfKeyName, &entity.Webhook{URL: srv.URL, Open: true}); err != nil {
		t.Fatal(err)
	}

	alert := &entity.AlertData{
		AlertId: "a1", HostId: "h1", Host: "https://a.com", Msg: "请求超时", AlertType: "timeout",
	}
	ids := NotifyAlertDelivery(alert, "alert", "监测报警通知!", "<p>报警</p>")
	if len(ids) != 1 {
		t.Fatalf("邮件未配置时应只创建 Webhook 记录，实际 %d", len(ids))
	}

	deadline := time.Now().Add(3 * time.Second)
	var rec *entity.NotifyRecord
	for time.Now().Before(deadline) {
		rec, _ = GetNotifyRecord(ids[0])
		if rec != nil && rec.Status == entity.NotifyStatusSuccess {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rec == nil || rec.Status != entity.NotifyStatusSuccess {
		t.Fatalf("Webhook 记录未送达: %+v", rec)
	}
	if rec.Channel != entity.NotifyChannelWebhook || rec.Event != "alert" || rec.Host != "https://a.com" {
		t.Fatalf("记录字段异常: %+v", rec)
	}
	if rec.Body == "" || !strings.Contains(rec.Body, "请求超时") {
		t.Fatalf("记录应保存已渲染请求体: %+v", rec)
	}
	if rec.Target == "" || rec.URL != srv.URL {
		t.Fatalf("记录目标/地址异常: %+v", rec)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("接收端应收到 1 次请求，实际 %d", hits)
	}

	// 记录可被 JSON 序列化（页面/接口依赖）
	if _, err := json.Marshal(rec); err != nil {
		t.Fatalf("记录序列化失败: %v", err)
	}
}
