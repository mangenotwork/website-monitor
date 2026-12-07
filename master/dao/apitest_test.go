package dao

import (
	"os"
	"strconv"
	"testing"

	"website-monitor/master/entity"
)

func initAPITestDB(t *testing.T, name string) func() {
	t.Helper()
	path := "./" + name + ".db"
	_ = os.Remove(path)
	DB.Path = path
	DB.Init()
	return func() {
		DB.Close()
		_ = os.Remove(path)
	}
}

func newTestAPICollection(id, name string) *entity.APITestCollection {
	return &entity.APITestCollection{
		ID:      id,
		Name:    name,
		BaseURL: "https://api.example.com",
		Header:  map[string]string{"X-Env": "test"},
		Variables: []*entity.APITestVariable{
			{Key: "token", Value: "abc", Enable: true},
		},
		Created: 100,
		Updated: 100,
	}
}

func newTestAPICase(colID, id, name string, sort int) *entity.APITestCase {
	return &entity.APITestCase{
		ID:           id,
		CollectionID: colID,
		Name:         name,
		Method:       "GET",
		URL:          "/v1/ping",
		Sort:         sort,
		Created:      int64(100 + sort),
	}
}

func newTestAPIRun(colID, runID string, startAt int64, status string) *entity.APITestRun {
	return &entity.APITestRun{
		ID:             runID,
		CollectionID:   colID,
		CollectionName: "集合",
		Trigger:        entity.APITestTriggerCollection,
		StartAt:        startAt,
		EndAt:          startAt + 1,
		DurationMs:     1000,
		Status:         status,
		Total:          1,
		Passed:         1,
		Cases: []*entity.APITestCaseResult{
			{CaseID: "c1", Name: "用例", Status: status},
		},
	}
}

func TestAPITestCollectionAndCaseLifecycle(t *testing.T) {
	cleanup := initAPITestDB(t, "_apitest_lifecycle")
	defer cleanup()

	dao := NewAPITest()
	col := newTestAPICollection("col1", "订单服务")
	if err := dao.CollectionSave(col); err != nil {
		t.Fatal(err)
	}

	got, err := dao.CollectionGet("col1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "订单服务" || got.BaseURL != "https://api.example.com" {
		t.Fatalf("集合读取异常: %+v", got)
	}

	list, err := dao.CollectionList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "col1" {
		t.Fatalf("集合列表异常: %+v", list)
	}

	// 新增两个用例，集合 CaseCount 应递增
	if err := dao.CaseSave(newTestAPICase("col1", "case1", "创建订单", 1)); err != nil {
		t.Fatal(err)
	}
	if err := dao.CaseSave(newTestAPICase("col1", "case2", "查询订单", 2)); err != nil {
		t.Fatal(err)
	}
	col, err = dao.CollectionGet("col1")
	if err != nil {
		t.Fatal(err)
	}
	if col.CaseCount != 2 {
		t.Fatalf("CaseCount=%d want 2", col.CaseCount)
	}

	// 更新用例不应重复计数
	case1, err := dao.CaseGet("col1", "case1")
	if err != nil {
		t.Fatal(err)
	}
	case1.Name = "创建订单（改）"
	if err := dao.CaseSave(case1); err != nil {
		t.Fatal(err)
	}
	col, _ = dao.CollectionGet("col1")
	if col.CaseCount != 2 {
		t.Fatalf("更新用例后 CaseCount=%d want 2", col.CaseCount)
	}

	cases, err := dao.CaseList("col1")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || cases[0].ID != "case1" || cases[1].ID != "case2" {
		t.Fatalf("用例顺序异常: %+v", cases)
	}

	if err := dao.CaseDelete("col1", "case1"); err != nil {
		t.Fatal(err)
	}
	col, _ = dao.CollectionGet("col1")
	if col.CaseCount != 1 {
		t.Fatalf("删除用例后 CaseCount=%d want 1", col.CaseCount)
	}

	// 不存在的集合不能写入用例
	if err := dao.CaseSave(newTestAPICase("nope", "caseX", "x", 1)); err == nil {
		t.Fatal("不存在的集合写入用例应报错")
	}

	// 编辑集合时即使传入旧的统计快照，也不能把最新 CaseCount/最近摘要覆盖掉
	stale := newTestAPICollection("col1", "订单服务（改）")
	stale.CaseCount = 99
	if err := dao.RunAdd(newTestAPIRun("col1", "r1", 500, entity.APITestPass)); err != nil {
		t.Fatal(err)
	}
	if err := dao.CollectionSave(stale); err != nil {
		t.Fatal(err)
	}
	col, _ = dao.CollectionGet("col1")
	if col.Name != "订单服务（改）" || col.CaseCount != 1 {
		t.Fatalf("编辑集合后统计被旧快照覆盖: %+v", col)
	}
	if col.LastRunID != "r1" || col.Created != 100 {
		t.Fatalf("编辑集合后最近摘要/Created 被覆盖: %+v", col)
	}
}

