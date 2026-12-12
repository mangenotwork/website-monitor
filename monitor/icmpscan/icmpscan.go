// Package icmpscan ICMP 扫描引擎：对单个地址、CIDR、IP 区间或列表做 ICMP Echo 探测。
// 与端口扫描一样，master 本机与探针共用同一份实现。
//
// 注意：ICMP Echo 使用原始套接字（net.Dial("ip4:icmp")），需要 root 或
// CAP_NET_RAW；Windows 需要管理员权限。没有权限时会返回明确错误而不是静默失败。
package icmpscan

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 参数默认值与上限。
const (
	DefaultTimeoutMs   = 1000
	MinTimeoutMs       = 200
	MaxTimeoutMs       = 5000
	DefaultCount       = 3 // 每个目标发几次 Echo
	MaxCount           = 10
	DefaultConcurrency = 32
	MaxConcurrency     = 256
	MaxHosts           = 4096 // 单次扫描的地址上限（安全阀，不是性能建议）
	WarnHosts          = 256  // 超过这个数量给出耗时提示
)

// Config 一次 ICMP 扫描的配置。master 本机与探针共用。
type Config struct {
	Target      string `json:"target"` // 192.168.1.0/24、10.0.0.1-10.0.0.20、单个域名，逗号/换行分隔
	TimeoutMs   int64  `json:"timeoutMs"`
	Count       int    `json:"count"`       // 每个目标发送次数
	Concurrency int    `json:"concurrency"` // 同时探测的目标数
}

// HostResult 单个目标的探测结果。Node 只在多探针汇总时填充。
type HostResult struct {
	Host    string  `json:"host"` // 输入里的原始写法（域名或 IP 条目）
	IP      string  `json:"ip"`
	Alive   bool    `json:"alive"`
	Sent    int     `json:"sent"`
	Recv    int     `json:"recv"`
	LossPct int     `json:"lossPct"`
	MinMs   float64 `json:"minMs"`
	AvgMs   float64 `json:"avgMs"`
	MaxMs   float64 `json:"maxMs"`
	TTL     int     `json:"ttl"`
	// Error 只在「无法探测」（没权限、网络不可达）时填；单纯超时属于「不可达」，
	// 不算错误——否则一个正常的内网段会被报成几百条错误。
	Error string `json:"error,omitempty"`
	Node  string `json:"node,omitempty"`
}

// Result 一次 ICMP 扫描的完整结果。
type Result struct {
	Target     string        `json:"target"`
	Hosts      []*HostResult `json:"hosts"`
	Total      int           `json:"total"`
	Alive      int           `json:"alive"`
	Dead       int           `json:"dead"`
	ErrorCount int           `json:"errorCount"`
	Probes     int           `json:"probes"`
	StartedAt  int64         `json:"startedAt"` // 毫秒
	DurationMs int64         `json:"durationMs"`
	Error      string        `json:"error,omitempty"`
	Note       string        `json:"note,omitempty"`
	Warning    string        `json:"warning,omitempty"`
}

// target 一个待探测地址。
type target struct {
	Host string // 原始输入条目
	IP   net.IP
}

// ParseTargets 解析目标列表：支持 CIDR、IP 区间、单个 IP/域名，逗号/分号/空格/换行分隔。
// 返回解析出的地址；amount 超过 MaxHosts 时报错（避免一次扫描把探针拖住）。
func ParseTargets(spec string) ([]target, error) {
	tokens := strings.FieldsFunc(spec, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
	if len(tokens) == 0 {
		return nil, errors.New("目标不能为空")
	}

	out := make([]target, 0, len(tokens))
	seenIP := map[string]bool{}

	appendIP := func(host string, ip net.IP) {
		key := ip.String()
		if seenIP[key] {
			return
		}
		seenIP[key] = true
		out = append(out, target{Host: host, IP: ip})
	}

	for _, raw := range tokens {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}

		switch {
		case strings.Contains(raw, "/"):
			_, ipnet, err := net.ParseCIDR(raw)
			if err != nil {
				return nil, fmt.Errorf("CIDR 非法: %s", raw)
			}
			for ip := ipnet.IP.Mask(ipnet.Mask); ipnet.Contains(ip); incIP(ip) {
				appendIP(raw, append(net.IP(nil), ip...))
				if len(out) > MaxHosts {
					return nil, fmt.Errorf("地址数量超过上限 %d，请缩小范围", MaxHosts)
				}
			}

		case strings.Contains(raw, "-") && isIPRange(raw):
			start, end, err := parseIPRange(raw)
			if err != nil {
				return nil, err
			}
			for ip := append(net.IP(nil), start...); !ip.Equal(end); incIP(ip) {
				appendIP(raw, append(net.IP(nil), ip...))
				if len(out) > MaxHosts {
					return nil, fmt.Errorf("地址数量超过上限 %d，请缩小范围", MaxHosts)
				}
			}
			appendIP(raw, append(net.IP(nil), end...))

		default:
			// 单个 IP 或域名
			if ip := net.ParseIP(raw); ip != nil {
				appendIP(raw, ip)
				continue
			}
			if len(raw) > 255 {
				return nil, fmt.Errorf("目标过长: %s", raw)
			}
			ips, err := net.LookupHost(raw)
			if err != nil || len(ips) == 0 {
				// 解析失败的条目也保留，扫描时记为 error，避免整批失败
				out = append(out, target{Host: raw, IP: nil})
				continue
			}
			for _, s := range ips {
				if ip := net.ParseIP(s); ip != nil {
					appendIP(raw, ip)
				}
			}
		}

		if len(out) > MaxHosts {
			return nil, fmt.Errorf("地址数量超过上限 %d，请缩小范围", MaxHosts)
		}
	}

	if len(out) == 0 {
		return nil, errors.New("没有可扫描的地址")
	}
	return out, nil
}

