package handler

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
	"website-monitor/master/subdomain"
)

// subdomainTasks 子域名探索任务管理器；完成后写入 BoltDB，重启后历史仍可查。
var subdomainTasks = subdomain.NewManager(func(task *entity.SubdomainTask) {
	if err := dao.NewSubdomain().Save(task); err != nil {
		log.Error("保存子域名探索结果失败: ", err)
	}
})

func init() {
	subdomainTasks.SetURLValidator(dao.CheckURLAllowed)
	subdomainTasks.SetSiteData(subdomainSiteData)
	subdomainTasks.SetIPGeo(subdomainIPGeo)
	subdomainTasks.SetIgnore(subdomainHostIgnored)
}

func subdomainIPGeo(ip string) (string, string) {
	res := dao.ResolveIP(ip)
	if res == nil {
		return "", ""
	}
	return res.Address, res.ISP
}

func subdomainHostIgnored(root, host string) bool {
	return dao.NewSubdomainIgnore().IsIgnored(root, host)
}

// subdomainSiteData 返回平台已监测站点的采集 URL/外链/JS/CSS/图片，作为子域发现种子。
func subdomainSiteData(root string) ([]string, error) {
	list, _, err := dao.NewWebsite().SelectList()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, 128)
	for _, site := range list {
		if site == nil {
			continue
		}
		siteRoot, err := subdomain.NormalizeRoot(site.Host)
		if err != nil || siteRoot != root {
			continue
		}
		urls, err := dao.NewWebsite().GetWebSiteUrl(site.HostID)
		if err != nil || urls == nil {
			continue
		}
		out = append(out, urls.AllUri...)
		out = append(out, urls.ExtLink...)
		out = append(out, urls.JsLink...)
		out = append(out, urls.CssLink...)
		out = append(out, urls.ImgLink...)
	}
	return out, nil
}

// subdomainStartParam 启动参数。
type subdomainStartParam struct {
	Target            string   `json:"target"`
	Mode              string   `json:"mode"`
	Sources           []string `json:"sources"`
	Dict              string   `json:"dict"`
	DictID            string   `json:"dictId"`
	ExtraLabels       string   `json:"extraLabels"`
	Permute           bool     `json:"permute"`
	Recursive         bool     `json:"recursive"`
	CertSAN           *bool    `json:"certSan"`
	Takeover          *bool    `json:"takeover"`
	Concurrency       int      `json:"concurrency"`
	TimeoutMs         int64    `json:"timeoutMs"`
	BudgetMs          int64    `json:"budgetMs"`
	MaxCandidates     int      `json:"maxCandidates"`
	MaxHTTPHosts      int      `json:"maxHttpHosts"`
	ConfirmAuthorized bool     `json:"confirmAuthorized"`
}