func TestAPITestCollectionDeleteCascades(t *testing.T) {
	cleanup := initAPITestDB(t, "_apitest_cascade")
	defer cleanup()

	dao := NewAPITest()
	if err := dao.CollectionSave(newTestAPICollection("col1", "集合1")); err != nil {
		t.Fatal(err)
	}
	if err := dao.CollectionSave(newTestAPICollection("col2", "集合2")); err != nil {
		t.Fatal(err)
	}
	if err := dao.CaseSave(newTestAPICase("col1", "c1", "用例1", 1)); err != nil {
		t.Fatal(err)
	}
	if err := dao.CaseSave(newTestAPICase("col2", "c2", "用例2", 1)); err != nil {
		t.Fatal(err)
	}
	if err := dao.RunAdd(newTestAPIRun("col1", "r1", 200, entity.APITestPass)); err != nil {
		t.Fatal(err)
	}

	if err := dao.CollectionDelete("col1"); err != nil {
		t.Fatal(err)
	}
	if _, err := dao.CollectionGet("col1"); err != ISNULL {
		t.Fatalf("集合删除后应返回 ISNULL, got=%v", err)
	}
	if _, err := dao.CaseGet("col1", "c1"); err != ISNULL {
		t.Fatalf("用例应被级联删除, got=%v", err)
	}
	if _, err := dao.RunGet("col1", "r1"); err != ISNULL {
		t.Fatalf("运行记录应被级联删除, got=%v", err)
	}

	// 其他集合不受影响
	if _, err := dao.CaseGet("col2", "c2"); err != nil {
		t.Fatalf("无关集合的用例被误删: %v", err)
	}
	if _, err := dao.CollectionGet("col2"); err != nil {
		t.Fatalf("无关集合被误删: %v", err)
	}
}

func TestAPITestRunRetentionAndLastRun(t *testing.T) {
	cleanup := initAPITestDB(t, "_apitest_runs")
	defer cleanup()

	dao := NewAPITest()
	if err := dao.CollectionSave(newTestAPICollection("col1", "集合1")); err != nil {
		t.Fatal(err)
	}

	// 写入超过保留上限的运行记录
	for i := 1; i <= 25; i++ {
		status := entity.APITestPass
		if i == 25 {
			status = entity.APITestFail
		}
		run := newTestAPIRun("col1", "run"+strconv.Itoa(i), int64(1000+i), status)
		if err := dao.RunAdd(run); err != nil {
			t.Fatal(err)
		}
	}

	list, err := dao.RunList("col1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != maxAPITestRunsPerCollection {
		t.Fatalf("运行记录保留 %d 条 want %d", len(list), maxAPITestRunsPerCollection)
	}
	if list[0].ID != "run25" {
		t.Fatalf("最新运行应排第一, got=%s", list[0].ID)
	}
	// 最早的 5 条应被裁剪
	if _, err := dao.RunGet("col1", "run1"); err != ISNULL {
		t.Fatalf("最早的运行记录应被裁剪, got=%v", err)
	}

	col, _ := dao.CollectionGet("col1")
	if col.LastRunID != "run25" || col.LastRunStatus != entity.APITestFail ||
		col.LastRunTrigger != entity.APITestTriggerCollection ||
		col.LastRunTotal != 1 || col.LastRunAt != 1025 {
		t.Fatalf("最近运行摘要异常: %+v", col)
	}

	// 删除最近一次后应回退到上一条
	if err := dao.RunDelete("col1", "run25"); err != nil {
		t.Fatal(err)
	}
	col, _ = dao.CollectionGet("col1")
	if col.LastRunID != "run24" {
		t.Fatalf("删除最新运行后 LastRunID=%s want run24", col.LastRunID)
	}

	// 后开始的运行先完成、再补写更早开始的报告时，“最近一次”不能倒退
	if err := dao.RunAdd(newTestAPIRun("col1", "run-old", 999, entity.APITestPass)); err != nil {
		t.Fatal(err)
	}
	col, _ = dao.CollectionGet("col1")
	if col.LastRunID != "run24" || col.LastRunAt != 1024 {
		t.Fatalf("最近摘要被更早的运行覆盖: %+v", col)
	}

	// 清空后摘要归零
	if err := dao.RunClear("col1"); err != nil {
		t.Fatal(err)
	}
	col, _ = dao.CollectionGet("col1")
	if col.LastRunID != "" || col.LastRunAt != 0 || col.LastRunTotal != 0 || col.LastRunTrigger != "" {
		t.Fatalf("清空后摘要未归零: %+v", col)
	}
	list, _ = dao.RunList("col1", 0)
	if len(list) != 0 {
		t.Fatalf("清空后仍有 %d 条运行记录", len(list))
	}
}
