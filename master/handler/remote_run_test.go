package handler

import (
	"encoding/json"
	"testing"
	"time"

	"website-monitor/master/runtask"
	"website-monitor/monitor/pentestmodel"
	"website-monitor/monitor/stressmodel"
)

func TestSplitStressConfig(t *testing.T) {
	cfg := &stressmodel.Config{URL: "https://a.com", Concurrency: 30, QPS: 300, MaxRequests: 3000, DurationSec: 10}
	sub := splitStressConfig(cfg, 3)
	if sub.Concurrency != 10 || sub.QPS != 100 || sub.MaxRequests != 1000 {
		t.Fatalf("分摊结果异常: %+v", sub)
	}
	if sub.URL != cfg.URL || sub.DurationSec != cfg.DurationSec {
		t.Fatalf("其余参数应保持不变: %+v", sub)
	}

	// 并发小于节点数时每节点至少 1
	sub = splitStressConfig(&stressmodel.Config{Concurrency: 2, QPS: 2, MaxRequests: 2}, 5)
	if sub.Concurrency != 1 || sub.QPS != 1 || sub.MaxRequests != 1 {
		t.Fatalf("下限保护异常: %+v", sub)
	}

	// 0 表示不限，不能被改写成 1
	sub = splitStressConfig(&stressmodel.Config{Concurrency: 10, QPS: 0, MaxRequests: 0}, 2)
	if sub.QPS != 0 || sub.MaxRequests != 0 || sub.Concurrency != 5 {
		t.Fatalf("不限值被改动: %+v", sub)
	}
}

func TestMergeStressMetrics(t *testing.T) {
	dst := &stressmodel.Metrics{
		StatusCodes: map[int]int64{},
		ErrorTypes:  map[string]int64{},
	}
	n1 := &stressmodel.Metrics{
		Total: 100, Success: 90, Failed: 10, Errors: 0, Bytes: 1000, RPS: 10,
		Latency:     stressmodel.Latency{MinMs: 5, MaxMs: 200, AvgMs: 100, P95Ms: 180},
		StatusCodes: map[int]int64{200: 90, 404: 10},
		ErrorTypes:  map[string]int64{},
		Timeline:    []*stressmodel.Window{{Second: 0, Total: 10, AvgMs: 80, RPS: 10}},
	}
	n2 := &stressmodel.Metrics{
		Total: 50, Success: 40, Failed: 5, Errors: 5, Bytes: 500, RPS: 5,
		Latency:     stressmodel.Latency{MinMs: 8, MaxMs: 300, AvgMs: 200, P95Ms: 260},
		StatusCodes: map[int]int64{200: 40, 500: 5},
		ErrorTypes:  map[string]int64{"timeout": 5},
		ErrorLogs:   []*stressmodel.ErrorSample{{Type: "timeout", Msg: "ctx deadline", Count: 5}},
		Timeline:    []*stressmodel.Window{{Second: 0, Total: 5, AvgMs: 160, RPS: 5}, {Second: 1, Total: 2, AvgMs: 50, RPS: 2}},
	}
	mergeStressMetrics(dst, n1)
	mergeStressMetrics(dst, n2)

	if dst.Total != 150 || dst.Success != 130 || dst.Failed != 15 || dst.Errors != 5 || dst.Bytes != 1500 {
		t.Fatalf("计数合并异常: %+v", dst)
	}
	if dst.RPS != 15 {
		t.Fatalf("RPS 应累加: %v", dst.RPS)
	}
	// 加权平均：(100*100 + 200*50)/150
	if got := dst.Latency.AvgMs; got < 133 || got > 134 {
		t.Fatalf("平均耗时未加权: %v", got)
	}
	if dst.Latency.MinMs != 5 || dst.Latency.MaxMs != 300 || dst.Latency.P95Ms != 260 {
		t.Fatalf("极值/分位合并异常: %+v", dst.Latency)
	}
	if dst.StatusCodes[200] != 130 || dst.StatusCodes[404] != 10 || dst.StatusCodes[500] != 5 {
		t.Fatalf("状态码合并异常: %+v", dst.StatusCodes)
	}
	if dst.ErrorTypes["timeout"] != 5 || len(dst.ErrorLogs) != 1 {
		t.Fatalf("错误合并异常: %+v %+v", dst.ErrorTypes, dst.ErrorLogs)
	}
	if len(dst.Timeline) != 2 || dst.Timeline[0].Total != 15 || dst.Timeline[1].Total != 2 {
		t.Fatalf("时间轴合并异常: %+v", dst.Timeline)
	}
}

