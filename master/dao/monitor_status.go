package dao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

const (
	alertCooldownSeconds = int64(10 * 60) // 二级报警冷却：同一信号冷却期内不再重新开单
	certCooldownSeconds  = int64(12 * 60 * 60)
)

// processStartAt master 进程启动时间，用于重启后的启动宽限。
var processStartAt = time.Now().Unix()

// resolveN 把配置里的 0 值兜到默认值。
func resolveN(v, def int64) int {
	if v > 0 {
		return int(v)
	}
	return int(def)
}

// alarmParams 一次判定需要的降噪参数。
type alarmParams struct {
	FailN     int
	RecoverN  int
	WarmupSec int64
	FlapSec   int64
}

// loadAlarmParams 读取站点规则并补齐默认值。
func loadAlarmParams(hostID string) alarmParams {
	p := alarmParams{
		FailN:     int(constname.DefaultHealthFailN),
		RecoverN:  int(constname.DefaultRecoverN),
		WarmupSec: constname.DefaultWarmupSec,
		FlapSec:   constname.DefaultFlapWindowSec,
	}
	rule, err := NewWebsite().GetAlarmRule(hostID)
	if err != nil || rule == nil {
		return p
	}
	if rule.HealthFailN > 0 {
		p.FailN = int(rule.HealthFailN)
	}
	if rule.RecoverN > 0 {
		p.RecoverN = int(rule.RecoverN)
	}
	if rule.WarmupSec > 0 {
		p.WarmupSec = rule.WarmupSec
	} else if rule.WarmupSec < 0 {
		// 负值表示关闭启动宽限（内部/测试用；接口只接受 0 与正数）
		p.WarmupSec = 0
	}
	if rule.FlapWindowSec > 0 {
		p.FlapSec = rule.FlapWindowSec
	} else if rule.FlapWindowSec < 0 {
		p.FlapSec = 0
	}
	return p
}

// inWarmup 判断当前是否处于启动宽限：新建站点、探针首次上报、master 重启。
// 宽限期内只抑制通知，不抑制计数与日志。
func inWarmup(hostID string, st *MonitorStatus, p alarmParams, now int64) bool {
	if p.WarmupSec <= 0 {
		return false
	}
	if now-processStartAt < p.WarmupSec {
		return true
	}
	if st != nil && st.FirstCheck > 0 && now-st.FirstCheck < p.WarmupSec {
		return true
	}
	// 站点新建：Created 是创建时间
	if site, err := NewWebsite().Select(hostID); err == nil && site != nil && site.Created > 0 {
		if now-site.Created < p.WarmupSec {
			return true
		}
	}
	return false
}

// HealthDecision 一次 Health 上报的报警决策。
type HealthDecision struct {
	Alert       bool // 本次应写报警（已通过 N 次确认）
	Recover     bool // 本次应写恢复（已通过 M 次恢复确认）
	Quiet       bool // 抖动窗口内的重复异常：写记录但不发通知
	Repeat      int  // 抖动窗口内累计的重复异常次数
	Consecutive int  // 连续失败次数
	Warmed      bool // 是否因启动宽限被暂缓（仅用于日志/测试）
}

// 最近一次 Health 上报时间（进程内存，重启后清空）。
// UDP 在线表只能说明探针进程活着；探针没拉到站点配置时依然在线，却不会产生
// 任何监测数据。内置探针用它判断外部探针是否真的在工作，避免一直让出而站点
// 永远停在「等待探针」。
var lastHealthReport sync.Map // key: hostID|probe -> int64(unix)

// MonitorStatus 按「站点 + 探针」保存最近一次 Health 结果，用于当前状态和多探针聚合。
type MonitorStatus struct {
	HostID      string `json:"hostID"`
	Probe       string `json:"probe"`
	State       int    `json:"state"` // 1 正常 2 异常
	LastCheck   int64  `json:"lastCheck"`
	LastOK      int64  `json:"lastOK"`
	Consecutive int    `json:"consecutive"`
	AlertOpen   bool   `json:"alertOpen"`
	FirstAlert  int64  `json:"firstAlert"`
	LastAlert   int64  `json:"lastAlert"`
	LastError   string `json:"lastError"`

	// 降噪状态
	OKConsecutive int   `json:"okConsecutive"` // 连续正常次数（恢复确认用）
	FirstCheck    int64 `json:"firstCheck"`    // 该探针首次上报时间（启动宽限用）
	ClosedAt      int64 `json:"closedAt"`      // 最近一次恢复时间（抖动窗口用）
	Repeat        int   `json:"repeat"`        // 抖动窗口内重复开报次数
	LastNotify    int64 `json:"lastNotify"`    // 最近一次实际发通知时间

	// 证书状态：跟着 Health 样本一起更新，供站点列表/证书监测页直接读取，
	// 避免每次都去扫描日志。CertAt 是最近一次拿到证书样本的时间。
	CertDays       int64  `json:"certDays"`
	CertTLSVersion string `json:"certTLSVersion"`
	CertAt         int64  `json:"certAt"`
}

