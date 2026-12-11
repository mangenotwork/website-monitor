package portscan

import (
	"encoding/binary"
	"net"
	"runtime"
	"strings"
	"testing"
)

// makeResponsePkt 构造一个只有 20 字节 IP 头 + 20 字节 TCP 头的响应包，用于解析测试。
func makeResponsePkt(srcIP, dstIP net.IP, srcPort, dstPort int, flags byte) []byte {
	pkt := make([]byte, 40)
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], 40)
	pkt[8] = 64
	pkt[9] = protoTCP
	copy(pkt[12:16], srcIP.To4())
	copy(pkt[16:20], dstIP.To4())
	binary.BigEndian.PutUint16(pkt[20:22], uint16(srcPort))
	binary.BigEndian.PutUint16(pkt[22:24], uint16(dstPort))
	pkt[32] = 5 << 4
	pkt[33] = flags
	return pkt
}

func TestParseSYNPacket(t *testing.T) {
	target := net.ParseIP("192.168.1.10")
	local := net.ParseIP("192.168.1.100")
	srcPort := 45678 // 扫描器固定源端口

	// SYN+ACK → 开放
	pkt := makeResponsePkt(target, local, 443, srcPort, synFlagsSYN|synFlagsACK)
	port, state, ok := parseSYNPacket(pkt, target, srcPort)
	if !ok || port != 443 || state != StateOpen {
		t.Fatalf("SYN-ACK 解析异常: %d %q %v", port, state, ok)
	}

	// RST → 关闭
	pkt = makeResponsePkt(target, local, 80, srcPort, synFlagsRST)
	port, state, ok = parseSYNPacket(pkt, target, srcPort)
	if !ok || port != 80 || state != StateClosed {
		t.Fatalf("RST 解析异常: %d %q %v", port, state, ok)
	}

	// 非目标 IP / 非扫描源端口 / 非 TCP 协议 / 分片 都不应匹配
	if _, _, ok := parseSYNPacket(makeResponsePkt(net.ParseIP("10.0.0.1"), local, 443, srcPort, synFlagsSYN|synFlagsACK), target, srcPort); ok {
		t.Fatal("非目标 IP 不应匹配")
	}
	if _, _, ok := parseSYNPacket(makeResponsePkt(target, local, 443, srcPort+1, synFlagsSYN|synFlagsACK), target, srcPort); ok {
		t.Fatal("目的端口不匹配不应匹配")
	}
	udp := makeResponsePkt(target, local, 443, srcPort, synFlagsSYN|synFlagsACK)
	udp[9] = 17
	if _, _, ok := parseSYNPacket(udp, target, srcPort); ok {
		t.Fatal("非 TCP 协议不应匹配")
	}
	frag := makeResponsePkt(target, local, 443, srcPort, synFlagsSYN|synFlagsACK)
	binary.BigEndian.PutUint16(frag[6:8], 0x0001) // 非首个分片
	if _, _, ok := parseSYNPacket(frag, target, srcPort); ok {
		t.Fatal("分片包不应匹配")
	}
	if _, _, ok := parseSYNPacket(make([]byte, 12), target, srcPort); ok {
		t.Fatal("过短包不应匹配")
	}
}

func TestBuildSYNPacket(t *testing.T) {
	src := net.ParseIP("192.168.1.100")
	dst := net.ParseIP("192.168.1.10")
	pkt := buildSYNPacket(src, dst, 45678, 443, 12345, 54321)

	if pkt[0] != 0x45 || pkt[9] != protoTCP {
		t.Fatalf("IP 头异常: % x", pkt[:20])
	}
	if binary.BigEndian.Uint16(pkt[20:22]) != 45678 || binary.BigEndian.Uint16(pkt[22:24]) != 443 {
		t.Fatalf("端口异常: % x", pkt[20:24])
	}
	if pkt[33] != synFlagsSYN {
		t.Fatalf("flags=%x want SYN", pkt[33])
	}
	if binary.BigEndian.Uint32(pkt[24:28]) != 12345 {
		t.Fatalf("seq 异常: %d", binary.BigEndian.Uint32(pkt[24:28]))
	}

	// IP 校验和：把校验和字段清零后重新计算，应得到相同值
	ip := pkt[:20]
	gotIP := binary.BigEndian.Uint16(ip[10:12])
	tmp := make([]byte, 20)
	copy(tmp, ip)
	total := binary.BigEndian.Uint16(tmp[2:4])
	copy(tmp[10:12], []byte{0, 0})
	if want := checksum(tmp); gotIP != want || total != 40 {
		t.Fatalf("IP 校验和异常: got=%x want=%x total=%d", gotIP, want, total)
	}

	// TCP 校验和同样可复算
	tcp := pkt[20:]
	gotTCP := binary.BigEndian.Uint16(tcp[16:18])
	tcpTmp := make([]byte, len(tcp))
	copy(tcpTmp, tcp)
	copy(tcpTmp[16:18], []byte{0, 0})
	if want := tcpChecksum(src, dst, tcpTmp); gotTCP != want {
		t.Fatalf("TCP 校验和异常: got=%x want=%x", gotTCP, want)
	}
}

func TestNormalizeProtocolSYN(t *testing.T) {
	for _, v := range []string{"syn", "SYN", "tcp-syn", "half-open"} {
		if got, ok := NormalizeProtocol(v); !ok || got != ProtocolSYN {
			t.Fatalf("NormalizeProtocol(%q)=%q,%v", v, got, ok)
		}
	}
}

func TestScanSYNUnsupportedPlatform(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux 走原始套接字实现，由平台测试覆盖")
	}
	// 当前测试运行在非 Linux 平台时应返回明确的“不支持”而非 panic。
	res := Scan(&Config{Host: "127.0.0.1", Protocol: ProtocolSYN, Ports: []int{80}, TimeoutMs: 500})
	if res.Protocol != ProtocolSYN {
		t.Fatalf("protocol=%q", res.Protocol)
	}
	if res.Error == "" || !strings.Contains(res.Error, "不支持") {
		t.Fatalf("非 Linux 平台应返回不支持提示: %+v", res)
	}
}
