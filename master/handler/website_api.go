package handler

import (
	"fmt"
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
	MonitorProbes            string `json:"monitorProbes"`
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
}

func analysisWebsiteAddParam(c *ginHelper.GinCtx) (*WebsiteAddParam, error) {
	param := &WebsiteAddParam{}
	if err := c.GetPostArgs(param); err != nil {
		return param, err
	}

	if len(param.Host) < 1 {
		return param, fmt.Errorf("参数错误: host不能为空")
	}

	// 参数校验原则：0 视为“未填写”用默认值；负数或超出合理范围直接报错，
	// 不再静默改成默认值后返回成功。
	checkRange := func(name string, v, min, max int64) error {
		if v < 0 {
			return fmt.Errorf("%s 不能为负数", name)
		}
		if v > 0 && (v < min || v > max) {
			return fmt.Errorf("%s 需在 %d~%d 之间", name, min, max)
		}
		return nil
	}

	if err := checkRange("监测频率", param.MonitorRate, 1, 86400); err != nil {
		return param, err
	}
	if err := checkRange("对照组超时", param.ContrastTime, 100, 60000); err != nil {
		return param, err
	}
	if err := checkRange("Ping 超时", param.PingTime, 100, 60000); err != nil {
		return param, err
	}
	if err := checkRange("扫描深度", param.UriDepth, 1, 5); err != nil {
		return param, err
	}
	if err := checkRange("扫描频率", param.ScanRate, 1, 720); err != nil {
		return param, err
	}
	if err := checkRange("慢响应阈值", param.WebsiteSlowResponseTime, 100, 600000); err != nil {
		return param, err
	}
	if err := checkRange("连续失败次数", param.WebsiteSlowResponseCount, 1, 100); err != nil {
		return param, err
	}
	if err := checkRange("证书到期阈值", param.SSLCertificateExpire, 1, 3650); err != nil {
		return param, err
	}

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

	c.APIOutPut("创建成功", "创建成功")
	return
}

// WebsiteListOutItem 站点列表项：站点配置 + 当前状态与报警数。
type WebsiteListOutItem struct {
	*entity.Website
	AlertCount int `json:"alertCount"`
	State      int `json:"state"` // 0:未执行(没有监测器连接)  1:监测中  2:有报警
}

