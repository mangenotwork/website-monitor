// Package certtask 管理「证书监测 · 一键检测全部」的内存任务。
//
// 证书检测是 master 本机主动 TLS 握手（10s 超时），几十个站点串行会超过 HTTP 写超时，
// 因此放到后台任务并发执行（默认 4 并发），页面轮询任务进度与结果。
package certtask

import (
	"crypto/rand"
	"encoding/hex"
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

// Result 单个站点的证书检测结果。
type Result struct {
	HostID   string `json:"hostID"`
	Host     string `json:"host"`
	HTTPS    bool   `json:"https"`
	Status   string `json:"status"` // ok / warn / expired / nohttps / error
	Days     int64  `json:"days"`
	NotAfter int64  `json:"notAfter"`
	Error    string `json:"error,omitempty"`
}

// Task 一次批量检测任务。
type Task struct {
	ID       string    `json:"id"`
	Status   string    `json:"status"`
	Total    int       `json:"total"`
	Done     int       `json:"done"`
	Results  []*Result `json:"results"`
	Error    string    `json:"error,omitempty"`
	Created  int64     `json:"created"`
	Updated  int64     `json:"updated"`
	ExpireAt int64     `json:"expireAt"`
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
		return "cert-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("cert-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

const (
	taskTTL      = 30 * time.Minute
	cleanupAfter = 15 * time.Minute
)

// Create 创建批量检测任务；total 为需要检测的站点数。
func (m *Manager) Create(total int) *Task {
	now := time.Now()
	task := &Task{
		ID:       NewID(),
		Status:   StatusPending,
		Total:    total,
		Results:  make([]*Result, 0, total),
		Created:  now.UnixMilli(),
		Updated:  now.UnixMilli(),
		ExpireAt: now.Add(taskTTL).UnixMilli(),
	}
	if total <= 0 {
		task.Status = StatusDone
		task.Error = "没有需要检测的 HTTPS 站点"
	}

	m.mu.Lock()
	m.cleanupLocked(now)
	m.tasks[task.ID] = task
	m.mu.Unlock()
	return task
}

// Add 追加一个站点的结果；全部完成后任务自动置为 done。
func (m *Manager) Add(id string, result *Result) {
	if result == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok || task.Status != StatusPending {
		return
	}
	task.Results = append(task.Results, result)
	task.Done++
	task.Updated = time.Now().UnixMilli()
	if task.Done >= task.Total {
		task.Status = StatusDone
	}
}

// Fail 标记任务整体失败（例如读取站点列表失败）。
func (m *Manager) Fail(id, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task, ok := m.tasks[id]; ok && task.Status == StatusPending {
		task.Status = StatusError
		task.Error = msg
		task.Updated = time.Now().UnixMilli()
	}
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
		task.Error = "批量证书检测未在超时时间内完成"
		task.Updated = time.Now().UnixMilli()
	}

	cp := *task
	cp.Results = make([]*Result, len(task.Results))
	for i, r := range task.Results {
		if r == nil {
			continue
		}
		rc := *r
		cp.Results[i] = &rc
	}
	return &cp, true
}

// cleanupLocked 清理结束超过 15 分钟的任务；运行中的任务保留。
func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-cleanupAfter).UnixMilli()
	for id, task := range m.tasks {
		if task.Status == StatusPending {
			if now.UnixMilli() <= task.ExpireAt {
				continue
			}
			task.Status = StatusError
			task.Error = "批量证书检测未在超时时间内完成"
			task.Updated = now.UnixMilli()
		}
		if task.Updated < cutoff {
			delete(m.tasks, id)
		}
	}
}
