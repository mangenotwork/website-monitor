// Package macscan 实现局域网 MAC 地址扫描。
//
// 方案：先对目标网段逐个 IP 发起一次 TCP 连接尝试，触发操作系统完成 ARP 解析，
// 再读取本机 ARP/邻居表（Windows arp -a、Linux /proc/net/arp 或 ip neigh、macOS arp -an），
// 把目标网段内的 IP → MAC 结果整理出来。因此它不需要 root/原始套接字，
// 但只能发现执行节点所在局域网内的设备，且依赖邻居缓存里已经出现解析结果。
package macscan

import (
	"bytes"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTimeoutMs   = 500
	MinTimeoutMs       = 100
	MaxTimeoutMs       = 3000
	DefaultConcurrency = 64
	MaxConcurrency     = 128
	// MaxHosts 单次最多扫描的地址数，避免误填 /8 这类大网段把探测拖死。
	MaxHosts = 1024
	// probePort 用于触发 ARP 解析的端口；不需要服务真的开放，SYN 到达前就会先发 ARP。
	probePort = 80
)

// Config 一次 MAC 扫描的配置。master 本机与探针共用。
type Config struct {
	Target      string `json:"target"` // CIDR（如 192.168.1.0/24）或单个 IPv4
	TimeoutMs   int64  `json:"timeoutMs"`
	Concurrency int    `json:"concurrency"`
}

// InterfaceInfo 执行节点的本地网卡信息。
type InterfaceInfo struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	CIDR string `json:"cidr"`
	MAC  string `json:"mac"`
}

// Host 扫描到的局域网设备。
type Host struct {
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	Interface string `json:"interface,omitempty"`
}

// Result 一次 MAC 扫描结果。
type Result struct {
	Target     string           `json:"target"`
	Interfaces []*InterfaceInfo `json:"interfaces"`
	Hosts      []*Host          `json:"hosts"`
	Scanned    int              `json:"scanned"`
	Found      int              `json:"found"`
	StartedAt  int64            `json:"startedAt"`
	DurationMs int64            `json:"durationMs"`
	Note       string           `json:"note"`
	Error      string           `json:"error,omitempty"`
}

// ParseTarget 校验 CIDR/IP 并返回标准化目标和地址数量，供 master 在创建任务前做参数校验。
func ParseTarget(spec string) (string, int, error) {
	label, ips, err := expandTarget(strings.TrimSpace(spec))
	if err != nil {
		return "", 0, err
	}
	return label, len(ips), nil
}

// EstimateWorstMs 估算最坏耗时（地址数 × 单地址超时 / 并发），供参数校验与任务 TTL 使用。
func EstimateWorstMs(cfg *Config) int64 {
	if cfg == nil {
		return 0
	}
	_, count, err := ParseTarget(cfg.Target)
	if err != nil || count <= 0 {
		return 0
	}
	conc := cfg.Concurrency
	if conc <= 0 {
		conc = DefaultConcurrency
	}
	timeout := cfg.TimeoutMs
	if timeout <= 0 {
		timeout = DefaultTimeoutMs
	}
	rounds := int64((count + conc - 1) / conc)
	return rounds * timeout
}

// Scan 执行一次 MAC 扫描。目标必须在执行节点的本机网段内，否则拒绝。
func Scan(cfg *Config) *Result {
	res := &Result{StartedAt: time.Now().UnixMilli(), Interfaces: make([]*InterfaceInfo, 0), Hosts: make([]*Host, 0)}
	if cfg == nil {
		res.Error = "扫描配置为空"
		return res
	}

	label, ips, err := expandTarget(cfg.Target)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}
	res.Target = label

	local := localInterfaces()
	res.Interfaces = local
	if len(local) == 0 {
		res.Error = "执行节点没有可用的 IPv4 网卡"
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}

	// 目标必须完全落在本机某个网段内，避免把局域网扫描工具变成任意主机探测器
	subnets := make([]*net.IPNet, 0, len(local))
	ownIPs := map[string]bool{}
	for _, iface := range local {
		if _, cidr, err := net.ParseCIDR(iface.CIDR); err == nil {
			subnets = append(subnets, cidr)
		}
		ownIPs[iface.IP] = true
	}
	for _, ip := range ips {
		if !inAnySubnet(ip, subnets) {
			res.Error = fmt.Sprintf("目标网段不在执行节点所在局域网（可用网段：%s）", localCIDRText(local))
			res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
			return res
		}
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

	var wg sync.WaitGroup
	sem := make(chan struct{}, conc)
	timeoutDur := time.Duration(timeout) * time.Millisecond
	for _, ip := range ips {
		if ownIPs[ip.String()] {
			continue // 本机地址不用探测，网卡信息里已经包含
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(addr string, dur time.Duration) {
			defer wg.Done()
			defer func() { <-sem }()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr, fmt.Sprintf("%d", probePort)), dur)
			if err == nil {
				_ = conn.Close()
			}
		}(ip.String(), timeoutDur)
	}
	wg.Wait()
	res.Scanned = len(ips)

	entries, err := readARPEntries()
	if err != nil {
		res.Error = "读取 ARP 表失败: " + err.Error()
		res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
		return res
	}

	targetIPs := make(map[string]bool, len(ips))
	for _, ip := range ips {
		targetIPs[ip.String()] = true
	}
	for _, e := range entries {
		if !targetIPs[e.IP] || !validMAC(e.MAC) {
			continue
		}
		res.Hosts = append(res.Hosts, &Host{IP: e.IP, MAC: normalizeMAC(e.MAC), Interface: e.Interface})
	}
	sort.Slice(res.Hosts, func(i, j int) bool {
		a, b := net.ParseIP(res.Hosts[i].IP).To4(), net.ParseIP(res.Hosts[j].IP).To4()
		return bytes.Compare(a, b) < 0
	})
	res.Found = len(res.Hosts)
	res.Note = "仅扫描执行节点所在局域网；结果来自 ARP/邻居缓存，需要先有网络交互才会出现。"
	res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
	return res
}

