package subdomain

import (
	"context"
	"crypto/tls"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

// httpPage 一次 HTTP 抓取的结果。
type httpPage struct {
	Code     int
	Header   http.Header
	Body     []byte
	FinalURL string
	TLS      *tls.ConnectionState
	Ms       int64
}

// fetchPage 抓取一个 URL，带 SSRF 校验、超时、体积与跳转限制。
func (r *Runner) fetchPage(ctx context.Context, rawURL string, maxBody int64) (*httpPage, error) {
	if r.validateURL != nil {
		if err := r.validateURL(rawURL); err != nil {
			return nil, err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("请求构造失败: %w", err)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor/"+constname.MasterVersion+" (+subdomain-tool)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

	start := time.Now()
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if maxBody <= 0 {
		maxBody = 512 << 10
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return &httpPage{
		Code:     resp.StatusCode,
		Header:   resp.Header,
		Body:     body,
		FinalURL: finalURL,
		TLS:      resp.TLS,
		Ms:       time.Since(start).Milliseconds(),
	}, nil
}

// probeHost 对已解析 host 做 HTTP + TLS 指纹验证。
func (r *Runner) probeHost(ctx context.Context, host string, rec entity.SubdomainDNSRecord) (httpInfo *entity.SubdomainHTTPInfo, cert *entity.SubdomainCertInfo) {
	httpInfo = &entity.SubdomainHTTPInfo{}
	var lastErr error

	for _, scheme := range []string{"https", "http"} {
		page, err := r.fetchPage(ctx, scheme+"://"+host+"/", 256<<10)
		if err != nil {
			lastErr = err
			continue
		}

		httpInfo.Code = page.Code
		httpInfo.Ms = page.Ms
		httpInfo.FinalURL = page.FinalURL
		httpInfo.Server = page.Header.Get("Server")
		httpInfo.PoweredBy = page.Header.Get("X-Powered-By")
		httpInfo.Title = titleFromHTML(page.Body)
		httpInfo.CDN = cdnProvider(rec.CNAME)

		if page.TLS != nil && len(page.TLS.PeerCertificates) > 0 {
			c := page.TLS.PeerCertificates[0]
			cert = &entity.SubdomainCertInfo{
				Subject:  c.Subject.CommonName,
				Issuer:   certIssuer(c.Issuer.CommonName, c.Issuer.Organization),
				NotAfter: c.NotAfter.Unix(),
				Days:     int(time.Until(c.NotAfter).Hours() / 24),
			}
			if len(c.DNSNames) > 0 {
				cert.DNSNames = c.DNSNames
				if len(cert.DNSNames) > 50 {
					cert.DNSNames = cert.DNSNames[:50]
				}
			}
			cert.TLSVersion = tlsVersionName(page.TLS.Version)
		}
		httpInfo.Error = ""
		return httpInfo, cert
	}

	httpInfo.Error = "HTTP 请求失败"
	if lastErr != nil {
		httpInfo.Error = truncateText(lastErr.Error(), 120)
	}
	return httpInfo, nil
}

var (
	reTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reSpace = regexp.MustCompile(`\s+`)
)

func titleFromHTML(body []byte) string {
	m := reTitle.FindSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	title := html.UnescapeString(string(m[1]))
	title = reSpace.ReplaceAllString(title, " ")
	title = strings.TrimSpace(title)
	return truncateText(title, 200)
}

func certIssuer(cn string, org []string) string {
	if len(org) > 0 && strings.TrimSpace(org[0]) != "" {
		return strings.TrimSpace(org[0])
	}
	return cn
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS 1.3"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS10:
		return "TLS 1.0"
	default:
		return ""
	}
}

// cdnProvider 根据 CNAME 与 Server 头识别常见 CDN/SaaS。
func cdnProvider(cnames []string) string {
	suffixes := []struct {
		key  string
		name string
	}{
		{"cloudflare", "Cloudflare"},
		{"cloudfront.net", "CloudFront"},
		{"akamai", "Akamai"},
		{"edgekey.net", "Akamai"},
		{"edgesuite.net", "Akamai"},
		{"fastly", "Fastly"},
		{"azureedge.net", "Azure CDN"},
		{"alicdn.com", "阿里云 CDN"},
		{"qcloud", "腾讯云 CDN"},
		{"cdngslb.com", "腾讯云 CDN"},
		{"hwclouds", "华为云 CDN"},
		{"googlehosted", "Google"},
		{"netlify", "Netlify"},
		{"vercel", "Vercel"},
		{"github.io", "GitHub Pages"},
		{"bunnycdn", "BunnyCDN"},
		{"incapdns", "Imperva"},
		{"sucuri", "Sucuri"},
	}
	for _, cname := range cnames {
		lower := strings.ToLower(strings.TrimSuffix(cname, "."))
		for _, s := range suffixes {
			if strings.Contains(lower, s.key) {
				return s.name
			}
		}
	}
	return ""
}
