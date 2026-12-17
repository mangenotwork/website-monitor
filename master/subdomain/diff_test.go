package subdomain

import (
	"testing"

	"website-monitor/master/entity"
)

func TestBuildDiff(t *testing.T) {
	base := &entity.SubdomainTask{
		ID: "base", Root: "example.com", CreatedAt: 100, Status: entity.SubdomainStatusDone,
		Hosts: []*entity.SubdomainHost{
			{Host: "a.example.com", State: entity.SubdomainStateAlive, Confidence: 70, HTTP: &entity.SubdomainHTTPInfo{Code: 500}},
			{Host: "b.example.com", State: entity.SubdomainStateDNSOnly, Confidence: 60},
			{Host: "gone.example.com", State: entity.SubdomainStateDNSOnly, Confidence: 40},
		},
	}
	cur := &entity.SubdomainTask{
		ID: "cur", Root: "example.com", CreatedAt: 200, Status: entity.SubdomainStatusDone,
		Hosts: []*entity.SubdomainHost{
			{Host: "a.example.com", State: entity.SubdomainStateAlive, Confidence: 85, HTTP: &entity.SubdomainHTTPInfo{Code: 200}},
			{Host: "b.example.com", State: entity.SubdomainStateDNSOnly, Confidence: 60},
			{Host: "new.example.com", State: entity.SubdomainStateAlive, Confidence: 90},
		},
	}

	diff := BuildDiff(cur, base)
	if diff.TaskID != "cur" || diff.BaseTaskID != "base" || diff.BaseCreatedAt != 100 {
		t.Fatalf("diff 元信息异常: %+v", diff)
	}
	if diff.Counts.Added != 1 || len(diff.Added) != 1 || diff.Added[0].Host != "new.example.com" {
		t.Fatalf("新增异常: %+v", diff.Added)
	}
	if diff.Counts.Removed != 1 || len(diff.Removed) != 1 || diff.Removed[0].Host != "gone.example.com" {
		t.Fatalf("消失异常: %+v", diff.Removed)
	}
	if diff.Counts.Changed != 1 || len(diff.Changed) != 1 || diff.Changed[0].Host != "a.example.com" {
		t.Fatalf("变化异常: %+v", diff.Changed)
	}
	if len(diff.Changed[0].Fields) != 2 {
		t.Fatalf("变化字段异常: %+v", diff.Changed[0].Fields)
	}

	// 同一任务对比自己应为空。
	empty := BuildDiff(cur, cur)
	if empty.Counts != (entity.SubdomainDiffCounts{}) {
		t.Fatalf("自对比应为空: %+v", empty.Counts)
	}
}
