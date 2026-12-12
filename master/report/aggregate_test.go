package report

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// mkLine 按落盘格式拼一行日志（第 19 字段是 metrics JSON）。
func mkLine(hostID, host, timeStr, logType, uriType, uri string, code int, ms int64,
	alertType, msg, probe, metrics string) string {
	fields := []string{
		logType, timeStr, hostID, host, uriType, uri,
		strconv.Itoa(code), strconv.FormatInt(ms, 10),
		"", "0", "0", "", "0", msg, alertType, probe, "10.0.0.1", "", metrics,
	}
	return strings.Join(fields, "|") + "|"
}

func writeLogFile(t *testing.T, dir, hostID, day string, lines []string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建日志目录失败: %v", err)
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, hostID+"_"+day+".log"), []byte(content), 0o644); err != nil {
		t.Fatalf("写入日志失败: %v", err)
	}
}

// fixtureSites 报表测试用的三个站点：A/B 有数据，C 只有系统日志。
func fixtureSites() []*SiteMeta {
	return []*SiteMeta{
		{HostID: "aaaa", Host: "https://a.example", Notes: "站点 A", CertExpireDays: 30},
		{HostID: "bbbb", Host: "https://b.example", Notes: "站点 B"},
		{HostID: "cccc", Host: "https://c.example", Notes: "仅系统日志"},
	}
}

// fixtureLogs 造两天的日志夹具：
//   - A：3 条正常/随机样本 + 1 条超时报警 + 1 条系统日志（应排除）+ 1 条坏数据
//   - B：1 条正常 + 1 条 500 报警
//   - C：只有系统日志，不应产生任何站点样本
//   - 第二天 B 没有日志，用来验证“缺数据”站点仍出现在站点汇总里
func fixtureLogs(t *testing.T, dir string) {
	t.Helper()

	writeLogFile(t, dir, "aaaa", "20261201", []string{
		mkLine("aaaa", "https://a.example", "2026-12-01 10:00:00", "Info", "Health", "https://a.example", 200, 120, "", "passed", "p1", `{"certDays":30,"tlsVersion":"TLS 1.3"}`),
		mkLine("aaaa", "https://a.example", "2026-12-01 10:01:00", "Info", "Random", "https://a.example/x", 200, 80, "", "passed", "p1", `{"certDays":30,"tlsVersion":"TLS 1.3"}`),
		mkLine("aaaa", "https://a.example", "2026-12-01 10:02:00", "Alert", "Health", "https://a.example", 0, 0, "timeout", `请求超时 \p 测试`, "p1", "{}"),
		mkLine("aaaa", "https://a.example", "2026-12-01 10:03:00", "System", "Probe", "https://a.example", 0, 0, "", "网络基线异常（连续第 1 次）", "p1", "{}"),
		mkLine("aaaa", "https://a.example", "2026-12-01 10:04:00", "Info", "Health", "https://a.example", 200, 100, "", "passed", "p1", "{}"),
		"not-a-valid-line",
		"Info|bad-time|aaaa|https://a.example|Health|https://a.example|200|1|||||||||{}|",
	})

	writeLogFile(t, dir, "aaaa", "20261202", []string{
		mkLine("aaaa", "https://a.example", "2026-12-02 10:00:00", "Info", "Health", "https://a.example", 200, 200, "", "passed", "p1", `{"certDays":5,"tlsVersion":"TLS 1.2"}`),
	})

	writeLogFile(t, dir, "bbbb", "20261201", []string{
		mkLine("bbbb", "https://b.example", "2026-12-01 10:00:30", "Alert", "Health", "https://b.example", 500, 200, "code", "请求失败，状态码:500", "p2", `{"certDays":90,"tlsVersion":"TLS 1.3"}`),
		mkLine("bbbb", "https://b.example", "2026-12-01 10:01:30", "Info", "Health", "https://b.example", 200, 50, "", "passed", "p2", `{"certDays":90,"tlsVersion":"TLS 1.3"}`),
	})

	writeLogFile(t, dir, "cccc", "20261201", []string{
		mkLine("cccc", "https://c.example", "2026-12-01 10:00:00", "System", "Probe", "https://c.example", 0, 0, "", "网络基线异常（连续第 2 次）", "p3", "{}"),
	})
}

