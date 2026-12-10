# website-monitor 项目长期记忆

## 项目形态
- 网站监测平台，单仓库两个**独立 Go module**：`master`（Web 管理端 + UDP 服务端，18888/18889）、`monitor`（探针客户端）。无 go.work。
- 技术栈：Gin + Go html/template（定界符 `{[ ]}`）+ Vue3/ ECharts / Bootstrap（CDN 引入）；存储为 **BoltDB 单文件** `master/data.db`；日志按 `log/<hostID>_<YYYYMMDD>.log` 落地，行内 `|` 分隔 19 字段。
- 分布式通信：`github.com/mangenotwork/udp_comm v0.0.1`（自研 UDP 应用层协议，包头 1+7+7 字节，DES-ECB + gzip，data 建议 <533 字节）。
- master 与 monitor 之间是**双通道**：UDP 做通知/拉取/上报，HTTP `/data/*` 做配置下发；`/data` 组无鉴权。

## 代码分层
- master: `routers`(路由+JWT/CSRF 中间件) → `handler`(参数解析与输出) → `dao`(BoltDB 封装 + 采集工具) → `entity`；`business`(定时扫描 Collect、告警规则)；`udpServer`(接收 monitor 上报)；`builtin`(master 内置监测器)。
- monitor: `business`(内存 sync.Map 存网站/URL/监测点 + 每秒 tick 计频监测) → `handler`(UDP 通知/Get 回调)。
- master 通过 `replace website-monitor/monitor => ../monitor` 复用 monitor 的 `business`/`handler`；构建 master 需要同级 monitor 目录。`builtinMonitor` 默认 true，内置探针 clientName=`builtin`、日志名=`内置探针`；外部探针在线时通过 `monitorBusiness.MonitorEnabled` 自动暂停，全部离线后接管。

## 已知关键问题（迭代优先候选）
1. `dao/db.go` 每次 Get/Set/Delete 都 `bolt.Open` + `Close`，且 `GetDBConn()` 复用并关闭共享 `DB.Conn`，并发下有文件锁阻塞与竞态风险。
2. `WebsiteList` 调 `dao.GetClientList()`，对每个 monitor 同步 UDP Get（ipAddr/osInfo，各 1s 超时）→ 面板加载慢的主因。
3. `master/business/scan.go`：`go func(){ dao.Scan(v.Host,...) }()` 闭包捕获循环变量（module go 1.19，无 loopvar 语义）；`% scan.ScanRate` 为 0 时除零 panic。
4. `dao/whois.go` 已修：`net.DialTimeout` 失败直接返回空串，不再对 nil conn 调 Write；输入统一经 `dao.NormalizeDomain` 规范化（去协议/端口/路径），`rootDomain` 取 eTLD+1。
5. `dao/monitor_log.go ReadLog`：`os.Open` 失败后仍 `defer f.Close()`，f 为 nil → panic。
6. monitor `PingActive` 已改为读取 `PingTime`（<=0 时回退 1000ms）；`request()` 已改原生 net/http，固定 30s 超时（仍无站点级 timeout 配置）。
7. monitor 复用同一个 `mLog` 对象，Random/Point 阶段未重置 `UriCode/UriMs`；错误分支误写 `ContrastUriCode=0`。
8. monitor `Business()` 在单 goroutine 顺序执行，慢站点会阻塞所有站点。
9. `dao/alert.go` 的 `AlertTimeInfoMap` 无淘汰机制；`GetAtWebsite` 为 O(n*m) 双层遍历。
10. 安全问题：`app.yaml` 明文账号密码；`/data/*` 无鉴权；DES-ECB 强度不足。

## 迭代约定
- 改动前先确认范围；DAO 沿用 interface + `NewXxx()` 返回风格；保持日志行 19 字段格式兼容（master 解析依赖）。
- 两个 module 需分别 `go build ./...` 验证（已验证均通过，Go 1.25 工具链）。

