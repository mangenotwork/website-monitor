package subdomain

import (
	"context"
	"strings"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

// enrichHosts 在 DNS/HTTP 验证之后补充 IP 属地、归属评分与接管风险。
func (r *Runner) enrichHosts(ctx context.Context, hosts []*entity.SubdomainHost, rootIPs []string, progress ProgressFunc) {
	if len(hosts) == 0 {
		return
	}

	if r.ipGeo != nil {
		geoCount := 0
		for _, h := range hosts {
			if len(h.IPs) == 0 {
				continue
			}
			for _, ip := range h.IPs {
				if geoCount >= 200 {
					break
				}
				address, isp := r.ipGeo(ip)
				if address == "" && isp == "" {
					continue
				}
				h.Geo = append(h.Geo, &entity.SubdomainIPGeo{IP: ip, Address: address, ISP: isp})
				geoCount++
			}
		}
	}

	for _, h := range hosts {
		attributeHost(h, rootIPs)
	}

	if r.cfg.Takeover {
		start := time.Now()
		count := r.detectTakeover(ctx, hosts)
		if progress != nil {
			progress("takeover", "done", count, time.Since(start).Milliseconds(), "")
		}
	}
}

// rootIPs 解析根域 A/AAAA，用于“与根域同 IP”的归属判断。
func (r *Runner) rootIPs(ctx context.Context) []string {
	a, _ := r.query(ctx, r.root, dnsx.TypeA)
	aaaa, _ := r.query(ctx, r.root, dnsx.TypeAAAA)
	out := make([]string, 0, len(a)+len(aaaa))
	for _, ans := range a {
		if ans.Type == dnsx.TypeA && ans.Value != "" {
			out = appendUnique(out, ans.Value)
		}
	}
	for _, ans := range aaaa {
		if ans.Type == dnsx.TypeAAAA && ans.Value != "" {
			out = appendUnique(out, ans.Value)
		}
	}
	return out
}

// attributeHost 计算轻量归属评分。规则尽量可解释，不引入外部评分库。
func attributeHost(h *entity.SubdomainHost, rootIPs []string) {
	score := 0
	reasons := make([]string, 0, 4)

	for _, s := range h.Sources {
		switch s {
		case "site-data", "crawl", "records", "cert-san":
			score += 3
			reasons = append(reasons, "平台/抓取证据:"+s)
		case "certspotter", "crt", "hackertarget", "wayback":
			score += 1
		}
	}
	if h.Cert != nil && certCoversRoot(h.Cert.DNSNames, h.Root) {
		score += 1
		reasons = append(reasons, "证书 SAN 含根域")
	}
	if sharesIP(h.IPs, rootIPs) {
		score += 2
		reasons = append(reasons, "与根域同 IP")
	}
	if h.State == entity.SubdomainStateAlive {
		score += 1
	}
	if h.Wildcard {
		score -= 2
		reasons = append(reasons, "泛解析命中")
	}
	if score == 0 {
		score = 1
	}

	switch {
	case score >= 4:
		h.Attribution = "high"
	case score >= 2:
		h.Attribution = "medium"
	default:
		h.Attribution = "low"
	}
	h.AttributionReasons = reasons
}

func sharesIP(hostIPs, rootIPs []string) bool {
	if len(hostIPs) == 0 || len(rootIPs) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(rootIPs))
	for _, ip := range rootIPs {
		set[ip] = struct{}{}
	}
	for _, ip := range hostIPs {
		if _, ok := set[ip]; ok {
			return true
		}
	}
	return false
}

func certCoversRoot(names []string, root string) bool {
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "*.")))
		if name == root {
			return true
		}
	}
	return false
}

// filterIgnored 去掉用户忽略的 host，返回剩余结果与被忽略数量。
func (r *Runner) filterIgnored(hosts []*entity.SubdomainHost) ([]*entity.SubdomainHost, int) {
	if r.ignore == nil || len(hosts) == 0 {
		return hosts, 0
	}
	out := make([]*entity.SubdomainHost, 0, len(hosts))
	ignored := 0
	for _, h := range hosts {
		if r.ignore(r.root, h.Host) {
			ignored++
			continue
		}
		out = append(out, h)
	}
	return out, ignored
}

type takeoverVendor struct {
	suffix  string
	name    string
	markers []string
}

var takeoverVendors = []takeoverVendor{
	{"s3.amazonaws.com", "AWS S3", []string{"nosuchbucket", "the specified bucket does not exist"}},
	{"github.io", "GitHub Pages", []string{"there isn't a github pages site here"}},
	{"herokuapp.com", "Heroku", []string{"no such app", "there is no app"}},
	{"azurewebsites.net", "Azure App Service", []string{"404 web site not found", "web site not found"}},
	{"cloudapp.azure.com", "Azure", []string{"404 web site not found"}},
	{"netlify.app", "Netlify", []string{"not found - request id"}},
	{"vercel.app", "Vercel", []string{"the deployment could not be found", "deployment_not_found"}},
	{"myshopify.com", "Shopify", []string{"sorry, this shop is currently unavailable"}},
	{"fastly.net", "Fastly", []string{"fastly error"}},
	{"bitbucket.io", "Bitbucket", []string{"repository not found"}},
	{"gitlab.io", "GitLab Pages", nil},
	{"surge.sh", "Surge", []string{"project not found"}},
	{"unbounce.com", "Unbounce", nil},
	{"pantheon.io", "Pantheon", nil},
}

// detectTakeover 对 CNAME 指向已知 SaaS 的 host 做有限探测：
// 只有命中占位页标记，或 host 完全不可达时才标记“疑似接管”，不做利用。
func (r *Runner) detectTakeover(ctx context.Context, hosts []*entity.SubdomainHost) int {
	checked := 0
	count := 0
	for _, h := range hosts {
		if checked >= 20 {
			break
		}
		if len(h.DNS.CNAME) == 0 {
			continue
		}
		if h.HTTP != nil && h.HTTP.Code == 200 {
			continue
		}
		vendor, target := matchTakeoverVendor(h.DNS.CNAME)
		if vendor == nil || target == "" {
			continue
		}
		checked++

		markerHit := ""
		page, err := r.fetchPage(ctx, "https://"+target+"/", 128<<10)
		if err == nil && page != nil {
			body := strings.ToLower(string(page.Body))
			for _, marker := range vendor.markers {
				if strings.Contains(body, marker) {
					markerHit = marker
					break
				}
			}
		}

		switch {
		case markerHit != "":
			h.Takeover = &entity.SubdomainTakeover{
				Provider: vendor.name,
				Evidence: "CNAME 指向 " + target + "，目标返回占位页标记: " + markerHit,
			}
		case err != nil && (h.HTTP == nil || h.HTTP.Code == 0):
			h.Takeover = &entity.SubdomainTakeover{
				Provider: vendor.name,
				Evidence: "CNAME 指向 " + target + "，目标不可达（疑似悬空）",
			}
		}
		if h.Takeover != nil {
			count++
			h.Tags = appendUnique(h.Tags, "takeover")
		}
	}
	return count
}

func matchTakeoverVendor(cnames []string) (*takeoverVendor, string) {
	for _, cname := range cnames {
		cname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cname), "."))
		for i := range takeoverVendors {
			if strings.HasSuffix(cname, "."+takeoverVendors[i].suffix) {
				return &takeoverVendors[i], cname
			}
		}
	}
	return nil, ""
}
