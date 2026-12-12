package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
	"website-monitor/master/report"
)

// setupReportTestDB 初始化临时 DB，写入两个站点（A 有自定义证书阈值，B 用默认值）。
func setupReportTestDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_handler_report_test.db"
	_ = os.Remove(dbPath)
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	sites := []*entity.Website{
		{HostID: "aaaa", Host: "https://a.example", Notes: "站点 A", MonitorRate: 15},
		{HostID: "bbbb", Host: "https://b.example", Notes: "站点 B", MonitorRate: 30},
	}
	for _, site := range sites {
		if err := dao.DB.Set(dao.WebSiteTable, site.HostID, site); err != nil {
			t.Fatalf("写入站点失败: %v", err)
		}
	}
	rule := &entity.WebsiteAlarmRule{
		HostID:               "aaaa",
		Host:                 "https://a.example",
		SSLCertificateExpire: 30,
	}
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, "aaaa", rule); err != nil {
		t.Fatalf("写入报警规则失败: %v", err)
	}
}

// reportLogLine 按落盘格式拼一行日志（第 19 字段是 metrics JSON）。
func reportLogLine(hostID, host, timeStr, logType, uriType, uri string, code int, ms int64,
	alertType, msg, probe, metrics string) string {
	fields := []string{
		logType, timeStr, hostID, host, uriType, uri,
		itoa(code), itoa64(ms),
		"", "0", "0", "", "0", msg, alertType, probe, "10.0.0.1", "", metrics,
	}
	return strings.Join(fields, "|") + "|"
}

func itoa(n int) string     { return strconv.Itoa(n) }
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// 造日志夹具：A 两天（第二天带 5 天证书），B 一天。
func setupReportTestLogs(t *testing.T, dir string) {
	t.Helper()
	lines := map[string][]string{
		"aaaa_20261201": {
			reportLogLine("aaaa", "https://a.example", "2026-12-01 10:00:00", "Info", "Health", "https://a.example", 200, 120, "", "passed", "p1", `{"certDays":30,"tlsVersion":"TLS 1.3"}`),
			reportLogLine("aaaa", "https://a.example", "2026-12-01 10:01:00", "Alert", "Health", "https://a.example", 0, 0, "timeout", "请求超时 : i/o timeout", "p1", "{}"),
			reportLogLine("aaaa", "https://a.example", "2026-12-01 10:02:00", "Info", "Health", "https://a.example", 200, 100, "", "passed", "p1", "{}"),
		},
		"aaaa_20261202": {
			reportLogLine("aaaa", "https://a.example", "2026-12-02 10:00:00", "Info", "Health", "https://a.example", 200, 200, "", "passed", "p1", `{"certDays":5,"tlsVersion":"TLS 1.3"}`),
		},
		"bbbb_20261201": {
			reportLogLine("bbbb", "https://b.example", "2026-12-01 10:00:00", "Info", "Health", "https://b.example", 200, 50, "", "passed", "p2", "{}"),
		},
	}
	for name, rows := range lines {
		path := filepath.Join(dir, name+".log")
		if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
			t.Fatalf("写入日志失败: %v", err)
		}
	}
}

// setupReportTest 准备 DB、日志目录，并把 handler 的日志目录解析指向临时目录。
func setupReportTest(t *testing.T) {
	t.Helper()
	setupReportTestDB(t)
	dir := t.TempDir()
	setupReportTestLogs(t, dir)

	old := reportLogDirFn
	reportLogDirFn = func() string { return dir }
	t.Cleanup(func() { reportLogDirFn = old })
}

func newReportCtx(t *testing.T, target string) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	return &ginHelper.GinCtx{Context: c}, w
}

