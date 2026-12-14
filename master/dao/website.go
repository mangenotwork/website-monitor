package dao

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"website-monitor/master/entity"

	"github.com/boltdb/bolt"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	gt "github.com/mangenotwork/gathertool"
)

// WebsiteEr 站点及其配置的数据访问接口。
type WebsiteEr interface {
	Add(data *entity.Website, alarmRule *entity.WebsiteAlarmRule, scan *entity.WebsiteScanCheckUp) error

	Del(hostID string) error

	Edit(base *entity.Website, alarmRule *entity.WebsiteAlarmRule, scan *entity.WebsiteScanCheckUp) error

	SelectList() ([]*entity.Website, int, error)

	Select(hostID string) (*entity.Website, error)

	// GetConfAlarmRule 获取网站的监测配置
	GetConfAlarmRule(hostID string) (*entity.WebsiteAlarmRule, error)

	GetConfScanCheckUp(hostID string) (*entity.WebsiteScanCheckUp, error)

	// GetAlarmRule 获取监测报警规则
	GetAlarmRule(hostID string) (*entity.WebsiteAlarmRule, error)

	// GetAllAlarmRules 一次读取全部站点报警规则，供巡检报表等批量场景使用，
	// 避免逐站点触发 N 次 Bolt 读事务。
	GetAllAlarmRules() (map[string]*entity.WebsiteAlarmRule, error)

	// GetScanCheckUp 获取扫描规则
	GetScanCheckUp(hostID string) (*entity.WebsiteScanCheckUp, error)

	// MarkScan 记录站点本次扫描时间
	MarkScan(hostID string, at int64) error

	// GetWebSiteUrl 获取采集的网站Url
	GetWebSiteUrl(hostId string) (*entity.WebSiteUrl, error)

	// DelWebSiteUrl 删除采集结果中的指定 URL
	DelWebSiteUrl(hostID, url string) error

	// Collect 采集网站信息
	Collect(host string) *entity.WebsiteInfo

	// SaveCollectInfo 保存采集网站信息
	SaveCollectInfo(host, hostID string) error

	// GetInfo 获取网站信息
	GetInfo(hostID string) (*entity.WebsiteInfo, error)

	// GetAllInfo 一次读取全部站点信息（含证书详情），供证书监测页等批量场景使用
	GetAllInfo() (map[string]*entity.WebsiteInfo, error)

	// GetAllCertSummaries 一次读取全部站点的证书摘要（到期时间/采集时间），
	// 供站点列表这类高频刷新场景使用，避免加载 Whois/ICP 等大字段。
	GetAllCertSummaries() (map[string]*entity.WebsiteCertSummary, error)

	// SaveCertificateInfo 只更新站点信息里的证书部分，用于「立即检测」证书
	SaveCertificateInfo(hostID string, cert *entity.SSLCertificateInfo) error

	// CollectTDK 采集网站页面基础信息 - 刷新功能
	CollectTDK(host string) *entity.TDKI

	// SetPoint  设置网站监测点url
	SetPoint(hostID, url string) error

	// GetPoint  获取网站监测点url
	GetPoint(hostID string) (*entity.WebSitePoint, error)

	// DelPoint  删除指定网站监测点url
	DelPoint(hostID, url string) error

	// ClearPoint 清空指定网站监测点url
	ClearPoint(hostID string) error
}

// NewWebsite 返回站点 DAO 实例。
func NewWebsite() WebsiteEr {
	return new(websiteDao)
}

type websiteDao struct{}

// Add 新增站点：先校验可访问性，再写入站点/报警规则/扫描配置，最后异步采集信息与扫描。
func (w *websiteDao) Add(data *entity.Website, rule *entity.WebsiteAlarmRule, scan *entity.WebsiteScanCheckUp) error {
	if _, err := w.validateHost(data); err != nil {
		return err
	}
	if err := w.saveAddRecords(data, rule, scan); err != nil {
		return err
	}

	w.startCollectJobs(data, scan.ScanDepth)
	return nil
}

// validateHost 校验站点可访问，并把 host 的 md5 写回 HostID。
// 同一 host 重复添加会返回错误，避免覆盖已有监测配置。
func (w *websiteDao) validateHost(data *entity.Website) (string, error) {
	// 限制超时并做 SSRF 校验；不可达/内网地址直接拒绝
	code, err := SafeTargetStatusCode(data.Host)
	if err != nil {
		return "", fmt.Errorf("网站 %s 无法访问: %w", data.Host, err)
	}
	if !InspectCode(code) {
		return "", fmt.Errorf("网站:%s 请求状态码为 %d , 无法添加。", data.Host, code)
	}

	hostKey := utils.GetMD5Encode(data.Host)
	data.HostID = hostKey

	has, _ := w.Select(hostKey)
	if has.Host == data.Host {
		return "", fmt.Errorf("网站:%s 已创建监测, 无法重复添加。", data.Host)
	}
	return hostKey, nil
}