func statusKey(hostID, probe string) string {
	return hostID + "|" + probe
}

// TouchHealthReport 只记录探针上报时间，不参与状态判定。
// 用于「跳过 Health 状态机但仍要证明探针在工作」的日志（如正文关键词命中）。
func TouchHealthReport(mLog *entity.MonitorLog) {
	if mLog == nil {
		return
	}
	RecordHealthReport(mLog.HostId, probeName(mLog))
}

// RecordHealthReport 记录探针上报站点 Health 的时间。由 UDP 上报入口调用。
func RecordHealthReport(hostID, probe string) {
	if hostID == "" || probe == "" {
		return
	}
	lastHealthReport.Store(statusKey(hostID, probe), time.Now().Unix())
}

// LoadHealthReportsFromDB 启动时用状态表里的 LastCheck 恢复上报时间，
// 避免 master 重启后把“正在工作的外部探针”误判为从未上报，从而让内置探针重复接管。
func LoadHealthReportsFromDB() {
	statuses, err := GetMonitorStatuses()
	if err != nil {
		log.Error("恢复探针上报时间失败: ", err)
		return
	}

	restored := 0
	for _, st := range statuses {
		if st == nil || st.LastCheck <= 0 || st.Probe == "" {
			continue
		}
		lastHealthReport.Store(statusKey(st.HostID, st.Probe), st.LastCheck)
		restored++
	}
	if restored > 0 {
		log.Info("已恢复探针上报时间记录: ", restored)
	}
}

// LastHealthReport 返回探针最近一次上报该站点 Health 的时间；没有返回 0。
func LastHealthReport(hostID, probe string) int64 {
	if hostID == "" || probe == "" {
		return 0
	}
	if v, ok := lastHealthReport.Load(statusKey(hostID, probe)); ok {
		if at, ok := v.(int64); ok {
			return at
		}
	}
	return 0
}

func probeName(mLog *entity.MonitorLog) string {
	if mLog.MonitorName != "" {
		return strings.TrimSpace(mLog.MonitorName)
	}
	if mLog.MonitorIP != "" {
		return strings.TrimSpace(mLog.MonitorIP)
	}
	return "unknown"
}

// parseCertMetrics 从 Health 样本的 metrics 里解出证书信息；没有 TLS 信息返回 nil。
func parseCertMetrics(mLog *entity.MonitorLog) *entity.RequestMetrics {
	if mLog == nil || mLog.Metrics == "" {
		return nil
	}
	var metrics entity.RequestMetrics
	if err := json.Unmarshal([]byte(mLog.Metrics), &metrics); err != nil {
		return nil
	}
	if metrics.TLSVersion == "" {
		return nil
	}
	return &metrics
}

// applyCertMetrics 把证书样本写进探针状态，供站点列表与「证书监测」页直接读取。
func applyCertMetrics(st *MonitorStatus, metrics *entity.RequestMetrics, now int64) {
	if st == nil || metrics == nil || metrics.TLSVersion == "" {
		return
	}
	st.CertDays = int64(metrics.CertDays)
	st.CertTLSVersion = metrics.TLSVersion
	st.CertAt = now
}

// RecordCertStatus 只更新证书状态、不参与 Health 状态机。
// 正文关键词等跳过 UpdateHealthStatus 的 Health 样本仍携带证书指标，需要单独落库，
// 否则这类站点的证书状态会一直显示为未检测。
func RecordCertStatus(mLog *entity.MonitorLog) {
	if mLog == nil || mLog.UriType != constname.URIHealth {
		return
	}
	metrics := parseCertMetrics(mLog)
	if metrics == nil {
		return
	}

	probe := probeName(mLog)
	status := &MonitorStatus{HostID: mLog.HostId, Probe: probe}
	if err := DB.Get(WebsiteStatusTable, statusKey(mLog.HostId, probe), &status); err != nil && !errors.Is(err, ISNULL) {
		log.Error("读取站点状态失败: ", err)
	}

	applyCertMetrics(status, metrics, time.Now().Unix())
	if err := DB.Set(WebsiteStatusTable, statusKey(mLog.HostId, probe), status); err != nil {
		log.Error("保存证书状态失败: ", err)
	}
}

