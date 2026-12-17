package subdomain

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

// Config 一次子域名探索的参数。Root/Sources 由 handler 规范化后传入。
type Config struct {
	Root           string
	Mode           string
	Sources        []string
	Dict           string
	ExtraLabels    []string
	Permute        bool
	Recursive      bool
	RecursiveDepth int
	CertSAN        bool
	Takeover       bool
	Concurrency    int
	MaxCandidates  int
	MaxHTTPHosts   int
	MaxCrawlPages  int
	QueryTimeout   time.Duration
	HTTPTimeout    time.Duration
	Budget         time.Duration
	Resolvers      []string
}

// RunResult 引擎输出。
type RunResult struct {
	Hosts       []*entity.SubdomainHost
	WildcardIPs []string
	Notes       []string
	Candidates  int
	Resolved    int
	Alive       int
	Dead        int
	Wildcard    int
	Ignored     int
	Takeover    int
}

// ProgressFunc 源进度回调。
type ProgressFunc func(key, status string, candidates int, ms int64, errMsg string)

// SiteDataFunc 由 handler 注入：按 root 返回平台已采集的 URL/外链/JS 种子。
type SiteDataFunc func(root string) ([]string, error)

// IPGeoFunc 由 handler 注入：把 IP 解析成属地与运营商。
type IPGeoFunc func(ip string) (address, isp string)

// IgnoreFunc 由 handler 注入：判断某个 root 下的 host 是否被用户忽略。
type IgnoreFunc func(root, host string) bool

// Runner 一次任务的执行上下文。
type Runner struct {
	cfg          *Config
	root         string
	dns          DNSResolver
	sourceClient *http.Client
	httpClient   *http.Client
	siteData     SiteDataFunc
	ipGeo        IPGeoFunc
	ignore       IgnoreFunc

	// ValidateURL 由 handler 注入 dao.CheckURLAllowed，测试时可留空。
	validateURL func(string) error
}

// NewRunner 构建默认 Runner。handler 可在返回后设置 ValidateURL。
func NewRunner(cfg *Config) (*Runner, error) {
	if cfg == nil {
		return nil, fmt.Errorf("参数为空")
	}
	if cfg.Root == "" {
		return nil, fmt.Errorf("根域为空")
	}
	if err := fillDefaults(cfg); err != nil {
		return nil, err
	}

	r := &Runner{
		cfg:  cfg,
		root: cfg.Root,
		sourceClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
	r.httpClient = &http.Client{
		Timeout: cfg.HTTPTimeout,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     30 * time.Second,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("跳转次数超过 5 次")
			}
			host := strings.ToLower(strings.TrimSuffix(req.URL.Hostname(), "."))
			if host != r.root && NormalizeHost(host, r.root) == "" {
				return fmt.Errorf("跳转离开目标根域，已停止")
			}
			if r.validateURL != nil {
				return r.validateURL(req.URL.String())
			}
			return nil
		},
	}

	servers := []string{"223.5.5.5", "119.29.29.29"}
	if len(cfg.Resolvers) > 0 {
		servers = servers[:0]
		for _, s := range cfg.Resolvers {
			if s = strings.TrimSpace(s); s != "" {
				servers = append(servers, s)
			}
		}
	}
	if len(servers) == 0 {
		servers = []string{"223.5.5.5"}
	}
	r.dns = &multiDNS{
		client:  dnsx.NewClient(cfg.QueryTimeout),
		servers: servers,
	}
	return r, nil
}

// SetURLValidator 注入 SSRF 校验（handler 调用）。
func (r *Runner) SetURLValidator(fn func(string) error) {
	r.validateURL = fn
}

// SetSiteData 注入平台已采数据提供器（handler 调用）。
func (r *Runner) SetSiteData(fn SiteDataFunc) {
	r.siteData = fn
}

// SetIPGeo 注入 IP 属地解析器（handler 调用）。
func (r *Runner) SetIPGeo(fn IPGeoFunc) {
	r.ipGeo = fn
}

// SetIgnore 注入忽略名单判断（handler 调用）。
func (r *Runner) SetIgnore(fn IgnoreFunc) {
	r.ignore = fn
}