// saveAddRecords 在同一个事务里写入站点、报警规则与扫描配置，
// 避免中途失败留下“有站点没规则”的半成品数据。
func (w *websiteDao) saveAddRecords(data *entity.Website, rule *entity.WebsiteAlarmRule, scan *entity.WebsiteScanCheckUp) error {
	rule.Host = data.Host
	rule.HostID = data.HostID
	scan.Host = data.Host
	scan.HostID = data.HostID

	return DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, WebSiteTable, data.HostID, data); err != nil {
			return err
		}
		if err := setJSONInTx(tx, WebsiteAlarmRuleTable, data.HostID, rule); err != nil {
			return err
		}
		return setJSONInTx(tx, WebsiteScanCheckUpTable, data.HostID, scan)
	})
}

// startCollectJobs 异步采集站点信息、扫描 URL 并通知探针刷新配置。
func (w *websiteDao) startCollectJobs(data *entity.Website, scanDepth int64) {
	go func() {
		_ = w.SaveCollectInfo(data.Host, data.HostID)
	}()
	go func() {
		Scan(data.Host, data.HostID, scanDepth)
	}()
	go func() {
		NoticeUpdateWebsite(data.HostID)
	}()
}

// GetAlarmRule 读取站点报警规则，缺省值由调用方兜底。
func (w *websiteDao) GetAlarmRule(hostID string) (*entity.WebsiteAlarmRule, error) {
	value := &entity.WebsiteAlarmRule{}
	err := DB.Get(WebsiteAlarmRuleTable, hostID, &value)
	return value, err
}

// GetScanCheckUp 读取站点扫描配置。
func (w *websiteDao) GetScanCheckUp(hostID string) (*entity.WebsiteScanCheckUp, error) {
	value := &entity.WebsiteScanCheckUp{}
	err := DB.Get(WebsiteScanCheckUpTable, hostID, &value)
	return value, err
}

// GetAllAlarmRules 一次读取全部站点报警规则。
// 巡检报表需要按站点取证书到期阈值；逐站点 GetAlarmRule 会触发 N 次 Bolt 读事务，
// 站点多时明显拖慢报表，因此在同一个 View 事务里读全表。
func (w *websiteDao) GetAllAlarmRules() (map[string]*entity.WebsiteAlarmRule, error) {
	out := make(map[string]*entity.WebsiteAlarmRule)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebsiteAlarmRuleTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			rule := &entity.WebsiteAlarmRule{}
			if err := json.Unmarshal(v, rule); err != nil {
				// 单条脏数据只跳过该站点，不影响整份报表
				return nil
			}
			out[string(k)] = rule
			return nil
		})
	})
	return out, err
}

func (w *websiteDao) addWebsite(data *entity.Website) error {
	return DB.Set(WebSiteTable, data.HostID, data)
}

func (w *websiteDao) addWebsiteAlarmRule(alarmRule *entity.WebsiteAlarmRule) error {
	if alarmRule.Host == "" {
		return fmt.Errorf("没有host")
	}
	return DB.Set(WebsiteAlarmRuleTable, alarmRule.HostID, alarmRule)
}

func (w *websiteDao) addWebsiteScanCheckUp(scan *entity.WebsiteScanCheckUp) error {
	if scan.Host == "" {
		return fmt.Errorf("没有host")
	}
	return DB.Set(WebsiteScanCheckUpTable, scan.HostID, scan)
}

