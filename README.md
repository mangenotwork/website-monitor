# website-monitor

自托管的网站监测平台：**一个 master 管理端 + 多个 monitor 探针**，从不同机器/地域对站点做黑盒拨测，
把响应时间、状态码、证书、DNS 等结果按天留存并可视化，异常时通过邮件或 Webhook 报警；同时内置一整套常用的网站诊断工具。

探针不只是采样器：请求器、端口扫描、MAC 扫描、压测、渗透测试都能**下发到指定探针（可多选）执行**再由 master 汇总，
所以同一套配置既能从多个网络视角看站点，也能从多个出口发起压力与安全检查。

![管理面板：KPI、站点列表、最新报警与探针在线情况](./_doc/_img/wm_home.png)

![探针页：节点在线状态、公网 IP 与属地、系统信息](./_doc/_img/wm_m.png)

![在线工具：TDK、DNS、证书、Whois、备案、Ping](./_doc/_img/wm_tool.png)

> 当前版本 `v0.0.7`。监测只作为客观巡查网站稳定性的手段，请勿把内置探测/渗透类工具用于未授权的目标。

> 本版亮点：压测与渗透测试支持**多探针并发执行并汇总**；在线工具新增端口扫描（多探针分片）、SYN 半开扫描、MAC 地址扫描。

## 它解决什么问题

| 常见痛点 | 这里的做法 |
| --- | --- |
| 只有本机视角，SaaS 拨测节点不能自选运营商/内网 | 探针是一个独立二进制，想装在哪台机器、哪个地域都行，一台 master 带多个节点 |
| 探针自己网络抖动，误报成站点故障 | 每轮先 `Ping` + 请求对照组；站点与对照组同时变慢时按探针网络波动处理，只记标注日志、不报警 |
| 只看得到当前状态，出问题后没法回溯 | 采样按天写成日志文件，配合时/天/周/月/年聚合图表定位 |
| 报警要靠人盯 | 状态码、超时、慢响应、证书到期、死链、TDK 缺失、外链变化都可以邮件或 Webhook 通知 |
| 排障要开一堆网站查 DNS/证书/Whois/备案 | 11 个内置在线工具，按分组直接挂在左侧侧栏，每个工具一个独立地址 |
| 单机压测/安全自查只能从一个出口发起 | 压测、渗透、端口扫描、MAC 扫描、请求器都能下发到**多个探针**并发执行，master 汇总结果 |
| 数据在别人手里，导出困难 | BoltDB 单文件 + 纯文本日志，随时打包备份/迁移，可用 Docker 部署 |

## 功能一览

**已实现**

| 能力 | 说明 |
| --- | --- |
| 站点监测 | 监测频率（≥5s）、对照组 + Ping 网络校核、Health（根 URI）/ Random（随机采集 URI）/ Point（监测点轮询） |
| 探针管理 | 多节点、在线状态与心跳（5s）、公网 IP 与属地、系统信息；**内置探针**在没有外部探针时自动接管 |
| 报警 | 状态码 400/404/5xx、请求失败、慢响应（连续 N 次）、证书到期、死链、TDK 为空、外链变化；邮件通知、全局/站点级 Webhook、已读/删除/筛选/搜索 |
| 图表与日志 | 响应时间按 时/天/周/月/年 与自定义区间聚合；按天日志（每行含 阶段 / 状态码 / 耗时 / 具体 URL / 说明）、按监测类型筛选、原始文件下载 |
| 站点信息采集 | Title/Description/Keywords/图标、DNS、IP 属地、证书、ICP 备案号与联系方式、Whois |
| 在线工具 | TDK 与图标、站点信息、IP 属地（支持 IP/域名/完整 URL，内置离线库，可切阿里云/腾讯云/百度云/自定义 HTTP 接口）、DNS 查询（A/AAAA/CNAME、多服务器对比与服务器体检）、在线 Ping、Whois、ICP备案号提取（网页公示信息，非官方核验）、SSL 证书、TCP/UDP 端口扫描（可指定在线探针，支持多探针并发分片扫描并汇总）、TCP SYN 半开扫描（Linux + root/CAP_NET_RAW）、MAC 地址扫描（局域网 ARP/邻居表发现，可指定探针执行） |
| 接口测试 | 集合 / 用例编排，BaseURL、公共 Header 与变量，JSONPath / 响应头 / 正则 / Cookie 提取，状态码 / 耗时 / JSON / Header / 响应体断言，批量执行与执行报告 |
| 压力测试 | master 本机或多探针并发（1-200，多选探针时并发按节点平分）、持续时间、目标 QPS 限速、爬坡、成功状态码；实时 RPS / 延迟分位 / 状态码 / 错误分布与错误明细（原始报错、次数、发生秒数），历史报告 |
| 渗透测试 | 已授权目标的非破坏性安全自查（可多选探针按检查项切分并发执行并合并结果）：SQL 注入错误回显/布尔差异、反射型 XSS、敏感路径、安全响应头/Cookie、CORS、HTTP 方法；报告含证据、CWE 与修复建议，支持导出 Markdown / JSON |
| 请求器 | 任意方法（GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS）+ JSON/表单/XML/text Body，可指定在线探针发起请求；请求记录与保存请求的增删改查 |
| 部署 | 源码运行、Docker / docker compose（详见 [DOCKER.md](./DOCKER.md)） |

