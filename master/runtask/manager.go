// Package runtask 管理“压测 / 渗透测试在探针执行”的内存任务。
// 与 reqtask、porttask 同一思路：配置只存在 master 内存，探针通过 /data 拉取，
// 执行后 HTTP 回传结果；任务 ID 为随机值。
package runtask

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// 任务状态。
const (
	StatusPending = "pending"
	StatusDone    = "done"
	StatusError   = "error"
)

// 任务类型。
const (
	KindStress  = "stress"
	KindPenTest = "pentest"
)

// Task 一个下发给探针的任务。
type Task struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Monitor string          `json:"monitor"`
	Config  json.RawMessage `json:"config"`
	Status  string          `json:"status"`
	Result  json.RawMessage `json:"result"`
	Error   string          `json:"error"`
	Created int64           `json:"created"`
	Updated int64           `json:"updated"`
	Expire  int64           `json:"expire"`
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

var seq int64

// NewID 生成任务 ID。
func NewID(kind string) string {
	buf := make([]byte, 8)
	prefix := "job"
	switch kind {
	case KindStress:
		prefix = "stressremote"
	case KindPenTest:
		prefix = "penremote"
	}
	if _, err := rand.Read(buf); err == nil {
		return prefix + "-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixMilli(), atomic.AddInt64(&seq, 1))
}

// Create 创建任务。ttl 由调用方按任务类型给出（压测可能很长）。
func (m *Manager) Create(kind, monitor string, cfg any, ttl time.Duration) *Task {
	raw, _ := json.Marshal(cfg)
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	now := time.Now()
	task := &Task{
		ID:      NewID(kind),
		Kind:    kind,
		Monitor: monitor,
		Config:  raw,
		Status:  StatusPending,
		Created: now.UnixMilli(),
		Updated: now.UnixMilli(),
		Expire:  now.Add(ttl).UnixMilli(),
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
	if task.Status == StatusPending && time.Now().UnixMilli() > task.Expire {
		task.Status = StatusError
		task.Error = "探针未在超时时间内返回结果"
		task.Updated = time.Now().UnixMilli()
	}
	cp := *task
	return &cp, true
}

// Complete 写入探针回传结果；重复回传幂等。
func (m *Manager) Complete(id, monitor string, result json.RawMessage) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok {
		return nil, fmt.Errorf("任务不存在或已过期")
	}
	if task.Monitor != "" && monitor != "" && !sameMonitor(task.Monitor, monitor) {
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

func sameMonitor(a, b string) bool {
	if a == b {
		return true
	}
	builtin := func(v string) bool { return v == "builtin" || v == "内置探针" }
	return builtin(a) && builtin(b)
}

func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-30 * time.Minute).UnixMilli()
	for id, task := range m.tasks {
		if task.Status == StatusPending && now.UnixMilli() <= task.Expire {
			continue
		}
		if task.Updated < cutoff {
			delete(m.tasks, id)
		}
	}
}
