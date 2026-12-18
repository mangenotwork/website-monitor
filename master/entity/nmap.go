package entity

import "website-monitor/monitor/nmapscan"

// Nmap 深度扫描模型别名：引擎在 monitor/nmapscan，master 只做任务与展示。
type (
	NmapConfig = nmapscan.Config
	NmapResult = nmapscan.Result
	NmapHost   = nmapscan.HostItem
	NmapPort   = nmapscan.PortItem
	NmapScript = nmapscan.ScriptItem
)

// 扫描档位 / 技术。
const (
	NmapProfileService = nmapscan.ProfileService
	NmapProfileOS      = nmapscan.ProfileOS
	NmapProfileScript  = nmapscan.ProfileScript
	NmapProfileFull    = nmapscan.ProfileFull

	NmapTechniqueConnect = nmapscan.TechniqueConnect
	NmapTechniqueSYN     = nmapscan.TechniqueSYN
)

// Nmap 任务状态。
const (
	NmapStatusPending  = "pending"
	NmapStatusDone     = "done"
	NmapStatusError    = "error"
	NmapStatusCanceled = "canceled"
)

// NmapRun 一次深度扫描的报告（落库）。
type NmapRun struct {
	ID         string      `json:"id"`
	Status     string      `json:"status"`
	Targets    []string    `json:"targets"`
	Monitor    string      `json:"monitor,omitempty"`  // 单节点；本机为空
	Monitors   []string    `json:"monitors,omitempty"` // 多探针
	Nodes      []string    `json:"nodes,omitempty"`    // 结果来源节点（含 master）
	Config     *NmapConfig `json:"config"`
	Result     *NmapResult `json:"result"`
	Error      string      `json:"error,omitempty"`
	Created    int64       `json:"created"`
	FinishedAt int64       `json:"finishedAt,omitempty"`
	DurationMs int64       `json:"durationMs,omitempty"`
}

// NmapRunSummary 历史列表摘要。
type NmapRunSummary struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	Targets  []string `json:"targets"`
	Profile  string   `json:"profile"`
	Monitor  string   `json:"monitor,omitempty"`
	Hosts    int      `json:"hosts"`
	Ports    int      `json:"ports"`
	Open     int      `json:"open"`
	Created  int64    `json:"created"`
	Duration int64    `json:"durationMs"`
	Error    string   `json:"error,omitempty"`
}
