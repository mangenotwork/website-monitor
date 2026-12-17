// Package ccpreflight 实现「CC 压测预演」：低强度、浏览器化请求，观察目标的应用层
// 限速/WAF/CC 防护是否生效；触发拦截阈值会自动停止，不是攻击工具。
package ccpreflight

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"website-monitor/master/entity"
)

// 硬上限，engine 侧兜底；handler 也会校验。
const (
	MaxConcurrency = 20
	MaxDurationSec = 60
	MaxQPS         = 100
	MaxRequests    = 10000
	MinDurationSec = 5
)

var userAgents = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 13_5) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.6 Safari/605.1.15",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 13_5) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36",
	"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
	"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/126.0 Mobile/15E148 Safari/604.1",
	"Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
	"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Mobile Safari/537.36",
	"Mozilla/5.0 (Linux; Android 14; SM-S9210) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0 Mobile Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:127.0) Gecko/20100101 Firefox/127.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 13.5; rv:127.0) Gecko/20100101 Firefox/127.0",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36 Edg/126.0",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) WeChat/8.0.49",
}

var refererPaths = []string{"/", "/index.html", "/news", "/product", "/about", "/help"}

// ProgressFunc 实时指标回调，约每 500ms 一次。
type ProgressFunc func(*entity.CCPreflightMetrics, time.Duration)

// Run 执行一次预演；调用方负责时长 ctx 与手动停止。
// 返回最终指标；ctx 被取消（手动/自动停止/到时）不算 error。
func Run(ctx context.Context, cfg *entity.CCPreflightConfig, progress ProgressFunc) (*entity.CCPreflightMetrics, error) {
	if cfg == nil {
		return nil, fmt.Errorf("配置为空")
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	base, err := url.Parse(cfg.URL)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("目标 URL 无效")
	}

	r := &runner{
		cfg:     cfg,
		base:    base,
		client:  newClient(cfg),
		start:   time.Now(),
		metrics: newMetrics(),
	}
	r.metrics.StatusCodes = map[int]int64{}
	r.metrics.ErrorTypes = map[string]int64{}
	r.metrics.Timeline = []*entity.CCPreflightWindow{}
	r.metrics.Verdict = "未触发明显拦截"

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.DurationSec)*time.Second)
	defer cancel()
	r.cancel = cancel

	if progress != nil {
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					r.snapshot(progress)
				}
			}
		}()
	}

	workers := cfg.Concurrency
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	ramp := cfg.RampSec
	for i := 0; i < workers; i++ {
		if i > 0 && ramp > 0 {
			delay := time.Duration(ramp) * time.Second / time.Duration(workers)
			timer := time.NewTimer(delay)
			select {
			case <-runCtx.Done():
				timer.Stop()
				wg.Wait()
				r.finish()
				return r.metrics, nil
			case <-timer.C:
			}
		}
		if runCtx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.worker(runCtx)
		}()
	}
	wg.Wait()
	r.finish()
	return r.metrics, nil
}

func validateConfig(cfg *entity.CCPreflightConfig) error {
	if strings.TrimSpace(cfg.URL) == "" {
		return fmt.Errorf("目标 URL 不能为空")
	}
	if cfg.Concurrency < 1 || cfg.Concurrency > MaxConcurrency {
		return fmt.Errorf("并发需在 1-%d", MaxConcurrency)
	}
	if cfg.DurationSec < MinDurationSec || cfg.DurationSec > MaxDurationSec {
		return fmt.Errorf("持续时间需在 %d-%d 秒", MinDurationSec, MaxDurationSec)
	}
	if cfg.QPS < 1 || cfg.QPS > MaxQPS {
		return fmt.Errorf("QPS 需在 1-%d", MaxQPS)
	}
	if cfg.MaxRequests < 0 || cfg.MaxRequests > MaxRequests {
		return fmt.Errorf("总请求上限需在 0-%d", MaxRequests)
	}
	if cfg.BlockConsecutive < 3 {
		cfg.BlockConsecutive = 3
	}
	return nil
}

type runner struct {
	cfg    *entity.CCPreflightConfig
	base   *url.URL
	client *http.Client
	start  time.Time
	cancel context.CancelFunc

	mu            sync.Mutex
	metrics       *entity.CCPreflightMetrics
	hist          [10001]int64
	requested     int64
	consecutive   int
	firstBlockSec int
	firstBlockAt  int64
	stopReason    string
	stopped       bool

	rateMu   sync.Mutex
	nextSlot time.Time
}

func (r *runner) worker(ctx context.Context) {
	seq := int64(0)
	for {
		if ctx.Err() != nil {
			return
		}
		if !r.waitSlot(ctx) {
			return
		}
		if r.cfg.MaxRequests > 0 && !r.reserveRequest() {
			return
		}
		seq++
		start := time.Now()
		req, err := r.newRequest(ctx, seq)
		if err != nil {
			r.recordError(start, "build", err.Error())
			continue
		}
		resp, err := r.client.Do(req)
		if err != nil {
			r.recordError(start, classifyError(err), err.Error())
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			r.recordError(start, "read", readErr.Error())
			continue
		}
		r.recordResponse(start, resp.StatusCode, len(body))
	}
}