func fillDefaults(cfg *Config) error {
	if cfg.Dict == "" {
		cfg.Dict = "medium"
	}
	if cfg.Dict != "small" && cfg.Dict != "medium" {
		return fmt.Errorf("字典档位仅支持 small/medium")
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 40
	}
	if cfg.Concurrency > 200 {
		cfg.Concurrency = 200
	}
	if cfg.MaxCandidates <= 0 {
		cfg.MaxCandidates = 6000
	}
	if cfg.MaxCandidates > 20000 {
		cfg.MaxCandidates = 20000
	}
	if cfg.MaxHTTPHosts <= 0 {
		cfg.MaxHTTPHosts = 200
	}
	if cfg.MaxHTTPHosts > 500 {
		cfg.MaxHTTPHosts = 500
	}
	if cfg.MaxCrawlPages <= 0 {
		cfg.MaxCrawlPages = 20
	}
	if cfg.MaxCrawlPages > 60 {
		cfg.MaxCrawlPages = 60
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 1500 * time.Millisecond
	}
	if cfg.QueryTimeout > 5*time.Second {
		cfg.QueryTimeout = 5 * time.Second
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 8 * time.Second
	}
	if cfg.HTTPTimeout > 20*time.Second {
		cfg.HTTPTimeout = 20 * time.Second
	}
	if cfg.Budget <= 0 {
		cfg.Budget = 5 * time.Minute
	}
	if cfg.Budget > 15*time.Minute {
		cfg.Budget = 15 * time.Minute
	}
	return nil
}