func dayRange(day string) (time.Time, time.Time) {
	t, _ := time.ParseInLocation(DateLayout, day, time.Local)
	return t, t
}

func TestRunRangeSummary(t *testing.T) {
	logDir := t.TempDir()
	fixtureLogs(t, logDir)

	start, _ := dayRange("2026-12-01")
	end, _ := dayRange("2026-12-02")

	rep, err := Run(&Request{
		LogDir:        logDir,
		Sites:         fixtureSites(),
		Start:         start,
		End:           end,
		CollectAlerts: true,
	})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}

	if rep.DaysCount != 2 || len(rep.Days) != 2 {
		t.Fatalf("天数=%d/%d want 2", rep.DaysCount, len(rep.Days))
	}

	day1 := rep.Days[0]
	if day1.Date != "2026-12-01" {
		t.Fatalf("第一行日期=%q", day1.Date)
	}
	if day1.Total != 6 || day1.Up != 4 || day1.Samples != 5 {
		t.Fatalf("12-01 样本统计异常: %+v", day1)
	}
	if day1.Availability != 66.67 {
		t.Fatalf("12-01 可用率=%v want 66.67", day1.Availability)
	}
	if day1.AvgMs != 110 || day1.MaxMs != 200 {
		t.Fatalf("12-01 响应统计异常: %+v", day1)
	}
	if day1.Alerts != 2 || day1.AlertSites != 2 || day1.Sites != 2 {
		t.Fatalf("12-01 报警/站点统计异常: %+v", day1)
	}

	day2 := rep.Days[1]
	if day2.Date != "2026-12-02" {
		t.Fatalf("第二行日期=%q", day2.Date)
	}
	if day2.Total != 1 || day2.Availability != 100 || day2.Sites != 1 {
		t.Fatalf("12-02 汇总异常: %+v", day2)
	}
	if day2.Alerts != 0 {
		t.Fatalf("12-02 不应有报警: %+v", day2)
	}

	s := rep.Summary
	if s.Sites != 3 || s.SitesWithData != 2 {
		t.Fatalf("总览站点统计异常: %+v", s)
	}
	if s.Total != 7 || s.Up != 5 || s.Samples != 6 {
		t.Fatalf("总览样本统计异常: %+v", s)
	}
	if s.Availability != 71.43 || s.AvgMs != 125 || s.MaxMs != 200 || s.P95Ms != 200 {
		t.Fatalf("总览指标异常: %+v", s)
	}
	if s.Alerts != 2 || s.AlertSites != 2 || s.Probes != 2 {
		t.Fatalf("总览报警/探针异常: %+v", s)
	}
	// A 最新证书剩 5 天（阈值 30）→ 临期；B 剩 90 天不临期；C 无证书
	if s.CertWarn != 1 {
		t.Fatalf("证书临期=%d want 1", s.CertWarn)
	}

	if len(rep.Sites) != 3 {
		t.Fatalf("站点行数=%d want 3", len(rep.Sites))
	}
	siteByID := map[string]*SiteRow{}
	for _, row := range rep.Sites {
		siteByID[row.HostID] = row
	}
	// C 只有系统日志：必须保留在列表里，但样本为 0
	if row := siteByID["cccc"]; row == nil || row.Total != 0 || row.Samples != 0 {
		t.Fatalf("仅系统日志站点统计异常: %+v", row)
	}
	if row := siteByID["aaaa"]; row == nil || row.Total != 5 || row.Up != 4 || row.Alerts != 1 ||
		row.CertDays != 5 || row.TLSVersion != "TLS 1.2" || row.LastTime != "2026-12-02 10:00:00" ||
		len(row.Probes) != 1 || row.Probes[0] != "p1" || row.CertLimit != 30 {
		t.Fatalf("站点 A 统计异常: %+v", row)
	}
	if row := siteByID["bbbb"]; row == nil || row.Total != 2 || row.Up != 1 || row.Alerts != 1 ||
		row.AvgMs != 125 || row.CertDays != 90 {
		t.Fatalf("站点 B 统计异常: %+v", row)
	}

	if len(rep.Alerts) != 2 {
		t.Fatalf("报警明细=%d want 2: %+v", len(rep.Alerts), rep.Alerts)
	}
	// 按时间升序：B 的 500 在 10:00:30，A 的超时在 10:02:00
	if rep.Alerts[0].Host != "https://b.example" || rep.Alerts[0].AlertType != "code" || rep.Alerts[0].Code != 500 {
		t.Fatalf("第一条报警异常: %+v", rep.Alerts[0])
	}
	if rep.Alerts[1].Host != "https://a.example" || rep.Alerts[1].AlertType != "timeout" {
		t.Fatalf("第二条报警异常: %+v", rep.Alerts[1])
	}
	// 日志字段转义应被还原
	if !strings.Contains(rep.Alerts[1].Msg, "|") {
		t.Fatalf("报警消息转义未还原: %q", rep.Alerts[1].Msg)
	}
}