// 多探针压测：全部节点完成前 pending，全部完成后汇总并落库一次。
func TestStressRemoteStatus(t *testing.T) {
	cfg := &stressmodel.Config{URL: "http://a.com", Concurrency: 4, DurationSec: 2}
	group := &stressRemote{
		ID:      runtask.NewID(runtask.KindStress),
		Config:  cfg,
		Created: time.Now().UnixMilli(),
		Nodes:   []string{"p1", "p2"},
	}
	ttl := 10 * time.Minute
	for _, node := range group.Nodes {
		sub := splitStressConfig(cfg, 2)
		task := stressRemoteTasks.Create(runtask.KindStress, node, sub, ttl)
		group.Tasks = append(group.Tasks, task.ID)
	}
	saveStressRemote(group)

	// 只回传一个节点 → running
	run1 := &stressmodel.Run{
		Status: stressmodel.StressStatusFinished, StartAt: group.Created, EndAt: group.Created + 2000,
		Metrics: &stressmodel.Metrics{Total: 100, Success: 100, RPS: 50, StatusCodes: map[int]int64{200: 100}},
	}
	raw1, _ := json.Marshal(run1)
	if _, err := stressRemoteTasks.Complete(group.Tasks[0], "p1", raw1); err != nil {
		t.Fatal(err)
	}
	prog, ok := stressRemoteStatus(group.ID)
	if !ok || prog.Status != stressmodel.StressStatusRunning || prog.Done {
		t.Fatalf("部分完成应为 running: %+v", prog)
	}
	if prog.Metrics.Total != 100 {
		t.Fatalf("已完成节点的指标应可见: %+v", prog.Metrics)
	}

	// 两个都回传 → finished + 汇总
	raw2, _ := json.Marshal(&stressmodel.Run{
		Status: stressmodel.StressStatusFinished, StartAt: group.Created, EndAt: group.Created + 2500,
		Metrics: &stressmodel.Metrics{
			Total: 120, Success: 110, Failed: 10, RPS: 60,
			StatusCodes: map[int]int64{200: 110, 500: 10},
			Latency:     stressmodel.Latency{AvgMs: 90, MaxMs: 500},
		},
	})
	if _, err := stressRemoteTasks.Complete(group.Tasks[1], "p2", raw2); err != nil {
		t.Fatal(err)
	}
	prog, _ = stressRemoteStatus(group.ID)
	if prog.Status != stressmodel.StressStatusFinished || !prog.Done {
		t.Fatalf("全部完成应为 finished: %+v", prog)
	}
	if prog.Metrics.Total != 220 || prog.Metrics.Success != 210 || prog.Metrics.StatusCodes[200] != 210 {
		t.Fatalf("汇总指标异常: %+v", prog.Metrics)
	}
}

func TestSplitPenChecks(t *testing.T) {
	checks := []string{"sqli", "xss", "paths", "headers", "cors", "methods"}
	subs := splitPenChecks(checks, 3)
	if len(subs) != 3 {
		t.Fatalf("切片数异常: %d", len(subs))
	}
	joined := append(append(append([]string{}, subs[0]...), subs[1]...), subs[2]...)
	for _, c := range checks {
		found := false
		for _, v := range joined {
			if v == c {
				found = true
			}
		}
		if !found {
			t.Fatalf("检查项 %s 未被分配", c)
		}
	}
	// 检查项少于节点数时，多余节点分不到
	if got := splitPenChecks([]string{"sqli"}, 3); len(got[1]) != 0 || len(got[2]) != 0 {
		t.Fatalf("多余节点应分不到检查项: %+v", got)
	}
}

func TestDedupeFindings(t *testing.T) {
	list := []*pentestmodel.Finding{
		{Title: "反射型 XSS", URL: "https://a.com/x?q=1", Parameter: "q", Category: "xss", Severity: "high", Node: "p1"},
		{Title: "反射型 XSS", URL: "https://a.com/x?q=1", Parameter: "q", Category: "xss", Severity: "high", Node: "p2"},
		{Title: "缺少 HSTS", URL: "https://a.com", Category: "header", Severity: "low", Node: "p1"},
	}
	out := dedupeFindings(list)
	if len(out) != 2 {
		t.Fatalf("去重后条数=%d want 2", len(out))
	}
	if out[0].Severity != "high" {
		t.Fatalf("应按风险排序: %+v", out[0])
	}
	if out[0].Node != "p1" {
		t.Fatalf("保留首条来源节点: %+v", out[0])
	}
}

func TestPenRemoteStatusMergesFindings(t *testing.T) {
	cfg := &pentestmodel.Config{URL: "https://a.com/x?q=1", Checks: []string{"sqli", "headers"}, MaxRequests: 100}
	group := &penRemote{
		ID:      runtask.NewID(runtask.KindPenTest),
		Config:  cfg,
		Created: time.Now().UnixMilli(),
		Nodes:   []string{"p1", "p2"},
	}
	subs := splitPenChecks(cfg.Checks, 2)
	for i, node := range group.Nodes {
		sub := *cfg
		sub.Checks = subs[i]
		task := penRemoteTasks.Create(runtask.KindPenTest, node, sub, 10*time.Minute)
		group.Tasks = append(group.Tasks, task.ID)
	}
	savePenRemote(group)

	// p1 完成，p2 失败
	rep1, _ := json.Marshal(&pentestmodel.Report{
		Status:  pentestmodel.PenTestStatusFinished,
		Summary: &pentestmodel.Summary{Requests: 20},
		Findings: []*pentestmodel.Finding{
			{Title: "反射型 XSS", URL: cfg.URL, Parameter: "q", Category: "xss", Severity: "high"},
		},
	})
	if _, err := penRemoteTasks.Complete(group.Tasks[0], "p1", rep1); err != nil {
		t.Fatal(err)
	}
	rep2, _ := json.Marshal(&pentestmodel.Report{Status: pentestmodel.PenTestStatusError, Error: "目标不可达"})
	if _, err := penRemoteTasks.Complete(group.Tasks[1], "p2", rep2); err != nil {
		t.Fatal(err)
	}

	prog, ok := penRemoteStatus(group.ID)
	if !ok || !prog.Done {
		t.Fatalf("全部结束后应 done: %+v", prog)
	}
	if prog.Status != pentestmodel.PenTestStatusFinished {
		t.Fatalf("部分节点成功应视为完成: %+v", prog.Status)
	}
	if len(prog.Findings) != 1 || prog.Findings[0].Node != "p1" {
		t.Fatalf("发现合并且标注来源异常: %+v", prog.Findings)
	}
	if prog.Summary.High != 1 || prog.Summary.Total != 1 {
		t.Fatalf("汇总统计异常: %+v", prog.Summary)
	}
	if prog.Error == "" {
		t.Fatal("失败节点应记录错误信息")
	}
}
