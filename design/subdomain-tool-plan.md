# 子域名探索工具（v0.0.8）方案池与选型建议

**简体中文** | [English](./subdomain-tool-plan.en.md)

> 状态：方案评审稿，**不含代码改动**。  
> 输入：你提出的 4 条路线（在线接口 / 暴力枚举 / DNS 解析 / 爬虫抓取）。  
> 输出：补充方案池、对比矩阵、推荐组合、落地形态，以及需要你拍板的问题。  
> 说明：文中提到的第三方接口/服务仅作举例，额度、可用性、条款以接入前实测为准。

## 0. 结论先行

1. **你的 4 条路线都保留**，但它们解决的不是同一件事：
   - 在线接口、爬虫偏“被动/侧路”，负责快和广；
   - 暴力枚举、DNS 解析偏“主动/正路”，负责新资产和准确性；
   - 只做被动会漏掉未被索引的新子域，只做主动会漏掉历史/内部/证书里的资产。
2. **最值得补充的 6 个方向**（按性价比排序）：
   - **CT 证书透明度的持续用法**（不只是查一次 crt.sh，而是当数据源 + 增量监控）；
   - **网页归档 / 公共爬虫**（Wayback CDX、Common Crawl、urlscan，免费且无需 key）；
   - **自有 DNS 服务商 API**（自有域名的最准来源，零误报）；
   - **平台内部数据复用**（已监测站点的证书、外链、JS、ICP、关键词）；
   - **搜索与代码托管 dork**（`site:`、GitHub/GitLab，挖内部/预发域名）；
   - **归属评分 + 子域接管检测**（把“发现了一堆域名”变成“哪些能用、哪些有风险”）。
3. **不建议 v0.0.8 就上**：ASN 大网段扫描、NSEC3 遍历、App 逆向、商业被动 DNS 全家桶。这些要么重、要么贵、要么误报/合规风险高，适合 v0.1.x。
4. **推荐 v0.0.8 做“标准档”，但分两批**：
   - 第一批 MVP：免费源 + 字典 + DNS 验证 + 爬虫 + 归档 + 结果导出；
   - 第二批增强：自有 DNS API + CT 增量 + 内部数据 + 邮件/SRV 记录 + 排列组合 + 一键纳管。

---

## 1. 你的 4 个方案：定位、优点与必须处理的坑

| 编号 | 方案 | 它真正解决什么 | 优点 | 必须处理的坑 |
|---|---|---|---|---|
| A1 | 在线接口（第三方被动 API） | 拿别人已经采集/观测到的数据 | 快、零探测、能拿到历史子域 | 免费接口不稳定/限额/要 key；数据会过期；单一来源会漏；接口失败不能拖垮整个任务 |
| A2 | 暴力枚举（字典 × DNS） | 主动发现没被索引、没进证书的子域 | 可控、可离线、可复现 | 字典决定上限；泛解析造成大量误报；DNS 限速/封 IP；耗时长；必须查 A/AAAA/CNAME 三种记录 |
| A3 | DNS 解析 | 验证候选是否真实存在 | 成本低、准确 | 只把它当“验证”会浪费它的协议层能力：权威 NS 直查、NSEC、AXFR、SRV/邮件记录都能用于发现（见 C 组） |
| A4 | 爬虫抓取 | 从页面/JS/响应里找“业务真实在用”的域名 | 零第三方依赖、能发现内部/接口域名 | JS 渲染/反爬/登录墙；只覆盖入口可达部分；要限深度/页数/体积；别把外链第三方域名当子域 |

**小结**：A1+A4 是“被动/侧路”，A2+A3 是“主动/正路”。真实覆盖率来自组合，不是单点。

---

## 2. 补充方案池

### B. 被动/侧路数据源（不发包或极少发包）

