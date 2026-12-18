// Package nmaptask 管理「Nmap 深度扫描」任务：master 本机与指定探针共用同一套状态机。
//
// 与 porttask 的区别：
//   - 配置/结果类型换成 nmapscan.Config / nmapscan.Result；
//   - 支持取消（本地任务通过 context 结束子进程）；
//   - 多探针分片由 handler 组合多个 Task 并汇总，本包只负责单个任务。
package nmaptask

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/monitor/nmapscan"
)

// 状态。
const (
	StatusPending  = "pending"
	StatusDone     = "done"
	StatusError    = "error"
	StatusCanceled = "canceled"
)

// Task 一次深度扫描任务。
type Task struct {
	ID       string           `json:"id"`
	Monitor  string           `json:"monitor"` // 空表示 master 本机
	Config   *nmapscan.Config `json:"config"`
	Status   string           `json:"status"`
	Result   *nmapscan.Result `json:"result"`
	Error    string           `json:"error"`
	Created  int64            `json:"created"`
	Updated  int64            `json:"updated"`
	ExpireAt int64            `json:"expireAt"`

	cancel context.CancelFunc
}

// Manager 内存任务表。
type Manager struct {
	mu    sync.Mutex
	tasks map[string]*Task
}

// NewManager 创建任务管理器。
func NewManager() *Manager {
	return &Manager{tasks: map[string]*Task{}}
}

var taskSeq int64

// NewID 生成任务 ID。
func NewID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return "nmap-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("nmap-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

// maxTaskTTL 长任务 TTL 上限。
const maxTaskTTL = 7 * 24 * time.Hour

// Create 创建任务；ttl<=0 时按 10 分钟兜底。
func (m *Manager) Create(monitor string, cfg *nmapscan.Config, ttl time.Duration) *Task {
	if ttl < 2*time.Minute {
		ttl = 2 * time.Minute
	}
	if ttl > maxTaskTTL {
		ttl = maxTaskTTL
	}
	now := time.Now()
	task := &Task{
		ID:       NewID(),
		Monitor:  strings.TrimSpace(monitor),
		Config:   cfg,
		Status:   StatusPending,
		Created:  now.UnixMilli(),
		Updated:  now.UnixMilli(),
		ExpireAt: now.Add(ttl).UnixMilli(),
	}

	m.mu.Lock()
	m.cleanupLocked(now)
	m.tasks[task.ID] = task
	m.mu.Unlock()
	return task
}

// SetCancel 为本地任务登记取消函数。
func (m *Manager) SetCancel(id string, cancel context.CancelFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task, ok := m.tasks[id]; ok {
		task.cancel = cancel
	}
}

// Get 返回任务快照；pending 超时转 error。
func (m *Manager) Get(id string) (*Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok {
		return nil, false
	}
	if task.Status == StatusPending && time.Now().UnixMilli() > task.ExpireAt {
		task.Status = StatusError
		task.Error = "扫描未在超时时间内完成"
		task.Updated = time.Now().UnixMilli()
	}
	cp := *task
	return &cp, true
}

// Complete 写入结果；重复上报按幂等成功处理。
func (m *Manager) Complete(id, monitor string, result *nmapscan.Result) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok {
		return nil, fmt.Errorf("任务不存在或已过期")
	}
	monitor = strings.TrimSpace(monitor)
	if task.Monitor == "" {
		if !strings.EqualFold(monitor, "master") {
			return nil, fmt.Errorf("任务执行节点不匹配")
		}
	} else if monitor == "" || !sameMonitor(task.Monitor, monitor) {
		return nil, fmt.Errorf("任务执行节点不匹配")
	}
	if task.Status == StatusDone {
		cp := *task
		return &cp, nil
	}
	if task.Status == StatusCanceled {
		return nil, fmt.Errorf("任务已取消")
	}
	if task.Status != StatusPending {
		return nil, fmt.Errorf("任务已结束")
	}

	task.Result = result
	task.Status = StatusDone
	task.Updated = time.Now().UnixMilli()
	if result == nil {
		task.Status = StatusError
		task.Error = "扫描没有返回结果"
	} else if result.Error != "" {
		// 保留结果，同时把错误挂到任务上，前端既能看到部分结果也能看到原因。
		task.Error = result.Error
	}
	cp := *task
	return &cp, nil
}

// Fail 标记任务失败（通知探针失败、执行异常等）。
func (m *Manager) Fail(id, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task, ok := m.tasks[id]; ok && task.Status == StatusPending {
		task.Status = StatusError
		task.Error = msg
		task.Updated = time.Now().UnixMilli()
	}
}

// Cancel 取消 pending 任务；已完成返回 false。
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	task, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	if task.Status != StatusPending {
		m.mu.Unlock()
		return false
	}
	cancel := task.cancel
	task.Status = StatusCanceled
	task.Error = "已取消"
	task.Updated = time.Now().UnixMilli()
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return true
}

// sameMonitor 兼容内置探针的两种写法。
func sameMonitor(a, b string) bool {
	a = strings.ToLower(strings.TrimSpace(a))
	b = strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return true
	}
	builtin := func(v string) bool { return v == "builtin" || v == "内置探针" }
	return builtin(a) && builtin(b)
}

// cleanupLocked 清理已结束 15 分钟以上的任务；运行中长任务不清理。
func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-15 * time.Minute).UnixMilli()
	for id, task := range m.tasks {
		if task.Status == StatusPending {
			if now.UnixMilli() <= task.ExpireAt {
				continue
			}
			task.Status = StatusError
			task.Error = "扫描未在超时时间内完成"
		}
		if task.Updated < cutoff {
			delete(m.tasks, id)
		}
	}
}
