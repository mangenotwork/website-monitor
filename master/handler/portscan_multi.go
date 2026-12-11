package handler

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/porttask"
	"website-monitor/monitor/portscan"
)

// multiScanGroup 一次“多探针并发端口扫描”的父任务：
// 端口切片后分别创建子任务，状态接口按子任务汇总结果。
type multiScanGroup struct {
	ID       string
	Host     string
	Protocol string
	Monitors []string
	TaskIDs  []string // 与 Monitors 下标对齐
	Created  int64    // 毫秒
	ExpireAt int64
	Note     string
}

var (
	multiScanMu     sync.Mutex
	multiScanGroups = map[string]*multiScanGroup{}
)

const multiGroupKeepAfterExpire = 24 * time.Hour

func saveMultiScanGroup(g *multiScanGroup) {
	now := time.Now()
	multiScanMu.Lock()
	defer multiScanMu.Unlock()
	cleanupMultiGroupsLocked(now)
	multiScanGroups[g.ID] = g
}

func getMultiScanGroup(id string) (*multiScanGroup, bool) {
	now := time.Now()
	multiScanMu.Lock()
	defer multiScanMu.Unlock()
	cleanupMultiGroupsLocked(now)
	g, ok := multiScanGroups[id]
	if !ok {
		return nil, false
	}
	if now.UnixMilli() > g.ExpireAt+multiGroupKeepAfterExpire.Milliseconds() {
		delete(multiScanGroups, id)
		return nil, false
	}
	cp := *g
	cp.Monitors = append([]string(nil), g.Monitors...)
	cp.TaskIDs = append([]string(nil), g.TaskIDs...)
	return &cp, true
}

func cleanupMultiGroupsLocked(now time.Time) {
	for id, g := range multiScanGroups {
		if now.UnixMilli() > g.ExpireAt+multiGroupKeepAfterExpire.Milliseconds() {
			delete(multiScanGroups, id)
		}
	}
}

// splitPorts 按节点数轮转切片，尽量让每个节点端口数均衡。
func splitPorts(ports []int, nodes int) [][]int {
	if nodes <= 0 {
		return nil
	}
	out := make([][]int, nodes)
	for i, p := range ports {
		out[i%nodes] = append(out[i%nodes], p)
	}
	return out
}

// mergePortResults 把子任务的端口结果合并进汇总结果，并标注来源节点。
func mergePortResults(dst, src *portscan.Result, node string) {
	if dst == nil || src == nil {
		return
	}
	if dst.Host == "" {
		dst.Host = src.Host
	}
	if dst.Protocol == "" {
		dst.Protocol = src.Protocol
	}
	for _, p := range src.Ports {
		if p == nil {
			continue
		}
		cp := *p
		cp.Node = node
		dst.Ports = append(dst.Ports, &cp)
		switch p.State {
		case portscan.StateOpen:
			dst.Open++
		case portscan.StateClosed:
			dst.Closed++
		case portscan.StateFiltered, portscan.StateOpenFiltered:
			dst.Filtered++
		default:
			dst.ErrorCount++
		}
	}
	dst.Probes += src.Probes
}

// startMultiPortScan 把端口按选中的在线探针切片，分别下发子任务并登记父任务。
func startMultiPortScan(param *PortScanParam, cfg *portscan.Config) (map[string]any, error) {
	if len(param.Monitors) < 2 {
		return nil, fmt.Errorf("多探针并发至少需要 2 个探针")
	}
	if dao.Servers == nil {
		return nil, fmt.Errorf("探针通道未初始化")
	}
	for _, m := range param.Monitors {
		if !requesterMonitorOnline(m) {
			return nil, fmt.Errorf("探针 %s 不在线", m)
		}
	}

	subsets := splitPorts(cfg.Ports, len(param.Monitors))
	type nodePlan struct {
		monitor string
		ports   []int
	}
	plans := make([]nodePlan, 0, len(param.Monitors))
	for i, m := range param.Monitors {
		if len(subsets[i]) == 0 {
			continue
		}
		plans = append(plans, nodePlan{monitor: m, ports: subsets[i]})
	}
	if len(plans) == 0 {
		return nil, fmt.Errorf("端口列表为空")
	}

	group := &multiScanGroup{
		ID:       porttask.NewID(),
		Host:     cfg.Host,
		Protocol: cfg.Protocol,
		Created:  time.Now().UnixMilli(),
	}
	var maxExpire int64
	maxEstimate := int64(0)
	for _, plan := range plans {
		subCfg := *cfg
		subCfg.Ports = plan.ports
		task := portScanTasks.Create(plan.monitor, &subCfg)
		group.Monitors = append(group.Monitors, plan.monitor)
		group.TaskIDs = append(group.TaskIDs, task.ID)
		if task.ExpireAt > maxExpire {
			maxExpire = task.ExpireAt
		}
		if est := portscan.EstimateWorstMs(&subCfg); est > maxEstimate {
			maxEstimate = est
		}

		if _, err := dao.Servers.Notice(plan.monitor, constname.NoticePortScanLabel, []byte(task.ID),
			dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
			portScanTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		}
	}
	group.ExpireAt = maxExpire
	group.Note = fmt.Sprintf("由 %d 个探针并发扫描后汇总；端口结果里的节点列标明来源探针。", len(group.Monitors))
	saveMultiScanGroup(group)

	warning := ""
	if maxEstimate > portScanWarnEstimateMs {
		warning = fmt.Sprintf("已分发到 %d 个探针并发扫描，单节点预计最坏耗时约 %d 秒；可提高并发或缩短超时", len(group.Monitors), maxEstimate/1000)
	}

	return map[string]any{
		"taskId":   group.ID,
		"mode":     "multi",
		"monitors": group.Monitors,
		"status":   porttask.StatusPending,
		"warning":  warning,
	}, nil
}

