package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func setupNotifyTestDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_handler_notify_test.db"
	_ = os.Remove(dbPath)
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})
}

func newNotifyCtx(t *testing.T, method, target, id string) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	return &ginHelper.GinCtx{Context: c}, w
}

func TestNotifyListHandler(t *testing.T) {
	setupNotifyTestDB(t)

	mailRec := &entity.NotifyRecord{
		Channel: entity.NotifyChannelMail, Event: "alert", Host: "https://a.com",
		Target: "a***@example.com", Title: "监测报警通知!", Status: entity.NotifyStatusSuccess,
	}
	whRec := &entity.NotifyRecord{
		Channel: entity.NotifyChannelWebhook, Event: "alert", Host: "https://b.com",
		Target: "https://hook.example/x", Status: entity.NotifyStatusFailed, LastError: "HTTP 500",
	}
	// 通过 notifyCreate 生成 ID 与时间戳后直接改状态落库
	ids := daoNewRecords(t, mailRec, whRec)
	_ = ids

	ctx, w := newNotifyCtx(t, http.MethodGet, "/api/notify/list", "")
	NotifyList(ctx)

	var out struct {
		Code int                `json:"code"`
		Data dao.NotifyPageData `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if out.Code != 0 || out.Data.Total != 2 {
		t.Fatalf("列表异常: %s", w.Body.String())
	}
	if out.Data.Summary == nil || out.Data.Summary.Success != 1 || out.Data.Summary.Failed != 1 ||
		out.Data.Summary.Mail != 1 || out.Data.Summary.Webhook != 1 {
		t.Fatalf("统计异常: %+v", out.Data.Summary)
	}

	// 渠道筛选
	ctx, w = newNotifyCtx(t, http.MethodGet, "/api/notify/list?channel=webhook", "")
	NotifyList(ctx)
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Data.Total != 1 || out.Data.List[0].Channel != entity.NotifyChannelWebhook {
		t.Fatalf("渠道筛选异常: %s", w.Body.String())
	}

	// 关键字筛选
	ctx, w = newNotifyCtx(t, http.MethodGet, "/api/notify/list?kw=500", "")
	NotifyList(ctx)
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Data.Total != 1 || out.Data.List[0].LastError != "HTTP 500" {
		t.Fatalf("关键字筛选异常: %s", w.Body.String())
	}
}

// daoNewRecords 用 DAO 创建两条记录并回写期望状态。
func daoNewRecords(t *testing.T, recs ...*entity.NotifyRecord) []string {
	t.Helper()
	ids := make([]string, 0, len(recs))
	for _, rec := range recs {
		// notifyCreate 未导出，借由 NotifyAlertDelivery 之外的路径：直接 DB.Set 生成 ID
		rec.ID = "test-" + rec.Channel
		if err := dao.DB.Set(dao.NotifyRecordTable, rec.ID, rec); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, rec.ID)
	}
	return ids
}

func TestNotifyRetryAndClearHandlers(t *testing.T) {
	setupNotifyTestDB(t)

	rec := &entity.NotifyRecord{
		ID: "failed-1", Channel: entity.NotifyChannelMail, Event: "alert",
		Host: "https://a.com", Status: entity.NotifyStatusFailed, Attempt: 3, MaxTry: 99,
		LastError: "smtp down", CreatedAt: 1,
	}
	if err := dao.DB.Set(dao.NotifyRecordTable, rec.ID, rec); err != nil {
		t.Fatal(err)
	}

	// 详情
	ctx, w := newNotifyCtx(t, http.MethodGet, "/api/notify/info/failed-1", "failed-1")
	NotifyInfo(ctx)
	if !json.Valid(w.Body.Bytes()) || !strings.Contains(w.Body.String(), `"status"`) || !strings.Contains(w.Body.String(), `"failed"`) {
		t.Fatalf("详情接口异常: %s", w.Body.String())
	}

	// 手动重试：邮件未配置时会失败进入重试；接口本身应成功受理
	ctx, w = newNotifyCtx(t, http.MethodPost, "/api/notify/retry/failed-1", "failed-1")
	NotifyRetry(ctx)
	if !json.Valid(w.Body.Bytes()) {
		t.Fatalf("重试接口应返回 JSON: %s", w.Body.String())
	}
	got, err := dao.GetNotifyRecord("failed-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != entity.NotifyStatusPending {
		t.Fatalf("重试后状态应为 pending: %+v", got)
	}

	// 不存在的记录
	ctx, w = newNotifyCtx(t, http.MethodPost, "/api/notify/retry/not-exists", "not-exists")
	NotifyRetry(ctx)
	if !strings.Contains(w.Body.String(), "不存在") {
		t.Fatalf("不存在记录应报错: %s", w.Body.String())
	}

	// 清空已结束记录
	ctx, w = newNotifyCtx(t, http.MethodPost, "/api/notify/clear", "")
	NotifyClear(ctx)
	if !json.Valid(w.Body.Bytes()) {
		t.Fatalf("清空接口应返回 JSON: %s", w.Body.String())
	}
	// pending 记录保留
	if _, err := dao.GetNotifyRecord("failed-1"); err != nil {
		t.Fatalf("pending 记录不应被清空: %v", err)
	}
}

func TestNotifyMetaHandler(t *testing.T) {
	ctx, w := newNotifyCtx(t, http.MethodGet, "/api/notify/meta", "")
	NotifyMeta(ctx)
	var out struct {
		Code int `json:"code"`
		Data struct {
			MaxTry int `json:"maxTry"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Code != 0 {
		t.Fatalf("meta 接口异常: %s", w.Body.String())
	}
	if out.Data.MaxTry != dao.NotifyMaxTry {
		t.Fatalf("最大重试次数=%d want %d", out.Data.MaxTry, dao.NotifyMaxTry)
	}
}
