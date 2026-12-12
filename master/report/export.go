package report

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// 导出文件的 sheet 名。
const (
	SheetOverview = "巡检总览"
	SheetDaily    = "每日汇总"
	SheetSites    = "站点汇总"
	SheetAlerts   = "报警明细"
)

// ExportFilename 生成导出文件名。文件名保持 ASCII，避免不同浏览器对中文文件名的处理差异。
func ExportFilename(rep *Report, format string) string {
	start := strings.ReplaceAll(rep.Start, "-", "")
	end := strings.ReplaceAll(rep.End, "-", "")

	name := "inspection-report-" + start
	if end != "" && end != start {
		name += "-" + end
	}

	ext := ".xlsx"
	if strings.EqualFold(format, "csv") {
		ext = ".csv"
	}
	return name + ext
}

// ExportXLSX 生成多 sheet 的巡检报表：总览、每日汇总、站点汇总、报警明细。
func ExportXLSX(rep *Report) ([]byte, error) {
	if rep == nil || rep.Summary == nil {
		return nil, fmt.Errorf("报表为空")
	}

	f := excelize.NewFile()
	defer func() {
		_ = f.Close()
	}()

	if err := f.SetSheetName("Sheet1", SheetOverview); err != nil {
		return nil, err
	}
	if _, err := f.NewSheet(SheetDaily); err != nil {
		return nil, err
	}
	if _, err := f.NewSheet(SheetSites); err != nil {
		return nil, err
	}
	if _, err := f.NewSheet(SheetAlerts); err != nil {
		return nil, err
	}

	styles, err := newXLSXStyles(f)
	if err != nil {
		return nil, err
	}

	if err := writeOverviewSheet(f, rep, styles); err != nil {
		return nil, err
	}
	if err := writeDailySheet(f, rep, styles); err != nil {
		return nil, err
	}
	if err := writeSitesSheet(f, rep, styles); err != nil {
		return nil, err
	}
	if err := writeAlertsSheet(f, rep, styles); err != nil {
		return nil, err
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type xlsxStyles struct {
	title   int
	label   int
	header  int
	text    int
	number  int
	percent int
}

func newXLSXStyles(f *excelize.File) (*xlsxStyles, error) {
	borders := []excelize.Border{
		{Type: "left", Color: "#D9D9DE", Style: 1},
		{Type: "top", Color: "#D9D9DE", Style: 1},
		{Type: "right", Color: "#D9D9DE", Style: 1},
		{Type: "bottom", Color: "#D9D9DE", Style: 1},
	}

	titleID, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 16, Color: "#27272A"},
	})
	if err != nil {
		return nil, err
	}

	labelID, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 11, Color: "#52525B"},
	})
	if err != nil {
		return nil, err
	}

	headerID, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 11, Color: "#27272A"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"#F1F1F3"}},
		Border:    borders,
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
	})
	if err != nil {
		return nil, err
	}

	textID, err := f.NewStyle(&excelize.Style{
		Border:    borders,
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
	})
	if err != nil {
		return nil, err
	}

	numberID, err := f.NewStyle(&excelize.Style{
		Border:    borders,
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
	})
	if err != nil {
		return nil, err
	}

	percentID, err := f.NewStyle(&excelize.Style{
		Border:    borders,
		NumFmt:    2, // 0.00
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
	})
	if err != nil {
		return nil, err
	}

	return &xlsxStyles{title: titleID, label: labelID, header: headerID, text: textID, number: numberID, percent: percentID}, nil
}

// setCell 写入一个单元格，集中处理坐标转换。
func setCell(f *excelize.File, sheet string, row, col int, value interface{}) error {
	cell, err := excelize.CoordinatesToCellName(col, row)
	if err != nil {
		return err
	}
	return f.SetCellValue(sheet, cell, value)
}

func setRow(f *excelize.File, sheet string, row int, values []interface{}) error {
	for i, v := range values {
		if err := setCell(f, sheet, row, i+1, v); err != nil {
			return err
		}
	}
	return nil
}

func setRangeStyle(f *excelize.File, sheet string, row, colFrom, colTo, style int) error {
	from, err := excelize.CoordinatesToCellName(colFrom, row)
	if err != nil {
		return err
	}
	to, err := excelize.CoordinatesToCellName(colTo, row)
	if err != nil {
		return err
	}
	return f.SetCellStyle(sheet, from, to, style)
}