func (r *runner) reserveRequest() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cfg.MaxRequests > 0 && r.requested >= r.cfg.MaxRequests {
		return false
	}
	r.requested++
	return true
}

func (r *runner) waitSlot(ctx context.Context) bool {
	if r.cfg.QPS <= 0 {
		return true
	}
	interval := time.Second / time.Duration(r.cfg.QPS)
	r.rateMu.Lock()
	now := time.Now()
	if r.nextSlot.Before(now) {
		r.nextSlot = now
	}
	slot := r.nextSlot
	r.nextSlot = slot.Add(interval)
	r.rateMu.Unlock()

	if wait := time.Until(slot); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
	}
	return true
}

func (r *runner) newRequest(ctx context.Context, seq int64) (*http.Request, error) {
	u := *r.base
	q := u.Query()
	for k, v := range r.cfg.Query {
		q.Set(k, v)
	}
	if r.cfg.CacheBuster {
		q.Set("_cc", fmt.Sprintf("%d-%d", time.Now().UnixNano(), seq))
	}
	u.RawQuery = q.Encode()

	var body io.Reader
	contentType := ""
	switch strings.ToLower(r.cfg.BodyType) {
	case "", "none":
	case "json":
		body = bytes.NewBufferString(r.cfg.BodyJSON)
		contentType = "application/json"
	case "text":
		body = bytes.NewBufferString(r.cfg.BodyText)
		contentType = "text/plain"
	case "x-www-form-urlencoded":
		form := url.Values{}
		for k, v := range r.cfg.BodyForm {
			form.Set(k, v)
		}
		body = bytes.NewBufferString(form.Encode())
		contentType = "application/x-www-form-urlencoded"
	}

	req, err := http.NewRequestWithContext(ctx, r.cfg.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range r.cfg.Header {
		if k = strings.TrimSpace(k); k != "" {
			req.Header.Set(k, v)
		}
	}
	if r.cfg.RandomUA {
		req.Header.Set("User-Agent", userAgents[rand.Intn(len(userAgents))])
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	}
	if req.Header.Get("Accept-Language") == "" {
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	}
	if r.cfg.RandomReferer {
		req.Header.Set("Referer", r.base.Scheme+"://"+r.base.Host+refererPaths[rand.Intn(len(refererPaths))])
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
	if r.cfg.SpoofXFF {
		req.Header.Set("X-Forwarded-For", testNetIP())
	}
	return req, nil
}

func (r *runner) recordResponse(start time.Time, code, bytes int) {
	ms := time.Since(start).Milliseconds()
	second := int(time.Since(r.start) / time.Second)
	blocked := code == 403 || code == 429 || code == 503

	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.metrics
	m.Total++
	m.Bytes += int64(bytes)
	m.StatusCodes[code]++
	if code >= 200 && code < 300 {
		m.Success++
	} else if blocked {
		m.Blocked++
		if r.firstBlockAt == 0 {
			r.firstBlockAt = start.Unix()
			r.firstBlockSec = second
		}
	}
	if ms >= 0 && ms <= 10000 {
		r.hist[ms]++
	}
	w := r.windowLocked(second)
	w.Total++
	w.MaxMs = max64(w.MaxMs, ms)
	w.AvgMs = (w.AvgMs*float64(w.Total-1) + float64(ms)) / float64(w.Total)
	if code >= 200 && code < 300 {
		w.Success++
	} else if blocked {
		w.Blocked++
	}

	if blocked {
		r.consecutive++
	} else {
		r.consecutive = 0
	}
	if r.cfg.StopOnBlock && r.consecutive >= r.cfg.BlockConsecutive && !r.stopped {
		r.stopped = true
		r.stopReason = fmt.Sprintf("连续 %d 次被拦截（HTTP %d），已自动停止", r.consecutive, code)
		if r.cancel != nil {
			r.cancel()
		}
	}
}

func (r *runner) recordError(start time.Time, kind, msg string) {
	ms := time.Since(start).Milliseconds()
	second := int(time.Since(r.start) / time.Second)
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.metrics
	m.Total++
	m.Errors++
	m.ErrorTypes[kind]++
	if ms >= 0 && ms <= 10000 {
		r.hist[ms]++
	}
	w := r.windowLocked(second)
	w.Total++
	w.Errors++
	w.MaxMs = max64(w.MaxMs, ms)
	w.AvgMs = (w.AvgMs*float64(w.Total-1) + float64(ms)) / float64(w.Total)
}

func (r *runner) windowLocked(second int) *entity.CCPreflightWindow {
	for _, w := range r.metrics.Timeline {
		if w.Second == second {
			return w
		}
	}
	w := &entity.CCPreflightWindow{Second: second}
	r.metrics.Timeline = append(r.metrics.Timeline, w)
	return w
}

func (r *runner) finish() {
	elapsed := time.Since(r.start)
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.metrics
	if elapsed > 0 {
		m.RPS = float64(m.Total) / elapsed.Seconds()
	}
	m.Latency = r.latencyLocked()
	sortTimeline(m.Timeline)
	m.FirstBlockSecond = r.firstBlockSec
	m.FirstBlockAt = r.firstBlockAt
	if m.Total > 0 {
		m.BlockRate = float64(m.Blocked) / float64(m.Total)
	}
	if r.stopReason != "" {
		m.StopReason = r.stopReason
	}
	m.Verdict = verdict(m)
}

func (r *runner) snapshot(progress ProgressFunc) {
	r.mu.Lock()
	cp := *r.metrics
	cp.StatusCodes = make(map[int]int64, len(r.metrics.StatusCodes))
	for k, v := range r.metrics.StatusCodes {
		cp.StatusCodes[k] = v
	}
	cp.ErrorTypes = make(map[string]int64, len(r.metrics.ErrorTypes))
	for k, v := range r.metrics.ErrorTypes {
		cp.ErrorTypes[k] = v
	}
	cp.Timeline = make([]*entity.CCPreflightWindow, 0, len(r.metrics.Timeline))
	for _, w := range r.metrics.Timeline {
		cpw := *w
		cp.Timeline = append(cp.Timeline, &cpw)
	}
	cp.StopReason = r.stopReason
	elapsed := time.Since(r.start)
	r.mu.Unlock()
	progress(&cp, elapsed)
}

func (r *runner) latencyLocked() entity.CCPreflightLatency {
	var total int64
	var min, max int64 = 0, 0
	for ms, n := range r.hist {
		if n == 0 {
			continue
		}
		if min == 0 || int64(ms) < min {
			min = int64(ms)
		}
		if int64(ms) > max {
			max = int64(ms)
		}
		total += n
	}
	lat := entity.CCPreflightLatency{MinMs: min, MaxMs: max}
	if total == 0 {
		return lat
	}
	var sum int64
	for ms, n := range r.hist {
		sum += int64(ms) * n
	}
	lat.AvgMs = float64(sum) / float64(total)
	lat.P50Ms = r.percentileLocked(50)
	lat.P90Ms = r.percentileLocked(90)
	lat.P95Ms = r.percentileLocked(95)
	lat.P99Ms = r.percentileLocked(99)
	return lat
}

func (r *runner) percentileLocked(p int) int64 {
	var total int64
	for _, n := range r.hist {
		total += n
	}
	if total == 0 {
		return 0
	}
	need := total * int64(p) / 100
	if need < 1 {
		need = 1
	}
	var acc int64
	for ms, n := range r.hist {
		acc += n
		if acc >= need {
			return int64(ms)
		}
	}
	return 10000
}

func verdict(m *entity.CCPreflightMetrics) string {
	if m.Total == 0 {
		return "未发出请求"
	}
	if m.Blocked > 0 {
		return "触发应用层拦截/限速"
	}
	if m.Errors > 0 && float64(m.Errors)/float64(m.Total) > 0.5 {
		return "请求大量失败，目标可能不可达"
	}
	if c5 := m.StatusCodes[500] + m.StatusCodes[502] + m.StatusCodes[503]; c5 > 0 && float64(c5)/float64(m.Total) > 0.2 {
		return "服务端错误率升高"
	}
	return "未触发明显拦截"
}

func newMetrics() *entity.CCPreflightMetrics {
	return &entity.CCPreflightMetrics{
		StatusCodes: map[int]int64{},
		ErrorTypes:  map[string]int64{},
		Timeline:    make([]*entity.CCPreflightWindow, 0),
	}
}

func newClient(cfg *entity.CCPreflightConfig) *http.Client {
	concurrency := cfg.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	return &http.Client{
		Timeout: time.Duration(cfg.TimeoutMs) * time.Millisecond,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConns:          concurrency * 2,
			MaxIdleConnsPerHost:   concurrency * 2,
			MaxConnsPerHost:       concurrency,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: time.Duration(cfg.TimeoutMs) * time.Millisecond,
			TLSClientConfig:       tlsInsecure(cfg.InsecureTLS),
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func testNetIP() string {
	switch rand.Intn(3) {
	case 0:
		return fmt.Sprintf("192.0.2.%d", rand.Intn(254)+1)
	case 1:
		return fmt.Sprintf("198.51.100.%d", rand.Intn(254)+1)
	default:
		return fmt.Sprintf("203.0.113.%d", rand.Intn(254)+1)
	}
}

func tlsInsecure(insecure bool) *tls.Config {
	return &tls.Config{InsecureSkipVerify: insecure}
}

func classifyError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "dns"):
		return "dns"
	case strings.Contains(msg, "connection refused"):
		return "refused"
	case strings.Contains(msg, "tls") || strings.Contains(msg, "certificate"):
		return "tls"
	case strings.Contains(msg, "eof"):
		return "eof"
	default:
		return "request"
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func sortTimeline(list []*entity.CCPreflightWindow) {
	sort.Slice(list, func(i, j int) bool { return list[i].Second < list[j].Second })
}
