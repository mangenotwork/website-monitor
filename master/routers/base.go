package routers

import (
	"net/http"
	"net/url"
	"strings"

	"website-monitor/master/auth"
	"website-monitor/master/constname"
	"website-monitor/master/handler"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/ginHelper"
)

var Router *gin.Engine

func init() {
	Router = gin.Default()
}

func Routers() *gin.Engine {
	// 默认不信任任何代理头，避免伪造 X-Forwarded-For 绕过登录限流；
	// 部署在 nginx 后面时可在 app.yaml 配置 trustedProxies。
	if trusted := splitProxyList(yamlConf("trustedProxies")); len(trusted) == 0 {
		_ = Router.SetTrustedProxies(nil)
	} else {
		_ = Router.SetTrustedProxies(trusted)
	}

	// 覆盖 common 库的公开默认 CSRF 密钥
	if key := auth.SigningKey(); key != "" {
		ginHelper.CsrfAuthKey = key
	}

	Router.Use(gzip.Gzip(gzip.DefaultCompression))
	Router.StaticFS("/static", http.Dir("./static"))
	Router.Delims("{[", "]}")
	Svg()
	Router.LoadHTMLGlob("views/**/*")
	Login()
	Page()
	API()
	Data()
	Test()
	return Router
}

func Login() {
	login := Router.Group("")
	login.Use(ginHelper.CSRFMiddleware())
	login.GET("/", handler.LoginPage)
	login.POST("/login", handler.Login)
}

func Page() {

	// 404 && 405 && err page
	Router.NoRoute(handler.NotFond)
	Router.NoMethod(handler.NotFond)
	Router.GET("/err", handler.ErrPage)

	pg := Router.Group("")
	pg.Use(AuthPG())
	pg.GET("/home", handler.HomePage)
	pg.GET("/sites", handler.SitesPage)
	pg.GET("/monitor", handler.MonitorPage)
	pg.GET("/alert", handler.AlertPage)
	pg.GET("/report", handler.ReportPage)         // 巡检报表：每日汇总与导出
	pg.GET("/cert", handler.CertPage)             // 证书监测：全站证书状态与批量检测
	pg.GET("/notify", handler.NotifyPage)         // 通知记录：邮件/Webhook 投递与重试状态
	pg.GET("/tool", handler.ToolPage)             // 兼容旧地址：跳转到默认工具
	pg.GET("/tool/:tool", handler.ToolPageBySlug) // 单个在线工具（独立 URL）
	pg.GET("/test/api", handler.TestAPIPage)
	pg.GET("/test/stress", handler.TestStressPage)
	pg.GET("/test/penetration", handler.TestPenetrationPage)
	pg.GET("/test/cc", handler.CCPreflightPage)
	pg.GET("/operation", handler.OperationPage)
	pg.GET("/instructions", handler.InstructionsPage)
	pg.GET("/requester", handler.RequesterPage)
}