func TestRunHostFilter(t *testing.T) {
	logDir := t.TempDir()
	fixtureLogs(t, logDir)

	start, _ := dayRange("2026-12-01")
	end, _ := dayRange("2026-12-02")
	rep, err := Run(&Request{
		LogDir: logDir, Sites: fixtureSites(), Start: start, End: end, HostID: "aaaa",
	})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if rep.HostFilter != "aaaa" {
		t.Fatalf("HostFilter=%q", rep.HostFilter)
	}
	if rep.Summary.Sites != 1 || len(rep.Sites) != 1 {
		t.Fatalf("host 过滤未生效: %+v", rep.Summary)
	}
	if rep.Sites[0].HostID != "aaaa" || rep.Sites[0].Total != 5 {
		t.Fatalf("过滤后的站点异常: %+v", rep.Sites[0])
	}
	if rep.Summary.Total != 5 || rep.Summary.Alerts != 1 {
		t.Fatalf("过滤后的统计异常: %+v", rep.Summary)
	}
}

func TestRunSingleDayDetail(t *testing.T) {
	logDir := t.TempDir()
	fixtureLogs(t, logDir)

	day, _ := dayRange("2026-12-01")
	rep, err := Run(&Request{
		LogDir: logDir, Sites: fixtureSites(), Start: day, End: day, CollectAlerts: true,
	})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if rep.DaysCount != 1 || len(rep.Days) != 1 {
		t.Fatalf("单日报表天数异常: %d", rep.DaysCount)
	}
	if len(rep.Sites) != 3 {
		t.Fatalf("单日站点行数=%d want 3", len(rep.Sites))
	}

	// 单日口径下 A 不包含第二天的 200ms 样本
	for _, row := range rep.Sites {
		if row.HostID == "aaaa" {
			if row.Total != 4 || row.Samples != 3 || row.AvgMs != 100 || row.MaxMs != 120 {
				t.Fatalf("单日站点 A 统计异常: %+v", row)
			}
		}
	}
}

func TestRunDaysForEmptyRange(t *testing.T) {
	logDir := t.TempDir()
	start, _ := dayRange("2026-12-01")
	end, _ := dayRange("2026-12-03")

	rep, err := Run(&Request{LogDir: logDir, Sites: fixtureSites(), Start: start, End: end})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if len(rep.Days) != 3 {
		t.Fatalf("没有日志时也应输出每天一行: %d", len(rep.Days))
	}
	for _, d := range rep.Days {
		if d.Total != 0 || d.Availability != 0 || d.Sites != 0 {
			t.Fatalf("空日期应全 0: %+v", d)
		}
	}
	if rep.Summary.Total != 0 || rep.Summary.SitesWithData != 0 || rep.Summary.Sites != 3 {
		t.Fatalf("空区间总览异常: %+v", rep.Summary)
	}
	if len(rep.Sites) != 3 {
		t.Fatalf("站点行数=%d", len(rep.Sites))
	}
}

