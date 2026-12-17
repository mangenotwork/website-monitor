package dnsx

import (
	"context"
	"encoding/binary"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeDNSServer 起一个本地 UDP DNS 服务，按查询类型返回固定记录。
type fakeDNSServer struct {
	conn     *net.UDPConn
	records  map[uint16][]string
	rcode    uint16 // 0 成功、3 NXDOMAIN、2 SERVFAIL
	silent   bool
	truncate bool
}

func startFakeDNS(t *testing.T, records map[uint16][]string) *fakeDNSServer {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	srv := &fakeDNSServer{conn: conn, records: records}
	go srv.serve()
	t.Cleanup(func() { _ = conn.Close() })
	return srv
}

func (s *fakeDNSServer) addr() string { return s.conn.LocalAddr().String() }

func (s *fakeDNSServer) serve() {
	buf := make([]byte, 512)
	for {
		n, addr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if s.silent {
			continue
		}
		resp, err := s.buildResponse(buf[:n])
		if err != nil {
			continue
		}
		_, _ = s.conn.WriteToUDP(resp, addr)
	}
}

func (s *fakeDNSServer) buildResponse(query []byte) ([]byte, error) {
	if len(query) < 12 {
		return nil, errBadQuery
	}
	id := binary.BigEndian.Uint16(query[0:2])
	qd := binary.BigEndian.Uint16(query[4:6])
	if qd != 1 {
		return nil, errBadQuery
	}

	// 找到问题区结尾，拿到 qtype
	offset := 12
	for {
		if offset >= len(query) {
			return nil, errBadQuery
		}
		l := int(query[offset])
		if l == 0 {
			offset++
			break
		}
		offset += 1 + l
	}
	if offset+4 > len(query) {
		return nil, errBadQuery
	}
	qtype := binary.BigEndian.Uint16(query[offset : offset+2])
	question := query[12 : offset+4]

	answers := s.records[qtype]
	flags := uint16(0x8180) // QR + RD + RA
	flags |= s.rcode
	if s.truncate {
		flags |= 0x0200
	}
	if s.rcode != 0 {
		answers = nil
	}

	resp := make([]byte, 12, 12+len(question)+len(answers)*16)
	binary.BigEndian.PutUint16(resp[0:2], id)
	binary.BigEndian.PutUint16(resp[2:4], flags)
	binary.BigEndian.PutUint16(resp[4:6], 1)
	binary.BigEndian.PutUint16(resp[6:8], uint16(len(answers)))
	resp = append(resp, question...)

	for _, value := range answers {
		// 用压缩指针指向问题名
		resp = append(resp, 0xC0, 0x0C)
		resp = append(resp, byte(qtype>>8), byte(qtype), 0, 1, 0, 0, 0, 60)
		header := make([]byte, 2)
		var rdata []byte
		switch qtype {
		case TypeA:
			ip := net.ParseIP(value).To4()
			rdata = ip
		case TypeAAAA:
			rdata = net.ParseIP(value).To16()
		case TypeCNAME:
			rdata = encodeName(value)
		case TypeTXT:
			rdata = encodeTXT(value)
		case TypeMX:
			rdata = encodeMX(value)
		case TypeSRV:
			rdata = encodeSRV(value)
		}
		binary.BigEndian.PutUint16(header, uint16(len(rdata)))
		resp = append(resp, header...)
		resp = append(resp, rdata...)
	}
	return resp, nil
}

func encodeName(name string) []byte {
	out := make([]byte, 0, len(name)+2)
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		out = append(out, byte(len(label)))
		out = append(out, label...)
	}
	return append(out, 0)
}

func encodeTXT(value string) []byte {
	out := make([]byte, 0, len(value)+1)
	for len(value) > 255 {
		out = append(out, 255)
		out = append(out, value[:255]...)
		value = value[255:]
	}
	out = append(out, byte(len(value)))
	return append(out, value...)
}

func encodeMX(value string) []byte {
	parts := strings.SplitN(strings.TrimSpace(value), " ", 2)
	if len(parts) != 2 {
		return nil
	}
	pref, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil
	}
	out := make([]byte, 2)
	binary.BigEndian.PutUint16(out, uint16(pref))
	return append(out, encodeName(parts[1])...)
}

func encodeSRV(value string) []byte {
	parts := strings.SplitN(strings.TrimSpace(value), " ", 4)
	if len(parts) != 4 {
		return nil
	}
	out := make([]byte, 6)
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return nil
		}
		binary.BigEndian.PutUint16(out[i*2:i*2+2], uint16(n))
	}
	return append(out, encodeName(parts[3])...)
}

var errBadQuery = errBadQueryError{}

type errBadQueryError struct{}

func (errBadQueryError) Error() string { return "bad query" }

func TestQueryAndResolve(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{
		TypeA:     {"1.2.3.4"},
		TypeAAAA:  {"240e::1"},
		TypeCNAME: {"alias.example.com"},
	})

	client := NewClient(time.Second)
	res, err := client.Query(context.Background(), srv.addr(), "www.example.com", TypeA)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusOK || len(res.A) != 1 || res.A[0] != "1.2.3.4" {
		t.Fatalf("A 记录解析异常: %+v", res)
	}
	if res.Ms < 0 {
		t.Fatalf("耗时异常: %d", res.Ms)
	}

	merged := client.Resolve(context.Background(), srv.addr(), "测试", "www.example.com")
	if merged.Status != StatusOK {
		t.Fatalf("合并结果异常: %+v", merged)
	}
	if len(merged.A) != 1 || len(merged.AAAA) != 1 || len(merged.CNAME) != 1 {
		t.Fatalf("A/AAAA/CNAME 合并异常: %+v", merged)
	}
	if merged.CNAME[0] != "alias.example.com" {
		t.Fatalf("CNAME 值异常: %+v", merged.CNAME)
	}
}

