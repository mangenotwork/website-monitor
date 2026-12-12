package dao

import (
	"testing"
	"time"

	"website-monitor/master/entity"
)

// 把「进程启动时间」假装成很久以前，用于验证宽限确实会到期。
func withOldProcessStart(t *testing.T, age time.Duration) {
	t.Helper()
	old := processStartAt
	processStartAt = time.Now().Add(-age).Unix()
	t.Cleanup(func() { processStartAt = old })
}

// 宽限是有期限的：三个触发点（进程启动 / 探针首次上报 / 站点创建）都过期后必须正常报警。
func TestWarmupExpires(t *testing.T) {
	withTempDB(t, "./_denoise_warmup_expire.db")
	withOldProcessStart(t, 2*time.Hour)

	const warmup = int64(60)
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		HealthFailN: 1, WarmupSec: warmup,
	}); err != nil {
		t.Fatal(err)
	}

	// 站点创建于很久以前
	if err := DB.Set(WebSiteTable, "h1", &entity.Website{
		Host: "https://a.com", HostID: "h1",
		Created: time.Now().Unix() - 10*warmup,
	}); err != nil {
		t.Fatal(err)
	}
	// 探针也不是首次上报
	if err := DB.Set(WebsiteStatusTable, statusKey("h1", "p1"), &MonitorStatus{
		HostID: "h1", Probe: "p1", State: 1,
		FirstCheck: time.Now().Unix() - 10*warmup,
	}); err != nil {
		t.Fatal(err)
	}

	// 三个条件都过期 → 不处于宽限
	st := &MonitorStatus{FirstCheck: time.Now().Unix() - 10*warmup}
	if inWarmup("h1", st, loadAlarmParams("h1"), time.Now().Unix()) {
		t.Fatal("三个宽限触发点都过期时不应判定为宽限")
	}

	fail := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
		Msg: "请求超时", MonitorName: "p1",
	}
	if _, d := UpdateHealthStatus(fail); !d.Alert {
		t.Fatalf("宽限到期后应正常报警: %+v", d)
	}
}

// 反向验证：只要任一触发点仍在宽限内就应暂缓。
func TestWarmupTriggers(t *testing.T) {
	withTempDB(t, "./_denoise_warmup_triggers.db")

	const warmup = int64(120)
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: warmup}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()

	// 1. 站点刚创建
	if err := DB.Set(WebSiteTable, "h1", &entity.Website{
		Host: "https://a.com", HostID: "h1", Created: now - 5,
	}); err != nil {
		t.Fatal(err)
	}
	if !inWarmup("h1", &MonitorStatus{FirstCheck: now - 10*warmup}, loadAlarmParams("h1"), now) {
		t.Fatal("站点刚创建应处于宽限")
	}

	// 2. 探针首次上报（站点已老，进程已老）
	withOldProcessStart(t, 2*time.Hour)
	if err := DB.Set(WebSiteTable, "h1", &entity.Website{
		Host: "https://a.com", HostID: "h1", Created: now - 10*warmup,
	}); err != nil {
		t.Fatal(err)
	}
	if !inWarmup("h1", &MonitorStatus{FirstCheck: now - 5}, loadAlarmParams("h1"), now) {
		t.Fatal("探针首次上报应处于宽限")
	}

	// 3. 进程刚启动（站点与探针都老）
	processStartAt = now - 5
	t.Cleanup(func() { processStartAt = now - 7200 })
	if !inWarmup("h1", &MonitorStatus{FirstCheck: now - 10*warmup}, loadAlarmParams("h1"), now) {
		t.Fatal("进程刚启动应处于宽限")
	}

	// 4. 全部过期
	processStartAt = now - 7200
	if inWarmup("h1", &MonitorStatus{FirstCheck: now - 10*warmup}, loadAlarmParams("h1"), now) {
		t.Fatal("全部过期时不应处于宽限")
	}

	// 5. WarmupSec<=0 直接关闭
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: -1}); err != nil {
		t.Fatal(err)
	}
	if inWarmup("h1", &MonitorStatus{}, loadAlarmParams("h1"), now) {
		t.Fatal("关闭宽限后不应判定为宽限")
	}
}
