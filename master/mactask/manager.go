// Package mactask 管理“MAC 地址扫描”内存任务：
// master 本机与指定探针共用状态与轮询，探针通过 /data 拉配置、执行后回传结果。
package mactask

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/monitor/macscan"
)

// 任务状态。
const (
	StatusPending = "pending"
	StatusDone    = "done"
	StatusError   = "error"
)

// Task 一次 MAC 扫描任务。
type Task struct {
	ID       string          `json:"id"`
	Monitor  string          `json:"monitor"` // 空表示 master 本机
	Config   *macscan.Config `json:"config"`
	Status   string          `json:"status"`
	Result   *macscan.Result `json:"result"`
	Error    string          `json:"error"`
	Created  int64           `json:"created"`
	Updated  int64           `json:"updated"`
	ExpireAt int64           `json:"expireAt"`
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
		return "mac-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("mac-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

// Create 创建任务；过期时间按最坏扫描耗时自动放宽。
func (m *Manager) Create(monitor string, cfg *macscan.Config) *Task {
	ttl := time.Duration(macscan.EstimateWorstMs(cfg))*time.Millisecond + time.Minute
	if ttl < 2*time.Minute {
		ttl = 2 * time.Minute
	}
	if ttl > 10*time.Minute {
		ttl = 10 * time.Minute
	}
	now := time.Now()
	task := &Task{
		ID:       NewID(),
		Monitor:  monitor,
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

// Get 读取任务快照；pending 超时自动转 error。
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

// Complete 写入扫描结果；重复上报按幂等成功处理。
func (m *Manager) Complete(id, monitor string, result *macscan.Result) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok {
		return nil, fmt.Errorf("任务不存在或已过期")
	}
	monitor = strings.TrimSpace(monitor)
	if task.Monitor == "" {
		// master 本机任务只允许本机执行端完成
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
		task.Error = result.Error
	}
	cp := *task
	return &cp, nil
}

// Fail 标记任务失败。
func (m *Manager) Fail(id, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task, ok := m.tasks[id]; ok && task.Status == StatusPending {
		task.Status = StatusError
		task.Error = msg
		task.Updated = time.Now().UnixMilli()
	}
}

// sameMonitor 兼容内置探针的两种名字（builtin / 内置探针）。
func sameMonitor(a, b string) bool {
	x := strings.ToLower(strings.TrimSpace(a))
	y := strings.ToLower(strings.TrimSpace(b))
	if x == y {
		return true
	}
	builtin := func(v string) bool { return v == "builtin" || v == "内置探针" }
	return builtin(x) && builtin(y)
}

func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-10 * time.Minute).UnixMilli()
	for id, task := range m.tasks {
		if task.Updated < cutoff {
			delete(m.tasks, id)
		}
	}
}
