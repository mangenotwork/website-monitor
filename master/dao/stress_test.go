package dao

import (
	"strconv"
	"testing"

	"website-monitor/master/entity"
)

func newTestStressRun(id string, startAt int64, status string) *entity.StressTestRun {
	return &entity.StressTestRun{
		ID:         id,
		StartAt:    startAt,
		EndAt:      startAt + 1000,
		DurationMs: 1000,
		Status:     status,
		Config: &entity.StressTestConfig{
			URL:          "https://example.com/api",
			Method:       "GET",
			Concurrency:  10,
			DurationSec:  30,
			ExpectStatus: "2xx",
		},
		Metrics: &entity.StressTestMetrics{
			Total:      100,
			Success:    90,
			Failed:     10,
			Errors:     10,
			RPS:        3.33,
			Latency:    entity.StressTestLatency{P95Ms: 120},
			ErrorTypes: map[string]int64{"timeout": 10},
			ErrorLogs: []*entity.StressTestError{
				{At: startAt + 3000, Second: 3, Type: "timeout", Msg: "context deadline exceeded", Count: 10},
			},
		},
	}
}

func TestStressTestRunLifecycle(t *testing.T) {
	cleanup := initAPITestDB(t, "_stress_lifecycle")
	defer cleanup()

	dao := NewStressTest()
	run := newTestStressRun("s1", 1000, entity.StressStatusFinished)
	if err := dao.RunAdd(run); err != nil {
		t.Fatal(err)
	}

	got, err := dao.RunGet("s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Config.URL != run.Config.URL || got.Metrics.Total != 100 || got.Metrics.Latency.P95Ms != 120 {
		t.Fatalf("报告读取异常: %+v", got)
	}
	// 错误明细要随报告持久化，历史报告里也能看到原始错误信息
	if len(got.Metrics.ErrorLogs) != 1 || got.Metrics.ErrorLogs[0].Msg != "context deadline exceeded" ||
		got.Metrics.ErrorLogs[0].Count != 10 {
		t.Fatalf("错误明细未持久化: %+v", got.Metrics.ErrorLogs)
	}

	list, err := dao.RunList(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "s1" || list[0].RPS != 3.33 || list[0].Concurrency != 10 {
		t.Fatalf("摘要列表异常: %+v", list)
	}

	if err := dao.RunDelete("s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := dao.RunGet("s1"); err != ISNULL {
		t.Fatalf("删除后应返回 ISNULL, got=%v", err)
	}

	if err := dao.RunClear(); err != nil {
		t.Fatal(err)
	}
	list, _ = dao.RunList(0)
	if len(list) != 0 {
		t.Fatalf("清空后仍有 %d 条", len(list))
	}
}

func TestStressTestRunRetention(t *testing.T) {
	cleanup := initAPITestDB(t, "_stress_retention")
	defer cleanup()

	dao := NewStressTest()
	for i := 1; i <= 55; i++ {
		run := newTestStressRun("run"+strconv.Itoa(i), int64(1000+i), entity.StressStatusFinished)
		if err := dao.RunAdd(run); err != nil {
			t.Fatal(err)
		}
	}

	list, err := dao.RunList(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != maxStressTestRuns {
		t.Fatalf("保留 %d 条 want %d", len(list), maxStressTestRuns)
	}
	if list[0].ID != "run55" {
		t.Fatalf("最新报告应排第一, got=%s", list[0].ID)
	}
	if _, err := dao.RunGet("run1"); err != ISNULL {
		t.Fatalf("最旧报告应被裁剪, got=%v", err)
	}

	limited, _ := dao.RunList(10)
	if len(limited) != 10 {
		t.Fatalf("limit 未生效: %d", len(limited))
	}
}