func TestQueryTXT(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{
		TypeTXT: {"v=spf1 a:mail.example.com -all"},
	})
	client := NewClient(time.Second)
	res, err := client.Query(context.Background(), srv.addr(), "example.com", TypeTXT)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Answers) != 1 {
		t.Fatalf("TXT 数量异常: %+v", res)
	}
	ans := res.Answers[0]
	if ans.Value != "v=spf1 a:mail.example.com -all" || len(ans.Strings) != 1 {
		t.Fatalf("TXT 解析异常: %+v", ans)
	}
}

func TestQueryMX(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{
		TypeMX: {"10 mail.example.com"},
	})
	client := NewClient(time.Second)
	res, err := client.Query(context.Background(), srv.addr(), "example.com", TypeMX)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Answers) != 1 {
		t.Fatalf("MX 数量异常: %+v", res)
	}
	ans := res.Answers[0]
	if ans.Preference != 10 || ans.Target != "mail.example.com" {
		t.Fatalf("MX 解析异常: %+v", ans)
	}
}

func TestQuerySRV(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{
		TypeSRV: {"1 2 443 sip.example.com"},
	})
	client := NewClient(time.Second)
	res, err := client.Query(context.Background(), srv.addr(), "_sip._tcp.example.com", TypeSRV)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Answers) != 1 {
		t.Fatalf("SRV 数量异常: %+v", res)
	}
	ans := res.Answers[0]
	if ans.Priority != 1 || ans.Weight != 2 || ans.Port != 443 || ans.Target != "sip.example.com" {
		t.Fatalf("SRV 解析异常: %+v", ans)
	}
}

func TestQueryTimeout(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{TypeA: {"1.2.3.4"}})
	srv.silent = true

	client := NewClient(200 * time.Millisecond)
	start := time.Now()
	res, err := client.Query(context.Background(), srv.addr(), "www.example.com", TypeA)
	if err == nil {
		t.Fatal("无应答应返回错误")
	}
	if res == nil || res.Status != StatusTimeout {
		t.Fatalf("应标记为超时: %+v", res)
	}
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Fatalf("超时未生效: %v", elapsed)
	}
}

func TestQueryNXDOMAIN(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{TypeA: {"1.2.3.4"}})
	srv.rcode = 3

	client := NewClient(time.Second)
	res, err := client.Query(context.Background(), srv.addr(), "nope.example.com", TypeA)
	if err == nil {
		t.Fatal("NXDOMAIN 应返回错误")
	}
	if !strings.Contains(err.Error(), "NXDOMAIN") {
		t.Fatalf("错误信息应包含 NXDOMAIN: %v", err)
	}
	if res == nil || res.Status != StatusError {
		t.Fatalf("状态异常: %+v", res)
	}
}

func TestResolveAllFail(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{})
	srv.silent = true

	client := NewClient(200 * time.Millisecond)
	res := client.Resolve(context.Background(), srv.addr(), "测试", "www.example.com")
	if res.Status != StatusError && res.Status != StatusTimeout {
		t.Fatalf("全部失败应标记错误: %+v", res)
	}
	if res.Message == "" {
		t.Fatalf("失败应有原因: %+v", res)
	}
}

func TestResolveCNAMEOnly(t *testing.T) {
	srv := startFakeDNS(t, map[uint16][]string{TypeCNAME: {"alias.example.com"}})
	client := NewClient(500 * time.Millisecond)
	res := client.Resolve(context.Background(), srv.addr(), "测试", "www.example.com")
	if res.Status != StatusError {
		t.Fatalf("只有 CNAME 时应提示没有 A/AAAA: %+v", res)
	}
	if !strings.Contains(res.Message, "CNAME") {
		t.Fatalf("提示信息异常: %q", res.Message)
	}
}

func TestLoadServers(t *testing.T) {
	servers, warnings := LoadServers()
	if len(servers) == 0 {
		t.Fatal("默认服务器列表为空")
	}
	for _, s := range servers {
		if s.IP == "" || s.Provider == "" {
			t.Fatalf("服务器项不完整: %+v", s)
		}
	}
	_ = warnings
}

func TestParseServer(t *testing.T) {
	cases := []struct {
		in       string
		ip       string
		provider string
		bad      bool
	}{
		{"223.5.5.5", "223.5.5.5", "自定义DNS", false},
		{"223.5.5.5|阿里云", "223.5.5.5", "阿里云", false},
		{" 1.1.1.1 | Cloudflare ", "1.1.1.1", "Cloudflare", false},
		{"127.0.0.1:5353|自建", "127.0.0.1:5353", "自建", false},
		{"not-an-ip", "", "", true},
		{"", "", "", true},
	}
	for _, c := range cases {
		s, err := parseServer(c.in)
		if c.bad {
			if err == nil {
				t.Fatalf("%q 应解析失败", c.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q 解析失败: %v", c.in, err)
		}
		if s.IP != c.ip || s.Provider != c.provider {
			t.Fatalf("%q -> %+v", c.in, s)
		}
	}
}

func TestBuildQueryRejectsBadName(t *testing.T) {
	if _, err := buildQuery(1, "a..b", TypeA); err == nil {
		t.Fatal("空标签应报错")
	}
	if _, err := buildQuery(1, strings.Repeat("a", 64)+".com", TypeA); err == nil {
		t.Fatal("超长标签应报错")
	}
}
