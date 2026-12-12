package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// buildFixtureReport 生成一份两天、三个站点的报表，供导出测试使用。
func buildFixtureReport(t *testing.T) *Report {
	t.Helper()
	logDir := t.TempDir()
	fixtureLogs(t, logDir)

	start, _ := time.ParseInLocation(DateLayout, "2026-12-01", time.Local)
	end, _ := time.ParseInLocation(DateLayout, "2026-12-02", time.Local)
	rep, err := Run(&Request{
		LogDir:        logDir,
		Sites:         fixtureSites(),
		Start:         start,
		End:           end,
		CollectAlerts: true,
	})
	if err != nil {
		t.Fatalf("构造测试报表失败: %v", err)
	}
	return rep
}

func TestExportXLSX(t *testing.T) {
	rep := buildFixtureReport(t)

	data, err := ExportXLSX(rep)
	if err != nil {
		t.Fatalf("导出 xlsx 失败: %v", err)
	}
	if len(data) == 0 || data[0] != 'P' || data[1] != 'K' {
		t.Fatalf("xlsx 不是 zip 格式，前几个字节: % x", data[:minInt(len(data), 4)])
	}

	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("打开导出的 xlsx 失败: %v", err)
	}
	defer func() {
		_ = f.Close()
	}()

	sheets := f.GetSheetList()
	wantSheets := []string{SheetOverview, SheetDaily, SheetSites, SheetAlerts}
	for _, name := range wantSheets {
		found := false
		for _, got := range sheets {
			if got == name {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("缺少 sheet %q，实际: %v", name, sheets)
		}
	}

	if v, _ := f.GetCellValue(SheetOverview, "A1"); !strings.Contains(v, "巡检报表") {
		t.Fatalf("总览标题异常: %q", v)
	}
	if v, _ := f.GetCellValue(SheetOverview, "B2"); !strings.Contains(v, "2026-12-01") {
		t.Fatalf("总览报表范围异常: %q", v)
	}

	rows, err := f.GetRows(SheetDaily)
	if err != nil {
		t.Fatalf("读取每日汇总失败: %v", err)
	}
	if len(rows) != 3 { // 表头 + 两天
		t.Fatalf("每日汇总行数=%d want 3", len(rows))
	}
	if len(rows[1]) < 4 || rows[1][0] != "2026-12-01" || rows[1][1] != "6" {
		t.Fatalf("每日汇总第一行异常: %v", rows[1])
	}

	siteRows, err := f.GetRows(SheetSites)
	if err != nil {
		t.Fatalf("读取站点汇总失败: %v", err)
	}
	if len(siteRows) != 4 { // 表头 + 三个站点
		t.Fatalf("站点汇总行数=%d want 4", len(siteRows))
	}
	hostsSeen := map[string]bool{}
	for _, row := range siteRows[1:] {
		if len(row) > 0 {
			hostsSeen[row[0]] = true
		}
	}
	for _, host := range []string{"https://a.example", "https://b.example", "https://c.example"} {
		if !hostsSeen[host] {
			t.Fatalf("站点汇总缺少 %q: %v", host, siteRows)
		}
	}

	alertRows, err := f.GetRows(SheetAlerts)
	if err != nil {
		t.Fatalf("读取报警明细失败: %v", err)
	}
	if len(alertRows) != 3 { // 表头 + 两条报警
		t.Fatalf("报警明细行数=%d want 3", len(alertRows))
	}
	if len(alertRows[1]) < 4 || !strings.Contains(alertRows[1][1], "b.example") {
		t.Fatalf("报警明细第一行异常: %v", alertRows[1])
	}
	if alertRows[1][3] != "状态码异常" {
		t.Fatalf("报警类型未转中文: %v", alertRows[1])
	}
}

func TestExportCSV(t *testing.T) {
	rep := buildFixtureReport(t)

	data, err := ExportCSV(rep)
	if err != nil {
		t.Fatalf("导出 csv 失败: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("\xEF\xBB\xBF")) {
		t.Fatal("csv 缺少 UTF-8 BOM，Excel 打开中文会乱码")
	}

	text := string(data)
	for _, want := range []string{"Website Monitor 巡检报表", "每日汇总", "站点汇总", "报警明细",
		"2026-12-01", "https://a.example", "状态码异常"} {
		if !strings.Contains(text, want) {
			t.Fatalf("csv 缺少 %q", want)
		}
	}
}

func TestExportFilename(t *testing.T) {
	rep := &Report{Start: "2026-12-01", End: "2026-12-02"}
	if got := ExportFilename(rep, "xlsx"); got != "inspection-report-20261201-20261202.xlsx" {
		t.Fatalf("文件名=%q", got)
	}
	if got := ExportFilename(rep, "csv"); got != "inspection-report-20261201-20261202.csv" {
		t.Fatalf("文件名=%q", got)
	}

	rep.End = rep.Start
	if got := ExportFilename(rep, "xlsx"); got != "inspection-report-20261201.xlsx" {
		t.Fatalf("单日文件名=%q", got)
	}
}

func TestExportNilReport(t *testing.T) {
	if _, err := ExportXLSX(nil); err == nil {
		t.Fatal("空报表应报错")
	}
	if _, err := ExportCSV(&Report{}); err == nil {
		t.Fatal("缺少 Summary 应报错")
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