// SubdomainStart 启动一次子域名探索。
func SubdomainStart(c *ginHelper.GinCtx) {
	param := &subdomainStartParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数解析失败: "+err.Error())
		return
	}

	root, err := subdomain.NormalizeRoot(param.Target)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	mode := strings.ToLower(strings.TrimSpace(param.Mode))
	if mode == "" {
		mode = "quick"
	}
	if mode != "quick" && mode != "standard" {
		c.APIOutPutError(nil, "模式仅支持 quick/standard")
		return
	}

	dict := strings.ToLower(strings.TrimSpace(param.Dict))
	if dict == "" {
		if mode == "quick" {
			dict = "small"
		} else {
			dict = "medium"
		}
	}
	if dict != "small" && dict != "medium" {
		c.APIOutPutError(nil, "字典仅支持 small/medium")
		return
	}

	extra := subdomain.SplitLabels(param.ExtraLabels)
	if len(param.ExtraLabels) > 4096 {
		c.APIOutPutError(nil, "额外字典过长")
		return
	}
	if len(extra) > 300 {
		extra = extra[:300]
	}
	if param.DictID != "" {
		dict, err := dao.NewSubdomainDict().Get(param.DictID)
		if err != nil {
			c.APIOutPutError(nil, "自定义字典不存在或已删除")
			return
		}
		more := append([]string(nil), dict.Labels...)
		if len(more) > 5000 {
			more = more[:5000]
		}
		extra = append(extra, more...)
		if len(extra) > 5000 {
			extra = extra[:5000]
		}
	}

	sources := normalizeSubdomainSources(param.Sources, mode)
	if len(param.Sources) > 0 && len(sources) == 0 {
		c.APIOutPutError(nil, "数据源无效，请刷新页面后重试")
		return
	}
	if len(sources) == 0 {
		c.APIOutPutError(nil, "请至少选择一个数据源")
		return
	}

	// 主动枚举/爬虫/排列/递归需要用户确认授权；纯被动源不强制。
	needAuth := subdomain.NeedsAuthorize(sources) || param.Permute || param.Recursive
	if needAuth && !param.ConfirmAuthorized {
		c.APIOutPutError(nil, "字典枚举/网页爬虫/排列递归会主动向目标发起请求，请先确认已获得目标授权")
		return
	}

	concurrency := clampInt(param.Concurrency, 10, 200, 40)
	timeoutMs := clampInt64(param.TimeoutMs, 500, 5000, 1500)
	budgetMs := clampInt64(param.BudgetMs, 30000, 600000, defaultSubdomainBudget(mode))
	maxCandidates := clampInt(param.MaxCandidates, 500, 15000, defaultSubdomainCandidates(mode))
	maxHTTP := clampInt(param.MaxHTTPHosts, 20, 500, 200)

	resolvers := subdomainResolvers()
	certSAN := true
	if param.CertSAN != nil {
		certSAN = *param.CertSAN
	}
	takeover := true
	if param.Takeover != nil {
		takeover = *param.Takeover
	}

	cfg := &subdomain.Config{
		Root:           root,
		Mode:           mode,
		Sources:        sources,
		Dict:           dict,
		ExtraLabels:    extra,
		Permute:        param.Permute,
		Recursive:      param.Recursive,
		RecursiveDepth: 1,
		CertSAN:        certSAN,
		Takeover:       takeover,
		Concurrency:    concurrency,
		MaxCandidates:  maxCandidates,
		MaxHTTPHosts:   maxHTTP,
		MaxCrawlPages:  20,
		QueryTimeout:   time.Duration(timeoutMs) * time.Millisecond,
		HTTPTimeout:    8 * time.Second,
		Budget:         time.Duration(budgetMs) * time.Millisecond,
		Resolvers:      resolvers,
	}

	task, err := subdomainTasks.Start(cfg)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}

	c.APIOutPut(map[string]any{
		"taskId":    task.ID,
		"root":      root,
		"mode":      mode,
		"dict":      dict,
		"dictId":    param.DictID,
		"sources":   sources,
		"permute":   param.Permute,
		"recursive": param.Recursive,
		"certSan":   certSAN,
		"takeover":  takeover,
		"note":      "免费源可能限流/超时；单源失败不影响其他源，结果以 DNS 与 HTTP 验证为准",
	}, "探索已开始")
}

// SubdomainTaskStatus 返回进度；完成时带结果。
func SubdomainTaskStatus(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.Param("taskId"))
	task, err := getSubdomainTask(id, true)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	// 运行中不返回半成品结果，避免前端表格忽大忽小。
	if task.Status != entity.SubdomainStatusDone &&
		task.Status != entity.SubdomainStatusError &&
		task.Status != entity.SubdomainStatusCanceled {
		task.Hosts = nil
	}
	c.APIOutPut(task, "")
}

// SubdomainTaskResult 分页/筛选返回结果。
func SubdomainTaskResult(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.GetQuery("taskId"))
	task, err := getSubdomainTask(id, true)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	page := clampInt(atoiDefault(c.GetQuery("page"), 1), 1, 100000, 1)
	size := clampInt(atoiDefault(c.GetQuery("size"), 300), 10, 5000, 300)
	state := strings.ToLower(strings.TrimSpace(c.GetQuery("state")))
	source := strings.ToLower(strings.TrimSpace(c.GetQuery("source")))
	kw := strings.ToLower(strings.TrimSpace(c.GetQuery("kw")))
	wildcard := strings.TrimSpace(c.GetQuery("wildcard"))

	all := task.Hosts
	if all == nil {
		all = []*entity.SubdomainHost{}
	}
	filtered := make([]*entity.SubdomainHost, 0, len(all))
	for _, h := range all {
		if state != "" && state != "all" && h.State != state {
			continue
		}
		if source != "" && source != "all" && !hostHasSource(h, source) {
			continue
		}
		if wildcard == "1" && !h.Wildcard {
			continue
		}
		if wildcard == "0" && h.Wildcard {
			continue
		}
		if kw != "" {
			text := hostSearchText(h)
			if !strings.Contains(text, kw) {
				continue
			}
		}
		filtered = append(filtered, h)
	}

	start := (page - 1) * size
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + size
	if end > len(filtered) {
		end = len(filtered)
	}
	list := filtered[start:end]
	hasMore := end < len(filtered)

	c.APIOutPut(map[string]any{
		"taskId":  task.ID,
		"root":    task.Root,
		"status":  task.Status,
		"counts":  task.Counts,
		"total":   len(filtered),
		"page":    page,
		"size":    size,
		"hasMore": hasMore,
		"list":    list,
		"notes":   task.Notes,
	}, "")
}

