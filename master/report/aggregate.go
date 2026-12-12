package report

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"website-monitor/master/constname"
)

// Run 执行一次巡检报表统计。
//
// 扫描范围是 Start~End 的每一天 × 每个站点，日志文件不存在时按“当天没有采样”处理，
// 不会因为某个站点缺日志而让整份报表失败。
func Run(req *Request) (*Report, error) {
	if req == nil {
		return nil, fmt.Errorf("报表请求为空")
	}
	if strings.TrimSpace(req.LogDir) == "" {
		return nil, fmt.Errorf("日志目录为空")
	}

	startDate, endDate, dates, err := normalizeRange(req.Start, req.End)
	if err != nil {
		return nil, err
	}
	rangeStart := startDate
	rangeEnd := endDate.AddDate(0, 0, 1) // 右边界开区间，包含结束日整天

	sites := filterSites(req.Sites, req.HostID)

	alertLimit := req.AlertsLimit
	if alertLimit <= 0 || alertLimit > DefaultAlertsLimit {
		alertLimit = DefaultAlertsLimit
	}

	report := &Report{
		Start:      startDate.Format(DateLayout),
		End:        endDate.Format(DateLayout),
		DaysCount:  len(dates),
		MaxDays:    MaxRangeDays,
		HostFilter: req.HostID,
		Summary:    &Summary{},
		Sites:      make([]*SiteRow, 0, len(sites)),
		Days:       make([]*DayRow, 0, len(dates)),
		Alerts:     make([]*AlertRow, 0),
	}

	// 每个站点的区间合计；探测计数与总览也在这里累计，避免最后再遍历一次大直方图。
	siteStats := make(map[string]*metricStat, len(sites))
	overall := newMetricStat()
	probesAll := make(map[string]struct{})

	// 按天保留汇总（即使某些天没有日志，也会输出一行 0 值，方便看出数据缺口）
	dayAggs := make(map[string]*dayAgg, len(dates))
	for _, d := range dates {
		dayAggs[d.Format(DateLayout)] = newDayAgg(d.Format(DateLayout))
	}

	for _, site := range sites {
		stat := siteStats[site.HostID]
		if stat == nil {
			stat = newMetricStat()
			siteStats[site.HostID] = stat
		}

		for _, d := range dates {
			dayKey := d.Format(DateLayout)
			da := dayAggs[dayKey]
			if da == nil {
				continue
			}

			filePath := filepath.Join(req.LogDir, site.HostID+"_"+d.Format(LogDayLayout)+".log")
			lastMetrics, scanErr := scanLogFile(filePath, func(line *logLine) {
				// 系统日志（对照组/Ping 基线异常）属于探针侧网络信息，不是站点请求样本，
				// 计入可用率会把探针网络问题算成站点不可用，因此直接跳过。
				if line.logType == constname.LogTypeSystem || line.uriType == constname.URIProbe {
					return
				}
				if line.at.Before(rangeStart) || !line.at.Before(rangeEnd) {
					return
				}

				stat.addSample(line.code, line.ms)
				overall.addSample(line.code, line.ms)
				da.addSample(line.code, line.ms)
				da.sitesWithData[site.HostID] = struct{}{}

				if line.monitor != "" {
					stat.addProbe(line.monitor)
					da.addProbe(line.monitor)
					probesAll[line.monitor] = struct{}{}
				}

				if line.logType == constname.LogTypeAlert {
					stat.addAlert(line.alertType)
					overall.addAlert(line.alertType)
					da.addAlert(line.alertType)
					da.alertSites[site.HostID] = struct{}{}

					if req.CollectAlerts {
						if len(report.Alerts) < alertLimit {
							report.Alerts = append(report.Alerts, &AlertRow{
								Time:      line.at.Format(TimeLayout),
								HostID:    site.HostID,
								Host:      site.Host,
								Notes:     site.Notes,
								UriType:   line.uriType,
								Uri:       unescapeLogField(line.uri),
								AlertType: line.alertType,
								Code:      line.code,
								Ms:        line.ms,
								Msg:       unescapeLogField(line.msg),
								Monitor:   unescapeLogField(line.monitor),
							})
						} else {
							report.AlertsTruncated = true
						}
					}
				}

				if stat.lastAt.IsZero() || line.at.After(stat.lastAt) {
					stat.lastAt = line.at
				}
			})
			if scanErr != nil {
				// 单个日志文件读失败不应该影响整份报表，继续统计其它站点/日期。
				continue
			}

			m := parseCertInfo(lastMetrics)
			if m == nil || m.TLSVersion == "" {
				continue
			}
			stat.applyCert(m.CertDays, m.TLSVersion)
			da.applyCert(site, m.CertDays, m.TLSVersion)
		}
	}

	report.Days = buildDayRows(dates, dayAggs)
	report.Sites = buildSiteRows(sites, siteStats)
	report.Summary = buildSummary(sites, siteStats, overall, probesAll)
	if len(report.Alerts) > 0 {
		sortAlerts(report.Alerts)
	}
	return report, nil
}

