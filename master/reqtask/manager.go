// Package reqtask 管理“指定探针执行请求器任务”的内存任务。
// 任务配置只存在 master 内存，探针通过 HTTP /data 接口拉取，执行后 HTTP 回传结果，
// 避免把 URL/Header/Body 塞进 UDP 包（UDP 单包远小于请求体）。
package reqtask

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/monitor/requester"
)

// 任务状态。
const (
	StatusPending = "pending"
	StatusDone    = "done"
	StatusError   = "error"
)

// Task 一次指定探针的请求任务。
type Task struct {
	ID       string             `json:"id"`
	Monitor  string             `json:"monitor"`
	TabID    string             `json:"tabId"`
	SavedID  string             `json:"savedId"`
	Name     string             `json:"name"`
	Note     string             `json:"note"`
	Request  *requester.Request `json:"request"`
	Status   string             `json:"status"`
	Result   *requester.Result  `json:"result"`
	Error    string             `json:"error"`
	Created  int64              `json:"created"` // 毫秒
	Updated  int64              `json:"updated"`
	ExpireAt int64              `json:"expireAt"`
}

// Manager 内存任务表。
type Manager struct {
	mu    sync.Mutex
	tasks map[string]*Task
	seq   int64
}

// NewManager 创建任务管理器。
func NewManager() *Manager {
	return &Manager{tasks: map[string]*Task{}}
}

// NewID 生成任务/记录 ID。
func NewID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return "req-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("req-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

var taskSeq int64

// Create 创建任务。expire 根据单请求超时自动延长，避免慢请求刚结束任务就过期。
func (m *Manager) Create(monitor, tabID, savedID, name, note string, req *requester.Request) *Task {
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = requester.DefaultTimeout
	}
	ttl := timeout + 30*time.Second
	if ttl < time.Minute {
		ttl = time.Minute
	}
	if ttl > 2*time.Minute {
		ttl = 2 * time.Minute
	}
	now := time.Now()

	task := &Task{
		ID:       NewID(),
		Monitor:  monitor,
		TabID:    tabID,
		SavedID:  savedID,
		Name:     name,
		Note:     note,
		Request:  req,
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

// Get 读取任务快照；pending 超时自动转为 error。
func (m *Manager) Get(id string) (*Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok {
		return nil, false
	}
	if task.Status == StatusPending && time.Now().UnixMilli() > task.ExpireAt {
		task.Status = StatusError
		task.Error = "探针未在超时时间内返回结果"
		task.Updated = time.Now().UnixMilli()
	}
	cp := *task
	return &cp, true
}

// Complete 写入探针结果；重复上报按幂等成功处理。
func (m *Manager) Complete(id, monitor string, result *requester.Result) (*Task, error) {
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
	if result != nil && result.Error != "" {
		task.Error = result.Error
	}
	cp := *task
	return &cp, nil
}

// Fail 标记任务失败（例如通知探针失败）。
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

// cleanupLocked 清理超过 10 分钟的任务。
func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-10 * time.Minute).UnixMilli()
	for id, task := range m.tasks {
		if task.Updated < cutoff {
			delete(m.tasks, id)
		}
	}
}
