package udpServer

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// 正文关键词告警端到端：走真实 UDP 上报入口。
// 关键口径：不改变站点可用性状态、走二级报警通道（连续 N 次确认）、报警里带命中词与片段。
func TestMonitorRseKeywordAlertPipeline(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-keyword"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	var hits int32
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload dao.WebhookPayload
		_ = json.Unmarshal(body, &payload)
		if payload.Event == "alert" {
			atomic.AddInt32(&hits, 1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()

	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	if err := dao.DB.Set(dao.WebSiteTable, hostID, &entity.Website{
		Host: "https://kw.example.com", HostID: hostID,
		WebhookURL: webhook.URL, Created: time.Now().Unix() - 7200,
	}); err != nil {
		t.Fatal(err)
	}
	// 关闭启动宽限，专注验证「连续 N 次确认 + 独立通道」
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		HostID: hostID, HealthFailN: 3, RecoverN: 2, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	metricsJSON := `{"ttfbMs":80,"totalMs":120,"contentType":"text/html",` +
		`"keyword":{"word":"数据库错误","snippet":"数据库错误 请联系管理员","count":1,"source":"html"}}`

	// 关键词命中日志：UriType=Health（探针在 Health 阶段发现），LogType=Alert
	line := buildLine("Alert", hostID, "Health", "https://kw.example.com", 200, 120,
		"页面正文命中敏感词「数据库错误」，片段：数据库错误 请联系管理员", "keyword", "p1", metricsJSON)

	alertCount := func() int {
		t.Helper()
		list, err := dao.NewAlert().GetList()
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	waitHits := func(want int32, timeout time.Duration) int32 {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if atomic.LoadInt32(&hits) >= want {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond)
		return atomic.LoadInt32(&hits)
	}

	// 1. 前两次命中不报警（连续 N=3 才确认）
	for i := 0; i < 2; i++ {
		MonitorRse(nil, client(), line)
	}
	if n := alertCount(); n != 0 {
		t.Fatalf("未达确认次数不应报警，实际 %d 条", n)
	}

	// 2. 第三次命中 → 1 条 keyword 报警 + 1 次通知
	MonitorRse(nil, client(), line)
	if n := alertCount(); n != 1 {
		t.Fatalf("连续 3 次应写 1 条报警，实际 %d 条", n)
	}
	if h := waitHits(1, 3*time.Second); h != 1 {
		t.Fatalf("应发 1 次通知，实际 %d", h)
	}

	alerts, err := dao.NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if alerts[0].AlertType != "keyword" {
		t.Fatalf("报警类型应为 keyword: %+v", alerts[0])
	}
	if alerts[0].Keyword != "数据库错误" {
		t.Fatalf("报警应记录命中词: %+v", alerts[0])
	}
	if alerts[0].KeywordSnippet == "" {
		t.Fatalf("报警应记录命中片段: %+v", alerts[0])
	}
	if alerts[0].ConfirmCount != 3 {
		t.Fatalf("报警应记录确认次数: %+v", alerts[0])
	}

	// 3. 关键口径：站点可用性状态不受影响（页面是 200 正常的错误页）
	statuses, err := dao.GetMonitorStatuses()
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 0 {
		t.Fatalf("关键词告警不应写站点状态表: %+v", statuses)
	}

	// 4. 探针上报时间仍要被记录（否则内置探针会误判外部探针失联）
	if got := dao.LastHealthReport(hostID, "p1"); got <= 0 {
		t.Fatal("关键词告警也应记录探针上报时间")
	}
}

// 关键词报警与状态码报警的状态键隔离：同一 URI 上两者互不影响。
func TestKeywordAlertStateIsolation(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-keyword-iso"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		HostID: hostID, HealthFailN: 3, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	codeLine := buildLine("Alert", hostID, "Health", "https://kw2.example.com", 503, 90,
		"请求失败，状态码:503", "code", "p1", "{}")
	kwLine := buildLine("Alert", hostID, "Health", "https://kw2.example.com", 200, 90,
		"页面正文命中敏感词「系统异常」", "keyword", "p1", `{"keyword":{"word":"系统异常"}}`)

	// 两者交替上报：各自的确认计数独立累计，互不重置
	for i := 0; i < 2; i++ {
		MonitorRse(nil, client(), codeLine)
		MonitorRse(nil, client(), kwLine)
	}

	// 第 3 次 code → 走 Health 通道，打开站点报警
	MonitorRse(nil, client(), codeLine)
	statuses, _ := dao.GetMonitorStatuses()
	if len(statuses) != 1 || statuses[0].State != 2 {
		t.Fatalf("状态码报警应改变站点状态: %+v", statuses)
	}

	// 第 3 次 keyword → 走二级通道，写 keyword 报警但不再改变状态
	MonitorRse(nil, client(), kwLine)
	alerts, _ := dao.NewAlert().GetList()
	var kw, code int
	for _, a := range alerts {
		switch a.AlertType {
		case "keyword":
			kw++
		case "code":
			code++
		}
	}
	if kw != 1 {
		t.Fatalf("应有 1 条 keyword 报警，实际 %d（全部 %d）", kw, len(alerts))
	}
	if code > 1 {
		t.Fatalf("状态码报警不应重复: %d", code)
	}
}

// passed 日志要能复位关键词确认计数（页面恢复正常后不再累计）。
func TestKeywordPassedResetsCounter(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-keyword-reset"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		HostID: hostID, HealthFailN: 3, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	kwLine := buildLine("Alert", hostID, "Health", "https://kw3.example.com", 200, 90,
		"页面正文命中敏感词「系统异常」", "keyword", "p1", `{"keyword":{"word":"系统异常"}}`)
	passLine := buildLine("Info", hostID, "Health", "https://kw3.example.com", 200, 80,
		"passed", "", "p1", "{}")

	MonitorRse(nil, client(), kwLine)
	MonitorRse(nil, client(), kwLine)
	MonitorRse(nil, client(), passLine) // 恢复一次：连续计数清零
	MonitorRse(nil, client(), kwLine)
	MonitorRse(nil, client(), kwLine)

	alerts, _ := dao.NewAlert().GetList()
	if len(alerts) != 0 {
		t.Fatalf("中间恢复过，不应凑成连续 3 次: %+v", alerts)
	}
}