**规划中**：运维面板（页面上是占位，见 [TODOLIST.md](./TODOLIST.md)）。

## 架构

```
                        UDP 18889：心跳 / 配置通知 / 监测结果上报
   ┌──────────────┐   ────────────────────────────────────►   ┌────────────────────────┐
   │   monitor    │                                             │         master         │
   │   探针 × N   │   ◄────────────────────────────────────   │  Web 管理端  :18888    │
   │              │     HTTP 18888：拉取站点配置 /data/*      │  BoltDB + 日志文件     │
   └──────┬───────┘                                             │  内置探针（可选）      │
          │                                                     └────────────────────────┘
          │ HTTP / ICMP 拨测
          ▼
   ┌──────────────┐
   │   目标站点   │
   └──────────────┘
```

- **master**：Web 管理界面、站点/规则/报警/请求器数据存储、监测结果落盘与聚合、报警分析、邮件与 Webhook 通知、内置探针。
- **任务下发（探针执行）**：请求器、端口扫描 / SYN 半开扫描 / MAC 扫描、压测、渗透测试都支持「指定探针执行」与多探针并发；master 只下发任务 ID，探针经 `/data` 拉取配置、执行后 HTTP 回传，master 汇总结果。
- **monitor**：按 master 下发的配置在本地执行监测（HTTP + ICMP），把结果通过 UDP 上报；部署在多个地域/运营商就是多地域监测。压测、渗透、端口/MAC 扫描的执行引擎放在 `monitor/`，与 master 本机共用同一份实现，保证两端判定口径一致。
- **请求器**：master 与探针共用 `monitor/requester` 执行器；指定探针时 master 只下发任务 ID，探针经 `/data` 拉取配置并回传结果。
- **monitor**：按 master 下发的配置在本地执行监测（HTTP + ICMP），把结果通过 UDP 上报；部署在多个地域/运营商就是多地域监测。
- **内置探针**：master 内部以 `clientName=builtin` 起一个探针，外部探针全部离线时自动接管，避免单机部署时没有数据。
- 两个应用是两个独立 Go module，master 通过 `replace website-monitor/monitor => ../monitor` 复用 monitor 的监测逻辑，因此**构建 master 需要同仓库的 monitor 目录**；另外 master 通过 `replace github.com/ipgeo/ipgeo-sdk => ../third_party/ipgeo-sdk` 使用内置 IP 离线库，同样需要该目录（数据已 `embed` 进二进制）。

## 快速开始

**环境要求**：

- 能出网：master 与探针都要能访问被监测站点（80/443）以及 DNS（53）、Whois（43）等端口；
- 端口：`18888/tcp` 供浏览器访问，`18889/udp` 供探针连接，两者都要能从客户端/探针访问到；
- 权限：探针做 ICMP 探测需要原始套接字（Linux 上以 root 运行，或放开 ping socket）；磁盘只需写 `data.db` 与日志目录。

### 方式一：Docker（推荐）

```bash
docker compose up -d --build
# 管理端 http://<宿主机IP>:18888 ，默认账号 admin / 123
```

