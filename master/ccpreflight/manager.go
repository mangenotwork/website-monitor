package ccpreflight

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/master/entity"
)

const (
	maxRunning = 2
	keepDone   = time.Hour
)

// Task 一次 CC 预演的内存任务。
type Task struct {
	mu sync.Mutex

	ID         string
	Config     *entity.CCPreflightConfig
	Status     string
	StartAt    int64
	EndAt      int64
	Metrics    *entity.CCPreflightMetrics
	StopReason string
	Error      string

	cancel context.CancelFunc
	done   chan struct{}
}

var taskSeq int64

func newTaskID() string {
	return fmt.Sprintf("cc-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

// Manager 管理本机 CC 预演任务，最多 2 个并发。
type Manager struct {
	mu       sync.Mutex
	tasks    map[string]*Task
	running  int
	onFinish func(*entity.CCPreflightRun)
	onStart  func(id, targetURL string) func()
}

// NewManager 创建任务管理器。
func NewManager() *Manager {
	return &Manager{tasks: map[string]*Task{}}
}

// SetOnFinish 设置报告落库回调。
func (m *Manager) SetOnFinish(fn func(*entity.CCPreflightRun)) {
	m.mu.Lock()
	m.onFinish = fn
	m.mu.Unlock()
}

// SetOnStart 设置影响窗口登记回调（压测期间静默目标站点报警）。
func (m *Manager) SetOnStart(fn func(id, targetURL string) func()) {
	m.mu.Lock()
	m.onStart = fn
	m.mu.Unlock()
}

// Start 创建并异步执行一次预演。
func (m *Manager) Start(cfg *entity.CCPreflightConfig) (*Task, error) {
	if cfg == nil {
		return nil, fmt.Errorf("配置为空")
	}
	m.mu.Lock()
	m.cleanupLocked()
	if m.running >= maxRunning {
		m.mu.Unlock()
		return nil, fmt.Errorf("已有 %d 个 CC 预演在运行，请稍后再试", m.running)
	}
	task := &Task{
		ID:      newTaskID(),
		Config:  cfg,
		Status:  entity.CCStatusRunning,
		StartAt: time.Now().UnixMilli(),
		Metrics: newMetrics(),
		done:    make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.DurationSec+30)*time.Second)
	task.cancel = cancel
	m.tasks[task.ID] = task
	m.running++
	onStart := m.onStart
	m.mu.Unlock()

	guardEnd := func() {}
	if onStart != nil {
		guardEnd = onStart(task.ID, cfg.URL)
	}

	go m.execute(ctx, task, guardEnd)
	return task, nil
}

func (m *Manager) execute(ctx context.Context, task *Task, guardEnd func()) {
	defer guardEnd()
	defer func() {
		if rec := recover(); rec != nil {
			m.finish(task, entity.CCStatusError, fmt.Sprintf("预演异常: %v", rec), nil)
		}
	}()

	progress := func(metrics *entity.CCPreflightMetrics, elapsed time.Duration) {
		task.mu.Lock()
		task.Metrics = metrics
		_ = elapsed
		task.mu.Unlock()
	}
	metrics, err := Run(ctx, task.Config, progress)
	if err != nil {
		m.finish(task, entity.CCStatusError, err.Error(), metrics)
		return
	}
	status := entity.CCStatusFinished
	if ctx.Err() != nil {
		status = entity.CCStatusStopped
	}
	m.finish(task, status, "", metrics)
}

func (m *Manager) finish(task *Task, status, errMsg string, metrics *entity.CCPreflightMetrics) {
	task.mu.Lock()
	task.Status = status
	task.EndAt = time.Now().UnixMilli()
	task.Error = errMsg
	if metrics != nil {
		task.Metrics = metrics
		if task.StopReason != "" && metrics.StopReason == "" {
			metrics.StopReason = task.StopReason
		}
	}
	if task.Metrics != nil && task.Metrics.StopReason != "" {
		task.StopReason = task.Metrics.StopReason
	}
	cfg := task.Config
	run := &entity.CCPreflightRun{
		ID:         task.ID,
		Config:     cfg,
		Status:     status,
		StartAt:    task.StartAt,
		EndAt:      task.EndAt,
		DurationMs: task.EndAt - task.StartAt,
		Metrics:    task.Metrics,
	}
	task.mu.Unlock()

	m.mu.Lock()
	if m.running > 0 {
		m.running--
	}
	onFinish := m.onFinish
	m.mu.Unlock()
	if task.cancel != nil {
		task.cancel()
	}
	if onFinish != nil {
		onFinish(run)
	}
	close(task.done)
}

// Stop 手动停止任务。
func (m *Manager) Stop(id string) bool {
	m.mu.Lock()
	task, ok := m.tasks[id]
	m.mu.Unlock()
	if !ok {
		return false
	}
	task.mu.Lock()
	if task.Status != entity.CCStatusRunning {
		task.mu.Unlock()
		return false
	}
	task.StopReason = "手动停止"
	if task.Metrics != nil && task.Metrics.StopReason == "" {
		task.Metrics.StopReason = "手动停止"
	}
	cancel := task.cancel
	task.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return true
}

// Get 返回任务快照。
func (m *Manager) Get(id string) (*entity.CCPreflightProgress, bool) {
	m.mu.Lock()
	task, ok := m.tasks[id]
	m.mu.Unlock()
	if !ok {
		return nil, false
	}
	task.mu.Lock()
	defer task.mu.Unlock()
	return &entity.CCPreflightProgress{
		JobID:      task.ID,
		Status:     task.Status,
		Config:     task.Config,
		StartAt:    task.StartAt,
		EndAt:      task.EndAt,
		ElapsedMs:  snapshotElapsed(task),
		RemainMs:   snapshotRemain(task),
		Done:       task.Status != entity.CCStatusRunning,
		Metrics:    task.Metrics,
		StopReason: task.StopReason,
	}, true
}

func snapshotElapsed(task *Task) int64 {
	end := task.EndAt
	if end == 0 {
		end = time.Now().UnixMilli()
	}
	return end - task.StartAt
}

func snapshotRemain(task *Task) int64 {
	if task.Status != entity.CCStatusRunning || task.Config == nil {
		return 0
	}
	remain := int64(task.Config.DurationSec)*1000 - snapshotElapsed(task)
	if remain < 0 {
		return 0
	}
	return remain
}

func (m *Manager) cleanupLocked() {
	cutoff := time.Now().Add(-keepDone).UnixMilli()
	for id, task := range m.tasks {
		task.mu.Lock()
		done := task.Status != entity.CCStatusRunning && task.EndAt > 0 && task.EndAt < cutoff
		task.mu.Unlock()
		if done {
			delete(m.tasks, id)
		}
	}
}
