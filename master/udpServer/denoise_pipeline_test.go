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

// 降噪端到端验证：走真实 UDP 上报入口（MonitorRse）→ 状态机 → 报警表 / 通知。
// 覆盖：启动宽限、连续 N 次确认、连续 M 次恢复、抖动窗口静默。
func TestMonitorRseDenoisePipeline(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-denoise"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	// 站点级 Webhook：用来判断“有没有真的发通知”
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

	// httptest 是回环地址，需要放开内网限制
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	if err := dao.DB.Set(dao.WebSiteTable, hostID, &entity.Website{
		Host: "https://site.example.com", HostID: hostID,
		WebhookURL: webhook.URL, Created: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	alertCount := func() int {
		t.Helper()
		list, err := dao.NewAlert().GetList()
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	webhookHits := func() int32 { return atomic.LoadInt32(&hits) }
	// Webhook 是异步队列发送，这里等一小段时间让通知落定再断言
	waitHits := func(want int32, timeout time.Duration) int32 {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if webhookHits() >= want {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond) // 给多余的误发留出暴露时间
		return webhookHits()
	}

	failLine := func() []byte {
		return buildLine("Alert", hostID, "Health", "https://site.example.com", 503, 900,
			"请求失败，状态码:503", "code", "p1", "{}")
	}
	passLine := func() []byte {
		return buildLine("Info", hostID, "Health", "https://site.example.com", 200, 80,
			"passed", "", "p1", "{}")
	}

	// ---- 场景 1：新建站点 + 默认启动宽限（60s） ----
	// 连续 5 次失败（超过 N=3），宽限期内既不写报警也不发通知。
	for i := 0; i < 5; i++ {
		MonitorRse(nil, client(), failLine())
	}
	if n := alertCount(); n != 0 {
		t.Fatalf("启动宽限内不应写报警，实际 %d 条", n)
	}
	if h := waitHits(0, 600*time.Millisecond); h != 0 {
		t.Fatalf("启动宽限内不应发通知，Webhook 命中 %d 次", h)
	}

	// 状态表应已累计连续失败次数（宽限只抑制通知，不抑制计数）
	statuses, err := dao.GetMonitorStatuses()
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].Consecutive < 3 || statuses[0].AlertOpen {
		t.Fatalf("宽限期内状态异常（应只计数不开报警）: %+v", statuses)
	}

	// ---- 场景 2：宽限结束后补开报警 ----
	// 模拟宽限结束：站点创建时间改老 + 规则显式配置 N/M/窗口
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		Host: hostID, HostID: hostID,
		HealthFailN: 3, RecoverN: 2, WarmupSec: -1, FlapWindowSec: 600,
	}); err != nil {
		t.Fatal(err)
	}
	MonitorRse(nil, client(), failLine())
	if n := alertCount(); n != 1 {
		t.Fatalf("宽限结束后应立即补开 1 条报警，实际 %d 条", n)
	}
	if h := waitHits(1, 3*time.Second); h != 1 {
		t.Fatalf("补开报警应发 1 次通知，实际 %d 次", h)
	}
	// 报警里应记录连续确认次数
	first, err := dao.NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if first[0].ConfirmCount < 3 {
		t.Fatalf("报警应带连续确认次数: %+v", first[0])
	}

	// ---- 场景 3：连续 M=2 次正常才恢复 ----
	MonitorRse(nil, client(), passLine()) // 第 1 次正常：不恢复
	if n := alertCount(); n != 1 {
		t.Fatalf("单次恢复不应产生恢复记录，实际 %d 条", n)
	}
	MonitorRse(nil, client(), passLine()) // 第 2 次正常：恢复
	alerts, err := dao.NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	var recovery int
	for _, a := range alerts {
		if a.AlertType == "recovery" {
			recovery++
		}
	}
	if recovery != 1 {
		t.Fatalf("连续 2 次正常应产生 1 条恢复记录，实际 %d（全部 %d）", recovery, len(alerts))
	}

	// ---- 场景 4：抖动窗口内再次异常 → 写记录但静默 ----
	MonitorRse(nil, client(), failLine()) // 第 1 次失败（重开报警）
	MonitorRse(nil, client(), failLine()) // 第 2 次失败
	MonitorRse(nil, client(), failLine()) // 第 3 次达到 N=3，重开报警并在抖动窗口内静默
	before := waitHits(1, 2*time.Second)

	alerts, _ = dao.NewAlert().GetList()
	var quiet *entity.AlertData
	for _, a := range alerts {
		if a.RepeatCount > 0 {
			quiet = a
		}
	}
	if quiet == nil {
		t.Fatalf("抖动窗口内应写入带 RepeatCount 的记录: %+v", alerts)
	}
	if quiet.AlertType == "recovery" {
		t.Fatalf("静默记录不应是恢复记录: %+v", quiet)
	}
	// 静默：Webhook 不应因为这条记录再增加命中
	if after := waitHits(before, 800*time.Millisecond); after != before {
		t.Fatalf("抖动窗口内不应发通知，Webhook 命中从 %d 变为 %d", before, after)
	}

	// 状态应保持异常（报警打开），不因静默而丢失
	statuses, _ = dao.GetMonitorStatuses()
	if len(statuses) != 1 || statuses[0].State != 2 || !statuses[0].AlertOpen {
		t.Fatalf("抖动后状态应保持异常: %+v", statuses)
	}
}
