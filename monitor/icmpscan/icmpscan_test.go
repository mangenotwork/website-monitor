package icmpscan

import (
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 目标解析：CIDR、区间、单 IP、域名、混合与去重。
func TestParseTargets(t *testing.T) {
	cases := []struct {
		spec    string
		want    int
		wantErr bool
	}{
		{"192.168.1.0/30", 4, false},                 // 4 个地址
		{"10.0.0.1-10.0.0.4", 4, false},              // 区间含首尾
		{"192.168.1.1", 1, false},                    // 单 IP
		{"192.168.1.1,10.0.0.1", 2, false},           // 逗号分隔
		{"192.168.1.1 10.0.0.1\n10.0.0.2", 3, false}, // 空格与换行
		{"192.168.1.1,192.168.1.1", 1, false},        // 去重
		{"192.168.1.0/30,192.168.1.1", 4, false},     // CIDR 内的地址已存在，仍为 4
		{"", 0, true},                                // 空
		{"192.168.1.0/33", 0, true},                  // 非法 CIDR
		{"10.0.0.5-10.0.0.1", 0, true},               // 区间反了
		{"10.0.0.1-abc", 1, false},                   // 不是 IP 区间，按域名处理（解析失败保留条目）
	}
	for _, c := range cases {
		got, err := ParseTargets(c.spec)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseTargets(%q) 应报错，实际 %d 个", c.spec, len(got))
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseTargets(%q) 报错: %v", c.spec, err)
			continue
		}
		if len(got) != c.want {
			t.Errorf("ParseTargets(%q) = %d 个，want %d", c.spec, len(got), c.want)
		}
	}
}

// 超过上限要拒绝，避免一次扫描把探针拖死。
func TestParseTargetsCap(t *testing.T) {
	if _, err := ParseTargets("10.0.0.0/8"); err == nil {
		t.Fatal("超大网段应被拒绝")
	}
	// /20 = 4096，正好在边界内
	if _, err := ParseTargets("10.0.0.0/20"); err != nil {
		t.Fatalf("/20 应允许: %v", err)
	}
	if _, err := ParseTargets("10.0.0.0/19"); err == nil {
		t.Fatal("/19 应超上限被拒绝")
	}
}

func TestEstimateWorstMs(t *testing.T) {
	cfg := &Config{Target: "192.168.1.0/26", TimeoutMs: 1000, Count: 3, Concurrency: 32}
	// 64 个地址 / 32 并发 = 2 批，每批 3 次 * 1000ms = 6s
	if got := EstimateWorstMs(cfg); got != 6000 {
		t.Fatalf("估算=%d want 6000", got)
	}
	if got := EstimateWorstMs(nil); got != 0 {
		t.Fatalf("nil 配置应为 0，实际 %d", got)
	}
}

// 注入假 ping：验证存活/丢包/RTT 聚合与 TTL 取最后一次成功的值。
func TestScanAggregates(t *testing.T) {
	original := pingFn
	t.Cleanup(func() { pingFn = original })

	pingFn = func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		switch ip.String() {
		case "10.0.0.1": // 全部成功
			return []float64{5, 5, 5}, 64, nil
		case "10.0.0.2": // 全部超时
			return nil, 0, timeoutErr{}
		case "10.0.0.3": // 权限错误
			return nil, 0, errors.New("permission denied")
		}
		return nil, 0, timeoutErr{}
	}

	cfg := &Config{Target: "10.0.0.1-10.0.0.3", TimeoutMs: 200, Count: 3, Concurrency: 3}
	res := Scan(cfg)

	if res.Error != "" {
		t.Fatalf("不应整体失败: %s", res.Error)
	}
	if res.Total != 3 {
		t.Fatalf("目标数=%d want 3", res.Total)
	}
	if res.Alive != 1 {
		t.Fatalf("存活=%d want 1", res.Alive)
	}
	if res.Probes != 9 {
		t.Fatalf("探测次数=%d want 9", res.Probes)
	}

	var alive, dead, errHost *HostResult
	for _, h := range res.Hosts {
		switch h.IP {
		case "10.0.0.1":
			alive = h
		case "10.0.0.2":
			dead = h
		case "10.0.0.3":
			errHost = h
		}
	}
	if alive == nil || !alive.Alive || alive.Recv != 3 || alive.LossPct != 0 {
		t.Fatalf("存活目标统计异常: %+v", alive)
	}
	if alive.AvgMs != 5 || alive.MinMs != 5 || alive.MaxMs != 5 || alive.TTL != 64 {
		t.Fatalf("RTT/TTL 聚合异常: %+v", alive)
	}

	if dead == nil || dead.Alive || dead.Recv != 0 || dead.LossPct != 100 {
		t.Fatalf("不可达目标统计异常: %+v", dead)
	}
	if dead.Error != "" {
		t.Fatalf("单纯超时不应记为错误: %+v", dead)
	}

	if errHost == nil || errHost.Error == "" {
		t.Fatalf("权限错误应被记录: %+v", errHost)
	}
	// 超时属于「不可达」，只有权限问题才算错误
	if res.ErrorCount != 1 {
		t.Fatalf("错误数=%d want 1（只有权限问题算错误）", res.ErrorCount)
	}
	if res.Dead != 1 {
		t.Fatalf("不可达数=%d want 1（超时应记为不可达）", res.Dead)
	}
}