## 存储与性能约定（2026-11-27）
- `dao.DB` 是**单连接**：`Init()` 打开一次并建桶，`Get/Set/Delete` 内部走 `DB.View/Update`；**禁止**再引入 per-call `bolt.Open/Close` 或 `GetDBConn`（已删除）。`DB.Conn` 只在 `Init/Close` 修改。
- 同一 `data.db` 不能被两个 master 进程同时打开（Bolt 独占文件锁，第二个会 5s 超时 panic），这是预期行为。
- 探针列表分两档：`GetClientList()` 纯内存、无 UDP（首页用）；`GetClientListDetail()` 才拉 IP/OS，且只对在线节点串行（探针页用 `?detail=1`）。
- **udp_comm v0.0.1 的 `GetAtIP` 不能并发**：`ID64()` 每次新建 IdWorker，同毫秒 ID 冲突，实测 4 并发 3 超时/响应错配；所有 UDP Get 必须串行。
- 前端依赖全部本地化：`static/js/vue.global.prod.js`（170KB）在 `__js__.html` 引入；ECharts 1MB 由 `public.js` 的 `loadECharts()` 在打开站点抽屉时按需加载，不进首屏；clipboard/tippy/popper 已不再引用。
- 报警分页（2026-11-27）：`/api/alert/list` 支持 `page/size/seg/host/kw`，返回 `list/count/hasMore/unread/counts/hosts`；首页 `size=5`，报警页 `size=100` 下拉加载；`size` 不传返回全部（兼容）。`entity.AlertData.AlertType` 为后加字段，老数据由 `dao.alertTypeOf()` 按 Msg 推断。
- 报警页批量操作（v0.0.4）：表格复选框 + 常驻批量条（已读/删除/取消）；`POST /api/alert/batch/read|del` 参数 `{ids}`，DAO 用单事务 `ReadBatch`/`DelBatch`，删除同时维护 `AlertWebsiteTable` 索引。
- `/api/alert/all/read` 单事务批量已读；`ReadAll` 不要改回逐条 `DB.Set`（会触发 N 次 fsync）。
- 日志读取：`ReadLog` 按 32KB 块从文件尾倒读 300 行，不要改回逐字节 Seek；`LogList/LogListDay/DeleteLog` 用 `filepath.Glob(host_*.log)`，不要 Walk 整个 log 目录。
- 探针详情 `GetClientListDetail` 有 5 分钟缓存（失败 30s）+ 2s 总预算，单次 Get 800ms；`GetClientList` 仍是纯内存轻量列表。
- `/api/website/chart` 支持 `start/end/granularity` 区间聚合，返回 `{list, stat, start, end, granularity, days}`；兼容旧 `day` 参数；单次最多 366 天，桶内取最大值，统计基于全量样本（p95 为 10ms 直方图近似）。
- 站点抽屉图表默认“时”（当前 1 小时/原始采样），周=近7天/小时、天=当天/原始、月=近30天/天、年=近365天/月；自定义日期按跨度自动选粒度；`chartSeq` 防止旧请求覆盖新结果。
- 图表 API 的 `start/end` 同时支持日期与 `YYYY-MM-DD HH:mm:ss` 精确时间；前端 `chartStartAt/chartEndAt` 用于“时”预设，日期输入用于自定义按天范围。
- 全局已有 `gin-contrib/gzip`（`Router.Use(gzip.Gzip(...))`），不要再加压缩中间件，会双重压缩。
- 站点列表报警数用 `GetAllWebsiteAlertCounts()` 一次读全表，不要退回每站点一次 DB 读。
- monitor 的 `request()` **不要改回 gathertool**：它读 Body 时会忽略 `io.ErrUnexpectedEOF`，截断响应会被误判为正常；回归测试见 `monitor/business/request_test.go`。
- 站点配置变更（Edit）必须 `NoticeUpdateWebsite(hostID)` 通知探针重拉，否则探针内存里的 `WebsiteSlowResponseTime` 等仍是旧值；`Edit` 已加，写表错误也不要再被覆盖。
- 扫描 URL 必须用 `url.ResolveReference` 解析（协议相对 `//host`、根相对 `/path`、相对路径），不能直接拼 `host + href`；历史 `site//otherHost/path` 由 `CleanWebsiteUrls`/`CleanAllWebsiteUrls` 清洗。随机 URI 池排除首页与 `BadLink`。
- 慢响应报警消息格式：`响应时间超过设置的报警时间(%dms)，响应时间:%dms`，阈值直接写在消息里。

