package handler

import (
	"sort"
	"testing"
	"time"

	"website-monitor/master/porttask"
	"website-monitor/monitor/portscan"
)

func TestSplitPorts(t *testing.T) {
	ports := []int{80, 81, 82, 83, 84}
	subs := splitPorts(ports, 2)
	if len(subs) != 2 || len(subs[0]) != 3 || len(subs[1]) != 2 {
		t.Fatalf("切片不均衡: %+v", subs)
	}
	if subs[0][0] != 80 || subs[0][2] != 84 || subs[1][0] != 81 {
		t.Fatalf("切片内容异常: %+v", subs)
	}

	if got := splitPorts(ports, 0); got != nil {
		t.Fatalf("0 节点应返回 nil: %+v", got)
	}
}

func TestMergePortResults(t *testing.T) {
	merged := &portscan.Result{Ports: make([]*portscan.PortResult, 0)}
	r1 := &portscan.Result{
		Host: "a.com", Protocol: "tcp",
		Ports: []*portscan.PortResult{
			{Port: 80, State: portscan.StateOpen},
			{Port: 81, State: portscan.StateClosed},
		},
		Open: 1, Closed: 1, Probes: 2,
	}
	r2 := &portscan.Result{
		Host: "a.com", Protocol: "tcp",
		Ports: []*portscan.PortResult{
			{Port: 82, State: portscan.StateFiltered},
			{Port: 83, State: portscan.StateError},
		},
		Filtered: 1, ErrorCount: 1, Probes: 2,
	}
	mergePortResults(merged, r1, "p1")
	mergePortResults(merged, r2, "p2")

	if merged.Open != 1 || merged.Closed != 1 || merged.Filtered != 1 || merged.ErrorCount != 1 || merged.Probes != 4 {
		t.Fatalf("汇总计数异常: %+v", merged)
	}
	if merged.Host != "a.com" || merged.Protocol != "tcp" {
		t.Fatalf("汇总元信息异常: %+v", merged)
	}
	sort.Slice(merged.Ports, func(i, j int) bool { return merged.Ports[i].Port < merged.Ports[j].Port })
	for i, p := range merged.Ports {
		wantNode := "p1"
		if i >= 2 {
			wantNode = "p2"
		}
		if p.Node != wantNode {
			t.Fatalf("端口 %d 来源节点=%q want %q", p.Port, p.Node, wantNode)
		}
	}
}

func TestBuildMultiScanStatus(t *testing.T) {
	cfg := &portscan.Config{Host: "10.0.0.1", Protocol: portscan.ProtocolTCP, TimeoutMs: 500, Concurrency: 2}
	cfg1 := *cfg
	cfg1.Ports = []int{80, 81}
	cfg2 := *cfg
	cfg2.Ports = []int{82, 83}

	task1 := portScanTasks.Create("p1", &cfg1)
	task2 := portScanTasks.Create("p2", &cfg2)

	res1 := &portscan.Result{
		Host: "10.0.0.1", Protocol: "tcp", ResolvedIP: "10.0.0.1",
		Ports: []*portscan.PortResult{
			{Port: 80, State: portscan.StateOpen},
			{Port: 81, State: portscan.StateClosed},
		},
		Open: 1, Closed: 1, Probes: 2, DurationMs: 200,
	}
	if _, err := portScanTasks.Complete(task1.ID, "p1", res1); err != nil {
		t.Fatal(err)
	}

	group := &multiScanGroup{
		ID: "group-test", Host: "10.0.0.1", Protocol: "tcp",
		Monitors: []string{"p1", "p2"}, TaskIDs: []string{task1.ID, task2.ID},
		Created: time.Now().UnixMilli(),
	}

	// p2 还在跑：父任务 pending，汇总里只有已完成的 p1
	out := buildMultiScanStatus(group)
	if out["status"] != porttask.StatusPending || out["doneNodes"] != 1 || out["totalNodes"] != 2 {
		t.Fatalf("pending 汇总异常: %+v", out)
	}
	res, _ := out["result"].(*portscan.Result)
	if res == nil || len(res.Ports) != 2 {
		t.Fatalf("pending 汇总结果异常: %+v", res)
	}

	// p2 完成：父任务 done，合并结果包含两个节点
	res2 := &portscan.Result{
		Host: "10.0.0.1", Protocol: "tcp", ResolvedIP: "10.0.0.1",
		Ports: []*portscan.PortResult{
			{Port: 82, State: portscan.StateOpen},
			{Port: 83, State: portscan.StateFiltered},
		},
		Open: 1, Filtered: 1, Probes: 2, DurationMs: 300,
	}
	if _, err := portScanTasks.Complete(task2.ID, "p2", res2); err != nil {
		t.Fatal(err)
	}
	out = buildMultiScanStatus(group)
	if out["status"] != porttask.StatusDone || out["doneNodes"] != 2 {
		t.Fatalf("done 汇总异常: %+v", out)
	}
	res, _ = out["result"].(*portscan.Result)
	if res == nil || len(res.Ports) != 4 || res.Open != 2 || res.Closed != 1 || res.Filtered != 1 {
		t.Fatalf("合并结果异常: %+v", res)
	}
	if res.ResolvedIP != "10.0.0.1" {
		t.Fatalf("解析 IP 汇总异常: %q", res.ResolvedIP)
	}
}

