package dao

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
)

const (
	// dnsQueryTimeout 单个 DNS 服务器/单次查询的超时。
	// 公共 DNS 正常在 100ms 内返回；1.5s 既覆盖跨境节点，也避免个别服务器拖慢整页。
	dnsQueryTimeout = 1500 * time.Millisecond
	// dnsAllBudget 一次「多服务器查询」的总预算，超过就返回已完成的部分。
	// 前端 Ajax 超时是 40s，这里留足余量，保证永远不会有请求卡在页面上。
	dnsAllBudget = 8 * time.Second
)

// NsLookUpLocal 使用本机 DNS 解析域名。
//
// 本机解析直接走系统解析器，而不是自建客户端查 127.0.0.1:53：
// 大部分机器上并没有本地 DNS 监听，查 127.0.0.1 只会白等一个超时。
func NsLookUpLocal(host string) *entity.DNSInfo {
	host = NormalizeDomain(host)
	info := &entity.DNSInfo{DnsServerIP: "Local", DnsServerName: "本机 DNS", Status: dnsx.StatusOK}
	if host == "" {
		info.Status = dnsx.StatusError
		info.Message = "域名为空"
		return info
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), dnsQueryTimeout)
	defer cancel()

	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	info.Ms = msSince(start)
	if err != nil {
		log.Debug("本机 DNS 解析失败: ", err)
		info.Status = dnsx.StatusError
		info.Message = err.Error()
	} else {
		for _, addr := range addrs {
			if addr.IP == nil {
				continue
			}
			if v4 := addr.IP.To4(); v4 != nil {
				info.IPs = appendUniqueStrings(info.IPs, v4.String())
				continue
			}
			info.AAAA = appendUniqueStrings(info.AAAA, addr.IP.String())
		}
		info.IPs = dedupeSorted(info.IPs)
		info.AAAA = dedupeSorted(info.AAAA)
		if len(info.IPs) == 0 && len(info.AAAA) == 0 {
			info.Status = dnsx.StatusError
			info.Message = "没有解析到地址"
		}
	}

	fillCNAME(host, info)
	return info
}

// fillCNAME 补 CNAME（系统解析器通常能直接给出 CDN 别名）。
func fillCNAME(host string, info *entity.DNSInfo) {
	if len(info.CnameChain) > 0 {
		info.LookupCNAME = info.CnameChain[len(info.CnameChain)-1]
		info.IsCDN = isCDNCName(host, info.LookupCNAME)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), dnsQueryTimeout)
	defer cancel()
	cname, err := net.DefaultResolver.LookupCNAME(ctx, host)
	if err != nil {
		return
	}
	cname = strings.TrimSuffix(cname, ".")
	if cname == "" || strings.EqualFold(cname, host) {
		return
	}
	info.CnameChain = []string{cname}
	info.LookupCNAME = cname
	info.IsCDN = isCDNCName(host, cname)
}

// isCDNCName CNAME 指向的域名不是自身时视为疑似 CDN。
func isCDNCName(host, cname string) bool {
	cname = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(cname)), ".")
	if cname == "" {
		return false
	}
	return !strings.HasPrefix(cname, strings.ToLower(host))
}

// NsLookUpFromDNSServer 使用指定 DNS 服务器解析域名。
func NsLookUpFromDNSServer(host, dnsServer string) *entity.DNSInfo {
	host = NormalizeDomain(host)
	return NsLookUp(host, dnsServer, dnsServer)
}

// NsLookUp 查询指定 DNS 服务器上的 A/AAAA/CNAME。
func NsLookUp(host, dnsServer, name string) *entity.DNSInfo {
	info := &entity.DNSInfo{
		DnsServerIP:   dnsServer,
		DnsServerName: name,
		Status:        dnsx.StatusOK,
	}
	host = NormalizeDomain(host)
	if host == "" {
		info.Status = dnsx.StatusError
		info.Message = "域名为空"
		return info
	}

	ctx, cancel := context.WithTimeout(context.Background(), dnsQueryTimeout)
	defer cancel()

	start := time.Now()
	res := dnsx.NewClient(dnsQueryTimeout).Resolve(ctx, dnsServer, name, host)
	toDNSInfo(res, host, info, msSince(start))
	return info
}

// toDNSInfo 把 dnsx 结果映射到页面使用的实体。
func toDNSInfo(res *dnsx.Result, host string, info *entity.DNSInfo, fallbackMs float64) {
	if info == nil {
		return
	}
	if res == nil {
		info.Status = dnsx.StatusError
		info.Message = "没有返回结果"
		info.Ms = fallbackMs
		return
	}

	info.Status = res.Status
	info.Message = res.Message
	info.IPs = res.A
	info.AAAA = res.AAAA
	info.CnameChain = res.CNAME
	if res.Ms > 0 {
		info.Ms = float64(res.Ms)
	} else {
		info.Ms = fallbackMs
	}

	if len(info.CnameChain) > 0 {
		info.LookupCNAME = info.CnameChain[len(info.CnameChain)-1]
		info.IsCDN = isCDNCName(host, info.LookupCNAME)
	}
	if info.Status != dnsx.StatusOK && info.Message == "" {
		info.Message = "查询失败"
	}
}

