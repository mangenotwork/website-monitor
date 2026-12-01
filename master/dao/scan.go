package dao

import (
	"math/rand"
	"net/url"
	"strings"
	"time"

	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
	gt "github.com/mangenotwork/gathertool"
)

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

func Scan(host, id string, depth int64) {
	hostScan := &HostScanUrl{
		Host:     host,
		Depth:    depth,
		UrlSet:   make(map[string]struct{}),
		CssLinks: make(map[string]struct{}),
		JsLinks:  make(map[string]struct{}),
		ImgLinks: make(map[string]struct{}),
		ExtLinks: make(map[string]struct{}),
		BadLinks: make(map[string]struct{}),
		NoneTDK:  make(map[string]string),
	}

	hostScan.Run()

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

	log.Info("扫描完成....")
	for u, _ := range hostScan.UrlSet {
		// 已知 404 的页面不再进入随机监测池，死链由 BadLink 单独展示
		if _, bad := hostScan.BadLinks[u]; bad {
			continue
		}
		websiteUrl.AllUri = append(websiteUrl.AllUri, cleanUrl(u))
	}

	for e, _ := range hostScan.ExtLinks {
		websiteUrl.ExtLink = append(websiteUrl.ExtLink, cleanUrl(e))
	}

	for b, _ := range hostScan.BadLinks {
		websiteUrl.BadLink = append(websiteUrl.BadLink, cleanUrl(b))
	}

	for k, v := range hostScan.NoneTDK {
		websiteUrl.NoneTDK[k] = v
	}

	for j, _ := range hostScan.JsLinks {
		websiteUrl.JsLink = append(websiteUrl.JsLink, j)
	}

	for c, _ := range hostScan.CssLinks {
		websiteUrl.CssLink = append(websiteUrl.CssLink, c)
	}

	for i, _ := range hostScan.ImgLinks {
		websiteUrl.ImgLink = append(websiteUrl.ImgLink, i)
	}

	err := DB.Set(WebSiteURITable, id, websiteUrl)
	if err != nil {
		log.Error("保存扫描的数据失败 err = ", err)
		return
	}

	// 扫描结果更新后通知在线探针重新拉取随机 URI 池
	go NoticeUpdateWebsiteAllUrl(id)
}

func (scan *HostScanUrl) Run() {
	host := scan.Host
	if !strings.Contains(host, "://") {
		host = "http://" + host
		scan.Host = host
	}
	scan.do(host, host, 0)
}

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

	if _, ok := scan.UrlSet[caseUrl]; ok {
		return
	}

	log.Info("执行扫描网站 --> ", caseUrl)
	sleepMs(500, 2500)

	ctx, err := gt.Get(caseUrl)
	if err != nil {
		log.Error(err)
		return
	}

	// 记录死链接
	if ctx.StateCode >= 400 {
		scan.BadLinks[caseUrl] = struct{}{}
	}

	// 检查空TDK
	contentType := ctx.Resp.Header.Get("Content-Type")
	if strings.Index(contentType, "text/html") != -1 {
		rse := checkTDK(ctx.Html)
		if len(rse) > 0 {
			scan.NoneTDK[caseUrl] = rse
		}
	}

	// 采集 img, js
	srcList := gt.RegHtmlSrcTxt(ctx.Html)
	for _, v := range srcList {

		if isImg(v) {
			scan.ImgLinks[v] = struct{}{}
		}

		if isJs(v) {
			scan.JsLinks[v] = struct{}{}
		}
	}

	// 采集 css
	hrefList := gt.RegHtmlHrefTxt(ctx.Html)
	for _, v := range hrefList {

		if isCss(v) {
			scan.CssLinks[v] = struct{}{}
		}
	}

	scan.UrlSet[caseUrl] = struct{}{}
	scan.Count++
	a := gt.RegHtmlA(ctx.Html)

	for _, v := range a {

		links := gt.RegHtmlHrefTxt(v)
		if len(links) < 1 {
			continue
		}

		// 相对地址要以当前页面为基准解析，不能一律拼站点根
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

func init() {
	rand.New(rand.NewSource(time.Now().UnixNano()))
}

var randEr = rand.New(rand.NewSource(time.Now().UnixNano()))

// SetSleepMs 设置请求随机休眠时间， 单位毫秒
func sleepMs(min, max int) {
	r := randEr.Intn(max) + min
	time.Sleep(time.Duration(r) * time.Millisecond)
}

func isExt(str string, extList []string) bool {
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
		"jpg", "png", "jpeg", "git", "webp", "svg", "ico",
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
