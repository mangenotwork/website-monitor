package handler

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"website-monitor/master/business"

	gt "github.com/mangenotwork/gathertool"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
)

type WebsiteAddParam struct {
	Host                     string `json:"host"`
	Notes                    string `json:"notes"`
	MonitorProbes            string `json:"monitorProbes"`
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
	err := c.GetPostArgs(param)
	if err != nil {
		return param, err
	}

	if len(param.Host) < 1 {
		return param, fmt.Errorf("参数错误: host不能为空")
	}
	if param.MonitorRate < 1 {
		param.MonitorRate = constname.DefaultMonitorRate
	}

	// 对照组、Ping 允许留空：探针会跳过对应诊断，不阻断站点监测

	if param.ContrastTime < 1 {
		param.ContrastTime = constname.DefaultContrastTime
	}

	if param.PingTime < 1 {
		param.PingTime = constname.DefaultPingTime
	}

	if param.UriDepth < 1 {
		param.UriDepth = constname.DefaultUriDepth
	}

	if param.ScanRate < 1 {
		param.ScanRate = constname.DefaultScanRate
	}

	if param.WebsiteSlowResponseTime < 100 {
		return param, fmt.Errorf("网站响应慢不能小于100ms")
	}

	if param.WebsiteSlowResponseCount < 1 {
		param.WebsiteSlowResponseCount = constname.DefaultWebsiteSlowResponseCount
	}

	if param.SSLCertificateExpire < 1 {
		param.SSLCertificateExpire = constname.DefaultSSLCertificateExpire
	}

	return param, nil
}