| 编号 | 方案 | 做什么 | 价值 | 坑与成本 |
|---|---|---|---|---|
| B1 | CT 证书透明度（深度用法） | 从 crt.sh / certspotter / CT 日志取证书 SAN/CN；可订阅 certstream 实时流 | 覆盖大量“只在证书里出现”的子域；可持续监控新证书 | crt.sh 常 502/慢，需重试/缓存/按 cert ID 去重；通配符证书只给 `*.example.com`，要再用字典展开 |
| B2 | 被动 DNS / 历史 DNS | SecurityTrails、VirusTotal、Farsight DNSDB、微步/奇安信等 | 能拿到已删除/已改名的历史子域 | 多数收费/限额；历史记录大量已失效，必须做存活验证 |
| B3 | 网页归档 / 公共爬虫 | Wayback CDX、Common Crawl index、urlscan.io、archive.today | 免费、无 key（CDX/CC），能拿到历史页面 URL 中的 host | 数据滞后；老页面多；CDX 结果可能巨大，要 `collapse`/过滤 host；urlscan 搜索可能要 key |
| B4 | 搜索引擎与代码托管 dork | `site:*.example.com`、Bing/Baidu/Yandex；GitHub/GitLab/grep.app/Sourcegraph 搜 CI、Dockerfile、nginx.conf、README、测试脚本 | 能挖出内部/预发域名、SaaS 配置、误提交的证书/密钥 | 搜索引擎反爬/结果不全；代码搜索要 token；可能命中别人同名项目，必须做归属判断 |
| B5 | 网络空间测绘平台 | FOFA / Quake / Hunter / ZoomEye / Shodan / Censys / BinaryEdge / Netlas | 按 domain/cert/icon/JARM 语法直接检索，覆盖广 | 基本都要 key/额度；国内外平台覆盖差异大；结果要归属过滤 |
| B6 | 指纹关联（横向扩展） | favicon mmh3、JARM、证书 SHA256/SPKI、HTTP body/title hash、Google Analytics/AdSense ID、TXT 验证令牌 | 能找到“不在证书、不在字典”的同组织资产 | 共享模板/CDN 会误报；实现成本中高；需要人工确认 |
| B7 | IP 旁站反查 | reverse IP 服务、Bing `ip:`、Shodan hostname、PTR、对 IP 直接 TLS 握手拿默认证书 SAN | 共享 IP 的虚拟主机、被遗忘的旧站 | CDN/云 IP 上旁站与目标无关，误报高；主动扫 IP 要限速 |
| B8 | ASN / WHOIS 组织维度 | 通过 ASN 找组织其他网段，再 PTR/TLS 证书反推域名；反向 WHOIS 找同注册人其他域名 | 企业自建资产（非 SaaS） | 量大、慢、容易被封；只适合深度模式；云厂商 ASN 无意义 |
| B9 | 自有 DNS 服务商 API | Cloudflare / 阿里云 / DNSPod / 腾讯云 DNS API 拉 zone 记录 | 自有域名的最准来源，零误报，含内部记录 | 需要用户授权/API key；只覆盖该 zone；key 要加密存储 |
| B10 | 平台内部数据复用 + 自建被动 DNS | 已监测站点证书、URL 采集结果、外链、JS 资源、ICP、TDK/关键词、历史 DNS 查询结果 | 独一无二、零外部依赖；可跨站点关联同一公司资产 | 需要先补数据字段（见 5.7）；隐私边界要写清；结果要去重和过期 |

**重点说明**

- **B1 的两种用法要分开**：
  - “查一次”只是 A1 的一个源；
  - “持续数据源”是把 CT 当资产监控：每日增量拉取 + certstream 实时过滤 + 新证书落库 + 差异告警。后者才是与普通子域工具拉开差距的点。
- **B3 是最便宜的高覆盖补充**：Wayback CDX 和 Common Crawl 都免费、无需 key，特别适合补“历史页面里的老域名”。注意 CDX 要限制返回量（`collapse=urlkey`、`fl=original`、按 host 过滤），Common Crawl 的 collection 名称会变，要取最新索引。
- **B9 是“自有资产”的正确姿势**：如果这个平台的主要用户是站点所有者，DNS 服务商 API 比任何爆破都准。先做 1-2 家（Cloudflare + 阿里/DNSPod），不要一次接四家。
- **B10 是平台独有优势**：现有 `WebSiteUrl` 已经有 `AllUri/ExtLink/JsLink`，`WebsiteInfo` 有证书、ICP、TDK；把这些 host 抽出来做种子，比外部接口更贴近用户真实资产。但现有证书只存了 `DNSName` 单值，没有 SAN 列表，想用历史证书反查需要先扩展字段。

### C. DNS 协议层主动技巧（A3 的深化）

| 编号 | 方案 | 做什么 | 价值 | 坑与成本 |
|---|---|---|---|---|
| C1 | DNSSEC NSEC/NSEC3 遍历 | NSEC 直接遍历链；NSEC3 预计算字典哈希后查 NSEC3 记录 | 能拿到完整 zone（目标开启 DNSSEC 且未做黑名单时） | 目标少、实现复杂；NSEC3 有盐/迭代次数；建议深度模式 |
| C2 | AXFR 区域传送 + CHAOS 版本探测 | 对权威 NS 发 `AXFR`；用 `version.bind` 识别 BIND | 配置错误时一次拿全量，成本极低 | 绝大多数拒绝；不要高频重试；成功率低，但每个域名试一次值得 |
| C3 | 权威 NS 直查 + 多视角解析 | 不问本地递归/公共缓存，直接问权威 NS；多探针/多地区/多公共 DNS 对比 | 避开缓存和 ISP 劫持；发现 split-horizon（内外网解析不同）；分布式探针可绕单 IP 限速 | 权威 NS 可能限速/封禁；要控 QPS；要处理 DNSSEC/EDNS |
| C4 | 邮件/服务发现记录衍生 | MX、SPF（`a:`/`mx:`/`include:`/`exists:`）、DMARC、DKIM selector、MTA-STS、BIMI、TLS-RPT、SRV（`_sip`/`_xmpp`/`_ldap`/`_kerberos`/`_autodiscover`/`_caldav`） | 直接暴露 `mail`、`autodiscover`、`sso`、`vpn` 等子域；多数枚举器不做 | TXT 多字符串/引号要正确解析；DKIM selector 要猜；SRV 命中率取决于目标 |
| C5 | 通配符/泛解析检测与降噪（必需） | 随机 label × N 次解析，记录返回的 IP/内容；候选与通配符一致则标记“疑似泛解析” | 决定结果能不能用 | 不同 NS/地区通配符行为不同；CDN 返回不同 IP；要比“内容指纹”而不是只比 IP |
| C6 | DoH/DoT 解析通道 + AAAA | 用 Cloudflare/Google DoH 批量解析；必须查 AAAA | 绕过本地 53 封锁；补 IPv6-only 资产 | DoH 也有 QPS 限制；国内可达性差异；只是通道，不改变发现逻辑 |

**重点说明**