func writeOverviewSheet(f *excelize.File, rep *Report, st *xlsxStyles) error {
	const sheet = SheetOverview

	if err := setCell(f, sheet, 1, 1, "Website Monitor 巡检报表"); err != nil {
		return err
	}
	if err := f.MergeCell(sheet, "A1", "D1"); err != nil {
		return err
	}
	if err := f.SetCellStyle(sheet, "A1", "D1", st.title); err != nil {
		return err
	}
	if err := f.SetRowHeight(sheet, 1, 26); err != nil {
		return err
	}

	meta := []struct {
		label string
		value string
	}{
		{"报表范围", rangeText(rep)},
		{"生成时间", time.Now().Format("2006-01-02 15:04:05")},
		{"站点筛选", hostFilterText(rep)},
		{"统计口径", "可用率 = 可达样本/样本总数；状态码 1~499 视为可达，0/5xx/超时视为不可达；P95 由 10ms 直方图近似"},
		{"数据来源", "站点监测日志（log/<hostID>_<日期>.log）"},
	}
	for i, m := range meta {
		row := i + 2
		if err := setCell(f, sheet, row, 1, m.label); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), st.label); err != nil {
			return err
		}
		if err := setCell(f, sheet, row, 2, m.value); err != nil {
			return err
		}
		if err := f.MergeCell(sheet, fmt.Sprintf("B%d", row), fmt.Sprintf("E%d", row)); err != nil {
			return err
		}
	}

	headerRow := 8
	headers := []interface{}{"指标", "数值", "说明"}
	if err := setRow(f, sheet, headerRow, headers); err != nil {
		return err
	}
	if err := setRangeStyle(f, sheet, headerRow, 1, 3, st.header); err != nil {
		return err
	}

	s := rep.Summary
	rows := [][]interface{}{
		{"覆盖站点", s.Sites, "本次统计的配置站点数"},
		{"有数据站点", s.SitesWithData, "区间内至少上报过一次的站点"},
		{"参与探针", s.Probes, "上报过样本的探针数"},
		{"样本总数", s.Total, "含失败样本"},
		{"可达样本", s.Up, "状态码 1~499"},
		{"可用率", fmt.Sprintf("%.2f%%", s.Availability), "可达样本/样本总数"},
		{"平均响应", fmt.Sprintf("%d ms", s.AvgMs), "仅统计成功拿到耗时的样本"},
		{"P95 响应", fmt.Sprintf("%d ms", s.P95Ms), "10ms 直方图近似"},
		{"峰值响应", fmt.Sprintf("%d ms", s.MaxMs), "区间内最大耗时"},
		{"报警次数", s.Alerts, "日志中 LogType=Alert 的记录数"},
		{"报警站点", s.AlertSites, "区间内出现过报警的站点数"},
		{"证书临期站点", s.CertWarn, "证书剩余天数低于站点阈值的站点数"},
	}
	for i, r := range rows {
		row := headerRow + 1 + i
		if err := setRow(f, sheet, row, r); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 1, 3, st.text); err != nil {
			return err
		}
	}

	noteRow := headerRow + len(rows) + 2
	notes := []string{
		"说明：",
		"1. 数据来自监测日志，报警表被清理或告警被降噪不会影响历史统计。",
		"2. 系统日志（对照组/Ping 基线异常）属于探针侧网络问题，不计入站点可用率。",
		"3. 某天没有日志时对应行显示 0，表示当天没有采样，不等于站点不可用。",
	}
	for i, n := range notes {
		if err := setCell(f, sheet, noteRow+i, 1, n); err != nil {
			return err
		}
		if err := f.MergeCell(sheet, fmt.Sprintf("A%d", noteRow+i), fmt.Sprintf("E%d", noteRow+i)); err != nil {
			return err
		}
	}
	if rep.AlertsTruncated {
		if err := setCell(f, sheet, noteRow+len(notes), 1,
			fmt.Sprintf("报警明细超过 %d 条，导出已截断；数量统计不受影响。", DefaultAlertsLimit)); err != nil {
			return err
		}
	}

	if err := f.SetColWidth(sheet, "A", "A", 16); err != nil {
		return err
	}
	if err := f.SetColWidth(sheet, "B", "B", 42); err != nil {
		return err
	}
	if err := f.SetColWidth(sheet, "C", "E", 22); err != nil {
		return err
	}
	return nil
}

