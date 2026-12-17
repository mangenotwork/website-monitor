package dao

import (
	"testing"

	"website-monitor/master/entity"
)

func TestSubdomainDictCRUD(t *testing.T) {
	cleanup := initWebhookTestDB(t, "_subdomain_dict_test")
	defer cleanup()

	d := NewSubdomainDict()
	first, err := d.Save(&entity.SubdomainDict{Name: "业务字典", Labels: []string{"api", "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.Count != 2 || first.CreatedAt == 0 {
		t.Fatalf("保存结果异常: %+v", first)
	}

	list, err := d.List()
	if err != nil || len(list) != 1 || list[0].Count != 2 || list[0].Name != "业务字典" {
		t.Fatalf("列表异常: %+v err=%v", list, err)
	}

	got, err := d.Get(first.ID)
	if err != nil || len(got.Labels) != 2 {
		t.Fatalf("读取异常: %+v err=%v", got, err)
	}

	updated, err := d.Save(&entity.SubdomainDict{ID: first.ID, Name: "业务字典2", Labels: []string{"api", "dev", "test"}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Count != 3 || updated.CreatedAt != first.CreatedAt || updated.Name != "业务字典2" {
		t.Fatalf("更新结果异常: %+v", updated)
	}

	if err := d.Delete(first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(first.ID); err == nil {
		t.Fatal("删除后不应读到字典")
	}
	if list, _ := d.List(); len(list) != 0 {
		t.Fatalf("删除后列表应为空: %+v", list)
	}
}