## 前端架构（2026-11-26 UI 改版后）
- 样式唯一入口 `static/css/theme.css`（Bootstrap 先加载，再覆盖）；`page.css` 已不再引用。设计 token 用 CSS 变量，`html[data-accent]` 支持靛蓝/青绿/石墨，`html[data-density]` 支持舒适/紧凑，偏好存 localStorage。
- 布局：`__header__.html` 同时输出 `.sidebar` + `.topbar` + 确认框/遮罩；页面用 `<main class="viewport">`。图标是 `__header__` 顶部的 SVG sprite（`#i-*`），不再依赖 `SVG` 模板函数（旧弹窗仍可用）。
- 公共 JS：`public.js` 提供 `UI`（toast/抽屉/确认框/强调色/徽标/时间格式化）与 `newSiteDetail()`、`newAlertDetail()`；页面 JS 只保留业务方法。
- 详情统一右侧抽屉（`section/site_drawer.html`、`section/alert_drawer.html`），Bootstrap 仅用于弹窗与下拉；弹窗 z-index 1080 高于抽屉 1070。
- 页面：`/home` 面板、`/sites` 站点（新增）、`/monitor` 探针、`/alert` 报警、`/tool` 左导航工具、`/requester` 三区请求器。
- 密度：`theme.css` 顶部 `--d-*` 令牌成对定义（`:root` 舒适 / `html[data-density="compact"]` 紧凑），覆盖页面留白、行高、表头、卡片、列表项、抽屉、表单、图表高度；改密度只需改这两组值。
- 版本展示：`app.yaml` 的 `app.version` / `app.runType` 由 `handler.ginH` 注入 `.Version` / `.RunType`，`MasterVersion` 仅作兜底；不要再硬编码 "dev"。
- 弹窗：Bootstrap 尺寸类（`modal-lg`/`modal-xl`）必须写在 `.modal-dialog`，写到外层 `.modal` 会通过 `max-width` 压缩 fixed 容器导致弹窗靠左；统一定义 `.modal-dialog` + `.modal-wide` + `modal-dialog-centered`。
- KPI 卡片：四个 `.stat` 是 `<a>`，分别指向 `/sites`、`/sites?seg=monitoring`、`/sites?seg=alert`、`/alert?seg=unread`；两个列表页从 URL 读取 `seg` 并做白名单校验。
- 注意：Bootstrap 的 `.alert` 会污染自定义 `.status.alert`（padding/margin 撑高行），状态修饰类统一用 `danger`，不要用 `alert`。
- 注意：Vue 3 in-DOM 模板会压缩静态换行，静态代码块用 `<br>`；抽屉变量名必须与页面 data 对齐（统一 `site` / `alertDetail`）。
- 注意：模板里调用 data 内的嵌套对象方法必须写括号（`@click="webSite.addSubmit()"`），否则 `this` 指向根组件；`AddWebSite` 已用 `Vue.reactive` 包裹，方法内部统一引用 `AddWebSite`。
- 全局计数：`/api/nav/counts` 返回 `sites/unread/probeOnline/probeTotal`，`public.js` 在 DOMContentLoaded 统一初始化侧栏/顶栏徽标；新增页面不要各自重复实现。
- `public.js`：`UI.copy` 有 HTTP 内网 `execCommand` 兜底；抽屉有 focus trap 与关闭焦点恢复；Bootstrap 弹窗打开时 ESC/Tab 不操作底层抽屉；`/` 快捷键在抽屉/弹窗内禁用。
- 站点/报警语义：“监测中”已统一改为“正常”（state=1）；报警“超时”分段实际包含慢响应，标签为“超时/慢响应”。
- 请求器历史通过 `/api/requester/history/open/:reqId` 重新加入标签；`closeTab` 关闭当前标签会自动切相邻标签。


