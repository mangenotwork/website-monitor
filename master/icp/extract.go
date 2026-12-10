// Package icp 从网站页面的公开信息里提取 ICP 备案号与联系方式/公司信息。
//
// 定位：只做“网页公示信息提取”，不做官方核验，也不访问工信部系统。
// 提取顺序：首页（先 https 再 http）→ 深度模式再抓 about/contact 等页（并发 2）；
// 命中位置优先级：备案链接所在容器 → footer/底部容器 → 页面尾部 1500 字符 → 全文。
package icp

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

const (
	maxBodyBytes   = 2 << 20
	maxPages       = 20
	defaultBudget  = 10 * time.Second
	shallowBudget  = 6 * time.Second
	pageTimeout    = 6 * time.Second
	deepConcurrent = 2
	pageTailChars  = 1500
)

// DeepPaths 深度模式额外抓取的路径（关于/联系/帮助等常见放公司信息与备案号的页面）。
var DeepPaths = []string{
	"/about", "/about-us", "/aboutus", "/about_us", "/about.html",
	"/contact", "/contact-us", "/contactus", "/contact_us", "/contact.html",
	"/company", "/help", "/intro", "/introduction", "/info",
	"/support", "/service", "/services", "/terms", "/privacy", "/legal",
	"/gywm", "/lxwm", "/index/about", "/index/contact",
}

// Options 一次提取的参数。
type Options struct {
	Deep        bool
	Budget      time.Duration
	ValidateURL func(string) error // SSRF 校验，由 dao 注入
}

// Extract 提取指定域名（可带 scheme）的备案与公司信息。
func Extract(domain string, opt Options) *entity.ICPInfo {
	start := time.Now()
	info := &entity.ICPInfo{Host: domain, Matches: make([]*entity.ICPMatch, 0), Pages: make([]*entity.ICPSourcePage, 0)}
	if strings.TrimSpace(domain) == "" {
		info.Note = "域名为空"
		return info
	}

	budget := opt.Budget
	if budget <= 0 {
		if opt.Deep {
			budget = defaultBudget
		} else {
			budget = shallowBudget
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	// 1) 首页：https 优先，失败再降级 http
	rootURLs := homeURLs(domain)
	var homePage *entity.ICPSourcePage
	var homeHTML []byte
	var homeURL string
	for _, raw := range rootURLs {
		res := fetchPage(ctx, raw, opt.ValidateURL)
		info.Pages = append(info.Pages, &res.page)
		if res.page.OK && len(res.body) > 0 {
			homePage = &res.page
			homeHTML = res.body
			homeURL = raw
			break
		}
		// 明确不可用（TLS/连接失败/非 2xx）才降级；超时也降级但会消耗预算
		if ctx.Err() != nil {
			break
		}
	}
	if homePage == nil {
		info.Ms = time.Since(start).Milliseconds()
		info.Note = "首页抓取失败（https/http 均不可用），请确认域名可访问"
		return info
	}

	// 2) 首页提取
	homeFindings := extractFromPage(homeURL, homeHTML)
	mergeFindings(info, homeFindings, "home")
	markPageICP(info, homeURL, homeFindings)

	// 3) 深度模式：并发 2 抓取常见栏目页（只要首页没拿到「带后缀的最完整备案号」，都值得抓）
	if opt.Deep && ctx.Err() == nil {
		needDeep := !hasSuffixICP(homeFindings)
		paths := DeepPaths
		if needDeep {
			paths = DeepPaths
		}
		deepPages := fetchDeep(ctx, homeURL, paths, opt.ValidateURL, info)
		for _, dp := range deepPages {
			findings := extractFromPage(dp.URL, dp.Body)
			mergeFindings(info, findings, "deep")
			markPageICP(info, dp.URL, findings)
		}
	}

	finalize(info, start)
	return info
}

// markPageICP 把该页命中的备案号回填到抓取台账，页面列表才能显示「命中」而不是空白。
func markPageICP(info *entity.ICPInfo, pageURL string, f *pageFindings) {
	if info == nil || f == nil || len(f.Matches) == 0 {
		return
	}
	for _, p := range info.Pages {
		if p.URL != pageURL {
			continue
		}
		best := pickBestICP(f.Matches)
		if best != nil {
			p.ICP = best.Number
		}
		return
	}
}

// --- 抓取 ---

// fetchResult 单页抓取结果。
type fetchResult struct {
	page entity.ICPSourcePage
	body []byte
}

// htmlClient 与项目其它抓取共用策略：允许自签证书（部分站点证书异常但内容真实）、限制体积、不无限跳转。
var htmlClient = &http.Client{
	Timeout: pageTimeout,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("跳转次数超过 3 次")
		}
		return nil
	},
}

