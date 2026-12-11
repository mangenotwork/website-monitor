package portscan

import (
	"encoding/binary"
	"net"
)

// TCP 标志位。
const (
	synFlagsSYN = 0x02
	synFlagsRST = 0x04
	synFlagsACK = 0x10
)

// protoTCP IP 协议号。
const protoTCP = 6

// parseSYNPacket 从原始套接字收到的完整 IPv4 包中解析目标端口的状态。
// 只接受：IPv4 非分片、协议 TCP、来自目标 IP、目的端口等于扫描源端口的包；
// SYN+ACK 视为开放，RST 视为关闭，其余返回 ok=false。
func parseSYNPacket(pkt []byte, target net.IP, srcPort int) (port int, state string, ok bool) {
	if len(pkt) < 40 {
		return 0, "", false
	}
	if pkt[0]>>4 != 4 || pkt[9] != protoTCP {
		return 0, "", false
	}
	ihl := int(pkt[0]&0x0f) * 4
	if ihl < 20 || len(pkt) < ihl+20 {
		return 0, "", false
	}
	// 忽略分片包
	if binary.BigEndian.Uint16(pkt[6:8])&0x1fff != 0 {
		return 0, "", false
	}
	if !net.IP(pkt[12:16]).Equal(target) {
		return 0, "", false
	}
	tcp := pkt[ihl:]
	// 响应的目的端口必须是我们固定的扫描源端口，避免匹配到其他连接
	if int(binary.BigEndian.Uint16(tcp[2:4])) != srcPort {
		return 0, "", false
	}
	port = int(binary.BigEndian.Uint16(tcp[0:2]))
	flags := tcp[13]
	switch {
	case flags&synFlagsSYN != 0 && flags&synFlagsACK != 0:
		return port, StateOpen, true
	case flags&synFlagsRST != 0:
		return port, StateClosed, true
	}
	return 0, "", false
}

// buildSYNPacket 构造一个 IPv4 + TCP SYN 包（含 IP/TCP 校验和），供原始套接字发送。
func buildSYNPacket(srcIP, dstIP net.IP, srcPort int, dstPort uint16, seq uint32, ipID int) []byte {
	const (
		ipLen  = 20
		tcpLen = 20
	)
	pkt := make([]byte, ipLen+tcpLen)
	ip := pkt[:ipLen]
	ip[0] = 0x45
	ip[1] = 0
	binary.BigEndian.PutUint16(ip[2:4], uint16(ipLen+tcpLen))
	binary.BigEndian.PutUint16(ip[4:6], uint16(ipID))
	binary.BigEndian.PutUint16(ip[6:8], 0x4000) // DF
	ip[8] = 64
	ip[9] = protoTCP
	copy(ip[12:16], srcIP.To4())
	copy(ip[16:20], dstIP.To4())
	binary.BigEndian.PutUint16(ip[10:12], checksum(ip))

	tcp := pkt[ipLen:]
	binary.BigEndian.PutUint16(tcp[0:2], uint16(srcPort))
	binary.BigEndian.PutUint16(tcp[2:4], dstPort)
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	tcp[12] = 5 << 4 // data offset
	tcp[13] = synFlagsSYN
	binary.BigEndian.PutUint16(tcp[14:16], 64240)
	binary.BigEndian.PutUint16(tcp[16:18], tcpChecksum(srcIP.To4(), dstIP.To4(), tcp))
	return pkt
}

func checksum(data []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(data[i])<<8 | uint32(data[i+1])
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func tcpChecksum(src, dst net.IP, tcp []byte) uint16 {
	if v4 := src.To4(); v4 != nil {
		src = v4
	}
	if v4 := dst.To4(); v4 != nil {
		dst = v4
	}
	pseudo := make([]byte, 12+len(tcp))
	copy(pseudo[0:4], src)
	copy(pseudo[4:8], dst)
	pseudo[8] = 0
	pseudo[9] = protoTCP
	binary.BigEndian.PutUint16(pseudo[10:12], uint16(len(tcp)))
	copy(pseudo[12:], tcp)
	return checksum(pseudo)
}