## 监控准确性/指标/多探针（2026-12-02）
- 探针日志新格式：`...|MonitorAddr|{metrics JSON}|ClientIP|`；master `ToMonitorLogObj` 需按第 19 字段是否 `{` 兼容旧/新格式。metrics 含 dns/connect/tls/ttfb/total/size/redirects/certDays/tlsVersion。
- 站点当前状态在 `WebsiteStatusTable`（key `hostID|probe`），`WebsiteList` 用 `dao.SiteState` 聚合，不再用历史 alertCount 决定 state；无新鲜样本=0。
- Health 报警连续失败阈值 `WebsiteSlowResponseCount`，`OpenHealthAlert` 站点级去重；Random/Point/Probe 走 `ShouldEmitSecondaryAlert` 10 分钟冷却；恢复产生 recovery 报警。
- `entity.Website.MonitorProbes` 逗号分隔指定探针；monitor `Assigned` 过滤，内置探针 `DisableAssignmentFilter=true` 加载全部并按站点兜底（指定外部在线则让出）。
- 请求超时 10s，超时/连接错误/5xx 重试一次；`businessWorkers=64` 限制并发；Ping/对照组失败不阻断 Health。
- 不要对仓库跑 `gofmt -w .`，会改到无关文件；只格式化本次修改文件。

## 等待探针卡死修复（2026-12-03）
- 复现：探针与 master 同时启动（或宿主机重启）时，master HTTP 尚未就绪，monitor 的 `GetWebsiteAll` 单次失败后**永不重试**；探针进程仍在 UDP 在线表里，内置探针看到「外部在线」就永久让出，所有站点停在「等待探针」且没有任何站点请求；停掉 monitor 后内置探针接管才恢复。
- monitor：`StartWebsiteAllLoader` 后台加载站点配置，失败按 1s→2s→…→30s 封顶退避重试直到成功；`AnalysisBody` 校验 `code!=0` 与 `data==null`，失败返回 error，避免把错误响应当成空配置把本地站点清空。通知重拉也走同一入口。
- builtin：让出条件从「外部探针在线」改为「该站点最近一次 Health 上报仍新鲜」（`2*monitorRate+30`，最少 60s）。外部探针在线但从未上报/上报过期时内置探针兜底；显式指定 builtin 时始终执行；显式指定外部探针时只看被指定的探针。
- dao 新增内存表 `lastHealthReport`（key `hostID|probe`，重启清空），`UpdateHealthStatus` 记录、`LastHealthReport` 读取；不落库，避免热路径读 Bolt。
- 测试：`monitor/business/loader_test.go`、`master/builtin/builtin_test.go`、`master/dao/monitor_status_test.go`。E2E：monitor 先启动 6s → master 后启动 → 探针重试成功并上报 `node2`；内置开启 + 外部探针 `masterHTTP` 指向死端口（在线但不报）→ 内置探针持续上报。

## 前端 ECharts/Vue 响应式与创建弹窗（2026-12-03）
- **ECharts 实例禁止存进 Vue 响应式 data**：`this.chart = echarts.init(...)` 会被 Vue 3 包成 Proxy，之后 `resize()`/第二次 `setOption()` 必报 `Cannot read properties of undefined (reading 'getAxis'/'type')`。必须 `this.chart = Vue.markRaw(echarts.init(...))`；`setOption` 与 resize 加 try/catch，失败时 dispose 并清 `chart`/`_wmHoverBound`，不能影响页面其他交互。
- 复现环境：jsdom@24 + `@napi-rs/canvas`（把 `HTMLCanvasElement.prototype.getContext` 指到 napi canvas）可以真实跑 ECharts；打开站点抽屉后 dispatch `resize` 即可复现，markRaw 后消失。jsdom 必须用 `http` 取带 `sign` cookie 的 HTML 再 `new JSDOM(html,{url,...})`，`JSDOM.fromURL` 的 cookie 行为不稳定。
- 创建弹窗统一走 `AddWebSite.openModal()`：先 `UI.closeDrawers()`（抽屉/遮罩开着时点击容易落空）、重置 `busy`、再 `bootstrap.Modal.show()`；所有 `data-bs-toggle="modal"` 按钮已改 `@click="webSite.openModal()"`。
- `addSubmit` 在请求前 toast「正在校验站点可访问性，请稍候…」；`Utils.AjaxGet/AjaxPost` 统一 `timeout: 40000`，避免请求悬挂时按钮看起来没反应。
- 前端缓存：模板在 master 启动时 `LoadHTMLGlob`，改模板必须重启 master；静态 JS 的 `?v={[ .TimeStamp ]}` 是进程启动时间，重启后自然破缓存，仍建议强刷。