// expandTarget 把 CIDR 或单个 IPv4 展开成地址列表；跳过网络地址/广播地址。
func expandTarget(spec string) (string, []net.IP, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", nil, fmt.Errorf("目标网段不能为空")
	}

	if strings.Contains(spec, "/") {
		ip, ipnet, err := net.ParseCIDR(spec)
		if err != nil {
			return "", nil, fmt.Errorf("网段格式非法: %s", spec)
		}
		if ip.To4() == nil {
			return "", nil, fmt.Errorf("目前只支持 IPv4 网段")
		}
		ones, bits := ipnet.Mask.Size()
		if bits != 32 {
			return "", nil, fmt.Errorf("目前只支持 IPv4 网段")
		}
		if ones < 22 {
			return "", nil, fmt.Errorf("网段过大：最大支持 /22（%d 个地址）", MaxHosts)
		}
		ips := make([]net.IP, 0, 1<<(32-ones))
		count := 1 << (32 - ones)
		base := ipnet.IP.To4()
		for i := 0; i < count; i++ {
			// /30 及以上跳过网络地址与广播地址；/31、/32 全部可用
			if ones <= 30 && (i == 0 || i == count-1) {
				continue
			}
			ip := cloneIP(base)
			addOffset(ip, uint32(i))
			ips = append(ips, ip)
		}
		if len(ips) > MaxHosts {
			return "", nil, fmt.Errorf("地址过多：%d（单次最多 %d 个）", len(ips), MaxHosts)
		}
		return ipnet.String(), ips, nil
	}

	ip := net.ParseIP(spec)
	if ip == nil || ip.To4() == nil {
		return "", nil, fmt.Errorf("目标不是合法 IPv4 地址: %s", spec)
	}
	v4 := ip.To4()
	return v4.String() + "/32", []net.IP{v4}, nil
}

func cloneIP(ip net.IP) net.IP {
	out := make(net.IP, len(ip))
	copy(out, ip)
	return out
}

// addOffset 给 IPv4 地址加上偏移量。
func addOffset(ip net.IP, offset uint32) {
	for i := len(ip) - 1; i >= 0 && offset > 0; i-- {
		sum := uint32(ip[i]) + offset%256
		ip[i] = byte(sum & 0xff)
		offset = offset/256 + sum/256
	}
}

func inAnySubnet(ip net.IP, subnets []*net.IPNet) bool {
	for _, sn := range subnets {
		if sn.Contains(ip) {
			return true
		}
	}
	return false
}

func localCIDRText(list []*InterfaceInfo) string {
	out := make([]string, 0, len(list))
	for _, it := range list {
		out = append(out, it.CIDR)
	}
	if len(out) == 0 {
		return "无"
	}
	return strings.Join(out, "、")
}

// localInterfaces 列出本机启用中的 IPv4 网卡（名称、地址、掩码、MAC）。
func localInterfaces() []*InterfaceInfo {
	out := make([]*InterfaceInfo, 0)
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil {
				continue
			}
			ones, _ := ipnet.Mask.Size()
			out = append(out, &InterfaceInfo{
				Name: iface.Name,
				IP:   ipnet.IP.To4().String(),
				CIDR: fmt.Sprintf("%s/%d", ipnet.IP.Mask(ipnet.Mask).String(), ones),
				MAC:  normalizeMAC(iface.HardwareAddr.String()),
			})
		}
	}
	return out
}

// validMAC 过滤广播/组播/全零地址，避免把交换机广播条目当成设备。
func validMAC(raw string) bool {
	norm := normalizeMAC(raw)
	if norm == "" {
		return false
	}
	if norm == "FF:FF:FF:FF:FF:FF" || norm == "00:00:00:00:00:00" {
		return false
	}
	v := hexByte(norm[0])<<4 | hexByte(norm[1])
	return v&0x01 == 0
}

func hexByte(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return 0
}

// normalizeMAC 统一成大写、冒号分隔的 12 位 MAC；非法返回空。
func normalizeMAC(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '-' || r == ':' || r == '.' })
	if len(parts) != 6 {
		return ""
	}
	out := make([]string, 0, 6)
	for _, p := range parts {
		if len(p) == 0 || len(p) > 2 {
			return ""
		}
		if len(p) == 1 {
			p = "0" + p
		}
		p = strings.ToUpper(p)
		for i := 0; i < len(p); i++ {
			c := p[i]
			if !(c >= '0' && c <= '9') && !(c >= 'A' && c <= 'F') {
				return ""
			}
		}
		out = append(out, p)
	}
	return strings.Join(out, ":")
}
