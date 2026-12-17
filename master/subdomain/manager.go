package subdomain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/master/entity"
)

const (
	// maxRunningTasks 同时运行的子域名任务上限，避免一台 master 被多个大字典任务拖垮。
	maxRunningTasks = 2
	// finishedTaskKeep 已完成任务在内存里保留多久（结果同时已落库，超时后从库读取）。
	finishedTaskKeep = time.Hour
)

// Manager 内存任务管理器。
type Manager struct {
	mu          sync.Mutex
	tasks       map[string]*taskState
	running     int
	persist     func(*entity.SubdomainTask)
	newRunner   func(*Config) (*Runner, error)
	validateURL func(string) error
	siteData    SiteDataFunc
	ipGeo       IPGeoFunc
	ignore      IgnoreFunc
}

type taskState struct {
	task   *entity.SubdomainTask
	cancel context.CancelFunc
}

// NewManager 创建任务管理器；persist 为完成后落库回调，可为空（测试用）。
func NewManager(persist func(*entity.SubdomainTask)) *Manager {
	return &Manager{
		tasks:     map[string]*taskState{},
		persist:   persist,
		newRunner: NewRunner,
	}
}

var taskSeq int64

func newTaskID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return "sub-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("sub-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&taskSeq, 1))
}

// SetURLValidator 注入 SSRF 校验，必须在 Start 前调用。
func (m *Manager) SetURLValidator(fn func(string) error) {
	m.mu.Lock()
	m.validateURL = fn
	m.mu.Unlock()
}

// SetSiteData 注入平台已监测站点数据，必须在 Start 前调用。
func (m *Manager) SetSiteData(fn SiteDataFunc) {
	m.mu.Lock()
	m.siteData = fn
	m.mu.Unlock()
}

// SetIPGeo 注入 IP 属地解析器，必须在 Start 前调用。
func (m *Manager) SetIPGeo(fn IPGeoFunc) {
	m.mu.Lock()
	m.ipGeo = fn
	m.mu.Unlock()
}

// SetIgnore 注入忽略名单判断，必须在 Start 前调用。
func (m *Manager) SetIgnore(fn IgnoreFunc) {
	m.mu.Lock()
	m.ignore = fn
	m.mu.Unlock()
}

// Start 创建并异步执行一次任务。
func (m *Manager) Start(cfg *Config) (*entity.SubdomainTask, error) {
	if cfg == nil {
		return nil, fmt.Errorf("参数为空")
	}
	if err := fillDefaults(cfg); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked()
	if m.running >= maxRunningTasks {
		return nil, fmt.Errorf("已有 %d 个探索任务在运行，请稍后再试", m.running)
	}

	now := time.Now()
	mode := cfg.Mode
	if mode == "" {
		mode = modeOfSources(cfg.Sources)
	}
	task := &entity.SubdomainTask{
		ID:        newTaskID(),
		Root:      cfg.Root,
		Mode:      mode,
		Sources:   append([]string(nil), cfg.Sources...),
		Dict:      cfg.Dict,
		Status:    entity.SubdomainStatusPending,
		CreatedAt: now.Unix(),
		Progress:  progressFor(cfg.Sources),
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Budget)
	state := &taskState{task: task, cancel: cancel}
	m.tasks[task.ID] = state
	m.running++

	runner, err := m.newRunner(cfg)
	if err != nil {
		m.running--
		delete(m.tasks, task.ID)
		cancel()
		return nil, err
	}
	runner.SetURLValidator(m.validateURL)
	runner.SetSiteData(m.siteData)
	runner.SetIPGeo(m.ipGeo)
	runner.SetIgnore(m.ignore)

	go m.execute(ctx, state, runner)
	return cloneTask(task, false), nil
}

func (m *Manager) execute(ctx context.Context, state *taskState, runner *Runner) {
	defer func() {
		if r := recover(); r != nil {
			m.finish(state, entity.SubdomainStatusError, fmt.Sprintf("探索异常: %v", r), nil)
		}
	}()

	m.setStatus(state.task.ID, entity.SubdomainStatusRunning, "")

	res, err := runner.Run(ctx, func(key, status string, candidates int, ms int64, errMsg string) {
		m.updateProgress(state.task.ID, key, status, candidates, ms, errMsg)
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			m.finish(state, entity.SubdomainStatusCanceled, "任务已取消", nil)
			return
		}
		if ctx.Err() == context.DeadlineExceeded {
			m.finish(state, entity.SubdomainStatusError, "任务超过时间预算", res)
			return
		}
		m.finish(state, entity.SubdomainStatusError, err.Error(), res)
		return
	}
	m.finish(state, entity.SubdomainStatusDone, "", res)
}

