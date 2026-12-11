// Package portscan 实现 TCP/UDP 端口扫描。
// master 本机执行与 monitor 远程执行共用同一份代码，保证两端判定口径一致。
// TCP 使用 connect 探测（不构造原始包）；UDP 使用一次性探测报文，
// 只能区分“有响应 / 明确拒绝 / 无响应（open|filtered）”，结果需结合服务特性判断。
package portscan

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ProtocolTCP = "tcp"
	ProtocolUDP = "udp"
	ProtocolSYN = "syn" // TCP SYN 半开扫描（仅 Linux + root/CAP_NET_RAW）

	MaxPorts           = 200
	MinTimeoutMs       = 200
	MaxTimeoutMs       = 5000
	DefaultTimeoutMs   = 1000
	DefaultConcurrency = 20
	MaxConcurrency     = 100
)

// 端口状态。
const (
	StateOpen         = "open"
	StateClosed       = "closed"
	StateFiltered     = "filtered"
	StateOpenFiltered = "open|filtered"
	StateError        = "error"
)

// Config 一次端口扫描的配置。同时用于 master 本机执行与下发给探针。
type Config struct {
	Host        string `json:"host"`
	Protocol    string `json:"protocol"` // tcp / udp
	Ports       []int  `json:"ports"`
	TimeoutMs   int64  `json:"timeoutMs"` // 单端口超时
	Concurrency int    `json:"concurrency"`
}

// PortResult 单个端口的结果。
type PortResult struct {
	Port    int    `json:"port"`
	Service string `json:"service"`
	State   string `json:"state"`
	Ms      int64  `json:"ms"`
	Error   string `json:"error,omitempty"`
}

// Result 一次扫描的完整结果。
type Result struct {
	Host       string        `json:"host"`
	Protocol   string        `json:"protocol"`
	ResolvedIP string        `json:"resolvedIp"`
	Ports      []*PortResult `json:"ports"`
	Open       int           `json:"open"`
	Closed     int           `json:"closed"`
	Filtered   int           `json:"filtered"` // 含 open|filtered
	ErrorCount int           `json:"errorCount"`
	Probes     int           `json:"probes"`
	StartedAt  int64         `json:"startedAt"` // 毫秒
	DurationMs int64         `json:"durationMs"`
	Error      string        `json:"error,omitempty"`
	Note       string        `json:"note,omitempty"`
}

// ParsePorts 解析 "80,443,8000-8100" 这类端口列表，支持中英文逗号/分号/空格。
func ParsePorts(spec string) ([]int, error) {
	tokens := strings.FieldsFunc(spec, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
	if len(tokens) == 0 {
		return nil, errors.New("端口不能为空")
	}

	set := make(map[int]struct{}, len(tokens))
	for _, raw := range tokens {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "-") {
			parts := strings.SplitN(raw, "-", 2)
			start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
				return nil, fmt.Errorf("端口范围非法: %s", raw)
			}
			if end-start+1 > MaxPorts {
				return nil, fmt.Errorf("端口范围过大: %s（单次最多 %d 个端口）", raw, MaxPorts)
			}
			for p := start; p <= end; p++ {
				set[p] = struct{}{}
			}
			continue
		}
		p, err := strconv.Atoi(raw)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("端口非法: %s", raw)
		}
		set[p] = struct{}{}
	}

	if len(set) == 0 {
		return nil, errors.New("端口不能为空")
	}
	if len(set) > MaxPorts {
		return nil, fmt.Errorf("端口过多：%d 个（单次最多 %d 个）", len(set), MaxPorts)
	}

	out := make([]int, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Ints(out)
	return out, nil
}

// EstimateWorstMs 估算最坏耗时，供 master 校验“不会跑太久”。
func EstimateWorstMs(cfg *Config) int64 {
	if cfg == nil || len(cfg.Ports) == 0 {
		return 0
	}
	conc := cfg.Concurrency
	if conc < 1 {
		conc = 1
	}
	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	rounds := int64((len(cfg.Ports) + conc - 1) / conc)
	return rounds * timeout
}

