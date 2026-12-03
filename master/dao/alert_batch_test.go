package dao

import (
	"os"
	"testing"

	"website-monitor/master/entity"
)

func TestAlertBatchReadAndDel(t *testing.T) {
	const dbPath = "./_alert_batch_test.db"
	_ = os.Remove(dbPath)

	DB.Path = dbPath
	DB.Init()
	defer func() {
		DB.Close()
		_ = os.Remove(dbPath)
	}()

	alerts := []*entity.AlertData{
		{AlertId: "a1", HostId: "h1", Read: 0},
		{AlertId: "a2", HostId: "h1", Read: 0},
		{AlertId: "a3", HostId: "h2", Read: 1},
	}
	for _, a := range alerts {
		if err := DB.Set(AlertTable, a.AlertId, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := DB.Set(AlertWebsiteTable, "h1", []string{"a1", "a2"}); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(AlertWebsiteTable, "h2", []string{"a3"}); err != nil {
		t.Fatal(err)
	}

	dao := NewAlert()

	n, err := dao.ReadBatch([]string{"a1", "a2", "a1", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("ReadBatch changed=%d want 2", n)
	}
	for _, id := range []string{"a1", "a2"} {
		a, err := dao.Get(id)
		if err != nil || a.Read != 1 {
			t.Fatalf("%s 未标记已读: %+v err=%v", id, a, err)
		}
	}

	n, err = dao.DelBatch([]string{"a1", "a3", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("DelBatch deleted=%d want 2", n)
	}
	if _, err := dao.Get("a1"); err == nil {
		t.Fatal("a1 应已删除")
	}
	if _, err := dao.Get("a3"); err == nil {
		t.Fatal("a3 应已删除")
	}

	h1 := make([]string, 0)
	if err := DB.Get(AlertWebsiteTable, "h1", &h1); err != nil {
		t.Fatal(err)
	}
	if len(h1) != 1 || h1[0] != "a2" {
		t.Fatalf("h1 索引异常: %v", h1)
	}

	h2 := make([]string, 0)
	if err := DB.Get(AlertWebsiteTable, "h2", &h2); err == nil {
		t.Fatalf("h2 索引应已删除: %v", h2)
	}

	n, err = dao.DelBatch([]string{"a2"})
	if err != nil || n != 1 {
		t.Fatalf("删除 a2 失败 n=%d err=%v", n, err)
	}
	if err := DB.Get(AlertWebsiteTable, "h1", &h1); err == nil {
		t.Fatalf("h1 索引应已删除: %v", h1)
	}
}
