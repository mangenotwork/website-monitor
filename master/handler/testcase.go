package handler

import (
	"github.com/mangenotwork/common/ginHelper"
	"website-monitor/master/constname"
	"website-monitor/master/dao"
)

// NoticeUpdateWebsiteTest 触发站点配置更新通知（调试用）。
func NoticeUpdateWebsiteTest(c *ginHelper.GinCtx) {
	dao.Servers.NoticeAll(constname.NoticeUpdateWebsiteLabel, []byte("test"), dao.Servers.SetNoticeRetry(2, 3000))
}

// NoticeUpdateWebsiteAllUrlTest 触发 URL 池刷新通知（调试用）。
func NoticeUpdateWebsiteAllUrlTest(c *ginHelper.GinCtx) {
	dao.Servers.NoticeAll(constname.NoticeUpdateWebsiteAllUrlLabel, []byte("test"), dao.Servers.SetNoticeRetry(2, 3000))
}

// NoticeUpdateWebsitePointTest 触发监测点刷新通知（调试用）。
func NoticeUpdateWebsitePointTest(c *ginHelper.GinCtx) {
	dao.Servers.NoticeAll(constname.NoticeUpdateWebsitePointLabel, []byte("test"), dao.Servers.SetNoticeRetry(2, 3000))
}