// Del 删除站点及其报警规则、扫描配置、采集信息、监测点与 URL 池。
func (w *websiteDao) Del(hostID string) error {
	if hostID == "" {
		return fmt.Errorf("站点ID不能为空")
	}

	// 站点配置、报警与运行状态在一个事务里删除，避免留下孤儿数据
	err := DB.Update(func(tx *bolt.Tx) error {
		for _, table := range []string{
			WebSiteTable,
			WebsiteAlarmRuleTable,
			WebsiteScanCheckUpTable,
			WebSiteInfoTable,
			WebSiteUrlPointTable,
			WebSiteURITable,
		} {
			if b := tx.Bucket([]byte(table)); b != nil {
				if err := b.Delete([]byte(hostID)); err != nil {
					return err
				}
			}
		}

		// 该站点的报警记录与站点报警索引
		if err := deleteHostAlertsInTx(tx, hostID); err != nil {
			return err
		}
		// 运行状态与冷却/确认键（key 形如 hostID|probe）
		if err := deletePrefixInTx(tx, WebsiteStatusTable, hostID+"|"); err != nil {
			return err
		}
		if err := deletePrefixInTx(tx, AlertCooldownTable, hostID+"|"); err != nil {
			return err
		}
		return deletePrefixInTx(tx, AlertConfirmTable, hostID+"|")
	})

	// 日志文件不在事务里；失败不影响配置删除，但要记录
	if logErr := NewMonitorLogDao().DeleteLog(hostID); logErr != nil {
		log.Error("删除站点日志失败: ", logErr)
		if err == nil {
			err = logErr
		}
	}

	// 通知在线探针移除该站点
	go func() {
		NoticeDelWebsite(hostID)
	}()

	return err
}

// Edit 保存站点配置，并通知探针重新拉取。
//
// 安全约束：只允许修改已存在站点的配置，且不允许改 Host。
// 否则知道 hostID 的调用方可以凭空写入任意站点（DB.Set 就是 Put），
// 或把已有站点指向别的域名，从而接管日志与报警。
func (w *websiteDao) Edit(base *entity.Website, alarmRule *entity.WebsiteAlarmRule, scan *entity.WebsiteScanCheckUp) error {
	if base == nil || base.HostID == "" {
		return fmt.Errorf("站点ID不能为空")
	}
	if alarmRule == nil || scan == nil {
		return fmt.Errorf("站点配置不能为空")
	}

	old, err := w.Select(base.HostID)
	if err != nil || old.Host == "" {
		return fmt.Errorf("站点不存在或已被删除")
	}
	if old.Host != base.Host {
		return fmt.Errorf("不允许修改站点地址，请删除后重新添加")
	}

	// 以库里的值为准，忽略请求体里可能伪造的 host / hostID / created
	base.Host = old.Host
	base.HostID = old.HostID
	base.Created = old.Created

	alarmRule.Host, alarmRule.HostID = old.Host, old.HostID
	scan.Host, scan.HostID = old.Host, old.HostID

	if err := DB.Update(func(tx *bolt.Tx) error {
		if err := setJSONInTx(tx, WebSiteTable, base.HostID, base); err != nil {
			return err
		}
		if err := setJSONInTx(tx, WebsiteAlarmRuleTable, base.HostID, alarmRule); err != nil {
			return err
		}
		return setJSONInTx(tx, WebsiteScanCheckUpTable, base.HostID, scan)
	}); err != nil {
		return err
	}

	// 配置变更后必须通知探针重新拉取。
	// 否则探针内存里的 WebsiteSlowResponseTime 等仍是旧值，报警会继续用旧阈值。
	go func() {
		NoticeUpdateWebsite(base.HostID)
	}()

	return nil
}

// SelectList 返回全部站点与总数。
func (w *websiteDao) SelectList() ([]*entity.Website, int, error) {
	count := 0
	data := make([]*entity.Website, 0)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebSiteTable))
		if b == nil {
			return fmt.Errorf(WebSiteTable + "表不存在")
		}

		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			count++
			value := &entity.Website{}

			e := json.Unmarshal(v, value)
			if e != nil {
				log.Error("数据解析错误")
			}

			data = append(data, value)
		}
		return nil
	})

	return data, count, err
}

// Select 按 hostID 读取单个站点；不存在时返回 ISNULL。
func (w *websiteDao) Select(host string) (*entity.Website, error) {
	website := &entity.Website{}
	err := DB.Get(WebSiteTable, host, &website)
	return website, err
}

// Collect 采集站点 TDK、DNS、IP 属地、证书、Whois 与 ICP 信息。
func (w *websiteDao) Collect(host string) *entity.WebsiteInfo {
	log.Info("Collect --> ", host)
	info := &entity.WebsiteInfo{
		Host: host,
	}
	domain := NormalizeDomain(host)
	if domain == "" {
		return info
	}

	tdkI := w.CollectTDK(host)
	info.Title = tdkI.Title
	info.Keywords = tdkI.Keywords
	info.Description = tdkI.Description
	info.Icon = tdkI.Icon

	// dns
	info.DNS = NsLookUpLocal(domain)

	// IPAddr
	info.IPAddr = make([]*entity.IPAddr, 0)
	for _, v := range info.DNS.IPs {
		addr := GetIP(v)
		info.IPAddr = append(info.IPAddr, &entity.IPAddr{IP: v, Address: addr})
	}

	// SSLCertificateInfo
	info.SSLCertificateInfo, _ = GetCertificateInfo(host)

	// Whois
	info.Whois = Whois(domain)

	// icp
	info.IPC = GetICP(domain)

	header := w.responseHeaders(host)
	info.Server = header.Get("Server")
	info.ContentEncoding = header.Get("Content-Encoding")
	info.ContentLanguage = header.Get("Content-Language")

	return info
}

