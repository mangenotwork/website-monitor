#### v0.0.1

监测功能，基础页面，监测器，基础工具等

* \[ok] master 登录
* \[ok] master 邮件
* \[ok] master 设计"网站" 实体
* \[ok] 证书信息获取，dns扫描
* \[ok] IP属地获取，ipc查询
* \[ok] tool : 获取网站的T, D, K, 图标
* \[ok] tool : ip信息查询
* \[ok] tool : 查询dns
* \[ok] tool : Whois查询
* \[ok] tool : 查询备案
* \[ok] tool : 在线ping
* \[ok] tool : 获取证书
* \[ok] tool : 网站信息获取
* \[ok] master 添加网站
* \[ok] master 监测网站列表
* \[ok] master 获取网站基础信息
* \[ok] master 删除网站监测
* \[ok] master 扫描网站Url
* \[ok] master 扫描网站 css, js url
* \[ok] master 扫描网站 其他静态资源 url
* \[ok] master 定期扫描网站
* \[ok] monitor 每次启动拉一次监测任务表
* \[ok] monitor 监测网站-Host基础
* \[ok] master 监测日志存储和读取
* \[ok] master 监测点设置
* \[ok] master 通知拉取网站监测点
* \[ok] master 删除网站监测
* \[ok] master 增加网站监测 改为指定增加网站监测
* \[ok] master 删除网站监测 改为指定网站删除
* \[ok] master 修改网站监测配置 指定修改
* \[ok] master 网站扫描的Url
* \[ok] master 查看日志列表
* \[ok] master 监测图表
* \[ok] monitor 定时拉取网站的url
* \[ok] monitor 执行网站监测点监测
* \[ok] monitor 执行网站随机url监测
* \[ok] master 获取monitor在线情况
* \[ok] master 监测器列表
* \[ok] monitor 获取ip环境地址
* \[ok] monitor 获取系统信息
* \[ok] master 首页未部署监测器提示
* \[ok] master 监测器信息展示
* \[ok] master 存储所有网站监测日志
* \[ok] master 分析监测日志并产生报警
* \[ok] master 发送报警邮件通知
* \[ok] master 报警信息列表接口
* \[ok] master 报警信息列表数量接口 指定网站获取接口
* \[ok] master 报警信息列表，新增导航
* \[ok] master 首页报警信息
* \[ok] master 监测列表报警信息
* \[ok] master 报警消息删除与清空
* \[ok] master 首页网站列表查看报警消息
* \[ok] v0.0.1 测试
* \[ok] v0.0.1 改bug
* \[ok] v0.0.1 git发布  2023-10-31

#### v0.0.2

主要开发请求器功能，参考postman  apiPost

* \[ok] master 请求器实体设计
* \[ok] user agent 列表
* \[ok] master 全局开关邮件通知
* \[ok] master 导航栏 快速请求
* \[ok] master 请求器 页面设计
* \[ok] master 请求器 页面设计 几种Body界面设计
* \[ok] master 请求器 交互设计
* \[ok] master 全局Header相关接口

#### v0.0.3

主要是优化和改bug

* \[ok] 增加代码可读性
* \[ok] 代码评审和优化
* \[ok] UI界面优化 - 面板
* \[ok] UI界面优化 - 监测器
* \[ok] UI界面优化 - 监测报警
* \[ok] UI界面优化 - 请求调试
* \[ok] UI界面优化 - 工具
* \[ok] 交互逻辑优化
* \[优化] 面板数据加载很慢
* \[ok] 修改bug

#### v0.0.4

* \[ok] 支持docker部署
* \[ok] master 内置一个监测器，在没有部署检测器的情况下也能进行监测
* \[ok] 使用说明优化
* \[ok] 站点编辑页面以及交互优化
* \[ok] 报警信息交互优化
* \[ok] 提升监控的准确性和监控维度的调优
* \[ok] 手动测试与修改bug



\## v0.0.5
* \[] 增加AI测试覆盖
* \[] 完成AI测评优化， p0,p1,p2
* \[] 提升代码阅读性：增加注释，冗余方法精简，超长方法优化
* \[] 在线工具 IP属地已失效需要重构
* \[] 在线工具 DNS查询已失效需要重构
* \[] 实现接口测试
* \[] 实现压力测试
* \[] 实现渗透测试
* \[] 在线工具 IPC备案已失效需要重构
* \[] 新增webhook通知
* \[] 迭代请求器:  指定 monitor 请求, 请求记录, 保存请求 增删改查
* \[] 手动测试与AI测试
* \[] 修改bug

