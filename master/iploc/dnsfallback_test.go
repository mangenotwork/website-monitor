package iploc

import (
	"encoding/binary"
	"net"
	"testing"

	"website-monitor/master/dnsx"
)

// fakeDNS 极简 UDP DNS：对任何 A/AAAA 查询都返回固定记录，用来验证回退路径。
type fakeDNS struct {
	conn *net.UDPConn
	ip   string
	last []byte
}

func startFakeDNS(t *testing.T, ip string) *fakeDNS {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeDNS{conn: conn, ip: ip}
	go s.serve()
	t.Cleanup(func() { _ = conn.Close() })
	return s
}

func (s *fakeDNS) addr() string { return s.conn.LocalAddr().String() }

func (s *fakeDNS) serve() {
	buf := make([]byte, 512)
	for {
		n, addr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		resp := s.build(buf[:n])
		s.last = resp
		_, _ = s.conn.WriteToUDP(resp, addr)
	}
}

func (s *fakeDNS) build(query []byte) []byte {
	id := binary.BigEndian.Uint16(query[0:2])

	// 定位问题区结尾（跳过 QNAME，off 指向零标签之后）
	off := 12
	for off < len(query) {
		l := int(query[off])
		off++
		if l == 0 {
			break
		}
		off += l
	}
	// QNAME 之后还有 QTYPE(2) + QCLASS(2)
	qEnd := off + 4
	if qEnd > len(query) {
		qEnd = len(query)
	}
	qtype := uint16(1)
	if off+2 <= len(query) {
		qtype = binary.BigEndian.Uint16(query[off : off+2])
	}
	question := query[12:qEnd]

	resp := make([]byte, 12, 12+len(question)+16)
	binary.BigEndian.PutUint16(resp[0:2], id)
	binary.BigEndian.PutUint16(resp[2:4], 0x8180) // QR + RD + RA
	binary.BigEndian.PutUint16(resp[4:6], 1)      // QDCOUNT
	binary.BigEndian.PutUint16(resp[6:8], 1)      // ANCOUNT
	resp = append(resp, question...)

	rdata := []byte{1, 2, 3, 4}
	if qtype == dnsx.TypeAAAA {
		rdata = make([]byte, 16)
		rdata[15] = 1 // ::1 风格，仅用于测试
	}
	resp = append(resp, 0xC0, 0x0C, byte(qtype>>8), byte(qtype), 0, 1, 0, 0, 0, 60)
	resp = append(resp, 0, byte(len(rdata)))
	resp = append(resp, rdata...)
	return resp
}

// 系统 DNS 靠不住时，必须能用公共 DNS 服务器解析出 IP。
func TestLookupByPublicDNSFallback(t *testing.T) {
	srv := startFakeDNS(t, "1.2.3.4")

	old := dnsServersFn
	dnsServersFn = func() []dnsx.Server {
		return []dnsx.Server{{IP: srv.addr(), Provider: "fake"}}
	}
	t.Cleanup(func() { dnsServersFn = old })

	got := lookupByPublicDNS("anything.example.com")
	if got != "1.2.3.4" {
		t.Fatalf("公共 DNS 回退没有返回预期 IP: %q", got)
	}
}

// resolveHost 对已经是 IP 的输入直接返回，不做无谓的 DNS 查询。
func TestResolveHostReturnsIPDirectly(t *testing.T) {
	cases := map[string]string{
		"8.8.8.8":                    "8.8.8.8",
		"http://8.8.8.8/x":           "8.8.8.8",
		"http://[2001:db8::1]:443/a": "2001:db8::1",
	}
	for in, want := range cases {
		if got := resolveHost(in); got != want {
			t.Fatalf("resolveHost(%q)=%q want %q", in, got, want)
		}
	}
}

// 回退也失败时返回空字符串，由上层给出“无法解析”的原因。
func TestLookupByPublicDNSNoServer(t *testing.T) {
	old := dnsServersFn
	dnsServersFn = func() []dnsx.Server { return nil }
	t.Cleanup(func() { dnsServersFn = old })

	if got := lookupByPublicDNS("anything.example.com"); got != "" {
		t.Fatalf("没有可用服务器时应返回空，实际 %q", got)
	}
}

// 「IP 属地设置 → 联调测试」也接受域名/URL：测试前会先解析成 IP。
func TestTestAcceptsDomainInput(t *testing.T) {
	res, raw := Default().Test(DefaultConfig(), "http://localhost:8080/path")
	if res == nil {
		t.Fatalf("域名输入测试失败: %s", raw)
	}
	if res.Address == "" {
		t.Fatalf("域名输入没有解析出结果: %+v", res)
	}
	if res.IP == "" || res.IP == "localhost" {
		t.Fatalf("应返回解析后的 IP: %+v", res)
	}
}
