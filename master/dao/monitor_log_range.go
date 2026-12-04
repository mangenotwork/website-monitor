package dao

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
)

// MaxLogRangeDays 单次图表查询的最大天数，避免一次扫太多日志文件
const MaxLogRangeDays = 366

// MetricsSummary 区间内的可用率、耗时分解与探针样本分布。
type MetricsSummary struct {
	Total        int64            `json:"total"`
	Up           int64            `json:"up"`
	Alert        int64            `json:"alert"`
	Samples      int64            `json:"samples"`
	Availability float64          `json:"availability"`
	AvgDNS       int64            `json:"avgDns"`
	AvgConnect   int64            `json:"avgConnect"`
	AvgTLS       int64            `json:"avgTls"`
	AvgTTFB      int64            `json:"avgTtfb"`
	AvgTotal     int64            `json:"avgTotal"`
	AvgSize      int64            `json:"avgSize"`
	AvgRedirects int64            `json:"avgRedirects"`
	CertDays     int              `json:"certDays"`
	TLSVersion   string           `json:"tlsVersion"`
	Probes       map[string]int64 `json:"probes"`
}

// MonitorLogRange 区间日志聚合结果
type MonitorLogRange struct {
	List         [][]int64 // 站点响应 [[时间戳ms, 响应ms], ...]
	ContrastList [][]int64 // 对照组响应 [[时间戳ms, 响应ms], ...]
	Metrics      *MetricsSummary
	Count        int64 // 原始采样数
	Sum          int64
	Max          int64
	P95          int64
	Start        string
	End          string
	Days         int
	Granularity  string
}

type logBucket struct {
	count int64
	max   int64
}

// ParseLogTime 支持日期或精确到秒的时间
func ParseLogTime(s string) (time.Time, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false, fmt.Errorf("日期为空")
	}

	layouts := []struct {
		layout  string
		hasTime bool
	}{
		{"2006-01-02 15:04:05", true},
		{"2006-01-02 15:04", true},
		{"2006-01-02T15:04:05", true},
		{"2006-01-02", false},
		{"20060102", false},
	}

	for _, l := range layouts {
		if t, err := time.ParseInLocation(l.layout, s, time.Local); err == nil {
			return t, l.hasTime, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("日期格式错误: %s", s)
}

// ParseLogDay 兼容只传日期的旧调用
func ParseLogDay(day string) (time.Time, error) {
	t, _, err := ParseLogTime(day)
	return t, err
}

func formatLogPoint(t time.Time, hasTime bool) string {
	if hasTime {
		return t.Format("2006-01-02 15:04:05")
	}
	return t.Format("2006-01-02")
}

func autoGranularity(days int) string {
	switch {
	case days <= 1:
		return "raw"
	case days <= 2:
		return "hour"
	case days <= 60:
		return "day"
	case days <= 180:
		return "week"
	default:
		return "month"
	}
}

func normalizeGranularity(g string, days int) string {
	switch strings.ToLower(strings.TrimSpace(g)) {
	case "raw":
		if days > 2 {
			return "hour"
		}
	case "hour":
		if days > 62 {
			return "day"
		}
	case "day":
		if days > 400 {
			return "week"
		}
	case "week", "month":
	default:
		return autoGranularity(days)
	}
	return strings.ToLower(strings.TrimSpace(g))
}

func bucketTime(t time.Time, granularity string) time.Time {
	switch granularity {
	case "hour":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
	case "day":
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	case "week":
		weekday := (int(t.Weekday()) + 6) % 7 // 周一为一周起点
		d := t.AddDate(0, 0, -weekday)
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, t.Location())
	case "month":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	}
	return t
}

func p95FromHist(hist []int64, count int64) int64 {
	if count <= 0 {
		return 0
	}
	target := int64(math.Ceil(float64(count) * 0.95))
	if target < 1 {
		target = 1
	}

	var acc int64
	for i, c := range hist {
		acc += c
		if acc >= target {
			if i >= 6000 {
				return 60000
			}
			return int64(i * 10)
		}
	}
	return 60000
}

