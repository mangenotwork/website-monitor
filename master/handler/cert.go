package handler

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"website-monitor/master/certtask"
	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"
)

// 证书状态：前端按这些状态做颜色与筛选。
const (
	CertStatusOK        = "ok"        // 正常
	CertStatusWarn      = "warn"      // 临期（剩余天数 <= 站点阈值）
	CertStatusExpired   = "expired"   // 已过期
	CertStatusUnchecked = "unchecked" // 还没有证书数据
	CertStatusNoHTTPS   = "nohttps"   // HTTP 站点，没有证书
)

// certProbeSnapshot 某个站点在所有探针里最新的一份证书样本。
type certProbeSnapshot struct {
	Days       int64
	TLSVersion string
	At         int64
	Probe      string
}

// CertSummaryOut 证书监测页顶部统计。
type CertSummaryOut struct {
	Total     int `json:"total"`
	HTTPS     int `json:"https"`
	OK        int `json:"ok"`
	Warn      int `json:"warn"`
	Expired   int `json:"expired"`
	Unchecked int `json:"unchecked"`
	NoHTTPS   int `json:"noHTTPS"`
}

// CertItemOut 证书监测页/站点列表使用的证书状态。
type CertItemOut struct {
	HostID             string `json:"hostID"`
	Host               string `json:"host"`
	Notes              string `json:"notes"`
	HTTPS              bool   `json:"https"`
	Status             string `json:"status"`
	Days               int64  `json:"days"`
	Limit              int64  `json:"limit"`
	TLSVersion         string `json:"tlsVersion"`
	NotAfter           int64  `json:"notAfter"`
	Issuer             string `json:"issuer"`
	Subject            string `json:"subject"`
	DNSNames           string `json:"dnsNames"`
	PublicKeyAlgorithm string `json:"publicKeyAlgorithm"`
	SignatureAlgorithm string `json:"signatureAlgorithm"`
	Source             string `json:"source"` // probe / collect / none
	CheckedAt          int64  `json:"checkedAt"`
	Probe              string `json:"probe"`
	DetailStale        bool   `json:"detailStale"`
	Message            string `json:"message,omitempty"`
}

// CertListOut 证书监测页列表响应。
type CertListOut struct {
	Summary     *CertSummaryOut `json:"summary"`
	List        []*CertItemOut  `json:"list"`
	GeneratedAt int64           `json:"generatedAt"`
}

// certTaskManager 批量证书检测的内存任务表。
var certTaskManager = certtask.NewManager()

// certLimitOf 返回站点证书到期预警阈值，未配置时用默认值。
func certLimitOf(rule *entity.WebsiteAlarmRule) int64 {
	if rule != nil && rule.SSLCertificateExpire > 0 {
		return rule.SSLCertificateExpire
	}
	return constname.DefaultSSLCertificateExpire
}

// isHTTPSHost 判断站点是否是 HTTPS（证书检测只对 HTTPS 有意义）。
func isHTTPSHost(host string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(host)), "https://")
}