AI测评优化:

P0 致命:
1.
问题： JWT 实际永不过期：签发时写的是自定义 claim "Expire"，而 jwt.Parse 只认标准 exp；JWT.IsExpire() 全项目从未被调用
位置： common@v0.1.3/utils/jwt.go:29、routers/base.go:167-169、handler/page.go:63

2. 
问题：默认口令 admin/123 + 明文比较 + 零爆破防护；JWT secret 硬编码 "website-monitor"（common 库还有更弱的兜底 "mange-common"）
位置：conf/app.yaml:16-24、handler/api.go:26、common/conf/yaml.go:208

3. 
问题：/data/* 与 /test/* 两组路由完全没有鉴权
位置：routers/base.go:145-159

4. 
问题：UDP 业务 handler 在收包 goroutine 里同步执行，且库内无任何 recover
位置：udp_comm@v0.0.1/servers.go:126,147-156（无 recover）、udpServer/base.go:44-73

5. 
问题：裸 goroutine 里解引用 nil：ctx, _ := gt.Get(...) 后直接用 ctx.Resp / ctx.Req
位置：dao/website.go:317-322（website.Add 的 go func 里）、website_api.go:1049-1052（requester）

6. 
问题：Edit 可凭空创建/篡改任意站点：addWebsite 就是 DB.Set（bolt Put 即建），Edit 前不 Select 校验、不重算 HostID
位置：dao/website.go:206-224、handler/website_api.go:442-499


P1 严重

问题：邮件 SMTP 在 UDP 收包路径内同步发送，且 ACK 在 handler 之后才回
位置：dao/alert.go:593,630 → servers.go:154,156

问题：删除站点不级联：只删 5 张表，报警、AlertWebsiteTable、爬取 URL、日志文件、历史全成孤儿
位置：dao/website.go:182-204

问题：扫描在跑时删站，扫描结束把数据写回来
位置：dao/scan.go:89-96

问题：Add/Edit 写 3 张表用 3 个独立事务
位置：dao/website.go:112-132,206-224

问题：AlertAllClear 只清 AlertTable，不清 AlertWebsiteTable
位置：dao/alert.go:536-538、计数读在 :171-190

问题：清空报警不重置 MonitorStatus.AlertOpen 与冷却键
位置：alert.go:525-534 vs monitor_status.go:179-214

问题：上报协议是 | 分隔 19 字段，中间还插了一段 JSON，靠"第 18 段是否以 { 开头"猜版本，字段内零转义
位置：monitor/business/website.go:105-108、dao/monitor_log.go:139-179

问题：证书监测恰好拿不到"过期/自签"证书：未设 InsecureSkipVerify，链校验失败时 VerifyPeerCertificate 不执行 → cert == nil
位置：dao/ssl_certificate.go:29-47

问题：client.Get() 的响应体永不关闭，且每次新建 Transport
位置：dao/ssl_certificate.go:29,41

问题：dns.go ns→ms 除以 1e5（应为 1e6），三处复制粘贴
位置：dao/dns.go:37,79,124

问题：全局 *rand.Rand 被多个扫描 goroutine 并发调用
位置：dao/scan.go:351,355

问题：扫描无页数上限（MaxCount 声明了从未读），ScanDepth 无上限；每小时按站点裸起 goroutine（无并发上限、无 recover）
位置：dao/scan.go:26,108-129、business/scan.go:34-44

问题：SSRF：requester/execute、新增站点、监测点全部用用户可控 URL 直接外呼；gathertool 默认 InsecureSkipVerify: true；响应体无大小上限
位置：website_api.go:1022、dao/website.go:94、website_api.go:654、gathertool@v0.4.7/req.go:291-292

问题：邮件 Open 字段默认 false，Send() 静默 return；测试接口仍回"已发送请注意查收"
位置：entity/mail.go:10、dao/mail.go:58-62、handler/api.go:124-126


P2 中

问题：alert.set() 仍是多值存单 key 再读改写：AlertTable 与 AlertWebsiteTable 两个事务，后者是 JSON ID 列表
位置：dao/alert.go:64-85

问题：Page() 每次全表扫描 + 全量 JSON 反序列化，再内存过滤排序；GetAtWebsite 是 id×全表双层循环 O(n²)
位置：dao/alert.go:111-138,216-294,140-164

问题：保留策略仍然缺失：LogSaveDay 字段全项目零读取，日志文件与报警表无上限
位置：entity/master_conf.go:5、dao/monitor_log.go

问题：每 1 秒为每个站点起一个 goroutine，在"是否到期"之前；并发满时静默丢弃
位置：monitor/business/base.go:89-104

问题：sync.Map 整体赋值替换（AllWebsiteData = sync.Map{}），与探测循环的 Range/Store 并发无同步
位置：monitor/business/website.go:20-22、base.go:289

问题：RateItem-- 只在"拿到信号量 + CAS 成功"时递减
位置：base.go:145-168

问题：/api 只挂 AuthAPI，无 CSRF；CSRF 只保护登录页
位置：routers/base.go:36-41,66

问题：破坏性操作用 GET：删站点、清空监测点、报警已读/删除/清空、清空历史、登出
位置：routers/base.go:67,76,86,99,101,103,104,109,134	

问题：ginHelper.CsrfAuthKey = "123456789" 公开默认，csrf.Secure(false)，项目从未覆盖
位置：common@v0.1.3/ginHelper/csrf.go:17,26-28

问题：GET /api/mail/info 明文回传 SMTP 授权码；授权码明文落 data.db
位置：handler/api.go:99-107、entity/mail.go:6

问题：探针通道回退到库内置公开口令 DefaultConnectCode="c" / DefaultSecretKey="12345678"；当前配置 qwert/abc123!@ 同样弱
位置：builtin.go:60-67、udp_comm@v0.0.1/constant.go

问题：传输层 DES-ECB + 无 MAC
位置：udp_comm@v0.0.1/protocol.go:196-239

问题：生产 gin.SetMode(gin.DebugMode)，未设 SetTrustedProxies
位置：main.go:31

问题：静态/模板/日志/DB 路径全部依赖 CWD（./static、views/**/*、./log/、./data.db）
位置：routers/base.go:24,27、dao/db.go:62