func API() {
	// OriginGuard：非幂等方法校验 Origin/Referer，挡住跨站表单/请求；
	// 配合 SameSite=Lax 的会话 cookie 与“破坏性操作只允许 POST”构成 CSRF 防护。
	api := Router.Group("/api").Use(AuthAPI(), OriginGuard())
	api.POST("/out", handler.Out)
	api.GET("/nav/counts", ginHelper.Handle(handler.NavCounts)) // 全局导航计数
	api.GET("/system/udp-queue", ginHelper.Handle(handler.UDPQueueStats)) // UDP 上报队列/spool 统计

	// website
	api.POST("/website/add", ginHelper.Handle(handler.WebsiteAdd))                         // 创建网站监测
	api.GET("/website/list", ginHelper.Handle(handler.WebsiteList))                        // 监测网站列表
	api.GET("/website/conf/:hostId", ginHelper.Handle(handler.WebsiteConf))                // 监测网站的监测配置信息
	api.GET("/website/info/:hostId", ginHelper.Handle(handler.WebsiteInfo))                // 监测网站详情
	api.GET("/website/info/refresh", ginHelper.Handle(handler.WebsiteInfoRefresh))         // 监测网站详情刷新
	api.POST("/website/delete/:hostId", ginHelper.Handle(handler.WebsiteDelete))           // 删除网站监测
	api.GET("/website/urls/:hostId", ginHelper.Handle(handler.WebsiteUrls))                // 监测网站采集到url
	api.POST("/website/url/del/:hostId", ginHelper.Handle(handler.WebsiteUrlDel))          // 删除采集到的 url
	api.POST("/website/url/rescan/:hostId", ginHelper.Handle(handler.WebsiteUrlRescan))    // 重新采集站点 url
	api.GET("/website/url/status/:hostId", ginHelper.Handle(handler.WebsiteUrlScanStatus)) // 采集进行状态
	api.POST("/website/edit/:hostId", ginHelper.Handle(handler.WebsiteEdit))               // 监测设置
	api.GET("/website/chart/:hostId", ginHelper.Handle(handler.WebsiteChart))              // 图表
	api.GET("/website/log/:hostId", ginHelper.Handle(handler.MonitorLog))                  // 获取监测日志
	api.GET("/website/syslog/:hostId", ginHelper.Handle(handler.SystemLog))                // 系统日志（对照组/Ping 基线异常，不含报警）
	api.GET("/website/log/list/:hostId", ginHelper.Handle(handler.MonitorLogList))         // 获取监测日志列表
	api.GET("/website/log/upload/:hostId", ginHelper.Handle(handler.MonitorLogUpload))     // 日志文件下载
	api.POST("/website/point/add/:hostId", ginHelper.Handle(handler.WebsitePointAdd))      // 添加监测点
	api.GET("/website/point/list/:hostId", ginHelper.Handle(handler.WebsitePointList))     // 获取监测点
	api.POST("/website/point/del/:hostId", ginHelper.Handle(handler.WebsitePointDel))      // 删除监测点
	api.POST("/website/point/clear/:hostId", ginHelper.Handle(handler.WebsitePointClear))  // 清空监测点

	// mail
	api.GET("/mail/init", ginHelper.Handle(handler.MailInit))          // 是否设置邮件
	api.POST("/mail/conf", ginHelper.Handle(handler.MailConf))         // 设置邮件配置
	api.GET("/mail/info", ginHelper.Handle(handler.MailInfo))          // 获取邮件配置信息
	api.POST("/mail/sendTest", ginHelper.Handle(handler.MailSendTest)) // 测试发生邮件

	// webhook
	api.GET("/webhook/info", ginHelper.Handle(handler.WebhookInfo))     // 获取全局 Webhook 配置
	api.POST("/webhook/conf", ginHelper.Handle(handler.WebhookConf))    // 保存全局 Webhook 配置
	api.POST("/webhook/test", ginHelper.Handle(handler.WebhookTest))    // 保存并发送测试消息
	api.GET("/webhook/preset", ginHelper.Handle(handler.WebhookPreset)) // 厂商模板（企业微信/钉钉/飞书/Slack）

	// alert
	api.GET("/alert/list", ginHelper.Handle(handler.AlertList))               // 报警列表
	api.GET("/alert/website/:hostId", ginHelper.Handle(handler.AlertWebsite)) // 指定网站的报警信息
	api.POST("/alert/read/:id", ginHelper.Handle(handler.AlertRead))          // 报警信息已读
	api.POST("/alert/batch/read", ginHelper.Handle(handler.AlertBatchRead))   // 批量标记已读
	api.POST("/alert/all/read", ginHelper.Handle(handler.AlertReadAll))       // 全部标记已读
	api.GET("/alert/info/:id", ginHelper.Handle(handler.AlertInfo))           // 报警消息详细信息
	api.POST("/alert/del/:id", ginHelper.Handle(handler.AlertDel))            // 报警消息删除
	api.POST("/alert/batch/del", ginHelper.Handle(handler.AlertBatchDel))     // 批量删除
	api.POST("/alert/clear/:hostId", ginHelper.Handle(handler.AlertClear))    // 指定网站的报警信息清空
	api.POST("/alert/all/clear", ginHelper.Handle(handler.AlertAllClear))     // 指定网站的报警信息清空

	// report（巡检报表：每日汇总 + 导出）
	api.GET("/report/summary", ginHelper.Handle(handler.ReportSummary)) // 区间总览/每日汇总/站点汇总
	api.GET("/report/day", ginHelper.Handle(handler.ReportDay))         // 某天的站点明细与报警明细
	api.GET("/report/export", ginHelper.Handle(handler.ReportExport))   // 导出 xlsx/csv

	// cert（证书监测）
	api.GET("/cert/list", ginHelper.Handle(handler.CertList))               // 全部站点证书状态
	api.POST("/cert/check/:hostId", ginHelper.Handle(handler.CertCheck))    // 立即检测单个站点证书
	api.POST("/cert/checkAll", ginHelper.Handle(handler.CertCheckAll))      // 批量检测全部 HTTPS 站点
	api.GET("/cert/task/:taskId", ginHelper.Handle(handler.CertTaskStatus)) // 批量检测任务进度

	// notify（通知记录：邮件/Webhook 投递与重试）
	api.GET("/notify/list", ginHelper.Handle(handler.NotifyList))        // 通知记录分页
	api.GET("/notify/info/:id", ginHelper.Handle(handler.NotifyInfo))    // 单条记录详情
	api.POST("/notify/retry/:id", ginHelper.Handle(handler.NotifyRetry)) // 手动重试
	api.POST("/notify/clear", ginHelper.Handle(handler.NotifyClear))     // 清空已结束记录
	api.GET("/notify/meta", ginHelper.Handle(handler.NotifyMeta))        // 重试参数

	// tool
	api.POST("/tool/history", ginHelper.Handle(handler.ToolHistorySet))                // 记录历史记录
	api.GET("/tool/history", ginHelper.Handle(handler.ToolHistoryGet))                 // 获取历史记录
	api.POST("/tool/history/clear", ginHelper.Handle(handler.ToolHistoryClear))        // 清空历史记录
	api.GET("/tool/certificate", ginHelper.Handle(handler.GetSSLCertificate))          // 获取证书
	api.GET("/tool/nsLookUp", ginHelper.Handle(handler.DNSLookUp))                     // 查询本机 dns
	api.GET("/tool/nsLookUp/all", ginHelper.Handle(handler.DNSLookUpAll))              // 查询多个公共 dns
	api.GET("/tool/dns/check", ginHelper.Handle(handler.DNSServerCheck))               // 检测 DNS 服务器可用性
	api.GET("/tool/whois", ginHelper.Handle(handler.Whois))                            // Whois查询
	api.GET("/tool/ip", ginHelper.Handle(handler.IPInfo))                              // ip信息查询
	api.GET("/tool/myIP", ginHelper.Handle(handler.MyIPInfo))                          // 本机ip信息
	api.GET("/iploc/conf", ginHelper.Handle(handler.IPLocConfGet))                     // IP 属地来源配置
	api.POST("/iploc/conf", ginHelper.Handle(handler.IPLocConfSave))                   // 保存 IP 属地来源
	api.GET("/iploc/preset", ginHelper.Handle(handler.IPLocPreset))                    // 厂商预设
	api.POST("/iploc/test", ginHelper.Handle(handler.IPLocTest))                       // 联调测试
	api.GET("/iploc/meta", ginHelper.Handle(handler.IPLocMeta))                        // 来源与内置库信息
	api.GET("/keyword/conf", ginHelper.Handle(handler.KeywordConfGet))                 // 全局正文关键词配置 + 内置词库目录
	api.POST("/keyword/conf", ginHelper.Handle(handler.KeywordConfSave))               // 保存全局正文关键词配置
	api.POST("/iploc/cache/clear", ginHelper.Handle(handler.IPLocCacheClear))          // 清空缓存
	api.GET("/tool/website/tdki", ginHelper.Handle(handler.GetWebSiteTDKI))            // 获取网站的T, D, K, 图标
	api.GET("/tool/website/collectInfo", ginHelper.Handle(handler.CollectWebSite))     // 采集网站信息
	api.GET("/tool/icp", ginHelper.Handle(handler.GetICP))                             // 查询备案
	api.GET("/tool/ping", ginHelper.Handle(handler.Ping))                              // ping
	api.POST("/tool/portscan/start", ginHelper.Handle(handler.PortScanStart))          // 启动 TCP/UDP 端口扫描（本机或指定探针）
	api.GET("/tool/portscan/status/:taskId", ginHelper.Handle(handler.PortScanStatus)) // 端口扫描进度/结果
	api.POST("/tool/macscan/start", ginHelper.Handle(handler.MacScanStart))            // 启动 MAC 地址扫描（本机或指定探针）
	api.GET("/tool/macscan/status/:taskId", ginHelper.Handle(handler.MacScanStatus))   // MAC 扫描进度/结果
	api.POST("/tool/icmp/start", ginHelper.Handle(handler.IcmpScanStart))              // 启动 ICMP 扫描（本机或指定探针）
	api.GET("/tool/icmp/status/:taskId", ginHelper.Handle(handler.IcmpScanStatus))     // ICMP 扫描进度/结果
	api.POST("/tool/wwwscan/start", ginHelper.Handle(handler.WwwScanStart))            // 启动 WWW 服务扫描（本机或指定探针）
	api.GET("/tool/wwwscan/status/:taskId", ginHelper.Handle(handler.WwwScanStatus))   // WWW 服务扫描进度/结果

	// 子域名探索（在线工具）
	api.POST("/tool/subdomain/start", ginHelper.Handle(handler.SubdomainStart))               // 启动探索
	api.GET("/tool/subdomain/status/:taskId", ginHelper.Handle(handler.SubdomainTaskStatus))  // 进度/结果
	api.POST("/tool/subdomain/cancel/:taskId", ginHelper.Handle(handler.SubdomainTaskCancel)) // 取消
	api.GET("/tool/subdomain/result", ginHelper.Handle(handler.SubdomainTaskResult))          // 结果分页/筛选
	api.GET("/tool/subdomain/history", ginHelper.Handle(handler.SubdomainHistory))            // 历史摘要
	api.GET("/tool/subdomain/sources", ginHelper.Handle(handler.SubdomainSources))            // 数据源元信息
	api.GET("/tool/subdomain/export", ginHelper.Handle(handler.SubdomainExport))              // CSV/XLSX 导出
	api.POST("/tool/subdomain/add-monitor", ginHelper.Handle(handler.SubdomainAddMonitor))    // 批量加入站点监测
	api.GET("/tool/subdomain/diff", ginHelper.Handle(handler.SubdomainDiff))                  // 与同根域历史任务对比
	api.GET("/tool/subdomain/dicts", ginHelper.Handle(handler.SubdomainDictList))             // 自定义字典列表
	api.GET("/tool/subdomain/dicts/:id", ginHelper.Handle(handler.SubdomainDictGet))          // 自定义字典详情
	api.POST("/tool/subdomain/dict/save", ginHelper.Handle(handler.SubdomainDictSave))        // 保存自定义字典
	api.POST("/tool/subdomain/dict/delete/:id", ginHelper.Handle(handler.SubdomainDictDelete)) // 删除自定义字典
	api.GET("/tool/subdomain/ignores", ginHelper.Handle(handler.SubdomainIgnoreList))         // 忽略名单
	api.POST("/tool/subdomain/ignore", ginHelper.Handle(handler.SubdomainIgnore))             // 加入忽略
	api.POST("/tool/subdomain/unignore", ginHelper.Handle(handler.SubdomainUnignore))         // 移出忽略
	api.POST("/tool/subdomain/delete/:taskId", ginHelper.Handle(handler.SubdomainDelete))     // 删除历史
	api.POST("/tool/subdomain/clear", ginHelper.Handle(handler.SubdomainClear))               // 清空历史

	// CC 压测预演（低强度、自动停止）
	api.GET("/ccpreflight/meta", ginHelper.Handle(handler.CCPreflightMetaInfo))
	api.POST("/ccpreflight/start", ginHelper.Handle(handler.CCPreflightStart))
	api.GET("/ccpreflight/status/:jobId", ginHelper.Handle(handler.CCPreflightStatus))
	api.POST("/ccpreflight/stop/:jobId", ginHelper.Handle(handler.CCPreflightStop))
	api.GET("/ccpreflight/runs", ginHelper.Handle(handler.CCPreflightRunList))
	api.GET("/ccpreflight/run/:runId", ginHelper.Handle(handler.CCPreflightRunGet))
	api.POST("/ccpreflight/run/del/:runId", ginHelper.Handle(handler.CCPreflightRunDelete))
	api.POST("/ccpreflight/runs/clear", ginHelper.Handle(handler.CCPreflightRunClear))

	// Nmap 深度扫描（本机/探针）
	api.POST("/tool/nmap/scan", ginHelper.Handle(handler.NmapStart))            // 启动深度扫描
	api.GET("/tool/nmap/result", ginHelper.Handle(handler.NmapStatus))          // 状态/结果（?id=）
	api.GET("/tool/nmap/capability", ginHelper.Handle(handler.NmapCapability))  // 各节点 nmap 可用性
	api.POST("/tool/nmap/cancel", ginHelper.Handle(handler.NmapCancel))         // 取消任务
	api.GET("/tool/nmap/report", ginHelper.Handle(handler.NmapReport))          // 导出报告（json/md）
	api.GET("/tool/nmap/runs", ginHelper.Handle(handler.NmapRunList))           // 历史报告
	api.POST("/tool/nmap/run/delete/:runId", ginHelper.Handle(handler.NmapRunDelete))
	api.POST("/tool/nmap/runs/clear", ginHelper.Handle(handler.NmapRunClear))

	// monitor
	api.GET("/monitor/list", ginHelper.Handle(handler.MonitorList)) // 监测器列表，在线情况
	api.POST("/monitor/reconcile/:name", ginHelper.Handle(handler.MonitorReconcile))
	api.POST("/monitor/reconcileAll", ginHelper.Handle(handler.MonitorReconcileAll))

	// requester
	api.POST("/requester/create/tab", ginHelper.Handle(handler.RequesterCreateTab))                   // 新建标签页
	api.POST("/requester/close/tab/:reqId", ginHelper.Handle(handler.RequesterCloseTab))              // 关闭标签页
	api.POST("/requester/execute", ginHelper.Handle(handler.RequesterExecute))                        // 执行请求（本机或指定探针）
	api.GET("/requester/task/:taskId", ginHelper.Handle(handler.RequesterTaskStatus))                 // 指定探针任务状态
	api.GET("/requester/data/:reqId", ginHelper.Handle(handler.RequesterGetData))                     // 标签页草稿
	api.GET("/requester/list", ginHelper.Handle(handler.RequesterList))                               // 标签页列表
	api.GET("/requester/history/list", ginHelper.Handle(handler.RequesterHistoryList))                // 请求记录列表
	api.GET("/requester/history/get/:recordId", ginHelper.Handle(handler.RequesterHistoryGet))        // 请求记录详情
	api.POST("/requester/history/open/:recordId", ginHelper.Handle(handler.RequesterHistoryOpen))     // 记录恢复为新标签
	api.POST("/requester/history/delete/:recordId", ginHelper.Handle(handler.RequesterHistoryDelete)) // 删除记录
	api.POST("/requester/history/clear", ginHelper.Handle(handler.RequesterHistoryClear))             // 清空记录
	api.GET("/requester/saved/list", ginHelper.Handle(handler.RequesterSavedList))                    // 保存请求列表
	api.GET("/requester/saved/folders", ginHelper.Handle(handler.RequesterSavedFolders))              // 保存请求目录
	api.GET("/requester/saved/get/:savedId", ginHelper.Handle(handler.RequesterSavedGet))             // 保存请求详情
	api.POST("/requester/saved/save", ginHelper.Handle(handler.RequesterSavedSave))                   // 新增/更新保存请求
	api.POST("/requester/saved/delete/:savedId", ginHelper.Handle(handler.RequesterSavedDelete))      // 删除保存请求
	api.POST("/requester/saved/open/:savedId", ginHelper.Handle(handler.RequesterSavedOpen))          // 打开保存请求
	api.GET("/requester/dir/creat", ginHelper.Handle(handler.RequesterDirCreat))                      // 目录-暂未实现
	api.GET("/requester/dir/list", ginHelper.Handle(handler.RequesterDirList))                        // 目录-暂未实现
	api.GET("/requester/dir/join", ginHelper.Handle(handler.RequesterDirJoin))                        // 目录-暂未实现
	api.POST("/requester/global/header", ginHelper.Handle(handler.RequesterGlobalHeaderSet))          // 设置全局Header
	api.GET("/requester/global/header", ginHelper.Handle(handler.RequesterGlobalHeaderGet))           // 获取全局Header
	api.POST("/requester/global/header/del", ginHelper.Handle(handler.RequesterGlobalHeaderDel))      // 删除指定Header

	// api test（接口测试）
	api.GET("/apitest/meta", ginHelper.Handle(handler.APITestMetaInfo))                           // 枚举与说明
	api.GET("/apitest/collections", ginHelper.Handle(handler.APITestCollectionList))              // 集合列表
	api.POST("/apitest/collection/add", ginHelper.Handle(handler.APITestCollectionAdd))           // 新建集合
	api.GET("/apitest/collection/:colId", ginHelper.Handle(handler.APITestCollectionGet))         // 集合详情
	api.POST("/apitest/collection/edit/:colId", ginHelper.Handle(handler.APITestCollectionEdit))  // 编辑集合
	api.POST("/apitest/collection/del/:colId", ginHelper.Handle(handler.APITestCollectionDelete)) // 删除集合（含用例与报告）
	api.GET("/apitest/cases/:colId", ginHelper.Handle(handler.APITestCaseList))                   // 用例列表
	api.GET("/apitest/case/:colId/:caseId", ginHelper.Handle(handler.APITestCaseGet))             // 用例详情
	api.POST("/apitest/case/save/:colId", ginHelper.Handle(handler.APITestCaseSave))              // 新增/保存用例
	api.POST("/apitest/case/del/:colId/:caseId", ginHelper.Handle(handler.APITestCaseDelete))     // 删除用例
	api.POST("/apitest/run/collection/:colId", ginHelper.Handle(handler.APITestRunCollection))    // 批量执行集合
	api.POST("/apitest/run/case/:colId/:caseId", ginHelper.Handle(handler.APITestRunCase))        // 执行单个用例
	api.GET("/apitest/runs/:colId", ginHelper.Handle(handler.APITestRunList))                     // 运行记录列表
	api.GET("/apitest/run/:colId/:runId", ginHelper.Handle(handler.APITestRunGet))                // 运行报告详情
	api.POST("/apitest/run/del/:colId/:runId", ginHelper.Handle(handler.APITestRunDelete))        // 删除报告
	api.POST("/apitest/run/clear/:colId", ginHelper.Handle(handler.APITestRunClear))              // 清空报告

	// stress test（压力测试）
	api.GET("/stress/meta", ginHelper.Handle(handler.StressTestMetaInfo))             // 参数上限与枚举
	api.POST("/stress/start", ginHelper.Handle(handler.StressTestStart))              // 启动压测
	api.GET("/stress/status/:jobId", ginHelper.Handle(handler.StressTestStatus))      // 实时进度 / 已结束报告
	api.POST("/stress/stop/:jobId", ginHelper.Handle(handler.StressTestStop))         // 停止压测
	api.GET("/stress/runs", ginHelper.Handle(handler.StressTestRunList))              // 历史摘要
	api.GET("/stress/run/:runId", ginHelper.Handle(handler.StressTestRunGet))         // 报告详情
	api.POST("/stress/run/del/:runId", ginHelper.Handle(handler.StressTestRunDelete)) // 删除报告
	api.POST("/stress/runs/clear", ginHelper.Handle(handler.StressTestRunClear))      // 清空报告

	// penetration test（渗透测试）
	api.GET("/pentest/meta", ginHelper.Handle(handler.PenTestMetaInfo))             // 检查项与限制
	api.POST("/pentest/start", ginHelper.Handle(handler.PenTestStart))              // 启动扫描
	api.GET("/pentest/status/:jobId", ginHelper.Handle(handler.PenTestStatus))      // 实时进度 / 已结束报告
	api.POST("/pentest/stop/:jobId", ginHelper.Handle(handler.PenTestStop))         // 停止扫描
	api.GET("/pentest/runs", ginHelper.Handle(handler.PenTestRunList))              // 历史摘要
	api.GET("/pentest/run/:runId", ginHelper.Handle(handler.PenTestRunGet))         // 报告详情
	api.GET("/pentest/export/:runId", ginHelper.Handle(handler.PenTestRunExport))   // 导出报告（md/json）
	api.POST("/pentest/run/del/:runId", ginHelper.Handle(handler.PenTestRunDelete)) // 删除报告
	api.POST("/pentest/runs/clear", ginHelper.Handle(handler.PenTestRunClear))      // 清空报告

}