func writeDailySheet(f *excelize.File, rep *Report, st *xlsxStyles) error {
	const sheet = SheetDaily

	headers := []interface{}{
		"日期", "样本数", "可达数", "可用率(%)", "平均响应(ms)", "P95(ms)", "峰值(ms)",
		"报警次数", "有数据站点", "异常站点", "证书临期站点",
	}
	if err := setRow(f, sheet, 1, headers); err != nil {
		return err
	}
	if err := setRangeStyle(f, sheet, 1, 1, len(headers), st.header); err != nil {
		return err
	}

	for i, day := range rep.Days {
		row := i + 2
		values := []interface{}{
			day.Date, day.Total, day.Up, day.Availability, day.AvgMs, day.P95Ms, day.MaxMs,
			day.Alerts, day.Sites, day.AlertSites, day.CertWarn,
		}
		if err := setRow(f, sheet, row, values); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 1, 7, st.text); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheet, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.percent); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheet, fmt.Sprintf("B%d", row), fmt.Sprintf("C%d", row), st.number); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 5, 7, st.number); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 8, 11, st.number); err != nil {
			return err
		}
	}

	lastRow := len(rep.Days) + 1
	if lastRow >= 2 {
		if err := f.AutoFilter(sheet, fmt.Sprintf("A1:K%d", lastRow), nil); err != nil {
			return err
		}
	}
	if err := f.SetPanes(sheet, &excelize.Panes{
		Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
	}); err != nil {
		return err
	}

	widths := map[string]float64{"A": 13, "B": 11, "C": 11, "D": 12, "E": 14, "F": 10, "G": 10, "H": 11, "I": 12, "J": 12, "K": 14}
	for col, width := range widths {
		if err := f.SetColWidth(sheet, col, col, width); err != nil {
			return err
		}
	}
	return nil
}

func writeSitesSheet(f *excelize.File, rep *Report, st *xlsxStyles) error {
	const sheet = SheetSites

	headers := []interface{}{
		"站点", "备注", "样本数", "可达数", "可用率(%)", "平均响应(ms)", "P95(ms)", "峰值(ms)",
		"报警次数", "报警构成", "证书剩余(天)", "TLS 版本", "探针", "最近上报",
	}
	if err := setRow(f, sheet, 1, headers); err != nil {
		return err
	}
	if err := setRangeStyle(f, sheet, 1, 1, len(headers), st.header); err != nil {
		return err
	}

	for i, site := range rep.Sites {
		row := i + 2
		cert := interface{}("—")
		if site.CertDays > 0 {
			cert = site.CertDays
		}
		probes := strings.Join(site.Probes, "、")
		if probes == "" {
			probes = "—"
		}
		last := site.LastTime
		if last == "" {
			last = "—"
		}
		values := []interface{}{
			site.Host, site.Notes, site.Total, site.Up, site.Availability, site.AvgMs, site.P95Ms, site.MaxMs,
			site.Alerts, alertBreakdown(site.AlertTypes), cert, site.TLSVersion, probes, last,
		}
		if err := setRow(f, sheet, row, values); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 1, 2, st.text); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 10, 14, st.text); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheet, fmt.Sprintf("E%d", row), fmt.Sprintf("E%d", row), st.percent); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 3, 4, st.number); err != nil {
			return err
		}
		if err := setRangeStyle(f, sheet, row, 6, 9, st.number); err != nil {
			return err
		}
		if site.CertDays > 0 {
			if err := f.SetCellStyle(sheet, fmt.Sprintf("K%d", row), fmt.Sprintf("K%d", row), st.number); err != nil {
				return err
			}
		}
	}

	lastRow := len(rep.Sites) + 1
	if lastRow >= 2 {
		if err := f.AutoFilter(sheet, fmt.Sprintf("A1:N%d", lastRow), nil); err != nil {
			return err
		}
	}
	if err := f.SetPanes(sheet, &excelize.Panes{
		Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
	}); err != nil {
		return err
	}

	widths := map[string]float64{
		"A": 34, "B": 22, "C": 10, "D": 10, "E": 11, "F": 13, "G": 10, "H": 10,
		"I": 10, "J": 30, "K": 12, "L": 14, "M": 24, "N": 19,
	}
	for col, width := range widths {
		if err := f.SetColWidth(sheet, col, col, width); err != nil {
			return err
		}
	}
	return nil
}