func TestReportSummaryHandler(t *testing.T) {
	setupReportTest(t)

	ctx, w := newReportCtx(t, "/api/report/summary?start=2026-12-01&end=2026-12-02")
	ReportSummary(ctx)

	var reply struct {
		Code int           `json:"code"`
		Msg  string        `json:"msg"`
		Data report.Report `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 {
		t.Fatalf("接口应成功: %s", w.Body.String())
	}

	rep := reply.Data
	if rep.DaysCount != 2 || len(rep.Days) != 2 {
		t.Fatalf("天数异常: %d/%d", rep.DaysCount, len(rep.Days))
	}
	if rep.Days[0].Date != "2026-12-01" || rep.Days[0].Total != 4 || rep.Days[0].Up != 3 || rep.Days[0].Alerts != 1 {
		t.Fatalf("12-01 每日汇总异常: %+v", rep.Days[0])
	}
	if rep.Summary.Sites != 2 || rep.Summary.Total != 5 || rep.Summary.Up != 4 || rep.Summary.Alerts != 1 {
		t.Fatalf("总览异常: %+v", rep.Summary)
	}
	// 站点 A 自定义阈值为 30 天，最新证书剩 5 天 → 一个证书临期站点
	if rep.Summary.CertWarn != 1 {
		t.Fatalf("证书临期=%d want 1: %+v", rep.Summary.CertWarn, rep.Summary)
	}
	if len(rep.Sites) != 2 {
		t.Fatalf("站点行数=%d want 2", len(rep.Sites))
	}
}

func TestReportSummaryHostFilterAndErrors(t *testing.T) {
	setupReportTest(t)

	ctx, w := newReportCtx(t, "/api/report/summary?start=2026-12-01&end=2026-12-02&host=aaaa")
	ReportSummary(ctx)
	var filtered struct {
		Code int           `json:"code"`
		Data report.Report `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if filtered.Code != 0 || filtered.Data.Summary.Sites != 1 || len(filtered.Data.Sites) != 1 {
		t.Fatalf("按站点筛选失败: %s", w.Body.String())
	}

	// 同时支持用完整站点地址筛选
	ctx, w = newReportCtx(t, "/api/report/summary?start=2026-12-01&end=2026-12-02&host="+
		"https%3A%2F%2Fa.example")
	ReportSummary(ctx)
	_ = json.Unmarshal(w.Body.Bytes(), &filtered)
	if filtered.Code != 0 || filtered.Data.Summary.Sites != 1 {
		t.Fatalf("按站点地址筛选失败: %s", w.Body.String())
	}

	for _, target := range []string{
		"/api/report/summary?start=2026-12-01&end=2026-12-02&host=zzzz", // 不存在的站点
		"/api/report/summary?start=2026-13-01&end=2026-12-02",           // 日期格式错误
		"/api/report/summary?start=2026-11-01&end=2026-12-31",           // 超过 31 天
	} {
		ctx, w = newReportCtx(t, target)
		ReportSummary(ctx)
		var reply struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &reply)
		if reply.Code == 0 {
			t.Fatalf("%s 应返回错误: %s", target, w.Body.String())
		}
	}

	ctx, w = newReportCtx(t, "/api/report/summary?start=2026-11-01&end=2026-12-31")
	ReportSummary(ctx)
	if !strings.Contains(w.Body.String(), "最多 31 天") {
		t.Fatalf("超范围提示异常: %s", w.Body.String())
	}
}

func TestReportDayHandler(t *testing.T) {
	setupReportTest(t)

	ctx, w := newReportCtx(t, "/api/report/day?date=2026-12-01")
	ReportDay(ctx)

	var reply struct {
		Code int           `json:"code"`
		Data report.Report `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 {
		t.Fatalf("接口应成功: %s", w.Body.String())
	}
	if reply.Data.DaysCount != 1 || len(reply.Data.Days) != 1 || reply.Data.Days[0].Date != "2026-12-01" {
		t.Fatalf("日报日期异常: %+v", reply.Data.Days)
	}
	if len(reply.Data.Sites) != 2 {
		t.Fatalf("日报站点行数=%d want 2", len(reply.Data.Sites))
	}
	if len(reply.Data.Alerts) != 1 || reply.Data.Alerts[0].AlertType != "timeout" ||
		!strings.Contains(reply.Data.Alerts[0].Msg, "请求超时") {
		t.Fatalf("日报报警明细异常: %+v", reply.Data.Alerts)
	}

	ctx, w = newReportCtx(t, "/api/report/day?date=bad-date")
	ReportDay(ctx)
	if !strings.Contains(w.Body.String(), "日期格式错误") {
		t.Fatalf("非法日期应报错: %s", w.Body.String())
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestReportExportHandler(t *testing.T) {
	setupReportTest(t)

	ctx, w := newReportCtx(t, "/api/report/export?start=2026-12-01&end=2026-12-02&format=xlsx")
	ReportExport(ctx)
	if w.Code != http.StatusOK {
		t.Fatalf("导出 xlsx 失败: %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "spreadsheetml") {
		t.Fatalf("xlsx Content-Type=%q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".xlsx") {
		t.Fatalf("xlsx Content-Disposition=%q", cd)
	}
	if body := w.Body.Bytes(); len(body) < 2 || body[0] != 'P' || body[1] != 'K' {
		t.Fatalf("xlsx 内容不是 zip: % x", body[:minInt(len(body), 4)])
	}

	ctx, w = newReportCtx(t, "/api/report/export?start=2026-12-01&end=2026-12-02&format=csv")
	ReportExport(ctx)
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("csv Content-Type=%q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, ".csv") {
		t.Fatalf("csv Content-Disposition=%q", cd)
	}
	if body := w.Body.Bytes(); !strings.HasPrefix(string(body), "\xEF\xBB\xBF") {
		t.Fatalf("csv 缺少 BOM: % x", body[:minInt(len(body), 4)])
	}

	ctx, w = newReportCtx(t, "/api/report/export?start=2026-12-01&end=2026-12-02&format=pdf")
	ReportExport(ctx)
	if !strings.Contains(w.Body.String(), "仅支持导出 xlsx 或 csv") {
		t.Fatalf("非法格式应报错: %s", w.Body.String())
	}
}