// daysUntil 计算距离到期还有多少天；负数表示已过期多少天（向下取整）。
func daysUntil(notAfter, now int64) int64 {
	diff := notAfter - now
	if diff >= 0 {
		return diff / 86400
	}
	return -((-diff + 86399) / 86400)
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// classifyCertStatus 把剩余天数换算成页面状态。
func classifyCertStatus(days, limit int64) string {
	if days < 0 {
		return CertStatusExpired
	}
	if days <= limit {
		return CertStatusWarn
	}
	return CertStatusOK
}

// latestCertProbe 从某个站点的探针状态里取 CertAt 最新的一份证书样本。
func latestCertProbe(statuses []*dao.MonitorStatus) *certProbeSnapshot {
	var best *certProbeSnapshot
	for _, st := range statuses {
		if st == nil || st.CertAt <= 0 || st.CertTLSVersion == "" {
			continue
		}
		if best == nil || st.CertAt > best.At {
			best = &certProbeSnapshot{
				Days:       st.CertDays,
				TLSVersion: st.CertTLSVersion,
				At:         st.CertAt,
				Probe:      st.Probe,
			}
		}
	}
	return best
}

// buildCertItem 合并「探针证书样本」与「站点采集的证书详情」，按更新时间选择主数据源。
//
// 探针每个 Health 样本都有 certDays/TLS，胜在新鲜；站点采集带颁发者/SAN 等完整字段，
// 但只在创建/手动采集/立即检测时更新。两者用时间戳比较，列表同时展示来源与检测时间。
func buildCertItem(site *entity.Website, rule *entity.WebsiteAlarmRule, probe *certProbeSnapshot, info *entity.WebsiteInfo, now int64) *CertItemOut {
	item := &CertItemOut{Limit: certLimitOf(rule)}
	if site == nil {
		item.HTTPS = false
		item.Status = CertStatusNoHTTPS
		return item
	}

	item.HostID = site.HostID
	item.Host = site.Host
	item.Notes = site.Notes
	item.HTTPS = isHTTPSHost(site.Host)

	var cert *entity.SSLCertificateInfo
	var infoAt int64
	if info != nil {
		cert = info.SSLCertificateInfo
		infoAt = info.CollectedAt
	}
	if probe != nil && probe.TLSVersion != "" {
		item.HTTPS = true
		item.TLSVersion = probe.TLSVersion
		item.Probe = probe.Probe
	}
	if !item.HTTPS {
		item.Status = CertStatusNoHTTPS
		item.Message = "HTTP 站点没有 SSL 证书"
		return item
	}

	var certNotAfter int64
	if cert != nil {
		if cert.NotAfter > 0 {
			certNotAfter = cert.NotAfter
		}
		item.Issuer = cert.Issuer
		item.Subject = cert.Subject
		item.DNSNames = cert.DNSName
		item.PublicKeyAlgorithm = cert.PublicKeyAlgorithm
		item.SignatureAlgorithm = cert.SignatureAlgorithm
	}

	probeAt := int64(0)
	if probe != nil {
		probeAt = probe.At
	}

	useProbe := probe != nil && probe.TLSVersion != "" && probeAt >= infoAt
	switch {
	case useProbe:
		item.Source = "probe"
		item.CheckedAt = probeAt
		item.Days = probe.Days
		item.Status = classifyCertStatus(probe.Days, item.Limit)
		if certNotAfter > 0 && abs64(daysUntil(certNotAfter, probeAt)-probe.Days) <= 2 {
			// 采集详情与探针样本对得上，用精确到期时间
			item.NotAfter = certNotAfter
			item.DetailStale = infoAt == 0 || infoAt < probeAt
		} else {
			// 没有详情或证书已续期：用探针时间 + 剩余天数估算
			item.NotAfter = probeAt + probe.Days*86400
			item.DetailStale = true
		}
		if item.DetailStale && item.Message == "" {
			item.Message = "证书详情来自上次采集，可能已过期，建议立即检测"
		}

	case certNotAfter > 0:
		item.Source = "collect"
		item.CheckedAt = infoAt
		item.NotAfter = certNotAfter
		item.Days = daysUntil(certNotAfter, now)
		item.Status = classifyCertStatus(item.Days, item.Limit)
		if infoAt <= 0 || now-infoAt > 7*86400 {
			item.DetailStale = true
			item.Message = "证书详情超过 7 天未刷新，建议立即检测"
		}

	default:
		item.Source = "none"
		item.Status = CertStatusUnchecked
		item.Message = "还没有证书数据，点「立即检测」"
	}
	return item
}

// certItemForHost 读取单个站点的证书状态（供立即检测返回与站点列表复用）。
func certItemForHost(hostID string) (*CertItemOut, error) {
	site, err := dao.NewWebsite().Select(hostID)
	if err != nil {
		return nil, err
	}

	var statuses []*dao.MonitorStatus
	all, _ := dao.GetMonitorStatuses()
	for _, st := range all {
		if st != nil && st.HostID == hostID {
			statuses = append(statuses, st)
		}
	}

	info, _ := dao.NewWebsite().GetInfo(hostID)
	rule, _ := dao.NewWebsite().GetAlarmRule(hostID)
	return buildCertItem(site, rule, latestCertProbe(statuses), info, time.Now().Unix()), nil
}

// CertPage 渲染证书监测页。
func CertPage(c *gin.Context) {
	c.HTML(
		http.StatusOK,
		"cert.html",
		ginH(gin.H{
			"nav": "cert",
		}),
	)
}

// CertList 返回全部站点的证书状态，供证书监测页与站点列表使用。
func CertList(c *ginHelper.GinCtx) {
	websiteDao := dao.NewWebsite()

	sites, _, err := websiteDao.SelectList()
	if err != nil {
		c.APIOutPutError(err, "读取站点列表失败: "+err.Error())
		return
	}

	rules, ruleErr := websiteDao.GetAllAlarmRules()
	if ruleErr != nil {
		log.Error("读取证书阈值失败: ", ruleErr)
		rules = nil
	}

	statuses, statusErr := dao.GetMonitorStatuses()
	if statusErr != nil {
		log.Error("读取探针状态失败: ", statusErr)
		statuses = nil
	}
	statusByHost := make(map[string][]*dao.MonitorStatus, len(sites))
	for _, st := range statuses {
		if st != nil {
			statusByHost[st.HostID] = append(statusByHost[st.HostID], st)
		}
	}

	infos, infoErr := websiteDao.GetAllInfo()
	if infoErr != nil {
		log.Error("读取站点信息失败: ", infoErr)
		infos = nil
	}

	now := time.Now().Unix()
	list := make([]*CertItemOut, 0, len(sites))
	summary := &CertSummaryOut{Total: len(sites)}
	for _, site := range sites {
		item := buildCertItem(site, rules[site.HostID], latestCertProbe(statusByHost[site.HostID]), infos[site.HostID], now)
		list = append(list, item)

		if !item.HTTPS {
			summary.NoHTTPS++
			continue
		}
		summary.HTTPS++
		switch item.Status {
		case CertStatusOK:
			summary.OK++
		case CertStatusWarn:
			summary.Warn++
		case CertStatusExpired:
			summary.Expired++
		default:
			summary.Unchecked++
		}
	}

	// 已过期 → 临期 → 未检测 → 正常 → 无 HTTPS；同状态按剩余天数从少到多
	rank := func(item *CertItemOut) int {
		switch item.Status {
		case CertStatusExpired:
			return 0
		case CertStatusWarn:
			return 1
		case CertStatusUnchecked:
			return 2
		case CertStatusOK:
			return 3
		default:
			return 4
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.HTTPS && b.HTTPS && a.Days != b.Days {
			return a.Days < b.Days
		}
		return a.Host < b.Host
	})

	c.APIOutPut(&CertListOut{
		Summary:     summary,
		List:        list,
		GeneratedAt: now,
	}, "")
}

// CertCheck 立即检测单个站点证书：master 本地重新 TLS 握手并回写采集详情。
func CertCheck(c *ginHelper.GinCtx) {
	hostID := c.Param("hostId")
	if hostID == "" {
		c.APIOutPutError(nil, "站点 ID 为空")
		return
	}

	site, err := dao.NewWebsite().Select(hostID)
	if err != nil {
		c.APIOutPutError(err, "站点不存在或已删除")
		return
	}
	if !isHTTPSHost(site.Host) {
		c.APIOutPutError(nil, "HTTP 站点没有 SSL 证书，无需检测")
		return
	}

	cert, ok := dao.GetCertificateInfo(site.Host)
	if !ok || cert == nil || cert.NotAfter <= 0 {
		c.APIOutPutError(nil, "未能读取证书，请确认站点 HTTPS 可访问、443 端口可达")
		return
	}
	if err := dao.NewWebsite().SaveCertificateInfo(hostID, cert); err != nil {
		c.APIOutPutError(err, "保存证书信息失败: "+err.Error())
		return
	}

	item, err := certItemForHost(hostID)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	item.Message = "检测完成"
	c.APIOutPut(item, "检测完成")
}

// CertCheckAll 批量检测全部 HTTPS 站点：后台 4 并发执行，页面轮询任务进度。
func CertCheckAll(c *ginHelper.GinCtx) {
	sites, _, err := dao.NewWebsite().SelectList()
	if err != nil {
		c.APIOutPutError(err, "读取站点列表失败: "+err.Error())
		return
	}
	rules, _ := dao.NewWebsite().GetAllAlarmRules()

	jobs := make([]*entity.Website, 0, len(sites))
	for _, site := range sites {
		if site != nil && isHTTPSHost(site.Host) {
			jobs = append(jobs, site)
		}
	}
	if len(jobs) == 0 {
		c.APIOutPutError(nil, "没有需要检测的 HTTPS 站点")
		return
	}

	task := certTaskManager.Create(len(jobs))
	go runCertBatch(task.ID, jobs, rules)

	c.APIOutPut(map[string]any{
		"taskId": task.ID,
		"total":  len(jobs),
	}, "已开始检测")
}

// runCertBatch 批量检测 worker：4 并发、单站 10 秒超时（dao.GetCertificateInfo 内部）。
// 结果逐条写入任务，页面能看到进度；成功的站点同时回写采集详情。
func runCertBatch(taskID string, jobs []*entity.Website, rules map[string]*entity.WebsiteAlarmRule) {
	const workers = 4

	jobCh := make(chan *entity.Website)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for site := range jobCh {
				result := &certtask.Result{
					HostID: site.HostID,
					Host:   site.Host,
					HTTPS:  true,
				}

				cert, ok := dao.GetCertificateInfo(site.Host)
				if !ok || cert == nil || cert.NotAfter <= 0 {
					result.Status = "error"
					result.Error = "未能读取证书"
					certTaskManager.Add(taskID, result)
					continue
				}

				if err := dao.NewWebsite().SaveCertificateInfo(site.HostID, cert); err != nil {
					result.Status = "error"
					result.Error = "保存证书失败: " + err.Error()
					certTaskManager.Add(taskID, result)
					continue
				}

				result.Days = daysUntil(cert.NotAfter, time.Now().Unix())
				result.NotAfter = cert.NotAfter
				result.Status = classifyCertStatus(result.Days, certLimitOf(rules[site.HostID]))
				certTaskManager.Add(taskID, result)
			}
		}()
	}

	for _, site := range jobs {
		jobCh <- site
	}
	close(jobCh)
	wg.Wait()
}

// CertTaskStatus 查询批量证书检测任务进度与逐站结果。
func CertTaskStatus(c *ginHelper.GinCtx) {
	taskID := c.Param("taskId")
	if taskID == "" {
		c.APIOutPutError(nil, "任务 ID 为空")
		return
	}

	task, ok := certTaskManager.Get(taskID)
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	c.APIOutPut(task, "")
}