// NsLookUpAll 并发查询配置的公共 DNS，返回每个服务器的结果与去重后的全部 IP。
// 总耗时受 dnsAllBudget 约束，永远不会阻塞页面。
func NsLookUpAll(host string) ([]*entity.DNSInfo, []string) {
	host = NormalizeDomain(host)
	servers, warnings := dnsx.LoadServers()
	for _, w := range warnings {
		log.Warn(w)
	}

	ctx, cancel := context.WithTimeout(context.Background(), dnsAllBudget)
	defer cancel()

	all := make([]*entity.DNSInfo, 0, len(servers)+1)
	allIP := make([]string, 0)

	// 本机解析放在最前面，作为「本地视角」的参照
	local := NsLookUpLocal(host)
	all = append(all, local)
	allIP = append(allIP, local.IPs...)

	if host == "" {
		for _, s := range servers {
			all = append(all, &entity.DNSInfo{
				DnsServerIP: s.IP, DnsServerName: s.Provider,
				Status: dnsx.StatusError, Message: "域名为空",
			})
		}
		return all, dedupeSorted(allIP)
	}

	results := make(chan *entity.DNSInfo, len(servers))
	for _, s := range servers {
		go func(s dnsx.Server) {
			info := &entity.DNSInfo{DnsServerIP: s.IP, DnsServerName: s.Provider, Status: dnsx.StatusOK}
			if host == "" {
				info.Status = dnsx.StatusError
				info.Message = "域名为空"
				results <- info
				return
			}
			start := time.Now()
			res := dnsx.NewClient(dnsQueryTimeout).Resolve(ctx, s.IP, s.Provider, host)
			toDNSInfo(res, host, info, msSince(start))
			results <- info
		}(s)
	}

	collected := 0
	deadline := time.After(dnsAllBudget)
	for collected < len(servers) {
		select {
		case info := <-results:
			collected++
			all = append(all, info)
			allIP = append(allIP, info.IPs...)
		case <-deadline:
			// 预算耗尽：把还没返回的服务器标记成超时，返回已完成的部分
			for rest := collected; rest < len(servers); rest++ {
				all = append(all, &entity.DNSInfo{
					DnsServerIP:   servers[rest].IP,
					DnsServerName: servers[rest].Provider,
					Status:        dnsx.StatusTimeout,
					Message:       "整体查询超时",
				})
			}
			collected = len(servers)
		}
	}

	sortDNSResults(all)
	return all, dedupeSorted(allIP)
}

// sortDNSResults 本地结果置顶，其余按状态（成功优先）再按耗时排序。
func sortDNSResults(list []*entity.DNSInfo) {
	if len(list) < 2 {
		return
	}
	localIdx := -1
	for i, item := range list {
		if item.DnsServerIP == "Local" {
			localIdx = i
			break
		}
	}

	rest := make([]*entity.DNSInfo, 0, len(list))
	first := (*entity.DNSInfo)(nil)
	for i, item := range list {
		if i == localIdx {
			first = item
			continue
		}
		rest = append(rest, item)
	}

	sort.SliceStable(rest, func(i, j int) bool {
		si, sj := statusRank(rest[i].Status), statusRank(rest[j].Status)
		if si != sj {
			return si < sj
		}
		if rest[i].Ms != rest[j].Ms {
			return rest[i].Ms < rest[j].Ms
		}
		return rest[i].DnsServerIP < rest[j].DnsServerIP
	})

	if first == nil {
		copy(list, rest)
		return
	}
	list[0] = first
	copy(list[1:], rest)
}

// statusRank 成功排前面。
func statusRank(status string) int {
	switch status {
	case dnsx.StatusOK:
		return 0
	case dnsx.StatusTimeout:
		return 1
	default:
		return 2
	}
}

func dedupeSorted(list []string) []string {
	out := appendUniqueStrings(nil, list...)
	sort.Strings(out)
	return out
}

func appendUniqueStrings(dst []string, values ...string) []string {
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

// DNSHealthCheck 逐个检测配置的 DNS 服务器是否可用，供工具页「检查服务器」使用。
func DNSHealthCheck() []*entity.DNSInfo {
	servers, _ := dnsx.LoadServers()
	ctx, cancel := context.WithTimeout(context.Background(), dnsAllBudget)
	defer cancel()

	const probeHost = "www.baidu.com"
	out := make([]*entity.DNSInfo, 0, len(servers))
	ch := make(chan *entity.DNSInfo, len(servers))
	for _, s := range servers {
		go func(s dnsx.Server) {
			info := &entity.DNSInfo{DnsServerIP: s.IP, DnsServerName: s.Provider, Status: dnsx.StatusOK}
			start := time.Now()
			res := dnsx.NewClient(dnsQueryTimeout).Resolve(ctx, s.IP, s.Provider, probeHost)
			toDNSInfo(res, probeHost, info, msSince(start))
			ch <- info
		}(s)
	}
	for i := 0; i < len(servers); i++ {
		out = append(out, <-ch)
	}
	sortDNSResults(out)
	return out
}

// msSince 返回从 start 到现在的毫秒数（保留 3 位小数）。
func msSince(start time.Time) float64 {
	return float64(time.Since(start).Microseconds()) / 1000
}

// nsToMs 把纳秒差换算成毫秒（浮点），保留给历史调用方与测试使用。
func nsToMs(ns int64) float64 {
	return float64(ns) / float64(time.Millisecond)
}