func TestRunValidation(t *testing.T) {
	logDir := t.TempDir()
	sites := fixtureSites()

	if _, err := Run(&Request{LogDir: logDir, Sites: sites}); err == nil {
		t.Fatal("空日期应报错")
	}

	start, _ := dayRange("2026-12-05")
	end, _ := dayRange("2026-12-01")
	if _, err := Run(&Request{LogDir: logDir, Sites: sites, Start: start, End: end}); err == nil {
		t.Fatal("结束早于开始应报错")
	}

	start, _ = dayRange("2026-11-01")
	end, _ = dayRange("2026-12-31")
	if _, err := Run(&Request{LogDir: logDir, Sites: sites, Start: start, End: end}); err == nil ||
		!strings.Contains(err.Error(), strconv.Itoa(MaxRangeDays)) {
		t.Fatalf("超过最大天数应报错，实际: %v", err)
	}

	// hostID 带路径穿越时不能拼出日志路径
	evil := []*SiteMeta{{HostID: "../../etc/passwd", Host: "https://evil", CertExpireDays: 14}}
	start, _ = dayRange("2026-12-01")
	rep, err := Run(&Request{LogDir: logDir, Sites: evil, Start: start, End: start})
	if err != nil {
		t.Fatalf("非法 hostID 不应让报表失败: %v", err)
	}
	if rep.Summary.Sites != 0 || len(rep.Sites) != 0 {
		t.Fatalf("非法 hostID 应被过滤: %+v", rep.Summary)
	}
}

func TestAlertLimit(t *testing.T) {
	logDir := t.TempDir()
	var lines []string
	for i := 0; i < 10; i++ {
		ts := "2026-12-01 10:0" + strconv.Itoa(i) + ":00"
		lines = append(lines, mkLine("aaaa", "https://a.example", ts, "Alert", "Health", "https://a.example", 500, 10, "code", "状态码:500", "p1", "{}"))
	}
	writeLogFile(t, logDir, "aaaa", "20261201", lines)

	day, _ := dayRange("2026-12-01")
	rep, err := Run(&Request{
		LogDir: logDir, Sites: fixtureSites(), Start: day, End: day,
		CollectAlerts: true, AlertsLimit: 3,
	})
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if len(rep.Alerts) != 3 || !rep.AlertsTruncated {
		t.Fatalf("报警明细应截断到 3 条: len=%d truncated=%v", len(rep.Alerts), rep.AlertsTruncated)
	}
	if rep.Summary.Alerts != 10 {
		t.Fatalf("截断后报警数量统计应保持 10，实际 %d", rep.Summary.Alerts)
	}
}

func TestP95FromHist(t *testing.T) {
	h := make(histogram, histogramBuckets)
	h[100] = 95
	h[200] = 5
	if got := p95FromHist(h, 100); got != 1000 {
		t.Fatalf("P95=%d want 1000", got)
	}
	if got := p95FromHist(nil, 0); got != 0 {
		t.Fatalf("空直方图 P95=%d want 0", got)
	}

	// 全部落在 60s 及以上的桶时按 60s 封顶
	h2 := make(histogram, histogramBuckets)
	h2[histogramBuckets-1] = 10
	if got := p95FromHist(h2, 10); got != 60000 {
		t.Fatalf("上限桶 P95=%d want 60000", got)
	}
}

func TestParseLogLine(t *testing.T) {
	if _, ok := parseLogLine("too-short"); ok {
		t.Fatal("短行应解析失败")
	}
	if _, ok := parseLogLine("Info|2026-12-01 10:00:00|h|host|Health|u|200|10"); ok {
		t.Fatal("字段不足应解析失败")
	}
	line, ok := parseLogLine(mkLine("aaaa", "https://a.example", "2026-12-01 10:00:00", "Info", "Health", "https://a.example", 200, 123, "", "passed", "p1", "{}"))
	if !ok {
		t.Fatal("合法行应解析成功")
	}
	if line.code != 200 || line.ms != 123 || line.monitor != "p1" || line.uriType != "Health" {
		t.Fatalf("解析结果异常: %+v", line)
	}
}