// SubdomainTaskCancel 取消任务。
func SubdomainTaskCancel(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.Param("taskId"))
	if err := subdomainTasks.Cancel(id); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "任务已取消")
}

// SubdomainHistory 历史任务摘要。
func SubdomainHistory(c *ginHelper.GinCtx) {
	root := strings.TrimSpace(c.GetQuery("root"))
	if root != "" {
		r, err := subdomain.NormalizeRoot(root)
		if err != nil {
			c.APIOutPutError(err, err.Error())
			return
		}
		root = r
	}
	limit := clampInt(atoiDefault(c.GetQuery("limit"), 30), 1, 100, 30)
	list, err := dao.NewSubdomain().History(root, limit)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(map[string]any{"list": list, "root": root}, "")
}

// SubdomainDelete 删除一条历史任务。
func SubdomainDelete(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.Param("taskId"))
	if err := dao.NewSubdomain().Delete(id); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	subdomainTasks.Forget(id)
	c.APIOutPut("成功", "已删除")
}

// SubdomainClear 清空历史任务。
func SubdomainClear(c *ginHelper.GinCtx) {
	if err := dao.NewSubdomain().Clear(); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("成功", "已清空")
}

// SubdomainSources 数据源与限制元信息。
func SubdomainSources(c *ginHelper.GinCtx) {
	c.APIOutPut(map[string]any{
		"sources":        subdomain.SourceInfos(),
		"defaults":       subdomain.DefaultSourceKeys(),
		"maxCandidates":  15000,
		"maxHTTPHosts":   500,
		"maxCrawlPages":  20,
		"maxRunning":     2,
		"maxBudgetMs":    600000,
		"defaultTimeout": 1500,
	}, "")
}