type multiScanNodeStatus struct {
	Monitor    string `json:"monitor"`
	Status     string `json:"status"`
	Error      string `json:"error"`
	ResolvedIP string `json:"resolvedIp"`
	Open       int    `json:"open"`
	Closed     int    `json:"closed"`
	Filtered   int    `json:"filtered"`
	ErrorCount int    `json:"errorCount"`
	Probes     int    `json:"probes"`
	DurationMs int64  `json:"durationMs"`
}

// buildMultiScanStatus 汇总所有子任务：合并端口、统计节点状态。
func buildMultiScanStatus(g *multiScanGroup) map[string]any {
	merged := &portscan.Result{
		Host: g.Host, Protocol: g.Protocol,
		Ports: make([]*portscan.PortResult, 0),
		Note:  g.Note,
	}
	nodes := make([]*multiScanNodeStatus, 0, len(g.TaskIDs))
	pending, failed, success := 0, 0, 0
	var lastDuration int64
	resolvedIPs := map[string]bool{}

	for i, monitor := range g.Monitors {
		taskID := ""
		if i < len(g.TaskIDs) {
			taskID = g.TaskIDs[i]
		}
		ns := &multiScanNodeStatus{Monitor: monitor}
		task, ok := portScanTasks.Get(taskID)
		if !ok {
			ns.Status = porttask.StatusError
			ns.Error = "任务不存在或已过期"
			failed++
			nodes = append(nodes, ns)
			continue
		}
		ns.Status = task.Status
		ns.Error = task.Error
		if task.Status == porttask.StatusPending {
			pending++
		} else if task.Status == porttask.StatusDone && task.Result != nil && task.Result.Error == "" {
			success++
			ns.ResolvedIP = task.Result.ResolvedIP
			if task.Result.ResolvedIP != "" {
				resolvedIPs[task.Result.ResolvedIP] = true
			}
			ns.Open = task.Result.Open
			ns.Closed = task.Result.Closed
			ns.Filtered = task.Result.Filtered
			ns.ErrorCount = task.Result.ErrorCount
			ns.Probes = task.Result.Probes
			ns.DurationMs = task.Result.DurationMs
			if task.Result.DurationMs > lastDuration {
				lastDuration = task.Result.DurationMs
			}
			mergePortResults(merged, task.Result, monitor)
		} else {
			if task.Result != nil && task.Result.Error != "" {
				ns.Status = porttask.StatusError
				ns.Error = task.Result.Error
			}
			failed++
		}
		nodes = append(nodes, ns)
	}

	if len(resolvedIPs) == 1 {
		for ip := range resolvedIPs {
			merged.ResolvedIP = ip
		}
	}

	sort.Slice(merged.Ports, func(i, j int) bool { return merged.Ports[i].Port < merged.Ports[j].Port })
	merged.StartedAt = g.Created
	merged.DurationMs = time.Since(time.UnixMilli(g.Created)).Milliseconds()
	if lastDuration > merged.DurationMs {
		merged.DurationMs = lastDuration
	}

	status := porttask.StatusDone
	errorMsg := ""
	if pending > 0 {
		status = porttask.StatusPending
	} else if failed == len(g.Monitors) {
		status = porttask.StatusError
		errorMsg = "所有探针扫描均失败"
	}
	if success == 0 {
		merged = nil
	}

	return map[string]any{
		"taskId":     g.ID,
		"mode":       "multi",
		"monitors":   g.Monitors,
		"status":     status,
		"error":      errorMsg,
		"doneNodes":  success + failed,
		"totalNodes": len(g.Monitors),
		"nodes":      nodes,
		"result":     merged,
	}
}
