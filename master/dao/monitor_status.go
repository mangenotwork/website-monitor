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
	alertCooldownSeconds = int64(10 * 60)
	certCooldownSeconds  = int64(12 * 60 * 60)
)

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
}

func statusKey(hostID, probe string) string {
	return hostID + "|" + probe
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

// UpdateHealthStatus 更新站点健康状态，并判断本次是否应生成报警/恢复。
func UpdateHealthStatus(mLog *entity.MonitorLog) (status *MonitorStatus, shouldAlert bool, recovered bool) {
	if mLog == nil || mLog.UriType != constname.URIHealth {
		return nil, false, false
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

	if mLog.LogType == constname.LogTypeAlert {
		status.State = 2
		status.Consecutive++
		status.LastError = mLog.Msg
		status.LastAlert = now

		threshold := healthFailThreshold(mLog.HostId)
		if !status.AlertOpen && status.Consecutive >= threshold {
			status.AlertOpen = true
			status.FirstAlert = now
			shouldAlert = true
		}
	} else if mLog.UriType == constname.URIHealth && mLog.Msg == "passed" {
		recovered = status.AlertOpen
		status.State = 1
		status.LastOK = now
		status.Consecutive = 0
		status.AlertOpen = false
		status.FirstAlert = 0
		status.LastError = ""
	} else {
		// 非失败、非通过的中性样本（如「疑似网络波动」标注日志）：
		// 不把延迟算到站点头上，也不改变已有状态；但已存在状态记录时刷新 LastCheck，
		// 否则站点会因长时间没有“passed/Alert”而被误判为数据过期。
		if status.State != 0 {
			if err := DB.Set(WebsiteStatusTable, key, status); err != nil {
				log.Error("保存站点状态失败: ", err)
			}
		}
		return status, false, false
	}

	if err := DB.Set(WebsiteStatusTable, key, status); err != nil {
		log.Error("保存站点状态失败: ", err)
	}
	return status, shouldAlert, recovered
}

func healthFailThreshold(hostID string) int {
	rule, err := NewWebsite().GetAlarmRule(hostID)
	if err == nil && rule != nil && rule.WebsiteSlowResponseCount > 0 {
		return int(rule.WebsiteSlowResponseCount)
	}
	return 3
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

// ShouldEmitSecondaryAlert 对 Random/Point/Probe 类报警做冷却，避免每轮重复写报警。
func ShouldEmitSecondaryAlert(mLog *entity.MonitorLog) bool {
	if mLog == nil {
		return false
	}

	key := mLog.HostId + "|" + mLog.UriType + "|" + mLog.AlertType
	if mLog.UriType == constname.URIProbe {
		key += "|" + probeName(mLog)
	} else {
		key += "|" + mLog.Uri
	}

	now := time.Now().Unix()
	var last int64
	if err := DB.Get(AlertCooldownTable, key, &last); err == nil {
		if now-last < alertCooldownSeconds {
			return false
		}
	}
	_ = DB.Set(AlertCooldownTable, key, now)
	return true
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
		for _, table := range []string{WebsiteStatusTable, AlertCooldownTable} {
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