- **C3 是性能与准确性的关键**：现有 `master/dnsx` 默认是“一个服务器 × 一次查询”，工具页会扇出 17 台服务器做对比。枚举不能对每个候选都扇出 17 台，否则 1 万字典会放大成 17 万次查询。正确做法是：批量用 1-2 台可信解析器 + 对命中项/不确定项用权威 NS 复核。
- **C5 必须做**：没有泛解析检测的子域工具，结果表会充满“任何名字都能解析”的假阳性。
- **C1/C2 不建议作为 v0.0.8 主线**：C2 可以作为“每个任务顺手试一次”的彩蛋；C1 实现成本高，等有明确需求再做。

### D. 应用层内容挖掘（A4 的深化）

| 编号 | 方案 | 做什么 | 价值 | 坑与成本 |
|---|---|---|---|---|
| D1 | JS/前端资产 | bundle 里的 API base、内部域名、注释、source map、第三方 SDK 配置 | 能发现 `api.`、`static.` 等真实在用的域名 | 压缩/混淆；source map 不一定有；要限体积 |
| D2 | 响应头与 well-known | CSP 的 `report-uri`/`connect-src`、CORS、`Link`、`Location`、`Alt-Svc`、`/.well-known/security.txt`、`openid-configuration`、SAML metadata、`mta-sts.txt`、`change-password` | 经常直接写着内部域名/SSO 域名 | 头部值要解析而不是字符串匹配；有些是第三方域名 |
| D3 | 站点文件与错误/重定向 | `robots.txt` 的 `Sitemap:`、`sitemap.xml`、`ads.txt`/`app-ads.txt`、`crossdomain.xml`、`humans.txt`、404/跳转页、canonical/hreflang、`dns-prefetch`/`preconnect`、HTML 注释、Swagger/OpenAPI 的 `servers` | 覆盖 `report.`、`sso.`、`api.`、`static.` 等 | 要按 host 过滤，别把第三方 CDN/广告域名收进来 |
| D4 | 移动端/App 静态分析 | APK/IPA 里的域名、API base | 补 App 独有接口域名 | 需要样本/上传/反编译，重；合规敏感；建议后续版本 |

**重点说明**

- 爬虫部分不要只抓 `<a href>`。真实高价值信息常在：`dns-prefetch/preconnect`、CSP、`security.txt`、`openid-configuration`、Swagger、HTML 注释、`sitemap`。这些是“零成本、高命中”的位置。
- 对 JS 文件要设上限（单文件 2MB、总页数/总文件数），并且只提取 host，不执行 JS。

### E. 候选生成策略（提高字典命中率）

| 编号 | 方案 | 做什么 | 价值 | 坑与成本 |
|---|---|---|---|---|
| E1 | 命名模式学习 + 排列组合 | 从已发现 label 学模式（env-service/region-env），生成 `dev-api`、`api-dev`、`api.prod`、`api1`、`api-old` 等（alterx/dnsgen 思路） | 比死字典命中率高；能发现同模式的新环境 | 组合爆炸，必须限量/预算；要去重和优先级 |
| E2 | 语义/LLM 字典生成 | 从站点标题/关键词/公司名/产品名/拼音/行业词生成候选，再拼环境/职责词 | 中文站点/品牌词效果好；可作为字典来源 | LLM 成本/幻觉；生成词要过滤长度/字符集；页面内容可能含提示注入，只能当数据、限制输出格式 |
| E3 | 递归/迭代发现 | 用已发现的子域作为新种子（尤其多级子域：`dev.api.example.com`） | 能挖到二级/三级子域 | 层级爆炸；限制深度（建议 2-3 层）与总量 |
| E4 | 云/SaaS 命名约定 | S3/OSS bucket、GitHub Pages、Vercel/Netlify、Heroku、Azure 默认域，结合 CNAME 后缀识别 | 能发现“挂在云上的”子域与接管风险 | 跨到第三方资产，归属要谨慎；只做候选/标记 |

### F. 验证、归属与产品化（不是“发现”，但决定好不好用）

| 编号 | 方案 | 做什么 | 价值 | 坑与成本 |
|---|---|---|---|---|
| F1 | 多协议存活验证 | DNS（A/AAAA/CNAME）→ TCP → TLS（证书/SAN/过期）→ HTTP（状态码/标题/Server/CDN/跳转） | 把“解析到”变成“活着、是什么” | 要限跳转/超时/体积；不要对目标造成压力 |
| F2 | 子域接管检测 | 悬空 CNAME 指向未认领的 S3/GitHub Pages/Heroku/Azure/Shopify 等；悬空 NS | 高价值风险发现 | 只标记、不利用；需要厂商指纹库；误报要人工确认 |
| F3 | 归属评分 | 同证书组织/同 favicon/同 GA/同 IP 邻居/同注册人 → 置信度；第三方 SaaS/无关旁站降权 | 解决“结果太多、不知道哪些是目标的” | 规则要可解释；共享模板/CDN 会误报 |
| F4 | 结果模型/差异/导出 | 每次任务存结果；new/alive/dead；firstSeen/lastSeen；来源；置信度；按域名 diff；CSV/XLSX 导出 | 让工具可反复用、可交付 | 存储与保留策略；敏感内部域名要控制导出 |
| F5 | 纳入监测闭环 | 勾选结果一键加站点监测；定时重扫；新增子域告警；证书监控；资产列表 | 与“网站监测”平台形成闭环，这是最大差异化 | 需要处理站点已存在/探测失败/探针选择 |
| F6 | 探针分布式 + 预算/限速 | 指定探针执行枚举（多出口 IP、多地区 DNS 视角）；每源 QPS、总请求数、时间预算、失败降级 | 提升稳定性、绕过单 IP 限速 | 探针侧要新增执行器与 `/data` 回传；任务/结果要能持久化 |

