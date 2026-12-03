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

// AggregateRange 读取 start~end 的日志并按粒度聚合。
// raw 返回原始采样点；hour/day/week/month 每个桶取最大值，保留尖刺。
func (m *monitorLogDao) AggregateRange(hostId, startStr, endStr, uri, granularity string) (*MonitorLogRange, error) {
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

	startDate := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	endDate := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location())
	days := int(endDate.Sub(startDate).Hours()/24) + 1
	if days > MaxLogRangeDays {
		return nil, fmt.Errorf("查询范围最多 %d 天", MaxLogRangeDays)
	}

	granularity = normalizeGranularity(granularity, days)
	out := &MonitorLogRange{
		List:         make([][]int64, 0),
		ContrastList: make([][]int64, 0),
		Start:        formatLogPoint(start, startHasTime),
		End:          formatLogPoint(end, endHasTime),
		Days:         days,
		Granularity:  granularity,
	}

	logPath, err := conf.YamlGetString("logPath")
	if err != nil {
		logPath = "./log/"
	}

	hist := make([]int64, 6001) // 10ms 一档，0~60s
	buckets := make(map[int64]*logBucket)
	points := make([][]int64, 0)
	contrastPoints := make([][]int64, 0)
	contrastBuckets := make(map[int64]int64)

	// 文件按天命名，但行内时间仍需过滤，避免跨天/脏数据被算进当前区间
	rangeStart := start
	if !startHasTime {
		rangeStart = startDate
	}
	rangeEnd := end.Add(time.Second)
	if !endHasTime {
		rangeEnd = endDate.AddDate(0, 0, 1)
	}

	var count, sum, max int64

	summary := &MetricsSummary{Probes: make(map[string]int64)}
	var metricSamples, dnsSum, connectSum, tlsSum, ttfbSum, totalSum, sizeSum, redirectSum int64

	for d := startDate; !d.After(endDate); d = d.AddDate(0, 0, 1) {
		filePath := filepath.Join(logPath, hostId+"_"+d.Format("20060102")+".log")
		f, openErr := os.Open(filePath)
		if openErr != nil {
			if !os.IsNotExist(openErr) {
				log.Error("打开日志失败: ", openErr)
			}
			continue
		}

		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for scanner.Scan() {
			line := scanner.Text()
			if len(line) < 20 {
				continue
			}
			parts := strings.Split(line, "|")
			if len(parts) < 18 {
				continue
			}
			if uri != "" && parts[4] != uri {
				continue
			}

			ms := utils.AnyToInt64(parts[7])
			contrastMs := utils.AnyToInt64(parts[10])

			t, parseErr := time.ParseInLocation("2006-01-02 15:04:05", parts[1], time.Local)
			if parseErr != nil {
				continue
			}
			if t.Before(rangeStart) || !t.Before(rangeEnd) {
				continue
			}

			// 指标先于 ms<=0 跳过：失败样本也要计入可用率
			summary.Total++
			probe := parts[15]
			if probe == "" && len(parts) > 16 {
				probe = parts[16]
			}
			if probe != "" {
				summary.Probes[probe]++
			}
			code := utils.AnyToInt64(parts[6])
			if code > 0 && code < 500 {
				summary.Up++
			}
			if parts[0] == "Alert" {
				summary.Alert++
			}

			if len(parts) > 18 && strings.HasPrefix(strings.TrimSpace(parts[18]), "{") {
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
				if json.Unmarshal([]byte(parts[18]), &m) == nil {
					metricSamples++
					dnsSum += m.DNSMs
					connectSum += m.ConnectMs
					tlsSum += m.TLSMs
					ttfbSum += m.TTFBMs
					totalSum += m.TotalMs
					sizeSum += m.Size
					redirectSum += int64(m.Redirects)
					if m.TLSVersion != "" {
						summary.CertDays = m.CertDays
						summary.TLSVersion = m.TLSVersion
					}
				}
			}

			// 对照组独立聚合：站点超时/失败时，对照组数据仍然有效
			if contrastMs > 0 {
				if granularity == "raw" {
					contrastPoints = append(contrastPoints, []int64{t.Unix() * 1000, contrastMs})
				} else {
					key := bucketTime(t, granularity).Unix()
					if contrastMs > contrastBuckets[key] {
						contrastBuckets[key] = contrastMs
					}
				}
			}

			if ms <= 0 {
				continue
			}

			count++
			sum += ms
			if ms > max {
				max = ms
			}

			idx := ms / 10
			if idx > 6000 {
				idx = 6000
			}
			hist[idx]++

			if granularity == "raw" {
				points = append(points, []int64{t.Unix() * 1000, ms})
				continue
			}

			key := bucketTime(t, granularity).Unix()
			b := buckets[key]
			if b == nil {
				b = &logBucket{}
				buckets[key] = b
			}
			b.count++
			if ms > b.max {
				b.max = ms
			}
		}

		if scanErr := scanner.Err(); scanErr != nil {
			log.Error("读取日志失败: ", scanErr)
		}
		_ = f.Close()
	}

	out.Count = count
	out.Sum = sum
	out.Max = max
	out.P95 = p95FromHist(hist, count)

	summary.Samples = metricSamples
	if summary.Total > 0 {
		summary.Availability = math.Round(float64(summary.Up)/float64(summary.Total)*10000) / 100
	}
	if metricSamples > 0 {
		summary.AvgDNS = dnsSum / metricSamples
		summary.AvgConnect = connectSum / metricSamples
		summary.AvgTLS = tlsSum / metricSamples
		summary.AvgTTFB = ttfbSum / metricSamples
		summary.AvgTotal = totalSum / metricSamples
		summary.AvgSize = sizeSum / metricSamples
		summary.AvgRedirects = redirectSum / metricSamples
	}
	out.Metrics = summary

	// 对照组先于站点列表构建：站点全部失败时，对照组可能仍有数据
	if granularity == "raw" {
		sort.Slice(contrastPoints, func(i, j int) bool { return contrastPoints[i][0] < contrastPoints[j][0] })
		out.ContrastList = contrastPoints
	} else {
		clist := make([][]int64, 0, len(contrastBuckets))
		for ts, contrastMs := range contrastBuckets {
			clist = append(clist, []int64{ts * 1000, contrastMs})
		}
		sort.Slice(clist, func(i, j int) bool { return clist[i][0] < clist[j][0] })
		out.ContrastList = clist
	}

	if count == 0 {
		return out, nil
	}

	if granularity == "raw" {
		sort.Slice(points, func(i, j int) bool { return points[i][0] < points[j][0] })
		out.List = points
		return out, nil
	}

	list := make([][]int64, 0, len(buckets))
	for ts, b := range buckets {
		list = append(list, []int64{ts * 1000, b.max})
	}
	sort.Slice(list, func(i, j int) bool { return list[i][0] < list[j][0] })
	out.List = list
	return out, nil
}
