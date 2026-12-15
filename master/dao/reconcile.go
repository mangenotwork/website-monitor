package dao

import (
	"fmt"
	"sync"
	"time"

	"github.com/mangenotwork/common/log"
	"website-monitor/master/constname"
)

// 探针配置对账状态。
const (
	ProbeSyncSynced  = "synced"  // 配置一致
	ProbeSyncDrift   = "drift"   // 站点缺失/多出/版本不一致
	ProbeSyncError   = "error"   // 探针自己拉取失败
	ProbeSyncUnknown = "unknown" // 还没收到过对账上报
)

// ProbeReconcileReport 探针主动上报的配置对账结果。
//
// 探针在每次全量对账（启动、收到通知、每 5 分钟定时）后上报：
//   - 当前内存里有哪些站点（HostIDs / Versions）；
//   - 本次对账新增/更新/删除/未变数量；
//   - 拉取失败时带 Error。
type ProbeReconcileReport struct {
	Probe       string            `json:"probe"`
	Version     string            `json:"version"` // 探针版本
	HostIDs     []string          `json:"hostIDs"`
	Versions    map[string]string `json:"versions"` // hostID -> 配置版本
	Count       int               `json:"count"`
	At          int64             `json:"at"`
	IntervalSec int64             `json:"intervalSec"` // 探针定时对账周期
	Added       int               `json:"added"`
	Updated     int               `json:"updated"`
	Removed     int               `json:"removed"`
	Unchanged   int               `json:"unchanged"`
	DurationMs  int64             `json:"durationMs"`
	Error       string            `json:"error,omitempty"`
}

// ProbeSyncStatus master 侧计算出的单个探针对账结论（内存，不落库）。
type ProbeSyncStatus struct {
	Probe           string   `json:"probe"`
	Status          string   `json:"status"` // synced/drift/error/unknown
	ProbeVersion    string   `json:"probeVersion"`
	Expected        int      `json:"expected"`
	Reported        int      `json:"reported"`
	Missing         []string `json:"missing,omitempty"`         // master 有、探针没有
	Extra           []string `json:"extra,omitempty"`           // 探针有、master 已删除
	VersionMismatch []string `json:"versionMismatch,omitempty"` // 两边都有但配置版本不同
	LastReportAt    int64    `json:"lastReportAt"`
	LastNotifyAt    int64    `json:"lastNotifyAt"`
	IntervalSec     int64    `json:"intervalSec"`
	Stale           bool     `json:"stale"` // 上报间隔超过 2 个周期，可能探针卡住/HTTP 不通
	Added           int      `json:"added"`
	Updated         int      `json:"updated"`
	Removed         int      `json:"removed"`
	Unchanged       int      `json:"unchanged"`
	DurationMs      int64    `json:"durationMs"`
	Error           string   `json:"error,omitempty"`
}

var (
	probeReportStore sync.Map // key: probe name -> *ProbeReconcileReport
	probeStatusStore sync.Map // key: probe name -> *ProbeSyncStatus
)

// SaveProbeReconcileReport 保存探针最近一次对账上报。
func SaveProbeReconcileReport(report *ProbeReconcileReport) {
	if report == nil || report.Probe == "" {
		return
	}
	cp := *report
	cp.HostIDs = append([]string(nil), report.HostIDs...)
	cp.Versions = make(map[string]string, len(report.Versions))
	for k, v := range report.Versions {
		cp.Versions[k] = v
	}
	if cp.At <= 0 {
		cp.At = time.Now().Unix()
	}
	probeReportStore.Store(report.Probe, &cp)
}

// GetProbeReconcileReport 读取单个探针最近一次对账上报。
func GetProbeReconcileReport(probe string) (*ProbeReconcileReport, bool) {
	v, ok := probeReportStore.Load(probe)
	if !ok {
		return nil, false
	}
	report, ok := v.(*ProbeReconcileReport)
	if !ok {
		return nil, false
	}
	cp := *report
	cp.HostIDs = append([]string(nil), report.HostIDs...)
	cp.Versions = make(map[string]string, len(report.Versions))
	for k, v := range report.Versions {
		cp.Versions[k] = v
	}
	return &cp, true
}

// ListProbeReconcileReports 返回全部探针的对账上报快照。
func ListProbeReconcileReports() map[string]*ProbeReconcileReport {
	out := make(map[string]*ProbeReconcileReport)
	probeReportStore.Range(func(k, _ any) bool {
		if name, ok := k.(string); ok {
			if report, ok := GetProbeReconcileReport(name); ok {
				out[name] = report
			}
		}
		return true
	})
	return out
}

// ExpectedProbeConfigVersions 重新计算 master 侧期望的配置版本。
// 与 /data/all/website 下发的版本使用同一个 dao.WebsiteConfigVersion，避免口径漂移。
func ExpectedProbeConfigVersions() (map[string]string, error) {
	obj := NewWebsite()

	websites, _, err := obj.SelectList()
	if err != nil {
		return nil, err
	}

	rules, err := obj.GetAllAlarmRules()
	if err != nil {
		log.Error("对账读取站点报警规则失败: ", err)
		rules = nil
	}

	points, err := GetAllWebsitePoints()
	if err != nil {
		log.Error("对账读取站点监测点失败: ", err)
		points = nil
	}

	out := make(map[string]string, len(websites))
	for _, site := range websites {
		out[site.HostID] = WebsiteConfigVersion(site, rules[site.HostID], points[site.HostID])
	}
	return out, nil
}

