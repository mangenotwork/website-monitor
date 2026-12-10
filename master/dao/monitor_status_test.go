package dao

import (
	"os"
	"testing"

	"website-monitor/master/entity"
)

func TestHealthStatusThresholdAndRecovery(t *testing.T) {
	const dbPath = "./_status_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		WebsiteSlowResponseTime:  3000,
		WebsiteSlowResponseCount: 3,
	}); err != nil {
		t.Fatal(err)
	}

	fail := func(msg string) *entity.MonitorLog {
		return &entity.MonitorLog{
			HostId: "h1", Host: "https://a.com", UriType: "Health",
			Uri: "https://a.com", LogType: "Alert", AlertType: "timeout",
			Msg: msg, MonitorName: "p1",
		}
	}
	pass := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed", MonitorName: "p1",
	}

	for i := 1; i <= 2; i++ {
		_, should, recovered := UpdateHealthStatus(fail("timeout"))
		if should || recovered {
			t.Fatalf("第 %d 次失败不应达到阈值", i)
		}
	}

	st, should, recovered := UpdateHealthStatus(fail("timeout"))
	if !should || recovered || !st.AlertOpen || st.Consecutive != 3 {
		t.Fatalf("第 3 次失败应触发报警: %+v should=%v recovered=%v", st, should, recovered)
	}

	_, should, _ = UpdateHealthStatus(fail("timeout"))
	if should {
		t.Fatal("报警打开后不应重复触发")
	}

	_, should, recovered = UpdateHealthStatus(pass)
	if should || !recovered {
		t.Fatalf("恢复样本应产生恢复事件: should=%v recovered=%v", should, recovered)
	}

	st = &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.State != 1 || st.Consecutive != 0 || st.AlertOpen {
		t.Fatalf("恢复后状态异常: %+v", st)
	}

	// 第二个探针独立计数，不能覆盖 p1
	p2 := fail("timeout")
	p2.MonitorName = "p2"
	_, should, _ = UpdateHealthStatus(p2)
	if should {
		t.Fatal("p2 首次失败不应触发")
	}
	all, err := GetMonitorStatuses()
	if err != nil || len(all) != 2 {
		t.Fatalf("状态数量异常: %v err=%v", all, err)
	}
}

func TestSecondaryAlertCooldown(t *testing.T) {
	const dbPath = "./_cooldown_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	m := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Random",
		Uri: "https://a.com/x", LogType: "Alert", AlertType: "code", MonitorName: "p1",
	}
	if !ShouldEmitSecondaryAlert(m) {
		t.Fatal("首次应允许")
	}
	if ShouldEmitSecondaryAlert(m) {
		t.Fatal("冷却期内应抑制")
	}

	probe := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Probe",
		LogType: "Alert", AlertType: "probe", MonitorName: "p1",
	}
	if !ShouldEmitSecondaryAlert(probe) {
		t.Fatal("探针首次应允许")
	}
	if ShouldEmitSecondaryAlert(probe) {
		t.Fatal("探针冷却期内应抑制")
	}
}

func TestCertificateAlert(t *testing.T) {
	const dbPath = "./_cert_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{
		WebsiteSlowResponseTime:  3000,
		WebsiteSlowResponseCount: 3,
		SSLCertificateExpire:     14,
	}); err != nil {
		t.Fatal(err)
	}

	mLog := &entity.MonitorLog{
		LogType: "Info", Time: "2026-12-02 18:00:00", HostId: "h1", Host: "https://a.com",
		UriType: "Health", Uri: "https://a.com", UriCode: 200, UriMs: 100,
		Msg: "passed", MonitorName: "p1",
		Metrics: `{"tlsVersion":"TLS1.3","certDays":3}`,
	}

	CheckCertificateAlert(mLog)

	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].AlertType != "ssl" {
		t.Fatalf("证书报警异常: %+v", list)
	}

	// 冷却期内不重复
	CheckCertificateAlert(mLog)
	list, _ = NewAlert().GetList()
	if len(list) != 1 {
		t.Fatalf("证书报警应被冷却: %d", len(list))
	}
}

// Health 上报时间用于内置探针判断外部探针是否真的在工作。
func TestUpdateHealthStatusRecordsReportTime(t *testing.T) {
	const dbPath = "./_report_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	if got := LastHealthReport("h-report", "p-report"); got != 0 {
		t.Fatalf("未上报时不应有记录: %d", got)
	}

	m := &entity.MonitorLog{
		HostId: "h-report", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed", MonitorName: "p-report",
	}
	_, _, _ = UpdateHealthStatus(m)

	if got := LastHealthReport("h-report", "p-report"); got <= 0 {
		t.Fatal("Health 上报后应记录上报时间")
	}
}

