// Package scantask 管理「本机/指定探针执行」的扫描类内存任务。
//
// ICMP 扫描与 WWW 服务扫描的流程完全一致：master 建任务 → UDP 通知探针 →
// 探针经 /data 拉配置并回传结果 → 前端轮询状态。两者的配置与结果类型不同，
// 这里用 Kind + any 承载，避免为每个工具再复制一份任务表。
// （端口扫描、MAC 扫描已有各自的包，保持原状不动。）
package scantask

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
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
	KindIcmp = "icmp"
	KindWWW  = "www"
)

// Task 一次扫描任务。
type Task struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Monitor  string `json:"monitor"` // 空表示 master 本机
	Config   any    `json:"config"`
	Status   string `json:"status"`
	Result   any    `json:"result"`
	Error    string `json:"error"`
	Created  int64  `json:"created"`
	Updated  int64  `json:"updated"`
	ExpireAt int64  `json:"expireAt"`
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

// NewID 生成任务 ID（带类型前缀，便于日志排查）。
func NewID(kind string) string {
	buf := make([]byte, 8)
	prefix := "scan"
	switch kind {
	case KindIcmp:
		prefix = "icmp"
	case KindWWW:
		prefix = "www"
	}
	if _, err := rand.Read(buf); err == nil {
		return prefix + "-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

// maxTaskTTL 长任务 TTL 上限。
const maxTaskTTL = 7 * 24 * time.Hour

// Create 创建任务；ttl<=0 时按 10 分钟兜底，超过上限则截断。
func (m *Manager) Create(kind, monitor string, cfg any, ttl time.Duration) *Task {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if ttl > maxTaskTTL {
		ttl = maxTaskTTL
	}
	now := time.Now()

	task := &Task{
		ID:       NewID(kind),
		Kind:     kind,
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

// GetByKind 按类型与 ID 读取；类型不匹配时视为不存在，避免跨工具串任务。
func (m *Manager) GetByKind(kind, id string) (*Task, bool) {
	task, ok := m.Get(id)
	if !ok || task.Kind != kind {
		return nil, false
	}
	return task, true
}

// Complete 写入结果；重复回传按幂等成功处理。
func (m *Manager) Complete(id, monitor string, result any) (*Task, error) {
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

// sameMonitor 比较任务节点与回传节点；内置探针的两种写法视为同一节点。
func sameMonitor(a, b string) bool {
	x := strings.ToLower(strings.TrimSpace(a))
	y := strings.ToLower(strings.TrimSpace(b))
	if x == y {
		return true
	}
	builtin := func(v string) bool { return v == "builtin" || v == "内置探针" }
	return builtin(x) && builtin(y)
}

// cleanupLocked 清理已结束超过 15 分钟的任务；仍在扫描中的长任务不清理。
func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-15 * time.Minute).UnixMilli()
	for id, task := range m.tasks {
		if task.Status == StatusPending {
			if now.UnixMilli() <= task.ExpireAt {
				continue
			}
			task.Status = StatusError
			task.Error = "扫描未在超时时间内完成"
			task.Updated = now.UnixMilli()
		}
		if task.Updated < cutoff {
			delete(m.tasks, id)
		}
	}
}
