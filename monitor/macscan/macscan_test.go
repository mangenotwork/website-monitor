package macscan

import (
	"strings"
	"testing"
)

func TestParseTarget(t *testing.T) {
	// /30 跳过网络地址和广播地址，只剩 2 个可用地址
	label, count, err := ParseTarget("192.168.1.0/30")
	if err != nil || label != "192.168.1.0/30" || count != 2 {
		t.Fatalf("ParseTarget(/30)=%q,%d,%v", label, count, err)
	}
	// /24 共 256 个地址，去掉网络/广播后 254
	if _, count, err = ParseTarget("192.168.1.0/24"); err != nil || count != 254 {
		t.Fatalf("/24 地址数=%d err=%v", count, err)
	}
	if _, count, err = ParseTarget("192.168.1.10"); err != nil || count != 1 {
		t.Fatalf("单 IP 地址数=%d err=%v", count, err)
	}

	bad := []string{"", "not-an-ip", "192.168.1.0/21", "10.0.0.0/8", "fc00::/64", "300.1.1.1"}
	for _, spec := range bad {
		if _, _, err := ParseTarget(spec); err == nil {
			t.Errorf("ParseTarget(%q) 应报错", spec)
		}
	}
}

func TestNormalizeMAC(t *testing.T) {
	cases := map[string]string{
		"aa:bb:cc:dd:ee:ff":  "AA:BB:CC:DD:EE:FF",
		"AA-BB-CC-DD-EE-FF":  "AA:BB:CC:DD:EE:FF",
		"a:b:c:d:e:f":        "0A:0B:0C:0D:0E:0F",
		"AA:BB:CC:DD:EE":     "",
		"GG:BB:CC:DD:EE:FF":  "",
		"":                   "",
		"AA:BB:CC:DD:EE:FF0": "",
	}
	for raw, want := range cases {
		if got := normalizeMAC(raw); got != want {
			t.Errorf("normalizeMAC(%q)=%q want %q", raw, got, want)
		}
	}
}

func TestValidMAC(t *testing.T) {
	cases := map[string]bool{
		"00:11:22:33:44:55": true,
		"FF:FF:FF:FF:FF:FF": false,
		"00:00:00:00:00:00": false,
		"01:00:5E:00:00:01": false, // 组播
		"not-a-mac":         false,
	}
	for raw, want := range cases {
		if got := validMAC(raw); got != want {
			t.Errorf("validMAC(%q)=%v want %v", raw, got, want)
		}
	}
}

func TestParseWindowsARP(t *testing.T) {
	out := `接口: 192.168.1.100 --- 0x8
  Internet 地址         物理地址              类型
  192.168.1.1           00-11-22-33-44-55     动态
  192.168.1.20          aa-bb-cc-dd-ee-ff     动态
  192.168.1.255         ff-ff-ff-ff-ff-ff     静态
  224.0.0.22            01-00-5e-00-00-16     静态
`
	list := parsePairs(out, "")
	if len(list) != 4 {
		t.Fatalf("Windows arp 解析条数=%d want 4: %+v", len(list), list)
	}
	if list[0].IP != "192.168.1.1" || list[0].MAC != "00-11-22-33-44-55" {
		t.Fatalf("Windows arp 首条异常: %+v", list[0])
	}
}

func TestParseProcARP(t *testing.T) {
	out := `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.1      0x1         0x2         aa:bb:cc:dd:ee:ff     *        eth0
192.168.1.2      0x1         0x0         00:00:00:00:00:00     *        eth0
192.168.1.3      0x1         0x2         11:22:33:44:55:66     *        wlan0
`
	list := parseProcARP(out)
	if len(list) != 2 {
		t.Fatalf("/proc/net/arp 解析条数=%d want 2: %+v", len(list), list)
	}
	if list[0].Interface != "eth0" || list[1].Interface != "wlan0" {
		t.Fatalf("设备名解析异常: %+v", list)
	}
}

func TestParseIPNeigh(t *testing.T) {
	out := `192.168.1.1 dev eth0 lladdr 00:11:22:33:44:55 REACHABLE
192.168.1.2 dev eth0  FAILED
192.168.1.3 dev wlan0 lladdr 66:55:44:33:22:11 STALE
`
	list := parseIPNeigh(out)
	if len(list) != 2 || list[0].Interface != "eth0" || list[1].MAC != "66:55:44:33:22:11" {
		t.Fatalf("ip neigh 解析异常: %+v", list)
	}
}

func TestParseDarwinARP(t *testing.T) {
	out := `? (192.168.1.1) at aa:bb:cc:dd:ee:ff on en0 ifscope [ethernet]
? (192.168.1.2) at 0:11:22:33:44:55 on en0 ifscope [ethernet]
? (192.168.1.3) at (incomplete) on en0 ifscope [ethernet]
`
	list := parsePairs(out, "")
	if len(list) != 2 {
		t.Fatalf("macOS arp 解析条数=%d want 2: %+v", len(list), list)
	}
}

func TestEstimateWorstMs(t *testing.T) {
	// /30 剩 2 个地址，并发 2 → 一轮
	if got := EstimateWorstMs(&Config{Target: "192.168.1.0/30", TimeoutMs: 500, Concurrency: 2}); got != 500 {
		t.Fatalf("EstimateWorstMs(/30)=%d want 500", got)
	}
	// /24 254 个地址，并发 64 → 4 轮
	if got := EstimateWorstMs(&Config{Target: "192.168.1.0/24", TimeoutMs: 500, Concurrency: 64}); got != 2000 {
		t.Fatalf("EstimateWorstMs(/24)=%d want 2000", got)
	}
	if got := EstimateWorstMs(nil); got != 0 {
		t.Fatalf("空配置估算应为 0, got=%d", got)
	}
}

func TestScanRejectsTargetOutsideLocalSubnet(t *testing.T) {
	res := Scan(&Config{Target: "203.0.113.0/30", TimeoutMs: 200, Concurrency: 2})
	if res.Error == "" || !strings.Contains(res.Error, "不在执行节点所在局域网") {
		t.Fatalf("外网网段应被拒绝: %+v", res)
	}
}

func TestScanLoopback(t *testing.T) {
	// 127.0.0.1 属于回环网卡的本机网段，扫描应能正常结束（不要求一定有 ARP 条目）
	res := Scan(&Config{Target: "127.0.0.1", TimeoutMs: 200, Concurrency: 2})
	if res.Error != "" {
		t.Fatalf("回环地址扫描不应报错: %s", res.Error)
	}
	if res.Scanned != 1 || len(res.Interfaces) == 0 {
		t.Fatalf("扫描元信息异常: %+v", res)
	}
}
