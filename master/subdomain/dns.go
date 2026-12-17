package subdomain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

// DNSResolver 便于单元测试注入假 DNS。
type DNSResolver interface {
	Query(ctx context.Context, name string, qtype uint16) ([]dnsx.Answer, error)
}

// resolveHost 查询一个 host 的 A/AAAA/CNAME；返回记录与是否存在。
// 查询失败（超时/NXDOMAIN）不作为任务失败，只表示这个候选没有解析。
func (r *Runner) resolveHost(ctx context.Context, host string) (entity.SubdomainDNSRecord, bool) {
	return r.resolveHostWith(ctx, r.dns, host)
}

func (r *Runner) resolveHostWith(ctx context.Context, resolver DNSResolver, host string) (entity.SubdomainDNSRecord, bool) {
	var rec entity.SubdomainDNSRecord

	a, _ := r.queryWith(ctx, resolver, host, dnsx.TypeA)
	for _, ans := range a {
		if ans.Type == dnsx.TypeA && ans.Value != "" {
			rec.A = appendUnique(rec.A, ans.Value)
		}
	}
	if len(rec.A) == 0 {
		// A 为空时优先看 CNAME；CNAME-only 也是真实存在的子域。
		cname, _ := r.queryWith(ctx, resolver, host, dnsx.TypeCNAME)
		for _, ans := range cname {
			if ans.Type == dnsx.TypeCNAME && ans.Target == "" && ans.Value != "" {
				rec.CNAME = appendUnique(rec.CNAME, strings.TrimSuffix(ans.Value, "."))
			}
			if ans.Target != "" {
				rec.CNAME = appendUnique(rec.CNAME, strings.TrimSuffix(ans.Target, "."))
			}
		}
		if len(rec.CNAME) == 0 {
			aaaa, _ := r.queryWith(ctx, resolver, host, dnsx.TypeAAAA)
			for _, ans := range aaaa {
				if ans.Type == dnsx.TypeAAAA && ans.Value != "" {
					rec.AAAA = appendUnique(rec.AAAA, ans.Value)
				}
			}
		}
	} else {
		// 有 A 时也补 CNAME，用于 CDN 识别。
		cname, _ := r.queryWith(ctx, resolver, host, dnsx.TypeCNAME)
		for _, ans := range cname {
			if ans.Type == dnsx.TypeCNAME && ans.Value != "" {
				rec.CNAME = appendUnique(rec.CNAME, strings.TrimSuffix(ans.Value, "."))
			}
		}
	}

	exists := len(rec.A) > 0 || len(rec.AAAA) > 0 || len(rec.CNAME) > 0
	return rec, exists
}

func (r *Runner) query(ctx context.Context, name string, qtype uint16) ([]dnsx.Answer, error) {
	return r.queryWith(ctx, r.dns, name, qtype)
}

func (r *Runner) queryWith(ctx context.Context, resolver DNSResolver, name string, qtype uint16) ([]dnsx.Answer, error) {
	if resolver == nil {
		return nil, fmt.Errorf("DNS 未初始化")
	}
	return resolver.Query(ctx, name, qtype)
}

// authoritativeResolver 读取根域的 NS，返回第一台权威服务器；没有则返回 nil。
// 它只用于“被动/爬虫源命中但公共解析失败”的少量复核，避免对权威服务器做全量爆破。
func (r *Runner) authoritativeResolver(ctx context.Context) DNSResolver {
	answers, err := r.query(ctx, r.root, dnsx.TypeNS)
	if err != nil {
		return nil
	}
	for _, ans := range answers {
		if ans.Type != dnsx.TypeNS {
			continue
		}
		server := strings.TrimSuffix(strings.TrimSpace(ans.Value), ".")
		if server == "" {
			continue
		}
		return &dnsQuery{
			client: dnsx.NewClient(r.cfg.QueryTimeout),
			server: server,
		}
	}
	return nil
}

// detectWildcard 用随机标签探测根域泛解析，返回通配符命中的 IP 集合。
// 只做 IP 对比，不抓 HTTP 内容，避免对目标产生额外请求。
func (r *Runner) detectWildcard(ctx context.Context) []string {
	ips := make([]string, 0)
	seen := map[string]struct{}{}

	for i := 0; i < 2; i++ {
		label := randomLabel()
		host := label + "." + r.root

		a, _ := r.query(ctx, host, dnsx.TypeA)
		for _, ans := range a {
			if ans.Type != dnsx.TypeA || ans.Value == "" {
				continue
			}
			if _, ok := seen[ans.Value]; ok {
				continue
			}
			seen[ans.Value] = struct{}{}
			ips = append(ips, ans.Value)
		}

		if len(ips) > 0 {
			// 一次命中即可判定泛解析；第二次只是降低偶发解析的误判。
			break
		}
	}
	return ips
}

// wildcardMatch 判断 host 的解析 IP 是否与泛解析 IP 完全重合。
func wildcardMatch(rec entity.SubdomainDNSRecord, wildcardIPs []string) bool {
	if len(wildcardIPs) == 0 || len(rec.A)+len(rec.AAAA) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(wildcardIPs))
	for _, ip := range wildcardIPs {
		set[ip] = struct{}{}
	}
	for _, ip := range rec.A {
		if _, ok := set[ip]; !ok {
			return false
		}
	}
	for _, ip := range rec.AAAA {
		if _, ok := set[ip]; !ok {
			return false
		}
	}
	return true
}

