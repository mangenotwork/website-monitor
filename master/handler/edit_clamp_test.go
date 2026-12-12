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

func withEditDB(t *testing.T, path string) {
	t.Helper()
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	_ = os.Remove(path)
	dao.DB.Path = path
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(path)
	})
}

// 「监测设置」保存时，越界数值不再被打回，而是收敛后成功保存，并在消息里说明修正项。
func TestWebsiteEditSavesWithClampedValues(t *testing.T) {
	withEditDB(t, "./_handler_edit_clamp_test.db")
	gin.SetMode(gin.TestMode)

	// 直接写库创建站点：dao.Add 会做可达性校验，这里只验证保存时的数值收敛
	const hostID = "h-clamp"
	if err := dao.DB.Set(dao.WebSiteTable, hostID, &entity.Website{
		Host: "https://clamp.example.com", HostID: hostID, MonitorRate: 30, Created: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		Host: "https://clamp.example.com", HostID: hostID,
		WebsiteSlowResponseTime: 3000, WebsiteSlowResponseCount: 3, SSLCertificateExpire: 14,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebsiteScanCheckUpTable, hostID, &entity.WebsiteScanCheckUp{
		Host: "https://clamp.example.com", HostID: hostID,
	}); err != nil {
		t.Fatal(err)
	}

	// 各字段故意越界：慢响应 10ms、扫描深度 9、确认次数 999、命中阈值 50
	body := `{
		"host":"https://clamp.example.com",
		"monitorRate":30,
		"contrastTime":2500,
		"pingTime":1500,
		"uriDepth":9,
		"scanRate":6,
		"websiteSlowResponseTime":10,
		"websiteSlowResponseCount":999,
		"SSLCertificateExpire":4000,
		"healthFailN":999,
		"recoverN":99,
		"warmupSec":9999,
		"flapWindowSec":99999,
		"keywordMinHits":50
	}`

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/website/edit/h-clamp", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "hostId", Value: "h-clamp"}}

	WebsiteEdit(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 {
		t.Fatalf("越界值不应导致保存失败: %s", w.Body.String())
	}
	if !strings.Contains(reply.Msg, "已自动修正") {
		t.Fatalf("保存消息应提示被修正的项: %q", reply.Msg)
	}

	// 规则已按收敛后的值落库
	rule, err := dao.NewWebsite().GetAlarmRule("h-clamp")
	if err != nil {
		t.Fatal(err)
	}
	if rule.WebsiteSlowResponseTime != 100 ||
		rule.WebsiteSlowResponseCount != 100 ||
		rule.SSLCertificateExpire != 3650 ||
		rule.HealthFailN != 100 ||
		rule.RecoverN != 10 ||
		rule.WarmupSec != 3600 ||
		rule.FlapWindowSec != 86400 ||
		rule.KeywordMinHits != 20 {
		t.Fatalf("收敛后的规则异常: %+v", rule)
	}

	check, err := dao.NewWebsite().GetConfScanCheckUp("h-clamp")
	if err != nil {
		t.Fatal(err)
	}
	if check.ScanDepth != 5 {
		t.Fatalf("扫描深度应收敛到 5: %d", check.ScanDepth)
	}
}

// host 为空这类输入仍然要报错（不能被静默接受）。
func TestWebsiteEditRejectsEmptyHost(t *testing.T) {
	withEditDB(t, "./_handler_edit_host_test.db")
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/website/edit/h1", strings.NewReader(`{"host":""}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "hostId", Value: "h1"}}

	WebsiteEdit(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if reply.Code == 0 {
		t.Fatalf("host 为空应报错: %s", w.Body.String())
	}
}
