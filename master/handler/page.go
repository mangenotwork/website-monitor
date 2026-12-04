package handler

import (
	"net/http"

	"website-monitor/master/auth"
	"website-monitor/master/constname"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/ginHelper"
)

func ginH(h gin.H) gin.H {
	h["Title"] = conf.Conf.Default.App.Name
	h["TimeStamp"] = constname.TimeStamp
	h["Version"] = appVersion()
	h["RunType"] = appRunType()
	return h
}

// appVersion 返回展示用版本号，统一在 constname.MasterVersion 维护
func appVersion() string {
	return constname.MasterVersion
}

// appRunType 读取 app.yaml 中 app.runType
func appRunType() string {
	if conf.Conf.Default.App != nil && conf.Conf.Default.App.RunType != "" {
		return conf.Conf.Default.App.RunType
	}
	return "dev"
}

// NotFond 处理 404/405 与未匹配路由。
func NotFond(c *gin.Context) {
	c.HTML(
		http.StatusNotFound,
		"not_fond.html",
		ginH(gin.H{}),
	)
	return
}

// ErrPage 渲染通用错误页。
func ErrPage(c *gin.Context) {
	msg := c.Query("msg")
	c.HTML(
		http.StatusOK,
		"err.html",
		ginH(gin.H{
			"err":       msg,
			"returnUrl": "/",
		}),
	)
	return
}

// LoginPage 渲染登录页。
func LoginPage(c *gin.Context) {
	token, _ := c.Cookie(constname.UserToken)

	if token != "" {
		if _, err := auth.Parse(token); err == nil {
			c.Redirect(http.StatusFound, "/home")
			return
		}
	}

	c.HTML(
		http.StatusOK,
		"login.html",
		ginH(gin.H{
			"csrf": ginHelper.FormSetCSRF(c.Request),
		}),
	)
	return
}

// HomePage 渲染首页面板。
func HomePage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"home.html",
		ginH(gin.H{
			"nav": "home",
		}),
	)
	return
}

// MonitorPage 渲染探针管理页。
func MonitorPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"monitor.html",
		ginH(gin.H{
			"nav": "monitor",
		}),
	)
	return
}

// SitesPage 渲染站点列表页。
func SitesPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"sites.html",
		ginH(gin.H{
			"nav": "sites",
		}),
	)
	return
}

// AlertPage 渲染报警页。
func AlertPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"alert.html",
		ginH(gin.H{
			"nav": "alert",
		}),
	)
	return
}

// ToolPage 渲染工具页。
func ToolPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"tool.html",
		ginH(gin.H{
			"nav": "tool",
		}),
	)
	return
}

// TestAPIPage 渲染 API 测试页。
func TestAPIPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"test_api.html",
		ginH(gin.H{
			"nav": "api-test",
		}),
	)
	return
}

// TestStressPage 渲染压力测试页。
func TestStressPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"test_stress.html",
		ginH(gin.H{
			"nav": "stress-test",
		}),
	)
	return
}

// TestPenetrationPage 渲染渗透测试页。
func TestPenetrationPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"test_penetration.html",
		ginH(gin.H{
			"nav": "penetration-test",
		}),
	)
	return
}

// OperationPage 渲染运维页。
func OperationPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"operation.html",
		ginH(gin.H{
			"nav": "operation",
		}),
	)
	return
}

// InstructionsPage 渲染使用说明页。
func InstructionsPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"instructions.html",
		ginH(gin.H{
			"nav": "instructions",
		}),
	)
	return
}

// RequesterPage 渲染请求器页。
func RequesterPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"requester.html",
		ginH(gin.H{
			"nav": "requester",
		}),
	)
	return
}