## Webhook 通知（v0.0.5，2026-12-04）
- 全局配置存 `WebhookTable` 的 `webhook_conf`（`entity.Webhook{url,open}`），API `/api/webhook/info|conf|test`；UI 在「邮件与通知」弹窗里（`Mail.webhook`，页面 `mail.getInfo()` 会顺带 `getWebhook()`）。
- 站点级配置是 `entity.Website.WebhookURL`（JSON `webhookUrl`），创建/编辑接口都会校验并落库；旧数据没有该字段等价于空 → 用全局。
- 触发：`dao.AddAlert` / `AddRecoveryAlert` 落库后调用 `NotifyWebhook(alert, "alert"/"recovery")`，**所有报警类型**（含 probe/ssl）都推送；先读站点级 URL，非空则只发站点地址（scope=site），否则全局开启时发全局（scope=global），都没有则跳过。
- 发送：`WebhookPayload` POST JSON，header `X-WM-Event`；异步队列 256 + 4 worker + 10s 超时，`SendSync/SendTest` 用于测试接口；连续失败只记日志，不重试。
- SSRF：`CheckWebhookTarget` = 格式校验 + `CheckURLAllowed`，默认禁止回环/内网/云元数据，内网接收端需 `allowPrivateTargets: true`；重定向逐跳校验（最多 5 次）。站点级 URL 在 `analysisWebsiteAddParam` 里校验，全局在 `webhookDao.Check`。
- 测试：`master/dao/webhook_test.go` 覆盖格式/SSRF/配置/发送/站点优先/报警与恢复触发；E2E 验证 `/api/webhook/*` 与真实接收端，jsdom 验证全局弹窗与站点创建/编辑回填。

## 接口测试（v0.0.5，2026-12-07）
- 页面 `/test/api` 已从占位页改为「集合→用例→断言/提取→执行→报告」；API 全部在 `/api/apitest/*`，实现细节见 `2026-12-07.md`。
- 存储：`apitest_collection_table` / `apitest_case_table` / `apitest_run_table`；用例与报告 key 为 `collectionID|id`，每集合保留 20 份报告；集合的 `CaseCount` 与 `LastRun*` 在 DAO 事务里维护。
- 执行引擎 `master/apitest`：变量 `{{name}}`、精简 JSONPath、状态码/耗时/JSON/Header/Body 断言、JSON/Header/正则/Cookie 提取、批量/单用例执行；HTTP 走 `dao.SafeRequest`（SSRF/TLS/2MB/超时限制，超时 1-60s）。
- 默认断言：没有启用断言时要求状态码 2xx；状态码可写 `2xx` 与 `200,201,204`；隐式变量只有 `baseURL`（不要再加大小写别名）。
- 前端注意：`apitest.go` 不能命名为 `api_test.go`；运行前有未保存修改会先保存；报告页可切换历史并删除/清空。
- 评审修复：集合级 Header 也展开变量；执行请求无客户端 40s 超时；`RunAdd` 只在开始时间不早于摘要时更新；`CollectionSave` 事务内保留统计；响应头/请求值/用例数均有上限；断言变量缺失在执行前报错。

## 压力测试（v0.0.5，2026-12-07）
- 页面 `/test/stress` 从占位改为 **master 本机**异步压测（尚未分发到探针）；API 在 `/api/stress/*`，实现细节见 `2026-12-07.md`。
- 存储：`stress_test_run_table`，全局保留 50 份报告；报告含配置快照、秒级时间轴、状态码/错误分布、1ms 直方图分位值。
- 引擎 `master/stress`：并发 worker、持续时间、QPS 限速（≤1000）、爬坡、最大请求数；SSRF 只在启动时校验一次；不跟随 3xx；支持 Strict TLS / InsecureTLS；响应体最多读 64KB。
- 任务管理：内存 `Manager` 最多同时 2 个任务，结束回调写 BoltDB；状态接口在内存任务被清理后回落到数据库报告；报告 RPS 按实际耗时计算，不足 1 秒按 1 秒计。
- 前端注意：启动/停止通过轮询 1s 刷新；历史可回看/删除/清空；配置存 localStorage；`liveJobRunning` 用于按钮禁用，`liveRunning` 用于“当前实时视图”判断。

