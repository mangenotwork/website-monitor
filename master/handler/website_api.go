package handler

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"website-monitor/master/business"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
)

// WebsiteAddParam 新增/编辑站点的请求参数。
type WebsiteAddParam struct {
	Host                     string `json:"host"`
	Notes                    string `json:"notes"`
	WebhookURL               string `json:"webhookUrl"`
	MonitorRate              int64  `json:"monitorRate"`
	ContrastUrl              string `json:"contrastUrl"`
	ContrastTime             int64  `json:"contrastTime"`
	Ping                     string `json:"ping"`
	PingTime                 int64  `json:"pingTime"`
	UriDepth                 int64  `json:"uriDepth"`
	ScanRate                 int64  `json:"scanRate"`
	ScanBadLink              bool   `json:"scanBadLink"`
	ScanTDK                  bool   `json:"scanTDK"`
	ScanExtLinks             bool   `json:"scanExtLinks"`
	WebsiteSlowResponseTime  int64  `json:"websiteSlowResponseTime"`
	WebsiteSlowResponseCount int64  `json:"websiteSlowResponseCount"`
	SSLCertificateExpire     int64  `json:"SSLCertificateExpire"`

	// 降噪 / 抖动抑制参数（0 用默认值）
	HealthFailN   int64 `json:"healthFailN"`
	RecoverN      int64 `json:"recoverN"`
	WarmupSec     int64 `json:"warmupSec"`
	FlapWindowSec int64 `json:"flapWindowSec"`

	// 正文关键词报警
	KeywordAlert   bool     `json:"keywordAlert"`
	Keywords       []string `json:"keywords"`
	KeywordExcepts []string `json:"keywordExcepts"`
	KeywordMinHits int64    `json:"keywordMinHits"`

	// AdjustNotes 记录本次被自动收敛的参数，用于在保存结果里提示用户（不参与 JSON 绑定）。
	AdjustNotes []string `json:"-"`
}

func analysisWebsiteAddParam(c *ginHelper.GinCtx) (*WebsiteAddParam, error) {
	// 先按「新站点默认值」初始化，再绑定请求体：
	// 请求里没带 keywordAlert 时保留默认值，显式传 false 时会被覆盖（老带新=应用开关）。
	param := &WebsiteAddParam{KeywordAlert: dao.KeywordConf().DefaultOnNewSite}
	if err := c.GetPostArgs(param); err != nil {
		return param, err
	}

	if len(param.Host) < 1 {
		return param, fmt.Errorf("参数错误: host不能为空")
	}

	// 参数校验原则调整（v0.0.7）：
	// 「监测设置」点保存时不再因为数值越界而中断——越界值自动收敛到最近的合法边界，
	// 并在返回消息里列出被修正的项，避免静默改值又让用户以为没生效。
	// 只有真正无法继续的输入（host 为空、Webhook 地址非法）才返回错误。
	clamp := func(name string, v *int64, min, max int64) {
		orig := *v
		switch {
		case orig < 0:
			*v = 0 // 负数一律按「未填写」处理，后面补默认值
		case orig > max:
			*v = max
		case orig > 0 && orig < min:
			*v = min
		}
		if *v != orig {
			param.AdjustNotes = append(param.AdjustNotes, fmt.Sprintf("%s %d→%d", name, orig, *v))
		}
	}

	clamp("监测频率", &param.MonitorRate, 1, 86400)
	clamp("对照组超时", &param.ContrastTime, 100, 60000)
	clamp("Ping 超时", &param.PingTime, 100, 60000)
	clamp("扫描深度", &param.UriDepth, 1, 5)
	clamp("扫描频率", &param.ScanRate, 1, 720)
	clamp("慢响应阈值", &param.WebsiteSlowResponseTime, 100, 600000)
	clamp("连续失败次数", &param.WebsiteSlowResponseCount, 1, 100)
	clamp("证书到期阈值", &param.SSLCertificateExpire, 1, 3650)

	// 站点级 Webhook 留空表示使用全局配置；填写则必须是 http/https 地址，
	// 并遵守 allowPrivateTargets 的内网/回环限制（与站点监测目标一致）。
	param.WebhookURL = strings.TrimSpace(param.WebhookURL)
	if err := dao.CheckWebhookTarget(param.WebhookURL); err != nil {
		return param, err
	}

	// 未填写时补默认值
	if param.MonitorRate == 0 {
		param.MonitorRate = constname.DefaultMonitorRate
	}
	if param.ContrastTime == 0 {
		param.ContrastTime = constname.DefaultContrastTime
	}
	if param.PingTime == 0 {
		param.PingTime = constname.DefaultPingTime
	}
	if param.UriDepth == 0 {
		param.UriDepth = constname.DefaultUriDepth
	}
	if param.ScanRate == 0 {
		param.ScanRate = constname.DefaultScanRate
	}
	if param.WebsiteSlowResponseTime == 0 {
		param.WebsiteSlowResponseTime = 3000
	}
	if param.WebsiteSlowResponseCount == 0 {
		param.WebsiteSlowResponseCount = constname.DefaultWebsiteSlowResponseCount
	}
	if param.SSLCertificateExpire == 0 {
		param.SSLCertificateExpire = constname.DefaultSSLCertificateExpire
	}
	// 降噪参数
	clamp("连续失败确认次数", &param.HealthFailN, 1, 100)
	clamp("连续恢复确认次数", &param.RecoverN, 1, 10)
	clamp("启动宽限秒数", &param.WarmupSec, 1, 3600)
	clamp("抖动窗口秒数", &param.FlapWindowSec, 1, 86400)
	if param.HealthFailN == 0 {
		param.HealthFailN = constname.DefaultHealthFailN
	}
	if param.RecoverN == 0 {
		param.RecoverN = constname.DefaultRecoverN
	}
	if param.WarmupSec == 0 {
		param.WarmupSec = constname.DefaultWarmupSec
	}
	if param.FlapWindowSec == 0 {
		param.FlapWindowSec = constname.DefaultFlapWindowSec
	}

	// 正文关键词：词表清洗；阈值同样自动收敛
	clamp("关键词命中次数阈值", &param.KeywordMinHits, 1, 20)
	if param.KeywordMinHits == 0 {
		param.KeywordMinHits = constname.DefaultKeywordMinHits
	}
	param.Keywords = dao.NormalizeKeywordWords(param.Keywords)
	param.KeywordExcepts = dao.NormalizeKeywordWords(param.KeywordExcepts)

	return param, nil
}

