package dao

import (
	"testing"

	"website-monitor/master/entity"
)

// Random/Point/Probe 上报不能改变站点当前状态，只有 Health 才参与状态判定。
func TestHealthStatusIgnoresNonHealth(t *testing.T) {
	withTempDB(t, "./_status_extra_ignore.db")

	m := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Random",
		Uri: "https://a.com/x", LogType: "Alert", AlertType: "code",
		Msg: "请求失败，状态码:404", MonitorName: "p1",
	}
	st, d := UpdateHealthStatus(m)
	if st != nil || d.Alert || d.Recover {
		t.Fatalf("非 Health 上报不应产生状态: %+v %+v", st, d)
	}
	if list, _ := GetMonitorStatuses(); len(list) != 0 {
		t.Fatalf("不应写入状态表: %+v", list)
	}
}

// 没有配置报警规则时，连续失败阈值默认 3 次；测试里关闭启动宽限。
func TestHealthStatusDefaultThreshold(t *testing.T) {
	withTempDB(t, "./_status_extra_default.db")

	// WarmupSec 负数表示关闭启动宽限（接口只接受 0 与正数）
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: -1}); err != nil {
		t.Fatal(err)
	}

	m := func() *entity.MonitorLog {
		return &entity.MonitorLog{
			HostId: "h1", Host: "https://a.com", UriType: "Health",
			Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
			Msg: "请求超时", MonitorName: "p1",
		}
	}

	for i := 1; i <= 2; i++ {
		if _, d := UpdateHealthStatus(m()); d.Alert {
			t.Fatalf("第 %d 次失败不应报警（默认阈值 3）", i)
		}
	}
	if _, d := UpdateHealthStatus(m()); !d.Alert {
		t.Fatal("第 3 次失败应报警")
	}
}

// 探针名缺失时用 MonitorIP 兜底，避免所有探针写进同一个状态 key。
func TestHealthStatusProbeFallback(t *testing.T) {
	withTempDB(t, "./_status_extra_probe.db")

	m := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed",
		MonitorIP: "9.9.9.9",
	}
	st, _ := UpdateHealthStatus(m)
	if st == nil || st.Probe != "9.9.9.9" {
		t.Fatalf("探针名兜底失败: %+v", st)
	}
	if got := LastHealthReport("h1", "9.9.9.9"); got <= 0 {
		t.Fatal("应按 IP 记录上报时间")
	}
}

// 不同 URI / 不同探针的二级报警冷却互不影响。
func TestSecondaryAlertKeyIsolation(t *testing.T) {
	withTempDB(t, "./_cooldown_extra.db")

	// 关闭启动宽限
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: -1}); err != nil {
		t.Fatal(err)
	}

	base := func(uri, probe string) *entity.MonitorLog {
		return &entity.MonitorLog{
			HostId: "h1", Host: "https://a.com", UriType: "Random",
			Uri: uri, LogType: "Alert", AlertType: "code", MonitorName: probe,
		}
	}
	// 连续 3 次确认后才会写报警
	emitAfter3 := func(m *entity.MonitorLog) bool {
		for i := 0; i < 2; i++ {
			if emit, _, _, _ := ShouldEmitSecondaryAlert(m); emit {
				t.Fatalf("第 %d 次不应写报警", i+1)
			}
		}
		emit, _, _, _ := ShouldEmitSecondaryAlert(m)
		return emit
	}

	if !emitAfter3(base("https://a.com/x", "p1")) {
		t.Fatal("x 连续 3 次应允许")
	}
	// 另一个 URI 不受影响（独立计数）
	if !emitAfter3(base("https://a.com/y", "p1")) {
		t.Fatal("不同 URI 应独立确认")
	}
	// 同一 URI 已开单，冷却期内不再写
	if emit, _, _, _ := ShouldEmitSecondaryAlert(base("https://a.com/x", "p1")); emit {
		t.Fatal("同一 URI 应被冷却")
	}

	// Probe 类型按探针区分
	p1 := &entity.MonitorLog{HostId: "h1", UriType: "Probe", LogType: "Alert", AlertType: "probe", MonitorName: "p1"}
	p2 := &entity.MonitorLog{HostId: "h1", UriType: "Probe", LogType: "Alert", AlertType: "probe", MonitorName: "p2"}
	if !emitAfter3(p1) {
		t.Fatal("p1 连续 3 次应允许")
	}
	if !emitAfter3(p2) {
		t.Fatal("p2 应与 p1 独立")
	}
	if emit, _, _, _ := ShouldEmitSecondaryAlert(p1); emit {
		t.Fatal("p1 应处于冷却中")
	}
}

// HTTP 站点没有证书，不应产生 SSL 报警。
func TestCertificateAlertSkipsHTTP(t *testing.T) {
	withTempDB(t, "./_cert_http.db")

	m := &entity.MonitorLog{
		LogType: "Info", Time: "2026-12-05 10:00:00", HostId: "h1", Host: "http://a.com",
		UriType: "Health", Uri: "http://a.com", UriCode: 200, UriMs: 100,
		Msg: "passed", MonitorName: "p1",
		Metrics: `{"certDays":0,"tlsVersion":""}`,
	}
	CheckCertificateAlert(m)

	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("HTTP 站点不应有证书报警: %+v", list)
	}
}

// 证书剩余天数高于阈值时不报警。
func TestCertificateAlertAboveThreshold(t *testing.T) {
	withTempDB(t, "./_cert_ok.db")

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		WebsiteSlowResponseCount: 3,
		SSLCertificateExpire:     14,
	}); err != nil {
		t.Fatal(err)
	}

	m := &entity.MonitorLog{
		LogType: "Info", Time: "2026-12-05 10:00:00", HostId: "h1", Host: "https://a.com",
		UriType: "Health", Uri: "https://a.com", UriCode: 200, UriMs: 100,
		Msg: "passed", MonitorName: "p1",
		Metrics: `{"certDays":90,"tlsVersion":"TLS1.3"}`,
	}
	CheckCertificateAlert(m)

	if list, _ := NewAlert().GetList(); len(list) != 0 {
		t.Fatalf("未到期不应报警: %+v", list)
	}
}

// 删除站点时要清掉该站点的状态与冷却键，避免重建同 hostID 带出旧状态。
func TestDeleteMonitorStatus(t *testing.T) {
	withTempDB(t, "./_status_delete.db")

	_ = DB.Set(WebsiteStatusTable, statusKey("h1", "p1"), &MonitorStatus{HostID: "h1", Probe: "p1", State: 1})
	_ = DB.Set(WebsiteStatusTable, statusKey("h1", "p2"), &MonitorStatus{HostID: "h1", Probe: "p2", State: 2})
	_ = DB.Set(WebsiteStatusTable, statusKey("h2", "p1"), &MonitorStatus{HostID: "h2", Probe: "p1", State: 1})
	_ = DB.Set(AlertCooldownTable, "h1|health-open", 1)

	if err := DeleteMonitorStatus("h1"); err != nil {
		t.Fatal(err)
	}

	var v MonitorStatus
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &v); err == nil {
		t.Fatalf("h1 状态应被删除: %+v", v)
	}
	var keep MonitorStatus
	if err := DB.Get(WebsiteStatusTable, statusKey("h2", "p1"), &keep); err != nil {
		t.Fatalf("h2 状态不应被误删: %v", err)
	}
	var n int
	if err := DB.Get(AlertCooldownTable, "h1|health-open", &n); err == nil {
		t.Fatal("h1 冷却键应被删除")
	}
}
