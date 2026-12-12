package stress

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mangenotwork/common/log"

	"website-monitor/monitor/stressmodel"
)

var jobSeq int64

// newJobID 生成压力测试任务/报告 ID。
func newJobID() string {
	return fmt.Sprintf("stress-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&jobSeq, 1))
}

// Job 一次运行中的压力测试。
// 指标收集与任务状态都由 Job 自己维护，Manager 只负责生命周期与并发上限。
type Job struct {
	mu   sync.Mutex
	id   string
	cfg  *stressmodel.Config
	prep *prepared

	status        string
	startAt       time.Time
	endAt         time.Time
	stopRequested bool
	panicked      int32
	cancel        context.CancelFunc

	collector *collector
	done      chan struct{}
	closeOnce sync.Once

	// 限速调度
	rateMu   sync.Mutex
	nextSlot time.Time
}

// newJob 校验配置并创建任务，尚未开始执行。
func newJob(cfg *stressmodel.Config) (*Job, error) {
	prep, err := prepare(cfg)
	if err != nil {
		return nil, err
	}
	duration := cfg.DurationSec
	if duration <= 0 {
		duration = 30
	}
	return &Job{
		id:        newJobID(),
		cfg:       cfg,
		prep:      prep,
		status:    stressmodel.StressStatusRunning,
		collector: newCollector(duration + 2),
		done:      make(chan struct{}),
	}, nil
}

// ID 返回任务 ID。
func (j *Job) ID() string { return j.id }

// Status 返回当前状态。
func (j *Job) Status() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

// IsDone 返回任务是否已结束。
func (j *Job) IsDone() bool {
	return j.Status() != stressmodel.StressStatusRunning
}

// Done 返回任务结束信号，供测试或上层等待。
func (j *Job) Done() <-chan struct{} {
	return j.done
}

// Stop 请求停止任务；已在结束的任务返回 false。
func (j *Job) Stop() bool {
	j.mu.Lock()
	if j.status != stressmodel.StressStatusRunning {
		j.mu.Unlock()
		return false
	}
	j.stopRequested = true
	cancel := j.cancel
	j.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return true
}

// run 是实际执行体，由 Manager 在独立 goroutine 中调用。
func (j *Job) run() {
	defer func() {
		if r := recover(); r != nil {
			log.Error("压力测试任务 panic: ", r)
			j.finish(stressmodel.StressStatusError)
		}
	}()
	defer j.prep.close()

	start := time.Now()
	duration := time.Duration(j.cfg.DurationSec) * time.Second
	if duration <= 0 {
		duration = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), duration)

	j.mu.Lock()
	j.startAt = start
	j.cancel = cancel
	stopped := j.stopRequested
	j.mu.Unlock()
	if stopped {
		cancel()
		j.finish(stressmodel.StressStatusStopped)
		return
	}
	defer cancel()

	var wg sync.WaitGroup
	var planned int64
	concurrency := j.cfg.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}

	// 并发爬坡：把 worker 的启动时间摊到 RampSec 秒内
	ramp := j.cfg.RampSec
	for i := 0; i < concurrency; i++ {
		if i > 0 && ramp > 0 {
			delay := (time.Duration(ramp) * time.Second) / time.Duration(concurrency)
			if delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					wg.Wait()
					j.finish(j.endStatus())
					return
				case <-timer.C:
				}
			}
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer func() {
				// 单个 worker panic 不能带崩整个 master
				if r := recover(); r != nil {
					atomic.StoreInt32(&j.panicked, 1)
					log.Error("压力测试 worker panic: ", r, "\n", string(debug.Stack()))
				}
				wg.Done()
			}()
			j.worker(ctx, start, &planned)
		}()
	}

	wg.Wait()
	j.finish(j.endStatus())
}

// endStatus 根据是否被手动停止给出结束状态。
func (j *Job) endStatus() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stopRequested {
		return stressmodel.StressStatusStopped
	}
	if atomic.LoadInt32(&j.panicked) == 1 {
		return stressmodel.StressStatusError
	}
	return stressmodel.StressStatusFinished
}

// finish 写入结束时间与状态，并关闭 done。
func (j *Job) finish(status string) {
	j.mu.Lock()
	j.endAt = time.Now()
	j.status = status
	j.mu.Unlock()
	j.closeOnce.Do(func() { close(j.done) })
}

