package dao

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveDBPath(t *testing.T) {
	// 默认：绝对路径化，不再随启动目录漂移
	got := ResolveDBPath("./data.db")
	if !filepath.IsAbs(got) {
		t.Fatalf("应返回绝对路径: %s", got)
	}

	// 环境变量优先（部署与测试用它把数据放到固定位置）
	t.Setenv("WM_DB_PATH", "./tmp/isolated.db")
	got = ResolveDBPath("./data.db")
	if !filepath.IsAbs(got) || filepath.Base(got) != "isolated.db" {
		t.Fatalf("环境变量应优先生效: %s", got)
	}

	// 空值回落默认
	t.Setenv("WM_DB_PATH", "")
	if got := ResolveDBPath(""); !filepath.IsAbs(got) {
		t.Fatalf("空配置也应返回绝对路径: %s", got)
	}
}

func TestBackupDBFileRotates(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data.db")

	// 首次启动没有文件，不应产生备份也不报错
	BackupDBFile(dbPath, 3)
	if _, err := os.Stat(dbPath + ".bak1"); err == nil {
		t.Fatal("没有原文件时不应生成备份")
	}

	// 写一个文件，备份应生成 bak1
	if err := os.WriteFile(dbPath, []byte("v1"), 0600); err != nil {
		t.Fatal(err)
	}
	BackupDBFile(dbPath, 3)
	if b, err := os.ReadFile(dbPath + ".bak1"); err != nil || string(b) != "v1" {
		t.Fatalf("应生成 bak1=v1: %v %q", err, b)
	}

	// 再次启动：bak1 让位给新内容，旧内容变成 bak2
	if err := os.WriteFile(dbPath, []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	BackupDBFile(dbPath, 3)
	b1, _ := os.ReadFile(dbPath + ".bak1")
	b2, _ := os.ReadFile(dbPath + ".bak2")
	if string(b1) != "v2" || string(b2) != "v1" {
		t.Fatalf("轮转异常: bak1=%q bak2=%q", b1, b2)
	}

	// 超过 keep 的旧备份被丢弃
	if err := os.WriteFile(dbPath, []byte("v3"), 0600); err != nil {
		t.Fatal(err)
	}
	BackupDBFile(dbPath, 3)
	if _, err := os.Stat(dbPath + ".bak4"); err == nil {
		t.Fatal("超过 keep 的备份应被丢弃")
	}
}

func TestDBFileInfoAndCount(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data.db")

	// 不存在时的提示
	if info := DBFileInfo(dbPath); info == "" {
		t.Fatal("应给出提示文案")
	}

	withTempDB(t, dbPath)
	if err := DB.Set(WebSiteTable, "h1", map[string]string{"host": "https://a.com"}); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(WebSiteTable, "h2", map[string]string{"host": "https://b.com"}); err != nil {
		t.Fatal(err)
	}
	if n := CountRecords(WebSiteTable); n != 2 {
		t.Fatalf("站点数=%d want 2", n)
	}
	if n := CountRecords("no_such_table"); n != 0 {
		t.Fatalf("不存在的表应为 0，实际 %d", n)
	}
}
