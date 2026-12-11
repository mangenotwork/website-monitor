package stress

import (
	"math"
	"strings"
	"sync"
	"time"

	"website-monitor/master/entity"
)

const (
	histogramMaxMs = 60000 // 单次请求最大记录到 60s，超时上限也是 60s
	outcomeOK      = iota
	outcomeFailed
	outcomeError
)

const (
	// maxErrorSamples 报告里最多保留多少类不同错误，避免长时间压测时报告过大。
	maxErrorSamples = 50
	// maxErrorMsgRunes 单条错误信息最大字符数，超出截断，控制报告体积。
	maxErrorMsgRunes = 240
)

// windowInternal 内部秒级窗口，避免每次读取都做浮点换算。
type windowInternal struct {
	total  int64
	ok     int64
	failed int64
	errors int64
	sumUs  int64
	maxMs  int64
}

// collector 并发安全的压测指标收集器。
// 延迟用 1ms 直方图近似 p50/p90/p95/p99，最多 60s；
// 对压测来说 1ms 精度已经足够，而且内存固定、不会随请求数增长。
type collector struct {
	mu sync.Mutex

	total   int64
	success int64
	failed  int64
	errors  int64
	bytes   int64

	latencySumUs int64
	minMs        int64
	maxMs        int64
	buckets      []int64

	timeline    []windowInternal
	maxSecond   int
	statusCodes map[int]int64
	errorTypes  map[string]int64
	errorLogs   []*entity.StressTestError
	errorIndex  map[string]*entity.StressTestError
}

func newCollector(maxSecond int) *collector {
	if maxSecond < 1 {
		maxSecond = 1
	}
	return &collector{
		buckets:     make([]int64, histogramMaxMs+1),
		timeline:    make([]windowInternal, maxSecond+1),
		maxSecond:   maxSecond,
		statusCodes: make(map[int]int64),
		errorTypes:  make(map[string]int64),
		errorIndex:  make(map[string]*entity.StressTestError),
	}
}