// SaveCollectInfo 保存采集的网站信息
func (w *websiteDao) SaveCollectInfo(host, hostID string) error {
	log.Info("data = ", host)
	info := w.Collect(host)
	info.HostID = hostID
	info.CollectedAt = time.Now().Unix()
	return DB.Set(WebSiteInfoTable, hostID, info)
}

// GetInfo 读取已保存的站点信息。
func (w *websiteDao) GetInfo(hostID string) (*entity.WebsiteInfo, error) {
	info := &entity.WebsiteInfo{}
	err := DB.Get(WebSiteInfoTable, hostID, info)
	return info, err
}

// GetAllInfo 一次读取全部站点信息，避免证书页逐站点 N 次 Bolt 读。
func (w *websiteDao) GetAllInfo() (map[string]*entity.WebsiteInfo, error) {
	out := make(map[string]*entity.WebsiteInfo)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebSiteInfoTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			info := &entity.WebsiteInfo{}
			if err := json.Unmarshal(v, info); err != nil {
				// 单条脏数据只跳过该站点，不影响证书页其它数据
				return nil
			}
			out[string(k)] = info
			return nil
		})
	})
	return out, err
}

// GetAllCertSummaries 一次读取全部站点信息的证书摘要。
// 只反序列化 HostID/CollectedAt/SSLCertificateInfo，避免首页站点列表刷新时加载大字段。
func (w *websiteDao) GetAllCertSummaries() (map[string]*entity.WebsiteCertSummary, error) {
	out := make(map[string]*entity.WebsiteCertSummary)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebSiteInfoTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			info := &entity.WebsiteCertSummary{}
			if err := json.Unmarshal(v, info); err != nil {
				return nil
			}
			if info.HostID == "" {
				info.HostID = string(k)
			}
			out[string(k)] = info
			return nil
		})
	})
	return out, err
}

// SaveCertificateInfo 只更新证书字段与采集时间，保留 TDK/DNS/IP/Whois 等其它采集结果。
// 「立即检测」只重新握手读证书，没必要再跑一遍完整的站点信息采集。
func (w *websiteDao) SaveCertificateInfo(hostID string, cert *entity.SSLCertificateInfo) error {
	if hostID == "" || cert == nil {
		return fmt.Errorf("证书参数为空")
	}

	info := &entity.WebsiteInfo{}
	if err := DB.Get(WebSiteInfoTable, hostID, info); err != nil && !errors.Is(err, ISNULL) {
		return err
	}
	if info.HostID == "" {
		info.HostID = hostID
	}
	info.SSLCertificateInfo = cert
	info.CollectedAt = time.Now().Unix()
	return DB.Set(WebSiteInfoTable, hostID, info)
}

// responseHeaders 读取页面响应头；请求失败时返回空 Header。
// 走 SafeGet：校验 TLS、限制响应体、重定向做 SSRF 校验。
func (w *websiteDao) responseHeaders(url string) http.Header {
	res, err := SafeGetTarget(url)
	if err != nil {
		return http.Header{}
	}
	return res.Header
}

// CollectTDK 采集页面 title/keyword/description 与 favicon。
func (w *websiteDao) CollectTDK(host string) *entity.TDKI {
	host = urlStr(host)
	tdkI := &entity.TDKI{
		Icon: host + "/favicon.ico",
	}

	res, err := SafeGetTarget(host)
	if err != nil {
		log.Error("采集 TDK 失败: ", host, " err=", err)
		return tdkI
	}
	html := string(res.Body)
	title := gt.RegHtmlTitleTxt(html)
	if len(title) > 0 {
		tdkI.Title = title[0]
	}

	keyword := gt.RegHtmlKeywordTxt(html)
	if len(keyword) > 0 {
		tdkI.Keywords = keyword[0]
	}

	description := gt.RegHtmlDescriptionTxt(html)
	if len(description) > 0 {
		tdkI.Description = description[0]
	}

	return tdkI
}

// GetWebSiteUrl 读取站点采集到的 URL 结果。
func (w *websiteDao) GetWebSiteUrl(hostId string) (*entity.WebSiteUrl, error) {
	urlData := &entity.WebSiteUrl{}
	err := DB.Get(WebSiteURITable, hostId, &urlData)
	return urlData, err
}

