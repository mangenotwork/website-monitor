package handler

import (
	"strconv"
	"strings"

	"website-monitor/master/dao"
	"website-monitor/master/entity"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"
)

// NotifyPage 渲染「通知记录」页。
func NotifyPage(c *gin.Context) {
	c.HTML(
		200,
		"notify.html",
		ginH(gin.H{
			"nav": "notify",
		}),
	)
}

// NotifyList 分页查询邮件/Webhook 投递记录，带全量统计。
func NotifyList(c *ginHelper.GinCtx) {
	page, _ := strconv.Atoi(strings.TrimSpace(c.GetQuery("page")))
	size, _ := strconv.Atoi(strings.TrimSpace(c.GetQuery("size")))

	filter := dao.NotifyFilter{
		Channel: strings.ToLower(strings.TrimSpace(c.GetQuery("channel"))),
		Status:  strings.ToLower(strings.TrimSpace(c.GetQuery("status"))),
		Kw:      strings.TrimSpace(c.GetQuery("kw")),
		Page:    page,
		Size:    size,
	}

	data, err := dao.ListNotifyRecords(filter)
	if err != nil {
		c.APIOutPutError(err, "读取通知记录失败: "+err.Error())
		return
	}
	c.APIOutPut(data, "")
}

// NotifyInfo 返回单条通知记录详情（含正文/错误原因），供页面展开查看。
func NotifyInfo(c *ginHelper.GinCtx) {
	rec, err := dao.GetNotifyRecord(c.Param("id"))
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(rec, "")
}

// NotifyRetry 手动重试一条失败/待重试的通知。
func NotifyRetry(c *ginHelper.GinCtx) {
	if err := dao.ManualRetryNotify(c.Param("id")); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("已加入重试队列", "已加入重试队列，稍后可刷新查看结果")
}

// NotifyClear 清空已结束（成功/失败）的通知记录；待重试记录会保留。
func NotifyClear(c *ginHelper.GinCtx) {
	n, err := dao.ClearFinishedNotifyRecords()
	if err != nil {
		c.APIOutPutError(err, "清空通知记录失败: "+err.Error())
		return
	}
	c.APIOutPut(map[string]int{"removed": n}, "已清空已结束的通知记录")
}

// NotifyMeta 返回通知投递的默认参数（最大尝试次数等），页面用于文案展示。
func NotifyMeta(c *ginHelper.GinCtx) {
	c.APIOutPut(map[string]any{
		"maxTry":      dao.NotifyMaxTry,
		"channelMail": entity.NotifyChannelMail,
		"channelWh":   entity.NotifyChannelWebhook,
	}, "")
}
