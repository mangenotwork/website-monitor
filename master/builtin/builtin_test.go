package builtin

import (
	"testing"

	monitorBusiness "website-monitor/monitor/business"
)

func testSite(rate int64) *monitorBusiness.WebsiteItem {
	return &monitorBusiness.WebsiteItem{Website: &monitorBusiness.Website{
		HostID:      "h1",
		MonitorRate: rate,
	}}
}

func testView(now int64, online []string, reports map[string]int64) probeView {
	return probeView{
		online: func() []string { return online },
		lastReport: func(hostID, probe string) int64 {
			return reports[probe]
		},
		now: func() int64 { return now },
	}
}

// 站点不再按探针分派：内置探针只在「没有外部探针在真正上报该站点」时接管。
func TestMonitorEnabledForOnlyYieldsToWorkingProbe(t *testing.T) {
	const now = int64(1_000_000)

	cases := []struct {
		name    string
		reports map[string]int64
		online  []string
		want    bool
	}{
		// 外部探针在线但从未上报：内置探针必须接管
		{"外部探针空闲", nil, []string{"builtin", "node2", "node3"}, true},
		// 外部探针正常上报：内置探针让出
		{"外部探针工作中", map[string]int64{"node2": now - 10}, []string{"builtin", "node2", "node3"}, false},
		// 上报已过期（探针卡死/没拉到配置）：内置探针恢复
		{"外部探针上报过期", map[string]int64{"node2": now - 86400}, []string{"builtin", "node2", "node3"}, true},
		// 任一外部探针在工作即让出（不再区分是否“被指派”）
		{"多个探针中有一个在工作", map[string]int64{"node2": now - 5, "node3": 0}, []string{"builtin", "node2", "node3"}, false},
		{"第三个探针在工作", map[string]int64{"node3": now - 5}, []string{"builtin", "node2", "node3"}, false},
		// 没有外部探针在线：内置探针始终接管
		{"只有内置探针", nil, []string{"builtin"}, true},
		// 在线列表里只有内置探针自己，即便有内置探针的历史上报也不算外部探针
		{"只剩内置探针且自己有上报", map[string]int64{"内置探针": now - 5}, []string{"builtin"}, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			view := testView(now, c.online, c.reports)
			if got := monitorEnabledFor(testSite(15), view); got != c.want {
				t.Fatalf("monitorEnabledFor=%v want %v（reports=%v online=%v）", got, c.want, c.reports, c.online)
			}
		})
	}
}

func TestMonitorEnabledForNilItem(t *testing.T) {
	if got := monitorEnabledFor(nil, testView(100, nil, nil)); !got {
		t.Fatal("没有站点配置时应交给默认逻辑")
	}
}

func TestProbeFreshSeconds(t *testing.T) {
	// 与 dao.SiteState 的过期窗口保持一致：rate*2+30，最小 60
	cases := []struct {
		rate int64
		want int64
	}{
		{5, 60},
		{15, 60},
		{60, 150},
		{120, 270},
		{0, 60},
	}
	for _, c := range cases {
		if got := probeFreshSeconds(c.rate); got != c.want {
			t.Errorf("probeFreshSeconds(%d)=%d want %d", c.rate, got, c.want)
		}
	}
}