// UpdateHealthStatus 更新站点健康状态，并判断本次是否应生成报警/恢复。
// 连续 N 次失败才报警、连续 M 次正常才恢复；启动宽限与抖动窗口只抑制通知。
func UpdateHealthStatus(mLog *entity.MonitorLog) (status *MonitorStatus, decision HealthDecision) {
	if mLog == nil || mLog.UriType != constname.URIHealth {
		return nil, HealthDecision{}
	}

	probe := probeName(mLog)
	key := statusKey(mLog.HostId, probe)
	RecordHealthReport(mLog.HostId, probe)

	status = &MonitorStatus{HostID: mLog.HostId, Probe: probe}
	if err := DB.Get(WebsiteStatusTable, key, &status); err != nil && !errors.Is(err, ISNULL) {
		log.Error("读取站点状态失败: ", err)
	}

	now := time.Now().Unix()
	status.LastCheck = now
	if status.FirstCheck == 0 {
		status.FirstCheck = now
	}

	// 证书指标跟着 Health 样本更新；它不影响状态机，只是让列表/证书页有新鲜数据。
	applyCertMetrics(status, parseCertMetrics(mLog), now)

	params := loadAlarmParams(mLog.HostId)
	decision.Consecutive = status.Consecutive

	if mLog.LogType == constname.LogTypeAlert {
		status.State = 2
		status.Consecutive++
		// 失败会打断「连续正常」，恢复确认必须重新累计，避免 成功-失败-成功 凑成连续恢复
		status.OKConsecutive = 0
		status.LastError = mLog.Msg
		status.LastAlert = now
		decision.Consecutive = status.Consecutive

		// 已开报警：只更新状态，不重复发
		if !status.AlertOpen && status.Consecutive >= params.FailN {
			if inWarmup(mLog.HostId, status, params, now) {
				// 宽限期内：计数保留，先不开报警；宽限结束后若仍失败会在下一次上报补开
				decision.Warmed = true
			} else {
				status.AlertOpen = true
				status.FirstAlert = now
				decision.Alert = true

				// 抖动窗口：刚恢复不久又异常，只写记录不发通知
				if status.ClosedAt > 0 && now-status.ClosedAt <= params.FlapSec {
					status.Repeat++
					decision.Quiet = true
				} else {
					status.Repeat = 0
					status.LastNotify = now
				}
				decision.Repeat = status.Repeat
			}
		}
	} else if mLog.Msg == "passed" {
		status.State = 1
		status.LastOK = now
		status.Consecutive = 0
		status.OKConsecutive++
		decision.Consecutive = 0

		// 恢复需要连续 M 次正常
		if status.AlertOpen && status.OKConsecutive >= params.RecoverN {
			status.AlertOpen = false
			status.FirstAlert = 0
			status.LastError = ""
			status.ClosedAt = now
			decision.Recover = true
		}
	} else {
		// 非失败、非通过的中性样本（如「疑似网络波动」标注日志）：
		// 不把延迟算到站点头上，也不改变已有状态；但已存在状态记录时刷新 LastCheck，
		// 否则站点会因长时间没有“passed/Alert”而被误判为数据过期。
		if status.State != 0 {
			if err := DB.Set(WebsiteStatusTable, key, status); err != nil {
				log.Error("保存站点状态失败: ", err)
			}
		}
		return status, HealthDecision{}
	}

	if err := DB.Set(WebsiteStatusTable, key, status); err != nil {
		log.Error("保存站点状态失败: ", err)
	}
	return status, decision
}

// GetMonitorStatuses 返回所有站点的探针状态。
func GetMonitorStatuses() ([]*MonitorStatus, error) {
	list := make([]*MonitorStatus, 0)
	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebsiteStatusTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			st := &MonitorStatus{}
			if err := json.Unmarshal(v, st); err != nil {
				return nil // 跳过脏数据
			}
			list = append(list, st)
			return nil
		})
	})
	return list, err
}

