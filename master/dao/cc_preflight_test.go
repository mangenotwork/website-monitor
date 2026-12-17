package dao

import (
	"testing"

	"website-monitor/master/entity"
)

func TestCCPreflightCRUD(t *testing.T) {
	cleanup := initWebhookTestDB(t, "_cc_preflight_test")
	defer cleanup()

	d := NewCCPreflight()
	run := &entity.CCPreflightRun{
		ID: "cc-test-1", Status: entity.CCStatusFinished, StartAt: 100, EndAt: 110, DurationMs: 10000,
		Config: &entity.CCPreflightConfig{URL: "https://example.com/", Method: "GET", Concurrency: 5, QPS: 20},
		Metrics: &entity.CCPreflightMetrics{
			Total: 50, Success: 45, Blocked: 5, RPS: 5, Verdict: "触发应用层拦截/限速",
			Latency: entity.CCPreflightLatency{P95Ms: 120}, StatusCodes: map[int]int64{200: 45, 429: 5},
		},
	}
	if err := d.Save(run); err != nil {
		t.Fatal(err)
	}
	list, err := d.List(10)
	if err != nil || len(list) != 1 {
		t.Fatalf("列表异常: %+v err=%v", list, err)
	}
	if list[0].URL != run.Config.URL || list[0].Blocked != 5 || list[0].Verdict != run.Metrics.Verdict {
		t.Fatalf("摘要异常: %+v", list[0])
	}
	got, err := d.Get(run.ID)
	if err != nil || got.Metrics == nil || got.Metrics.Total != 50 {
		t.Fatalf("读取异常: %+v err=%v", got, err)
	}
	if err := d.Delete(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(run.ID); err == nil {
		t.Fatal("删除后不应读到报告")
	}
	if err := d.Clear(); err != nil {
		t.Fatal(err)
	}
}
