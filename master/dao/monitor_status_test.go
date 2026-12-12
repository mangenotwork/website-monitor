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
		HealthFailN:              3,
		RecoverN:                 2,
		WarmupSec:                -1, // 测试里关闭启动宽限，避免进程刚启动就全部被暂缓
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

	// 前两次失败：未达 N=3，不报警
	for i := 1; i <= 2; i++ {
		_, d := UpdateHealthStatus(fail("timeout"))
		if d.Alert || d.Recover {
			t.Fatalf("第 %d 次失败不应报警", i)
		}
	}

	// 第 3 次失败：报警
	st, d := UpdateHealthStatus(fail("timeout"))
	if !d.Alert || d.Recover || !st.AlertOpen || st.Consecutive != 3 {
		t.Fatalf("第 3 次失败应报警: %+v decision=%+v", st, d)
	}
	if d.Repeat != 0 || d.Quiet {
		t.Fatalf("首次报警不应被判为抖动: %+v", d)
	}

	// 已开报警：不重复报警
	if _, d = UpdateHealthStatus(fail("timeout")); d.Alert {
		t.Fatal("报警打开后不应重复触发")
	}

	// 恢复需要连续 M=2 次正常
	if _, d = UpdateHealthStatus(pass); d.Recover {
		t.Fatal("单次恢复不应立刻发恢复通知")
	}
	if _, d = UpdateHealthStatus(pass); !d.Recover {
		t.Fatalf("连续 2 次正常应恢复: %+v", d)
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
	if _, d = UpdateHealthStatus(p2); d.Alert {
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

	// 关闭启动宽限，专注验证“连续 N 次确认 + 冷却”
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", &entity.WebsiteAlarmRule{WarmupSec: -1}); err != nil {
		t.Fatal(err)
	}

	m := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Random",
		Uri: "https://a.com/x", LogType: "Alert", AlertType: "code", MonitorName: "p1",
	}
	// 连续 N=3 次确认：前两次不写报警，第 3 次写
	for i := 1; i <= 2; i++ {
		if emit, _, _, _ := ShouldEmitSecondaryAlert(m); emit {
			t.Fatalf("第 %d 次不应写报警", i)
		}
	}
	if emit, quiet, confirm, _ := ShouldEmitSecondaryAlert(m); !emit || quiet || confirm != 3 {
		t.Fatalf("第 3 次应写报警且不静默: emit=%v quiet=%v confirm=%d", emit, quiet, confirm)
	}
	// 已开单且冷却期内：不再写
	if emit, _, _, _ := ShouldEmitSecondaryAlert(m); emit {
		t.Fatal("冷却期内应抑制")
	}

	probe := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Probe",
		LogType: "Alert", AlertType: "probe", MonitorName: "p1",
	}
	for i := 1; i <= 2; i++ {
		if emit, _, _, _ := ShouldEmitSecondaryAlert(probe); emit {
			t.Fatalf("探针第 %d 次不应写报警", i)
		}
	}
	if emit, quiet, _, _ := ShouldEmitSecondaryAlert(probe); !emit || quiet {
		t.Fatalf("探针第 3 次应写报警: emit=%v quiet=%v", emit, quiet)
	}
	if emit, _, _, _ := ShouldEmitSecondaryAlert(probe); emit {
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

	// lastHealthReport 是进程级缓存，-count>1 时会残留上次运行的值，先清掉
	lastHealthReport.Delete(statusKey("h-report", "p-report"))
	if got := LastHealthReport("h-report", "p-report"); got != 0 {
		t.Fatalf("未上报时不应有记录: %d", got)
	}

	m := &entity.MonitorLog{
		HostId: "h-report", Host: "https://a.com", UriType: "Health",
		Uri: "https://a.com", LogType: "Info", Msg: "passed", MonitorName: "p-report",
	}
	_, _ = UpdateHealthStatus(m)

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
	_, _ = UpdateHealthStatus(pass)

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
	_, d := UpdateHealthStatus(neutral)
	if d.Alert || d.Recover {
		t.Fatalf("中性样本不应报警/恢复: %+v", d)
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
	_, _ = UpdateHealthStatus(&neutral2)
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
