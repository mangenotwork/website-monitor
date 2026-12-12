package handler

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/report"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
)

// reportLogDirFn 返回监测日志目录。抽成变量是为了单测能把日志目录指到临时目录，
// 生产环境仍读取 app.yaml 的 logPath（与 dao 写日志时使用同一份配置）。
var reportLogDirFn = func() string {
	path, err := conf.YamlGetString("logPath")
	if err != nil || strings.TrimSpace(path) == "" {
		return "./log/"
	}
	return path
}

// ReportPage 渲染巡检报表页。
func ReportPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"report.html",
		ginH(gin.H{
			"nav": "report",
		}),
	)
}

// reportSiteMetas 组装报表需要的站点信息（含证书到期阈值）。
func reportSiteMetas() ([]*report.SiteMeta, error) {
	websiteDao := dao.NewWebsite()

	websites, _, err := websiteDao.SelectList()
	if err != nil {
		return nil, err
	}

	rules, ruleErr := websiteDao.GetAllAlarmRules()
	if ruleErr != nil {
		// 规则读取失败只意味着拿不到站点自定义证书阈值，报表仍可继续
		log.Error("巡检报表读取报警规则失败: ", ruleErr)
		rules = nil
	}

	out := make([]*report.SiteMeta, 0, len(websites))
	for _, w := range websites {
		meta := &report.SiteMeta{
			HostID:      w.HostID,
			Host:        w.Host,
			Notes:       w.Notes,
			MonitorRate: w.MonitorRate,
		}
		if rule := rules[w.HostID]; rule != nil {
			meta.CertExpireDays = rule.SSLCertificateExpire
		}
		out = append(out, meta)
	}
	return out, nil
}

// resolveReportHost 把 host 参数归一化为站点 ID；参数为空表示全部站点。
// 同时接受 hostID 与完整站点地址，方便直接拼接口链接。
func resolveReportHost(param string, sites []*report.SiteMeta) (string, error) {
	param = strings.TrimSpace(param)
	if param == "" {
		return "", nil
	}
	for _, s := range sites {
		if s.HostID == param || s.Host == param {
			return s.HostID, nil
		}
	}
	return "", fmt.Errorf("站点不存在或已删除")
}

// parseReportDate 解析 YYYY-MM-DD 日期，统一按服务器本地时区处理。
func parseReportDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("日期为空")
	}
	t, err := time.ParseInLocation(report.DateLayout, s, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("日期格式错误，应为 YYYY-MM-DD: %s", s)
	}
	return t, nil
}

// reportRangeFromQuery 解析 start/end/date 参数。
// 不传时默认“今天”；只传一端时按同一天处理。
func reportRangeFromQuery(c *ginHelper.GinCtx) (time.Time, time.Time, error) {
	startStr := strings.TrimSpace(c.GetQuery("start"))
	endStr := strings.TrimSpace(c.GetQuery("end"))
	dateStr := strings.TrimSpace(c.GetQuery("date"))

	today := time.Now().Format(report.DateLayout)
	if startStr == "" && endStr == "" && dateStr != "" {
		startStr, endStr = dateStr, dateStr
	}
	if startStr == "" && endStr == "" {
		startStr, endStr = today, today
	}
	if startStr == "" {
		startStr = endStr
	}
	if endStr == "" {
		endStr = startStr
	}

	start, err := parseReportDate(startStr)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := parseReportDate(endStr)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start, end, nil
}

// runReport 在给定日期区间执行统计；站点列表与 host 过滤在这里统一处理。
func runReport(c *ginHelper.GinCtx, start, end time.Time, collectAlerts bool, alertsLimit int) (*report.Report, error) {
	sites, err := reportSiteMetas()
	if err != nil {
		return nil, err
	}

	hostID, err := resolveReportHost(strings.TrimSpace(c.GetQuery("host")), sites)
	if err != nil {
		return nil, err
	}

	return report.Run(&report.Request{
		LogDir:        reportLogDirFn(),
		Sites:         sites,
		Start:         start,
		End:           end,
		HostID:        hostID,
		CollectAlerts: collectAlerts,
		AlertsLimit:   alertsLimit,
	})
}

// buildReport 根据当前请求参数执行一次统计。
func buildReport(c *ginHelper.GinCtx, collectAlerts bool, alertsLimit int) (*report.Report, error) {
	start, end, err := reportRangeFromQuery(c)
	if err != nil {
		return nil, err
	}
	return runReport(c, start, end, collectAlerts, alertsLimit)
}

// ReportSummary 返回区间巡检汇总：总览 + 每日汇总 + 站点汇总（不含报警明细）。
func ReportSummary(c *ginHelper.GinCtx) {
	rep, err := buildReport(c, false, 0)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(rep, "")
}

// ReportDay 返回某一天（默认今天）的每日汇总：站点明细 + 报警明细。
// 与 summary 共用同一套统计逻辑，日期区间收窄为一天。
func ReportDay(c *ginHelper.GinCtx) {
	dateStr := strings.TrimSpace(c.GetQuery("date"))
	if dateStr == "" {
		dateStr = time.Now().Format(report.DateLayout)
	}
	day, err := parseReportDate(dateStr)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	rep, err := runReport(c, day, day, true, 2000)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(rep, "")
}

// ReportExport 导出巡检报表：format=xlsx（默认，多 sheet）或 csv（带 BOM）。
func ReportExport(c *ginHelper.GinCtx) {
	format := strings.ToLower(strings.TrimSpace(c.GetQuery("format")))
	if format == "" {
		format = "xlsx"
	}
	if format != "xlsx" && format != "csv" {
		c.APIOutPutError(nil, "仅支持导出 xlsx 或 csv")
		return
	}

	rep, err := buildReport(c, true, report.DefaultAlertsLimit)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	var (
		body        []byte
		contentType string
	)
	switch format {
	case "csv":
		body, err = report.ExportCSV(rep)
		contentType = "text/csv; charset=utf-8"
	default:
		body, err = report.ExportXLSX(rep)
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	if err != nil {
		log.Error("生成巡检报表失败: ", err)
		c.APIOutPutError(err, "生成报表失败: "+err.Error())
		return
	}

	// 文件名由服务端生成且只含 ASCII 安全字符，直接用引号包住即可
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", report.ExportFilename(rep, format)))
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, contentType, body)
}