// secondaryState 二级报警（Random / Point / Probe）的连续确认状态。
type secondaryState struct {
	Count    int   `json:"count"`
	Issued   bool  `json:"issued"`
	NotifyAt int64 `json:"notifyAt"`
	Repeat   int   `json:"repeat"`
	ClosedAt int64 `json:"closedAt"`
}

// ShouldEmitSecondaryAlert 对 Random/Point/Probe 类报警做“连续 N 次确认 + 冷却 + 抖动窗口”。
// 返回：是否写报警、是否静默通知、当前连续次数、抖动窗口内的重复次数。
func ShouldEmitSecondaryAlert(mLog *entity.MonitorLog) (emit bool, quiet bool, confirm int, repeat int) {
	if mLog == nil {
		return false, false, 0, 0
	}

	// 同一 URI / 探针的确认状态跨报警类型共用：同一条链接换一种错误类型也算“同一个问题”，
	// 这样恢复信号（passed 日志）能把计数与已开单状态一起复位。
	baseKey := mLog.HostId + "|" + mLog.UriType
	if mLog.UriType == constname.URIProbe {
		baseKey += "|" + probeName(mLog)
	} else {
		baseKey += "|" + mLog.Uri
	}
	// 关键词命中的确认计数单独一份：同一页面的「状态码报警」与「正文关键词」是两类问题，
	// 各自累计、互不重置。恢复日志没有 alertType，所以下面会同时复位两条键。
	key := baseKey
	if mLog.AlertType == constname.AlertTypeKeyword {
		key = constname.AlertTypeKeyword + "|" + baseKey
	}

	now := time.Now().Unix()
	params := loadAlarmParams(mLog.HostId)

	st := secondaryState{}
	if err := DB.Get(AlertConfirmTable, key, &st); err != nil && !errors.Is(err, ISNULL) {
		log.Error("读取报警确认状态失败: ", err)
	}

	// 冷却：已开过单且超过冷却期，允许下一轮重新确认（保留 ClosedAt 供抖动窗口判断）
	if st.Issued && st.NotifyAt > 0 && now-st.NotifyAt >= alertCooldownSeconds {
		st = secondaryState{ClosedAt: st.ClosedAt, Repeat: st.Repeat}
	}

	if mLog.LogType == constname.LogTypeAlert {
		st.Count++
		if !st.Issued && st.Count >= params.FailN {
			// 启动宽限内先不开单；计数保留，宽限结束后下一次上报即可开单
			if inWarmup(mLog.HostId, nil, params, now) {
				_ = DB.Set(AlertConfirmTable, key, st)
				return false, false, st.Count, 0
			}
			st.Issued = true
			emit = true
			if st.ClosedAt > 0 && now-st.ClosedAt <= params.FlapSec {
				// 刚恢复又异常：写记录但不通知
				st.Repeat++
				quiet = true
			} else {
				st.Repeat = 0
				st.NotifyAt = now
			}
		}
		_ = DB.Set(AlertConfirmTable, key, st)
		return emit, quiet, st.Count, st.Repeat
	}

	// 非报警样本（passed 等）：复位本通道与另一通道的计数。
	// 页面恢复正常时，无论之前开的是哪种单，都应该重新开始累计。
	ResetSecondaryAlert(mLog)
	return false, false, 0, 0
}

// ResetSecondaryAlert 只复位二级报警的连续确认计数（不复位通知冷却）。
// 供「Health 阶段的成功样本」使用：这些样本不进二级计数，但必须让关键词通道重新累计。
func ResetSecondaryAlert(mLog *entity.MonitorLog) {
	if mLog == nil {
		return
	}

	baseKey := mLog.HostId + "|" + mLog.UriType
	if mLog.UriType == constname.URIProbe {
		baseKey += "|" + probeName(mLog)
	} else {
		baseKey += "|" + mLog.Uri
	}

	now := time.Now().Unix()
	for _, k := range []string{baseKey, constname.AlertTypeKeyword + "|" + baseKey} {
		s := secondaryState{}
		if err := DB.Get(AlertConfirmTable, k, &s); err != nil {
			if !errors.Is(err, ISNULL) {
				log.Error("读取报警确认状态失败: ", err)
			}
			continue
		}
		if s.Count == 0 && !s.Issued {
			continue
		}
		s.Count = 0
		if s.Issued {
			s.Issued = false
			s.ClosedAt = now
		}
		_ = DB.Set(AlertConfirmTable, k, s)
	}
}

