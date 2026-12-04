package dao

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func TestCleanOldLogs(t *testing.T) {
	enterMasterDir(t)

	logPath, _ := os.Getwd()
	logPath = filepath.Join(logPath, "log")
	if err := os.MkdirAll(logPath, 0o755); err != nil {
		t.Fatal(err)
	}

	oldFile := filepath.Join(logPath, "retention-old_20200101.log")
	newFile := filepath.Join(logPath, "retention-new_"+time.Now().Format("20060102")+".log")
	other := filepath.Join(logPath, "retention-keep.txt")
	for _, f := range []string{oldFile, newFile, other} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = os.Remove(oldFile)
		_ = os.Remove(newFile)
		_ = os.Remove(other)
	})

	n, err := CleanOldLogs(30)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("应至少删除 1 个过期日志，实际 %d", n)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatal("过期日志未删除")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatal("当天日志不应删除")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("非日志文件不应删除")
	}

	// days<=0 表示不清理
	if n, _ := CleanOldLogs(0); n != 0 {
		t.Fatalf("days=0 不应删除: %d", n)
	}
}

func TestPurgeOldAlerts(t *testing.T) {
	withTempDB(t, "./_alert_retention.db")

	oldDate := time.Now().AddDate(0, 0, -60).Format("2006-01-02 15:04:05")
	newDate := time.Now().Format("2006-01-02 15:04:05")

	_ = DB.Set(AlertTable, "old-1", &entity.AlertData{AlertId: "old-1", HostId: "h1", Host: "https://a.com", Date: oldDate})
	_ = DB.Set(AlertTable, "new-1", &entity.AlertData{AlertId: "new-1", HostId: "h1", Host: "https://a.com", Date: newDate})
	_ = DB.Set(AlertWebsiteTable, "h1", []string{"old-1", "new-1"})

	n, err := PurgeOldAlerts(30)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应删除 1 条过期报警，实际 %d", n)
	}

	var old entity.AlertData
	if err := DB.Get(AlertTable, "old-1", &old); err == nil {
		t.Fatal("过期报警未删除")
	}
	var fresh entity.AlertData
	if err := DB.Get(AlertTable, "new-1", &fresh); err != nil {
		t.Fatal("新报警不应删除")
	}

	var ids []string
	if err := DB.Get(AlertWebsiteTable, "h1", &ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "new-1" {
		t.Fatalf("站点索引未维护: %v", ids)
	}
}