## 渗透测试（v0.0.5，2026-12-07）
- 页面 `/test/penetration`：已授权目标的非破坏性安全自查；API `/api/pentest/*`；实现细节见 `2026-12-07.md`。
- 存储：`pentest_run_table`，保留 50 份；报告含 evidence/CWE/置信度/修复建议，不保存完整响应体。
- 引擎 `master/pentest`：SQLi（引号报错签名 + `1=1/1=2` 长度差异）、XSS 标记反射、有限敏感路径、安全头/Cookie、CORS、OPTIONS 方法；仅 GET、前 12 个参数、默认 5 req/s、最多 300 请求、5 分钟上限、不跟随跳转。
- 安全：服务端强制 `confirmAuthorized`；只做检测不利用；SQLi 不含 UNION/堆叠/SLEEP；不做目录爆破；状态接口支持重启后回落 DB。
- 前端注意：授权确认不持久化；`phase` 在停止/异常时可能是 done，界面以 status 为准。

## 请求器（v0.0.5，2026-12-08）
- 页面 `/requester` 重做：可指定**在线探针**执行请求（`monitor` 为空=master 本机）；API `/api/requester/*`，细节见 `2026-12-08.md`。
- 执行器 `monitor/requester`（master 与探针共用）：任意方法 + JSON/form-data/x-www-form-urlencoded/XML/text，超时 1-60s，2MB 响应截断。
- 指定探针：master 内存任务 `master/reqtask`，UDP notice label `requester` 只发任务 ID；探针从 `/data/requester/task/:id` 拉配置、执行并 POST `/data/requester/result` 回传（需 dataToken，内置探针也注册了该通知）。
- 存储：`Request_Table`=执行记录（每次一条）、`RequestDraft_Table`=标签草稿、`RequestSaved_Table`=保存请求（目录/名称/备注/配置，支持增删改查）。
- 前端注意：左侧「历史/保存」切换；保存请求被删后要清理 `savedId`，否则再保存会报“不存在”；远程执行靠 `/api/requester/task/:taskId` 轮询。

## DNS 查询（v0.0.5，2026-12-08）
- `master/dnsx` 是自研轻量 DNS 客户端（自建报文、UDP→TCP、1.5s 单查询超时），**不要**改回 `net.Resolver`：旧实现读超时不可控，26 台并发要 40s，撞前端超时被误判为“功能失效”。
- 服务器列表默认 17 台实测可用；`app.yaml` 的 `dnsServers: ["ip|名称"]` 可覆盖（≤30，非法跳过，全错回退默认），工具页「检测服务器」调 `/api/tool/dns/check` 做体检。
- 整页预算 8s：预算耗尽把未返回的服务器标「整体查询超时」，已完成的照常展示；本机解析走系统解析器并置顶。
- `/api/tool/nsLookUp/all` 返回 `status/message/aaaa/cnameChain`，前端按 status 显示 可用/超时/失败，兼容旧数据无 status 时按 ips 推断。

## IP 属地（v0.0.5，2026-12-08）
- 旧实现依赖 `https://www.ip.cn/api/index`，该接口已被劫持/失效（重定向到 127.0.0.1），导致工具页与站点采集 IP 属地全空。
- 内置 `third_party/ipgeo-sdk`（模块 `github.com/ipgeo/ipgeo-sdk`，master `replace` 引用）+ `master/iploc/data/ipgeo.ipdb`（`go:embed`，数据 **2026.12.08**）；不要移除 replace，否则 master 构建失败。
- `master/iploc` 统一入口：默认离线，可切 aliyun(appcode)/tencent(key)/baidu(ak)/custom HTTP；URL 模板 `{ip}`+密钥占位符、GET/POST、JSON 路径或纯文本；失败自动回退离线并标注。
- DAO：配置存 `MasterConfTable. iploc_conf`（密钥 AES-GCM 加密，页面掩码）；结果缓存 `ip_loc_table`（旧 `ip_table` 兼容）；`InitIPLoc` 后台预热离线库（首次解析约 2-3s）。
- 公网 IP 发现多接口回退（ipinfo → ip-api → ip.cn → ipify）只取 IP；探针只上报 IP，属地由 master 解析（`GetClientListDetail` 覆盖 PublicIPAddr）。
- 页面：工具页 IP 区块结构化展示 + 「IP 属地设置」弹窗（预设/测试/原始响应/保存即时生效）。
- 离线库更新：替换 `master/iploc/data/ipgeo.ipdb` + 改 `iploc.OfflineDataVersion` + 重新编译，建议半年到一年一次。