// DateLayout 报表与接口使用的日期格式。
const DateLayout = "2006-01-02"

// LogDayLayout 日志文件名内的日期格式（与 constname.DayLayout 一致）。
const LogDayLayout = "20060102"

// TimeLayout 日志行内时间格式。
const TimeLayout = "2006-01-02 15:04:05"

// normalizeRange 把请求区间归一化到整天并校验跨度。
func normalizeRange(start, end time.Time) (time.Time, time.Time, []time.Time, error) {
	if start.IsZero() || end.IsZero() {
		return time.Time{}, time.Time{}, nil, fmt.Errorf("报表开始/结束日期不能为空")
	}
	loc := start.Location()
	startDate := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	endDate := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location())
	if endDate.Before(startDate) {
		return time.Time{}, time.Time{}, nil, fmt.Errorf("结束日期不能早于开始日期")
	}

	days := int(endDate.Sub(startDate).Hours()/24) + 1
	if days > MaxRangeDays {
		return time.Time{}, time.Time{}, nil, fmt.Errorf("报表范围最多 %d 天", MaxRangeDays)
	}

	dates := make([]time.Time, 0, days)
	for d := startDate; !d.After(endDate); d = d.AddDate(0, 0, 1) {
		dates = append(dates, d)
	}
	return startDate, endDate, dates, nil
}

// filterSites 应用 host 过滤，并剔除无法安全拼进日志文件名的站点 ID。
func filterSites(sites []*SiteMeta, hostID string) []*SiteMeta {
	out := make([]*SiteMeta, 0, len(sites))
	for _, s := range sites {
		if s == nil || !validHostID(s.HostID) {
			continue
		}
		if hostID != "" && s.HostID != hostID {
			continue
		}
		out = append(out, s)
	}
	return out
}

// validHostID 限制日志文件名前缀，避免 hostID 被拼出目录穿越路径。
// 站点 ID 由域名 md5 生成，正常只包含十六进制字符。
func validHostID(id string) bool {
	if id == "" || len(id) > 64 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
		default:
			return false
		}
	}
	return true
}

// logLine 是日志行里报表关心的字段。
type logLine struct {
	at        time.Time
	logType   string
	uriType   string
	uri       string
	code      int
	ms        int64
	msg       string
	alertType string
	monitor   string
	metrics   string
}

// parseLogLine 解析一行监测日志；格式或时间非法时返回 false，脏数据直接跳过。
func parseLogLine(raw string) (*logLine, bool) {
	if len(raw) < 20 {
		return nil, false
	}
	parts := strings.Split(raw, "|")
	if len(parts) < 18 {
		return nil, false
	}

	at, err := time.ParseInLocation(TimeLayout, strings.TrimSpace(parts[1]), time.Local)
	if err != nil {
		return nil, false
	}

	code, _ := strconv.Atoi(strings.TrimSpace(parts[6]))
	ms, _ := strconv.ParseInt(strings.TrimSpace(parts[7]), 10, 64)

	monitor := strings.TrimSpace(parts[15])
	if monitor == "" && len(parts) > 16 {
		monitor = strings.TrimSpace(parts[16])
	}

	// 新格式第 19 字段是 metrics JSON；老格式这里是客户端 IP。
	metrics := ""
	if len(parts) > 18 {
		if v := strings.TrimSpace(parts[18]); strings.HasPrefix(v, "{") {
			metrics = v
		}
	}

	return &logLine{
		at:        at,
		logType:   parts[0],
		uriType:   parts[4],
		uri:       parts[5],
		code:      code,
		ms:        ms,
		msg:       parts[13],
		alertType: parts[14],
		monitor:   monitor,
		metrics:   metrics,
	}, true
}