// WebsiteAdd 新增监测站点。
func WebsiteAdd(c *ginHelper.GinCtx) {
	param, err := analysisWebsiteAddParam(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// HostID 由 dao.Add 根据 host 的 md5 生成，这里先留空
	website := buildWebsite("", param)
	website.Created = time.Now().Unix()

	err = dao.NewWebsite().Add(website, buildAlarmRule("", param), buildScanCheckUp("", param))
	if err != nil {
		c.APIOutPutError(err, "创建失败, err = "+err.Error())
		return
	}

	c.APIOutPut("创建成功", adjustMsg("创建成功", param))
	return
}

// WebsiteListOutItem 站点列表项：站点配置 + 当前状态、报警数与证书状态。
type WebsiteListOutItem struct {
	*entity.Website
	AlertCount int `json:"alertCount"`
	State      int `json:"state"` // 0:未执行(没有监测器连接)  1:监测中  2:有报警

	// 证书状态：来自最近一次 Health 样本的 certDays/tlsVersion，列表直接展示，
	// 不再需要点开站点抽屉或去在线工具查证书。
	CertStatus string `json:"certStatus"` // ok/warn/expired/unchecked/nohttps
	CertDays   int64  `json:"certDays"`
	CertTLS    string `json:"certTLS"`
	CertAt     int64  `json:"certAt"`
	CertLimit  int64  `json:"certLimit"`
}

// WebsiteList 返回站点列表，状态来自最近一次 Health 采样。
func WebsiteList(c *ginHelper.GinCtx) {
	data := make([]*WebsiteListOutItem, 0)
	websiteDao := dao.NewWebsite()

	websiteList, _, err := websiteDao.SelectList()
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// 报警数量：一次读取全部站点的索引，避免每个站点都开一次 DB 读
	alertCounts, countErr := dao.NewAlert().GetAllWebsiteAlertCounts()
	if countErr != nil {
		log.Error("获取站点报警数量失败: ", countErr)
	}

	// 当前状态来自最近一次 Health 采样，多探针任意正常即判定正常；
	// 不再用历史报警数决定状态，避免“恢复后仍显示报警”。
	statuses, statusErr := dao.GetMonitorStatuses()
	if statusErr != nil {
		log.Error("获取站点运行状态失败: ", statusErr)
	}
	statusByHost := make(map[string][]*dao.MonitorStatus, len(websiteList))
	for _, st := range statuses {
		statusByHost[st.HostID] = append(statusByHost[st.HostID], st)
	}

	// 证书阈值一次读全表；站点多时避免每站点一次 Bolt 读
	rules, ruleErr := websiteDao.GetAllAlarmRules()
	if ruleErr != nil {
		log.Error("获取站点证书阈值失败: ", ruleErr)
		rules = nil
	}
	// 只取证书摘要：首页站点列表 30 秒刷新一次，不能把 Whois/ICP 等大字段全读进来
	certInfos, infoErr := websiteDao.GetAllCertSummaries()
	if infoErr != nil {
		log.Error("获取站点证书摘要失败: ", infoErr)
		certInfos = nil
	}

	now := time.Now().Unix()
	for _, v := range websiteList {
		alertLen := alertCounts[v.HostID]

		state := dao.SiteState(statusByHost[v.HostID], v.MonitorRate, now)

		// 证书状态同时参考探针样本与站点采集详情，与「证书监测」页保持一致
		var certInfo *entity.WebsiteInfo
		if c := certInfos[v.HostID]; c != nil {
			certInfo = &entity.WebsiteInfo{
				HostID:             c.HostID,
				CollectedAt:        c.CollectedAt,
				SSLCertificateInfo: c.SSLCertificateInfo,
			}
		}
		cert := buildCertItem(v, rules[v.HostID], latestCertProbe(statusByHost[v.HostID]), certInfo, now)

		data = append(data, &WebsiteListOutItem{
			Website:    v,
			AlertCount: alertLen,
			State:      state,
			CertStatus: cert.Status,
			CertDays:   cert.Days,
			CertTLS:    cert.TLSVersion,
			CertAt:     cert.CheckedAt,
			CertLimit:  cert.Limit,
		})
	}

	sort.Slice(data, func(i, j int) bool {
		if data[i].Created > data[j].Created {
			return true
		}
		return false
	})

	c.APIOutPut(data, "")
	return
}

// NavCountsOut 侧栏/顶栏的全局计数。
type NavCountsOut struct {
	Sites       int `json:"sites"`
	Unread      int `json:"unread"`
	ProbeOnline int `json:"probeOnline"`
	ProbeTotal  int `json:"probeTotal"`
}

// NavCounts 顶栏/侧栏的全局计数，供所有页面统一初始化徽标
func NavCounts(c *ginHelper.GinCtx) {
	sites, _, err := dao.NewWebsite().SelectList()
	if err != nil {
		log.Error("获取站点数量失败: ", err)
	}

	unread, err := dao.NewAlert().UnreadCount()
	if err != nil {
		log.Error("获取未读报警数失败: ", err)
	}

	probes := dao.GetClientList()
	online := 0
	for _, p := range probes {
		if p.Online {
			online++
		}
	}

	c.APIOutPut(&NavCountsOut{
		Sites:       len(sites),
		Unread:      unread,
		ProbeOnline: online,
		ProbeTotal:  len(probes),
	}, "")
	return
}

// WebsiteConfOut 站点配置页所需的全部配置。
type WebsiteConfOut struct {
	Base        *entity.Website            `json:"base"`
	AlarmRule   *entity.WebsiteAlarmRule   `json:"alarmRule"`
	ScanCheckUp *entity.WebsiteScanCheckUp `json:"scanCheckUp"`
}

// WebsiteConf 返回站点编辑弹窗所需的配置。
func WebsiteConf(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	website := dao.NewWebsite()

	base, err := website.Select(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	alertRule, err := website.GetConfAlarmRule(hostId)
	checkUp, err := website.GetConfScanCheckUp(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	out := &WebsiteConfOut{base, alertRule, checkUp}

	c.APIOutPut(out, "")
	return
}

// WebsiteDelete 删除站点及其关联数据。
func WebsiteDelete(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	err := dao.NewWebsite().Del(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// 站点配置、报警、运行状态、日志文件与 URL 池由 Del 级联清理

	c.APIOutPut("ok", "成功删除")
	return
}

type WebsiteInfoOutPut struct {
	Base        WebsiteOutPut              `json:"base"`
	Info        *entity.WebsiteInfo        `json:"info"`
	AlarmRule   *entity.WebsiteAlarmRule   `json:"alarmRule"`
	ScanCheckUp *entity.WebsiteScanCheckUp `json:"scanCheckUp"`
	Cert        *CertItemOut               `json:"cert"` // 证书状态：探针最近样本 + 采集详情
}

type WebsiteOutPut struct {
	*entity.Website
	Date string `json:"date"`
}

// WebsiteInfo 返回站点采集详情。
func WebsiteInfo(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	website := dao.NewWebsite()
	output := &WebsiteInfoOutPut{}

	base, err := website.Select(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	output.Base = WebsiteOutPut{
		Website: base,
		Date:    utils.Timestamp2Date(base.Created),
	}

	output.Info, err = website.GetInfo(hostId)
	output.AlarmRule, err = website.GetAlarmRule(hostId)
	output.ScanCheckUp, err = website.GetScanCheckUp(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// 证书状态：把探针最近样本与采集详情合并好，站点抽屉不用再单独请求。
	now := time.Now().Unix()
	var statuses []*dao.MonitorStatus
	all, _ := dao.GetMonitorStatuses()
	for _, st := range all {
		if st != nil && st.HostID == hostId {
			statuses = append(statuses, st)
		}
	}
	output.Cert = buildCertItem(base, output.AlarmRule, latestCertProbe(statuses), output.Info, now)

	c.APIOutPut(output, "")
	return
}

// WebsiteInfoRefresh 重新采集站点详情。
func WebsiteInfoRefresh(c *ginHelper.GinCtx) {
	host := c.GetQuery("host")
	hostId := c.GetQuery("id")
	if len(host) < 1 || len(hostId) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	err := dao.NewWebsite().SaveCollectInfo(host, hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut("ok", "")
	return
}

// loadSiteURLs 读取站点采集结果，并按站点 host 清洗历史脏 URL。
// 站点配置读不到时（例如已被删除）返回未清洗数据，不影响原始展示。
func loadSiteURLs(hostId string) (*entity.WebSiteUrl, *entity.Website, error) {
	obj := dao.NewWebsite()

	data, err := obj.GetWebSiteUrl(hostId)
	if err != nil {
		return nil, nil, err
	}

	website, wErr := obj.Select(hostId)
	if wErr == nil && website != nil {
		data.AllUri = dao.CleanWebsiteUrls(website.Host, data.AllUri)
	}
	return data, website, nil
}

// randomPool 生成随机监测 URL 池：去掉首页（由 Health 覆盖）与已知死链。
func randomPool(website *entity.Website, data *entity.WebSiteUrl) []string {
	badSet := make(map[string]struct{}, len(data.BadLink))
	for _, b := range data.BadLink {
		badSet[b] = struct{}{}
	}

	hostKey := ""
	if website != nil {
		hostKey = strings.TrimRight(website.Host, "/")
	}

	pool := make([]string, 0, len(data.AllUri))
	for _, u := range data.AllUri {
		if hostKey != "" && strings.TrimRight(u, "/") == hostKey {
			continue
		}
		if _, bad := badSet[u]; bad {
			continue
		}
		pool = append(pool, u)
	}
	return pool
}

// WebsiteUrls 返回站点采集到的 URL 结果。
func WebsiteUrls(c *ginHelper.GinCtx) {
	data, _, err := loadSiteURLs(c.Param("hostId"))
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(data, "")
	return
}

// WebsiteAllUrl 返回探针随机监测用的 URL 池（已清洗、去首页、去死链）。
func WebsiteAllUrl(c *ginHelper.GinCtx) {
	data, website, err := loadSiteURLs(c.Param("hostId"))
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(randomPool(website, data), "")
	return
}

type WebsiteUrlParam struct {
	Url string `json:"url"`
}

// WebsiteUrlDel 删除一条采集到的 URL（从随机监测池中移除）。
func WebsiteUrlDel(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	param := &WebsiteUrlParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数或参数类型错误")
		return
	}
	if strings.TrimSpace(param.Url) == "" {
		c.APIOutPutError(nil, "URL 不能为空")
		return
	}

	if err := dao.NewWebsite().DelWebSiteUrl(hostId, param.Url); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("", "删除成功")
	return
}

// WebsiteUrlRescan 手动重新采集站点 URL。
// 采集在后台执行，接口立即返回，前端轮询状态接口显示「采集中」。
func WebsiteUrlRescan(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	website, err := dao.NewWebsite().Select(hostId)
	if err != nil {
		c.APIOutPutError(err, "站点不存在")
		return
	}

	depth := constname.DefaultUriDepth
	if scan, sErr := dao.NewWebsite().GetScanCheckUp(hostId); sErr == nil && scan != nil && scan.ScanDepth > 0 {
		depth = scan.ScanDepth
	}

	if !dao.StartScanAsync(website.Host, hostId, depth) {
		// 已在采集时按成功返回，前端会继续显示「采集中」并等待完成
		c.APIOutPut(map[string]any{"running": true}, "正在采集中，请稍候")
		return
	}

	// 手动采集也记录一次扫描时间，避免定时任务紧接着再扫一遍
	_ = dao.NewWebsite().MarkScan(hostId, time.Now().Unix())

	c.APIOutPut(map[string]any{"running": true}, "已开始采集，完成后自动刷新")
	return
}

// WebsiteUrlScanStatus 返回站点 URL 采集进度，供「采集中」按钮轮询。
func WebsiteUrlScanStatus(c *ginHelper.GinCtx) {
	c.APIOutPut(dao.GetScanStatus(c.Param("hostId")), "")
	return
}

// AllWebsite 供探针拉取全部站点配置（/data/all/website）。
func AllWebsite(c *ginHelper.GinCtx) {
	data, err := buildAllWebsiteData()
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(data, "")
	return
}

// buildAllWebsiteData 组装全部站点的探针配置。
// 一次读取站点、报警规则与监测点，避免每个站点再单独开 DB 读；
// 对账接口也用同一份结果计算期望配置版本，保证 master 侧口径一致。
func buildAllWebsiteData() ([]*WebsiteDataOut, error) {
	obj := dao.NewWebsite()

	websiteList, _, err := obj.SelectList()
	if err != nil {
		return nil, err
	}

	rules, ruleErr := obj.GetAllAlarmRules()
	if ruleErr != nil {
		log.Error("读取站点报警规则失败: ", ruleErr)
		rules = nil
	}

	points, pointErr := dao.GetAllWebsitePoints()
	if pointErr != nil {
		log.Error("读取站点监测点失败: ", pointErr)
		points = nil
	}

	data := make([]*WebsiteDataOut, 0, len(websiteList))
	for _, site := range websiteList {
		// 规则缺失时仍然下发站点（用默认规则），避免因为规则读失败导致整站不被监测
		data = append(data, newWebsiteDataOutWithPoints(site, rules[site.HostID], points[site.HostID]))
	}
	return data, nil
}

// WebsiteDataOut 下发给探针的站点配置：站点基础信息 + 探针侧判定需要的规则字段。
type WebsiteDataOut struct {
	*entity.Website
	WebsiteSlowResponseTime int64 `json:"websiteSlowResponseTime"`

	// 正文关键词：内置词库与站点自定义词在这里合并好，探针不需要再关心词库来源
	KeywordAlert   bool     `json:"keywordAlert"`
	Keywords       []string `json:"keywords"`
	KeywordExcepts []string `json:"keywordExcepts"`
	KeywordMinHits int64    `json:"keywordMinHits"`

	// Point 监测点随配置一起下发，探针全量对账时不用再逐站点请求。
	Point []string `json:"point"`

	// ConfigVersion 站点配置版本，对账时探针原样回传。
	// master 用 dao.WebsiteConfigVersion 按同一口径重新计算期望值。
	ConfigVersion string `json:"configVersion"`
}

// newWebsiteDataOut 把站点与报警规则合并成下发结构。
func newWebsiteDataOut(site *entity.Website, rule *entity.WebsiteAlarmRule) *WebsiteDataOut {
	return newWebsiteDataOutWithPoints(site, rule, nil)
}

// newWebsiteDataOutWithPoints 在站点/规则之外带上监测点，并计算配置版本。
func newWebsiteDataOutWithPoints(site *entity.Website, rule *entity.WebsiteAlarmRule, points []string) *WebsiteDataOut {
	out := &WebsiteDataOut{
		Website:                 site,
		WebsiteSlowResponseTime: 3000,
		KeywordMinHits:          constname.DefaultKeywordMinHits,
		KeywordExcepts:          []string{},
		Keywords:                []string{},
		Point:                   []string{},
	}
	if points != nil {
		out.Point = points
	}
	if rule != nil {
		out.WebsiteSlowResponseTime = rule.WebsiteSlowResponseTime
		if out.WebsiteSlowResponseTime <= 0 {
			out.WebsiteSlowResponseTime = 3000
		}
		out.KeywordAlert = rule.KeywordAlert
		out.KeywordExcepts = rule.KeywordExcepts
		if rule.KeywordMinHits > 0 {
			out.KeywordMinHits = rule.KeywordMinHits
		}
		if rule.KeywordAlert {
			builtin := dao.KeywordConf().EffectiveWords()
			out.Keywords = dao.MergeKeywordWords(builtin, rule.Keywords)
		}
	}
	out.ConfigVersion = dao.WebsiteConfigVersion(site, rule, out.Point)
	return out
}

// GetWebsiteData 供探针拉取单个站点配置。
func GetWebsiteData(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	obj := dao.NewWebsite()

	website, err := obj.Select(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	rule, err := obj.GetAlarmRule(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	point, _ := obj.GetPoint(hostId)
	data := newWebsiteDataOutWithPoints(website, rule, point.URL)

	c.APIOutPut(data, "")
	return
}

// buildWebsite 用请求参数构造站点实体。
func buildWebsite(hostID string, param *WebsiteAddParam) *entity.Website {
	return &entity.Website{
		Host:         param.Host,
		HostID:       hostID,
		MonitorRate:  param.MonitorRate,
		ContrastUrl:  param.ContrastUrl,
		ContrastTime: param.ContrastTime,
		Ping:         param.Ping,
		PingTime:     param.PingTime,
		Notes:        param.Notes,
		WebhookURL:   param.WebhookURL,
	}
}

// buildAlarmRule 用请求参数构造报警规则；扫描开关同时保存在规则里，供采集侧使用。
func buildAlarmRule(hostID string, param *WebsiteAddParam) *entity.WebsiteAlarmRule {
	return &entity.WebsiteAlarmRule{
		Host:                     param.Host,
		HostID:                   hostID,
		WebsiteSlowResponseTime:  param.WebsiteSlowResponseTime,
		WebsiteSlowResponseCount: param.WebsiteSlowResponseCount,
		SSLCertificateExpire:     param.SSLCertificateExpire,
		NotTDK:                   param.ScanTDK,
		BadLink:                  param.ScanBadLink,
		ExtLinkChange:            param.ScanExtLinks,
		HealthFailN:              param.HealthFailN,
		RecoverN:                 param.RecoverN,
		WarmupSec:                param.WarmupSec,
		FlapWindowSec:            param.FlapWindowSec,
		KeywordAlert:             param.KeywordAlert,
		Keywords:                 param.Keywords,
		KeywordExcepts:           param.KeywordExcepts,
		KeywordMinHits:           param.KeywordMinHits,
	}
}

// buildScanCheckUp 用请求参数构造扫描配置。
func buildScanCheckUp(hostID string, param *WebsiteAddParam) *entity.WebsiteScanCheckUp {
	return &entity.WebsiteScanCheckUp{
		Host:         param.Host,
		HostID:       hostID,
		ScanDepth:    param.UriDepth,
		ScanRate:     param.ScanRate,
		ScanTDK:      param.ScanTDK,
		ScanBadLink:  param.ScanBadLink,
		ScanExtLinks: param.ScanExtLinks,
	}
}

// WebsiteEdit 保存站点配置，保留创建时间。
func WebsiteEdit(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	param, err := analysisWebsiteAddParam(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// 站点是否存在、host 是否被篡改、创建时间，统一由 dao.Edit 校验
	err = dao.NewWebsite().Edit(buildWebsite(hostId, param), buildAlarmRule(hostId, param), buildScanCheckUp(hostId, param))
	if err != nil {
		c.APIOutPutError(err, "修改监测配置失败, err = "+err.Error())
		return
	}

	c.APIOutPut("修改监测配置成功", adjustMsg("修改监测配置成功", param))
	return
}

// adjustMsg 把「自动收敛」的项附加到成功提示里，让用户知道哪些值被改了。
func adjustMsg(base string, param *WebsiteAddParam) string {
	if param == nil || len(param.AdjustNotes) == 0 {
		return base
	}
	return base + "；已自动修正：" + strings.Join(param.AdjustNotes, "、")
}

// maxChartPoints 单日图表最多返回的点数；一天 5s 采样有 1.7 万点，全量传太大
const maxChartPoints = 1500

type WebsiteChartOut struct {
	List         [][]int64           `json:"list"`
	ContrastList [][]int64           `json:"contrastList"`
	Metrics      *dao.MetricsSummary `json:"metrics"`
	Stat         map[string]int64    `json:"stat"`
	Start        string              `json:"start"`
	End          string              `json:"end"`
	Granularity  string              `json:"granularity"`
	Days         int                 `json:"days"`
}

// WebsiteChart 返回区间响应曲线、统计与耗时指标。
func WebsiteChart(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	start := c.GetQuery("start")
	end := c.GetQuery("end")
	day := c.GetQuery("day")

	// 兼容旧参数 day；新参数 start/end，支持自定义区间
	if start == "" && end == "" {
		if day == "" {
			day = utils.NowDateLayout(constname.DayLayout)
		}
		start, end = day, day
	}
	if start == "" {
		start = end
	}
	if end == "" {
		end = start
	}

	// Health:根URI,健康URI  Random:随机URI  Point:监测点URI
	uri := c.GetQuery("uri")
	granularity := c.GetQuery("granularity")

	data, err := dao.NewMonitorLogDao().AggregateRange(hostId, start, end, uri, granularity)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	stat := chartStat(data)
	// 统计用全量数据算，图表用降采样后的数据，避免前端拿采样值算平均值/P95
	c.APIOutPut(&WebsiteChartOut{
		List:         downsampleChart(data.List, maxChartPoints),
		ContrastList: downsampleChart(data.ContrastList, maxChartPoints),
		Metrics:      data.Metrics,
		Stat:         stat,
		Start:        data.Start,
		End:          data.End,
		Granularity:  data.Granularity,
		Days:         data.Days,
	}, "")
	return
}

// chartStat 计算图表顶部统计：样本数、平均、p95 与最大值。
func chartStat(data *dao.MonitorLogRange) map[string]int64 {
	stat := map[string]int64{
		"count": data.Count,
		"avg":   0,
		"p95":   data.P95,
		"max":   data.Max,
	}
	if data.Count > 0 {
		stat["avg"] = data.Sum / data.Count
	}
	return stat
}

// downsampleChart 按桶取最大值降采样，保留响应尖刺
func downsampleChart(list [][]int64, max int) [][]int64 {
	if max <= 0 || len(list) <= max {
		return list
	}

	step := float64(len(list)) / float64(max)
	out := make([][]int64, 0, max)
	for i := 0; i < max; i++ {
		start := int(float64(i) * step)
		end := int(float64(i+1) * step)
		if start >= len(list) {
			break
		}
		if end > len(list) {
			end = len(list)
		}
		if end <= start {
			end = start + 1
		}

		worst := list[start]
		for _, v := range list[start:end] {
			if v[1] > worst[1] {
				worst = v
			}
		}
		out = append(out, worst)
	}
	return out
}

// MonitorLog 返回站点最近的监测日志。
func MonitorLog(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	day := c.GetQuery("day")

	data := dao.NewMonitorLogDao().ReadLog(hostId, day)
	c.APIOutPut(data, "")
	return
}

// MonitorLogList 返回站点有日志的日期列表。
func MonitorLogList(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	data, err := dao.NewMonitorLogDao().LogListDay(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut(data, "")
	return
}

// SystemLogItem 一条系统日志（对照组/Ping 基线异常等，不参与报警）。
type SystemLogItem struct {
	Time        string `json:"time"`
	TimeUnix    int64  `json:"timeUnix,omitempty"`
	MonitorName string `json:"monitorName"`
	Msg         string `json:"msg"`
	// Streak 连续异常次数（从消息里的「连续第 N 次」解析）；恢复记录为「此前连续 N 次」。
	Streak int `json:"streak"`
	// Recovery 是否为「恢复正常」记录
	Recovery bool `json:"recovery"`
}

var (
	systemLogStreakRe     = regexp.MustCompile(`连续第\s*(\d+)\s*次`)
	systemLogPrevStreakRe = regexp.MustCompile(`此前连续\s*(\d+)\s*次`)
)

// SystemLog 返回站点的系统日志：只挑 LogType=System 的行。
//
// 对照组与 Ping 基线异常属于探针侧网络问题，不写报警表；把它们放在这里，
// 让「连续 N 次」的异常在页面上可查，而不是只剩一堆报警噪音。
func SystemLog(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	day := c.GetQuery("day")

	all := dao.NewMonitorLogDao().ReadLog(hostId, day)
	list := make([]*SystemLogItem, 0, len(all))
	for _, l := range all {
		if l == nil || l.LogType != constname.LogTypeSystem {
			continue
		}
		item := &SystemLogItem{
			Time:        l.Time,
			TimeUnix:    l.TimeUnix,
			MonitorName: l.MonitorName,
			Msg:         l.Msg,
		}
		if m := systemLogStreakRe.FindStringSubmatch(l.Msg); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				item.Streak = n
			}
		}
		if m := systemLogPrevStreakRe.FindStringSubmatch(l.Msg); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				item.Streak = n
			}
			item.Recovery = true
		}
		list = append(list, item)
	}
	c.APIOutPut(list, "")
	return
}

// MonitorLogUpload 下载指定日期的日志文件。
func MonitorLogUpload(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	day := c.GetQuery("day")

	logPath, err := dao.NewMonitorLogDao().Upload(hostId, day)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.Writer.Header().Add("Content-Disposition", fmt.Sprintf("attachment; filename=%s", fmt.Sprintf("%s.log", day)))
	c.Writer.Header().Add("Content-Type", "application/text/plain")
	c.File(logPath)
	return
}

type WebsitePointParam struct {
	Uri string `json:"uri"`
}

// WebsitePointAdd 新增监测点。
func WebsitePointAdd(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	param := &WebsitePointParam{}
	err := c.GetPostArgs(param)
	if err != nil {
		c.APIOutPutError(err, "参数或参数类型错误")
		return
	}

	code, err := dao.SafeTargetStatusCode(param.Uri)
	if err != nil {
		c.APIOutPutError(err, fmt.Sprintf("%s 无法访问: %s", param.Uri, err.Error()))
		return
	}
	if business.AlertRuleCode(code) {
		c.APIOutPutError(nil, fmt.Sprintf("%s请求失败，状态码:%d", param.Uri, code))
		return
	}

	err = dao.NewWebsite().SetPoint(hostId, param.Uri)
	if err != nil {
		c.APIOutPutError(err, "添加监测点失败:"+err.Error())
		return
	}

	c.APIOutPut("", "添加成功")
	return
}

// WebsitePointList 返回站点监测点。
func WebsitePointList(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	data, err := dao.NewWebsite().GetPoint(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut(data, "成功")
	return
}

// WebsitePointDel 删除监测点。
func WebsitePointDel(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	param := &WebsitePointParam{}
	err := c.GetPostArgs(param)
	if err != nil {
		c.APIOutPutError(err, "参数或参数类型错误")
		return
	}

	err = dao.NewWebsite().DelPoint(hostId, param.Uri)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut("", "成功")
	return
}

// WebsitePointClear 清空监测点。
func WebsitePointClear(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	err := dao.NewWebsite().ClearPoint(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut("", "成功")
	return
}

// MonitorList 返回探针列表；detail=1 时附带 IP/OS。
func MonitorList(c *ginHelper.GinCtx) {
	// 用当前 master 配置重算一遍对账结论：站点/监测点刚改过、探针还没上报时，
	// 页面也能立刻显示「待同步」而不是旧的一致状态。
	if _, err := dao.RefreshProbeSyncStatuses(time.Now().Unix()); err != nil {
		log.Error("刷新探针对账状态失败: ", err)
	}

	if c.Query("detail") == "1" {
		// 探针页需要公网 IP / 系统信息，串行拉取
		c.APIOutPut(dao.GetClientListDetail(), "成功")
		return
	}
	// 默认轻量：只读在线表，不发起 UDP 请求
	c.APIOutPut(dao.GetClientList(), "成功")
	return
}

type AlertListOut struct {
	List    []*entity.AlertData `json:"list"`
	Count   int                 `json:"count"`
	Page    int                 `json:"page"`
	Size    int                 `json:"size"`
	HasMore bool                `json:"hasMore"`
	Unread  int                 `json:"unread"`
	Counts  map[string]int      `json:"counts"`
	Hosts   []dao.AlertHost     `json:"hosts"`
}

// AlertList 报警列表：page/size 分页，seg/host/kw 服务端筛选。
// size 不传或 <=0 时返回全部，兼容旧调用。
func AlertList(c *ginHelper.GinCtx) {
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	size, _ := strconv.Atoi(c.Query("size"))
	if size < 0 {
		size = 0
	}
	if size > 500 {
		size = 500
	}

	res, err := dao.NewAlert().Page(page, size, dao.AlertFilter{
		Seg:  c.Query("seg"),
		Host: c.Query("host"),
		Kw:   c.Query("kw"),
	})
	if err != nil {
		log.Error(err)
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(&AlertListOut{
		List:    res.List,
		Count:   res.Total,
		Page:    page,
		Size:    size,
		HasMore: size > 0 && page*size < res.Total,
		Unread:  res.Unread,
		Counts:  res.Counts,
		Hosts:   res.Hosts,
	}, "")
	return
}

// AlertReadAll 全部标记为已读
func AlertReadAll(c *ginHelper.GinCtx) {
	if err := dao.NewAlert().ReadAll(); err != nil {
		log.Error(err)
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("", "已全部标记为已读")
	return
}

// AlertWebsite 返回指定站点的报警。
func AlertWebsite(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	list, err := dao.NewAlert().GetAtWebsite(hostId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	data := &AlertListOut{
		List:  list,
		Count: len(list),
	}

	c.APIOutPut(data, "")
	return
}

// AlertRead 标记单条报警已读。
func AlertRead(c *ginHelper.GinCtx) {
	id := c.Param("id")

	err := dao.NewAlert().Read(id)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("标记成功", "标记成功")
	return
}

type AlertIdsParam struct {
	Ids []string `json:"ids"`
}

func normalizeAlertIds(ids []string) []string {
	const maxBatch = 500

	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= maxBatch {
			break
		}
	}
	return out
}

// AlertBatchRead 批量标记已读。
func AlertBatchRead(c *ginHelper.GinCtx) {
	param := &AlertIdsParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数错误")
		return
	}

	ids := normalizeAlertIds(param.Ids)
	if len(ids) == 0 {
		c.APIOutPutError(nil, "请选择要标记的报警")
		return
	}

	n, err := dao.NewAlert().ReadBatch(ids)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(map[string]int{"count": n}, fmt.Sprintf("已标记 %d 条报警为已读", n))
	return
}

// AlertBatchDel 批量删除报警。
func AlertBatchDel(c *ginHelper.GinCtx) {
	param := &AlertIdsParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数错误")
		return
	}

	ids := normalizeAlertIds(param.Ids)
	if len(ids) == 0 {
		c.APIOutPutError(nil, "请选择要删除的报警")
		return
	}

	n, err := dao.NewAlert().DelBatch(ids)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(map[string]int{"count": n}, fmt.Sprintf("已删除 %d 条报警", n))
	return
}

// AlertInfo 返回单条报警详情。
func AlertInfo(c *ginHelper.GinCtx) {
	id := c.Param("id")

	data, err := dao.NewAlert().Get(id)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(data, "")
	return
}

// AlertDel 删除单条报警。
func AlertDel(c *ginHelper.GinCtx) {
	id := c.Param("id")

	err := dao.NewAlert().Del(id)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

// AlertClear 清空指定站点的报警。
func AlertClear(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	err := dao.NewAlert().Clear(hostId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

// AlertAllClear 清空全部报警。
func AlertAllClear(c *ginHelper.GinCtx) {
	err := dao.NewAlert().ClearAll()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}