---

## 3. 对比矩阵（决策用）

图例：覆盖率 ★★★ 高 / ★★ 中 / ★ 低；成本 低/中/高；合规风险 低/中/高；阶段 1=MVP、2=标准、3=深度、4=后续。

### 3.1 你的 4 条 + B 组

| 编号 | 覆盖率 | 成本 | 依赖 | 误报 | 合规 | 阶段 |
|---|---|---|---|---|---|---|
| A1 在线接口 | ★★★（看源） | 低-中 | 免费 + key | 低 | 低 | 1 |
| A2 暴力枚举 | ★★ | 中 | 无 | 中（泛解析） | 中 | 1 |
| A3 DNS 解析/验证 | 验证类 | 低 | 无 | 低 | 低 | 1 |
| A4 爬虫 | ★★ | 中 | 无 | 低-中 | 中 | 1 |
| B1 CT 深度/增量 | ★★★ | 低-中 | 免费（key 可选） | 低 | 低 | 1（查询）/2（增量、实时） |
| B2 被动 DNS | ★★★ | 低 | 付费/key | 低-中（历史失效） | 低 | 3 |
| B3 归档/公共爬虫 | ★★ | 低 | 免费 | 低-中 | 低 | 1-2 |
| B4 搜索/代码 dork | ★★ | 低-中 | 免费 + key | 中 | 低-中 | 2 |
| B5 测绘平台 | ★★★ | 中 | 付费/key | 中 | 低-中 | 3 |
| B6 指纹关联 | ★★ | 高 | 免费/付费 | 中-高 | 低 | 3 |
| B7 IP 旁站 | ★ | 中 | 免费 + key | 高 | 中 | 3 |
| B8 ASN/WHOIS | ★★ | 高 | 免费 + 付费 | 中 | 高 | 4 |
| B9 自有 DNS API | ★★★（仅自有） | 低 | key | 极低 | 低 | 1-2 |
| B10 内部数据 | ★★ | 中 | 无 | 低 | 低 | 2 |

### 3.2 C/D/E/F 组

| 编号 | 覆盖率/作用 | 成本 | 依赖 | 误报 | 合规 | 阶段 |
|---|---|---|---|---|---|---|
| C1 NSEC/NSEC3 | ★（但完整） | 高 | 无 | 低 | 低 | 4 |
| C2 AXFR | ★ | 低 | 无 | 低 | 中 | 2-3（试一次） |
| C3 权威直查/多视角 | 提准确/速度 | 中 | 无 | 低 | 低 | 2（可并入 1） |
| C4 邮件/SRV | ★★ | 低 | 无 | 低 | 低 | 2 |
| C5 通配符检测 | 降误报（必需） | 低 | 无 | — | 低 | 1 |
| C6 DoH/AAAA | 补充通道 | 低-中 | 免费 | 低 | 低 | 2 |
| D1 JS 资产 | ★★ | 中 | 无 | 低 | 中 | 2 |
| D2 头/well-known | ★★ | 低 | 无 | 低 | 低 | 2 |
| D3 文件/错误页 | ★★ | 低 | 无 | 低 | 低 | 1-2 |
| D4 App 逆向 | ★★ | 高 | 无 | 低 | 高 | 4 |
| E1 排列组合 | ★★ | 低-中 | 无 | 中 | 低 | 2 |
| E2 LLM 字典 | ★★ | 中 | key | 中 | 低 | 3 |
| E3 递归发现 | ★★ | 低 | 无 | 中 | 低 | 2 |
| E4 云/SaaS 命名 | ★ | 低 | 无 | 中 | 低-中 | 3 |
| F1 多协议验证 | 必需 | 中 | 无 | 低 | 低 | 1 |
| F2 接管检测 | 风险发现 | 中 | 无 | 中 | 中 | 3 |
| F3 归属评分 | 降误报 | 中 | 无 | — | 低 | 2-3 |
| F4 结果/差异/导出 | 产品必需 | 低 | 无 | — | 低 | 1 |
| F5 纳管/定时/告警 | 差异化 | 中 | 无 | — | 低 | 2 |
| F6 分布式/预算 | 稳定性 | 中-高 | 无 | — | 低 | 2 |

---

## 4. 推荐组合（三档，供你选）

### 档位 A：轻量 MVP（建议 v0.0.8 第一批）

**目标：一周内能出一个“能用的子域工具”，不接付费源。**

- **A1 免费在线源**：crt.sh + certspotter + HackerTarget（失败降级、结果缓存）。
- **A2 字典枚举**：内置 small（约 1k）/ medium（约 10k）字典；并发 100-200、单查询 1.5s、总量/时长预算。
- **A3 DNS 验证**：A/AAAA/CNAME；泛解析检测；对命中项用权威 NS 复核。
- **A4 爬虫**：复用现有站点 URL 采集结果 + 抓首页/robots/sitemap/JS + 响应头/well-known。
- **B3 归档**：Wayback CDX + Common Crawl（免费）。
- **C5 通配符检测、F1 存活验证、F4 结果表/差异/CSV-XLSX 导出**。

**交付物**：`/tool/subdomain` 页面、任务进度、结果表（来源/存活/HTTP/证书/IP）、导出。  
**粗估**：3-5 人日（不含 UI 精修与测试）。