// DelWebSiteUrl 从采集结果里删除指定 URL，并通知在线探针刷新随机 URI 池。
// 只删除 AllUri（被随机监测的页面列表），外链/死链/静态资源属于扫描产物，
// 不应因为删掉一个页面就整份清掉。
func (w *websiteDao) DelWebSiteUrl(hostID, url string) error {
	target := strings.TrimSpace(url)
	if hostID == "" || target == "" {
		return fmt.Errorf("站点 ID 与 URL 不能为空")
	}

	data, err := w.GetWebSiteUrl(hostID)
	if errors.Is(err, ISNULL) {
		return fmt.Errorf("该站点暂无采集结果")
	}
	if err != nil {
		return err
	}

	next := make([]string, 0, len(data.AllUri))
	removed := false
	for _, u := range data.AllUri {
		if u == target {
			removed = true
			continue
		}
		next = append(next, u)
	}
	if !removed {
		return fmt.Errorf("URL 不存在或已被删除")
	}

	data.AllUri = next
	if err := DB.Set(WebSiteURITable, hostID, data); err != nil {
		return err
	}

	// 探针的随机 URI 池来自 AllUri，删除后要通知在线探针重新拉取
	go NoticeUpdateWebsiteAllUrl(hostID)
	return nil
}

// SetPoint 追加一个监测点 URL，重复添加返回错误。
func (w *websiteDao) SetPoint(hostID, url string) error {
	data, err := w.GetPoint(hostID)

	if err != nil && !errors.Is(err, ISNULL) {
		return err
	}

	for _, v := range data.URL {
		if v == url {
			return fmt.Errorf("监测点存在")
		}
	}

	data.URL = append(data.URL, url)
	data.HostID = hostID

	err = DB.Set(WebSiteUrlPointTable, hostID, data)
	if err == nil {

		go func() {
			NoticeUpdateWebsitePoint(hostID)
		}()
	}

	return err
}

// GetPoint 读取监测点列表；无数据时返回空对象而不是 ISNULL。
func (w *websiteDao) GetPoint(hostID string) (*entity.WebSitePoint, error) {
	data := &entity.WebSitePoint{
		HostID: hostID,
	}

	err := DB.Get(WebSiteUrlPointTable, hostID, &data)
	if errors.Is(err, ISNULL) {
		err = nil
	}
	return data, err
}

// DelPoint 删除指定监测点并通知探针刷新。
func (w *websiteDao) DelPoint(hostID, url string) error {
	data, err := w.GetPoint(hostID)
	if err != nil && !errors.Is(err, ISNULL) {
		return err
	}

	for n, v := range data.URL {

		if v == url {
			data.URL = append(data.URL[:n], data.URL[n+1:]...)
			break
		}

	}

	err = DB.Set(WebSiteUrlPointTable, hostID, data)
	if err == nil {

		go func() {
			NoticeUpdateWebsitePoint(hostID)
		}()
	}

	return err
}

// ClearPoint 清空站点的全部监测点。
func (w *websiteDao) ClearPoint(hostID string) error {
	err := DB.Delete(WebSiteUrlPointTable, hostID)
	if err == nil {

		go func() {
			NoticeUpdateWebsitePoint(hostID)
		}()
	}

	return err
}

// MarkScan 记录站点本次扫描开始时间，供下次计算扫描计划。
func (w *websiteDao) MarkScan(hostID string, at int64) error {
	return DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebsiteScanCheckUpTable))
		if b == nil {
			return fmt.Errorf("扫描配置不存在")
		}
		raw := b.Get([]byte(hostID))
		if raw == nil {
			return fmt.Errorf("扫描配置不存在")
		}

		scan := &entity.WebsiteScanCheckUp{}
		if err := json.Unmarshal(raw, scan); err != nil {
			return err
		}
		scan.LastScan = at
		return setJSONInTx(tx, WebsiteScanCheckUpTable, hostID, scan)
	})
}

// GetConfAlarmRule 与 GetAlarmRule 等价，保留旧名字给配置页使用。
func (w *websiteDao) GetConfAlarmRule(hostID string) (*entity.WebsiteAlarmRule, error) {
	return w.GetAlarmRule(hostID)
}

// GetConfScanCheckUp 与 GetScanCheckUp 等价，保留旧名字给配置页使用。
func (w *websiteDao) GetConfScanCheckUp(hostID string) (*entity.WebsiteScanCheckUp, error) {
	return w.GetScanCheckUp(hostID)
}