func WebsiteAdd(c *ginHelper.GinCtx) {
	param, err := analysisWebsiteAddParam(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	website := &entity.Website{
		Host:          param.Host,
		MonitorRate:   param.MonitorRate,
		ContrastUrl:   param.ContrastUrl,
		ContrastTime:  param.ContrastTime,
		Ping:          param.Ping,
		PingTime:      param.PingTime,
		Notes:         param.Notes,
		MonitorProbes: param.MonitorProbes,
		Created:       time.Now().Unix(),
	}

	alarmRule := &entity.WebsiteAlarmRule{
		Host:                     param.Host,
		WebsiteSlowResponseTime:  param.WebsiteSlowResponseTime,
		WebsiteSlowResponseCount: param.WebsiteSlowResponseCount,
		SSLCertificateExpire:     param.SSLCertificateExpire,
		NotTDK:                   param.ScanTDK,
		BadLink:                  param.ScanBadLink,
		ExtLinkChange:            param.ScanExtLinks,
	}

	scan := &entity.WebsiteScanCheckUp{
		Host:         param.Host,
		ScanDepth:    param.UriDepth,
		ScanRate:     param.ScanRate,
		ScanTDK:      param.ScanTDK,
		ScanBadLink:  param.ScanBadLink,
		ScanExtLinks: param.ScanExtLinks,
	}

	err = dao.NewWebsite().Add(website, alarmRule, scan)
	if err != nil {
		c.APIOutPutError(err, "创建失败, err = "+err.Error())
		return
	}

	c.APIOutPut("创建成功", "创建成功")
	return
}

type WebsiteListOutItem struct {
	*entity.Website
	AlertCount int `json:"alertCount"`
	State      int `json:"state"` // 0:未执行(没有监测器连接)  1:监测中  2:有报警
}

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

type WebsiteConfOut struct {
	Base        *entity.Website            `json:"base"`
	AlarmRule   *entity.WebsiteAlarmRule   `json:"alarmRule"`
	ScanCheckUp *entity.WebsiteScanCheckUp `json:"scanCheckUp"`
}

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

func WebsiteDelete(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	err := dao.NewWebsite().Del(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	_ = dao.DeleteMonitorStatus(hostId)
	// 通知在线探针（含 master 内置探针）移除该站点，避免继续监测已删除的站点
	go dao.NoticeDelWebsite(hostId)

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

func WebsiteUrls(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	obj := dao.NewWebsite()

	data, err := obj.GetWebSiteUrl(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// 兼容历史脏数据：site//otherHost/path 这类错误拼接会在读取时清理
	if website, wErr := obj.Select(hostId); wErr == nil && website != nil {
		data.AllUri = dao.CleanWebsiteUrls(website.Host, data.AllUri)
	}

	c.APIOutPut(data, "")
	return
}

func WebsiteAllUrl(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	obj := dao.NewWebsite()

	data, err := obj.GetWebSiteUrl(hostId)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	badSet := make(map[string]struct{}, len(data.BadLink))
	for _, b := range data.BadLink {
		badSet[b] = struct{}{}
	}

	website, _ := obj.Select(hostId)
	all := data.AllUri
	if website != nil {
		all = dao.CleanWebsiteUrls(website.Host, all)

		// 首页已经由 Health 监测覆盖；已知 404 的页面不再进入随机池
		hostKey := strings.TrimRight(website.Host, "/")
		filtered := make([]string, 0, len(all))
		for _, u := range all {
			if strings.TrimRight(u, "/") == hostKey {
				continue
			}
			if _, bad := badSet[u]; bad {
				continue
			}
			filtered = append(filtered, u)
		}
		all = filtered
	}

	c.APIOutPut(all, "")
	return
}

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

func WebsiteEdit(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	param, err := analysisWebsiteAddParam(c)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	// 编辑配置不能重置创建时间：扫描周期按 Created 计算，重置会让扫描计划整体漂移
	created := time.Now().Unix()
	if old, sErr := dao.NewWebsite().Select(hostId); sErr == nil && old.Created > 0 {
		created = old.Created
	}

	website := &entity.Website{
		Host:          param.Host,
		HostID:        hostId,
		MonitorRate:   param.MonitorRate,
		ContrastUrl:   param.ContrastUrl,
		ContrastTime:  param.ContrastTime,
		Ping:          param.Ping,
		PingTime:      param.PingTime,
		Notes:         param.Notes,
		MonitorProbes: param.MonitorProbes,
		Created:       created,
	}

	alarmRule := &entity.WebsiteAlarmRule{
		Host:                     param.Host,
		HostID:                   hostId,
		WebsiteSlowResponseTime:  param.WebsiteSlowResponseTime,
		WebsiteSlowResponseCount: param.WebsiteSlowResponseCount,
		SSLCertificateExpire:     param.SSLCertificateExpire,
		NotTDK:                   param.ScanTDK,
		BadLink:                  param.ScanBadLink,
		ExtLinkChange:            param.ScanExtLinks,
	}

	scan := &entity.WebsiteScanCheckUp{
		Host:         param.Host,
		HostID:       hostId,
		ScanDepth:    param.UriDepth,
		ScanRate:     param.ScanRate,
		ScanTDK:      param.ScanTDK,
		ScanBadLink:  param.ScanBadLink,
		ScanExtLinks: param.ScanExtLinks,
	}

	err = dao.NewWebsite().Edit(website, alarmRule, scan)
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

	stat := map[string]int64{
		"count": data.Count,
		"avg":   0,
		"p95":   data.P95,
		"max":   data.Max,
	}
	if data.Count > 0 {
		stat["avg"] = data.Sum / data.Count
	}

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

func MonitorLog(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")
	day := c.GetQuery("day")

	data := dao.NewMonitorLogDao().ReadLog(hostId, day)
	c.APIOutPut(data, "")
	return
}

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

func WebsitePointAdd(c *ginHelper.GinCtx) {
	hostId := c.Param("hostId")

	param := &WebsitePointParam{}
	err := c.GetPostArgs(param)
	if err != nil {
		c.APIOutPutError(err, "参数或参数类型错误")
		return
	}

	ctx, _ := gt.Get(param.Uri)
	if business.AlertRuleCode(ctx.StateCode) {
		c.APIOutPutError(nil, fmt.Sprintf("%s请求失败，状态码:%d", param.Uri, ctx.StateCode))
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

func MonitorIPAddr(c *ginHelper.GinCtx) {
	dao.GetClientList2()
	c.APIOutPut("ok", "成功")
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

func AlertAllClear(c *ginHelper.GinCtx) {
	err := dao.NewAlert().ClearAll()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut("成功", "成功")
	return
}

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

func RequesterExecute(c *ginHelper.GinCtx) {
	param := &RequesterExecuteParam{}
	err := c.GetPostArgs(param)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	param.Method = strings.ToUpper(param.Method)
	if !isMethod(param.Method) {
		c.APIOutPutError(nil, "未知的请求类型")
		return
	}

	if len(param.Url) < 1 {
		c.APIOutPutError(nil, "请求地址为空")
		return
	}

	if len(param.Name) == 0 {
		param.Name = "新建请求"
	}

	if param.ReqId == "" {
		c.APIOutPutError(nil, "请求id为空")
		return
	}

	switch param.Method {

	case "GET":
		log.Info("get 请求...")
		ctx, err := gt.Get(param.Url)
		if err != nil {
			log.Error(err)
		}

		// TODO 设计输出，body根据Content-Type序列化
		// TODO 记录请求
		out := &entity.RequestTool{
			ID:     param.ReqId,
			Name:   param.Name,
			Note:   param.Note,
			Method: param.Method,
			Url:    param.Url,
			// TODO...
			//UserAgent      : ctx.Req    string            `json:"userAgent"`          // 指定userAgent
			//UserAgentRandom    int               `json:"userAgentRandom"`    // userAgent 随机
			//Header             map[string]string `json:"header"`             // header
			//Query              map[string]string `json:"query"`              // url上的请求参数
			//BodyFormData       map[string]string `json:"bodyFormData"`       // multipart/from-data
			//BodyFromUrlEncoded map[string]string `json:"bodyFromUrlEncoded"` // application/x-www-from-urlencoded
			//BodyJson           string            `json:"bodyJson"`           // application/json
			//BodyText           string            `json:"bodyText"`           // text/plain
			//IsOpenRetry        int               `json:"isOpenRetry"`        // 是否开启重试 0:关  1:开
			//RetryItems         int               `json:"retryItems"`         // 重试次数
			RequestTime:    utils.NowDate(),
			ResponseCode:   ctx.StateCode,
			ResponseTime:   ctx.Ms.String(),
			ResponseHeader: ctx.Resp.Header,
			ResponseCookie: ctx.Resp.Cookies(),
			ResponseBody:   string(ctx.RespBody),
			RequestHeader:  ctx.Req.Header,
			HostIP:         ctx.Req.RemoteAddr,
			HostIPAddr:     "",
		}
		addErr := dao.NewRequestTool().Add(out)
		if addErr != nil {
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

func RequesterDirCreat(c *ginHelper.GinCtx) {
	log.Info(c)
}

func RequesterDirList(c *ginHelper.GinCtx) {
	log.Info(c)
}

func RequesterDirJoin(c *ginHelper.GinCtx) {
	log.Info(c)
}

type RequesterGlobalHeaderSetParam struct {
	List []*entity.RequesterGlobalHeader `json:"list"`
}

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

func RequesterGlobalHeaderGet(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().GetGlobalHeader()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	c.APIOutPut(data, "成功")
	return
}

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
