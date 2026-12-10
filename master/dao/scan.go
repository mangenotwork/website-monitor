package dao

import (
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/boltdb/bolt"

	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
	gt "github.com/mangenotwork/gathertool"
)

// HostScanUrl 一次站点扫描的中间结果。
type HostScanUrl struct {
	Host     string              //
	Depth    int64               // 页面深度
	UrlSet   map[string]struct{} // 采集到host下的链接
	CssLinks map[string]struct{} // 采集到的css文件链接
	JsLinks  map[string]struct{} // 采集到的js文件链接
	ImgLinks map[string]struct{} // 采集到的图片文件链接
	ExtLinks map[string]struct{} // 采集到外链
	BadLinks map[string]struct{} // 采集到死链接
	NoneTDK  map[string]string   // 检查空tdk
	Count    int64               // 采集到的数量
	MaxCount int64               // 采集到的最大数量
}

// scanLocks 保证同一站点不会并发扫描（定时任务与手动触发可能撞车）。
var scanLocks sync.Map // hostID -> *sync.Mutex

// ScanStatus 站点 URL 采集的进行状态，供前端轮询显示「采集中」。
type ScanStatus struct {
	Running    bool   `json:"running"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	Error      string `json:"error"`
}

// scanStatuses 保存扫描状态（进程内存，重启后清空；重启后没有可显示的历史采集）。
var scanStatuses sync.Map // hostID -> ScanStatus

// GetScanStatus 返回站点当前的采集状态；从未采集过时返回零值。
func GetScanStatus(hostID string) ScanStatus {
	if v, ok := scanStatuses.Load(hostID); ok {
		if st, ok := v.(ScanStatus); ok {
			return st
		}
	}
	return ScanStatus{}
}

func setScanStatus(hostID string, st ScanStatus) {
	if hostID == "" {
		return
	}
	scanStatuses.Store(hostID, st)
}

// finishedScanStatus 构造采集结束状态；失败时把错误信息带回前端提示。
func finishedScanStatus(started int64, err error) ScanStatus {
	st := ScanStatus{Running: false, StartedAt: started, FinishedAt: time.Now().Unix()}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

func lockScan(hostID string) (*sync.Mutex, bool) {
	v, _ := scanLocks.LoadOrStore(hostID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	if !mu.TryLock() {
		return nil, false
	}
	return mu, true
}

// StartScanAsync 抢占扫描锁后在后台采集 URL，供「重新采集」按钮使用。
// 返回 false 表示该站点已在采集中。运行状态在启动协程前写入，
// 保证前端点击后第一次轮询就能看到「采集中」，而不是误判为已完成。
func StartScanAsync(host, id string, depth int64) bool {
	mu, ok := lockScan(id)
	if !ok {
		return false
	}

	started := time.Now().Unix()
	setScanStatus(id, ScanStatus{Running: true, StartedAt: started})

	go func() {
		defer mu.Unlock()

		var scanErr error
		defer func() {
			if r := recover(); r != nil {
				scanErr = fmt.Errorf("采集异常: %v", r)
				log.Error("站点 URL 采集异常: ", host, " err=", r)
			}
			setScanStatus(id, finishedScanStatus(started, scanErr))
		}()

		scanErr = doScan(host, id, depth)
	}()
	return true
}

// Scan 同步采集（定时任务/新增站点用）。必须保持阻塞，
// scanSlots 才能限制同时进行的扫描数量。
func Scan(host, id string, depth int64) {
	mu, ok := lockScan(id)
	if !ok {
		log.Warn("站点正在扫描中，跳过本次: ", host)
		return
	}

	started := time.Now().Unix()
	setScanStatus(id, ScanStatus{Running: true, StartedAt: started})
	defer mu.Unlock()

	scanErr := doScan(host, id, depth)
	setScanStatus(id, finishedScanStatus(started, scanErr))
}

// doScan 执行一次采集并把结果写入 WebSiteURITable；成功后通知探针刷新 URL 池。
func doScan(host, id string, depth int64) error {
	hostScan := newHostScan(host, depth)
	hostScan.Run()

	websiteUrl := hostScan.toWebSiteUrl(id, host)

	// 扫描耗时可能很长，期间站点可能已被删除。
	// 在同一个写事务里确认站点仍存在，避免把结果写回已删除的站点。
	err := DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebSiteTable))
		if b == nil || b.Get([]byte(id)) == nil {
			return errSiteGone
		}
		return setJSONInTx(tx, WebSiteURITable, id, websiteUrl)
	})
	if errors.Is(err, errSiteGone) {
		log.Info("站点已删除，丢弃本次扫描结果: ", host)
		return nil
	}
	if err != nil {
		log.Error("保存扫描的数据失败 err = ", err)
		return err
	}

	// 扫描结果更新后通知在线探针重新拉取随机 URI 池
	go NoticeUpdateWebsiteAllUrl(id)
	return nil
}

// errSiteGone 表示扫描结束时站点已被删除。
var errSiteGone = errors.New("站点已删除")

const (
	// defaultScanMaxPages 单次扫描最多抓取的页面数，防止大站/链接陷阱把扫描拖垮。
	defaultScanMaxPages int64 = 2000
	// maxScanDepth 递归深度上限，避免无限层级。
	maxScanDepth int64 = 5
)

func newHostScan(host string, depth int64) *HostScanUrl {
	if depth < 0 {
		depth = 0
	}
	if depth > maxScanDepth {
		depth = maxScanDepth
	}

	return &HostScanUrl{
		Host:     host,
		Depth:    depth,
		MaxCount: defaultScanMaxPages,
		UrlSet:   make(map[string]struct{}),
		CssLinks: make(map[string]struct{}),
		JsLinks:  make(map[string]struct{}),
		ImgLinks: make(map[string]struct{}),
		ExtLinks: make(map[string]struct{}),
		BadLinks: make(map[string]struct{}),
		NoneTDK:  make(map[string]string),
	}
}

// toWebSiteUrl 把扫描结果转成落库结构。
// host 用调用方传入的原始值，保持与历史数据一致；已知 404 的页面不进随机监测池。
func (scan *HostScanUrl) toWebSiteUrl(id, host string) *entity.WebSiteUrl {
	websiteUrl := &entity.WebSiteUrl{
		Host:    host,
		HostID:  id,
		AllUri:  make([]string, 0),
		ExtLink: make([]string, 0),
		BadLink: make([]string, 0),
		NoneTDK: make(map[string]string),
		JsLink:  make([]string, 0),
		CssLink: make([]string, 0),
		ImgLink: make([]string, 0),
	}

	for u := range scan.UrlSet {
		// 死链由 BadLink 单独展示，不参与随机监测
		if _, bad := scan.BadLinks[u]; bad {
			continue
		}
		websiteUrl.AllUri = append(websiteUrl.AllUri, cleanUrl(u))
	}
	for e := range scan.ExtLinks {
		websiteUrl.ExtLink = append(websiteUrl.ExtLink, cleanUrl(e))
	}
	for b := range scan.BadLinks {
		websiteUrl.BadLink = append(websiteUrl.BadLink, cleanUrl(b))
	}
	for k, v := range scan.NoneTDK {
		websiteUrl.NoneTDK[k] = v
	}
	for j := range scan.JsLinks {
		websiteUrl.JsLink = append(websiteUrl.JsLink, j)
	}
	for c := range scan.CssLinks {
		websiteUrl.CssLink = append(websiteUrl.CssLink, c)
	}
	for i := range scan.ImgLinks {
		websiteUrl.ImgLink = append(websiteUrl.ImgLink, i)
	}
	return websiteUrl
}

// Run 补齐协议后从站点首页开始扫描。
func (scan *HostScanUrl) Run() {
	host := scan.Host
	if !strings.Contains(host, "://") {
		host = "http://" + host
		scan.Host = host
	}
	scan.do(host, host, 0)
}

// do 递归抓取页面：解析地址 -> 站外只记录 -> 站内抓取并采集资源 -> 递归子链接。
// baseUrl 用于解析相对地址，rawUrl 是当前待处理链接，df 是当前深度。
func (scan *HostScanUrl) do(baseUrl, rawUrl string, df int64) {
	if df > scan.Depth {
		return
	}

	caseUrl, internal, ok := resolveScanUrl(baseUrl, rawUrl)
	if !ok {
		return
	}

	// 站外链接只记录，不递归、不进入随机监测池
	if !internal {
		scan.ExtLinks[caseUrl] = struct{}{}
		return
	}

	if _, visited := scan.UrlSet[caseUrl]; visited {
		return
	}
	if scan.MaxCount > 0 && scan.Count >= scan.MaxCount {
		return
	}

	log.Info("执行扫描网站 --> ", caseUrl)
	// 随机休眠，避免扫描过快给站点造成压力
	sleepMs(500, 2500)

	// 用安全客户端：校验 TLS、限制 2MB 响应、重定向逐跳做 SSRF 校验
	res, err := SafeGetTarget(caseUrl)
	if err != nil {
		log.Error("扫描请求失败: ", caseUrl, " err=", err)
		return
	}

	// 记录死链接
	if res.Code >= 400 {
		scan.BadLinks[caseUrl] = struct{}{}
	}

	html := string(res.Body)
	scan.checkTDK(caseUrl, res.Header.Get("Content-Type"), html)
	scan.collectAssets(html)

	scan.UrlSet[caseUrl] = struct{}{}
	scan.Count++

	scan.followLinks(caseUrl, html, df)
}

// checkTDK 记录缺少 title/description/keyword 的页面，只检查 HTML 响应。
func (scan *HostScanUrl) checkTDK(caseUrl, contentType, html string) {
	if !strings.Contains(contentType, "text/html") {
		return
	}
	if rse := checkTDK(html); len(rse) > 0 {
		scan.NoneTDK[caseUrl] = rse
	}
}

// collectAssets 采集页面里的图片、JS 与 CSS 资源地址。
func (scan *HostScanUrl) collectAssets(html string) {
	for _, v := range gt.RegHtmlSrcTxt(html) {
		if isImg(v) {
			scan.ImgLinks[v] = struct{}{}
		}
		if isJs(v) {
			scan.JsLinks[v] = struct{}{}
		}
	}

	for _, v := range gt.RegHtmlHrefTxt(html) {
		if isCss(v) {
			scan.CssLinks[v] = struct{}{}
		}
	}
}

// followLinks 递归抓取页面内的站内链接，相对地址以当前页面为基准解析。
func (scan *HostScanUrl) followLinks(caseUrl, html string, df int64) {
	for _, a := range gt.RegHtmlA(html) {
		links := gt.RegHtmlHrefTxt(a)
		if len(links) < 1 {
			continue
		}
		scan.do(caseUrl, links[0], df+1)
	}
}

// resolveScanUrl 解析链接，返回绝对地址、是否站内、是否有效。
// 兼容绝对地址、协议相对地址（//host/path）、根相对地址（/path）和相对地址。
func resolveScanUrl(baseUrl, raw string) (string, bool, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false, false
	}

	lower := strings.ToLower(raw)
	for _, prefix := range []string{"#", "javascript:", "mailto:", "tel:", "data:", "blob:"} {
		if strings.HasPrefix(lower, prefix) {
			return "", false, false
		}
	}

	base, err := url.Parse(baseUrl)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", false, false
	}

	ref, err := url.Parse(raw)
	if err != nil {
		return "", false, false
	}

	abs := base.ResolveReference(ref)
	abs = normalizeAbsoluteURL(abs)
	if abs == nil || (abs.Scheme != "http" && abs.Scheme != "https") || abs.Host == "" {
		return "", false, false
	}

	return abs.String(), strings.EqualFold(abs.Host, base.Host), true
}

// normalizeAbsoluteURL 修正历史错误拼接：https://site//other/path
func normalizeAbsoluteURL(u *url.URL) *url.URL {
	if u == nil {
		return nil
	}

	if (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && strings.HasPrefix(u.Path, "//") {
		if alt, err := url.Parse(u.Scheme + ":" + u.Path); err == nil && alt.Host != "" {
			u = alt
		}
	}

	u.Fragment = ""
	return u
}

// CleanWebsiteUrls 清理已落库的采集结果：
// 丢掉站外链接，修复 site//site/path 这类重复拼接，并去重。
func CleanWebsiteUrls(siteHost string, list []string) []string {
	if len(list) == 0 {
		return []string{}
	}

	base, err := url.Parse(siteHost)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return list
	}

	out := make([]string, 0, len(list))
	seen := make(map[string]struct{}, len(list))
	for _, raw := range list {
		abs, internal, ok := resolveScanUrl(siteHost, raw)
		if !ok || !internal {
			continue
		}
		if _, dup := seen[abs]; dup {
			continue
		}
		seen[abs] = struct{}{}
		out = append(out, abs)
	}

	return out
}

// CleanAllWebsiteUrls 启动时清理一次历史采集数据，避免旧版本拼接的脏 URL 继续被随机监测
func CleanAllWebsiteUrls() {
	websiteDao := NewWebsite()
	list, _, err := websiteDao.SelectList()
	if err != nil {
		log.Error("清理历史采集URL失败: ", err)
		return
	}

	cleaned := 0
	for _, site := range list {
		data, err := websiteDao.GetWebSiteUrl(site.HostID)
		if err != nil || data == nil || len(data.AllUri) == 0 {
			continue
		}

		next := CleanWebsiteUrls(site.Host, data.AllUri)
		if sameStringSlice(data.AllUri, next) {
			continue
		}

		data.AllUri = next
		if err := DB.Set(WebSiteURITable, site.HostID, data); err != nil {
			log.Error("清理历史采集URL保存失败: ", err)
			continue
		}
		cleaned++
	}

	if cleaned > 0 {
		log.Info("清理历史采集URL完成, 站点数=", cleaned)
	}

	// master 重启后外部探针会重新连上来，延迟通知它们刷新随机 URI 池，
	// 避免继续使用内存里旧的脏 URL。
	if len(list) > 0 {
		go func() {
			time.Sleep(10 * time.Second)
			for _, site := range list {
				NoticeUpdateWebsiteAllUrl(site.HostID)
			}
		}()
	}
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func checkTDK(html string) string {
	rse := ""
	title := gt.RegHtmlTitleTxt(html)
	if len(title) < 1 {
		rse += "title:none;"
	}

	description := gt.RegHtmlDescriptionTxt(html)
	if len(description) < 1 {
		rse += "description:none;"
	}

	keyword := gt.RegHtmlKeywordTxt(html)
	if len(keyword) < 1 {
		rse += "keyword:none;"
	}

	return rse
}

// 扫描并发执行，*rand.Rand 不是并发安全的，这里用锁保护。
var (
	randMu  sync.Mutex
	randSrc = rand.New(rand.NewSource(time.Now().UnixNano()))
)

func randomIntn(n int) int {
	randMu.Lock()
	defer randMu.Unlock()
	return randSrc.Intn(n)
}

// sleepMs 随机休眠 min~min+max 毫秒，避免扫描节奏过于规律。
func sleepMs(min, max int) {
	if max <= 0 {
		max = 1
	}
	time.Sleep(time.Duration(min+randomIntn(max)) * time.Millisecond)
}

func isExt(str string, extList []string) bool {
	// 扩展名判断忽略大小写，.CSS / .PNG 也要能识别
	str = strings.ToLower(str)
	strList := strings.Split(str, "?")
	sList := strings.Split(strList[0], ".")

	if len(sList) > 0 {
		s := sList[len(sList)-1]
		ext := strings.Split(s, "/")

		for _, v := range extList {
			if ext[0] == v {
				return true
			}
		}
	}

	return false
}

func isImg(str string) bool {
	return isExt(str, []string{
		"jpg", "png", "jpeg", "gif", "webp", "svg", "ico",
	})
}

func isCss(str string) bool {
	return isExt(str, []string{"css"})
}

func isJs(str string) bool {
	return isExt(str, []string{"js"})
}

// 清洗一下采集到的 url
func cleanUrl(str string) string {
	if str == "" {
		return ""
	}

	// bug:最后一个字符是特殊字符`;`
	flag := false
	strLast := str[len(str)-1:]

	for _, v := range []string{";"} {

		if strLast == v {
			flag = true
		}
	}

	if flag {
		return str[:len(str)-1]
	}

	return str
}