// 域名解析失败不应让整批扫描失败，单个条目记 error。
func TestScanUnresolvedHost(t *testing.T) {
	original := pingFn
	t.Cleanup(func() { pingFn = original })
	pingFn = func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		rtts := make([]float64, 0, count)
		for i := 0; i < count; i++ {
			rtts = append(rtts, 5)
		}
		return rtts, 64, nil
	}

	cfg := &Config{
		Target:      "no-such-host-zzz.example.invalid,127.0.0.1",
		TimeoutMs:   200,
		Count:       1,
		Concurrency: 2,
	}
	res := Scan(cfg)
	if res.Error != "" {
		t.Fatalf("不应整体失败: %s", res.Error)
	}
	var unresolved *HostResult
	for _, h := range res.Hosts {
		if h.IP == "" {
			unresolved = h
		}
	}
	if unresolved == nil || unresolved.Alive {
		t.Fatalf("未解析目标应记为失败: %+v", res.Hosts)
	}
}

// 空配置/空目标要给出明确错误。
func TestScanInvalid(t *testing.T) {
	if res := Scan(nil); res.Error == "" {
		t.Fatal("nil 配置应报错")
	}
	if res := Scan(&Config{Target: ""}); res.Error == "" {
		t.Fatal("空目标应报错")
	}
}

// 并发不越界：并发数超过上限时被截断（仍能完成扫描）。
func TestScanClampsConcurrency(t *testing.T) {
	original := pingFn
	t.Cleanup(func() { pingFn = original })
	var inFlight, peak int64
	pingFn = func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			old := atomic.LoadInt64(&peak)
			if cur <= old || atomic.CompareAndSwapInt64(&peak, old, cur) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt64(&inFlight, -1)
		return []float64{1}, 64, nil
	}

	cfg := &Config{Target: "10.1.0.0/28", TimeoutMs: 200, Count: 1, Concurrency: 999}
	res := Scan(cfg)
	if res.Total != 16 {
		t.Fatalf("目标数=%d want 16", res.Total)
	}
	if peak > int64(MaxConcurrency) {
		t.Fatalf("并发峰值 %d 超过上限 %d", peak, MaxConcurrency)
	}
}

// 校验和与回包解析（不依赖真实网络）。
func TestIcmpChecksum(t *testing.T) {
	// 8 字节 ICMP Echo，校验和应为确定值
	msg := []byte{8, 0, 0, 0, 0x57, 0x4D, 0, 1}
	got := icmpChecksum(msg)
	// 把校验和填回去再算一次应为 0（校验和自反性）
	msg[2] = byte(got >> 8)
	msg[3] = byte(got & 0xff)
	if sum := icmpChecksum(msg); sum != 0 {
		t.Fatalf("校验和自反性失败: %#x", sum)
	}
}

