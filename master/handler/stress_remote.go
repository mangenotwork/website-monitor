package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/runtask"
	"website-monitor/monitor/stressmodel"
)

// stressRemote 一次“多探针压测”的父任务：按节点数分摊并发，各节点同时压测，最后汇总指标。
type stressRemote struct {
	ID          string
	Config      *stressmodel.Config
	Nodes       []string
	Tasks       []string // 与 Nodes 对齐
	Created     int64
	Expire      int64
	PersistedID string // 汇总报告落库后的 ID（= 父任务 ID）
	persisted   bool
}

var (
	stressRemoteMu sync.Mutex
	stressRemotes  = map[string]*stressRemote{}
)

// stressRemoteTasks 探针侧压测任务的注册表（配置与回传结果）。
var stressRemoteTasks = runtask.NewManager()

func normalizeRunMonitors(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, m := range list {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// splitStressConfig 把并发/QPS/请求数上限按节点数分摊，其余参数保持一致。
// 这是内置调度规则：节点越多，单节点压力越小，总压力仍接近用户填的值。
func splitStressConfig(cfg *stressmodel.Config, nodes int) *stressmodel.Config {
	out := *cfg
	if nodes < 1 {
		nodes = 1
	}
	if out.Concurrency > 0 {
		per := out.Concurrency / nodes
		if per < 1 {
			per = 1
		}
		out.Concurrency = per
	}
	if out.QPS > 0 {
		per := out.QPS / nodes
		if per < 1 {
			per = 1
		}
		out.QPS = per
	}
	if out.MaxRequests > 0 {
		per := out.MaxRequests / int64(nodes)
		if per < 1 {
			per = 1
		}
		out.MaxRequests = per
	}
	return &out
}

func saveStressRemote(g *stressRemote) {
	stressRemoteMu.Lock()
	stressRemotes[g.ID] = g
	stressRemoteMu.Unlock()
}

func getStressRemote(id string) (*stressRemote, bool) {
	stressRemoteMu.Lock()
	defer stressRemoteMu.Unlock()
	g, ok := stressRemotes[id]
	if !ok {
		return nil, false
	}
	cp := *g
	cp.Nodes = append([]string(nil), g.Nodes...)
	cp.Tasks = append([]string(nil), g.Tasks...)
	return &cp, true
}

func markStressRemotePersisted(id string) bool {
	stressRemoteMu.Lock()
	defer stressRemoteMu.Unlock()
	g, ok := stressRemotes[id]
	if !ok || g.persisted {
		return false
	}
	g.persisted = true
	return true
}

// startStressRemote 为每个探针创建子任务并下发；返回与本地任务一致的进度结构。
func startStressRemote(cfg *stressmodel.Config, monitors []string) (*stressmodel.Progress, error) {
	if dao.Servers == nil {
		return nil, fmt.Errorf("探针通道未初始化")
	}
	for _, m := range monitors {
		if !requesterMonitorOnline(m) {
			return nil, fmt.Errorf("探针 %s 不在线", m)
		}
	}

	now := time.Now()
	group := &stressRemote{
		ID:      runtask.NewID(runtask.KindStress),
		Config:  cfg,
		Created: now.UnixMilli(),
	}
	ttl := time.Duration(cfg.DurationSec)*time.Second + 3*time.Minute
	if cfg.DurationSec <= 0 {
		ttl = 5 * time.Minute
	}

	for _, node := range monitors {
		sub := splitStressConfig(cfg, len(monitors))
		sub.URL = cfg.URL
		task := stressRemoteTasks.Create(runtask.KindStress, node, sub, ttl)
		group.Nodes = append(group.Nodes, node)
		group.Tasks = append(group.Tasks, task.ID)

		if _, err := dao.Servers.Notice(node, constname.NoticeStressLabel, []byte(task.ID),
			dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
			stressRemoteTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		}
	}
	group.Expire = now.Add(ttl).UnixMilli()
	saveStressRemote(group)

	return &stressmodel.Progress{
		JobID:   group.ID,
		Status:  stressmodel.StressStatusRunning,
		Config:  cfg,
		StartAt: group.Created,
		Done:    false,
		Metrics: &stressmodel.Metrics{},
		Nodes:   group.Nodes,
	}, nil
}

// stopStressRemote 父任务存在时标记停止：把仍在 pending 的子任务置为失败（节点一般会跑完本轮）。
func stopStressRemote(id string) bool {
	g, ok := getStressRemote(id)
	if !ok {
		return false
	}
	for _, taskID := range g.Tasks {
		stressRemoteTasks.Fail(taskID, "已手动停止")
	}
	return true
}

// stressRemoteStatus 汇总各节点进度；全部结束后落库一次并返回最终报告。
func stressRemoteStatus(id string) (*stressmodel.Progress, bool) {
	g, ok := getStressRemote(id)
	if !ok {
		return nil, false
	}

	merged := &stressmodel.Metrics{
		StatusCodes: map[int]int64{},
		ErrorTypes:  map[string]int64{},
		ErrorLogs:   []*stressmodel.ErrorSample{},
		Timeline:    []*stressmodel.Window{},
	}

	pending, done, failed := 0, 0, 0
	lastEnd := int64(0)
	nodeTotals := map[string]int64{}

	for _, taskID := range g.Tasks {
		task, ok := stressRemoteTasks.Get(taskID)
		if !ok {
			failed++
			continue
		}
		switch task.Status {
		case runtask.StatusPending:
			pending++
		case runtask.StatusDone:
			var run stressmodel.Run
			if err := json.Unmarshal(task.Result, &run); err != nil || run.Metrics == nil {
				failed++
				continue
			}
			done++
			nodeTotals[task.Monitor] = run.Metrics.Total
			mergeStressMetrics(merged, run.Metrics)
			if run.EndAt > lastEnd {
				lastEnd = run.EndAt
			}
		default:
			failed++
		}
	}

	progress := &stressmodel.Progress{
		JobID:     g.ID,
		Config:    g.Config,
		StartAt:   g.Created,
		Metrics:   merged,
		Nodes:     g.Nodes,
		Done:      pending == 0,
		RemainMs:  0,
		EndAt:     lastEnd,
		ElapsedMs: time.Since(time.UnixMilli(g.Created)).Milliseconds(),
	}
	switch {
	case pending > 0:
		progress.Status = stressmodel.StressStatusRunning
	case done == 0:
		progress.Status = stressmodel.StressStatusError
	default:
		progress.Status = stressmodel.StressStatusFinished
	}

	// 全部结束后落库一次，历史报告里能看到汇总结果
	if progress.Done && progress.Status == stressmodel.StressStatusFinished && markStressRemotePersisted(g.ID) {
		run := &stressmodel.Run{
			ID:         g.ID,
			Config:     g.Config,
			Status:     stressmodel.StressStatusFinished,
			StartAt:    g.Created,
			EndAt:      lastEnd,
			DurationMs: progress.ElapsedMs,
			Metrics:    merged,
			Nodes:      g.Nodes,
		}
		if err := dao.NewStressTest().RunAdd(run); err != nil {
			log.Error("保存多探针压测汇总报告失败: ", err)
		}
	}

	return progress, true
}

// mergeStressMetrics 合并单个节点的指标到汇总指标。
// 计数类直接累加；分位值跨节点无法精确合并，取各节点最大值作为保守上界。
func mergeStressMetrics(dst, src *stressmodel.Metrics) {
	if dst == nil || src == nil {
		return
	}
	if dst.Total == 0 {
		dst.Latency = src.Latency
	} else {
		if src.Latency.MinMs < dst.Latency.MinMs || dst.Latency.MinMs == 0 {
			dst.Latency.MinMs = src.Latency.MinMs
		}
		if src.Latency.MaxMs > dst.Latency.MaxMs {
			dst.Latency.MaxMs = src.Latency.MaxMs
		}
		if src.Latency.P50Ms > dst.Latency.P50Ms {
			dst.Latency.P50Ms = src.Latency.P50Ms
		}
		if src.Latency.P90Ms > dst.Latency.P90Ms {
			dst.Latency.P90Ms = src.Latency.P90Ms
		}
		if src.Latency.P95Ms > dst.Latency.P95Ms {
			dst.Latency.P95Ms = src.Latency.P95Ms
		}
		if src.Latency.P99Ms > dst.Latency.P99Ms {
			dst.Latency.P99Ms = src.Latency.P99Ms
		}
	}

	weighted := dst.Latency.AvgMs*float64(dst.Total) + src.Latency.AvgMs*float64(src.Total)
	dst.Total += src.Total
	dst.Success += src.Success
	dst.Failed += src.Failed
	dst.Errors += src.Errors
	dst.Bytes += src.Bytes
	dst.RPS += src.RPS
	if dst.Total > 0 {
		dst.Latency.AvgMs = weighted / float64(dst.Total)
	}

	for code, n := range src.StatusCodes {
		dst.StatusCodes[code] += n
	}
	for t, n := range src.ErrorTypes {
		dst.ErrorTypes[t] += n
	}
	for _, e := range src.ErrorLogs {
		if e == nil || len(dst.ErrorLogs) >= 50 {
			continue
		}
		cp := *e
		dst.ErrorLogs = append(dst.ErrorLogs, &cp)
	}
	mergeStressTimeline(dst, src)
}

func mergeStressTimeline(dst, src *stressmodel.Metrics) {
	if len(src.Timeline) == 0 {
		return
	}
	bySecond := make(map[int]*stressmodel.Window, len(dst.Timeline))
	for _, w := range dst.Timeline {
		bySecond[w.Second] = w
	}
	for _, w := range src.Timeline {
		if w == nil {
			continue
		}
		if exist, ok := bySecond[w.Second]; ok {
			total := exist.Total + w.Total
			if total > 0 {
				exist.AvgMs = (exist.AvgMs*float64(exist.Total) + w.AvgMs*float64(w.Total)) / float64(total)
			}
			exist.Total = total
			exist.OK += w.OK
			exist.Failed += w.Failed
			exist.Errors += w.Errors
			if w.MaxMs > exist.MaxMs {
				exist.MaxMs = w.MaxMs
			}
			exist.RPS += w.RPS
			continue
		}
		cp := *w
		dst.Timeline = append(dst.Timeline, &cp)
		bySecond[cp.Second] = dst.Timeline[len(dst.Timeline)-1]
	}
	sort.Slice(dst.Timeline, func(i, j int) bool { return dst.Timeline[i].Second < dst.Timeline[j].Second })
}

// StressRemoteTaskData 供探针拉取压测配置（/data 接口）。
func StressRemoteTaskData(c *ginHelper.GinCtx) {
	task, ok := stressRemoteTasks.Get(c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if task.Status != runtask.StatusPending {
		c.APIOutPutError(nil, "任务已结束")
		return
	}
	c.APIOutPut(json.RawMessage(task.Config), "")
}

// StressRemoteTaskResult 探针回传压测结果（/data 接口）。
func StressRemoteTaskResult(c *ginHelper.GinCtx) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)

	payload := &struct {
		TaskID  string          `json:"taskId"`
		Monitor string          `json:"monitor"`
		Result  json.RawMessage `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.TaskID == "" || len(payload.Result) == 0 {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}
	if _, ok := stressRemoteTasks.Get(payload.TaskID); !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if _, err := stressRemoteTasks.Complete(payload.TaskID, payload.Monitor, payload.Result); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "success")
}
