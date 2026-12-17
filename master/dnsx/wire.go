package dnsx

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// randomID 生成 16 位 DNS 查询 ID。
func randomID() uint16 {
	var b [2]byte
	if _, err := rand.Read(b[:]); err == nil {
		return binary.BigEndian.Uint16(b[:])
	}
	return uint16(b[0])<<8 | uint16(b[1])
}

// buildQuery 构造一条标准 DNS 查询报文（RD=1，单问题）。
func buildQuery(id uint16, name string, qtype uint16) ([]byte, error) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" {
		return nil, errors.New("域名为空")
	}
	if len(name) > 253 {
		return nil, errors.New("域名过长")
	}

	buf := make([]byte, 12, 12+len(name)+6)
	binary.BigEndian.PutUint16(buf[0:2], id)
	binary.BigEndian.PutUint16(buf[2:4], 0x0100) // 标准查询 + 期望递归
	binary.BigEndian.PutUint16(buf[4:6], 1)      // QDCOUNT

	for _, label := range strings.Split(name, ".") {
		if label == "" {
			return nil, fmt.Errorf("域名包含空标签: %s", name)
		}
		if len(label) > 63 {
			return nil, fmt.Errorf("域名标签过长: %s", label)
		}
		buf = append(buf, byte(len(label)))
		buf = append(buf, label...)
	}
	buf = append(buf, 0) // 根标签结束

	qt := make([]byte, 4)
	binary.BigEndian.PutUint16(qt[0:2], qtype)
	binary.BigEndian.PutUint16(qt[2:4], 1) // IN
	buf = append(buf, qt...)
	return buf, nil
}

// parseAnswers 解析应答中的回答区（ANCOUNT 条记录）。
func parseAnswers(msg []byte) ([]Answer, error) {
	if len(msg) < 12 {
		return nil, errors.New("DNS 应答过短")
	}

	qd := int(binary.BigEndian.Uint16(msg[4:6]))
	an := int(binary.BigEndian.Uint16(msg[6:8]))
	offset := 12

	// 跳过问题区：QNAME + QTYPE + QCLASS
	for i := 0; i < qd; i++ {
		name, next, err := readName(msg, offset)
		if err != nil {
			return nil, err
		}
		_ = name
		if next+4 > len(msg) {
			return nil, errors.New("DNS 问题区被截断")
		}
		offset = next + 4
	}

	answers := make([]Answer, 0, an)
	for i := 0; i < an; i++ {
		name, next, err := readName(msg, offset)
		if err != nil {
			return nil, err
		}
		if next+10 > len(msg) {
			return nil, errors.New("DNS 回答区被截断")
		}
		atype := binary.BigEndian.Uint16(msg[next : next+2])
		ttl := binary.BigEndian.Uint32(msg[next+4 : next+8])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		rdStart := next + 10
		if rdStart+rdlen > len(msg) {
			return nil, errors.New("DNS 记录数据被截断")
		}

		answer := Answer{Name: name, Type: atype, TTL: ttl}
		switch atype {
		case TypeA:
			if rdlen != 4 {
				answer.Value = fmt.Sprintf("<A 长度异常 %d>", rdlen)
				break
			}
			answer.Value = fmt.Sprintf("%d.%d.%d.%d", msg[rdStart], msg[rdStart+1], msg[rdStart+2], msg[rdStart+3])
		case TypeAAAA:
			if rdlen != 16 {
				answer.Value = fmt.Sprintf("<AAAA 长度异常 %d>", rdlen)
				break
			}
			answer.Value = formatIPv6(msg[rdStart : rdStart+16])
		case TypeCNAME, TypeNS:
			cname, _, err := readName(msg, rdStart)
			if err != nil {
				return nil, err
			}
			answer.Value = cname
		case TypeMX:
			if rdlen < 3 {
				answer.Value = fmt.Sprintf("<MX 长度异常 %d>", rdlen)
				break
			}
			answer.Preference = binary.BigEndian.Uint16(msg[rdStart : rdStart+2])
			target, _, err := readName(msg, rdStart+2)
			if err != nil {
				return nil, err
			}
			answer.Target = target
			answer.Value = fmt.Sprintf("%d %s", answer.Preference, target)
		case TypeTXT:
			// TXT 由若干「长度字节 + 文本」组成，分段保留，Value 为拼接后的完整文本。
			off := rdStart
			for off < rdStart+rdlen {
				l := int(msg[off])
				off++
				if off+l > rdStart+rdlen {
					return nil, errors.New("DNS TXT 记录被截断")
				}
				answer.Strings = append(answer.Strings, string(msg[off:off+l]))
				off += l
			}
			answer.Value = strings.Join(answer.Strings, "")
		case TypeSRV:
			if rdlen < 7 {
				answer.Value = fmt.Sprintf("<SRV 长度异常 %d>", rdlen)
				break
			}
			answer.Priority = binary.BigEndian.Uint16(msg[rdStart : rdStart+2])
			answer.Weight = binary.BigEndian.Uint16(msg[rdStart+2 : rdStart+4])
			answer.Port = binary.BigEndian.Uint16(msg[rdStart+4 : rdStart+6])
			target, _, err := readName(msg, rdStart+6)
			if err != nil {
				return nil, err
			}
			answer.Target = target
			answer.Value = fmt.Sprintf("%d %d %d %s", answer.Priority, answer.Weight, answer.Port, target)
		default:
			answer.Value = fmt.Sprintf("<类型 %d 未解析>", atype)
		}
		answers = append(answers, answer)
		offset = rdStart + rdlen
	}
	return answers, nil
}

// readName 从 offset 读取域名，支持压缩指针；返回域名与「跳过该名字后」的偏移。
func readName(msg []byte, offset int) (string, int, error) {
	if offset < 0 || offset >= len(msg) {
		return "", 0, errors.New("DNS 名称偏移越界")
	}

	var (
		labels     []string
		next       = 0
		jumped     = false
		maxJumps   = 16
		labelCount = 0
	)
	for {
		if offset >= len(msg) {
			return "", 0, errors.New("DNS 名称被截断")
		}
		l := int(msg[offset])
		switch {
		case l == 0:
			offset++
			if !jumped {
				next = offset
			}
			return strings.Join(labels, "."), next, nil

		case l&0xC0 == 0xC0:
			if offset+2 > len(msg) {
				return "", 0, errors.New("DNS 压缩指针被截断")
			}
			ptr := int(binary.BigEndian.Uint16(msg[offset:offset+2]) & 0x3FFF)
			if !jumped {
				next = offset + 2
				jumped = true
			}
			if ptr >= len(msg) || maxJumps <= 0 {
				return "", 0, errors.New("DNS 压缩指针非法")
			}
			maxJumps--
			offset = ptr

		case l&0xC0 == 0x40:
			// 已废弃的扩展标签类型，直接报错避免解析错位
			return "", 0, errors.New("不支持的 DNS 标签类型")

		default:
			offset++
			if offset+l > len(msg) {
				return "", 0, errors.New("DNS 标签被截断")
			}
			labels = append(labels, string(msg[offset:offset+l]))
			offset += l
			labelCount++
			if labelCount > 64 {
				return "", 0, errors.New("DNS 名称标签过多")
			}
		}
	}
}

// formatIPv6 把 16 字节按 RFC 5952 的常见形式输出（不做零压缩，避免实现分歧）。
func formatIPv6(b []byte) string {
	parts := make([]string, 8)
	for i := 0; i < 8; i++ {
		parts[i] = fmt.Sprintf("%x", binary.BigEndian.Uint16(b[i*2:i*2+2]))
	}
	return strings.Join(parts, ":")
}
