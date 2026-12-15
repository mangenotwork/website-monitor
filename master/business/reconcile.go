package business

import (
	"time"

	"github.com/mangenotwork/common/log"
	"website-monitor/master/dao"
)

// reconcileNotifyInterval 同一探针两次自动对账通知的最小间隔。
const reconcileNotifyInterval = int64(90)

// StartProbeReconcileLoop 启动 master 侧的对账兜底循环：
// 探针每 5 分钟会主动上报一次配置对账，但 UDP 通知可能丢失、探针也可能卡住；
// master 每分钟用当前配置重算一遍，发现漂移/上报过期就补发一次 websiteAll。
func StartProbeReconcileLoop() {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			ReconcileProbesOnce()
		}
	}()
}

// ReconcileProbesOnce 执行一轮 master 侧对账，并对需要纠正的探针下发全量配置通知。
func ReconcileProbesOnce() {
	now := time.Now().Unix()
	statuses, err := dao.RefreshProbeSyncStatuses(now)
	if err != nil {
		log.Error("刷新探针对账状态失败: ", err)
		return
	}

	for name, st := range statuses {
		if st == nil || st.Status == dao.ProbeSyncUnknown {
			continue // 还没上报过（旧版本探针或刚上线），不做自动通知
		}
		if st.Status == dao.ProbeSyncSynced && !st.Stale {
			continue
		}
		if st.LastNotifyAt > 0 && now-st.LastNotifyAt < reconcileNotifyInterval {
			continue
		}
		if err := dao.NotifyProbeWebsiteAll(name); err != nil {
			log.Debug("对账兜底通知下发失败: ", name, " ", err)
			continue
		}
		dao.MarkProbeSyncNotified(name, now)
		log.Info("对账兜底已通知探针重新拉取配置: ", name, " status=", st.Status, " stale=", st.Stale)
	}
}
