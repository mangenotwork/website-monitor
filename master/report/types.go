// Package report 汇总站点监测日志，生成巡检报表（每日汇总 + 区间统计）与导出文件。
//
// 数据来源是 master 落盘的按天日志（log/<hostID>_<YYYYMMDD>.log），而不是报警表：
// 日志是监测样本的原始记录，即使报警被清理、告警被降噪，历史采样仍可复核。
// 统计口径与站点抽屉图表保持一致：状态码 1~499 视为“可达”，其余（0/5xx/超时）视为不可达。
package report

import (
	"time"

	"website-monitor/master/constname"
)

const (
	// MaxRangeDays 单次巡检报表最多覆盖天数。区间扫描按站点 × 天数读日志，
	// 限制范围既保证接口响应时间，也避免一次导出几十万行。
	MaxRangeDays = 31

	// DefaultAlertsLimit 一次报表最多携带的报警明细行数；超过后只统计数量，
	// 避免几十个站点 × 一个月的报警明细把响应体撑爆。
	DefaultAlertsLimit = 5000

	// histogramBuckets / histogramStepMs 用于近似 P95 的响应时间直方图。
	// 与 master/dao 的图表实现一致：10ms 一档，最高 60s。
	histogramBuckets = 6001
	histogramStepMs  = 10
)

// SiteMeta 报表需要的最小站点信息。
type SiteMeta struct {
	HostID         string // 站点 ID，也是日志文件名前缀
	Host           string // 站点地址
	Notes          string // 备注
	MonitorRate    int64  // 监测频率（秒），仅用于页面展示与说明
	CertExpireDays int64  // 证书到期报警阈值（天），0 表示使用默认值
}

// CertLimit 返回该站点实际使用的证书到期预警阈值。
func (s *SiteMeta) CertLimit() int64 {
	if s == nil || s.CertExpireDays <= 0 {
		return constname.DefaultSSLCertificateExpire
	}
	return s.CertExpireDays
}

// Request 一次巡检报表请求。
type Request struct {
	LogDir string      // 日志目录，通常是 app.yaml 的 logPath
	Sites  []*SiteMeta // 需要统计的站点（已按 host 过滤）
	Start  time.Time   // 起始日期（含）
	End    time.Time   // 结束日期（含）

	HostID        string // 指定站点 ID；空表示全部站点
	CollectAlerts bool   // 是否收集报警明细
	AlertsLimit   int    // 报警明细上限，<=0 用 DefaultAlertsLimit
}

// Summary 报表总览统计。
type Summary struct {
	Sites         int     `json:"sites"`         // 本次统计覆盖的配置站点数
	SitesWithData int     `json:"sitesWithData"` // 区间内至少有一个采样点的站点数
	Samples       int64   `json:"samples"`       // 进入响应统计的样本数（响应耗时 > 0）
	Total         int64   `json:"total"`         // 监测样本总数（含失败样本）
	Up            int64   `json:"up"`            // 可达样本数（状态码 1~499）
	Availability  float64 `json:"availability"`  // 可用率，百分比，两位小数
	AvgMs         int64   `json:"avgMs"`         // 平均响应时间（毫秒）
	P95Ms         int64   `json:"p95Ms"`         // 响应时间 P95（毫秒，10ms 直方图近似）
	MaxMs         int64   `json:"maxMs"`         // 最大响应时间（毫秒）
	Alerts        int64   `json:"alerts"`        // 报警行数（日志中 LogType=Alert 的记录）
	AlertSites    int     `json:"alertSites"`    // 区间内有报警的站点数
	CertWarn      int     `json:"certWarn"`      // 证书剩余天数低于站点阈值的站点数
	Probes        int     `json:"probes"`        // 参与上报的探针数
}

// DayRow 某一天的汇总，供页面“每日汇总”列表与导出使用。
type DayRow struct {
	Date         string  `json:"date"`
	Samples      int64   `json:"samples"`
	Total        int64   `json:"total"`
	Up           int64   `json:"up"`
	Availability float64 `json:"availability"`
	AvgMs        int64   `json:"avgMs"`
	P95Ms        int64   `json:"p95Ms"`
	MaxMs        int64   `json:"maxMs"`
	Alerts       int64   `json:"alerts"`
	Sites        int     `json:"sites"`      // 当天有采样点的站点数
	AlertSites   int     `json:"alertSites"` // 当天有报警的站点数
	CertWarn     int     `json:"certWarn"`   // 当天证书临期的站点数
}

// SiteRow 单个站点在本次区间内的统计；日报场景下区间就是一天。
type SiteRow struct {
	HostID       string           `json:"hostID"`
	Host         string           `json:"host"`
	Notes        string           `json:"notes"`
	Samples      int64            `json:"samples"`
	Total        int64            `json:"total"`
	Up           int64            `json:"up"`
	Availability float64          `json:"availability"`
	AvgMs        int64            `json:"avgMs"`
	P95Ms        int64            `json:"p95Ms"`
	MaxMs        int64            `json:"maxMs"`
	Alerts       int64            `json:"alerts"`
	AlertTypes   map[string]int64 `json:"alertTypes"`
	CertDays     int              `json:"certDays"`
	CertLimit    int64            `json:"certLimit"`
	TLSVersion   string           `json:"tlsVersion"`
	LastTime     string           `json:"lastTime"`
	Probes       []string         `json:"probes"`
}

// AlertRow 报警明细。字段来自落盘日志行，不依赖报警表（报警表可能被清理）。
type AlertRow struct {
	Time      string `json:"time"`
	HostID    string `json:"hostID"`
	Host      string `json:"host"`
	Notes     string `json:"notes"`
	UriType   string `json:"uriType"`
	Uri       string `json:"uri"`
	AlertType string `json:"alertType"`
	Code      int    `json:"code"`
	Ms        int64  `json:"ms"`
	Msg       string `json:"msg"`
	Monitor   string `json:"monitor"`
}

// Report 巡检报表结果。
type Report struct {
	Start           string      `json:"start"`
	End             string      `json:"end"`
	DaysCount       int         `json:"daysCount"`
	MaxDays         int         `json:"maxDays"`
	HostFilter      string      `json:"hostFilter,omitempty"`
	Summary         *Summary    `json:"summary"`
	Sites           []*SiteRow  `json:"sites"`
	Days            []*DayRow   `json:"days"`
	Alerts          []*AlertRow `json:"alerts"`
	AlertsTruncated bool        `json:"alertsTruncated"`
}

// AlertTypeText 把报警类型编码转成中文，用于 Excel/CSV 导出。
func AlertTypeText(t string) string {
	switch t {
	case constname.AlertTypeTimeout:
		return "超时/慢响应"
	case constname.AlertTypeCode:
		return "状态码异常"
	case constname.AlertTypeErr:
		return "请求失败"
	case constname.AlertTypeProbe:
		return "探针异常"
	case constname.AlertTypeSSL:
		return "证书异常"
	case constname.AlertTypeKeyword:
		return "正文关键词"
	case constname.AlertTypeRecovery:
		return "恢复正常"
	case "":
		return "其他"
	default:
		return t
	}
}
