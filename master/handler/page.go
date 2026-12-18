package handler

import (
	"net/http"
	"strings"

	"website-monitor/master/auth"
	"website-monitor/master/constname"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/ginHelper"
)

func ginH(h gin.H) gin.H {
	// 配置未初始化（例如单元测试直接渲染页面）时用默认标题，避免 nil 取值 panic
	title := "Website Monitor"
	if conf.Conf.Default.App != nil && conf.Conf.Default.App.Name != "" {
		title = conf.Conf.Default.App.Name
	}
	h["Title"] = title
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

// toolSlugs 在线工具的 URL slug → 前端工具 ID。
// 侧栏把每个工具作为独立入口，因此需要稳定、可收藏的地址。
var toolSlugs = map[string]int{
	"tdk":       1,  // TDK 与图标
	"site-info": 8,  // 站点信息
	"ip":        2,  // IP 属地
	"dns":       3,  // DNS 查询
	"ping":      6,  // 在线 Ping
	"portscan":  9,  // 端口扫描
	"macscan":   10, // MAC 地址扫描
	"syn":       11, // 半开扫描（TCP SYN）
	"icmp":      12, // ICMP 扫描（批量存活探测）
	"wwwscan":   13, // WWW 服务扫描（Web 端口服务指纹）
	"whois":     4,  // Whois
	"icp":       5,  // ICP 备案号提取
	"ssl":       7,  // SSL 证书
	"subdomain": 14, // 子域名探索（独立页面 subdomain.html）
	"nmap":      15, // Nmap 深度扫描（独立页面 nmap.html）
}

// defaultToolSlug 找不到或没指定工具时落到 TDK。
const defaultToolSlug = "tdk"

// ToolPage 兼容旧地址 /tool：重定向到默认工具并保留查询参数（如 ?ipset=1）。
func ToolPage(c *gin.Context) {
	c.Redirect(http.StatusFound, "/tool/"+defaultToolSlug+querySuffix(c))
}

// ToolPageBySlug 按工具 slug 渲染工具页；未知 slug 回到默认工具。
func ToolPageBySlug(c *gin.Context) {
	slug := strings.ToLower(strings.TrimSpace(c.Param("tool")))
	// 子域名探索有自己的页面与脚本（数据源/进度/结果表都比较重），不塞进 tool.html。
	if slug == "subdomain" {
		c.HTML(
			http.StatusOK,
			"subdomain.html",
			ginH(gin.H{
				"nav":  "tool",
				"tool": slug,
			}),
		)
		return
	}
	// Nmap 深度扫描同样是独立页面（参数多、结果表结构不同）。
	if slug == "nmap" {
		c.HTML(
			http.StatusOK,
			"nmap.html",
			ginH(gin.H{
				"nav":  "tool",
				"tool": slug,
			}),
		)
		return
	}
	if _, ok := toolSlugs[slug]; !ok {
		c.Redirect(http.StatusFound, "/tool/"+defaultToolSlug+querySuffix(c))
		return
	}

	c.HTML(
		http.StatusOK,
		"tool.html",
		ginH(gin.H{
			"nav":  "tool",
			"tool": slug,
		}),
	)
	return
}

// querySuffix 把原请求的 query 拼回去，保证 ?ipset=1 这类入口不丢参数。
func querySuffix(c *gin.Context) string {
	if c.Request.URL.RawQuery == "" {
		return ""
	}
	return "?" + c.Request.URL.RawQuery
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
