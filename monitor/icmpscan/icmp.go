package icmpscan

import (
	"encoding/binary"
	"fmt"
	"net"
	"sync/atomic"
	"time"
)

// ICMP Echo 报文相关常量。
const (
	icmpEchoRequest = 8
	icmpEchoReply   = 0
	// icmpPayload 自定义载荷，回包校验时用来确认是自己的探测包
	icmpPayload = "website-monitor-icmp"
)

// 每次探测用唯一的序列号，避免并发扫描时把别的目标的回包算到自己头上。
var seqCounter int64

// pingIdent 探测包的标识符。有些系统（或中间的 NAT/防火墙）会重写该字段，
// 因此回包校验以「序列号 + 载荷」为主，标识符只作辅助判断。
var pingIdent uint16 = 0x574D

// icmpPingHost 对一个地址发 count 次 Echo。
//
// 一次 Dial 复用同一 socket：每开一个原始套接字都有成本，
// 255 个地址 × 3 次探测要开 765 个 socket，Windows 上很容易出现
// 「回包被别的 socket 抢走」或资源不足，进而表现为「全都扫不出来」。
//
// 返回：每次成功探测的 RTT（毫秒，含小数）、TTL、最后一次错误。
func icmpPingHost(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
	if count < 1 {
		count = 1
	}
	dst := ip
	if v4 := ip.To4(); v4 != nil {
		dst = v4
	}

	conn, err := net.Dial("ip4:icmp", dst.String())
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = conn.Close() }()

	rtts := make([]float64, 0, count)
	ttl := 0
	var lastErr error
	buf := make([]byte, 1024)
	payload := []byte(icmpPayload)

	for i := 0; i < count; i++ {
		seq := uint16(atomic.AddInt64(&seqCounter, 1))

		msg := make([]byte, 8+len(payload))
		msg[0] = icmpEchoRequest
		binary.BigEndian.PutUint16(msg[4:6], pingIdent)
		binary.BigEndian.PutUint16(msg[6:8], seq)
		copy(msg[8:], payload)
		binary.BigEndian.PutUint16(msg[2:4], icmpChecksum(msg))

		start := time.Now()
		if _, werr := conn.Write(msg); werr != nil {
			lastErr = werr
			continue
		}

		deadline := start.Add(timeout)
		_ = conn.SetReadDeadline(deadline)

		// 可能先收到与本目标无关的 ICMP（别的探测包、目标不在线时路由器回的
		// unreachable 等），循环读到自己的回包或超时。
		for {
			n, rerr := conn.Read(buf)
			if rerr != nil {
				lastErr = rerr
				break
			}
			gotTTL, ok := parseEchoReply(buf[:n], pingIdent, seq, payload)
			if !ok {
				continue
			}
			if gotTTL > 0 {
				ttl = gotTTL
			}
			// 保留两位小数的毫秒值：局域网 RTT 常小于 1ms，
			// 只取整会显示成 0ms，看起来像没测到。
			rtts = append(rtts, roundMs(time.Since(start)))
			break
		}
	}
	return rtts, ttl, lastErr
}

// roundMs 换算成毫秒并保留两位小数。
func roundMs(d time.Duration) float64 {
	ms := float64(d.Microseconds()) / 1000.0
	return float64(int64(ms*100+0.5)) / 100
}

// parseEchoReply 解析回包，判断是否为本次探测的 Echo Reply。
// 原始套接字在 Linux/Windows 上都会带上 IP 头；也兼容个别平台不带 IP 头的情况。
//
// 校验顺序：先按「带 IP 头」解析，失败再按「裸 ICMP」解析；
// 命中条件以序列号 + 载荷为准（标识符可能被系统或中间设备重写，不能强依赖）。
func parseEchoReply(packet []byte, ident uint16, seq uint16, payload []byte) (int, bool) {
	if len(packet) < 8 {
		return 0, false
	}

	// 情况一：带 IP 头（IPv4，IHL 可含选项）
	if len(packet) >= 20 && packet[0]>>4 == 4 {
		ihl := int(packet[0]&0x0F) * 4
		if ihl >= 20 && len(packet) >= ihl+8 {
			if ttl, ok := matchICMP(packet[ihl:], int(packet[8]), ident, seq, payload); ok {
				return ttl, true
			}
		}
	}

	// 情况二：直接是 ICMP 报文（没有 IP 头），TTL 拿不到
	if ttl, ok := matchICMP(packet, 0, ident, seq, payload); ok {
		return ttl, true
	}
	return 0, false
}

// matchICMP 判断一段 ICMP 报文是否是本次探测的回包。
func matchICMP(icmpMsg []byte, ttl int, ident uint16, seq uint16, payload []byte) (int, bool) {
	if len(icmpMsg) < 8 {
		return 0, false
	}
	// 只接受 Echo Reply（目标不在线时路由器回的是 unreachable，不能算存活）
	if icmpMsg[0] != icmpEchoReply || icmpMsg[1] != 0 {
		return 0, false
	}
	if binary.BigEndian.Uint16(icmpMsg[6:8]) != seq {
		return 0, false
	}
	// 标识符只作辅助：系统可能重写它，所以不一致也不直接拒绝
	_ = ident

	if len(payload) > 0 {
		body := icmpMsg[8:]
		if len(body) < len(payload) || string(body[:len(payload)]) != string(payload) {
			return 0, false
		}
	}
	return ttl, true
}

// icmpChecksum 计算 ICMP 校验和（16 位反码和）。
func icmpChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum >> 16) + (sum & 0xffff)
	}
	return ^uint16(sum)
}

// PermissionHint 返回当前平台的权限要求说明（前端提示用）。
func PermissionHint() string {
	return "ICMP 扫描使用原始套接字：Linux 需 root 或 CAP_NET_RAW，Windows 需管理员权限"
}

var _ = fmt.Sprintf
