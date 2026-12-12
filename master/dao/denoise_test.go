package dao

import (
	"testing"
	"time"

	"website-monitor/master/entity"
)

// 启动宽限：默认 60 秒内，即使连续失败达到 N 次也不开报警（只计数）。
func TestWarmupSuppressesAlert(t *testing.T) {
	withTempDB(t, "./_denoise_warmup.db")

	fail := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
		Msg: "请求超时", MonitorName: "p1",
	}
	// 默认 WarmupSec=60，进程刚启动 → 处于宽限
	for i := 0; i < 5; i++ {
		_, d := UpdateHealthStatus(fail)
		if d.Alert {
			t.Fatalf("启动宽限内第 %d 次失败不应报警: %+v", i+1, d)
		}
		if !d.Warmed && i >= 2 {
			t.Fatalf("第 %d 次失败应被宽限暂缓: %+v", i+1, d)
		}
	}

	// 宽限结束后（用负值关闭宽限模拟），下一次失败立即补开
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: -1}); err != nil {
		t.Fatal(err)
	}
	_, d := UpdateHealthStatus(fail)
	if !d.Alert {
		t.Fatalf("宽限结束后应按已有计数补开报警: %+v", d)
	}
}

// 抖动窗口：恢复后立刻又异常，第二次只记报警、不发通知。
func TestFlapWindowQuietRepeat(t *testing.T) {
	withTempDB(t, "./_denoise_flap.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 1, RecoverN: 1, WarmupSec: -1, FlapWindowSec: 600,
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

	if _, d := UpdateHealthStatus(fail); !d.Alert || d.Quiet {
		t.Fatalf("首次报警应通知: %+v", d)
	}
	if _, d := UpdateHealthStatus(pass); !d.Recover {
		t.Fatalf("应恢复: %+v", d)
	}
	// 抖动窗口内再次异常：写报警但静默
	if _, d := UpdateHealthStatus(fail); !d.Alert || !d.Quiet || d.Repeat != 1 {
		t.Fatalf("抖动窗口内重复异常应静默且 repeat=1: %+v", d)
	}
}

// 二级报警的抖动窗口同样静默。
func TestSecondaryFlapQuiet(t *testing.T) {
	withTempDB(t, "./_denoise_secondary_flap.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 1, WarmupSec: -1, FlapWindowSec: 600,
	}); err != nil {
		t.Fatal(err)
	}

	fail := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Random",
		Uri: "https://a.com/x", LogType: "Alert", AlertType: "code", MonitorName: "p1",
	}
	ok := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Random",
		Uri: "https://a.com/x", LogType: "Info", Msg: "passed", MonitorName: "p1",
	}

	if emit, quiet, _, _ := ShouldEmitSecondaryAlert(fail); !emit || quiet {
		t.Fatalf("首次应写报警并通知: emit=%v quiet=%v", emit, quiet)
	}
	if emit, _, _, _ := ShouldEmitSecondaryAlert(ok); emit {
		t.Fatal("恢复正常不应写报警")
	}
	if emit, quiet, _, repeat := ShouldEmitSecondaryAlert(fail); !emit || !quiet || repeat != 1 {
		t.Fatalf("抖动窗口内应静默: emit=%v quiet=%v repeat=%d", emit, quiet, repeat)
	}
}

// 宽限内连续失败，宽限结束后补开；且计数不会被清零。
func TestWarmupKeepsCount(t *testing.T) {
	withTempDB(t, "./_denoise_warmup_count.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: -1, HealthFailN: 3}); err != nil {
		t.Fatal(err)
	}
	fail := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "timeout", MonitorName: "p1",
	}
	for i := 0; i < 3; i++ {
		UpdateHealthStatus(fail)
	}
	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.Consecutive != 3 {
		t.Fatalf("连续失败计数异常: %+v", st)
	}
	if st.FirstCheck == 0 || time.Since(time.Unix(st.FirstCheck, 0)) > time.Minute {
		t.Fatalf("首次上报时间未记录: %+v", st)
	}
}
