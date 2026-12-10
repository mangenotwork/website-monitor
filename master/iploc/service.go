package iploc

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"website-monitor/master/dnsx"

	"github.com/mangenotwork/common/log"
)

// Service 统一的 IP 属地解析服务。
// 配置可以在运行时切换：保存设置后立即生效，不需要重启 master。
type Service struct {
	cfg  atomic.Value // *Config
	cur  *Config
	curM sync.RWMutex

	cacheMu sync.Mutex
	cache   map[string]*Result
	order   []string
	maxSize int
}

const defaultCacheSize = 4096

var defaultService = newService()

func newService() *Service {
	s := &Service{
		cache:   make(map[string]*Result),
		maxSize: defaultCacheSize,
	}
	s.cfg.Store(DefaultConfig())
	return s
}

// Default 返回进程内单例。
func Default() *Service {
	return defaultService
}

// Configure 应用新配置（会清空缓存，避免旧来源的结果混淆）。
func (s *Service) Configure(cfg *Config) error {
	valid, err := Validate(cfg)
	if err != nil {
		return err
	}
	s.curM.Lock()
	s.cur = valid
	s.curM.Unlock()
	s.cfg.Store(valid)
	s.clearCache()
	log.InfoF("IP 属地来源已切换为: %s", ProviderLabel(valid.Provider))
	return nil
}

// Config 返回当前配置副本（含明文密钥，仅内部使用）。
func (s *Service) Config() *Config {
	s.curM.RLock()
	defer s.curM.RUnlock()
	if s.cur == nil {
		return DefaultConfig()
	}
	cp := *s.cur
	cp.Headers = copyMap(s.cur.Headers)
	cp.Query = copyMap(s.cur.Query)
	return &cp
}

// PublicConfig 返回可下发到页面的配置（密钥掩码）。
func (s *Service) PublicConfig() *Config {
	return s.Config().ToPublic()
}

// Resolve 解析一个 IP。结果会缓存（同一 IP 多次查询只走一次数据源）。
func (s *Service) Resolve(rawIP string) *Result {
	ip := normalizeIP(rawIP)
	if ip == "" {
		return &Result{Provider: s.Config().Provider, Source: s.Config().Provider, Level: "unknown", Message: "IP 为空"}
	}

	// 域名输入先解析成 IP，保持与旧工具一致的体验
	if net.ParseIP(ip) == nil {
		resolved := resolveHost(ip)
		if resolved == "" {
			return &Result{IP: ip, Provider: s.Config().Provider, Source: s.Config().Provider,
				Level: "unknown", Message: "无法解析该域名（系统 DNS 与公共 DNS 均失败），请检查域名拼写或网络"}
		}
		ip = resolved
	}

	if cached := s.cacheGet(ip); cached != nil {
		cp := *cached
		cp.CacheHit = true
		return &cp
	}

	cfg := s.Config()
	start := time.Now()
	var res *Result
	if cfg.Provider == ProviderOffline {
		res = resolveOffline(ip)
	} else {
		res = resolveHTTP(cfg, ip)
		// HTTP 失败时回退离线库，保证页面仍然有结果，并明确标注原因
		if res.Address == "" {
			fallback := resolveOffline(ip)
			if fallback.Address != "" {
				fallback.Source = "offline-fallback"
				fallback.Provider = cfg.Provider
				fallback.Message = fmt.Sprintf("%s 接口失败，已回退内置离线库: %s",
					ProviderLabel(cfg.Provider), res.Message)
				fbMs := time.Since(start).Milliseconds()
				fallback.Ms = fbMs
				res = fallback
			}
		}
	}
	if res.Ms == 0 {
		res.Ms = time.Since(start).Milliseconds()
	}
	res.Provider = cfg.Provider
	s.cachePut(ip, res)
	return res
}

// resolveHost 把域名解析成 IP：先用系统解析器，失败再回退到公共 DNS。
//
// 为什么要有回退：工具页允许直接粘 URL/域名，而某些机器（或被代理劫持的 DNS）
// 用系统解析器查不到目标域名，但公共 DNS 是通的；只靠 net.DefaultResolver 会误报
// “无法解析该域名”。回退用的服务器与在线工具「DNS 查询」完全一致（含 app.yaml 覆盖）。
// 入参可能是整条 URL（https://a.com/x），这里统一归一化。
func resolveHost(host string) string {
	host = NormalizeTarget(host)
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}

	if v := lookupBySystemDNS(host); v != "" {
		return v
	}
	return lookupByPublicDNS(host)
}

