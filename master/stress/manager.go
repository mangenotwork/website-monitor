package stress

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"website-monitor/master/entity"
	"website-monitor/master/stressguard"
)

const maxKeptFinishedJobs = 20

// Manager 管理本进程内的压力测试任务：
// 限制同时运行的任务数，任务结束后回调持久化报告，并在内存里保留最近若干份结果供轮询。
type Manager struct {
	mu         sync.Mutex
	jobs       map[string]*Job
	maxRunning int
	onFinish   func(*entity.StressTestRun)
}

// NewManager 创建任务管理器；maxRunning<=0 时默认 2。
func NewManager(maxRunning int) *Manager {
	if maxRunning <= 0 {
		maxRunning = 2
	}
	return &Manager{
		jobs:       make(map[string]*Job),
		maxRunning: maxRunning,
	}
}

// SetOnFinish 设置任务结束后的持久化回调。
// 只在启动任务前设置，避免运行中切换导致行为不一致。
func (m *Manager) SetOnFinish(fn func(*entity.StressTestRun)) {
	m.mu.Lock()
	m.onFinish = fn
	m.mu.Unlock()
}

// Start 创建并启动一个任务。同时运行的任务数超过上限时返回错误。
func (m *Manager) Start(cfg *entity.StressTestConfig) (*Job, error) {
	job, err := newJob(cfg)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.runningCountLocked() >= m.maxRunning {
		m.mu.Unlock()
		job.prep.close()
		return nil, fmt.Errorf("已有 %d 个压力测试在运行，请停止后再开始", m.maxRunning)
	}
	m.jobs[job.id] = job
	cb := m.onFinish
	m.mu.Unlock()

	// 压测开始即登记影响窗口（在返回前完成，保证后续上报能识别）；
	// 任务结束时由 execute 释放，结束后的 grace 由 stressguard 内部处理。
	release := stressguard.Begin(job.id, cfg.URL)
	go m.execute(job, cb, release)
	return job, nil
}

// execute 运行任务并在结束后回调保存报告。
func (m *Manager) execute(job *Job, cb func(*entity.StressTestRun), release func()) {
	defer release()
	defer func() {
		// job.run 内部已有 recover，这里再兜一层，确保任务状态不会永远停在 running
		if r := recover(); r != nil {
			job.finish(entity.StressStatusError)
		}
	}()

	job.run()
	run := job.Result()

	if cb != nil {
		func() {
			defer func() { _ = recover() }()
			cb(run)
		}()
	}
	m.pruneFinished()
}

// Get 按 ID 取任务。
func (m *Manager) Get(id string) (*Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[id]
	return job, ok
}

// Stop 停止指定任务；任务不存在或已结束返回 false。
func (m *Manager) Stop(id string) bool {
	m.mu.Lock()
	job, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return false
	}
	return job.Stop()
}

// runningCountLocked 统计未结束任务数，调用方需持有 m.mu。
func (m *Manager) runningCountLocked() int {
	n := 0
	for _, job := range m.jobs {
		if !job.IsDone() {
			n++
		}
	}
	return n
}

// pruneFinished 内存里只保留最近 20 个已结束任务。
func (m *Manager) pruneFinished() {
	m.mu.Lock()
	defer m.mu.Unlock()

	done := make([]*Job, 0)
	for _, job := range m.jobs {
		if job.IsDone() {
			done = append(done, job)
		}
	}
	if len(done) <= maxKeptFinishedJobs {
		return
	}
	sort.Slice(done, func(i, j int) bool {
		return done[i].EndAt().Before(done[j].EndAt())
	})
	for _, job := range done[:len(done)-maxKeptFinishedJobs] {
		delete(m.jobs, job.id)
	}
}

// RunningCount 返回当前运行中的任务数（测试与监控用）。
func (m *Manager) RunningCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runningCountLocked()
}

// EndAt 返回任务结束时间；运行中返回零值。
func (j *Job) EndAt() time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.endAt
}