## ICP 备案号提取（v0.0.5，2026-12-09）
- 旧的第三方备案查询（beianx.cn）有反爬且解析被注释掉，接口直接返回“暂未实现”；现改为**网页公示信息提取**（不访问工信部系统，不做核验）。
- `master/icp`：https 首页 → http 首页 → 深度模式抓 about/contact 等 24 个常见路径（并发 2）；页面预算浅层 6s/深度 12s，单页 6s，2MB 上限。
- 定位：备案链接父容器 → footer/bottom/copyright/icp 容器 → 末尾 1500 字符 → 全文；正则覆盖 ICP备/ICP证/公网安备/数字+-N 兜底（省份字符集补全）。
- 清洗：全角转半角、去零宽、压缩空白、补“号”/省份；同一主号的“无后缀/有后缀”合并保留最完整；主展示优先级 ICP备案 > 许可证 > 公安备案。
- 同时提取 公司/联系人/电话/邮箱/地址（footer 优先、整页兜底），页面主展示备案号、其余为辅。
- 接口 `GET /api/tool/icp?host=&deep=1`；工具名已改为「ICP备案号提取」；`dao.GetICP`（浅层）供站点信息采集复用。
- 边界：图片/纯 JS 渲染的备案号抓不到；联系方式是启发式提取，需人工复核。
## Webhook（v0.0.5，2026-12-10）
- 群机器人（企业微信/钉钉/飞书）对格式错误仍返回 **HTTP 200**，只在 body 里给 `errcode`/`code`；只看状态码会“假成功”。`dao/webhook.go` 现在会识别 `errcode/code/StatusCode!=0`、`success/ok=false` 并回传原始响应。
- 配置支持 `method`(GET/POST/PUT/PATCH)、`contentType`、`header`(map)、`body`(模板)；占位符 `{msg}/{title}/{content}/{event}/{host}/{alertType}/{uri}/{uriCode}/{date}/{monitorName}`，插入 JSON 自动转义；`body` 为空走旧默认 JSON。
- 厂商模板在 `entity.WebhookPresets()`，页面下拉一键填充；`GET /api/webhook/preset` 暴露给前端。
- 站点级 Webhook 只覆盖 URL，方法/头/模板取全局（不勾选“开启全局”也生效）。
- **坑**：`public.js` 的 `Mail` 必须是 `Vue.reactive({...})`，否则方法内 `self.xxx=` 不触发刷新（模板不更新）。其它模块同理。
- 真实企业微信 webhook 已实测通过（errcode 0）。
- **坑（2026-12-10 修复）**：省份字符集最初只有需求给的 33 个简称，站点写“蜀ICP备…”（四川）就整条漏掉；现改为**省份前缀可选**并补充 蜀/黔/滇/秦/陇 等别名，遇到不认识的省份写法也不会整条丢。
- 输入带路径（如 `https://www.ecosmos.vip/cn`）必须原样保留，不能截成根路径；深度抓取在子路径站点上会先试 `/cn/about` 再回退 `/about`。
- 公司名不能用“第一个命中”：页面常见客户 logo 墙与“XX运营中心”干扰，按 后缀权重（有限公司最高、中心最低）+ 是否紧邻版权/备案号 + 名称长度 打分；地址正则的省市前缀要可选（`深圳市南山区…` 不带“省”），多分支地址去重后用“；”连接。
- 抓取台账要回填每页命中的备案号（`markPageICP`），否则页面列表只显示“已抓取”。

## 日志展示（2026-12-10）
- 站点抽屉日志行必须渲染 mLog.Uri：Random/Point 显示完整 URL，Health 显示「站点首页」；只显示 UriType 会让人不知道是哪条页面出错（sites.js 的 logUri）。
- 后端一直保留 Uri（日志 strList[5]、AlertData.Uri、Webhook payload uri），排障时先确认前端是否渲染，不要以为数据丢了。