func Data() {
	// 提供监测器获取数据。
	// 探针必须携带 X-Monitor-Token（值为 connSecret/dataToken），
	// 否则任何人都能通过 /data 拉走全部站点配置与 URL 池。
	data := Router.Group("/data").Use(DataAuth())
	data.GET("/allUrl/:hostId", ginHelper.Handle(handler.WebsiteAllUrl))             // 获取网站下的所有url
	data.GET("/all/website", ginHelper.Handle(handler.AllWebsite))                   // 获取所有需要监测的网站
	data.GET("/website/point/:hostId", ginHelper.Handle(handler.WebsitePointList))   // 获取网站监测点
	data.GET("/website/:hostId", ginHelper.Handle(handler.GetWebsiteData))           // 获取指定网站信息
	data.GET("/requester/task/:taskId", ginHelper.Handle(handler.RequesterTaskData)) // 探针拉取请求器任务
	data.POST("/requester/result", ginHelper.Handle(handler.RequesterTaskResult))    // 探针回传请求器结果
	data.GET("/portscan/task/:taskId", ginHelper.Handle(handler.PortScanTaskData))   // 探针拉取端口扫描任务
	data.POST("/portscan/result", ginHelper.Handle(handler.PortScanTaskResult))      // 探针回传端口扫描结果
	data.GET("/nmap/task/:taskId", ginHelper.Handle(handler.NmapTaskData))           // 探针拉取 Nmap 任务
	data.POST("/nmap/result", ginHelper.Handle(handler.NmapTaskResult))               // 探针回传 Nmap 结果
	data.GET("/macscan/task/:taskId", ginHelper.Handle(handler.MacScanTaskData))     // 探针拉取 MAC 扫描任务
	data.POST("/macscan/result", ginHelper.Handle(handler.MacScanTaskResult))        // 探针回传 MAC 扫描结果
	data.GET("/icmp/task/:taskId", ginHelper.Handle(handler.IcmpScanTaskData))       // 探针拉取 ICMP 扫描任务
	data.POST("/icmp/result", ginHelper.Handle(handler.IcmpScanTaskResult))          // 探针回传 ICMP 扫描结果
	data.GET("/wwwscan/task/:taskId", ginHelper.Handle(handler.WwwScanTaskData))     // 探针拉取 WWW 服务扫描任务
	data.POST("/wwwscan/result", ginHelper.Handle(handler.WwwScanTaskResult))        // 探针回传 WWW 服务扫描结果
	data.GET("/stress/task/:taskId", ginHelper.Handle(handler.StressRemoteTaskData)) // 探针拉取压测任务
	data.POST("/stress/result", ginHelper.Handle(handler.StressRemoteTaskResult))    // 探针回传压测结果
	data.GET("/pentest/task/:taskId", ginHelper.Handle(handler.PenRemoteTaskData))   // 探针拉取渗透任务
	data.POST("/pentest/result", ginHelper.Handle(handler.PenRemoteTaskResult))      // 探针回传渗透结果

	// 探针配置对账上报
	data.POST("/reconcile", ginHelper.Handle(handler.ProbeReconcileReport))
}