func TestParseEchoReply(t *testing.T) {
	payload := []byte(icmpPayload)
	// 构造 20 字节 IP 头 + ICMP Echo Reply
	pkt := make([]byte, 20+8+len(payload))
	pkt[0] = 0x45           // IPv4, IHL=5
	pkt[8] = 57             // TTL
	pkt[20] = icmpEchoReply // type
	binary.BigEndian.PutUint16(pkt[24:26], pingIdent)
	binary.BigEndian.PutUint16(pkt[26:28], 1)
	copy(pkt[28:], payload)

	ttl, ok := parseEchoReply(pkt, pingIdent, 1, payload)
	if !ok || ttl != 57 {
		t.Fatalf("解析失败: ok=%v ttl=%d", ok, ttl)
	}

	// 标识符被系统/NAT 重写时仍要能识别（以序列号 + 载荷为准），
	// 否则部分平台会「一颗都收不到」，表现为整个网段扫不出来。
	if _, ok := parseEchoReply(pkt, 0x1234, 1, payload); !ok {
		t.Fatal("标识符被重写时应按序列号+载荷识别")
	}

	// 序列号必须严格匹配：并发扫描时靠它区分是不是自己的回包
	if _, ok := parseEchoReply(pkt, pingIdent, 2, payload); ok {
		t.Fatal("序列号不匹配应被拒绝")
	}
	// 不是 Echo Reply（例如目标不在线时路由器回的 unreachable）
	pkt[20] = 3 // ICMP destination unreachable
	if _, ok := parseEchoReply(pkt, pingIdent, 1, payload); ok {
		t.Fatal("非 Echo Reply 应被拒绝")
	}
	// 载荷不匹配
	pkt[20] = icmpEchoReply
	pkt[28] = 'X'
	if _, ok := parseEchoReply(pkt, pingIdent, 1, payload); ok {
		t.Fatal("载荷不匹配应被拒绝")
	}
	// 太短
	if _, ok := parseEchoReply([]byte{0x45}, pingIdent, 1, payload); ok {
		t.Fatal("短包应被拒绝")
	}
}

// 带选项的 IP 头（IHL=6）也要能解析。
func TestParseEchoReplyWithOptions(t *testing.T) {
	payload := []byte(nil)
	pkt := make([]byte, 24+8)
	pkt[0] = 0x46 // IHL=6
	pkt[8] = 32
	pkt[24] = icmpEchoReply
	binary.BigEndian.PutUint16(pkt[28:30], pingIdent)
	binary.BigEndian.PutUint16(pkt[30:32], 7)

	ttl, ok := parseEchoReply(pkt, pingIdent, 7, payload)
	if !ok || ttl != 32 {
		t.Fatalf("带选项解析失败: ok=%v ttl=%d", ok, ttl)
	}
}

// timeoutErr 模拟「只是没等到回包」的错误（用于区分不可达与真错误）。
type timeoutErr struct{}

func (timeoutErr) Error() string   { return "read udp: i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// 整批都是「没权限」时，要把原因提到整体错误上：
// 否则界面只显示「0 存活」，用户会以为扫描功能坏了。
func TestScanAllPermissionDenied(t *testing.T) {
	original := pingFn
	t.Cleanup(func() { pingFn = original })
	pingFn = func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		return nil, 0, errors.New("permission denied")
	}

	res := Scan(&Config{Target: "10.9.0.1-10.9.0.3", TimeoutMs: 200, Count: 1, Concurrency: 3})
	if res.Alive != 0 {
		t.Fatalf("不该有存活: %+v", res)
	}
	if res.ErrorCount != 3 {
		t.Fatalf("错误数=%d want 3", res.ErrorCount)
	}
	if res.Error == "" {
		t.Fatal("整批失败必须给出整体错误原因")
	}
	if !strings.Contains(res.Error, "权限") {
		t.Fatalf("整体错误应说明是权限问题: %q", res.Error)
	}
	for _, h := range res.Hosts {
		if h.Error == "" {
			t.Fatalf("权限失败应逐条记录原因: %+v", h)
		}
	}
}

// 只有超时（目标不应答）时，不该报整体错误，也不该算错误。
func TestScanAllTimeoutIsNotError(t *testing.T) {
	original := pingFn
	t.Cleanup(func() { pingFn = original })
	pingFn = func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		return nil, 0, timeoutErr{}
	}

	res := Scan(&Config{Target: "10.9.9.0/30", TimeoutMs: 200, Count: 1, Concurrency: 4})
	if res.Total != 4 {
		t.Fatalf("目标数=%d want 4", res.Total)
	}
	if res.Dead != 4 || res.ErrorCount != 0 {
		t.Fatalf("超时应全部记为不可达: dead=%d error=%d", res.Dead, res.ErrorCount)
	}
	if res.Error != "" {
		t.Fatalf("单纯超时不该有整体错误: %q", res.Error)
	}
}
