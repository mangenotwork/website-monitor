package builtin

import (
	"testing"

	monitorBusiness "website-monitor/monitor/business"
)

func testSite(probes string, rate int64) *monitorBusiness.WebsiteItem {
	return &monitorBusiness.WebsiteItem{Website: &monitorBusiness.Website{
		HostID:        "h1",
		MonitorProbes: probes,
		MonitorRate:   rate,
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

func TestMonitorEnabledForOnlyYieldsToWorkingProbe(t *testing.T) {
	const now = int64(1_000_000)

	cases := []struct {
		name    string
		probes  string
		reports map[string]int64
		want    bool
	}{
		// 外部探针在线但从未上报：内置探针必须接管
		{"未指定探针且外部探针空闲", "", nil, true},
		// 外部探针正常上报：内置探针让出
		{"未指定探针且外部探针工作中", "", map[string]int64{"node2": now - 10}, false},
		// 上报已过期（探针卡死/没拉到配置）：内置探针恢复
		{"外部探针上报过期", "", map[string]int64{"node2": now - 86400}, true},
		// 显式指定外部探针，但该探针空闲：内置探针兜底
		{"指定外部探针但它空闲", "node2", nil, true},
		{"指定外部探针且它在工作", "node2", map[string]int64{"node2": now - 20}, false},
		// 显式指定内置探针时始终执行
		{"显式指定 builtin", "builtin", map[string]int64{"node2": now}, true},
		{"显式指定内置探针", "内置探针", map[string]int64{"node2": now}, true},
		// 站点只指派给 node2 时，node3 再活跃也不代表这个站点有人监测
		{"其他外部探针在工作但未被指派", "node2", map[string]int64{"node3": now}, true},
		// 指定多个探针，其中一个在工作即让出
		{"多个探针中有一个在工作", "node2,node3", map[string]int64{"node3": now - 5}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			view := testView(now, []string{"builtin", "node2", "node3"}, c.reports)
			if got := monitorEnabledFor(testSite(c.probes, 15), view); got != c.want {
				t.Fatalf("monitorEnabledFor(%q)=%v want %v", c.probes, got, c.want)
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
	if got := probeFreshSeconds(15); got != 60 {
		t.Fatalf("monitorRate=15 时新鲜窗口应为 60s，got=%d", got)
	}
	if got := probeFreshSeconds(300); got != 630 {
		t.Fatalf("monitorRate=300 时新鲜窗口应为 630s，got=%d", got)
	}
}