// DataAuth 校验探针访问 /data 的共享口令。
// 口令来自 app.yaml 的 dataToken，未配置时复用 connSecret。
func DataAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 只接受 header，避免口令出现在访问日志/浏览器历史里
		token := c.GetHeader("X-Monitor-Token")
		if !auth.VerifyDataToken(token) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code": 403,
				"msg":  "数据接口鉴权失败，请检查探针 connSecret/dataToken 配置",
			})
			return
		}
		c.Next()
	}
}

func Test() {
	// 调试接口会触发通知等副作用，必须要求登录
	test := Router.Group("/test").Use(AuthAPI())
	test.GET("/NoticeUpdateWebsite", ginHelper.Handle(handler.NoticeUpdateWebsiteTest))
	test.GET("/NoticeUpdateWebsiteAllUrl", ginHelper.Handle(handler.NoticeUpdateWebsiteAllUrlTest))
	test.GET("/NoticeUpdateWebsitePoint", ginHelper.Handle(handler.NoticeUpdateWebsitePointTest))
}

// OriginGuard 校验非幂等请求的来源，阻断跨站请求伪造。
// 浏览器跨站 POST 一定带 Origin；同站请求 Origin 与 Host 一致。
// 不带 Origin/Referer 的请求（curl、探针、脚本）放行，由登录态把守。
func OriginGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}

		origin := c.GetHeader("Origin")
		if origin == "" {
			origin = c.GetHeader("Referer")
		}
		if origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, c.Request.Host) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"code": 403,
					"msg":  "跨站请求被拒绝",
				})
				return
			}
		}
		c.Next()
	}
}

// splitProxyList 解析逗号分隔的代理 IP 列表。
func splitProxyList(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// yamlConf 读取 app.yaml 的字符串配置。
func yamlConf(key string) string {
	v, err := conf.YamlGetString(key)
	if err != nil {
		return ""
	}
	return v
}

// validSession 校验请求携带的会话 cookie。
func validSession(c *gin.Context) bool {
	token, _ := c.Cookie(constname.UserToken)
	_, err := auth.Parse(token)
	return err == nil
}

// AuthPG 页面鉴权：未登录跳转登录页。
func AuthPG() gin.HandlerFunc {
	return func(c *gin.Context) {
		if validSession(c) {
			c.Next()
			return
		}

		c.Redirect(http.StatusFound, "/")
		c.Abort()
		return
	}
}

// AuthAPI 接口鉴权：未登录返回 403。
func AuthAPI() gin.HandlerFunc {
	return func(c *gin.Context) {
		if validSession(c) {
			c.Next()
			return
		}

		ginHelper.AuthErrorOut(c)
		c.Abort()
		return
	}
}