- 一条命令同时启动 master 与 monitor，数据（`data.db` 与监测日志）在命名卷 `master-data` 中，容器重建不丢。
- 账号密码、通信口令、端口用环境变量注入；探针可多副本、可跨主机：

  ```bash
  docker compose up -d --scale monitor=3
  ```

- 端口映射、多地域探针、挂载自定义配置、升级与排错，见 [DOCKER.md](./DOCKER.md)。

### 方式二：源码运行

需要 Go 1.19+（开发与验证使用 1.25）；master 依赖同仓库的 `monitor` 与 `third_party/ipgeo-sdk`，两个应用分别构建：

```bash
# master：Web 管理端 + UDP 服务端
cd master
go build -o master .
./master

# monitor：探针，可放到其它机器
cd monitor
go build -o monitor .
./monitor
```

默认监听 `18888/tcp`（HTTP）与 `18889/udp`（探针通信），账号、端口、通信口令都在
[`master/conf/app.yaml`](./master/conf/app.yaml) 里；探针配置在 [`monitor/conf/app.yaml`](./monitor/conf/app.yaml)。

### 接入探针

在探针机器上把地址指向 master，然后直接启动：

```yaml
# monitor/conf/app.yaml
master: <master-ip>:18889        # UDP：通知与上报
masterHTTP: http://<master-ip>:18888  # HTTP：拉取站点配置
clientName: node1                # ≤7 个字符，多节点唯一
connCode: qwert                  # 必须与 master 一致
connSecret: abc123!@             # 必须与 master 一致
```

```bash
./monitor
```

启动后自动注册并拉取站点列表，无需在 master 上操作；「探针」页可以看到在线状态、公网 IP、属地与系统信息。
**注意**：`18889/udp` 要能从探针访问到 master（安全组/防火墙放行），UDP 不能走 HTTP 反向代理。

## 使用流程

1. **登录** → 「面板」：监测站点数、正常数、报警站点数、未读报警，以及站点/报警/探针三块概览。
2. **创建监测** → 「站点」→「创建监测」：填站点地址、监测频率、对照组与 Ping 阈值、慢响应阈值、证书到期天数；创建前会校验状态码，创建后立即采集一次站点信息并下发给在线探针。
3. **确认探针** → 什么都不做也可以（内置探针接管）；要真实多地域数据就按上面「接入探针」部署 monitor。
4. **配置通知** → 左下角「邮件与通知」：可配 SMTP 邮件，也可配全局 Webhook。Webhook 支持 `GET/POST/PUT/PATCH`、自定义请求头与请求体模板，内置企业微信 / 钉钉 / 飞书 / Slack 模板，选模板后填地址即可「测试」并看到接收端原始响应；站点级 Webhook 在站点的「监测设置」里单独填 URL（方法/请求头/模板沿用全局配置，留空 URL 用全局）。
5. **日常** → 面板站点列表里点「报警 N 条」（或状态列的「报警 N」）直接跳到「报警」页并自动按该站点筛选，顶部「站点：xxx」提示条可一键清除；「站点」抽屉看响应曲线、监测点、采集 URL 与最近 300 条日志（采集 URL 支持单条删除与「重新采集」，按钮会显示「采集中」）；「在线工具」做临时排查（IP 属地默认走内置离线库，可在工具页「IP 属地设置」切换阿里云/腾讯云/百度云/自定义 HTTP 接口并先测试后保存）。
6. **接口回归** → 「接口测试」：新建集合（填 BaseURL、公共 Header 与变量）→ 新建用例（方法/URL/Header/Query/Body）→ 配置断言与变量提取 → 「运行本用例」或「执行集合」，报告里看每条断言的实际值与响应体。

   - 相对地址会拼到集合的 BaseURL；`{{变量名}}` 可用于 URL、Header、Query 与 Body，上一个用例提取的变量（如登录 token）可供后续用例使用。
   - 没有配置断言时默认按状态码 2xx 判定；状态码支持 `200`、`2xx`、`200,201,204`。
   - 集合执行默认不中断，可在执行记录里逐条回看；每个集合保留最近 20 次报告。