// Run 执行一次完整任务：发现 → DNS 验证 → HTTP 指纹 → 结果整理。
func (r *Runner) Run(ctx context.Context, progress ProgressFunc) (*RunResult, error) {
	started := time.Now()
	cands := map[string]*candidate{}
	var mu sync.Mutex

	// 泛解析探测与数据源并行，尽量不拉长总耗时。
	wildcardCh := make(chan []string, 1)
	go func() { wildcardCh <- r.detectWildcard(ctx) }()

	notes := make([]string, 0)
	sourceKeys := r.cfg.Sources
	if len(sourceKeys) == 0 {
		sourceKeys = defaultSources()
	}

	var wg sync.WaitGroup
	for _, key := range sourceKeys {
		def, ok := sourceDef(key)
		if !ok {
			continue
		}

		wg.Add(1)
		go func(def SourceDef) {
			defer wg.Done()
			defer func() {
				if rec := recover(); rec != nil {
					if progress != nil {
						progress(def.Key, "error", 0, 0, fmt.Sprintf("数据源异常: %v", rec))
					}
					mu.Lock()
					notes = append(notes, def.Label+" 异常："+truncateText(fmt.Sprintf("%v", rec), 100))
					mu.Unlock()
				}
			}()
			if progress != nil {
				progress(def.Key, "running", 0, 0, "")
			}
			start := time.Now()

			hosts, err := r.runOneSource(ctx, def)
			ms := time.Since(start).Milliseconds()
			if err != nil {
				if progress != nil {
					progress(def.Key, "error", 0, ms, err.Error())
				}
				mu.Lock()
				notes = append(notes, def.Label+" 失败："+truncateText(err.Error(), 100))
				mu.Unlock()
				return
			}

			added := 0
			mu.Lock()
			for _, h := range hosts {
				h = NormalizeHost(h, r.root)
				if h == "" {
					continue
				}
				c, exists := cands[h]
				if !exists {
					c = &candidate{host: h, sources: map[string]bool{}}
					cands[h] = c
				}
				if _, dup := c.sources[def.Key]; !dup {
					c.sources[def.Key] = true
					added++
				}
			}
			mu.Unlock()

			if progress != nil {
				progress(def.Key, "done", added, ms, "")
			}
		}(def)
	}
	wg.Wait()

	wildcardIPs := <-wildcardCh
	if len(wildcardIPs) > 0 {
		notes = append(notes, "检测到泛解析（通配符解析），已对命中的候选做降权标记")
	}

	// 候选上限：按来源置信度优先保留被动/爬虫/记录源，字典源只保留一部分。
	if r.cfg.Recursive {
		start := time.Now()
		added := 0
		depth := r.cfg.RecursiveDepth
		if depth <= 0 {
			depth = 1
		}
		if depth > 2 {
			depth = 2
		}
		for i := 0; i < depth; i++ {
			added += r.expandRecursive(cands, 600-added)
			if added >= 600 {
				break
			}
		}
		if progress != nil {
			progress("recursive", "done", added, time.Since(start).Milliseconds(), "")
		}
		if added > 0 {
			notes = append(notes, fmt.Sprintf("递归发现补充 %d 个候选", added))
		}
	}

	candidateHosts := trimCandidates(cands, r.cfg.MaxCandidates)
	if len(cands) > len(candidateHosts) {
		notes = append(notes, fmt.Sprintf("候选超过上限 %d，已优先保留高置信来源", r.cfg.MaxCandidates))
	}

	// DNS 验证。被动/爬虫/记录源命中但公共解析失败的，用权威 NS 复核一次。
	strongHosts := make(map[string]bool, len(cands))
	for h, c := range cands {
		if c.strong() {
			strongHosts[h] = true
		}
	}
	auth := r.authoritativeResolver(ctx)
	recs, err := r.validateDNS(ctx, candidateHosts, auth, strongHosts)
	if err != nil {
		return nil, err
	}

	// 组装 host；字典源查不到的候选直接丢弃，被动源保留为 dead 以展示历史线索。
	hosts := make([]*entity.SubdomainHost, 0, len(recs))
	dead := 0
	for _, h := range candidateHosts {
		c := cands[h]
		rec, ok := recs[h]
		if !ok {
			if c.strong() {
				hosts = append(hosts, &entity.SubdomainHost{
					Host:       h,
					Root:       r.root,
					Sources:    c.sourceList(),
					FirstSeen:  started.Unix(),
					State:      entity.SubdomainStateDead,
					Wildcard:   false,
					Confidence: 40,
					Tags:       c.tags(),
				})
				dead++
			}
			continue
		}

		host := &entity.SubdomainHost{
			Host:      h,
			Root:      r.root,
			Sources:   c.sourceList(),
			FirstSeen: started.Unix(),
			DNS:       rec,
			IPs:       appendUnique(rec.A, rec.AAAA...),
			State:     entity.SubdomainStateDNSOnly,
			Wildcard:  wildcardMatch(rec, wildcardIPs),
			Tags:      c.tags(),
		}
		host.Confidence = confidenceOf(host, c)
		hosts = append(hosts, host)
	}

	// HTTP 指纹验证只对已解析的 host 做，且有上限，避免把目标打挂。
	alive := 0
	httpCap := r.cfg.MaxHTTPHosts
	resolvedCount := len(hosts) - dead
	if httpCap > resolvedCount {
		httpCap = resolvedCount
	}
	probeCandidates := make([]*entity.SubdomainHost, 0, resolvedCount)
	for _, h := range hosts {
		if h.State == entity.SubdomainStateDNSOnly {
			probeCandidates = append(probeCandidates, h)
		}
	}
	sortHostsForProbe(probeCandidates)
	if len(probeCandidates) > httpCap {
		probeCandidates = probeCandidates[:httpCap]
		notes = append(notes, fmt.Sprintf("HTTP 验证上限 %d，其余仅保留 DNS 证据", httpCap))
	}

	if len(probeCandidates) > 0 {
		var pwg sync.WaitGroup
		sem := make(chan struct{}, 16)
		for _, h := range probeCandidates {
			h := h
			pwg.Add(1)
			go func() {
				defer pwg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				info, cert := r.probeHost(ctx, h.Host, h.DNS)
				if info != nil {
					h.HTTP = info
					if info.Code > 0 {
						h.State = entity.SubdomainStateAlive
					}
				}
				h.Cert = cert
			}()
		}
		pwg.Wait()
	}

	// 证书 SAN 反馈：存活子域的证书里可能还写着其他子域，把它们作为新候选再做一次 DNS 验证。
	sanCandidates := 0
	if r.cfg.CertSAN {
		start := time.Now()
		sanHosts := r.collectCertSAN(hosts)
		sanCandidates = len(sanHosts)
		if sanCandidates > 0 {
			strong := make(map[string]bool, sanCandidates)
			for _, h := range sanHosts {
				strong[h] = true
			}
			sanRecs, _ := r.validateDNS(ctx, sanHosts, auth, strong)
			for _, h := range sanHosts {
				rec, ok := sanRecs[h]
				if !ok {
					continue
				}
				host := &entity.SubdomainHost{
					Host:       h,
					Root:       r.root,
					Sources:    []string{"cert-san"},
					FirstSeen:  started.Unix(),
					DNS:        rec,
					IPs:        appendUnique(rec.A, rec.AAAA...),
					State:      entity.SubdomainStateDNSOnly,
					Wildcard:   wildcardMatch(rec, wildcardIPs),
					Confidence: 85,
					Tags:       []string{"cert-san"},
				}
				hosts = append(hosts, host)
			}
			if progress != nil {
				progress("cert-san", "done", sanCandidates, time.Since(start).Milliseconds(), "")
			}
			if len(hosts) > 0 {
				notes = append(notes, fmt.Sprintf("证书 SAN 补充 %d 个候选", sanCandidates))
			}
		} else if progress != nil {
			progress("cert-san", "done", 0, time.Since(start).Milliseconds(), "")
		}
	}

	// 统计与排序。
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rootIPs := r.rootIPs(ctx)
	r.enrichHosts(ctx, hosts, rootIPs, progress)
	hosts, ignored := r.filterIgnored(hosts)
	if ignored > 0 {
		notes = append(notes, fmt.Sprintf("按忽略名单排除 %d 个 host", ignored))
	}

	wildcardCount := 0
	takeoverCount := 0
	resolvedCount = 0
	alive = 0
	for _, h := range hosts {
		if h.State != entity.SubdomainStateDead {
			resolvedCount++
		}
		if h.State == entity.SubdomainStateAlive {
			alive++
		}
		if h.Wildcard {
			wildcardCount++
		}
		if h.Takeover != nil {
			takeoverCount++
		}
		h.Confidence = finalConfidence(h)
	}

	sortSubdomainHosts(hosts)
	return &RunResult{
		Hosts:       hosts,
		WildcardIPs: wildcardIPs,
		Notes:       notes,
		Candidates:  len(cands) + sanCandidates,
		Resolved:    resolvedCount,
		Alive:       alive,
		Dead:        dead,
		Wildcard:    wildcardCount,
		Ignored:     ignored,
		Takeover:    takeoverCount,
	}, nil
}