// EvaluateProbeSync 用探针上报与当前期望配置计算一致性结论。
func EvaluateProbeSync(report *ProbeReconcileReport, expected map[string]string, now int64) *ProbeSyncStatus {
	st := &ProbeSyncStatus{
		Status:       ProbeSyncSynced,
		Expected:     len(expected),
		LastReportAt: 0,
	}
	if report != nil {
		st.Probe = report.Probe
		st.ProbeVersion = report.Version
		st.Reported = len(report.Versions)
		st.LastReportAt = report.At
		st.IntervalSec = report.IntervalSec
		st.Added, st.Updated, st.Removed, st.Unchanged = report.Added, report.Updated, report.Removed, report.Unchanged
		st.DurationMs = report.DurationMs
		st.Error = report.Error
	}

	if report == nil || report.At <= 0 {
		st.Status = ProbeSyncUnknown
		return st
	}

	reported := report.Versions
	if reported == nil {
		reported = map[string]string{}
	}

	for hostID, version := range expected {
		got, ok := reported[hostID]
		if !ok || got == "" {
			st.Missing = append(st.Missing, hostID)
			continue
		}
		if got != version {
			st.VersionMismatch = append(st.VersionMismatch, hostID)
		}
	}
	for hostID := range reported {
		if _, ok := expected[hostID]; !ok {
			st.Extra = append(st.Extra, hostID)
		}
	}

	switch {
	case st.Error != "":
		st.Status = ProbeSyncError
	case len(st.Missing) > 0 || len(st.Extra) > 0 || len(st.VersionMismatch) > 0:
		st.Status = ProbeSyncDrift
	default:
		// 上报里没有 Error 且没有差异，视为一致；即使探针上报的计数与期望不同，
		// 也以 hostID/version 明细为准。
		st.Status = ProbeSyncSynced
	}

	if st.IntervalSec > 0 && report.At > 0 && now-report.At > 2*st.IntervalSec+120 {
		st.Stale = true
	}
	return st
}

// SaveProbeSyncStatus 保存单个探针的对账结论。
func SaveProbeSyncStatus(st *ProbeSyncStatus) {
	if st == nil || st.Probe == "" {
		return
	}
	cp := *st
	cp.Missing = append([]string(nil), st.Missing...)
	cp.Extra = append([]string(nil), st.Extra...)
	cp.VersionMismatch = append([]string(nil), st.VersionMismatch...)
	probeStatusStore.Store(st.Probe, &cp)
}

// GetProbeSyncStatus 读取单个探针的对账结论。
func GetProbeSyncStatus(probe string) (*ProbeSyncStatus, bool) {
	v, ok := probeStatusStore.Load(probe)
	if !ok {
		return nil, false
	}
	st, ok := v.(*ProbeSyncStatus)
	if !ok {
		return nil, false
	}
	cp := *st
	cp.Missing = append([]string(nil), st.Missing...)
	cp.Extra = append([]string(nil), st.Extra...)
	cp.VersionMismatch = append([]string(nil), st.VersionMismatch...)
	return &cp, true
}

// GetProbeSyncStatuses 返回全部探针的对账结论快照。
func GetProbeSyncStatuses() map[string]*ProbeSyncStatus {
	out := make(map[string]*ProbeSyncStatus)
	probeStatusStore.Range(func(k, _ any) bool {
		if name, ok := k.(string); ok {
			if st, ok := GetProbeSyncStatus(name); ok {
				out[name] = st
			}
		}
		return true
	})
	return out
}

// RefreshProbeSyncStatuses 用当前 master 配置重新评估所有探针上报，并写回状态。
// 站点/监测点/全局关键词刚改过、探针还没上报时，UI 也能看到最新的待同步结论。
func RefreshProbeSyncStatuses(now int64) (map[string]*ProbeSyncStatus, error) {
	expected, err := ExpectedProbeConfigVersions()
	if err != nil {
		return nil, err
	}

	old := GetProbeSyncStatuses()
	out := make(map[string]*ProbeSyncStatus)
	for name, report := range ListProbeReconcileReports() {
		st := EvaluateProbeSync(report, expected, now)
		if prev := old[name]; prev != nil {
			st.LastNotifyAt = prev.LastNotifyAt
		}
		SaveProbeSyncStatus(st)
		out[name] = st
	}
	return out, nil
}

// MarkProbeSyncNotified 记录最近一次向探针下发全量对账通知的时间。
func MarkProbeSyncNotified(probe string, at int64) {
	if probe == "" {
		return
	}
	st, ok := GetProbeSyncStatus(probe)
	if !ok {
		st = &ProbeSyncStatus{Probe: probe, Status: ProbeSyncUnknown}
	}
	st.LastNotifyAt = at
	SaveProbeSyncStatus(st)
}

// NotifyProbeWebsiteAll 向指定探针下发全量配置重载通知。
// label 复用 monitor 已支持的 websiteAll，探针收到后会执行一次全量对账。
func NotifyProbeWebsiteAll(probe string) error {
	if Servers == nil {
		return fmt.Errorf("UDP 服务未启动")
	}
	if probe == "" {
		return fmt.Errorf("探针名称不能为空")
	}
	_, err := Servers.Notice(probe, constname.NoticeUpdateWebsiteAllLabel, []byte("reconcile"),
		Servers.SetNoticeRetry(2, 3000))
	return err
}

// NotifyAllProbesWebsiteAll 向所有在线探针下发全量配置重载通知。
func NotifyAllProbesWebsiteAll() error {
	if Servers == nil {
		return fmt.Errorf("UDP 服务未启动")
	}
	Servers.NoticeAll(constname.NoticeUpdateWebsiteAllLabel, []byte("reconcile"),
		Servers.SetNoticeRetry(2, 3000))
	return nil
}