// NormalizeProtocol 接受 tcp/udp/syn。
func NormalizeProtocol(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", ProtocolTCP:
		return ProtocolTCP, true
	case ProtocolUDP:
		return ProtocolUDP, true
	case ProtocolSYN, "tcp-syn", "half-open", "half_open":
		return ProtocolSYN, true
	}
	return "", false
}

// ServiceName 返回常见端口对应的服务名，未知端口返回空。
func ServiceName(port int) string {
	return serviceNames[port]
}

// Scan 执行一次端口扫描。cfg 需已经由 master 校验过范围；
// 本函数仍会做兜底默认值，避免探针拿到不完整配置时行为不可预期。
func Scan(cfg *Config) *Result {
	res := &Result{
		StartedAt: time.Now().UnixMilli(),
		Ports:     make([]*PortResult, 0),
	}
	if cfg == nil {
		res.Error = "扫描配置为空"
		return res
	}

	protocol, ok := NormalizeProtocol(cfg.Protocol)
	if !ok {
		res.Error = "只支持 tcp / udp"
		return res
	}
	res.Protocol = protocol
	res.Host = strings.TrimSpace(cfg.Host)
	if res.Host == "" {
		res.Error = "目标 host 为空"
		return res
	}

	// SYN 半开扫描走平台专用实现（Linux 原始套接字；其他平台明确报不支持）
	if protocol == ProtocolSYN {
		return scanSYN(cfg)
	}

	ports := make([]int, 0, len(cfg.Ports))
	for _, p := range cfg.Ports {
		if p >= 1 && p <= 65535 {
			ports = append(ports, p)
		}
	}
	if len(ports) == 0 {
		res.Error = "端口列表为空"
		return res
	}

	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	if timeout < MinTimeoutMs {
		timeout = MinTimeoutMs
	}
	if timeout > MaxTimeoutMs {
		timeout = MaxTimeoutMs
	}
	conc := cfg.Concurrency
	if conc <= 0 {
		conc = DefaultConcurrency
	}
	if conc > MaxConcurrency {
		conc = MaxConcurrency
	}

	ipAddr, err := net.ResolveIPAddr("ip", res.Host)
	if err != nil || ipAddr == nil || ipAddr.IP == nil {
		res.Error = "域名解析失败: " + errText(err)
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}
	res.ResolvedIP = ipAddr.IP.String()

	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		sem    = make(chan struct{}, conc)
		probes int
	)
	timeoutDur := time.Duration(timeout) * time.Millisecond

	for _, port := range ports {
		wg.Add(1)
		sem <- struct{}{}
		go func(p int) {
			defer wg.Done()
			defer func() { <-sem }()

			item := probe(protocol, ipAddr.IP, p, timeoutDur)
			mu.Lock()
			probes++
			res.Ports = append(res.Ports, item)
			switch item.State {
			case StateOpen:
				res.Open++
			case StateClosed:
				res.Closed++
			case StateFiltered, StateOpenFiltered:
				res.Filtered++
			default:
				res.ErrorCount++
			}
			mu.Unlock()
		}(port)
	}
	wg.Wait()

	sort.Slice(res.Ports, func(i, j int) bool { return res.Ports[i].Port < res.Ports[j].Port })
	res.Probes = probes
	res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
	return res
}

func probe(protocol string, ip net.IP, port int, timeout time.Duration) *PortResult {
	if protocol == ProtocolUDP {
		return probeUDP(ip, port, timeout)
	}
	return probeTCP(ip, port, timeout)
}

func probeTCP(ip net.IP, port int, timeout time.Duration) *PortResult {
	item := &PortResult{Port: port, Service: ServiceName(port)}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
	start := time.Now()

	conn, err := net.DialTimeout("tcp", addr, timeout)
	item.Ms = time.Since(start).Milliseconds()
	if err == nil {
		_ = conn.Close()
		item.State = StateOpen
		return item
	}
	item.State, item.Error = classifyDialError(err)
	return item
}