// SubdomainExport 导出 CSV/XLSX。
func SubdomainExport(c *ginHelper.GinCtx) {
	id := strings.TrimSpace(c.GetQuery("taskId"))
	format := strings.ToLower(strings.TrimSpace(c.GetQuery("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "xlsx" {
		c.APIOutPutError(nil, "仅支持导出 csv 或 xlsx")
		return
	}

	task, err := getSubdomainTask(id, true)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if len(task.Hosts) == 0 {
		c.APIOutPutError(nil, "任务没有可导出的结果")
		return
	}

	var (
		body        []byte
		contentType string
	)
	if format == "csv" {
		body, err = subdomain.ExportCSV(task)
		contentType = "text/csv; charset=utf-8"
	} else {
		body, err = subdomain.ExportXLSX(task)
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	if err != nil {
		log.Error("导出子域名结果失败: ", err)
		c.APIOutPutError(err, "导出失败: "+err.Error())
		return
	}

	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", subdomain.ExportFilename(task, format)))
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, contentType, body)
}

// SubdomainAddMonitor 批量把探索结果加入站点监测。
type subdomainAddMonitorParam struct {
	TaskID string   `json:"taskId"`
	Hosts  []string `json:"hosts"`
}

type subdomainAddMonitorOut struct {
	Added   []string          `json:"added"`
	Skipped []string          `json:"skipped"`
	Failed  []subdomainAddErr `json:"failed"`
	Message string            `json:"message"`
}

type subdomainAddErr struct {
	Host string `json:"host"`
	Msg  string `json:"msg"`
}

// SubdomainAddMonitor 把勾选的存活子域批量加入监测，已存在/非存活/不可访问的分别跳过或报错。
func SubdomainAddMonitor(c *ginHelper.GinCtx) {
	param := &subdomainAddMonitorParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数解析失败")
		return
	}
	if param.TaskID == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	if len(param.Hosts) == 0 {
		c.APIOutPutError(nil, "请至少选择一个子域名")
		return
	}
	if len(param.Hosts) > 20 {
		c.APIOutPutError(nil, "单次最多加入 20 个子域名，请分批操作")
		return
	}

	task, err := getSubdomainTask(param.TaskID, true)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if task.Status != entity.SubdomainStatusDone {
		c.APIOutPutError(nil, "任务未完成，暂不能加入监测")
		return
	}

	byHost := make(map[string]*entity.SubdomainHost, len(task.Hosts))
	for _, h := range task.Hosts {
		if h != nil {
			byHost[h.Host] = h
		}
	}

	existing := make(map[string]bool)
	if sites, _, err := dao.NewWebsite().SelectList(); err == nil {
		for _, site := range sites {
			if site != nil {
				existing[dao.NormalizeDomain(site.Host)] = true
			}
		}
	}
	seen := make(map[string]bool)

	out := &subdomainAddMonitorOut{
		Added:   make([]string, 0),
		Skipped: make([]string, 0),
		Failed:  make([]subdomainAddErr, 0),
	}
	for _, host := range param.Hosts {
		h := subdomain.NormalizeHost(host, task.Root)
		if h == "" {
			out.Failed = append(out.Failed, subdomainAddErr{Host: host, Msg: "不是目标根域下的合法子域名"})
			continue
		}
		if seen[h] {
			continue
		}
		seen[h] = true
		if existing[h] {
			out.Skipped = append(out.Skipped, h+"（已存在监测）")
			continue
		}
		hostInfo := byHost[h]
		if hostInfo == nil || hostInfo.State != entity.SubdomainStateAlive {
			out.Failed = append(out.Failed, subdomainAddErr{Host: h, Msg: "仅“存活”结果可加入监测，请先确认可访问"})
			continue
		}

		var lastErr error
		for _, scheme := range []string{"https", "http"} {
			url := scheme + "://" + h
			if err := addSubdomainToMonitor(url); err == nil {
				out.Added = append(out.Added, h)
				existing[h] = true
				lastErr = nil
				break
			} else {
				lastErr = err
			}
		}
		if lastErr != nil {
			out.Failed = append(out.Failed, subdomainAddErr{Host: h, Msg: truncateErr(lastErr.Error(), 120)})
		}
	}

	out.Message = fmt.Sprintf("已加入 %d 个，跳过 %d 个，失败 %d 个", len(out.Added), len(out.Skipped), len(out.Failed))
	c.APIOutPut(out, out.Message)
}

// addSubdomainToMonitor 用默认识别配置创建站点监测。
func addSubdomainToMonitor(url string) error {
	param := defaultSubdomainWebsiteParam(url)
	website := buildWebsite("", param)
	website.Created = time.Now().Unix()
	return dao.NewWebsite().Add(website, buildAlarmRule("", param), buildScanCheckUp("", param))
}

func defaultSubdomainWebsiteParam(host string) *WebsiteAddParam {
	return &WebsiteAddParam{
		Host:                     host,
		MonitorRate:              constname.DefaultMonitorRate,
		ContrastUrl:              constname.DefaultContrastUrl,
		ContrastTime:             constname.DefaultContrastTime,
		Ping:                     constname.DefaultPing,
		PingTime:                 constname.DefaultPingTime,
		UriDepth:                 constname.DefaultUriDepth,
		ScanRate:                 constname.DefaultScanRate,
		WebsiteSlowResponseTime:  3000,
		WebsiteSlowResponseCount: constname.DefaultWebsiteSlowResponseCount,
		SSLCertificateExpire:     constname.DefaultSSLCertificateExpire,
		HealthFailN:              constname.DefaultHealthFailN,
		RecoverN:                 constname.DefaultRecoverN,
		WarmupSec:                constname.DefaultWarmupSec,
		FlapWindowSec:            constname.DefaultFlapWindowSec,
		KeywordAlert:             dao.KeywordConf().DefaultOnNewSite,
		KeywordMinHits:           constname.DefaultKeywordMinHits,
	}
}

// SubdomainDiff 对比当前任务与同根域的上一个（或指定）任务。
func SubdomainDiff(c *ginHelper.GinCtx) {
	taskID := strings.TrimSpace(c.GetQuery("taskId"))
	baseID := strings.TrimSpace(c.GetQuery("baseTaskId"))
	task, err := getSubdomainTask(taskID, true)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if task.Status != entity.SubdomainStatusDone {
		c.APIOutPutError(nil, "任务未完成，暂不能对比")
		return
	}

	if baseID == "" {
		list, err := dao.NewSubdomain().History(task.Root, 10)
		if err != nil {
			c.APIOutPutError(err, err.Error())
			return
		}
		for _, item := range list {
			if item.ID != task.ID && item.Status == entity.SubdomainStatusDone && item.CreatedAt < task.CreatedAt {
				baseID = item.ID
				break
			}
		}
	}
	if baseID == "" || baseID == task.ID {
		c.APIOutPutError(nil, "没有可对比的历史任务，先完成一次同根域扫描")
		return
	}

	base, err := getSubdomainTask(baseID, true)
	if err != nil {
		c.APIOutPutError(nil, "对比任务不存在或已删除")
		return
	}
	if base.Root != task.Root || base.Status != entity.SubdomainStatusDone {
		c.APIOutPutError(nil, "只能对比同根域且已完成的两次任务")
		return
	}
	c.APIOutPut(subdomain.BuildDiff(task, base), "")
}

// SubdomainDictList 自定义字典列表。
func SubdomainDictList(c *ginHelper.GinCtx) {
	list, err := dao.NewSubdomainDict().List()
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(map[string]any{"list": list}, "")
}

// subdomainIgnoreParam 忽略/取消忽略参数。
type subdomainIgnoreParam struct {
	Root  string   `json:"root"`
	Hosts []string `json:"hosts"`
	Note  string   `json:"note"`
}

// SubdomainIgnore 批量把结果加入忽略名单（后续同根域任务自动排除）。
func SubdomainIgnore(c *ginHelper.GinCtx) {
	param := &subdomainIgnoreParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数解析失败")
		return
	}
	root, err := subdomain.NormalizeRoot(param.Root)
	if err != nil {
		c.APIOutPutError(err, "根域无效")
		return
	}
	if len(param.Hosts) == 0 || len(param.Hosts) > 50 {
		c.APIOutPutError(nil, "请选择 1-50 个子域名")
		return
	}
	if len([]rune(param.Note)) > 200 {
		param.Note = string([]rune(param.Note)[:200])
	}
	added := 0
	for _, raw := range param.Hosts {
		h := subdomain.NormalizeHost(raw, root)
		if h == "" {
			continue
		}
		if err := dao.NewSubdomainIgnore().Add(root, h, param.Note); err != nil {
			log.Error("保存子域名忽略项失败: ", err)
			continue
		}
		added++
	}
	c.APIOutPut(map[string]any{"added": added}, fmt.Sprintf("已忽略 %d 个", added))
}