func fetchPage(ctx context.Context, rawURL string, validate func(string) error) fetchResult {
	res := fetchResult{page: entity.ICPSourcePage{URL: rawURL}}
	start := time.Now()
	defer func() { res.page.Ms = time.Since(start).Milliseconds() }()

	if validate != nil {
		if err := validate(rawURL); err != nil {
			res.page.Error = err.Error()
			return res
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		res.page.Error = err.Error()
		return res
	}
	// 用浏览器 UA：不少企业站会对非浏览器 UA 返回空页或验证页
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.6")

	for _, hop := range []string{""} {
		_ = hop
	}
	resp, err := htmlClient.Do(req)
	if err != nil {
		res.page.Error = err.Error()
		return res
	}
	defer func() { _ = resp.Body.Close() }()

	res.page.Code = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		res.page.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return res
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if readErr != nil {
		res.page.Error = readErr.Error()
		return res
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType != "" && !strings.Contains(strings.ToLower(contentType), "html") {
		res.page.Error = "不是 HTML 页面: " + contentType
		return res
	}
	res.body = body
	res.page.OK = true
	return res
}

const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/122.0 Safari/537.36 WebsiteMonitor/" + constname.MasterVersion

// homeURLs 生成首页候选：保留用户输入的 scheme 与路径（如 /cn），并按 https→http 顺序补全。
// 输入不带 scheme 时，两种协议都要试；带路径的地址不能截成根路径，否则会抓错页面。
func homeURLs(input string) []string {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return nil
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err == nil && u.Host != "" {
			path := u.Path
			if path == "" {
				path = "/"
			}
			other := "http"
			if u.Scheme == "http" {
				other = "https"
			}
			base := u.Scheme + "://" + u.Host + path
			alt := other + "://" + u.Host + path
			if u.RawQuery != "" {
				base += "?" + u.RawQuery
				alt += "?" + u.RawQuery
			}
			return []string{base, alt}
		}
	}
	host := strings.TrimRight(raw, "/")
	return []string{"https://" + host + "/", "http://" + host + "/"}
}

// deepPage 深度页抓取结果。
type deepPage struct {
	URL  string
	Body []byte
}

// fetchDeep 并发 2 抓取深度页面，命中带后缀备案号后提前停止。
func fetchDeep(ctx context.Context, homeURL string, paths []string, validate func(string) error, info *entity.ICPInfo) []deepPage {
	base, err := url.Parse(homeURL)
	if err != nil {
		return nil
	}

	targets := deepTargets(base, paths)
	if len(targets) > maxPages {
		targets = targets[:maxPages]
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results = make([]deepPage, 0, len(targets))
		stop    bool
		slots   = make(chan struct{}, deepConcurrent)
	)

	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		mu.Lock()
		if stop {
			mu.Unlock()
			break
		}
		mu.Unlock()

		wg.Add(1)
		go func(t string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()

			mu.Lock()
			if stop {
				mu.Unlock()
				return
			}
			mu.Unlock()

			res := fetchPage(ctx, t, validate)

			mu.Lock()
			info.Pages = append(info.Pages, &res.page)
			if res.page.OK && len(res.body) > 0 {
				results = append(results, deepPage{URL: t, Body: res.body})
				if hasSuffixICP(extractFromPage(t, res.body)) {
					stop = true
				}
			}
			mu.Unlock()
		}(target)
	}
	wg.Wait()
	return results
}

// deepTargets 计算深度抓取的候选地址。
// 站点可能部署在子路径（如 /cn、/zh），这时优先抓「子路径 + 栏目」，再回退到根路径栏目，
// 否则在 /cn 这类站点上会一直抓不到 about/contact。
func deepTargets(base *url.URL, paths []string) []string {
	prefix := strings.TrimSuffix(base.Path, "/")
	if prefix == "" || prefix == "/" {
		out := make([]string, 0, len(paths))
		for _, p := range paths {
			out = append(out, joinURL(base, p))
		}
		return out
	}

	// 子路径优先，再补根路径；两类都写进候选，命中带后缀备案号后会提前停止
	out := make([]string, 0, len(paths)+len(paths)/2)
	out = append(out, joinURL(base, prefix+"/about"), joinURL(base, prefix+"/contact"))
	for _, p := range paths {
		out = append(out, joinURL(base, prefix+p))
	}
	for _, p := range paths {
		out = append(out, joinURL(base, p))
	}
	return out
}

