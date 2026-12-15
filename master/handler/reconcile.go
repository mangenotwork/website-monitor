package handler

import (
	"fmt"
	"strings"
	"time"

	"website-monitor/master/dao"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
)

// ProbeReconcileReport 接收探针主动上报的配置对账结果（/data/reconcile）。
//
// 探针对账完成后上报：当前加载的 hostID/版本、本次新增/更新/删除/未变数量。
// master 按当前 DB 配置重新计算期望版本，得出「一致 / 待同步 / 拉取失败」结论，
// 存在漂移时立即下发一次 websiteAll 让探针重载（带 60s 冷却，后台对账循环还会补发）。
func ProbeReconcileReport(c *ginHelper.GinCtx) {
	report := &dao.ProbeReconcileReport{}
	if err := c.GetPostArgs(report); err != nil {
		c.APIOutPutError(err, "对账参数错误")
		return
	}
	report.Probe = strings.TrimSpace(report.Probe)
	if report.Probe == "" {
		c.APIOutPutError(nil, "探针名称不能为空")
		return
	}
	if report.At <= 0 {
		report.At = time.Now().Unix()
	}
	if report.IntervalSec <= 0 {
		report.IntervalSec = 300
	}
	if report.IntervalSec > 3600 {
		report.IntervalSec = 3600
	}

	// 防呆：站点列表/版本表过大时截断，避免异常探针把 master 内存撑爆
	const maxSites = 5000
	if len(report.HostIDs) > maxSites {
		report.HostIDs = report.HostIDs[:maxSites]
	}
	if len(report.Versions) > maxSites {
		trimmed := make(map[string]string, maxSites)
		n := 0
		for k, v := range report.Versions {
			trimmed[k] = v
			n++
			if n >= maxSites {
				break
			}
		}
		report.Versions = trimmed
	}

	dao.SaveProbeReconcileReport(report)

	expected, err := dao.ExpectedProbeConfigVersions()
	if err != nil {
		log.Error("计算期望站点配置失败: ", err)
		c.APIOutPut(map[string]any{"ok": false, "status": dao.ProbeSyncUnknown}, "")
		return
	}

	now := time.Now().Unix()
	st := dao.EvaluateProbeSync(report, expected, now)
	if prev, ok := dao.GetProbeSyncStatus(report.Probe); ok {
		st.LastNotifyAt = prev.LastNotifyAt
	}
	dao.SaveProbeSyncStatus(st)

	// 发现配置漂移时立即下发全量重载；60 秒冷却，真正的兜底在后台对账循环。
	if st.Status == dao.ProbeSyncDrift &&
		(st.LastNotifyAt <= 0 || now-st.LastNotifyAt >= 60) {
		if notifyErr := dao.NotifyProbeWebsiteAll(report.Probe); notifyErr != nil {
			log.Debug("对账通知下发失败: ", notifyErr)
		} else {
			dao.MarkProbeSyncNotified(report.Probe, now)
		}
	}

	c.APIOutPut(map[string]any{"ok": true, "status": st.Status}, "")
}

// MonitorReconcile 手动触发单个探针的全量配置对账。
func MonitorReconcile(c *ginHelper.GinCtx) {
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		c.APIOutPutError(nil, "探针名称不能为空")
		return
	}
	if err := dao.NotifyProbeWebsiteAll(name); err != nil {
		c.APIOutPutError(err, fmt.Sprintf("对账通知发送失败: %v", err))
		return
	}
	dao.MarkProbeSyncNotified(name, time.Now().Unix())
	c.APIOutPut(map[string]any{"probe": name}, "已下发对账通知")
}

// MonitorReconcileAll 手动触发全部在线探针的全量配置对账。
func MonitorReconcileAll(c *ginHelper.GinCtx) {
	if err := dao.NotifyAllProbesWebsiteAll(); err != nil {
		c.APIOutPutError(err, fmt.Sprintf("对账通知发送失败: %v", err))
		return
	}
	now := time.Now().Unix()
	for _, info := range dao.GetClientList() {
		if info == nil || info.Name == "" {
			continue
		}
		dao.MarkProbeSyncNotified(info.Name, now)
	}
	c.APIOutPut(map[string]any{"ok": true}, "已向在线探针下发对账通知")
}
