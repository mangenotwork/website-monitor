package dao

import (
	"testing"

	"website-monitor/master/entity"
)

// 回归：恢复确认必须是“连续”M 次正常。
// 成功 → 失败 → 成功 这种交替样本不能凑成连续恢复，否则会出现「抖一下就发恢复通知」。
func TestRecoverRequiresConsecutivePass(t *testing.T) {
	withTempDB(t, "./_denoise_interleave.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 1, RecoverN: 2, WarmupSec: -1,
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

	// 先开报警
	if _, d := UpdateHealthStatus(fail); !d.Alert {
		t.Fatalf("N=1 时首次失败应报警: %+v", d)
	}

	// 交替序列：成功 → 失败 → 成功。中间那次失败必须把“连续正常”清零，
	// 所以第 3 步虽然有 2 次成功总计，但不构成连续 2 次，不应恢复。
	if _, d := UpdateHealthStatus(pass); d.Recover {
		t.Fatalf("首次正常不应恢复: %+v", d)
	}
	if _, d := UpdateHealthStatus(fail); d.Alert || d.Recover {
		t.Fatalf("已开报警期间的失败不应重复报警: %+v", d)
	}
	if _, d := UpdateHealthStatus(pass); d.Recover {
		t.Fatalf("交替样本不应凑成连续恢复: %+v", d)
	}

	// 再来一次正常，此时才是连续 2 次 → 恢复
	if _, d := UpdateHealthStatus(pass); !d.Recover {
		t.Fatalf("连续 2 次正常应恢复: %+v", d)
	}
}