// WebsiteList 返回站点列表，状态来自最近一次 Health 采样。
func WebsiteList(c *ginHelper.GinCtx) {
	data := make([]*WebsiteListOutItem, 0)
	websiteList, _, err := dao.NewWebsite().SelectList()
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

	now := time.Now().Unix()
	for _, v := range websiteList {
		alertLen := alertCounts[v.HostID]

		state := dao.SiteState(statusByHost[v.HostID], v.MonitorRate, now)

		data = append(data, &WebsiteListOutItem{
			Website:    v,
			AlertCount: alertLen,
			State:      state,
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

// AllWebsite 供探针拉取全部站点配置（/data/all/website）。
func AllWebsite(c *ginHelper.GinCtx) {
	data := make([]*WebsiteDataOut, 0)
	obj := dao.NewWebsite()

	websiteList, _, err := obj.SelectList()
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	for _, v := range websiteList {
		rule, rErr := obj.GetAlarmRule(v.HostID)
		if rErr != nil {
			continue
		}

		data = append(data, &WebsiteDataOut{v, rule.WebsiteSlowResponseTime})
	}

	c.APIOutPut(data, "")
	return
}

type WebsiteDataOut struct {
	*entity.Website
	WebsiteSlowResponseTime int64 `json:"websiteSlowResponseTime"`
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

	data := &WebsiteDataOut{
		Website:                 website,
		WebsiteSlowResponseTime: rule.WebsiteSlowResponseTime,
	}

	c.APIOutPut(data, "")
	return
}

// buildWebsite 用请求参数构造站点实体。
func buildWebsite(hostID string, param *WebsiteAddParam) *entity.Website {
	return &entity.Website{
		Host:          param.Host,
		HostID:        hostID,
		MonitorRate:   param.MonitorRate,
		ContrastUrl:   param.ContrastUrl,
		ContrastTime:  param.ContrastTime,
		Ping:          param.Ping,
		PingTime:      param.PingTime,
		Notes:         param.Notes,
		MonitorProbes: param.MonitorProbes,
		WebhookURL:    param.WebhookURL,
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

	c.APIOutPut("修改监测配置成功", "修改监测配置成功")
	return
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

// RequesterCreateTab 新建请求器标签页。
func RequesterCreateTab(c *ginHelper.GinCtx) {
	err := dao.NewRequestTool().SetRequestNowList(&entity.RequestNowList{
		Id:   utils.IDStr(),
		Name: "新建请求",
		Time: time.Now().Unix(),
	})

	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

// RequesterCloseTab 关闭标签页。
func RequesterCloseTab(c *ginHelper.GinCtx) {
	hostId := c.Param("reqId")

	err := dao.NewRequestTool().DelRequestNowList(hostId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

type RequesterExecuteParam struct {
	ReqId        string         `json:"reqId"`        // 请求id 确认当前窗口
	Name         string         `json:"name"`         // api name
	Note         string         `json:"note"`         // api note
	Method       string         `json:"method"`       // 请求类型
	Url          string         `json:"url"`          // 请求url
	Header       map[string]any `json:"header"`       // 请求header
	BodyType     string         `json:"bodyType"`     // 请求body type
	BodyJson     string         `json:"bodyJson"`     // body json
	BodyFromData map[string]any `json:"bodyFromData"` // body from-data
	BodyXWWWFrom map[string]any `json:"bodyXWWWFrom"` // body x-www-from
	BodyXml      string         `json:"bodyXml"`      // body xml
	BodyText     string         `json:"bodyText"`     // body text
}

// parseRequesterExecuteParam 解析并校验请求器执行参数，Method 统一转大写。
func parseRequesterExecuteParam(c *ginHelper.GinCtx) (*RequesterExecuteParam, error) {
	param := &RequesterExecuteParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, err
	}

	param.Method = strings.ToUpper(param.Method)
	if !isMethod(param.Method) {
		return nil, fmt.Errorf("未知的请求类型")
	}
	if len(param.Url) < 1 {
		return nil, fmt.Errorf("请求地址为空")
	}
	if param.ReqId == "" {
		return nil, fmt.Errorf("请求id为空")
	}
	if len(param.Name) == 0 {
		param.Name = "新建请求"
	}
	return param, nil
}

// executeRequesterGet 执行 GET 请求并整理成 RequestTool 记录。
// executeRequesterGet 执行 GET 请求并整理成 RequestTool 记录。
// 请求失败原因会写入响应体，便于在界面上直接看到（超时/SSRF 拦截等）。
// 避免裸 goroutine 里 panic 带崩进程。
func executeRequesterGet(param *RequesterExecuteParam) *entity.RequestTool {
	log.Info("get 请求...")

	out := &entity.RequestTool{
		ID:          param.ReqId,
		Name:        param.Name,
		Note:        param.Note,
		Method:      param.Method,
		Url:         param.Url,
		RequestTime: utils.NowDate(),
	}

	res, err := dao.SafeGet(param.Url)
	if err != nil {
		// 失败原因直接回显到响应体，方便在请求器界面排查
		log.Error(err)
		out.ResponseBody = "请求失败: " + err.Error()
		return out
	}

	out.ResponseCode = res.Code
	out.ResponseTime = res.Ms.String()
	out.ResponseBody = string(res.Body)
	out.ResponseHeader = res.Header
	out.ResponseCookie = res.Cookies
	out.RequestHeader = res.RequestHead
	out.HostIP = res.RemoteAddr
	return out
}

// RequesterExecute 执行请求器里的请求并记录结果。
// 目前只实现了 GET，其他方法先返回占位提示。
func RequesterExecute(c *ginHelper.GinCtx) {
	param, err := parseRequesterExecuteParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	switch param.Method {
	case "GET":
		out := executeRequesterGet(param)
		if addErr := dao.NewRequestTool().Add(out); addErr != nil {
			log.Error(addErr)
		}
		c.APIOutPut(out, "")
		return

	case "POST":
		log.Info("post 请求...")
	case "PUT":
		log.Info("put 请求...")
	case "DELETE":
		log.Info("delete 请求...")
	case "OPTIONS":
		log.Info("options 请求...")
	case "HEAD":
		log.Info("head 请求...")
	}

	c.APIOutPut("todo...", "")
	return
}

func isMethod(method string) bool {
	rse := false
	method = strings.ToUpper(method)

	for _, v := range []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "HEAD"} {
		if method == v {
			rse = true
			break
		}
	}

	return rse
}

// RequesterGetData 读取标签页内容。
func RequesterGetData(c *ginHelper.GinCtx) {
	reqId := c.Param("reqId")

	data, err := dao.NewRequestTool().GetAtID(reqId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(data, "成功")
	return
}

// RequesterList 返回当前打开的标签页列表。
func RequesterList(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().GetRequestNowList()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(data, "成功")
	return
}

type OutRequesterHistoryList struct {
	Id     string `json:"id"`
	Method string `json:"method"`
	Name   string `json:"name"`
}

// RequesterHistoryList 返回请求历史。
func RequesterHistoryList(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().History()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	list := make([]*OutRequesterHistoryList, 0)

	for _, v := range data {
		list = append(list, &OutRequesterHistoryList{
			Id:     v.ID,
			Method: v.Method,
			Name:   v.Name,
		})
	}

	c.APIOutPut(list, "成功")
	return
}

// RequesterHistoryOpen 把历史请求重新加入标签页，供前端恢复编辑
func RequesterHistoryOpen(c *ginHelper.GinCtx) {
	reqId := c.Param("reqId")
	obj := dao.NewRequestTool()

	data, err := obj.GetAtID(reqId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if data.ID == "" {
		c.APIOutPutError(nil, "请求不存在")
		return
	}

	err = obj.SetRequestNowList(&entity.RequestNowList{
		Id:     data.ID,
		Method: data.Method,
		Url:    data.Url,
		Name:   data.Name,
		Time:   time.Now().Unix(),
	})
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("", "已打开")
	return
}

// RequesterHistoryDelete 删除请求历史。
func RequesterHistoryDelete(c *ginHelper.GinCtx) {
	reqId := c.Param("reqId")

	err := dao.NewRequestTool().HistoryDelete(reqId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	err = dao.NewRequestTool().DelRequestNowList(reqId)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

// RequesterDirCreat 创建请求器目录（暂未实现）。
func RequesterDirCreat(c *ginHelper.GinCtx) {
	c.APIOutPutError(nil, "请求器目录功能暂未实现")
}

// RequesterDirList 返回请求器目录列表（暂未实现）。
func RequesterDirList(c *ginHelper.GinCtx) {
	c.APIOutPutError(nil, "请求器目录功能暂未实现")
}

// RequesterDirJoin 把请求加入目录（暂未实现）。
func RequesterDirJoin(c *ginHelper.GinCtx) {
	c.APIOutPutError(nil, "请求器目录功能暂未实现")
}

type RequesterGlobalHeaderSetParam struct {
	List []*entity.RequesterGlobalHeader `json:"list"`
}

// RequesterGlobalHeaderSet 保存全局请求头。
func RequesterGlobalHeaderSet(c *ginHelper.GinCtx) {
	param := &RequesterGlobalHeaderSetParam{}
	err := c.GetPostArgs(param)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	err = dao.NewRequestTool().SetGlobalHeader(param.List)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

// RequesterGlobalHeaderGet 读取全局请求头。
func RequesterGlobalHeaderGet(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().GetGlobalHeader()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(data, "成功")
	return
}

// RequesterGlobalHeaderDel 删除全局请求头。
func RequesterGlobalHeaderDel(c *ginHelper.GinCtx) {
	key := c.Query("key")

	err := dao.NewRequestTool().DelGlobalHeader(key)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}