// rangeQuery 是一次区间查询解析后的参数集合。
type rangeQuery struct {
	start, end               time.Time // 用户传入的起止时间
	startHasTime, endHasTime bool      // 是否精确到时分秒，决定起始/结束边界与展示格式
	startDate, endDate       time.Time // 归一化到天，用于遍历日志文件
	days                     int       // 覆盖天数，用于限制范围与选择粒度
	granularity              string    // 最终采用的聚合粒度
	rangeStart, rangeEnd     time.Time // 行内时间的实际过滤区间
}

// parseRangeQuery 解析并校验区间参数，同时推导文件遍历范围与过滤边界。
func parseRangeQuery(startStr, endStr, granularity string) (*rangeQuery, error) {
	start, startHasTime, err := ParseLogTime(startStr)
	if err != nil {
		return nil, err
	}
	end, endHasTime, err := ParseLogTime(endStr)
	if err != nil {
		return nil, err
	}
	if end.Before(start) {
		return nil, fmt.Errorf("结束日期不能早于开始日期")
	}

	q := &rangeQuery{
		start:        start,
		end:          end,
		startHasTime: startHasTime,
		endHasTime:   endHasTime,
		startDate:    time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location()),
		endDate:      time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location()),
	}
	q.days = int(q.endDate.Sub(q.startDate).Hours()/24) + 1
	if q.days > MaxLogRangeDays {
		return nil, fmt.Errorf("查询范围最多 %d 天", MaxLogRangeDays)
	}

	q.granularity = normalizeGranularity(granularity, q.days)

	// 只传日期时，按整天处理；传了时分秒则按精确区间过滤
	q.rangeStart = start
	if !startHasTime {
		q.rangeStart = q.startDate
	}
	q.rangeEnd = end.Add(time.Second)
	if !endHasTime {
		q.rangeEnd = q.endDate.AddDate(0, 0, 1)
	}
	return q, nil
}

// rangeCollector 汇总区间内的采样点、对照组与指标，避免长函数里到处传局部变量。
type rangeCollector struct {
	hist            []int64              // 10ms 一档的响应时间直方图，用于近似 p95
	buckets         map[int64]*logBucket // 非 raw 粒度下每个桶的最大值
	points          [][]int64            // raw 粒度下的站点采样点
	contrastPoints  [][]int64            // raw 粒度下的对照组采样点
	contrastBuckets map[int64]int64      // 非 raw 粒度下对照组的最大值

	count, sum, max int64 // 站点响应样本数 / 总和 / 最大值

	summary       *MetricsSummary // 可用率与各阶段耗时汇总
	metricSamples int64           // 带 metrics 的样本数
	dnsSum        int64
	connectSum    int64
	tlsSum        int64
	ttfbSum       int64
	totalSum      int64
	sizeSum       int64
	redirectSum   int64
}

func newRangeCollector() *rangeCollector {
	return &rangeCollector{
		hist:            make([]int64, 6001),
		buckets:         make(map[int64]*logBucket),
		points:          make([][]int64, 0),
		contrastPoints:  make([][]int64, 0),
		contrastBuckets: make(map[int64]int64),
		summary:         &MetricsSummary{Probes: make(map[string]int64)},
	}
}

// collectFile 读取单个按天日志文件，把命中 uri 与时间区间的行交给 addLine。
func (c *rangeCollector) collectFile(filePath, uri string, q *rangeQuery) {
	f, err := os.Open(filePath)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Error("打开日志失败: ", err)
		}
		return
	}
	defer func() {
		_ = f.Close()
	}()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		c.addLine(scanner.Text(), uri, q)
	}
	if scanErr := scanner.Err(); scanErr != nil {
		log.Error("读取日志失败: ", scanErr)
	}
}