// validateDNS 并发解析全部候选，返回解析成功的记录与统计。
// 解析失败的候选不会进入结果表（避免把几千个字典失败项塞给前端）。
// strongHosts 命中但公共解析失败的，会用权威 NS 复核一次（数量通常很少）。
func (r *Runner) validateDNS(ctx context.Context, hosts []string, auth DNSResolver, strongHosts map[string]bool) (map[string]entity.SubdomainDNSRecord, error) {
	results := make(map[string]entity.SubdomainDNSRecord, len(hosts))
	jobs := make(chan string)
	var wg sync.WaitGroup

	workers := r.cfg.Concurrency
	if workers < 1 {
		workers = 20
	}
	if workers > len(hosts) {
		workers = len(hosts)
	}

	var mu sync.Mutex
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for host := range jobs {
				select {
				case <-ctx.Done():
					return
				default:
				}
				rec, ok := r.resolveHost(ctx, host)
				if !ok && auth != nil && strongHosts[host] {
					rec, ok = r.resolveHostWith(ctx, auth, host)
				}
				if !ok {
					continue
				}
				mu.Lock()
				results[host] = rec
				mu.Unlock()
			}
		}()
	}

send:
	for _, host := range hosts {
		select {
		case <-ctx.Done():
			break send
		case jobs <- host:
		}
	}
	close(jobs)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return results, err
	}
	return results, nil
}

// runRecords 从邮件与 SRV 记录里提取子域候选。
func (r *Runner) runRecords(ctx context.Context) ([]string, error) {
	hosts := make([]string, 0)
	add := func(raw string) {
		if h := NormalizeHost(raw, r.root); h != "" {
			hosts = append(hosts, h)
		}
	}

	// MX：邮件交换记录经常直接指向 mail.example.com。
	mx, _ := r.query(ctx, r.root, dnsx.TypeMX)
	for _, ans := range mx {
		if ans.Type == dnsx.TypeMX && ans.Target != "" {
			add(ans.Target)
		}
	}

	// SPF / TXT：a:、mx:、include:、exists: 里可能带内部主机。
	txt, _ := r.query(ctx, r.root, dnsx.TypeTXT)
	for _, ans := range txt {
		if ans.Type != dnsx.TypeTXT {
			continue
		}
		for _, h := range ParseSPFHosts(ans.Value) {
			add(h)
		}
	}

	// MTA-STS 策略主机是一个真实存在的常见子域；_mta-sts TXT 存在更值得加入。
	mtaTXT, _ := r.query(ctx, "_mta-sts."+r.root, dnsx.TypeTXT)
	if len(mtaTXT) > 0 {
		add("mta-sts." + r.root)
	}
	dmarcTXT, _ := r.query(ctx, "_dmarc."+r.root, dnsx.TypeTXT)
	_ = dmarcTXT

	// 常见 SRV 服务名。目标在根域下才收；第三方（如 outlook.com）跳过。
	srvNames := []string{
		"_autodiscover._tcp", "_sip._tls", "_sip._tcp", "_sips._tcp",
		"_xmpp-server._tcp", "_xmpp-client._tcp", "_ldap._tcp", "_kerberos._tcp",
		"_caldav._tcp", "_caldavs._tcp", "_carddav._tcp", "_carddavs._tcp",
	}
	hasAutoDiscover := false
	for _, name := range srvNames {
		ans, _ := r.query(ctx, name+"."+r.root, dnsx.TypeSRV)
		if len(ans) > 0 && name == "_autodiscover._tcp" {
			hasAutoDiscover = true
		}
		for _, a := range ans {
			if a.Type == dnsx.TypeSRV && a.Target != "" {
				add(a.Target)
			}
		}
	}

	// 自动发现端点：只有 SRV 记录存在时才加入，避免给所有域名凭空加两条死记录。
	if hasAutoDiscover {
		add("autodiscover." + r.root)
	}

	return hosts, nil
}

// ParseSPFHosts 从 SPF TXT 中提取 a:/mx:/include:/exists: 指定的主机。
func ParseSPFHosts(txt string) []string {
	fields := strings.Fields(strings.TrimSpace(txt))
	out := make([]string, 0)
	for _, f := range fields {
		lower := strings.ToLower(f)
		switch {
		case strings.HasPrefix(lower, "a:"),
			strings.HasPrefix(lower, "mx:"),
			strings.HasPrefix(lower, "include:"),
			strings.HasPrefix(lower, "exists:"):
			v := strings.TrimSpace(f[strings.Index(f, ":")+1:])
			if v != "" && !strings.Contains(v, "%") {
				out = append(out, v)
			}
		}
	}
	return out
}

func randomLabel() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err == nil {
		return "wm" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("wm%d", time.Now().UnixNano())
}

// appendUnique 去重追加，保持顺序稳定。
func appendUnique(dst []string, values ...string) []string {
	seen := make(map[string]struct{}, len(dst))
	for _, v := range dst {
		seen[v] = struct{}{}
	}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		dst = append(dst, v)
	}
	return dst
}