// finish 写入最终状态与结果，并执行落库回调。
func (m *Manager) finish(state *taskState, status, errMsg string, res *RunResult) {
	m.mu.Lock()
	task := state.task
	task.Status = status
	task.Error = errMsg
	task.FinishedAt = time.Now().Unix()
	if task.FinishedAt > task.CreatedAt {
		task.DurationMs = (task.FinishedAt - task.CreatedAt) * 1000
	}
	if res != nil {
		task.Hosts = res.Hosts
		task.WildcardIPs = res.WildcardIPs
		task.Notes = res.Notes
		task.Counts = entity.SubdomainTaskCounts{
			Candidates: res.Candidates,
			Resolved:   res.Resolved,
			Alive:      res.Alive,
			Dead:       res.Dead,
			Wildcard:   res.Wildcard,
			Unique:     len(res.Hosts),
			Ignored:    res.Ignored,
			Takeover:   res.Takeover,
		}
		for _, p := range task.Progress {
			if p.Status == entity.SubdomainStatusRunning || p.Status == "pending" {
				p.Status = "done"
			}
		}
	}
	if m.running > 0 {
		m.running--
	}
	persist := m.persist
	m.mu.Unlock()

	if state.cancel != nil {
		state.cancel()
	}
	if persist != nil {
		persist(cloneTask(task, true))
	}
}

// setStatus 更新任务状态（pending → running）。
func (m *Manager) setStatus(id, status, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.tasks[id]
	if !ok {
		return
	}
	state.task.Status = status
	state.task.Error = errMsg
}

// progress 回调更新单个源；用 copy-on-write 避免状态接口读到半更新结构。
func (m *Manager) updateProgress(id, key, status string, candidates int, ms int64, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.tasks[id]
	if !ok {
		return
	}
	next := make([]*entity.SubdomainSourceProgress, 0, len(state.task.Progress))
	found := false
	for _, p := range state.task.Progress {
		cp := *p
		if cp.Key == key {
			cp.Status = status
			cp.Candidates = candidates
			cp.Ms = ms
			cp.Error = errMsg
			found = true
		}
		next = append(next, &cp)
	}
	if !found {
		next = append(next, &entity.SubdomainSourceProgress{
			Key: key, Status: status, Candidates: candidates, Ms: ms, Error: errMsg,
		})
	}
	state.task.Progress = next
}

// Get 返回任务快照；withHosts 为 false 时不带结果（轮询进度用）。
// 内存任务不存在时由 handler 回落到数据库。
func (m *Manager) Get(id string, withHosts bool) (*entity.SubdomainTask, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked()
	state, ok := m.tasks[id]
	if !ok {
		return nil, false
	}
	return cloneTask(state.task, withHosts), true
}

// Forget 移除一个已结束的内存任务（历史记录删除时调用）。
func (m *Manager) Forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.tasks[id]
	if !ok {
		return
	}
	if state.task.Status == entity.SubdomainStatusPending || state.task.Status == entity.SubdomainStatusRunning {
		return
	}
	delete(m.tasks, id)
}

// Cancel 取消任务；已完成/不存在的任务返回错误。
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.tasks[id]
	if !ok {
		return fmt.Errorf("任务不存在或已过期")
	}
	switch state.task.Status {
	case entity.SubdomainStatusPending, entity.SubdomainStatusRunning:
	default:
		return fmt.Errorf("任务已结束，无法取消")
	}
	if state.cancel != nil {
		state.cancel()
	}
	state.task.Status = entity.SubdomainStatusCanceled
	state.task.Error = "任务已取消"
	return nil
}

// cleanupLocked 清理已完成超过 1 小时的任务，防止内存无限增长。
func (m *Manager) cleanupLocked() {
	cutoff := time.Now().Add(-finishedTaskKeep).Unix()
	for id, state := range m.tasks {
		if state.task.Status == entity.SubdomainStatusDone ||
			state.task.Status == entity.SubdomainStatusError ||
			state.task.Status == entity.SubdomainStatusCanceled {
			if state.task.FinishedAt > 0 && state.task.FinishedAt < cutoff {
				delete(m.tasks, id)
			}
		}
	}
}

func cloneTask(t *entity.SubdomainTask, withHosts bool) *entity.SubdomainTask {
	if t == nil {
		return nil
	}
	cp := *t
	cp.Sources = append([]string(nil), t.Sources...)
	cp.Progress = append([]*entity.SubdomainSourceProgress(nil), t.Progress...)
	cp.Notes = append([]string(nil), t.Notes...)
	cp.WildcardIPs = append([]string(nil), t.WildcardIPs...)
	if withHosts {
		cp.Hosts = t.Hosts
	} else {
		cp.Hosts = nil
	}
	return &cp
}

func progressFor(keys []string) []*entity.SubdomainSourceProgress {
	out := make([]*entity.SubdomainSourceProgress, 0, len(keys))
	for _, key := range keys {
		out = append(out, &entity.SubdomainSourceProgress{Key: key, Status: "pending"})
	}
	return out
}

// modeOfSources 根据源集合推断模式，仅供历史列表展示。
func modeOfSources(keys []string) string {
	if len(keys) == 0 {
		return "quick"
	}
	active := false
	passive := false
	for _, k := range keys {
		if k == "dict" || k == "crawl" {
			active = true
		} else {
			passive = true
		}
	}
	switch {
	case active && passive:
		return "standard"
	case active:
		return "active"
	default:
		return "passive"
	}
}
