package dao

import (
	"testing"

	"website-monitor/master/entity"
)

// 多探针口径（决策 7A）：
// 开报警 —— 任一探针连续 N 次失败即算，但站点级只开一次；
// 恢复 —— 所有探针都恢复（且各自的连续 M 次正常）后才关。
func TestHealthAlertMultiProbeAggregation(t *testing.T) {
	withTempDB(t, "./_denoise_multi_probe.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 3, RecoverN: 2, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	line := func(probe, logType, msg string) *entity.MonitorLog {
		return &entity.MonitorLog{
			HostId: "h1", Host: "https://a.com", UriType: "Health",
			Uri: "https://a.com", LogType: logType, AlertType: "timeout",
			Msg: msg, MonitorName: probe,
		}
	}
	fail := func(probe string) *entity.MonitorLog { return line(probe, "Alert", "请求超时") }
	pass := func(probe string) *entity.MonitorLog { return line(probe, "Info", "passed") }

	// p1 连续 3 次失败 → 达到 N，站点级报警可开
	for i := 0; i < 3; i++ {
		UpdateHealthStatus(fail("p1"))
	}
	// 站点级只开一次：第二次调用返回 false
	if !OpenHealthAlert("h1") {
		t.Fatal("p1 达到 N 次后应能开站点级报警")
	}
	if OpenHealthAlert("h1") {
		t.Fatal("站点级报警已打开时不应重复开")
	}

	// p2 也连续 3 次失败：状态各自独立累计（per-probe）
	for i := 0; i < 3; i++ {
		UpdateHealthStatus(fail("p2"))
	}
	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p2"), &st); err != nil {
		t.Fatal(err)
	}
	if st.Consecutive != 3 || !st.AlertOpen {
		t.Fatalf("p2 应独立累计并打开: %+v", st)
	}

	// p1 恢复（连续 2 次正常），但 p2 仍异常 → 站点级不能关
	UpdateHealthStatus(pass("p1"))
	UpdateHealthStatus(pass("p1"))
	if CloseHealthAlertIfAllUp("h1") {
		t.Fatal("p2 仍异常时不应关闭站点级报警")
	}

	// p2 也恢复（连续 2 次正常）→ 全部恢复，可以关
	UpdateHealthStatus(pass("p2"))
	UpdateHealthStatus(pass("p2"))
	if !CloseHealthAlertIfAllUp("h1") {
		t.Fatal("所有探针恢复后应关闭站点级报警")
	}

	// 关闭后再次异常可以重新开（冷却键已清除）
	UpdateHealthStatus(fail("p1"))
	UpdateHealthStatus(fail("p1"))
	UpdateHealthStatus(fail("p1"))
	if !OpenHealthAlert("h1") {
		t.Fatal("恢复后再次达到 N 次应能重新开报警")
	}
}

// 单探针的连续失败计数与连续正常计数互不干扰，且都只影响自己。
func TestHealthCountersArePerProbe(t *testing.T) {
	withTempDB(t, "./_denoise_per_probe.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 2, RecoverN: 2, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	mk := func(probe, logType, msg string) *entity.MonitorLog {
		return &entity.MonitorLog{
			HostId: "h1", Host: "https://a.com", UriType: "Health",
			Uri: "https://a.com", LogType: logType, AlertType: "timeout",
			Msg: msg, MonitorName: probe,
		}
	}

	// p1 失败 2 次达到 N，p2 只失败 1 次
	UpdateHealthStatus(mk("p1", "Alert", "超时"))
	UpdateHealthStatus(mk("p2", "Alert", "超时"))
	if _, d := UpdateHealthStatus(mk("p1", "Alert", "超时")); !d.Alert {
		t.Fatalf("p1 达到 N 应报警: %+v", d)
	}
	if _, d := UpdateHealthStatus(mk("p2", "Alert", "超时")); !d.Alert {
		t.Fatalf("p2 达到 N 应报警: %+v", d)
	}

	// p2 连续 2 次正常 → 只影响 p2
	UpdateHealthStatus(mk("p2", "Info", "passed"))
	if _, d := UpdateHealthStatus(mk("p2", "Info", "passed")); !d.Recover {
		t.Fatalf("p2 应恢复: %+v", d)
	}

	p1st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &p1st); err != nil {
		t.Fatal(err)
	}
	if !p1st.AlertOpen || p1st.Consecutive != 2 {
		t.Fatalf("p1 不应受 p2 恢复影响: %+v", p1st)
	}

	p2st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p2"), &p2st); err != nil {
		t.Fatal(err)
	}
	if p2st.AlertOpen || p2st.Consecutive != 0 || p2st.OKConsecutive != 2 {
		t.Fatalf("p2 状态异常: %+v", p2st)
	}
}