7. **压测** → 「压力测试」：填目标 URL 与 Header/Query/Body，设置并发、持续秒数、单请求超时，可选目标 QPS、爬坡与总请求上限 → 「开始压测」看实时 RPS / 延迟分位 / 状态码 / 错误分布，可随时停止。

   - **执行节点**可选 `master 本机` 或 `指定探针`：多选探针时，并发 / QPS / 总请求上限按节点数**平分**，各节点同时压测，master 汇总为一份报告（总请求、成功/失败/错误、状态码与错误分类累加，RPS 相加，平均耗时按请求数加权）。
   - 默认不跟随 3xx 跳转，成功状态码默认 2xx（可写 `200` / `200,201,204`）。
   - 请求失败（连接/超时/TLS）计入 Errors，收到响应但状态码不符合期望计入 Failed；报告保留最近 50 份。
   - 错误不只有分类计数：报告会保留最近 50 类错误明细（原始错误信息、出现次数、发生秒数），实时进度与历史报告里都能查看。
   - 压测期间会**自动静默监测报警**：master 内置探针（与压测共享本机资源）与压测目标站点的报警不写入报警表、不发邮件/Webhook，日志里标注「压测期间…不参与报警」；其他站点与外部探针照常报警。
   - 默认禁止回环/内网目标（与请求器共用 SSRF 策略）；本机或内网压测需在 `app.yaml` 设置 `allowPrivateTargets: true`。探针执行时由 master 在创建任务前做同样的校验。
   - 仅对**已授权**目标压测；master 本机带宽、CPU 与目标服务承受能力都要纳入考虑。
8. **安全自查** → 「渗透测试」：勾选“已获得目标授权”，填带查询参数的 URL（可配 Cookie/Authorization 做登录态自查）→ 选择 SQLi、XSS、敏感路径、响应头、CORS、HTTP 方法等检查项 → 「开始扫描」看实时发现与历史报告。

   - **执行节点**可选 `master 本机` 或 `指定探针`：多选探针时检查项按节点**轮转切分**（各节点并发扫描、合起来覆盖全部检查项），master 汇总时按「标题 + URL + 参数 + 类别」去重并标注来源节点。
   - 只做**非破坏性检测**：SQLi 仅追加引号观察报错/布尔差异，不做数据提取、堆叠查询、SLEEP；XSS 只看标记是否被原样反射；敏感路径是有限列表，不做目录爆破。
   - 默认 5 请求/秒、最多 300 个请求，单次扫描最长 5 分钟；结果需要人工复核，扫描可能被 WAF/IDS 记录。
   - 报告支持导出 **Markdown**（便于阅读归档）或 **JSON**（便于程序处理），历史报告列表里也能单条导出。
9. **接口调试/回归** → 「请求器」：可指定由某个在线探针发起请求（模拟该节点网络视角），每次执行保存为一条请求记录；「保存」可把请求配置存下来，支持目录、备注、另存、打开与删除。

页面与完整使用说明也在系统内的 **「使用说明」页（`/instructions`）**。

## 配置

`master/conf/app.yaml` 关键项：

| 配置 | 默认值 | 说明 |
| --- | --- | --- |
| `httpServer.prod` | `18888` | Web 与接口端口 |
| `udpServer.prod` | `18889` | 探针通信端口 |
| `user` | `admin / 123` | 登录账号，可配多个；**上线前务必修改** |
| `jwt.secret` / `jwt.expire` | `website-monitor` / `86400` | 登录态签名密钥与有效期（秒） |
| `logPath` | `./log/` | 监测日志目录（按天切分，注意结尾斜杠） |
| `connCode` / `connSecret` | `qwert` / `abc123!@` | 与探针的 UDP 通信口令，两端必须一致 |
| `builtinMonitor` | `true` | 是否启用 master 内置探针 |
| `dnsServers` | 内置列表 | 在线工具「DNS 查询」使用的公共 DNS，每项 `ip|名称`；留空用默认列表，改完可在工具页点「检测服务器」验证 |