## 面板→报警页跳转（2026-12-10）
- 首页站点列表的「报警 N 条」是 `a.alert-cell-link`（整格可点），href 与 `alertsOfSite()` 都指向 `/alert?host=<hostID>`；报警页读 `host` 参数并按 HostId 过滤（`dao.AlertFilter.Host`）。
- 报警页顶部有 `.filter-chip`（`hostFilterHost` + `clearHostFilter`）提示当前筛选站点，别删掉，否则用户会以为“没筛选”。
- 排障顺序：先看 `/api/alert/list?host=<id>` 是否只返回该站点 → 再看 href/点击是否被外层 `@click` 吞掉。

## 按钮样式（2026-12-10）
- `.panel-foot` 同时用于 `<a>`（查看全部）与 `<button>`（新建请求/新建用例）；button 必须显式 `border:0; background:transparent; appearance:none`，否则浏览器给 2px 3D 黑边 + `buttonface` 灰底。
- 新增动作用 `.panel-foot.action`（`--accent` 文字/图标，hover `--accent-soft`），请求器与接口测试保持一致。
- 不要用全局 `button:not(...)` 兜底清边框，容易误伤 Bootstrap；在组件级声明。
- 沙箱内 Chrome/Edge headless 起不来（mojo 命名管道被拒），视觉验证只能用 jsdom 读 computed style。

## IP 属地工具输入归一（2026-12-10）
- `https://www.ecosmos.vip` 之前查不出来：`iploc.normalizeIP` 不认 URL，直接丢给 DNS 解析必然失败。现由 `iploc.NormalizeTarget` 统一去协议/端口/路径/查询串，`normalizeIP` 是其别名，`resolveHost` 入口再兜底一次。
- 支持：`https://host/path`、`host:port`、`[IPv6]:port`、纯域名、纯 IP；域名转小写、去尾点。

### 追加：域名解析不能只靠系统 DNS
- `resolveHost` = 系统解析器（2s）→ 公共 DNS 回退（`dnsx.LoadServers()`，前 6 台/单台 1.5s/总 4s，拿到第一个 A 就取消其余）。
  否则在 DNS 被劫持/系统解析器异常的机器上会误报“无法解析该域名”。
- `dnsServersFn` 可注入，便于用假 UDP DNS 单测回退；`iploc` 依赖 `master/dnsx` 不构成环。
- 缓存键用 `iploc.NormalizeTarget` 的结果（域名/URL 再额外存一份）；`Service.Test` 同样支持域名/URL。
- 工具页结果面板新增「查询 IP」行，展示归一化后真正查询的 IP（输入域名/URL 时很有用）。
- **改 Markdown 必须用 ReadAllText + 精确替换**：`ReadAllLines`+按行号改写+`WriteAllLines` 曾把 TODOLIST 截断丢 76 行（用 `git checkout` 恢复后重做）。改完务必 `git diff --stat` 核对。

## Ping 工具输入归一（2026-12-10）
- 工具页 Ping 只能吃 IP（`gt.Ping` 是 `net.Dial("ip4:icmp", ip)`）：`dao.Ping` 现在先用 `iploc.ResolveTarget` 归一化+解析，返回 `PingOut{target,ip,list,error}`；IPv6 明确提示不支持。
- 前端 Ping 面板显示「目标 / 实际探测 IP / 可达 N/4」，失败给原因条；不要直接把 `result[6]` 当数组用（已改成 `.list`）。

## 「IP 属地设置」入口（2026-12-10）
- 入口不能只放在结果面板（依赖 hasResult 会看不到）：工具页 IP 工具输入框右侧常驻按钮 + 右上角菜单「IP 属地设置」→ `/tool?ipset=1` 自动打开弹窗。
- `tool.js` `mounted` 读 `ipset=1` 自动选中 IP 工具并 `openIPLocModal()`；弹窗模板只挂在 tool 页，别在其它页面直接复用。

## 侧边栏 IP 属地配置入口（2026-12-10）
- 侧边栏「IP 属地配置」= `side-foot .nav-item`（在「邮件与通知」下面）：`href=/tool?ipset=1` + `onclick="return UI.openIPLocSettings()"`。
- `UI.openIPLocSettings()`：有 `#ipLocModal` 就直接弹窗并返回 false，否则回退 href 跳工具页；工具页 `tool.js` 的 `ipset=1` 逻辑负责选中 IP 工具并打开弹窗。