func TestBuildMultiScanStatusPartialFailure(t *testing.T) {
	cfg := &portscan.Config{Host: "10.0.0.1", Protocol: portscan.ProtocolTCP, TimeoutMs: 500, Concurrency: 1}
	cfg1 := *cfg
	cfg1.Ports = []int{80}
	cfg2 := *cfg
	cfg2.Ports = []int{81}
	t1 := portScanTasks.Create("p1", &cfg1)
	t2 := portScanTasks.Create("p2", &cfg2)

	if _, err := portScanTasks.Complete(t1.ID, "p1", &portscan.Result{
		Host: "10.0.0.1", Protocol: "tcp",
		Ports: []*portscan.PortResult{{Port: 80, State: portscan.StateOpen}},
		Open:  1, Probes: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := portScanTasks.Complete(t2.ID, "p2", &portscan.Result{Error: "域名解析失败"}); err != nil {
		t.Fatal(err)
	}

	g := &multiScanGroup{
		ID: "group-partial", Host: "10.0.0.1", Protocol: "tcp",
		Monitors: []string{"p1", "p2"}, TaskIDs: []string{t1.ID, t2.ID},
		Created: time.Now().UnixMilli(),
	}
	out := buildMultiScanStatus(g)
	if out["status"] != porttask.StatusDone || out["doneNodes"] != 2 {
		t.Fatalf("部分失败应为 done: %+v", out)
	}
	// 至少有一个节点成功时仍返回汇总结果
	if res, _ := out["result"].(*portscan.Result); res == nil || len(res.Ports) != 1 {
		t.Fatalf("部分失败汇总异常: %+v", res)
	}
}

func TestParsePortScanParamMultiMonitors(t *testing.T) {
	param, _, err := parsePortScanParam(newGinCtx(t,
		`{"host":"10.0.0.1","ports":"80","monitors":["p1"," p2 ","p1",""]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(param.Monitors) != 2 || param.Monitor != "" {
		t.Fatalf("多探针参数解析异常: monitor=%q monitors=%v", param.Monitor, param.Monitors)
	}

	// 只选一个探针时退化成单节点
	param, _, err = parsePortScanParam(newGinCtx(t,
		`{"host":"10.0.0.1","ports":"80","monitors":["p1"]}`))
	if err != nil || param.Monitor != "p1" || len(param.Monitors) != 0 {
		t.Fatalf("单探针退化异常: %+v err=%v", param, err)
	}
}
