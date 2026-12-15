package udpServer

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mangenotwork/common/conf"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// enterMasterDir 让 ./conf/ 与 ./log/ 相对路径可用，并准备独立 DB。
func enterMasterDir(t *testing.T) {
	t.Helper()
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("udpServer") })

	if err := os.MkdirAll("./log", 0o755); err != nil {
		t.Fatal(err)
	}
	conf.InitConf("./conf/")

	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	dbPath := "./_udp_ingest_test.db"
	_ = os.Remove(dbPath)
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})
}

// buildLine 按探针真实格式拼一行：19 个业务字段 + metrics + 尾部占位
func buildLine(logType, hostID, uriType, uri string, code int, ms int64, msg, alertType, probe, metrics string) []byte {
	return buildLineAt("2026-12-05 10:00:00", logType, hostID, uriType, uri, code, ms, msg, alertType, probe, metrics)
}

func buildLineAt(logTime, logType, hostID, uriType, uri string, code int, ms int64, msg, alertType, probe, metrics string) []byte {
	return []byte(fmt.Sprintf(
		"%s|%s|%s|https://a.com|%s|%s|%d|%d|https://www.baidu.com|200|50|223.5.5.5|6|%s|%s|%s|1.2.3.4|中国 四川|%s|",
		logType, logTime, hostID, uriType, uri, code, ms, msg, alertType, probe, metrics))
}

func client() *udp.ClientInfo {
	return &udp.ClientInfo{Addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5555}}
}

// 探针在 UTC 上报本地时间字符串时，master 应先用 metrics 的 ts 归一化到服务器本地时区，
// 再写日志/报警，避免多地域探针导致图表/告警时间歧义。
func TestMonitorRseNormalizesProbeTime(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-tz"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	ts := time.Date(2026, 12, 15, 4, 0, 0, 0, time.UTC).Unix()
	metrics := fmt.Sprintf(`{"ts":%d,"tzOffset":0,"dnsMs":5,"totalMs":80}`, ts)
	MonitorRse(nil, client(), buildLineAt("2026-12-15 04:00:00", "Info", hostID, "Health",
		"https://a.com", 200, 80, "passed", "", "p1", metrics))

	localTime := time.Unix(ts, 0).In(time.Local)
	day := localTime.Format("20060102")
	list := dao.NewMonitorLogDao().ReadLog(hostID, day)
	if len(list) != 1 {
		t.Fatalf("日志行数=%d want 1（文件日期 %s）", len(list), day)
	}
	if list[0].Time != localTime.Format("2006-01-02 15:04:05") {
		t.Fatalf("日志时间未归一化: %q want %q", list[0].Time, localTime.Format("2006-01-02 15:04:05"))
	}
	if list[0].TimeUnix != ts {
		t.Fatalf("日志 TimeUnix=%d want %d", list[0].TimeUnix, ts)
	}
}

func TestMonitorRseHealthyPipeline(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-ok"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	metrics := `{"dnsMs":5,"connectMs":8,"ttlsMs":0,"ttfbMs":50,"totalMs":80,"size":1234,"redirects":0,"certDays":90,"tlsVersion":"TLS1.3"}`
	MonitorRse(nil, client(), buildLine("Info", hostID, "Health", "https://a.com", 200, 80, "passed", "", "p1", metrics))

	// 1. 日志落盘且能解析出 metrics
	list := dao.NewMonitorLogDao().ReadLog(hostID, time.Now().Format("20060102"))
	if len(list) != 1 {
		t.Fatalf("日志行数=%d want 1", len(list))
	}
	if list[0].Metrics == "" || !strings.Contains(list[0].Metrics, "ttfbMs") {
		t.Fatalf("metrics 未落盘: %q", list[0].Metrics)
	}
	if list[0].ClientIP == "" {
		t.Fatal("客户端地址未记录")
	}

	// 2. 状态表写入正常
	statuses, err := dao.GetMonitorStatuses()
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].State != 1 || statuses[0].Probe != "p1" {
		t.Fatalf("状态异常: %+v", statuses)
	}

	// 3. 正常样本不产生报警
	if alerts, _ := dao.NewAlert().GetList(); len(alerts) != 0 {
		t.Fatalf("正常样本不应报警: %+v", alerts)
	}
}

// 连续失败达到阈值才报警，重复失败不重复写，恢复后写恢复事件。
func TestMonitorRseHealthThresholdAndRecovery(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-alert"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		HealthFailN: 3, RecoverN: 1, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	fail := buildLine("Alert", hostID, "Health", "https://a.com", 503, 900, "请求失败，状态码:503", "code", "p1", "{}")
	for i := 1; i <= 2; i++ {
		MonitorRse(nil, client(), fail)
		if alerts, _ := dao.NewAlert().GetList(); len(alerts) != 0 {
			t.Fatalf("第 %d 次失败不应报警: %+v", i, alerts)
		}
	}

	MonitorRse(nil, client(), fail)
	alerts, err := dao.NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].AlertType != "code" {
		t.Fatalf("第 3 次失败应报警: %+v", alerts)
	}

	// 继续失败不应重复写报警
	MonitorRse(nil, client(), fail)
	if alerts, _ = dao.NewAlert().GetList(); len(alerts) != 1 {
		t.Fatalf("重复失败不应重复报警: %d", len(alerts))
	}

	// 恢复样本
	pass := buildLine("Info", hostID, "Health", "https://a.com", 200, 80, "passed", "", "p1", "{}")
	MonitorRse(nil, client(), pass)

	alerts, _ = dao.NewAlert().GetList()
	var recovery int
	for _, a := range alerts {
		if a.AlertType == "recovery" {
			recovery++
		}
	}
	if recovery != 1 {
		t.Fatalf("应产生 1 条恢复记录，实际 %d (全部=%d)", recovery, len(alerts))
	}

	statuses, _ := dao.GetMonitorStatuses()
	if len(statuses) != 1 || statuses[0].State != 1 {
		t.Fatalf("恢复后状态异常: %+v", statuses)
	}
}