// collectCertSAN 从已抓到的证书 SAN 里收集新 host，排除已在结果中的 host。
func (r *Runner) collectCertSAN(hosts []*entity.SubdomainHost) []string {
	seen := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		seen[h.Host] = struct{}{}
	}
	out := make([]string, 0)
	added := make(map[string]struct{})
	for _, h := range hosts {
		if h.Cert == nil || len(h.Cert.DNSNames) == 0 {
			continue
		}
		for _, name := range ExtractHosts(strings.Join(h.Cert.DNSNames, "\n"), r.root) {
			if _, ok := seen[name]; ok {
				continue
			}
			if _, ok := added[name]; ok {
				continue
			}
			added[name] = struct{}{}
			out = append(out, name)
			if len(out) >= 200 {
				return out
			}
		}
	}
	return out
}

func (r *Runner) runOneSource(ctx context.Context, def SourceDef) ([]string, error) {
	// 单个被动源最长 10 秒：crt.sh/Wayback 这类免费接口偶尔会挂很久，
	// 不能让它把整个任务拖到总预算耗尽；慢源失败只影响自己。
	if def.Kind == "passive" {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		ctx = c
	}
	switch def.Key {
	case "dict":
		return r.runDict(ctx), nil
	case "crawl":
		return r.runCrawl(ctx)
	case "records":
		return r.runRecords(ctx)
	case "site-data":
		return r.runSiteData(ctx)
	default:
		if def.Run == nil {
			return nil, fmt.Errorf("数据源未实现")
		}
		return def.Run(ctx, r)
	}
}

func (r *Runner) runDict(ctx context.Context) []string {
	labels := DictLabels(r.cfg.Dict, r.cfg.ExtraLabels)
	if r.cfg.Permute {
		labels = append(labels, PermuteLabels(labels, 800)...)
	}
	hosts := make([]string, 0, len(labels))
	for _, label := range labels {
		select {
		case <-ctx.Done():
			return hosts
		default:
		}
		if h := NormalizeHost(label+"."+r.root, r.root); h != "" {
			hosts = append(hosts, h)
		}
		if len(hosts) >= r.cfg.MaxCandidates {
			break
		}
	}
	return hosts
}

