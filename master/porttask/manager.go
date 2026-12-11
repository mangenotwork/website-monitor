// Package porttask 管理“端口扫描”内存任务：
// master 本机执行与指定探针执行共用同一套任务状态，方便前端统一轮询。
// 探针通过 /data 接口拉取配置、执行后回传结果，避免把端口列表塞进 UDP 包。
package porttask

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/monitor/portscan"
)

// 任务状态。
const (
	StatusPending = "pending"
	StatusDone    = "done"
	StatusError   = "error"
)

// Task 一次端口扫描任务。
type Task struct {
	ID       string           `json:"id"`
	Monitor  string           `json:"monitor"` // 空表示 master 本机
	Config   *portscan.Config `json:"config"`
	Status   string           `json:"status"`
	Result   *portscan.Result `json:"result"`
	Error    string           `json:"error"`
	Created  int64            `json:"created"`
	Updated  int64            `json:"updated"`
	ExpireAt int64            `json:"expireAt"`
}

// Manager 内存任务表。同一时间允许多个不同目标/探针的任务并存。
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
		return "scan-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("scan-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

// maxTaskTTL 长扫描任务的 TTL 上限。端口数量不再限制，2 万端口在低并发下
// 可能跑几十分钟，TTL 必须按最坏耗时放宽，避免扫描还没结束任务就被判过期。
const maxTaskTTL = 7 * 24 * time.Hour

// Create 创建任务，过期时间按最坏扫描耗时自动放宽。
func (m *Manager) Create(monitor string, cfg *portscan.Config) *Task {
	ttl := time.Duration(portscan.EstimateWorstMs(cfg))*time.Millisecond + time.Minute
	if ttl < 2*time.Minute {
		ttl = 2 * time.Minute
	}
	if ttl > maxTaskTTL {
		ttl = maxTaskTTL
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
		task.Error = "扫描未在超时时间内完成"
		task.Updated = time.Now().UnixMilli()
	}
	cp := *task
	return &cp, true
}

// Complete 写入扫描结果；重复上报按幂等成功处理。
func (m *Manager) Complete(id, monitor string, result *portscan.Result) (*Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	task, ok := m.tasks[id]
	if !ok {
		return nil, fmt.Errorf("任务不存在或已过期")
	}
	monitor = strings.TrimSpace(monitor)
	if task.Monitor == "" {
		// master 本机任务只允许本机执行端完成，避免任意探针误回传覆盖结果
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

// Fail 标记任务失败（例如通知探针失败、执行异常）。
func (m *Manager) Fail(id, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task, ok := m.tasks[id]; ok && task.Status == StatusPending {
		task.Status = StatusError
		task.Error = msg
		task.Updated = time.Now().UnixMilli()
	}
}

// sameMonitor 比较任务节点与回传节点。
// 内置探针的 UDP 客户端名是 builtin，而日志/任务里显示的 GlobalName 是「内置探针」，
// 两种写法都视为同一节点。
func sameMonitor(taskMonitor, reportMonitor string) bool {
	a := strings.ToLower(strings.TrimSpace(taskMonitor))
	b := strings.ToLower(strings.TrimSpace(reportMonitor))
	if a == b {
		return true
	}
	builtin := func(v string) bool { return v == "builtin" || v == "内置探针" }
	return builtin(a) && builtin(b)
}

// cleanupLocked 清理已结束超过 15 分钟的任务；仍在扫描中的长任务不能被清理。
func (m *Manager) cleanupLocked(now time.Time) {
	cutoff := now.Add(-15 * time.Minute).UnixMilli()
	for id, task := range m.tasks {
		if task.Status == StatusPending {
			// 未过期就继续保留；过期后先转 error，再等 15 分钟清理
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