// joinURL 用 base 的 scheme/host 和给定 path 拼出完整地址。
func joinURL(base *url.URL, path string) string {
	u := *base
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// --- 提取 ---

// pageFindings 单页提取结果。
type pageFindings struct {
	Matches []*entity.ICPMatch
	Footer  string // footer/底部区域纯文本（用于提取联系方式）
	Text    string // 整页纯文本
	Title   string
	Link    string
}

// extractFromPage 按“链接容器 → footer 容器 → 页面尾部 → 全文”的顺序提取。
func extractFromPage(pageURL string, body []byte) *pageFindings {
	out := &pageFindings{Matches: make([]*entity.ICPMatch, 0)}

	text, title, footers, linkTexts, link := parseHTML(body)
	out.Text = text
	out.Title = title
	out.Link = link
	out.Footer = strings.Join(footers, "\n")

	scopes := []struct {
		name string
		text string
		conf int
	}{
		{"beian-link", strings.Join(linkTexts, "\n"), 95},
		{"footer", out.Footer, 90},
		{"page-tail", tailChars(text, pageTailChars), 75},
		{"body", text, 60},
	}
	for _, scope := range scopes {
		if strings.TrimSpace(scope.text) == "" {
			continue
		}
		for _, m := range findICP(scope.text) {
			if len(out.Matches) > 0 && hasMatch(out.Matches, m.Number) {
				continue
			}
			m.SourceURL = pageURL
			m.Scope = scope.name
			// 记录置信度：同一备案号取最高优先级的命中位置
			if scope.conf > 0 {
				m.Confidence = scope.conf
			}
			out.Matches = append(out.Matches, m)
		}
	}
	return out
}

// hasMatch 判断是否已记录该备案号。
func hasMatch(list []*entity.ICPMatch, number string) bool {
	for _, m := range list {
		if m.Number == number {
			return true
		}
	}
	return false
}

// hasSuffixICP 是否已拿到带 -N 后缀（最完整）的备案号。
func hasSuffixICP(f *pageFindings) bool {
	if f == nil {
		return false
	}
	for _, m := range f.Matches {
		if m.Type == icpTypeBeian && strings.Contains(m.Number, "号-") {
			return true
		}
	}
	return false
}

// mergeFindings 合并单页结果到总结果，并更新联系方式/公司信息。
func mergeFindings(info *entity.ICPInfo, f *pageFindings, from string) {
	if f == nil {
		return
	}
	for _, m := range f.Matches {
		cp := *m
		if cp.Type == "" {
			cp.Type = icpTypeBeian
		}
		existing := findMatch(info.Matches, cp.Type, cp.Number)
		// 不同页面可能命中同一号码的“无后缀/有后缀”两个版本，保留更完整的一条
		if existing != nil {
			if len(cp.Number) > len(existing.Number) && strings.Contains(cp.Number, "号-") {
				existing.Number = cp.Number
				existing.Context = cp.Context
				existing.SourceURL = cp.SourceURL
				existing.Scope = cp.Scope
				existing.Confidence = cp.Confidence
			}
			continue
		}
		info.Matches = append(info.Matches, &cp)
	}
	if info.ICPLink == "" && f.Link != "" {
		info.ICPLink = f.Link
	}

	// 联系方式/公司信息：footer 优先，其次整页
	if f.Footer != "" {
		mergeContact(info, extractContact(f.Footer))
	}
	mergeContact(info, extractContact(f.Text))
	if info.WebsiteName == "" {
		info.WebsiteName = f.Title
	}
	if info.Company == "" {
		if c := extractCompany(f.Text); c != "" {
			info.Company = c
		}
	}
}

// finalize 选出最佳备案号并填充展示字段。
func finalize(info *entity.ICPInfo, start time.Time) {
	info.Ms = time.Since(start).Milliseconds()
	if info.WebsiteName == "" {
		info.WebsiteName = info.Host
	}

	best := pickBestICP(info.Matches)
	if best == nil {
		if info.Note == "" {
			info.Note = "页面中没有找到 ICP 备案号（可能在图片/JS 中渲染，或站点未公示）"
		}
		// 没有备案号也保留已提取到的联系方式
		info.ICPLink = strings.TrimSpace(info.ICPLink)
		return
	}

	info.ICP = best.Number
	info.ICPType = best.Type
	info.Confidence = best.Confidence
	if info.ICPLink == "" {
		info.ICPLink = "https://beian.miit.gov.cn/"
	}
	if info.Note == "" {
		info.Note = "从网页公示信息中提取，非官方核验"
	}
	if best.Type == icpTypeBeian {
		// 页面备案号旁经常跟着公司名，如“京ICP备12345678号-1 某某科技有限公司”
		if info.Company == "" {
			if c := companyNear(info.Matches, best); c != "" {
				info.Company = c
			}
		}
	}
}