### 档位 B：标准（建议作为 v0.0.8 的目标形态）

在 A 的基础上加：

- **B1 CT 增量**：按 root 缓存、每日增量、证书 SAN 反查；
- **B9 自有 DNS API**：先接 Cloudflare + 阿里/DNSPod 其中 1-2 家；
- **B10 内部数据**：已监测站点的证书/外链/JS/ICP/关键词做种子；
- **C4 邮件/SRV 记录**、**C6 AAAA/DoH**；
- **D1/D2/D3 爬虫深化**；
- **E1 排列组合**、**E3 递归（限 2 层）**；
- **F3 归属评分**、**F5 一键纳管 + 定时重扫 + 新子域告警**；
- 可选 **F6 探针分布式**（如果确定首发就要多出口）。

**粗估**：6-10 人日。  
**建议**：如果 v0.0.8 还有 nmap、CC 压测、SQLi/XSS 等任务，优先做 A + B1/B9/B10/F5 这几项，其余放 v0.0.9/v0.1.x。

### 档位 C：深度（v0.1.x）

- **B2 商业被动 DNS**、**B4 搜索/代码 dork**、**B5 测绘平台**、**B6 指纹聚类**、**B7 IP 旁站**、**B8 ASN/WHOIS**；
- **C1 NSEC3**、**C2 AXFR**、**D4 App**、**E2 LLM 字典**、**E4 云/SaaS 命名**、**F2 子域接管**；
- **B1 实时 CT 告警**（certstream 过滤 + 新证书告警）。

**原则**：这些全部做成“开关 + key 配置”，默认关闭；没有 key/额度就不出现或灰显，避免装上一堆用不起来的源。

### 不建议现在做

- 全 ASN 网段扫描：量大、慢、容易被封，合规风险高。
- NSEC3 遍历：实现复杂，命中目标少。
- App 逆向：样本获取/反编译/版权问题重。
- 商业被动 DNS 全家桶：先用免费源验证需求，再按 key 开通。

---

## 5. 落地形态（只列设计，不写代码）

### 5.1 入口与页面

- 新工具页 `/tool/subdomain`，放在侧栏「域名与证书」组（`/tool/whois`、`/tool/icp`、`/tool/ssl` 旁边）。
- 页面分区：
  1. **目标与授权**：域名/URL 输入、规范化后的 root 域名、授权确认（主动枚举/爬虫必选）；
  2. **数据源**：卡片式开关，显示“免费/需 key/已配置/不可用”，支持单源测试；
  3. **字典与生成**：small/medium/自定义上传；排列组合开关；递归深度；最大候选数；
  4. **高级**：解析器、执行探针、并发、超时、总预算（QPS/请求数/时长）；
  5. **进度**：按源显示“完成/失败/跳过/耗时/候选数”，单源失败不阻塞；
  6. **结果表**：host、来源标签、DNS、IP、HTTP 状态/标题/Server/CDN、证书、置信度、firstSeen/lastSeen、操作（加入监测/复制/导出）；
  7. **差异页**：与上一次同 root 任务对比，new/disappeared/alive 变化；
  8. **历史任务**：列表、重跑、删除、导出。

### 5.2 后端模块

- `master/subdomain`：引擎 + 数据源适配器 + 候选生成 + 验证；
- `master/handler/subdomain.go`：参数校验、任务启动/状态/取消/导出/纳管；
- `master/dao/subdomain.go`：任务与结果落库（Bolt）；
- `master/routers`：注册 `/api/tool/subdomain/*`；
- 任务管理：可用现有 `master/scantask` 增加 `KindSubdomain`，或独立 `subdomain.TaskManager`（建议独立，因为要持久化结果与差异）。

### 5.3 数据源适配器接口（建议）

```go
// 仅示意，不落地代码
type Candidate struct {
    Host   string
    Source string
    // 可选：直接带回 DNS/HTTP 证据，减少二次查询
}

type Source interface {
    Name() string
    Passive() bool          // 是否被动源（不发包给目标）
    RequiresKey() bool
    Run(ctx context.Context, req *Request) ([]Candidate, error)
}
```

- 每个源独立超时、独立失败、独立配额；**一个源失败不能拖垮任务**。
- 源结果统一进入 `Candidate` 池，再做去重、验证、评分。
- 源健康检查：`GET /api/tool/subdomain/sources` 返回可用性/是否配置 key/最近错误；页面可“测试源”。

### 5.4 任务与预算

```go
type Budget struct {
    QPS          int           // 每秒 DNS/HTTP 请求上限
    MaxDNS       int           // DNS 查询总量
    MaxHTTP      int           // HTTP 验证总量
    MaxPages     int           // 爬虫页数
    Timeout      time.Duration // 总时长
    MaxCandidates int          // 候选上限（防排列组合爆炸）
}
```

- 默认值要保守（例如并发 100、QPS 50、总时长 10 分钟），页面可调但有上限。
- 遇到 429/403 自动降速/停止该源；不要为了覆盖率把目标打挂。

### 5.5 数据模型（建议）

