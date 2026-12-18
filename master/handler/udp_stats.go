package handler

import (
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/udpServer"
)

// UDPQueueStats 返回探针上报队列/ spool 统计，供排障与页面观察。
func UDPQueueStats(c *ginHelper.GinCtx) {
	c.APIOutPut(udpServer.UDPQueueStats(), "")
}
