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

* \[ok] 增加AI测试覆盖
* \[ok] 完成AI测评优化， p0,p1,p2
* \[ok] 提升代码阅读性：增加注释，冗余方法精简，超长方法优化
* \[ok] 在线工具 IP属地已失效需要重构
* \[ok] 在线工具 DNS查询已失效需要重构
* \[ok] 实现接口测试
* \[ok] 实现压力测试
* \[ok] 实现渗透测试
* \[ok] 在线工具 IPC备案已失效需要重构
* \[ok] 新增webhook通知（全局 + 站点级，报警/恢复事件 POST JSON）
* \[ok] 迭代请求器:  指定 monitor 请求, 请求记录, 保存请求 增删改查
* \[ok] 手动测试与AI测试
* \[] 修改bug



bug:

```



* &#x20;  备案号提取不到：https://www.ecosmos.vip/cn

源站备案信息位置:  <a href="https://beian.miit.gov.cn/" target="\_blank" data-v-9cc586ca="">蜀ICP备2023038354号-2</a>



* &#x20;测试webhook没反应，因为是有能设定 get,post,  能设定 body

比如  输入 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=5f68881b-8c36-4a17-8eca-35be3d36d738 点击测试webhook没反应

但是实测: curl -X POST "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=5f68881b-8c36-4a17-8eca-35be3d36d738" \\

&#x20; -H "Content-Type: application/json" \\

&#x20; -d '{

&#x20;   "msgtype": "text",

&#x20;   "text": {

&#x20;     "content": "Hello 企业微信群机器人"

&#x20;   }

&#x20; }'

是有反应的



* &#x20;监控日志告警的日志需要更多信息， 比如  2026-12-09 17:34:53Alert Random · 404 · 146ms · 请求失败，状态码:404  需要显示 Random  是哪个url 



* &#x20;如果首页站点列表上有告警并且显示的告警数量，点击数量的位置应该跳转到报警页面筛选出并展示当前站点的告警信息



* &#x20;在请求器页面，请求器下面的那个 “+新建请求” 按钮UI要统一，现在看起来不统一并且很丑， 有黑色包边边框不好看



* 接口测试页面， 下面那个 "新建用例" 按钮 UI要统一，现在看起来不统一并且很丑， 有黑色包边边框不好看



* &#x20;在线工具 IP 属地 查询如果是带 http/https  导致查询不出结果，如: https://www.ecosmos.vip

&#x20;

* &#x20;在线工具  DNS 查询 支持自行管理 DNS节点可以自行添加删除



* &#x20;在线工具 ping  带 http/https会失败  如:  https://www.ecosmos.vip



* &#x20;UI页面上没看到能设置 IP属地 3方SDK 的地方； 需求出处是 如需更高精度可在「IP 属地设置」里改用阿里云/腾讯云/百度云或自建 HTTP 接口。 这个需求



```





\## v0.0.6

* \[] 采集的url 支持删除，同时增加一个按钮重新采集, 点击后会显示一个采集中
* \[] 压力测试出现了错误，支持能看到错误日志的信息
* \[] 渗透测试支持导出测试结果
* \[] 在进行压力测试的时候会影响站点的监测，会出现很多监测报警信息，因为并发压力导请求站点会出现一些情况，看看有没有很好的方案能做到压测的时候不影响站点的监测
* \[] 新增在线工具  tcp|udp端口扫描  （支持指定monitor来执行）
* \[] 新增在线工具  半开扫描（TCP SYN）  （支持指定monitor来执行）
* \[] 新增在线工具   MAC地址扫描  （支持指定monitor来执行）
* \[] 手动测试与AI测试
* \[] 修改bug



\## v0.0.7

* \[] 新增在线工具   ICMP扫描  （支持指定monitor来执行）
* \[] 新增在线工具  WWW服务扫描  （支持指定monitor来执行）
* \[] 手动测试与AI测试
* \[] 修改bug



\## v0.0.8

* \[] 渗透测试 -  黑盒（Black Box）渗透
* \[] 渗透测试 - 漏洞扫描
* \[] 渗透测试 - 网络协议与活跃主机发现
* \[] 渗透测试 - http 报文攻击方式
* \[] 渗透测试 - 设备指纹探测
* \[] 全网扫码站点
* \[] 手动测试与AI测试
* \[] 修改bug



* \## v0.1.1   大版本，基础核心功能已经完成，接下来深入实战
* \[] 多测试，多总结，迭代需求列在下面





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
例如：正常的上传路径是“http://www.xxx.com/net op/upload/01.jpg”，但黑客可使用“\\\\\\\\\\\\\\\\0”来构造filepath为“http://www.xxx.com.cn/netop.asp \\\\\\\\\\\\\\\\0/01.jpg”，
这样当服务器接收filepath数据时，就会简单地看到“netop.asp”后面的“\\\\\\\\\\\\\\\\0”后，认为filepath数据到此就结束了，此时上传文件就被保存为www.xxx.com.cn/netop.asp。
利用这个上传漏洞就可以上传ASP木马，再连接上传的网页，进而控制整个网站系统了。


5. SYN攻击利器HGod；  SYN-Killer是由国人编写的一款基于SYN攻击程序的代表作品； 


6.  网络协议与活跃主机发现技术。▯ 基于ARP协议的活跃主机发现技术。▯ 基于ICMP协议的活跃主机发现技术。▯ 基于TCP协议的活跃主机发现技术。
▯ 基于UDP协议的活跃主机发现技术。▯ 基于SCTP协议的活跃主机发现技术。


7. http 报文攻击方式
这里有个有意思的事情，我在查询http报文资料的时候，发现有一种攻击方法，称之为slow header和 slow post，这里来解释下是什么意思。
slow header：表示客户端连接到服务器后，通过慢速度发送数据，但是一直不发送\\\\\\\\\\\\\\\\r\\\\\\\\\\\\\\\\n\\\\\\\\\\\\\\\\r\\\\\\\\\\\\\\\\n，服务器一直在接收，所以始终占着服务器连接，当该种连接过多时，会导致服务器连接数满，从而不能接收新的请求。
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