// SubdomainUnignore 从忽略名单移除。
func SubdomainUnignore(c *ginHelper.GinCtx) {
	param := &subdomainIgnoreParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数解析失败")
		return
	}
	root, err := subdomain.NormalizeRoot(param.Root)
	if err != nil {
		c.APIOutPutError(err, "根域无效")
		return
	}
	removed := 0
	for _, raw := range param.Hosts {
		h := subdomain.NormalizeHost(raw, root)
		if h == "" {
			continue
		}
		if err := dao.NewSubdomainIgnore().Delete(root, h); err == nil {
			removed++
		}
	}
	c.APIOutPut(map[string]any{"removed": removed}, fmt.Sprintf("已取消忽略 %d 个", removed))
}

// SubdomainIgnoreList 忽略名单列表。
func SubdomainIgnoreList(c *ginHelper.GinCtx) {
	root := strings.TrimSpace(c.GetQuery("root"))
	if root != "" {
		var err error
		root, err = subdomain.NormalizeRoot(root)
		if err != nil {
			c.APIOutPutError(err, "根域无效")
			return
		}
	}
	list, err := dao.NewSubdomainIgnore().List(root)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(map[string]any{"list": list, "root": root}, "")
}

// SubdomainDictGet 读取完整字典（编辑用）。
func SubdomainDictGet(c *ginHelper.GinCtx) {
	dict, err := dao.NewSubdomainDict().Get(c.Param("id"))
	if err != nil {
		c.APIOutPutError(nil, "字典不存在或已删除")
		return
	}
	c.APIOutPut(dict, "")
}

