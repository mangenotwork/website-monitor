package dao

import (
	"testing"
)

func TestSubdomainIgnoreCRUD(t *testing.T) {
	cleanup := initWebhookTestDB(t, "_subdomain_ignore_test")
	defer cleanup()

	store := NewSubdomainIgnore()
	if err := store.Add("example.com", "api.example.com", "测试忽略"); err != nil {
		t.Fatal(err)
	}
	if !store.IsIgnored("example.com", "api.example.com") {
		t.Fatal("写入后应命中忽略")
	}
	if store.IsIgnored("other.com", "api.example.com") {
		t.Fatal("不同 root 不应命中")
	}

	list, err := store.List("example.com")
	if err != nil || len(list) != 1 || list[0].Note != "测试忽略" {
		t.Fatalf("列表异常: %+v err=%v", list, err)
	}

	if err := store.Delete("example.com", "api.example.com"); err != nil {
		t.Fatal(err)
	}
	if store.IsIgnored("example.com", "api.example.com") {
		t.Fatal("删除后不应命中")
	}
}