// Random 类报警只做冷却，不影响站点状态；冷却期内不重复写。
func TestMonitorRseSecondaryAlertCooldown(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-random"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	// 关闭启动宽限，专注验证“连续 N 次确认 + 冷却”
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		HealthFailN: 3, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	bad := buildLine("Alert", hostID, "Random", "https://a.com/x", 404, 40, "请求失败，状态码:404", "code", "p1", "{}")
	// 连续 3 次确认：前两次不写，第 3 次写 1 条
	for i := 0; i < 3; i++ {
		MonitorRse(nil, client(), bad)
	}

	alerts, err := dao.NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 {
		t.Fatalf("Random 报警应在连续 3 次后写 1 条，实际 %d 条", len(alerts))
	}
	if alerts[0].ConfirmCount != 3 {
		t.Fatalf("报警应记录连续确认次数: %+v", alerts[0])
	}
	if alerts[0].UriType != "Random" {
		t.Fatalf("报警类型异常: %+v", alerts[0])
	}
	// Random 报警必须保留具体被监测的 URL，否则页面上只知道“Random”却不知道该修哪个页面
	if alerts[0].Uri != "https://a.com/x" {
		t.Fatalf("Random 报警 Uri 丢失: %+v", alerts[0])
	}

	// Random 不参与站点当前状态
	statuses, _ := dao.GetMonitorStatuses()
	if len(statuses) != 0 {
		t.Fatalf("Random 不应写状态表: %+v", statuses)
	}
}

// 「疑似网络波动」标注日志：正常落盘、不报警、站点状态保持正常
func TestMonitorRseNetworkFluctuationAnnotated(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-neutral"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	pass := buildLine("Info", hostID, "Health", "https://a.com", 200, 80, "passed", "", "p1", "{}")
	MonitorRse(nil, client(), pass)

	neutralMsg := "疑似网络波动：目标网站与对照组同时出现延迟现象（站点 5000ms，阈值 3000ms；对照组 2500ms，阈值 2000ms）"
	neutral := buildLine("Info", hostID, "Health", "https://a.com", 200, 5000, neutralMsg, "", "p1", "{}")
	MonitorRse(nil, client(), neutral)

	// 1. 标注日志要能落盘并在日志里看到说明（ReadLog 返回最新在前）
	list := dao.NewMonitorLogDao().ReadLog(hostID, time.Now().Format("20060102"))
	if len(list) != 2 {
		t.Fatalf("日志行数=%d want 2", len(list))
	}
	var annotated *entity.MonitorLog
	for _, l := range list {
		if strings.Contains(l.Msg, "疑似网络波动") {
			annotated = l
		}
	}
	if annotated == nil || annotated.LogType != "Info" {
		t.Fatalf("标注日志未落盘或类型不为 Info: %+v", list)
	}

	// 2. 不能产生报警（含邮件/Webhook 的报警记录）
	if alerts, _ := dao.NewAlert().GetList(); len(alerts) != 0 {
		t.Fatalf("标注日志不应报警: %+v", alerts)
	}

	// 3. 站点状态保持正常，不被慢响应拉成异常
	statuses, err := dao.GetMonitorStatuses()
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].State != 1 {
		t.Fatalf("标注日志不应改变站点状态: %+v", statuses)
	}
}

// 证书告警：HTTP 站点跳过，剩余天数低于阈值才写 ssl 报警。
func TestMonitorRseCertificateAlert(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-ssl"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		WebsiteSlowResponseCount: 3, SSLCertificateExpire: 14,
	}); err != nil {
		t.Fatal(err)
	}

	line := buildLine("Info", hostID, "Health", "https://a.com", 200, 80, "passed", "", "p1",
		`{"certDays":3,"tlsVersion":"TLS1.3"}`)
	MonitorRse(nil, client(), line)

	alerts, _ := dao.NewAlert().GetList()
	if len(alerts) != 1 || alerts[0].AlertType != "ssl" {
		t.Fatalf("应产生证书报警: %+v", alerts)
	}
	if !strings.Contains(alerts[0].Msg, "3 天后过期") {
		t.Fatalf("证书报警消息异常: %q", alerts[0].Msg)
	}
}

// 日志文件命名使用当天日期，删除站点日志时只影响目标站点
func TestLogFileIsolation(t *testing.T) {
	enterMasterDir(t)

	hosts := []string{"ingest-a", "ingest-b"}
	for _, h := range hosts {
		h := h
		t.Cleanup(func() { _ = dao.NewMonitorLogDao().DeleteLog(h) })
		MonitorRse(nil, client(), buildLine("Info", h, "Health", "https://"+h+".com", 200, 10, "passed", "", "p1", "{}"))
	}

	files, _ := filepath.Glob(filepath.Join("log", "ingest-a_*.log"))
	if len(files) != 1 {
		t.Fatalf("ingest-a 日志文件数=%d want 1", len(files))
	}
	if err := dao.NewMonitorLogDao().DeleteLog("ingest-a"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join("log", "ingest-b_*.log")); len(left) != 1 {
		t.Fatalf("删除 a 不应影响 b: %v", left)
	}
}
