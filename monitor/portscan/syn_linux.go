//go:build linux

package portscan

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	ipHdrIncl  = 0x3  // IP_HDRINCL
	soRcvTimeo = 0x14 // SO_RCVTIMEO
)

// scanSYN 在 Linux 上使用原始套接字发送 SYN、根据 SYN-ACK/RST 判断端口状态。
// 需要 root 或 CAP_NET_RAW；不完成 TCP 握手，避免被目标应用记录完整连接。
func scanSYN(cfg *Config) *Result {
	res := &Result{StartedAt: time.Now().UnixMilli(), Ports: make([]*PortResult, 0), Protocol: ProtocolSYN}
	if cfg == nil {
		res.Error = "扫描配置为空"
		return finishSYN(res)
	}
	res.Host = strings.TrimSpace(cfg.Host)
	if res.Host == "" {
		res.Error = "目标 host 为空"
		return finishSYN(res)
	}

	ports := make([]int, 0, len(cfg.Ports))
	for _, p := range cfg.Ports {
		if p >= 1 && p <= 65535 {
			ports = append(ports, p)
		}
	}
	if len(ports) == 0 {
		res.Error = "端口列表为空"
		return finishSYN(res)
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

	ipAddr, err := net.ResolveIPAddr("ip4", res.Host)
	if err != nil || ipAddr == nil || ipAddr.IP == nil || ipAddr.IP.To4() == nil {
		res.Error = "域名解析失败: " + errText(err)
		return finishSYN(res)
	}
	target := ipAddr.IP.To4()
	res.ResolvedIP = target.String()
	seqSource := &synSource{ip: localSourceIP(target), port: randomUint16(30000, 60999)}
	if seqSource.ip == nil {
		res.Error = "无法确定本机发包地址"
		return finishSYN(res)
	}

	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_RAW, syscall.IPPROTO_TCP)
	if err != nil {
		res.Error = "创建原始套接字失败（需要 root 或 CAP_NET_RAW）: " + err.Error()
		return finishSYN(res)
	}
	defer func() { _ = syscall.Close(fd) }()
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, ipHdrIncl, 1); err != nil {
		res.Error = "设置 IP_HDRINCL 失败: " + err.Error()
		return finishSYN(res)
	}
	// 接收循环用 200ms 超时，便于及时退出
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, soRcvTimeo, &syscall.Timeval{Sec: 0, Usec: 200000}); err != nil {
		res.Error = "设置接收超时失败: " + err.Error()
		return finishSYN(res)
	}

	state := &synCollector{results: map[int]*PortResult{}, sentAt: map[int]time.Time{}}
	stop := make(chan struct{})
	var recvWG sync.WaitGroup
	recvWG.Add(1)
	go synReceiver(fd, target, seqSource.port, state, stop, &recvWG)

	targetSockaddr := &syscall.SockaddrInet4{}
	copy(targetSockaddr.Addr[:], target)
	timeoutDur := time.Duration(timeout) * time.Millisecond

	for start := 0; start < len(ports); start += conc {
		end := start + conc
		if end > len(ports) {
			end = len(ports)
		}
		batch := ports[start:end]
		batchStart := time.Now()

		for _, port := range batch {
			seq := randomUint32()
			state.markSent(port, batchStart)
			pkt := buildSYNPacket(seqSource.ip, target, seqSource.port, uint16(port), seq, randomUint16(1, 65535))
			if err := syscall.Sendto(fd, pkt, 0, targetSockaddr); err != nil {
				state.markError(port, fmt.Sprintf("发送失败: %v", err))
			}
		}

		deadline := time.Now().Add(timeoutDur)
		for time.Now().Before(deadline) && !state.allAnswered(batch) {
			time.Sleep(5 * time.Millisecond)
		}
		for _, port := range batch {
			state.markFilteredIfPending(port)
		}
	}

	close(stop)
	recvWG.Wait()

	res.Ports = state.snapshot()
	sort.Slice(res.Ports, func(i, j int) bool { return res.Ports[i].Port < res.Ports[j].Port })
	for _, item := range res.Ports {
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
	}
	res.Probes = len(ports)
	res.Note = "TCP SYN 半开扫描：发送 SYN 后按 SYN-ACK/RST 判断状态，不完成 TCP 握手。"
	return finishSYN(res)
}

func finishSYN(res *Result) *Result {
	res.DurationMs = time.Since(time.UnixMilli(res.StartedAt)).Milliseconds()
	return res
}

type synSource struct {
	ip   net.IP
	port int
}

// synCollector 汇总接收线程与发送批次共享的端口状态。
type synCollector struct {
	mu      sync.Mutex
	results map[int]*PortResult
	sentAt  map[int]time.Time
}

func (c *synCollector) markSent(port int, at time.Time) {
	c.mu.Lock()
	c.sentAt[port] = at
	c.mu.Unlock()
}

func (c *synCollector) markError(port int, msg string) {
	c.mu.Lock()
	if _, ok := c.results[port]; !ok {
		c.results[port] = &PortResult{Port: port, Service: ServiceName(port), State: StateError, Error: msg}
	}
	c.mu.Unlock()
}

func (c *synCollector) markFilteredIfPending(port int) {
	c.mu.Lock()
	if _, ok := c.results[port]; !ok {
		c.results[port] = &PortResult{Port: port, Service: ServiceName(port), State: StateFiltered}
	}
	c.mu.Unlock()
}

func (c *synCollector) markResponse(port int, state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.results[port]; ok {
		return
	}
	ms := int64(0)
	if at, ok := c.sentAt[port]; ok {
		ms = time.Since(at).Milliseconds()
	}
	c.results[port] = &PortResult{Port: port, Service: ServiceName(port), State: state, Ms: ms}
}

func (c *synCollector) allAnswered(ports []int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range ports {
		if _, ok := c.results[p]; !ok {
			return false
		}
	}
	return true
}

func (c *synCollector) snapshot() []*PortResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*PortResult, 0, len(c.results))
	for _, item := range c.results {
		out = append(out, item)
	}
	return out
}

// synReceiver 解析原始套接字收到的 IP/TCP 包，把来自目标 IP 的 SYN-ACK/RST 映射回端口。
func synReceiver(fd int, target net.IP, srcPort int, state *synCollector, stop <-chan struct{}, wg *sync.WaitGroup) {
	defer wg.Done()
	buf := make([]byte, 1500)
	for {
		select {
		case <-stop:
			return
		default:
		}

		n, _, err := syscall.Recvfrom(fd, buf, 0)
		if err != nil {
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK || err == syscall.EINTR {
				continue
			}
			return
		}
		if n < 40 {
			continue
		}
		port, st, ok := parseSYNPacket(buf[:n], target, srcPort)
		if ok {
			state.markResponse(port, st)
		}
	}
}

// localSourceIP 通过一次“不发包的 UDP 连接”让内核选路，拿到本机出口 IP。
func localSourceIP(target net.IP) net.IP {
	conn, err := net.Dial("udp4", net.JoinHostPort(target.String(), "53"))
	if err == nil {
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP.To4() != nil {
			_ = conn.Close()
			return addr.IP.To4()
		}
		_ = conn.Close()
	}
	// 兜底：本机第一个非回环 IPv4
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				return ipnet.IP.To4()
			}
		}
	}
	return nil
}

func randomUint16(min, max uint16) int {
	buf := make([]byte, 2)
	_, _ = rand.Read(buf)
	v := binary.BigEndian.Uint16(buf)
	if max <= min {
		return int(min)
	}
	return int(min + v%(max-min+1))
}

func randomUint32() uint32 {
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return binary.BigEndian.Uint32(buf)
}