func writeAlertsSheet(f *excelize.File, rep *Report, st *xlsxStyles) error {
	const sheet = SheetAlerts

	headers := []interface{}{"时间", "站点", "备注", "类型", "监测类型", "URI", "状态码", "耗时(ms)", "说明", "探针"}
	if err := setRow(f, sheet, 1, headers); err != nil {
		return err
	}
	if err := setRangeStyle(f, sheet, 1, 1, len(headers), st.header); err != nil {
		return err
	}

	if len(rep.Alerts) == 0 {
		if err := setCell(f, sheet, 2, 1, "该区间没有报警记录"); err != nil {
			return err
		}
		if err := f.MergeCell(sheet, "A2", "J2"); err != nil {
			return err
		}
	} else {
		for i, a := range rep.Alerts {
			row := i + 2
			code := interface{}("—")
			if a.Code > 0 {
				code = a.Code
			}
			ms := interface{}("—")
			if a.Ms > 0 {
				ms = a.Ms
			}
			monitor := a.Monitor
			if monitor == "" {
				monitor = "—"
			}
			values := []interface{}{
				a.Time, a.Host, a.Notes, AlertTypeText(a.AlertType), uriTypeText(a.UriType),
				a.Uri, code, ms, a.Msg, monitor,
			}
			if err := setRow(f, sheet, row, values); err != nil {
				return err
			}
			if err := setRangeStyle(f, sheet, row, 1, 10, st.text); err != nil {
				return err
			}
		}

		lastRow := len(rep.Alerts) + 1
		if err := f.AutoFilter(sheet, fmt.Sprintf("A1:J%d", lastRow), nil); err != nil {
			return err
		}
		if err := f.SetPanes(sheet, &excelize.Panes{
			Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
		}); err != nil {
			return err
		}
	}

	widths := map[string]float64{"A": 19, "B": 34, "C": 20, "D": 14, "E": 10, "F": 48, "G": 8, "H": 10, "I": 48, "J": 16}
	for col, width := range widths {
		if err := f.SetColWidth(sheet, col, col, width); err != nil {
			return err
		}
	}
	return nil
}

// rangeText 返回报表范围的展示文本。
func rangeText(rep *Report) string {
	if rep.Start == rep.End || rep.End == "" {
		return rep.Start
	}
	return fmt.Sprintf("%s ~ %s（%d 天）", rep.Start, rep.End, rep.DaysCount)
}

func hostFilterText(rep *Report) string {
	if rep.HostFilter == "" {
		return "全部站点"
	}
	return rep.HostFilter
}

// alertBreakdown 把各类报警数量拼成可读文本，按数量从多到少排序。
func alertBreakdown(m map[string]int64) string {
	if len(m) == 0 {
		return "—"
	}

	type item struct {
		key   string
		count int64
	}
	list := make([]item, 0, len(m))
	for k, v := range m {
		list = append(list, item{key: k, count: v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].count != list[j].count {
			return list[i].count > list[j].count
		}
		return list[i].key < list[j].key
	})

	parts := make([]string, 0, len(list))
	for _, it := range list {
		parts = append(parts, fmt.Sprintf("%s %d", AlertTypeText(it.key), it.count))
	}
	return strings.Join(parts, "；")
}

// uriTypeText 把监测 URI 类型转成中文。
func uriTypeText(t string) string {
	switch t {
	case "Health":
		return "首页"
	case "Random":
		return "随机页面"
	case "Point":
		return "监测点"
	case "SSL":
		return "证书"
	case "Probe":
		return "探针"
	case "":
		return "—"
	default:
		return t
	}
}