// OpenHealthAlert 同一站点只开一个 Health 报警，多探针同时失败时避免重复报警。
func OpenHealthAlert(hostID string) bool {
	key := hostID + "|health-open"
	var v int
	if err := DB.Get(AlertCooldownTable, key, &v); err == nil {
		return false
	}
	_ = DB.Set(AlertCooldownTable, key, 1)
	return true
}

// CloseHealthAlertIfAllUp 所有探针都恢复后才关掉站点级报警并产生恢复事件。
func CloseHealthAlertIfAllUp(hostID string) bool {
	prefix := hostID + "|"
	allUp := true
	_ = DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebsiteStatusTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			if !bytes.HasPrefix(k, []byte(prefix)) {
				return nil
			}
			st := &MonitorStatus{}
			if json.Unmarshal(v, st) == nil && st.State == 2 {
				allUp = false
			}
			return nil
		})
	})
	if !allUp {
		return false
	}
	_ = DB.Delete(AlertCooldownTable, hostID+"|health-open")
	return true
}

// DeleteMonitorStatus 删除站点时清理状态与冷却键，避免同 hostID 重建后带出旧状态。
func DeleteMonitorStatus(hostID string) error {
	prefix := []byte(hostID + "|")
	return DB.Update(func(tx *bolt.Tx) error {
		for _, table := range []string{WebsiteStatusTable, AlertCooldownTable, AlertConfirmTable} {
			b := tx.Bucket([]byte(table))
			if b == nil {
				continue
			}
			keys := make([][]byte, 0)
			_ = b.ForEach(func(k, _ []byte) error {
				if bytes.HasPrefix(k, prefix) {
					keys = append(keys, append([]byte(nil), k...))
				}
				return nil
			})
			for _, k := range keys {
				if err := b.Delete(k); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// SiteState 聚合多探针状态：任意探针正常即正常；全部新鲜探针异常才异常；无新鲜数据为未知。
func SiteState(statuses []*MonitorStatus, monitorRate, now int64) int {
	ttl := monitorRate*2 + 30
	if ttl < 60 {
		ttl = 60
	}

	fresh := 0
	anyUp := false
	for _, st := range statuses {
		if st == nil || st.LastCheck <= 0 || now-st.LastCheck > ttl {
			continue
		}
		fresh++
		if st.State == 1 {
			anyUp = true
		}
	}

	if fresh == 0 {
		return 0
	}
	if anyUp {
		return 1
	}
	return 2
}

// ShouldEmitCertificateAlert 证书告警 12 小时内只提醒一次
func ShouldEmitCertificateAlert(hostID string) bool {
	key := hostID + "|ssl-cert"
	now := time.Now().Unix()
	var last int64
	if err := DB.Get(AlertCooldownTable, key, &last); err == nil {
		if now-last < certCooldownSeconds {
			return false
		}
	}
	_ = DB.Set(AlertCooldownTable, key, now)
	return true
}

// CheckCertificateAlert 根据 Health 样本里的证书剩余天数生成证书告警，不影响站点可用状态。
func CheckCertificateAlert(mLog *entity.MonitorLog) {
	if mLog == nil || mLog.UriType != constname.URIHealth || mLog.Metrics == "" {
		return
	}

	var metrics entity.RequestMetrics
	if err := json.Unmarshal([]byte(mLog.Metrics), &metrics); err != nil {
		return
	}
	if metrics.TLSVersion == "" {
		return // HTTP 站点没有证书
	}

	rule, err := NewWebsite().GetAlarmRule(mLog.HostId)
	expire := constname.DefaultSSLCertificateExpire
	if err == nil && rule != nil && rule.SSLCertificateExpire > 0 {
		expire = rule.SSLCertificateExpire
	}

	if int64(metrics.CertDays) > expire {
		return
	}
	if !ShouldEmitCertificateAlert(mLog.HostId) {
		return
	}

	msg := fmt.Sprintf("SSL 证书将在 %d 天后过期", metrics.CertDays)
	if metrics.CertDays < 0 {
		msg = "SSL 证书已过期"
	}

	sslLog := *mLog
	sslLog.UriType = constname.URISSL
	sslLog.Uri = mLog.Host
	sslLog.LogType = constname.LogTypeAlert
	sslLog.AlertType = constname.AlertTypeSSL
	sslLog.Msg = msg
	AddAlert(&sslLog)
}