// SubdomainDictSaveParam 保存字典参数。
type subdomainDictSaveParam struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// SubdomainDictSave 新增/更新自定义字典；内容按逗号/空白/换行拆分。
func SubdomainDictSave(c *ginHelper.GinCtx) {
	param := &subdomainDictSaveParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(err, "参数解析失败")
		return
	}
	name := strings.TrimSpace(param.Name)
	if name == "" || len(name) > 64 {
		c.APIOutPutError(nil, "字典名称需在 1-64 个字符之间")
		return
	}
	if len(param.Content) > 2<<20 {
		c.APIOutPutError(nil, "字典内容过大（最大 2MB）")
		return
	}
	labels := subdomain.SplitLabels(param.Content)
	if len(labels) == 0 {
		c.APIOutPutError(nil, "字典内容为空或没有合法标签")
		return
	}
	if len(labels) > 5000 {
		labels = labels[:5000]
	}
	dict, err := dao.NewSubdomainDict().Save(&entity.SubdomainDict{
		ID: param.ID, Name: name, Labels: labels,
	})
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(dict, "字典已保存")
}

// SubdomainDictDelete 删除自定义字典。
func SubdomainDictDelete(c *ginHelper.GinCtx) {
	if err := dao.NewSubdomainDict().Delete(c.Param("id")); err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut("成功", "字典已删除")
}

func truncateErr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func getSubdomainTask(id string, withHosts bool) (*entity.SubdomainTask, error) {
	if id == "" {
		return nil, fmt.Errorf("任务 id 为空")
	}
	if task, ok := subdomainTasks.Get(id, withHosts); ok {
		return task, nil
	}
	task, err := dao.NewSubdomain().Get(id)
	if err != nil {
		if err == dao.ISNULL {
			return nil, fmt.Errorf("任务不存在或已过期")
		}
		return nil, err
	}
	return task, nil
}

func normalizeSubdomainSources(input []string, mode string) []string {
	allowed := subdomain.SourceKeys()
	seen := map[string]bool{}
	out := make([]string, 0, len(input))
	for _, key := range input {
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" || !allowed[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	if len(out) > 0 {
		return out
	}
	// 前端明确传了源但全部非法时，不能悄悄回退默认源。
	if len(input) > 0 {
		return out
	}

	// 未指定时按模式取默认源。
	if mode == "quick" {
		for _, key := range []string{"certspotter", "hackertarget", "dict", "crawl", "site-data"} {
			if allowed[key] {
				out = append(out, key)
			}
		}
		return out
	}
	return subdomain.DefaultSourceKeys()
}

func defaultSubdomainBudget(mode string) int64 {
	if mode == "quick" {
		return 180000
	}
	return 300000
}

func defaultSubdomainCandidates(mode string) int {
	if mode == "quick" {
		return 3000
	}
	return 6000
}

// subdomainResolvers 使用配置里的前两台公共 DNS；枚举量大，不能像工具页那样扇出全部服务器。
func subdomainResolvers() []string {
	servers, _ := dnsx.LoadServers()
	out := make([]string, 0, 2)
	for _, s := range servers {
		if strings.TrimSpace(s.IP) == "" {
			continue
		}
		out = append(out, s.IP)
		if len(out) >= 2 {
			break
		}
	}
	if len(out) == 0 {
		out = []string{"223.5.5.5", "119.29.29.29"}
	}
	return out
}

func hostHasSource(h *entity.SubdomainHost, source string) bool {
	for _, s := range h.Sources {
		if s == source {
			return true
		}
	}
	return false
}

func hostSearchText(h *entity.SubdomainHost) string {
	if h == nil {
		return ""
	}
	parts := []string{h.Host, strings.Join(h.DNS.CNAME, " ")}
	if h.HTTP != nil {
		parts = append(parts, h.HTTP.Title, h.HTTP.Server, h.HTTP.CDN)
	}
	if h.Cert != nil {
		parts = append(parts, h.Cert.Subject, h.Cert.Issuer)
	}
	return strings.ToLower(strings.Join(parts, " "))
}

func atoiDefault(s string, def int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func clampInt(v, min, max, def int) int {
	if v == 0 {
		v = def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func clampInt64(v, min, max, def int64) int64 {
	if v == 0 {
		v = def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}
