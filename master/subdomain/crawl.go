package subdomain

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	reAbsURL   = regexp.MustCompile(`(?i)(?:https?:)?//[a-z0-9._-]+(?::[0-9]+)?[^"'<>\s\)]*`)
	reScript   = regexp.MustCompile(`(?is)<script[^>]+src=["']([^"']+)["']`)
	reHref     = regexp.MustCompile(`(?is)<a[^>]+href=["']([^"']+)["']`)
	reLoc      = regexp.MustCompile(`(?is)<loc>([^<]+)</loc>`)
	reLinkTag  = regexp.MustCompile(`(?is)<link[^>]+href=["']([^"']+)["']`)
	reMetaHost = regexp.MustCompile(`(?is)(?:dns-prefetch|preconnect)[^>]*href=["']([^"']+)["']`)
)

// runCrawl 抓取目标站点首页/robots/sitemap/JS/响应头/well-known，提取同根域 host。
func (r *Runner) runCrawl(ctx context.Context) ([]string, error) {
	hosts := make([]string, 0)
	seenHost := map[string]struct{}{}
	addHosts := func(text string) {
		for _, h := range ExtractHosts(text, r.root) {
			if _, ok := seenHost[h]; ok {
				continue
			}
			seenHost[h] = struct{}{}
			hosts = append(hosts, h)
		}
	}

	base, homePage := r.crawlHomepage(ctx)
	if homePage == nil {
		return nil, fmt.Errorf("目标站点首页不可访问")
	}
	addHosts(string(homePage.Body))
	addHosts(headerText(homePage.Header))

	maxPages := r.cfg.MaxCrawlPages
	if maxPages <= 0 {
		maxPages = 20
	}

	visited := map[string]struct{}{}
	queue := make([]string, 0, 32)
	enqueue := func(raw string) {
		if len(queue) >= maxPages*3 {
			return
		}
		u := r.normalizeCrawlURL(raw, base)
		if u == "" {
			return
		}
		if _, ok := visited[u]; ok {
			return
		}
		visited[u] = struct{}{}
		queue = append(queue, u)
	}

	// 首页上的链接、脚本、路由提示。
	for _, raw := range crawlLinks(string(homePage.Body)) {
		enqueue(raw)
	}
	for _, raw := range scriptURLs(string(homePage.Body)) {
		enqueue(raw)
	}

	// 固定入口：robots、sitemap、well-known、安全策略文件。
	for _, path := range []string{
		"/robots.txt", "/sitemap.xml", "/.well-known/security.txt",
		"/.well-known/openid-configuration", "/.well-known/change-password",
	} {
		enqueue(base + path)
	}

	jsCount := 0
	pageCount := 0
	for len(queue) > 0 && pageCount < maxPages {
		select {
		case <-ctx.Done():
			return hosts, ctx.Err()
		default:
		}

		raw := queue[0]
		queue = queue[1:]

		if skipCrawlURL(raw) {
			continue
		}

		page, err := r.fetchPage(ctx, raw, 1<<20)
		if err != nil {
			continue
		}
		pageCount++

		text := string(page.Body)
		addHosts(text)
		addHosts(headerText(page.Header))

		if strings.Contains(strings.ToLower(raw), ".js") || strings.Contains(page.Header.Get("Content-Type"), "javascript") {
			if jsCount < 8 {
				jsCount++
				for _, rawURL := range absoluteURLs(text) {
					enqueue(rawURL)
				}
			}
			continue
		}

		if strings.Contains(text, "<sitemapindex") {
			for i, loc := range sitemapLocs(text) {
				if i >= 3 {
					break
				}
				enqueue(loc)
			}
			continue
		}

		if strings.Contains(text, "<urlset") || strings.Contains(text, "<loc>") {
			for _, loc := range sitemapLocs(text) {
				enqueue(loc)
			}
		}

		for _, rawURL := range crawlLinks(text) {
			enqueue(rawURL)
		}
		for _, rawURL := range scriptURLs(text) {
			enqueue(rawURL)
		}
	}

	return hosts, nil
}

// crawlHomepage 先试 https，再回退 http。
func (r *Runner) crawlHomepage(ctx context.Context) (string, *httpPage) {
	for _, scheme := range []string{"https", "http"} {
		base := scheme + "://" + r.root
		page, err := r.fetchPage(ctx, base+"/", 512<<10)
		if err == nil {
			return base, page
		}
	}
	return "", nil
}

func headerText(h map[string][]string) string {
	if len(h) == 0 {
		return ""
	}
	var b strings.Builder
	for k, values := range h {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(strings.Join(values, " "))
		b.WriteString("\n")
	}
	return b.String()
}

func crawlLinks(text string) []string {
	out := make([]string, 0, 32)
	for _, re := range []*regexp.Regexp{reHref, reLinkTag, reMetaHost} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if len(m) > 1 {
				out = append(out, strings.TrimSpace(m[1]))
			}
		}
	}
	for _, raw := range absoluteURLs(text) {
		out = append(out, raw)
	}
	return out
}

func scriptURLs(text string) []string {
	out := make([]string, 0, 8)
	for _, m := range reScript.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			out = append(out, strings.TrimSpace(m[1]))
		}
	}
	return out
}

func absoluteURLs(text string) []string {
	out := make([]string, 0, 16)
	for _, raw := range reAbsURL.FindAllString(text, -1) {
		out = append(out, raw)
	}
	return out
}

func sitemapLocs(text string) []string {
	out := make([]string, 0, 16)
	for _, m := range reLoc.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			out = append(out, strings.TrimSpace(m[1]))
		}
	}
	return out
}

// normalizeCrawlURL 把相对地址解析成绝对地址，只保留同根域的 http(s) URL。
func (r *Runner) normalizeCrawlURL(raw, base string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	for _, prefix := range []string{"#", "javascript:", "mailto:", "tel:", "data:", "blob:"} {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}

	baseURL, err := url.Parse(base + "/")
	if err != nil {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	abs := baseURL.ResolveReference(ref)
	if abs.Scheme != "http" && abs.Scheme != "https" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(abs.Hostname(), "."))
	if NormalizeHost(host, r.root) == "" && host != r.root {
		return ""
	}
	abs.Fragment = ""
	return abs.String()
}

func skipCrawlURL(raw string) bool {
	lower := strings.ToLower(raw)
	for _, suffix := range []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".svg", ".ico",
		".css", ".pdf", ".zip", ".rar", ".7z", ".tar", ".gz", ".mp4", ".mp3", ".woff", ".woff2", ".ttf"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}