`monitor/conf/app.yaml`：`master`、`masterHTTP`、`clientName`、`connCode`、`connSecret` 五项。
Docker 部署时这些都可以用环境变量覆盖，变量表见 [DOCKER.md](./DOCKER.md#配置)。

## 数据与存储

```
data.db                            # BoltDB：站点、报警规则、报警、请求器（记录/保存请求）、接口测试、压力测试、渗透测试、邮件与 Webhook 配置
log/<hostID>_<YYYYMMDD>.log        # 监测日志，按站点 + 天切分（logPath 可配）
```

- BoltDB 是**单进程独占**文件锁：同一个 `data.db` 只能被一个 master 打开，不要起多个实例共用数据目录。
- 备份：停掉 master 后打包 `data.db` 与 `log/` 即可；Docker 部署可直接
  `docker compose exec master tar czf - -C /app/data . > wm-data.tar.gz`。
- 日志目前不会自动清理，按需删除历史文件或加定时任务。

## 目录结构

```
master/          # 管理端：routers → handler → dao → entity，business（采集）、udpServer、builtin（内置探针）
master/apitest/  # 接口测试执行引擎：变量替换、JSONPath、断言、变量提取、批量执行
master/runtask/  # 压测/渗透「探针执行」任务注册表（master 下发、探针回传、多节点汇总）
master/reqtask/  # 请求器「指定探针执行」的内存任务（master 下发、探针回传）
master/porttask/ # 端口扫描「本机/指定探针执行」的内存任务（状态与结果轮询）
master/mactask/  # MAC 地址扫描「本机/指定探针执行」的内存任务
master/stressguard/ # 压测期间的监测误报静默（影响窗口 + 目标站点识别）
master/dnsx/     # 轻量 DNS 客户端（UDP/TCP、超时控制），供在线工具与站点采集使用
master/iploc/    # IP 属地：内置离线库（数据 2026.12，随二进制分发）+ 可配置 HTTP 接口
master/icp/      # ICP 备案号提取：首页/栏目页抓取 + 页脚定位 + 正则规范化 + 联系方式提取
third_party/ipgeo-sdk/ # 内置 IP 离线库读取 SDK（零第三方依赖，来源见其 README/ NOTICE）
monitor/         # 探针：business（监测循环与远程任务）、handler（通知/查询回调）
monitor/stress/  # 压力测试引擎（master 与探针共用）：并发 worker、QPS 限速、指标聚合
monitor/pentest/ # 渗透测试引擎（master 与探针共用）：SQLi/XSS/敏感路径/响应头/CORS/方法检查
monitor/stressmodel/ / pentestmodel/ # 压测/渗透数据模型（共享，master/entity 为别名）
monitor/requester/ # 请求器 HTTP 执行器（master 与探针共用）
monitor/portscan/ # TCP/UDP 端口扫描引擎，master 本机与探针共用
monitor/macscan/  # 局域网 MAC 地址扫描（TCP 探测触发 ARP + 读取系统邻居表）
docker/          # 容器入口脚本
Dockerfile       # 多阶段构建，master / monitor 两个 target
docker-compose.yml
DOCKER.md        # Docker 部署说明
design/          # UI 设计稿
_doc/            # 截图
```

## 常见问题

- **探针一直离线 / 注册不上**：检查 master 的 `18889/udp` 是否可达、两端 `connCode/connSecret` 是否一致、`clientName` 是否 ≤7 字符且与其他节点重名。
- **站点显示「等待探针」**：没有在线探针，或探针还没拉到配置；先到「探针」页确认节点在线。探针比 master HTTP 先启动时会自动重试拉取配置，稍等即可。
- **内置探针为什么不采样了**：外部探针正在持续上报该站点时它会让出；只要外部探针在线却不上报（例如没拉到配置），内置探针会兜底接管，避免站点一直停在「等待探针」。想彻底关闭就设 `builtinMonitor: false`。
- **图表/响应时间是空的**：数据来自探针上报的日志，确认探针在运行、站点已产生 Health 日志、查询时间范围内有数据。
- **DNS 查询很慢或部分服务器一直超时**：工具页会标出每台服务器的状态；长期超时的地址从 `app.yaml` 的 `dnsServers` 里删掉即可，单台失效不会阻塞整页（单台 1.5s、整页 8s 封顶）。
- **IP 属地不准 / 想换数据源**：默认用内置离线库（数据更新至 **2026 年 12 月**，随二进制分发、无需联网），「IP 属地设置」（左侧侧栏「IP 属地」、IP 工具输入框右侧按钮、右上角头像菜单，或直接打开 /tool/ip?ipset=1）可切换为阿里云/腾讯云/百度云或自定义 HTTP 接口，支持联调测试后保存即时生效；离线库建议每半年到一年重新生成一次（见 [`third_party/ipgeo-sdk/README.website-monitor.md`](./third_party/ipgeo-sdk/README.website-monitor.md)）。
- **数据在哪、怎么备份**：见上一节「数据与存储」。
- **ICP备案号提取为空**：该工具从网页**公示信息**里提取（页脚/底部/备案链接），不是工信部查询；页面用图片或 JS 渲染备案号时抓不到。可勾选「深度抓取」再抓 about/contact 等栏目页，或手动打开站点页脚核对。结果为参考，不构成官方核验。

更多排错（端口、权限、时区、升级）见 [DOCKER.md](./DOCKER.md) 与系统内「使用说明」页。

## 开发

```bash
# 在仓库根目录分别执行（master 依赖 monitor 的源码，必须同仓库）
(cd master  && go build ./... && go vet ./... && go test ./...)
(cd monitor && go build ./... && go vet ./... && go test ./...)
```

- Go 版本：`go.mod` 声明 1.19，实际使用 1.25 工具链验证。
- 前端是服务端模板（`master/views`，模板定界符 `{[ ]}`）+ 原生 JS + Vue 3，静态资源全部本地化，不依赖 CDN。
- 样式唯一入口是 `master/static/css/theme.css`，新增页面请复用其中的设计 token 与组件类。
- 改动后建议跑一遍 `go vet ./...`，并确认 `/instructions`、`/home` 等页面能正常渲染。

## 安全与注意

- 默认账号密码、`jwt.secret`、`connCode/connSecret` 都是示例值，**上线前必须修改**。
- 端口扫描 / SYN 半开扫描 / MAC 地址扫描属于网络诊断工具，**可主动访问内网/回环目标**（不套用请求器、接口测试、压测、Webhook 的 `allowPrivateTargets` SSRF 限制）；请限制登录权限并只在可信网络内使用。
- 供探针拉取配置的 `/data/*` 接口使用**共享口令**（请求头 `X-Monitor-Token`，取值为 `dataToken` 或 `connSecret`），不按单个探针身份鉴权。任何持有口令的调用方都能读取站点配置、URL 池，并可按任务 ID 拉取待执行的请求器 / 端口扫描 / MAC 扫描 / 压测 / 渗透任务；任务 ID 为随机值，但仍请把 master 部署在内网或反向代理限制来源，并定期轮换口令。
- 内置的渗透/扫描类工具仅用于**已获授权**的目标；生产环境请谨慎使用在线 Ping、扫描等功能。
- 监测是纯黑盒的：只从外部发请求、看响应，不会在目标站点安装任何组件。

## 更新记录

**v0.0.7**

- 压测 / 渗透测试支持**指定探针执行与多选探针并发**：压测并发按节点平分、渗透检查项按节点轮转切分，master 汇总为一份报告。
- 压测与渗透引擎下沉到 `monitor/`，master 本机与探针共用同一份执行逻辑。
- 在线工具新增 **TCP/UDP 端口扫描**（支持多探针并发分片与汇总）、**TCP SYN 半开扫描**（Linux + root/CAP_NET_RAW）、**MAC 地址扫描**（局域网 ARP/邻居表）。
- 端口扫描取消 200 端口上限，耗时过长只提示不阻止；扫描类工具不再套用请求器的内网 SSRF 限制。
- 压测图表支持鼠标悬停查看逐秒 RPS 与平均耗时。
- 界面：在线工具改为**左侧侧栏按分组列出、每个工具独立地址**（`/tool/tdk`、`/tool/portscan`…，分组可折叠）；右侧抽屉加宽、报警详情「监测 URI」可换行完整显示；工具页统一「扫描/查询」文案与危险操作确认。

**v0.0.6**

- 采集 URL 支持单条删除与「重新采集」（采集中状态）。
- 压测错误日志保留原始报错、次数与发生秒数；压测期间自动静默监测误报。
- 渗透测试报告支持导出 Markdown / JSON。
- 站点与对照组同时变慢时只记标注日志、不报警。

## 参与

从 2026-11-26 起由人制定架构与需求、AI 执行实现。欢迎提 Issue / PR，需求可以看 [TODOLIST.md](./TODOLIST.md)。

## License

[MIT](./LICENSE)