// addLine 解析一行日志：先做格式/uri/时间过滤，再分别计入指标、对照组与响应曲线。
func (c *rangeCollector) addLine(line, uri string, q *rangeQuery) {
	// 最短合法行也要有 18 个字段，提前跳过脏数据
	if len(line) < 20 {
		return
	}
	parts := strings.Split(line, "|")
	if len(parts) < 18 {
		return
	}
	if uri != "" && parts[4] != uri {
		return
	}

	t, parseErr := time.ParseInLocation("2006-01-02 15:04:05", parts[1], time.Local)
	if parseErr != nil {
		return
	}
	if t.Before(q.rangeStart) || !t.Before(q.rangeEnd) {
		return
	}

	c.addSummary(parts)
	c.addContrast(parts, t, q.granularity)

	// 响应时间为 0 说明请求失败，只计入可用率，不进入响应曲线
	ms := utils.AnyToInt64(parts[7])
	if ms <= 0 {
		return
	}
	c.addResponse(t, ms, q.granularity)
}

// addSummary 累加可用率、报警数与各阶段耗时；失败样本也要计入 Total。
func (c *rangeCollector) addSummary(parts []string) {
	c.summary.Total++

	// MonitorName 为空时回退到 MonitorIP，保证探针维度不丢样本
	probe := parts[15]
	if probe == "" && len(parts) > 16 {
		probe = parts[16]
	}
	if probe != "" {
		c.summary.Probes[probe]++
	}

	// 口径：能拿到 4xx 说明服务可达，只有超时/连接失败/5xx 算不可用
	code := utils.AnyToInt64(parts[6])
	if code > 0 && code < 500 {
		c.summary.Up++
	}
	if parts[0] == "Alert" {
		c.summary.Alert++
	}

	c.addMetrics(parts)
}

// addMetrics 解析第 19 个字段的 metrics JSON。
func (c *rangeCollector) addMetrics(parts []string) {
	if len(parts) <= 18 || !strings.HasPrefix(strings.TrimSpace(parts[18]), "{") {
		return
	}

	var m struct {
		DNSMs      int64  `json:"dnsMs"`
		ConnectMs  int64  `json:"connectMs"`
		TLSMs      int64  `json:"tlsMs"`
		TTFBMs     int64  `json:"ttfbMs"`
		TotalMs    int64  `json:"totalMs"`
		Size       int64  `json:"size"`
		Redirects  int    `json:"redirects"`
		CertDays   int    `json:"certDays"`
		TLSVersion string `json:"tlsVersion"`
	}
	if err := json.Unmarshal([]byte(parts[18]), &m); err != nil {
		return
	}

	c.metricSamples++
	c.dnsSum += m.DNSMs
	c.connectSum += m.ConnectMs
	c.tlsSum += m.TLSMs
	c.ttfbSum += m.TTFBMs
	c.totalSum += m.TotalMs
	c.sizeSum += m.Size
	c.redirectSum += int64(m.Redirects)
	// 文件按时间正序遍历，最后一条 TLS 样本即最新证书信息
	if m.TLSVersion != "" {
		c.summary.CertDays = m.CertDays
		c.summary.TLSVersion = m.TLSVersion
	}
}

// addContrast 聚合对照组：站点失败（ms=0）时对照组数据仍然有效。
func (c *rangeCollector) addContrast(parts []string, t time.Time, granularity string) {
	contrastMs := utils.AnyToInt64(parts[10])
	if contrastMs <= 0 {
		return
	}

	if granularity == "raw" {
		c.contrastPoints = append(c.contrastPoints, []int64{t.Unix() * 1000, contrastMs})
		return
	}

	key := bucketTime(t, granularity).Unix()
	if contrastMs > c.contrastBuckets[key] {
		c.contrastBuckets[key] = contrastMs
	}
}

// addResponse 累加响应时间曲线与 p95 直方图；非 raw 粒度按桶保留最大值。
func (c *rangeCollector) addResponse(t time.Time, ms int64, granularity string) {
	c.count++
	c.sum += ms
	if ms > c.max {
		c.max = ms
	}

	idx := ms / 10
	if idx > 6000 {
		idx = 6000
	}
	c.hist[idx]++

	if granularity == "raw" {
		c.points = append(c.points, []int64{t.Unix() * 1000, ms})
		return
	}

	key := bucketTime(t, granularity).Unix()
	b := c.buckets[key]
	if b == nil {
		b = &logBucket{}
		c.buckets[key] = b
	}
	b.count++
	if ms > b.max {
		b.max = ms
	}
}