```go
type SubdomainTask struct {
    ID        string
    Root      string
    Mode      string   // passive/active/full
    Sources   []string
    Wordlist  string
    Probe     string   // 空=master
    Status    string
    Progress  map[string]SourceProgress
    Counts    TaskCounts
    CreatedAt int64
    FinishedAt int64
    Error     string
}

type SubdomainHost struct {
    Root       string
    Host       string
    Sources    []string
    FirstSeen  int64
    LastSeen   int64
    DNS        DNSRecord   // A/AAAA/CNAME/MX/TXT
    IPs        []string
    HTTP       HTTPFinger  // status/title/server/cdn
    Cert       CertFinger  // subject/issuer/SAN/notAfter
    Takeover   Takeover    // provider/evidence
    Confidence int         // 0-100
    Tags       []string    // new/alive/dead/wildcard/cdn/internal
    State      string
}
```

- 表：`subdomain_task_table`、`subdomain_host_table`；host 用 `root|host` 作为 key，便于跨任务去重与 diff；任务表保留历史。
- 保留策略：任务/结果按天数清理；导出的敏感内部域名由用户自行负责。

### 5.6 API 草案

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/tool/subdomain/start` | 启动任务（root、sources、wordlist、budget、probe、confirmAuthorized） |
| GET | `/api/tool/subdomain/task/:id` | 状态/进度/计数 |
| POST | `/api/tool/subdomain/cancel/:id` | 取消 |
| GET | `/api/tool/subdomain/result?taskId=&filter=` | 结果分页/筛选 |
| GET | `/api/tool/subdomain/diff?root=` | 与上次任务差异 |
| GET | `/api/tool/subdomain/export?taskId=&format=csv\|xlsx` | 导出 |
| GET | `/api/tool/subdomain/sources` | 源列表/健康/是否需要 key |
| POST | `/api/tool/subdomain/source/test` | 单源测试 |
| POST | `/api/tool/subdomain/add-monitor` | 勾选结果加入站点监测 |
| GET | `/api/tool/subdomain/history?root=` | 历史任务 |

### 5.7 与现有代码的衔接（已核对仓库）

- **`master/dnsx`**：目前只支持 A/AAAA/CNAME，且 `Resolve` 把“只有 CNAME、没有 A/AAAA”判为 `StatusError`。子域枚举里 CNAME-only 也是存在资产，不能直接复用这个判定；需要扩展记录类型（TXT/MX/SRV/NSEC3）或改用 `Query` 逐类型查。
- **`dao.rootDomain`**：只硬编码了 14 个二级后缀（`com.cn`、`co.uk` 等），其余按最后两段截断。`www.example.com.br` 会被截成 `com.br`，`foo.github.io` 也会出错。子域工具必须以 eTLD+1 为准，建议直接用 `golang.org/x/net/publicsuffix`（`x/net v0.10.0` 已在 `master/go.mod`）或维护一份 PSL 表。
- **`entity.SSLCertificateInfo`**：只有 `DNSName` 单值，没有 SAN 列表；想用历史证书做“SAN 反查/同证书关联”，要先扩展字段。
- **`entity.WebSiteUrl`**：已有 `AllUri/ExtLink/JsLink/ImgLink`，可直接作为爬虫种子与外链 host 来源。
- **`scantask`**：已有 `KindIcmp`/`KindWWW` 的本机/探针任务模式；子域任务更适合独立 manager（要持久化结果/差异），但可以复用它的“通知探针 → /data 拉配置 → POST 结果”模式。
- **导出**：`github.com/xuri/excelize/v2` 已是 direct require，`master/report` 已有 CSV/XLSX 导出范式，直接复用。
- **密钥**：`iploc` 已有 AES-GCM 配置加密与掩码展示，API key 可复用同一套 `SetConfigSecret` 思路。
- **页面**：工具是独立路由（`/tool/portscan`、`/tool/icmp` 等），子域工具也应是独立页，不要把大量逻辑塞进现有 `tool.html` 单页。

### 5.8 安全与合规

- 主动枚举/爬虫/接管检测：必须 `confirmAuthorized`（参考渗透测试的确认机制），并在结果/日志中记录授权时间。
- 被动源：也提示“仅查询公开数据”，遵守各接口 ToS；不要绕过登录/付费墙。
- 限速：每源 QPS、总请求数、总时长；429/403 自动降速/停源；随机延迟 + 自定义 UA。
- 不利用：接管检测只标记证据，不注册/不接管；不做目录爆破、不绕 WAF。
- API key：加密存储、页面掩码、日志不打印；自定义 API 地址要做 SSRF 校验。
- 结果：内部域名可能敏感；导出/分享由用户负责，任务结果按保留策略清理。

---

## 6. 需要你拍板的 6 个问题

| 编号 | 问题 | 选项 | 我的建议 |
|---|---|---|---|
| D1 | 产品定位 | A. 只服务“自己的站点”（授权 + 自有 DNS API）<br>B. 也允许第三方域名的被动查询<br>C. 两者都做，主动模式强制授权 | C（被动宽松、主动严格） |
| D2 | v0.0.8 做哪档 | A 轻量 / B 标准 / C 深度 | B，但按“第一批/第二批”拆 |
| D3 | 是否接付费源 | 不接 / 接 1-2 家（FOFA、Quake、Shodan、SecurityTrails、VirusTotal） | 先不接，用免费源验证；有 key 再开 |
| D4 | 执行位置 | 仅 master 本机 / 首发就支持指定探针 | 先本机，探针作为第二批（F6） |
| D5 | 是否做持续监控 | 只做一次性任务 / 定时重扫 + 新子域告警 + CT 实时流 | 至少做“定时重扫 + 新子域告警”，CT 实时可后置 |
| D6 | 结果闭环 | 只导出 / 一键加入站点监测 + 证书监测 | 做一键纳管，这是平台差异化 |
| D7 | 字典策略 | 仅内置 / 允许上传 / 加 LLM 生成 | 内置 + 上传；LLM 后置（E2） |

---

## 7. 验收标准与测试建议

**功能**
- 对一个自建测试域名（含 A、AAAA、CNAME-only、泛解析、SRV、mail、DNSSEC 子域）能发现并正确分类；
- 与 crt.sh / subfinder 等公开结果对比，覆盖率不低于它们的并集（允许少量源差异）；
- 结果表能按来源/存活/置信度筛选，能导出 CSV/XLSX；
- 任务可取消，单源失败不影响整体，失败原因可见；
- 同一 root 第二次扫描能正确 diff（new/disappeared）；
- 勾选结果能加入站点监测，且不重复添加。

**性能**
- 1 万字典 + 3 种记录类型，在保守预算下可完成（具体耗时取决于解析器与网络，不做硬承诺）；
- 泛解析域名不会产生大量假阳性；
- 429/403 时自动降速，不把目标打挂。

**安全**
- 未授权目标无法启动主动模式；
- API key 不出现在日志/接口明文；
- 自定义 API 地址不能访问内网/元数据地址（SSRF 校验）。

**测试建议**
- 自建假 DNS 服务器（参考 `dnsx_test.go` 的注入方式）+ httptest mock 数据源；
- 用临时 `conf/app.yaml` 关闭 `builtinMonitor`，避免内置探针干扰 E2E；
- 前端用 jsdom 验证页面挂载、进度、结果表、导出按钮；
- 真实 E2E 用自建测试域名，不要拿未授权第三方域名做压测。

---

## 8. 参考工具（借思路，不抄代码）

- 被动源聚合：subfinder、assetfinder、findomain；
- 主动/综合：amass、theHarvester、SpiderFoot、recon-ng；
- 高速 DNS：massdns、puredns、dnsx；
- 排列组合：alterx、dnsgen；
- HTTP 指纹：httpx；
- 接管检测：nuclei 的 takeover 模板思路；
- 端口/服务：naabu（与 v0.0.8 的 nmap 嵌入可衔接）。

---

## 9. 一句话建议

**v0.0.8 先做“可插拔数据源 + DNS 验证 + 结果纳管”的标准档：免费源（CT/归档/爬虫/字典）打底，自有 DNS API 和内部数据做差异化，付费测绘/被动 DNS 用 key 开关后置。** 这样既不会把版本拖成“大而全”，又给 v0.1.x 的资产测绘留足扩展位。

---

## 10. 在线工具版最终推荐（2026-12-16 追加）

> 你的澄清是：**在“在线工具”里新增一个「子域名探索」工具**，不是做独立的资产测绘平台。  
> 这一节按“在线工具”的约束重新收敛，前面几节作为方案池保留。

### 10.1 先划清边界：在线工具 ≠ 资产平台

| 维度 | 在线工具（本次要做） | 资产平台（以后再说） |
|---|---|---|
| 使用方式 | 输入域名 → 点开始 → 等结果 → 导出/纳管 | 定时任务、持续监控、资产台账 |
| 时长 | 秒级到几分钟 | 小时级、常驻 |
| 前置条件 | **不配 key 也能跑** | 可接付费源/key/自有 DNS |
| 结果 | 一次任务的结果表 | 跨任务历史、diff、告警、图谱 |
| 执行位置 | master 本机 | 探针分布式、多出口 |
| 误报要求 | 必须低（用户当场看） | 可后台复核 |

**结论**：在线工具只保留“这一次能算完、且不配 key 也能出结果”的能力；重、慢、要 key、要样本的能力不要塞进来，否则首次使用体验会很差。

### 10.2 适合这个在线工具的方案组合

#### P0：建议 v0.0.8 首发必做

| 功能 | 对应方案 | 为什么适合在线工具 |
|---|---|---|
| 证书透明度被动收集 | A1 + B1（只取查询能力） | 免费、快、覆盖高；CertSpotter 默认，crt.sh 作为备用（该接口常 502/404） |
| 字典枚举 + DNS 验证 | A2 + A3 + C3 + C5 | 工具的核心“主动发现”；必须带泛解析检测 |
| 网页爬虫抓取 | A4 + D1 + D2 + D3 | 能发现业务真实在用的 `api/static/report/sso`；可复用现有采集能力 |
| 免费归档源 | B3 | Wayback CDX + Common Crawl，免费、无需 key，补历史域名 |
| 邮件/SRV 记录 | C4 | 实现便宜，直接命中 `mail/autodiscover/sso`，很适合“一键探索” |
| 存活验证与指纹 | F1 | 结果表要有状态码/标题/证书/CDN，否则用户无法判断 |
| 结果表/导出 | F4 | 在线工具的交付物就是“能看、能筛、能导出” |

#### P1：建议同版本或紧随其后

| 功能 | 对应方案 | 说明 |
|---|---|---|
| 置信度/归属 | F3（轻量规则） | 按来源权重 + 泛解析惩罚 + HTTP 证据排序，不做重型指纹聚类 |
| 一键加入监测 | F5 | 勾选结果加站点监测，形成平台闭环 |
| 排列组合 | E1 | 限量开启，提升字典命中率，避免组合爆炸 |
| 递归发现 | E3 | 限 2 层，只对已发现的多级子域展开 |
| 子域接管检测 | F2 | 作为可选开关；只标记悬空 CNAME，不利用 |
| 自动带入已监测站点数据 | B10（轻量） | 如果输入域名已在监测中，自动把已采集的 URL/证书当种子，零外部依赖 |

#### P2：不适合首发，留扩展位

| 方案 | 不适合在线工具的原因 |
|---|---|
| B9 自有 DNS 服务商 API | 要账户授权/配置，属于“资产平台”能力；可后续做成设置项 |
| B2 商业被动 DNS | 要 key/付费，免费额度低，不能作为默认体验 |
| B4 搜索/代码 dork | 搜索引擎反爬/结果不稳，代码搜索要 token；更适合半自动排查 |
| B5 网络空间测绘 | 基本都要 key/额度，结果归属噪声大 |
| B6 指纹聚类 | 要建索引/大量外部查询，重；在线工具等不起 |
| B7 IP 旁站 / B8 ASN | 慢、误报高、合规风险高 |
| C1 NSEC3 / C2 AXFR | 目标少/成功率低；C2 可作为“顺手试一次”的彩蛋，不做主线 |
| D4 App 逆向 | 要样本/反编译，完全不适合在线工具 |
| E2 LLM 字典 | 成本/幻觉/提示注入，先不做 |
| F6 探针分布式 | 需要探针执行器与回传，属于后续能力 |
| CT 实时流 / 定时重扫 | 不是“一次性任务”，属于资产监控，不要塞进工具页 |

### 10.3 如果只能选一个方案

**选 CT 证书透明度（crt.sh + certspotter）**：免费、无需 key、覆盖最高、实现最轻，是在线工具最稳的第一块基石。  
但只有 CT 会显得“功能单薄”，所以实际首发建议是 **CT + 字典 + DNS 验证 + 爬虫 + 归档** 这 5 件事一起做，少一件都会明显影响体验。

### 10.4 工具页面交互建议

- **输入**：域名 / URL / `www` 子域都接受；统一规范化到 root，页面显示“将对 `example.com` 探索”。
- **模式**：
  - 快速（默认）：CT + 小字典 + 首页/robots/sitemap，约 5-30 秒；
  - 标准：CT + 中字典 + 爬虫 + Wayback + 邮件/SRV，约 10 秒-3 分钟；
  - 深度：加排列组合 + 递归（限 2 层）+ 接管检测，时间更长，明确提示。
- **数据源**：卡片式开关，默认只开“免费、无需 key”的源；需要 key 的源灰显并提示“配置后启用”。
- **高级**：字典（内置 small/medium/自定义）、并发、单查询超时、总时长、最大候选数；v1 不出现“探针选择”。
- **进度**：按源显示“完成/失败/跳过/耗时/候选数”，单源失败不阻塞。
- **结果**：
  - KPI：总数 / 存活 / 仅 DNS / 疑似泛解析 / 新增；
  - 列：host、来源、A/AAAA/CNAME、IP/属地、HTTP 状态、标题、Server/CDN、证书、置信度、首次发现；
  - 筛选：仅存活、按来源、有 HTTP、非 CDN、排除泛解析；
  - 操作：复制、导出 CSV/XLSX、加入监测。
- **历史**：同一 root 的任务列表，可重跑/查看/删除；diff 可放 P1。

### 10.5 建议的 v0.0.8 范围与工作量

- **P0 首发**：上面 7 项，粗估 **4-6 人日**（含页面、接口、导出、基础测试；不含精修）。
- **P1 增强**：置信度、一键纳管、排列组合、递归、接管开关，粗估 **+3-5 人日**。
- **P2**：等 v0.0.9/v0.1.x，按 key/需求逐项开。

**建议**：v0.0.8 先把 P0 做扎实，P1 里优先做“一键纳管 + 置信度”，这两个最能体现平台价值；接管检测和递归可以后置。

### 10.6 技术落点（与现有代码衔接）

- 页面：`/tool/subdomain`，侧栏「域名与证书」组；独立模板，不塞进现有 `tool.html` 单页。
- 后端：`master/subdomain`（引擎 + 数据源适配器）、`master/handler/subdomain.go`、`master/dao/subdomain.go`、`master/routers` 注册 `/api/tool/subdomain/*`。
- 任务：独立 `subdomain.TaskManager`（要持久化结果与历史），不必硬套 `scantask`。
- DNS：扩展 `master/dnsx` 的 A/AAAA/CNAME 之外的 TXT/MX/SRV 查询；修“CNAME-only 判 error”的语义；批量只走 1-2 台可信解析器，命中项再用权威 NS 复核。
- root：用 `golang.org/x/net/publicsuffix`（`x/net v0.10.0` 已在 go.mod）替代 `dao.rootDomain` 的 14 个硬编码后缀。
- 爬虫：复用现有 URL 采集思路，但工具任务不写 `WebSiteUrl`，避免污染站点数据；限制页数/体积/超时。
- 导出：复用 `excelize` 与 `report` 的 CSV/XLSX 范式。
- 纳管：调用现有站点新增接口，默认监测配置要明确（避免一键加出一堆“未配置报警规则”的站点）。
- 不做：探针执行、CT 实时流、定时重扫、付费源、自有 DNS API（这些放到资产平台版本）。

### 10.7 一句话结论

**在线工具「子域名探索」首发 = CT + 字典枚举 + DNS 验证（含泛解析）+ 爬虫 + 免费归档 + 邮件/SRV + 结果表/导出；置信度、一键纳管、排列组合、递归放第二批；付费源、自有 DNS API、ASN、NSEC3、App、探针、实时 CT 全部后置。**

