package udpServer

import (
	"fmt"
	"strings"

	"website-monitor/master/constname"
	"website-monitor/master/entity"
	"website-monitor/master/stressguard"
)

// applyStressGuard 在压测影响窗口内，把容易被误判为站点故障的报警降级成
// 带标注的 Info 日志：不写报警记录、不发邮件/Webhook，也不改变站点状态。
//
// 判定范围见 stressguard.Analyze：
//   - 压测目标站点：所有报警都静默（目标是故意被打压的）；
//   - 内置探针：只静默超时/连接错误/探针自检类报警，状态码类报警保留；
//   - 其他站点 + 外部探针：不处理，照常报警。
//
// 返回 true 表示修改了 mLog，调用方需要重新序列化后再落盘。
func applyStressGuard(mLog *entity.MonitorLog) bool {
	if mLog == nil || mLog.LogType != constname.LogTypeAlert {
		return false
	}

	imp := stressguard.Analyze(mLog.MonitorName, mLog.MonitorIP, mLog.Host)
	if imp.Reason == "" {
		return false
	}
	if !imp.All && mLog.AlertType == constname.AlertTypeCode {
		return false
	}

	original := strings.TrimSpace(mLog.Msg)
	if original == "" {
		original = "监测异常"
	}
	mLog.LogType = constname.LogTypeInfo
	mLog.AlertType = constname.AlertTypeNone
	mLog.Msg = fmt.Sprintf("压测期间（%s），本次监测不参与报警：%s", imp.Reason, original)
	return true
}
