package dao

import (
	"os"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func setupAlertTimeDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_alert_time_test.db"
	_ = os.Remove(dbPath)
	if DB.Conn != nil {
		DB.Close()
	}
	DB.Path = dbPath
	DB.Init()
	t.Cleanup(func() {
		DB.Close()
		_ = os.Remove(dbPath)
	})
}

func TestAddAlertStoresTimeUnix(t *testing.T) {
	setupAlertTimeDB(t)
	ts := time.Now().Unix()
	mLog := &entity.MonitorLog{
		HostId: "h1", Host: "https://a.com", UriType: "Random", Uri: "https://a.com/x",
		LogType: "Alert", AlertType: "timeout", Msg: "请求超时",
		Time: time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04:05"), TimeUnix: ts,
	}
	AddAlert(mLog)

	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].TimeUnix != ts {
		t.Fatalf("报警未保存规范化时间戳: %+v", list)
	}
}

func TestAlertPageSortsByTimeUnix(t *testing.T) {
	setupAlertTimeDB(t)
	now := time.Now().Unix()

	// Date 字符串的顺序与 TimeUnix 相反，验证排序优先用时间戳
	items := []*entity.AlertData{
		{AlertId: "old", HostId: "h1", Host: "https://a.com", Date: "2026-12-15 23:00:00", TimeUnix: now - 3600, Msg: "旧"},
		{AlertId: "new", HostId: "h1", Host: "https://a.com", Date: "2026-12-13 01:00:00", TimeUnix: now, Msg: "新"},
	}
	for _, item := range items {
		if err := DB.Set(AlertTable, item.AlertId, item); err != nil {
			t.Fatal(err)
		}
	}

	page, err := NewAlert().Page(1, 10, AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.List) != 2 || page.List[0].AlertId != "new" {
		t.Fatalf("报警排序未按 TimeUnix: %+v", page.List)
	}
}

func TestPurgeOldAlertsUsesTimeUnix(t *testing.T) {
	setupAlertTimeDB(t)
	now := time.Now()
	old := &entity.AlertData{
		AlertId: "old", HostId: "h1", Host: "https://a.com", Msg: "旧",
		Date:     now.AddDate(0, 0, -40).Format("2006-01-02 15:04:05"),
		TimeUnix: now.AddDate(0, 0, -40).Unix(),
	}
	recent := &entity.AlertData{
		AlertId: "recent", HostId: "h1", Host: "https://a.com", Msg: "新",
		// Date 故意写成很旧，证明清理优先看 TimeUnix
		Date: "2020-01-01 00:00:00", TimeUnix: now.Add(-time.Hour).Unix(),
	}
	for _, item := range []*entity.AlertData{old, recent} {
		if err := DB.Set(AlertTable, item.AlertId, item); err != nil {
			t.Fatal(err)
		}
	}

	n, err := PurgeOldAlerts(30)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("清理条数=%d want 1", n)
	}
	if _, err := NewAlert().Get("old"); err == nil {
		t.Fatal("按 TimeUnix 判断的旧报警应被删除")
	}
	if _, err := NewAlert().Get("recent"); err != nil {
		t.Fatalf("TimeUnix 在保留期内的报警不应删除: %v", err)
	}
}
