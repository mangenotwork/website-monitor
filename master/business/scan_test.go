package business

import (
	"testing"

	"website-monitor/master/entity"
)

func TestScanDue(t *testing.T) {
	now := int64(1_700_000_000)
	site := &entity.Website{HostID: "h1", Created: now - 7200}
	scan := &entity.WebsiteScanCheckUp{ScanRate: 1} // 1 小时
	jitter := scanJitter("h1")

	// 从没扫过、创建已 2 小时 -> 到期
	if !scanDue(site, scan, now) {
		t.Fatal("创建超过周期应到期")
	}

	// 刚扫过 30 分钟 -> 未到期
	scan.LastScan = now - 1800
	if scanDue(site, scan, now) {
		t.Fatal("未到周期不应扫描")
	}

	// 超过一个周期 + 抖动 -> 到期
	scan.LastScan = now - 3600 - jitter - 1
	if !scanDue(site, scan, now) {
		t.Fatal("超过周期应到期")
	}
}

func TestScanJitterStable(t *testing.T) {
	a := scanJitter("host-a")
	b := scanJitter("host-a")
	if a != b {
		t.Fatal("同一 hostID 的抖动应稳定")
	}
	if a < 0 || a >= scanJitterSeconds {
		t.Fatalf("抖动越界: %d", a)
	}

	// 不同站点应尽量分散（不强制唯一，只验证范围）
	for _, h := range []string{"h1", "h2", "h3", "h4", "h5"} {
		j := scanJitter(h)
		if j < 0 || j >= scanJitterSeconds {
			t.Fatalf("抖动越界: %s -> %d", h, j)
		}
	}
}