// expandRecursive 对多级子域（如 dev.api.example.com）再挂一层常用标签。
// 只处理少量种子 + 少量标签，避免层级爆炸。
func (r *Runner) expandRecursive(cands map[string]*candidate, max int) int {
	if max <= 0 {
		return 0
	}
	seeds := make([]string, 0)
	for host := range cands {
		sub := strings.TrimSuffix(host, "."+r.root)
		if sub == "" || !strings.Contains(sub, ".") {
			continue
		}
		seeds = append(seeds, host)
	}
	if len(seeds) == 0 {
		return 0
	}
	sort.Strings(seeds)
	if len(seeds) > 12 {
		seeds = seeds[:12]
	}

	labels := DictLabels("small", r.cfg.ExtraLabels)
	if len(labels) > 40 {
		labels = labels[:40]
	}

	added := 0
	for _, seed := range seeds {
		if added >= max {
			break
		}
		for _, label := range labels {
			h := NormalizeHost(label+"."+seed, r.root)
			if h == "" {
				continue
			}
			if _, exists := cands[h]; exists {
				continue
			}
			cands[h] = &candidate{host: h, sources: map[string]bool{"recursive": true}}
			added++
			if added >= max {
				break
			}
		}
	}
	return added
}

type candidate struct {
	host    string
	sources map[string]bool
}

func (c *candidate) sourceList() []string {
	out := make([]string, 0, len(c.sources))
	for k := range c.sources {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c *candidate) tags() []string {
	return c.sourceList()
}

// strong 表示这个候选来自被动/爬虫/记录源，即使当前不解析也值得展示。
func (c *candidate) strong() bool {
	for k := range c.sources {
		if k != "dict" {
			return true
		}
	}
	return false
}

func trimCandidates(all map[string]*candidate, max int) []string {
	type item struct {
		host  string
		score int
	}
	items := make([]item, 0, len(all))
	for h, c := range all {
		score := 0
		for k := range c.sources {
			score += sourceWeight(k)
		}
		items = append(items, item{host: h, score: score})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].host < items[j].host
	})
	if max > 0 && len(items) > max {
		items = items[:max]
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.host)
	}
	return out
}

func sourceWeight(key string) int {
	switch key {
	case "certspotter":
		return 85
	case "crawl":
		return 85
	case "crt":
		return 80
	case "records":
		return 75
	case "hackertarget":
		return 70
	case "wayback":
		return 65
	case "commoncrawl":
		return 65
	case "dict":
		return 55
	default:
		return 50
	}
}

func confidenceOf(h *entity.SubdomainHost, c *candidate) int {
	score := 0
	for k := range c.sources {
		if v := sourceWeight(k); v > score {
			score = v
		}
	}
	if score == 0 {
		score = 50
	}
	if h.Wildcard {
		score -= 25
	} else {
		score += 10
	}
	return clampConfidence(score)
}

func finalConfidence(h *entity.SubdomainHost) int {
	score := h.Confidence
	if h.State == entity.SubdomainStateAlive {
		score += 5
	}
	if h.State == entity.SubdomainStateDead {
		score -= 20
	}
	if h.Cert != nil && h.Cert.Days >= 0 {
		score += 2
	}
	return clampConfidence(score)
}

func clampConfidence(v int) int {
	if v < 5 {
		return 5
	}
	if v > 99 {
		return 99
	}
	return v
}

func sortHostsForProbe(hosts []*entity.SubdomainHost) {
	sort.Slice(hosts, func(i, j int) bool {
		pi := probePriority(hosts[i])
		pj := probePriority(hosts[j])
		if pi != pj {
			return pi > pj
		}
		// 越短的 host 越可能是主业务，优先验证。
		if len(hosts[i].Host) != len(hosts[j].Host) {
			return len(hosts[i].Host) < len(hosts[j].Host)
		}
		return hosts[i].Host < hosts[j].Host
	})
}

func probePriority(h *entity.SubdomainHost) int {
	p := 0
	for _, s := range h.Sources {
		p += sourceWeight(s)
	}
	return p
}

func sortSubdomainHosts(hosts []*entity.SubdomainHost) {
	sort.Slice(hosts, func(i, j int) bool {
		si := stateRank(hosts[i].State)
		sj := stateRank(hosts[j].State)
		if si != sj {
			return si < sj
		}
		if hosts[i].Confidence != hosts[j].Confidence {
			return hosts[i].Confidence > hosts[j].Confidence
		}
		return hosts[i].Host < hosts[j].Host
	})
}

func stateRank(state string) int {
	switch state {
	case entity.SubdomainStateAlive:
		return 0
	case entity.SubdomainStateDNSOnly:
		return 1
	default:
		return 2
	}
}