// 「疑似网络波动」中性样本不报警、不改变站点状态，但要刷新检查时间
func TestHealthNeutralSampleKeepsStatus(t *testing.T) {
	const dbPath = "./_neutral_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	pass := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed", MonitorName: "p1",
	}
	_, _, _ = UpdateHealthStatus(pass)

	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.State != 1 {
		t.Fatalf("正常样本应先建立正常状态: %+v", st)
	}
	last := st.LastCheck

	neutral := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", UriMs: 5000, LogType: "Info", MonitorName: "p1",
		Msg: "疑似网络波动：目标网站与对照组同时出现延迟现象（站点 5000ms，阈值 3000ms；对照组 2500ms，阈值 2000ms）",
	}
	_, should, recovered := UpdateHealthStatus(neutral)
	if should || recovered {
		t.Fatalf("中性样本不应报警/恢复: should=%v recovered=%v", should, recovered)
	}

	st = &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey("h1", "p1"), &st); err != nil {
		t.Fatal(err)
	}
	if st.State != 1 || st.Consecutive != 0 || st.AlertOpen {
		t.Fatalf("中性样本不应改变站点状态: %+v", st)
	}
	if st.LastCheck < last {
		t.Fatalf("中性样本应刷新检查时间: last=%d now=%d", last, st.LastCheck)
	}

	alerts, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 0 {
		t.Fatalf("中性样本不应写入报警: %+v", alerts)
	}

	// 没有历史状态的站点，不能被中性样本“造”成异常状态
	neutral2 := *neutral
	neutral2.HostId = "h2"
	_, _, _ = UpdateHealthStatus(&neutral2)
	all, err := GetMonitorStatuses()
	if err != nil || len(all) != 1 {
		t.Fatalf("中性样本不应为无状态站点创建记录: len=%d err=%v", len(all), err)
	}
}

func TestSiteStateAggregation(t *testing.T) {
	now := int64(1000)
	fresh := func(state int) *MonitorStatus {
		return &MonitorStatus{State: state, LastCheck: now}
	}
	if got := SiteState([]*MonitorStatus{fresh(2), fresh(1)}, 15, now); got != 1 {
		t.Fatalf("任意探针正常应为 1，got=%d", got)
	}
	if got := SiteState([]*MonitorStatus{fresh(2), fresh(2)}, 15, now); got != 2 {
		t.Fatalf("全部异常应为 2，got=%d", got)
	}
	if got := SiteState([]*MonitorStatus{{State: 2, LastCheck: now - 3600}}, 15, now); got != 0 {
		t.Fatalf("过期状态应为 0，got=%d", got)
	}
}

func TestHostHealthAlertDedup(t *testing.T) {
	const dbPath = "./_host_alert_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	if !OpenHealthAlert("h1") {
		t.Fatal("首次应打开站点级报警")
	}
	if OpenHealthAlert("h1") {
		t.Fatal("多探针重复失败不应重复打开")
	}

	_ = DB.Set(WebsiteStatusTable, statusKey("h1", "p1"), &MonitorStatus{HostID: "h1", Probe: "p1", State: 2, LastCheck: 1000})
	_ = DB.Set(WebsiteStatusTable, statusKey("h1", "p2"), &MonitorStatus{HostID: "h1", Probe: "p2", State: 2, LastCheck: 1000})
	if CloseHealthAlertIfAllUp("h1") {
		t.Fatal("仍有探针异常时不应恢复")
	}

	_ = DB.Set(WebsiteStatusTable, statusKey("h1", "p1"), &MonitorStatus{HostID: "h1", Probe: "p1", State: 1, LastCheck: 1000})
	if CloseHealthAlertIfAllUp("h1") {
		t.Fatal("p2 仍异常时不应恢复")
	}

	_ = DB.Set(WebsiteStatusTable, statusKey("h1", "p2"), &MonitorStatus{HostID: "h1", Probe: "p2", State: 1, LastCheck: 1000})
	if !CloseHealthAlertIfAllUp("h1") {
		t.Fatal("全部恢复后应关闭站点级报警")
	}
	if !OpenHealthAlert("h1") {
		t.Fatal("恢复后再次失败应能重新打开")
	}
}