问题："探针是否在工作"只看进程内存 sync.Map，重启即清零；无租约/owner
位置：dao/monitor_status.go:27,48-53、builtin.go:141-168

问题：扫描计划用"定时器相位 + (now-created)/3600 % ScanRate == 0"
位置：business/scan.go:14,34,46

问题：参数静默钳制：MonitorRate<1 直接改成 15、ScanRate<1→24、UriDepth<1→2，仍返回成功
位置：handler/website_api.go:51-83

问题：响应语义不统一：业务错误一律 HTTP 200 + code:1；404/405 也返回 200
位置：ginHelper/rw.go:182-189、handler/page.go:35-42

问题：GET /api/requester/history/creat 绑到了 RequesterHistoryDelete
位置：routers/base.go:135

问题：调试残留暴露成 API：MonitorIPAddr 串行对所有探针发 UDP 但只返回 "ok"，且 GetClientList2 缺 Servers == nil 判断
位置：handler/website_api.go:727-731、dao/udp.go:210-229

问题：空实现仍在暴露：备案 GetICP 函数体整体注释掉，只返回 {host}；requester 多个目录接口只 log.Info(c) 返回空 200
位置：dao/icp.go:10-51、website_api.go:1198-1208	

问题：无优雅退出：两个 main 都没有 signal/Shutdown
位置：master/main.go、monitor/main.go

问题：分页是"可选"：size<=0 直接返回全量；AlertWebsite/RequesterHistoryList 根本不分页
位置：dao/alert.go:277-280、website_api.go:794-809

问题：ThisFile：DeleteMonitorStatus 只在 handler 调，DAO 契约不完整；Del + handler 各发一次 NoticeDelWebsite
位置：website_api.go:265-267、dao/website.go:199-201

问题：历史记录 8 套同构类型 × 3 方法（24 个方法逐字重复），上限 >100 裁剪后再 append → 实际稳定在 101 条
位置：dao/history.go:47-53,57-204


\## v0.0.6
* \[] 新增在线工具  tcp|udp端口扫描  （支持指定monitor来执行）
* \[] 新增在线工具  半开扫描（TCP SYN）  （支持指定monitor来执行）
* \[] 新增在线工具   MAC地址扫描  （支持指定monitor来执行）
* \[] 新增在线工具   ICMP扫描  （支持指定monitor来执行）
* \[] 新增在线工具  WWW服务扫描  （支持指定monitor来执行）
* \[] 手动测试与AI测试
* \[] 修改bug