// isIPRange 判断 "-" 是否是 IP 区间（而不是域名里的连字符）。
func isIPRange(raw string) bool {
	parts := strings.SplitN(raw, "-", 2)
	if len(parts) != 2 {
		return false
	}
	return net.ParseIP(strings.TrimSpace(parts[0])) != nil &&
		net.ParseIP(strings.TrimSpace(parts[1])) != nil
}

func parseIPRange(raw string) (net.IP, net.IP, error) {
	parts := strings.SplitN(raw, "-", 2)
	start := net.ParseIP(strings.TrimSpace(parts[0]))
	end := net.ParseIP(strings.TrimSpace(parts[1]))
	if start == nil || end == nil {
		return nil, nil, fmt.Errorf("IP 区间非法: %s", raw)
	}
	if start.To4() == nil || end.To4() == nil {
		return nil, nil, fmt.Errorf("IP 区间只支持 IPv4: %s", raw)
	}
	start, end = start.To4(), end.To4()
	if start.Equal(end) || ipLess(end, start) {
		return nil, nil, fmt.Errorf("IP 区间起点应小于终点: %s", raw)
	}
	return start, end, nil
}

func ipLess(a, b net.IP) bool { return !a.Equal(b) && bytesLess(a, b) }

func bytesLess(a, b net.IP) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// incIP 原地自增一个 IPv4 地址。
func incIP(ip net.IP) {
	for i := len(ip) - 1; i >= 0; i-- {
		ip[i]++
		if ip[i] != 0 {
			break
		}
	}
}

// EstimateWorstMs 估算最坏耗时（毫秒），用于任务 TTL 与界面提示。
func EstimateWorstMs(cfg *Config) int64 {
	if cfg == nil {
		return 0
	}
	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	count := cfg.Count
	if count <= 0 {
		count = DefaultCount
	}
	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	hosts := int64(clsHostCount(cfg.Target))
	if hosts <= 0 {
		hosts = 1
	}
	// 每个目标最多 count*timeout，总批次 = hosts/concurrency
	return hosts / int64(concurrency) * int64(count) * timeout
}

// clsHostCount 粗略估算目标数量（只用于耗时提示，允许不精确）。
func clsHostCount(spec string) int {
	tokens := strings.FieldsFunc(spec, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
	total := 0
	for _, raw := range tokens {
		if strings.Contains(raw, "/") {
			if _, ipnet, err := net.ParseCIDR(raw); err == nil {
				ones, bits := ipnet.Mask.Size()
				if bits == 32 && ones >= 0 {
					n := 1 << uint(bits-ones)
					if n > MaxHosts {
						n = MaxHosts
					}
					total += n
					continue
				}
			}
		}
		total++
	}
	if total < 1 {
		total = 1
	}
	return total
}

// scanWarning 大范围扫描给出耗时提示（不拒绝）。
func scanWarning(cfg *Config) string {
	hosts := clsHostCount(cfg.Target)
	if hosts <= WarnHosts {
		return ""
	}
	return fmt.Sprintf("目标约 %d 个地址，预计最坏耗时约 %d 秒；可提高并发或缩短单次超时",
		hosts, EstimateWorstMs(cfg)/1000)
}

// pingFn 探测单个地址：一次建连发 count 次 Echo，返回各次 RTT（毫秒）与 TTL。
// 抽成变量便于测试注入（CI 环境通常没有原始套接字权限）。
var pingFn = icmpPingHost

// SetPingForTest 注入替代的探测实现，返回恢复函数。
// 只用于测试：CI 环境通常没有原始套接字权限，无法发真实 ICMP。
func SetPingForTest(fn func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error)) func() {
	old := pingFn
	pingFn = fn
	return func() { pingFn = old }
}