// ExportCSV 生成 UTF-8 BOM 的 CSV 报表，分节包含总览、每日汇总、站点汇总与报警明细。
// 加 BOM 是为了 Excel 直接双击打开时中文不乱码。
func ExportCSV(rep *Report) ([]byte, error) {
	if rep == nil || rep.Summary == nil {
		return nil, fmt.Errorf("报表为空")
	}

	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(&buf)

	write := func(row ...string) error {
		return w.Write(row)
	}
	blank := func() error { return w.Write([]string{}) }

	if err := write("Website Monitor 巡检报表"); err != nil {
		return nil, err
	}
	if err := write("报表范围", rangeText(rep)); err != nil {
		return nil, err
	}
	if err := write("生成时间", time.Now().Format("2006-01-02 15:04:05")); err != nil {
		return nil, err
	}
	if err := write("站点筛选", hostFilterText(rep)); err != nil {
		return nil, err
	}
	if err := write("统计口径", "可用率 = 可达样本/样本总数；状态码 1~499 视为可达"); err != nil {
		return nil, err
	}

	if err := blank(); err != nil {
		return nil, err
	}
	if err := write("总览"); err != nil {
		return nil, err
	}
	if err := write("指标", "数值", "说明"); err != nil {
		return nil, err
	}
	s := rep.Summary
	summaryRows := [][]string{
		{"覆盖站点", strconv.Itoa(s.Sites), "配置站点数"},
		{"有数据站点", strconv.Itoa(s.SitesWithData), "区间内至少上报过一次"},
		{"参与探针", strconv.Itoa(s.Probes), "上报过样本的探针数"},
		{"样本总数", strconv.FormatInt(s.Total, 10), "含失败样本"},
		{"可达样本", strconv.FormatInt(s.Up, 10), "状态码 1~499"},
		{"可用率", fmt.Sprintf("%.2f", s.Availability), "%"},
		{"平均响应", strconv.FormatInt(s.AvgMs, 10), "ms"},
		{"P95", strconv.FormatInt(s.P95Ms, 10), "ms"},
		{"峰值", strconv.FormatInt(s.MaxMs, 10), "ms"},
		{"报警次数", strconv.FormatInt(s.Alerts, 10), "LogType=Alert"},
		{"报警站点", strconv.Itoa(s.AlertSites), "区间内出现过报警"},
		{"证书临期站点", strconv.Itoa(s.CertWarn), "低于站点证书阈值"},
	}
	for _, r := range summaryRows {
		if err := write(r...); err != nil {
			return nil, err
		}
	}

	if err := blank(); err != nil {
		return nil, err
	}
	if err := write("每日汇总"); err != nil {
		return nil, err
	}
	if err := write("日期", "样本数", "可达数", "可用率(%)", "平均响应(ms)", "P95(ms)", "峰值(ms)",
		"报警次数", "有数据站点", "异常站点", "证书临期站点"); err != nil {
		return nil, err
	}
	for _, d := range rep.Days {
		if err := write(
			d.Date,
			strconv.FormatInt(d.Total, 10),
			strconv.FormatInt(d.Up, 10),
			fmt.Sprintf("%.2f", d.Availability),
			strconv.FormatInt(d.AvgMs, 10),
			strconv.FormatInt(d.P95Ms, 10),
			strconv.FormatInt(d.MaxMs, 10),
			strconv.FormatInt(d.Alerts, 10),
			strconv.Itoa(d.Sites),
			strconv.Itoa(d.AlertSites),
			strconv.Itoa(d.CertWarn),
		); err != nil {
			return nil, err
		}
	}

	if err := blank(); err != nil {
		return nil, err
	}
	if err := write("站点汇总"); err != nil {
		return nil, err
	}
	if err := write("站点", "备注", "样本数", "可达数", "可用率(%)", "平均响应(ms)", "P95(ms)", "峰值(ms)",
		"报警次数", "报警构成", "证书剩余(天)", "TLS 版本", "探针", "最近上报"); err != nil {
		return nil, err
	}
	for _, site := range rep.Sites {
		cert := "—"
		if site.CertDays > 0 {
			cert = strconv.Itoa(site.CertDays)
		}
		probes := strings.Join(site.Probes, "、")
		if probes == "" {
			probes = "—"
		}
		last := site.LastTime
		if last == "" {
			last = "—"
		}
		if err := write(
			site.Host,
			site.Notes,
			strconv.FormatInt(site.Total, 10),
			strconv.FormatInt(site.Up, 10),
			fmt.Sprintf("%.2f", site.Availability),
			strconv.FormatInt(site.AvgMs, 10),
			strconv.FormatInt(site.P95Ms, 10),
			strconv.FormatInt(site.MaxMs, 10),
			strconv.FormatInt(site.Alerts, 10),
			alertBreakdown(site.AlertTypes),
			cert,
			site.TLSVersion,
			probes,
			last,
		); err != nil {
			return nil, err
		}
	}

	if err := blank(); err != nil {
		return nil, err
	}
	if err := write("报警明细"); err != nil {
		return nil, err
	}
	if err := write("时间", "站点", "备注", "类型", "监测类型", "URI", "状态码", "耗时(ms)", "说明", "探针"); err != nil {
		return nil, err
	}
	if len(rep.Alerts) == 0 {
		if err := write("该区间没有报警记录"); err != nil {
			return nil, err
		}
	}
	for _, a := range rep.Alerts {
		code := "—"
		if a.Code > 0 {
			code = strconv.Itoa(a.Code)
		}
		ms := "—"
		if a.Ms > 0 {
			ms = strconv.FormatInt(a.Ms, 10)
		}
		monitor := a.Monitor
		if monitor == "" {
			monitor = "—"
		}
		if err := write(
			a.Time,
			a.Host,
			a.Notes,
			AlertTypeText(a.AlertType),
			uriTypeText(a.UriType),
			a.Uri,
			code,
			ms,
			a.Msg,
			monitor,
		); err != nil {
			return nil, err
		}
	}
	if rep.AlertsTruncated {
		if err := write(fmt.Sprintf("报警明细超过 %d 条，已截断；数量统计不受影响。", DefaultAlertsLimit)); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