\## v0.0.7 
* \[] 渗透测试 -  黑盒（Black Box）渗透
* \[] 渗透测试 - 漏洞扫描
* \[] 渗透测试 - 网络协议与活跃主机发现
* \[] 渗透测试 - http 报文攻击方式
* \[] 渗透测试 - 设备指纹探测
* \[] 全网扫码站点
* \[] 手动测试与AI测试
* \[] 修改bug









渗透测试相关资料

```
1. 黑盒（Black Box）渗透。黑盒（Black Box）渗透测试又被称之为“zero-knowledge testing”，渗透者完全处于对目标网络系统一无所知的状态。
通常这类测试，只能通过DNS、Web、E-mail等网络对外公开提供的各种服务器进行扫描探测，从而获得公开的信息，以决定渗透的方案与步骤。


2. 漏洞扫描。通过上述的信息收集，在获得目标网络各服务器开放的服务之后，就可以对这些服务进行重点扫描，扫出其所存在的漏洞。常用的扫描工具主要有：
针对操作系统漏洞扫描的工具，包括X-Scan、ISS、Nessus、SSS、Retina等；针对Web网页服务的扫描工具，包括SQL扫描器、文件PHP包含扫描器、上传漏洞扫
描工具，以及各种专业全面的扫描系统，如AppScan、Acunetix Web Vulnerability Scanner（如图1-53所示）等；针对数据库的扫描工具，包括Shadow 
Database Scanner（如图1-54所示）、NGSSQuirreL，以及SQL空口令扫描器等。另外，许多入侵者或渗透测试人员也有自己的专用扫描器，其使用更加个性化。


3. 相关软件工具（如扫描工具X-Scan等）来收集网络系统中各个主机系统的相关信息


4. 上传漏洞扫描
例如：正常的上传路径是“http://www.xxx.com/net op/upload/01.jpg”，但黑客可使用“\\0”来构造filepath为“http://www.xxx.com.cn/netop.asp \\0/01.jpg”，
这样当服务器接收filepath数据时，就会简单地看到“netop.asp”后面的“\\0”后，认为filepath数据到此就结束了，此时上传文件就被保存为www.xxx.com.cn/netop.asp。
利用这个上传漏洞就可以上传ASP木马，再连接上传的网页，进而控制整个网站系统了。


5. SYN攻击利器HGod；  SYN-Killer是由国人编写的一款基于SYN攻击程序的代表作品； 


6.  网络协议与活跃主机发现技术。▯ 基于ARP协议的活跃主机发现技术。▯ 基于ICMP协议的活跃主机发现技术。▯ 基于TCP协议的活跃主机发现技术。
▯ 基于UDP协议的活跃主机发现技术。▯ 基于SCTP协议的活跃主机发现技术。


7. http 报文攻击方式
这里有个有意思的事情，我在查询http报文资料的时候，发现有一种攻击方法，称之为slow header和 slow post，这里来解释下是什么意思。
slow header：表示客户端连接到服务器后，通过慢速度发送数据，但是一直不发送\\r\\n\\r\\n，服务器一直在接收，所以始终占着服务器连接，当该种连接过多时，会导致服务器连接数满，从而不能接收新的请求。
slow post: 这里指的是，通过post发送数据，但是将Content-Length设置的很大，还是每次只发送很小的数据，和上述一样，当该种连接过多时候，会导致服务器连接数满，从而不能接收新的请求。

参考: https://www.cnblogs.com/NoneID/p/17513530.html


8. 信息搜索工具: Whois   nslookup命令工具  OneForAll子域名搜集工具
扫描探测工具:  Nmap  Nessus   AWVS   Dirsearch    Nikto
漏洞扫描工具：  sqlmap注入工具   
Webshell管理工具：   冰蝎    中国蚁剑    哥斯拉   
网络抓包分析工具：   Wireshark   Fiddler    tcpdump   


9. 地址扫描探测。主要利用ARP、ICMP请求目标IP或网段，通过回应消息获取目标网段中存活机器的IP地址和MAC地址，进而掌握拓扑结构。


10. 设备指纹探测。根据扫描返回的数据包匹配TCP/IP协议栈指纹来识别不同的操作系统和设备

```



