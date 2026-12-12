package dao

import (
	"testing"

	"website-monitor/master/entity"
)

// 重启抖动：报警在重启前已经打开（AlertOpen 存在 DB 里），
// 重启后首轮失败不应重复通知，但恢复仍要按 M 次确认正常发出。
func TestRestartWithOpenAlert(t *testing.T) {
	withTempDB(t, "./_denoise_restart.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 3, RecoverN: 2, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	// 模拟重启前的状态：报警已打开，连续失败 5 次
	if err := DB.Set(WebsiteStatusTable, statusKey("h1", "p1"), &MonitorStatus{
		HostID: "h1", Probe: "p1", State: 2, Consecutive: 5,
		AlertOpen: true, FirstAlert: 1797000000, LastError: "请求超时",
	}); err != nil {
		t.Fatal(err)
	}

	fail := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
		Msg: "请求超时", MonitorName: "p1",
	}
	pass := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed", MonitorName: "p1",
	}

	// 重启后继续失败：不应重复开报警（AlertOpen 已为 true）
	if _, d := UpdateHealthStatus(fail); d.Alert {
		t.Fatalf("重启后已开报警不应重复开: %+v", d)
	}

	// 恢复仍需连续 2 次正常
	if _, d := UpdateHealthStatus(pass); d.Recover {
		t.Fatalf("重启后单次正常不应恢复: %+v", d)
	}
	if _, d := UpdateHealthStatus(pass); !d.Recover {
		t.Fatalf("重启后连续 2 次正常应恢复: %+v", d)
	}

	// 恢复后 ClosedAt 有值，供抖动窗口判断
	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.AlertOpen || st.ClosedAt == 0 {
		t.Fatalf("恢复后状态异常: %+v", st)
	}
}

// 重启宽限：进程启动后的 warmup 期间，追踪中的失败不会开报警；
// 但已开报警的站点不受影响（避免静音既有故障）。
func TestRestartWarmupDoesNotOpenNewAlert(t *testing.T) {
	withTempDB(t, "./_denoise_restart_warmup.db")

	// WarmupSec 用正数，配合“进程刚启动”触发宽限
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 1, RecoverN: 2, WarmupSec: 600,
	}); err != nil {
		t.Fatal(err)
	}

	fail := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
		Msg: "请求超时", MonitorName: "p1",
	}
	_, d := UpdateHealthStatus(fail)
	if d.Alert {
		t.Fatalf("进程启动宽限内不应新开报警: %+v", d)
	}
	if !d.Warmed {
		t.Fatalf("应标记为宽限暂缓: %+v", d)
	}

	// 已开报警的站点：继续失败不重复开（不受宽限影响）
	if err := DB.Set(WebsiteStatusTable, statusKey("h1", "p2"), &MonitorStatus{
		HostID: "h1", Probe: "p2", State: 2, AlertOpen: true, Consecutive: 5,
	}); err != nil {
		t.Fatal(err)
	}
	p2 := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
		Msg: "请求超时", MonitorName: "p2",
	}
	if _, d := UpdateHealthStatus(p2); d.Alert {
		t.Fatalf("已开报警不应重复: %+v", d)
	}
}