// acquire 按全局 QPS 预约一个请求时隙；QPS<=0 直接放行。
func (j *Job) acquire(ctx context.Context) bool {
	if j.cfg.QPS <= 0 {
		return true
	}
	interval := time.Second / time.Duration(j.cfg.QPS)
	if interval <= 0 {
		interval = time.Microsecond
	}

	j.rateMu.Lock()
	now := time.Now()
	if j.nextSlot.Before(now) {
		j.nextSlot = now
	}
	slot := j.nextSlot
	j.nextSlot = slot.Add(interval)
	j.rateMu.Unlock()

	wait := slot.Sub(now)
	if wait <= 0 {
		return true
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// worker 是单个并发 worker 的循环。
func (j *Job) worker(ctx context.Context, start time.Time, planned *int64) {
	cfg := j.cfg
	for {
		if ctx.Err() != nil {
			return
		}
		if cfg.MaxRequests > 0 {
			n := atomic.AddInt64(planned, 1)
			if n > cfg.MaxRequests {
				return
			}
		}
		if !j.acquire(ctx) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		j.request(ctx, start)
	}
}

// request 执行一次请求并记录指标。
func (j *Job) request(ctx context.Context, start time.Time) {
	begin := time.Now()
	second := int(time.Since(start).Seconds())

	req, err := j.prep.newRequest(ctx)
	if err != nil {
		j.collector.record(second, time.Since(begin), 0, outcomeError, "build", err.Error(), 0)
		return
	}

	resp, err := j.prep.client.Do(req)
	if err != nil {
		// 到点/手动停止导致的取消不计入错误，否则报告里的错误数会被“正常收尾”污染
		if ctx.Err() != nil {
			return
		}
		j.collector.record(second, time.Since(begin), 0, outcomeError, classifyError(err), err.Error(), 0)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	// 压测只读取有限响应体，避免大响应把客户端拖慢
	n, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, stressBodyReadLimit))
	latency := time.Since(begin)
	if readErr != nil {
		if ctx.Err() != nil {
			return
		}
		j.collector.record(second, latency, resp.StatusCode, outcomeError, "read", readErr.Error(), n)
		return
	}

	outcome := outcomeFailed
	if statusMatches(j.cfg.ExpectStatus, resp.StatusCode) {
		outcome = outcomeOK
	}
	j.collector.record(second, latency, resp.StatusCode, outcome, "", "", n)
}

// Snapshot 返回实时进度。
func (j *Job) Snapshot() *stressmodel.Progress {
	j.mu.Lock()
	status := j.status
	startAt := j.startAt
	endAt := j.endAt
	cfg := j.cfg
	j.mu.Unlock()

	if startAt.IsZero() {
		startAt = time.Now()
	}
	end := time.Now()
	if !endAt.IsZero() {
		end = endAt
	}
	elapsedMs := end.Sub(startAt).Milliseconds()
	if elapsedMs < 0 {
		elapsedMs = 0
	}
	durationMs := int64(0)
	if cfg.DurationSec > 0 {
		durationMs = int64(cfg.DurationSec) * 1000
	}
	remain := durationMs - elapsedMs
	if remain < 0 {
		remain = 0
	}
	done := status != stressmodel.StressStatusRunning

	return &stressmodel.Progress{
		JobID:     j.id,
		Status:    status,
		Config:    cfg,
		StartAt:   startAt.UnixMilli(),
		EndAt:     endAt.UnixMilli(),
		ElapsedMs: elapsedMs,
		RemainMs:  remain,
		Done:      done,
		Metrics:   j.collector.snapshot(elapsedMs),
	}
}

// Result 生成最终报告。
func (j *Job) Result() *stressmodel.Run {
	j.mu.Lock()
	status := j.status
	startAt := j.startAt
	endAt := j.endAt
	j.mu.Unlock()

	if startAt.IsZero() {
		startAt = time.Now()
	}
	if endAt.IsZero() {
		endAt = time.Now()
	}
	durationMs := endAt.Sub(startAt).Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}
	return &stressmodel.Run{
		ID:         j.id,
		Config:     j.cfg,
		Status:     status,
		StartAt:    startAt.UnixMilli(),
		EndAt:      endAt.UnixMilli(),
		DurationMs: durationMs,
		Metrics:    j.collector.snapshot(durationMs),
	}
}