func probeUDP(ip net.IP, port int, timeout time.Duration) *PortResult {
	item := &PortResult{Port: port, Service: ServiceName(port)}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
	start := time.Now()

	conn, err := net.DialTimeout("udp", addr, timeout)
	if err != nil {
		item.Ms = time.Since(start).Milliseconds()
		item.State, item.Error = classifyDialError(err)
		return item
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(udpPayload(port)); err != nil {
		item.Ms = time.Since(start).Milliseconds()
		item.State, item.Error = classifyDialError(err)
		return item
	}

	buf := make([]byte, 512)
	n, readErr := conn.Read(buf)
	item.Ms = time.Since(start).Milliseconds()
	if readErr == nil && n > 0 {
		item.State = StateOpen
		return item
	}
	if readErr == nil {
		// 空报文也说明端口有服务响应
		item.State = StateOpen
		return item
	}

	switch state, msg := classifyDialError(readErr); state {
	case StateClosed:
		item.State = StateClosed
	case StateError:
		item.State = StateError
		item.Error = msg
	default:
		// UDP 无响应：无法区分开放与被过滤
		item.State = StateOpenFiltered
	}
	return item
}

// classifyDialError 把连接错误归类成端口状态；第二返回值是给页面看的原始信息。
func classifyDialError(err error) (string, string) {
	if err == nil {
		return StateOpen, ""
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return StateFiltered, err.Error()
	}

	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "refused"),
		strings.Contains(msg, "forcibly closed"),
		strings.Contains(msg, "connection reset"):
		return StateClosed, ""
	case strings.Contains(msg, "unreachable"), strings.Contains(msg, "no route to host"),
		strings.Contains(msg, "network is down"):
		return StateFiltered, err.Error()
	}
	return StateError, err.Error()
}

// udpPayload 针对少数常见服务发更可能得到响应的探测报文，其余发送通用载荷。
func udpPayload(port int) []byte {
	if port == 53 {
		return dnsQueryPayload()
	}
	return []byte("WebsiteMonitor port scan\r\n")
}

// dnsQueryPayload 构造一个最小的 DNS A 查询（example.com），用于探测 53/udp。
func dnsQueryPayload() []byte {
	return []byte{
		0x57, 0x4d, // 事务 ID
		0x01, 0x00, // 标准查询
		0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // QDCOUNT=1
		0x07, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0x03, 'c', 'o', 'm', 0x00,
		0x00, 0x01, // QTYPE=A
		0x00, 0x01, // QCLASS=IN
	}
}

func errText(err error) string {
	if err == nil {
		return "未知错误"
	}
	return err.Error()
}

// 常见端口服务名，用于结果表格展示。
var serviceNames = map[int]string{
	20: "ftp-data", 21: "ftp", 22: "ssh", 23: "telnet", 25: "smtp", 53: "dns",
	67: "dhcp", 68: "dhcp", 69: "tftp", 80: "http", 110: "pop3", 111: "rpcbind",
	123: "ntp", 135: "msrpc", 137: "netbios-ns", 138: "netbios-dgm", 139: "netbios-ssn",
	143: "imap", 161: "snmp", 162: "snmp-trap", 389: "ldap", 443: "https",
	445: "microsoft-ds", 465: "smtps", 514: "syslog", 587: "submission", 631: "ipp",
	873: "rsync", 993: "imaps", 995: "pop3s", 1080: "socks", 1433: "mssql",
	1521: "oracle", 2049: "nfs", 2375: "docker", 2376: "docker-tls", 3306: "mysql",
	3389: "rdp", 5432: "postgres", 5672: "amqp", 5900: "vnc", 6379: "redis",
	7001: "weblogic", 8000: "http-alt", 8080: "http-alt", 8443: "https-alt",
	8888: "http-alt", 9000: "http-alt", 9090: "prometheus", 9200: "elasticsearch",
	9300: "elasticsearch", 11211: "memcached", 27017: "mongodb",
}
