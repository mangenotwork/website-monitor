package handler

import (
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

// 「监测设置」接口必须把降噪参数返回给前端，否则弹窗里改不了。
func TestWebsiteConfReturnsDenoiseFields(t *testing.T) {
	const dbPath = "./_handler_conf_denoise_test.db"
	_ = os.Remove(dbPath)

	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	if err := dao.DB.Set(dao.WebSiteTable, "h1", &entity.Website{
		Host: "https://a.com", HostID: "h1", MonitorRate: 15,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		Host: "https://a.com", HostID: "h1",
		HealthFailN: 5, RecoverN: 3, WarmupSec: 120, FlapWindowSec: 900,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebsiteScanCheckUpTable, "h1", &entity.WebsiteScanCheckUp{
		Host: "https://a.com", HostID: "h1",
	}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/website/conf/h1", nil)
	c.Params = gin.Params{{Key: "hostId", Value: "h1"}}

	WebsiteConf(&ginHelper.GinCtx{Context: c})

	if w.Code != http.StatusOK {
		t.Fatalf("响应状态异常: %d body=%s", w.Code, w.Body.String())
	}

	// 只关心 alarmRule 里的降噪字段是否出现在 JSON 里
	var reply struct {
		Code int `json:"code"`
		Data struct {
			AlarmRule map[string]any `json:"alarmRule"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	rule := reply.Data.AlarmRule
	for _, key := range []string{"healthFailN", "recoverN", "warmupSec", "flapWindowSec"} {
		if _, ok := rule[key]; !ok {
			t.Fatalf("响应缺少降噪字段 %s: %s", key, w.Body.String())
		}
	}
	if rule["healthFailN"].(float64) != 5 || rule["recoverN"].(float64) != 3 ||
		rule["warmupSec"].(float64) != 120 || rule["flapWindowSec"].(float64) != 900 {
		t.Fatalf("降噪字段值异常: %+v", rule)
	}
}

// 老站点字段为 0 时，JSON 也应返回 0（前端负责补默认值展示）。
func TestWebsiteConfOldRuleZeroFields(t *testing.T) {
	const dbPath = "./_handler_conf_denoise_old_test.db"
	_ = os.Remove(dbPath)

	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	if err := dao.DB.Set(dao.WebSiteTable, "h2", &entity.Website{
		Host: "https://b.com", HostID: "h2", MonitorRate: 15,
	}); err != nil {
		t.Fatal(err)
	}
	// 老数据：只有一个慢响应配置
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, "h2", &entity.WebsiteAlarmRule{
		Host: "https://b.com", HostID: "h2",
		WebsiteSlowResponseCount: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebsiteScanCheckUpTable, "h2", &entity.WebsiteScanCheckUp{
		Host: "https://b.com", HostID: "h2",
	}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/website/conf/h2", nil)
	c.Params = gin.Params{{Key: "hostId", Value: "h2"}}

	WebsiteConf(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Data struct {
			AlarmRule map[string]any `json:"alarmRule"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	rule := reply.Data.AlarmRule
	if rule["healthFailN"].(float64) != 0 {
		t.Fatalf("老站点不应被写成默认值: %+v", rule)
	}
	// 老的慢响应次数保持原值
	if rule["websiteSlowResponseCount"].(float64) != 3 {
		t.Fatalf("慢响应次数被改动: %+v", rule)
	}
}