// scanLogFile 逐行读取日志并把解析结果交给 fn；同时记下最后一条带 metrics 的原始 JSON，
// 供调用方解析一次证书信息（避免每行都做 JSON 反序列化）。
func scanLogFile(path string, fn func(*logLine)) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer func() {
		_ = f.Close()
	}()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	lastMetrics := ""
	for scanner.Scan() {
		line, ok := parseLogLine(scanner.Text())
		if !ok {
			continue
		}
		// 只保留带证书字段的 metrics：老日志/降噪行可能只有 "{}"，
		// 用它覆盖会把前面真实的证书信息丢掉。
		if line.metrics != "" && (strings.Contains(line.metrics, `"tlsVersion"`) || strings.Contains(line.metrics, `"certDays"`)) {
			lastMetrics = line.metrics
		}
		fn(line)
	}
	return lastMetrics, scanner.Err()
}

// certInfo 只从 metrics JSON 里解出报表需要的证书字段。
type certInfo struct {
	CertDays   int    `json:"certDays"`
	TLSVersion string `json:"tlsVersion"`
}

func parseCertInfo(raw string) *certInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return nil
	}
	var m certInfo
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil
	}
	return &m
}

// metricStat 可用率、响应时间与报警的累加器。
type metricStat struct {
	total int64
	up    int64
	count int64
	sum   int64
	max   int64

	hist histogram

	alerts     int64
	alertTypes map[string]int64
	probes     map[string]int64

	certDays   int
	tlsVersion string
	lastAt     time.Time
}

type histogram []int64

func newMetricStat() *metricStat {
	return &metricStat{
		alertTypes: make(map[string]int64),
		probes:     make(map[string]int64),
	}
}

func (s *metricStat) addSample(code int, ms int64) {
	s.total++
	// 口径与图表一致：拿到 4xx 说明服务可达；0（超时/连接失败）与 5xx 算不可达
	if code > 0 && code < 500 {
		s.up++
	}
	if ms <= 0 {
		return
	}

	s.count++
	s.sum += ms
	if ms > s.max {
		s.max = ms
	}

	if s.hist == nil {
		s.hist = make(histogram, histogramBuckets)
	}
	idx := int(ms / histogramStepMs)
	if idx >= histogramBuckets {
		idx = histogramBuckets - 1
	}
	s.hist[idx]++
}

func (s *metricStat) addAlert(alertType string) {
	s.alerts++
	s.alertTypes[alertType]++
}

func (s *metricStat) addProbe(name string) {
	if name == "" {
		return
	}
	s.probes[name]++
}

func (s *metricStat) applyCert(certDays int, tlsVersion string) {
	if tlsVersion == "" {
		return
	}
	s.certDays = certDays
	s.tlsVersion = tlsVersion
}

// finish 返回可用率、平均响应与 P95，语义与站点图表 API 保持一致。
func (s *metricStat) finish() (availability float64, avgMs, p95Ms int64) {
	if s.total > 0 {
		availability = math.Round(float64(s.up)/float64(s.total)*10000) / 100
	}
	if s.count > 0 {
		avgMs = s.sum / s.count
	}
	p95Ms = p95FromHist(s.hist, s.count)
	return
}

func p95FromHist(h histogram, count int64) int64 {
	if count <= 0 || len(h) == 0 {
		return 0
	}
	target := int64(math.Ceil(float64(count) * 0.95))
	if target < 1 {
		target = 1
	}

	var acc int64
	for i, c := range h {
		acc += c
		if acc >= target {
			if i >= histogramBuckets-1 {
				return 60000
			}
			return int64(i * histogramStepMs)
		}
	}
	return 60000
}

// dayAgg 某一天的汇总：在通用指标外，还需要“有数据站点/报警站点/证书临期站点”集合。
type dayAgg struct {
	*metricStat
	date          string
	sitesWithData map[string]struct{}
	alertSites    map[string]struct{}
	certWarn      map[string]struct{}
}

func newDayAgg(date string) *dayAgg {
	return &dayAgg{
		metricStat:    newMetricStat(),
		date:          date,
		sitesWithData: make(map[string]struct{}),
		alertSites:    make(map[string]struct{}),
		certWarn:      make(map[string]struct{}),
	}
}

// applyCert 记录当天该站点的证书状态，并按站点阈值维护“证书临期”集合。
func (d *dayAgg) applyCert(site *SiteMeta, certDays int, tlsVersion string) {
	if tlsVersion == "" {
		return
	}
	d.metricStat.applyCert(certDays, tlsVersion)
	if certDays > 0 && int64(certDays) <= site.CertLimit() {
		d.certWarn[site.HostID] = struct{}{}
		return
	}
	delete(d.certWarn, site.HostID)
}