// record 记录一次请求结果。second 为开始后的第几秒；errMsg 只在错误时记录。
func (c *collector) record(second int, latency time.Duration, code int, outcome int, errType, errMsg string, bytes int64) {
	if second < 0 {
		second = 0
	}
	if second > c.maxSecond {
		second = c.maxSecond
	}
	latencyMs := latency.Milliseconds()
	if latencyMs > histogramMaxMs {
		latencyMs = histogramMaxMs
	}
	latencyUs := latency.Microseconds()
	if latencyUs < 0 {
		latencyUs = 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.total++
	c.bytes += bytes
	c.latencySumUs += latencyUs
	if c.total == 1 || latencyMs < c.minMs {
		c.minMs = latencyMs
	}
	if latencyMs > c.maxMs {
		c.maxMs = latencyMs
	}
	c.buckets[latencyMs]++

	w := &c.timeline[second]
	w.total++
	w.sumUs += latencyUs
	if latencyMs > w.maxMs {
		w.maxMs = latencyMs
	}
	if code > 0 {
		c.statusCodes[code]++
	}

	switch outcome {
	case outcomeOK:
		c.success++
		w.ok++
	case outcomeFailed:
		c.failed++
		w.failed++
	default:
		c.errors++
		w.errors++
		if errType == "" {
			errType = "other"
		}
		c.errorTypes[errType]++
		c.addErrorSample(second, errType, errMsg)
	}
}

// addErrorSample 记录错误明细：相同错误合并计数，最多保留 maxErrorSamples 类。
// 调用方需持有 c.mu。
func (c *collector) addErrorSample(second int, errType, errMsg string) {
	msg := strings.TrimSpace(errMsg)
	if msg == "" {
		msg = errType
	}
	msg = truncateRunes(msg, maxErrorMsgRunes)

	key := errType + "|" + msg
	now := time.Now().UnixMilli()
	if e, ok := c.errorIndex[key]; ok {
		e.Count++
		e.At = now
		e.Second = second
		return
	}
	if len(c.errorLogs) >= maxErrorSamples {
		return
	}

	e := &entity.StressTestError{At: now, Second: second, Type: errType, Msg: msg, Count: 1}
	c.errorIndex[key] = e
	c.errorLogs = append(c.errorLogs, e)
}

// truncateRunes 按字符数截断，避免从中文字符/UTF-8 中间切开。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// snapshot 生成当前指标快照。
func (c *collector) snapshot(elapsedMs int64) *entity.StressTestMetrics {
	c.mu.Lock()
	defer c.mu.Unlock()

	total := c.total
	m := &entity.StressTestMetrics{
		Total:       total,
		Success:     c.success,
		Failed:      c.failed,
		Errors:      c.errors,
		Bytes:       c.bytes,
		StatusCodes: make(map[int]int64, len(c.statusCodes)),
		ErrorTypes:  make(map[string]int64, len(c.errorTypes)),
		Timeline:    make([]*entity.StressTestWindow, 0),
	}
	for k, v := range c.statusCodes {
		m.StatusCodes[k] = v
	}
	for k, v := range c.errorTypes {
		m.ErrorTypes[k] = v
	}
	if len(c.errorLogs) > 0 {
		// 深拷贝：快照会被持久化/下发，不能把收集器内部指针暴露出去
		m.ErrorLogs = make([]*entity.StressTestError, 0, len(c.errorLogs))
		for _, e := range c.errorLogs {
			cp := *e
			m.ErrorLogs = append(m.ErrorLogs, &cp)
		}
	}

	elapsedSec := float64(elapsedMs) / 1000
	if elapsedSec < 1 {
		// 固定请求数很快跑完时，实际耗时可能只有几毫秒；
		// 按 1 秒计算 RPS，避免报告里出现 12000 req/s 这类瞬时值。
		elapsedSec = 1
	}
	m.RPS = float64(total) / elapsedSec

	if total > 0 {
		m.Latency = entity.StressTestLatency{
			MinMs: c.minMs,
			MaxMs: c.maxMs,
			AvgMs: float64(c.latencySumUs) / float64(total) / 1000,
			P50Ms: percentile(c.buckets, total, 0.50),
			P90Ms: percentile(c.buckets, total, 0.90),
			P95Ms: percentile(c.buckets, total, 0.95),
			P99Ms: percentile(c.buckets, total, 0.99),
		}
	}

	limit := int(elapsedMs/1000) + 1
	if limit > len(c.timeline) {
		limit = len(c.timeline)
	}
	for i := 0; i < limit; i++ {
		w := &c.timeline[i]
		item := &entity.StressTestWindow{
			Second: i,
			Total:  w.total,
			OK:     w.ok,
			Failed: w.failed,
			Errors: w.errors,
			MaxMs:  w.maxMs,
			RPS:    float64(w.total),
		}
		if w.total > 0 {
			item.AvgMs = float64(w.sumUs) / float64(w.total) / 1000
		}
		m.Timeline = append(m.Timeline, item)
	}
	return m
}

// percentile 从 1ms 直方图估算分位值。
func percentile(buckets []int64, total int64, p float64) int64 {
	if total <= 0 {
		return 0
	}
	target := int64(math.Ceil(float64(total) * p))
	if target < 1 {
		target = 1
	}
	var cum int64
	for ms, count := range buckets {
		cum += count
		if cum >= target {
			return int64(ms)
		}
	}
	return histogramMaxMs
}

// classifyError 把 net/http 错误归到少量类别，便于报告聚合。
func classifyError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "context deadline exceeded"), strings.Contains(msg, "timeout"):
		return "timeout"
	case strings.Contains(msg, "context canceled"):
		return "canceled"
	case strings.Contains(msg, "no such host"), strings.Contains(msg, "dns"):
		return "dns"
	case strings.Contains(msg, "certificate"), strings.Contains(msg, "tls"):
		return "tls"
	case strings.Contains(msg, "connection refused"):
		return "refused"
	case strings.Contains(msg, "connection reset"), strings.Contains(msg, "broken pipe"):
		return "reset"
	case strings.Contains(msg, "eof"):
		return "eof"
	default:
		return "other"
	}
}
