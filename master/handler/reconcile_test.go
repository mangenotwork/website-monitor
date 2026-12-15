package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func setupReconcileTestDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_handler_reconcile_test.db"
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

	// 两个站点：h1 带监测点，h2 无监测点
	sites := []*entity.Website{
		{HostID: "h1", Host: "https://a.example", MonitorRate: 15},
		{HostID: "h2", Host: "https://b.example", MonitorRate: 30},
	}
	for _, site := range sites {
		if err := dao.DB.Set(dao.WebSiteTable, site.HostID, site); err != nil {
			t.Fatal(err)
		}
		rule := &entity.WebsiteAlarmRule{HostID: site.HostID, Host: site.Host, WebsiteSlowResponseTime: 3000}
		if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, site.HostID, rule); err != nil {
			t.Fatal(err)
		}
	}
	if err := dao.DB.Set(dao.WebSiteUrlPointTable, "h1",
		&entity.WebSitePoint{HostID: "h1", URL: []string{"https://a.example/p1"}}); err != nil {
		t.Fatal(err)
	}
}

func newReconcileCtx(t *testing.T, payload any) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/data/reconcile", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return &ginHelper.GinCtx{Context: c}, w
}

func expectedVersions(t *testing.T) map[string]string {
	t.Helper()
	versions, err := dao.ExpectedProbeConfigVersions()
	if err != nil {
		t.Fatalf("计算期望版本失败: %v", err)
	}
	return versions
}

func TestProbeReconcileReportHandler(t *testing.T) {
	setupReconcileTestDB(t)
	expected := expectedVersions(t)
	if len(expected) != 2 {
		t.Fatalf("期望版本数量异常: %+v", expected)
	}

	report := &dao.ProbeReconcileReport{
		Probe: "p-reconcile", Version: "v0.0.8", At: 1700000000, IntervalSec: 300,
		HostIDs: []string{"h1", "h2"}, Versions: expected,
		Added: 2,
	}
	ctx, w := newReconcileCtx(t, report)
	ProbeReconcileReport(ctx)

	var reply struct {
		Code int `json:"code"`
		Data struct {
			OK     bool   `json:"ok"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 || !reply.Data.OK || reply.Data.Status != dao.ProbeSyncSynced {
		t.Fatalf("一致上报结论异常: %s", w.Body.String())
	}
	if st, ok := dao.GetProbeSyncStatus("p-reconcile"); !ok || st.Status != dao.ProbeSyncSynced {
		t.Fatalf("对账状态未保存: %+v", st)
	}

	// 缺失 h1、多出 h9、h2 版本不对 → drift
	report.Versions = map[string]string{"h2": "bad-version", "h9": "v9"}
	report.HostIDs = []string{"h2", "h9"}
	ctx, w = newReconcileCtx(t, report)
	ProbeReconcileReport(ctx)
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if reply.Data.Status != dao.ProbeSyncDrift {
		t.Fatalf("漂移上报应判定 drift: %s", w.Body.String())
	}
	st, _ := dao.GetProbeSyncStatus("p-reconcile")
	if len(st.Missing) != 1 || st.Missing[0] != "h1" ||
		len(st.Extra) != 1 || st.Extra[0] != "h9" ||
		len(st.VersionMismatch) != 1 || st.VersionMismatch[0] != "h2" {
		t.Fatalf("漂移明细异常: %+v", st)
	}

	// 探针拉取失败
	report.Error = "master HTTP 未就绪"
	ctx, w = newReconcileCtx(t, report)
	ProbeReconcileReport(ctx)
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if reply.Data.Status != dao.ProbeSyncError {
		t.Fatalf("拉取失败应判定 error: %s", w.Body.String())
	}

	// 缺少探针名称
	ctx, w = newReconcileCtx(t, map[string]any{"hostIDs": []string{"h1"}})
	ProbeReconcileReport(ctx)
	if !bytes.Contains(w.Body.Bytes(), []byte("探针名称不能为空")) {
		t.Fatalf("空探针名应报错: %s", w.Body.String())
	}
}

func TestMonitorReconcileEndpointsWithoutUDPServer(t *testing.T) {
	setupReconcileTestDB(t)

	ctx, w := newReconcileCtx(t, map[string]any{})
	ctx.Params = gin.Params{{Key: "name", Value: "node2"}}
	MonitorReconcile(ctx)
	if !bytes.Contains(w.Body.Bytes(), []byte("UDP 服务未启动")) {
		t.Fatalf("UDP 未启动时应返回明确错误: %s", w.Body.String())
	}

	ctx, w = newReconcileCtx(t, map[string]any{})
	MonitorReconcileAll(ctx)
	if !bytes.Contains(w.Body.Bytes(), []byte("UDP 服务未启动")) {
		t.Fatalf("UDP 未启动时应返回明确错误: %s", w.Body.String())
	}
}