// fillSummary 计算可用率与平均耗时（整数除法，保持与旧实现一致）。
func (c *rangeCollector) fillSummary() {
	c.summary.Samples = c.metricSamples
	if c.summary.Total > 0 {
		c.summary.Availability = math.Round(float64(c.summary.Up)/float64(c.summary.Total)*10000) / 100
	}
	if c.metricSamples == 0 {
		return
	}
	c.summary.AvgDNS = c.dnsSum / c.metricSamples
	c.summary.AvgConnect = c.connectSum / c.metricSamples
	c.summary.AvgTLS = c.tlsSum / c.metricSamples
	c.summary.AvgTTFB = c.ttfbSum / c.metricSamples
	c.summary.AvgTotal = c.totalSum / c.metricSamples
	c.summary.AvgSize = c.sizeSum / c.metricSamples
	c.summary.AvgRedirects = c.redirectSum / c.metricSamples
}

// result 组装最终返回结构：先出对照组，再出站点曲线，两者都按时间升序。
func (c *rangeCollector) result(q *rangeQuery) *MonitorLogRange {
	out := &MonitorLogRange{
		List:         make([][]int64, 0),
		ContrastList: make([][]int64, 0),
		Start:        formatLogPoint(q.start, q.startHasTime),
		End:          formatLogPoint(q.end, q.endHasTime),
		Days:         q.days,
		Granularity:  q.granularity,
		Count:        c.count,
		Sum:          c.sum,
		Max:          c.max,
		P95:          p95FromHist(c.hist, c.count),
	}

	c.fillSummary()
	out.Metrics = c.summary

	out.ContrastList = c.contrastList(q.granularity)

	// 站点样本全部失败时仍然返回对照组，便于判断是站点问题还是网络问题
	if c.count == 0 {
		return out
	}
	out.List = c.responseList(q.granularity)
	return out
}

func (c *rangeCollector) contrastList(granularity string) [][]int64 {
	if granularity == "raw" {
		sort.Slice(c.contrastPoints, func(i, j int) bool { return c.contrastPoints[i][0] < c.contrastPoints[j][0] })
		return c.contrastPoints
	}

	list := make([][]int64, 0, len(c.contrastBuckets))
	for ts, contrastMs := range c.contrastBuckets {
		list = append(list, []int64{ts * 1000, contrastMs})
	}
	sort.Slice(list, func(i, j int) bool { return list[i][0] < list[j][0] })
	return list
}

func (c *rangeCollector) responseList(granularity string) [][]int64 {
	if granularity == "raw" {
		sort.Slice(c.points, func(i, j int) bool { return c.points[i][0] < c.points[j][0] })
		return c.points
	}

	list := make([][]int64, 0, len(c.buckets))
	for ts, b := range c.buckets {
		list = append(list, []int64{ts * 1000, b.max})
	}
	sort.Slice(list, func(i, j int) bool { return list[i][0] < list[j][0] })
	return list
}

// AggregateRange 读取 start~end 的日志并按粒度聚合。
// raw 返回原始采样点；hour/day/week/month 每个桶取最大值，保留尖刺。
func (m *monitorLogDao) AggregateRange(hostId, startStr, endStr, uri, granularity string) (*MonitorLogRange, error) {
	q, err := parseRangeQuery(startStr, endStr, granularity)
	if err != nil {
		return nil, err
	}

	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}

	// 文件按天命名，逐天打开；行内时间仍要过滤，避免跨天或脏数据混入
	collector := newRangeCollector()
	for d := q.startDate; !d.After(q.endDate); d = d.AddDate(0, 0, 1) {
		filePath := filepath.Join(logPath, hostId+"_"+d.Format("20060102")+".log")
		collector.collectFile(filePath, uri, q)
	}

	return collector.result(q), nil
}