// lookupBySystemDNS 用系统解析器查域名，返回第一个 IPv4（没有则返回第一个地址）。
func lookupBySystemDNS(host string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		log.DebugF("系统 DNS 解析 %s 失败: %v", host, err)
		return ""
	}
	for _, addr := range addrs {
		if addr.IP == nil {
			continue
		}
		if v4 := addr.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	if len(addrs) > 0 && addrs[0].IP != nil {
		return addrs[0].IP.String()
	}
	return ""
}

// dnsServersFn 便于测试注入；默认读取与 DNS 工具一致的服务器列表。
var dnsServersFn = func() []dnsx.Server {
	servers, _ := dnsx.LoadServers()
	return servers
}

// lookupByPublicDNS 并发查询公共 DNS，返回第一个 A（其次 AAAA）记录。
func lookupByPublicDNS(host string) string {
	servers := dnsServersFn()
	if len(servers) == 0 {
		return ""
	}
	if len(servers) > 6 {
		servers = servers[:6] // 只取前几台，控制最坏耗时
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	client := dnsx.NewClient(1500 * time.Millisecond)
	type answer struct {
		v4 string
		v6 string
	}

	var (
		wg      sync.WaitGroup
		best    answer
		results = make(chan answer, len(servers))
	)
	for _, srv := range servers {
		wg.Add(1)
		go func(s dnsx.Server) {
			defer wg.Done()
			res, err := client.Query(ctx, s.IP, host, dnsx.TypeA)
			v4 := ""
			if err == nil && len(res.A) > 0 {
				v4 = res.A[0]
			}
			v6 := ""
			if v4 == "" {
				res6, err6 := client.Query(ctx, s.IP, host, dnsx.TypeAAAA)
				if err6 == nil && len(res6.AAAA) > 0 {
					v6 = res6.AAAA[0]
				}
			}
			results <- answer{v4: v4, v6: v6}
		}(srv)
	}
	go func() { wg.Wait(); close(results) }()

	// 拿到第一个 A 记录就立即结束，不再等其他服务器（配合 cancel 让在途查询尽快退出）
	for a := range results {
		if a.v4 != "" {
			best.v4 = a.v4
			cancel()
			break
		}
		if a.v6 != "" && best.v6 == "" {
			best.v6 = a.v6
		}
	}
	if best.v4 != "" {
		return best.v4
	}
	if best.v6 != "" {
		log.DebugF("域名 %s 只解析到 IPv6 地址 %s", host, best.v6)
	}
	return best.v6
}

// Test 用指定配置测试解析一个 IP（不落缓存、不改当前配置）。
func (s *Service) Test(cfg *Config, rawIP string) (*Result, string) {
	valid, err := Validate(cfg)
	if err != nil {
		return nil, err.Error()
	}
	ip := normalizeIP(rawIP)
	if ip == "" {
		return nil, "请输入要测试的 IP"
	}
	// 支持在「IP 属地设置 → 联调测试」里直接填域名/URL
	if net.ParseIP(ip) == nil {
		resolved := resolveHost(ip)
		if resolved == "" {
			return nil, "无法解析该域名（系统 DNS 与公共 DNS 均失败）：" + ip
		}
		ip = resolved
	}

	start := time.Now()
	var res *Result
	var raw string
	if valid.Provider == ProviderOffline {
		res = resolveOffline(ip)
	} else {
		body, _, fetchErr := fetchHTTP(valid, ip)
		if fetchErr != nil {
			return nil, fetchErr.Error()
		}
		raw = truncate(string(body), 1200)
		res = resolveHTTP(valid, ip)
	}
	res.Ms = time.Since(start).Milliseconds()
	return res, raw
}

// --- 缓存 ---

func (s *Service) cacheGet(ip string) *Result {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	return s.cache[ip]
}

func (s *Service) cachePut(ip string, res *Result) {
	if res == nil || res.Address == "" {
		return
	}
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if _, ok := s.cache[ip]; !ok {
		s.order = append(s.order, ip)
	}
	s.cache[ip] = res
	if len(s.order) > s.maxSize {
		// 简单 FIFO 淘汰：IP 属地数据变化不频繁，不需要严格 LRU
		drop := s.order[0]
		s.order = s.order[1:]
		delete(s.cache, drop)
	}
}

func (s *Service) clearCache() {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	s.cache = make(map[string]*Result)
	s.order = nil
}

// ClearCache 清空内存缓存（切换来源或手动清缓存时调用）。
func (s *Service) ClearCache() {
	s.clearCache()
}

func copyMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Status 返回当前来源与内置库信息的展示文本。
func (s *Service) Status() string {
	cfg := s.Config()
	if cfg.Provider == ProviderOffline {
		version, _ := OfflineVersion()
		return "内置离线库（数据 " + version + "）"
	}
	host := cfg.URLTemplate
	if i := strings.Index(host, "?"); i >= 0 {
		host = host[:i]
	}
	return ProviderLabel(cfg.Provider) + "（" + host + "）"
}