// buildDayRows 输出区间内每一天的汇总；没有日志的日期也保留一行 0 值。
func buildDayRows(dates []time.Time, aggs map[string]*dayAgg) []*DayRow {
	rows := make([]*DayRow, 0, len(dates))
	for _, d := range dates {
		key := d.Format(DateLayout)
		da := aggs[key]
		row := &DayRow{Date: key}
		if da != nil {
			row.Availability, row.AvgMs, row.P95Ms = da.finish()
			row.Samples = da.count
			row.Total = da.total
			row.Up = da.up
			row.MaxMs = da.max
			row.Alerts = da.alerts
			row.Sites = len(da.sitesWithData)
			row.AlertSites = len(da.alertSites)
			row.CertWarn = len(da.certWarn)
		}
		rows = append(rows, row)
	}
	return rows
}

// buildSiteRows 输出每个配置站点在区间内的统计（含没有任何采样的站点）。
func buildSiteRows(sites []*SiteMeta, stats map[string]*metricStat) []*SiteRow {
	rows := make([]*SiteRow, 0, len(sites))
	for _, site := range sites {
		row := &SiteRow{
			HostID:     site.HostID,
			Host:       site.Host,
			Notes:      site.Notes,
			CertLimit:  site.CertLimit(),
			AlertTypes: make(map[string]int64),
			Probes:     make([]string, 0),
		}

		stat := stats[site.HostID]
		if stat != nil {
			row.Availability, row.AvgMs, row.P95Ms = stat.finish()
			row.Samples = stat.count
			row.Total = stat.total
			row.Up = stat.up
			row.MaxMs = stat.max
			row.Alerts = stat.alerts
			row.CertDays = stat.certDays
			row.TLSVersion = stat.tlsVersion
			for k, v := range stat.alertTypes {
				row.AlertTypes[k] = v
			}
			for name := range stat.probes {
				row.Probes = append(row.Probes, name)
			}
			if !stat.lastAt.IsZero() {
				row.LastTime = stat.lastAt.Format(TimeLayout)
			}
		}

		sort.Strings(row.Probes)
		rows = append(rows, row)
	}

	// 有数据 → 有报警 → 可用率低 → 采样多 → 域名，方便巡检时先看异常项
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.Total > 0) != (b.Total > 0) {
			return a.Total > 0
		}
		if a.Alerts != b.Alerts {
			return a.Alerts > b.Alerts
		}
		if a.Availability != b.Availability {
			return a.Availability < b.Availability
		}
		if a.Samples != b.Samples {
			return a.Samples > b.Samples
		}
		return a.Host < b.Host
	})
	return rows
}

// buildSummary 汇总整份报表；可用率、均值与 P95 基于全量样本计算，不用各天平均值再平均。
func buildSummary(sites []*SiteMeta, stats map[string]*metricStat, overall *metricStat, probes map[string]struct{}) *Summary {
	out := &Summary{Sites: len(sites), Probes: len(probes)}
	out.Availability, out.AvgMs, out.P95Ms = overall.finish()
	out.Samples = overall.count
	out.Total = overall.total
	out.Up = overall.up
	out.MaxMs = overall.max
	out.Alerts = overall.alerts

	for _, site := range sites {
		stat := stats[site.HostID]
		if stat == nil {
			continue
		}
		if stat.total > 0 {
			out.SitesWithData++
		}
		if stat.alerts > 0 {
			out.AlertSites++
		}
		if stat.certDays > 0 && int64(stat.certDays) <= site.CertLimit() {
			out.CertWarn++
		}
	}
	return out
}

func sortAlerts(list []*AlertRow) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Time != list[j].Time {
			return list[i].Time < list[j].Time
		}
		return list[i].Host < list[j].Host
	})
}

// unescapeLogField 还原日志字段里的转义，与 master/dao 的写法保持一致：
// `\\` → `\`、`\p` → `|`、`\n` → 换行、`\r` → 回车。
func unescapeLogField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '\\':
			b.WriteByte('\\')
			i++
		case 'p':
			b.WriteByte('|')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		default:
			// 未知转义保留反斜杠本身，兼容历史数据
			b.WriteByte('\\')
		}
	}
	return b.String()
}