// Scan 执行一次 ICMP 扫描。
func Scan(cfg *Config) *Result {
	res := &Result{StartedAt: time.Now().UnixMilli()}
	if cfg == nil {
		res.Error = "扫描配置为空"
		return res
	}
	res.Target = cfg.Target

	targets, err := ParseTargets(cfg.Target)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}

	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	count := cfg.Count
	if count <= 0 {
		count = DefaultCount
	}
	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	if concurrency > MaxConcurrency {
		concurrency = MaxConcurrency
	}

	res.Warning = scanWarning(cfg)
	res.Note = "ICMP Echo 需要 root 或 CAP_NET_RAW（Windows 需管理员权限）"

	hosts := make([]*HostResult, len(targets))
	totalProbes := int64(0)

	var wg sync.WaitGroup
	slots := make(chan struct{}, concurrency)
	for i, t := range targets {
		wg.Add(1)
		slots <- struct{}{}
		go func(idx int, tg target) {
			defer wg.Done()
			defer func() { <-slots }()
			hosts[idx] = scanHost(tg, timeout, count, &totalProbes)
		}(i, t)
	}
	wg.Wait()

	sort.SliceStable(hosts, func(i, j int) bool {
		a, b := net.ParseIP(hosts[i].IP), net.ParseIP(hosts[j].IP)
		if a == nil || b == nil {
			return hosts[i].IP < hosts[j].IP
		}
		return bytesLess(a, b)
	})

	res.Hosts = hosts
	res.Total = len(hosts)
	res.Probes = int(atomic.LoadInt64(&totalProbes))
	for _, h := range hosts {
		switch {
		case h.Error != "":
			res.ErrorCount++
		case h.Alive:
			res.Alive++
		default:
			res.Dead++
		}
	}
	res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()

	// 整批都没探测成功、且都是同一类「无法探测」的原因（典型是没权限），
	// 把原因提到整体错误上——否则界面上只会看到「0 个存活」，看不出是权限问题。
	if res.Alive == 0 && res.ErrorCount > 0 {
		if reason := commonError(hosts); reason != "" {
			res.Error = "全部目标无法探测：" + reason
		}
	}
	return res
}

// commonError 找出所有失败目标共有的错误原因；各不相同返回空。
func commonError(hosts []*HostResult) string {
	reason := ""
	for _, h := range hosts {
		if h.Error == "" {
			continue
		}
		if reason == "" {
			reason = h.Error
			continue
		}
		if h.Error != reason {
			return ""
		}
	}
	return reason
}

// scanHost 对一个目标发 count 次 Echo，统计丢包与 RTT。
func scanHost(tg target, timeout int64, count int, totalProbes *int64) *HostResult {
	h := &HostResult{Host: tg.Host, Sent: count}

	if tg.IP == nil {
		h.Error = "域名解析失败"
		atomic.AddInt64(totalProbes, int64(count))
		return h
	}
	h.IP = tg.IP.String()

	rtts, ttl, lastErr := pingFn(tg.IP, time.Duration(timeout)*time.Millisecond, count)
	atomic.AddInt64(totalProbes, int64(count))

	h.Recv = len(rtts)
	h.Alive = h.Recv > 0
	h.TTL = ttl
	if h.Sent > 0 {
		h.LossPct = (h.Sent - h.Recv) * 100 / h.Sent
	}
	if h.Recv > 0 {
		minMs, maxMs, sum := rtts[0], rtts[0], 0.0
		for _, v := range rtts {
			if v < minMs {
				minMs = v
			}
			if v > maxMs {
				maxMs = v
			}
			sum += v
		}
		h.MinMs, h.MaxMs = minMs, maxMs
		h.AvgMs = float64(int64(sum/float64(len(rtts))*100+0.5)) / 100
	}

	// 只有「无法探测」才算错误；单纯超时属于「不可达」，
	// 否则扫一个正常内网段会报出几百条错误，把真正的不可达淹没掉。
	if !h.Alive && lastErr != nil && !isTimeoutErr(lastErr) {
		h.Error = errText(lastErr)
	}
	return h
}

// isTimeoutErr 判断是否只是「没等到回包」。
func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out") {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// errText 把底层错误压成可读文案。
func errText(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "permission denied") || strings.Contains(msg, "operation not permitted"):
		return "缺少原始套接字权限（需要 root 或 CAP_NET_RAW）"
	case strings.Contains(msg, "no such host"):
		return "域名解析失败"
	case strings.Contains(msg, "network is unreachable") || strings.Contains(msg, "no route to host"):
		return "网络不可达（执行节点没有到该网段的路由）"
	case strings.Contains(msg, "refused"):
		return "目标拒绝（可能被防火墙拦截 ICMP）"
	}
	return msg
}

// ServiceName 供前端展示的端口/协议名（复用端口扫描的映射，仅 ICMP 固定名）。
func ServiceName() string { return "ICMP Echo" }

// FormatTargets 把解析出的地址列表格式化成一行提示。
func FormatTargets(spec string) string {
	targets, err := ParseTargets(spec)
	if err != nil {
		return ""
	}
	return strconv.Itoa(len(targets))
}
