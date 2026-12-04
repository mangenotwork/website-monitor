package dao

import (
	"testing"
	"time"

	"website-monitor/master/entity"
)

// 删除站点必须级联清理：配置、报警、索引、运行状态、冷却键、日志文件
func TestWebsiteDeleteCascadesEverything(t *testing.T) {
	enterMasterDir(t)
	withTempDB(t, "./_website_cascade.db")

	const hostID = "h-cascade"
	_ = DB.Set(WebSiteTable, hostID, &entity.Website{Host: "https://cascade.com", HostID: hostID})
	_ = DB.Set(WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{HostID: hostID})
	_ = DB.Set(WebsiteScanCheckUpTable, hostID, &entity.WebsiteScanCheckUp{HostID: hostID})
	_ = DB.Set(WebSiteInfoTable, hostID, &entity.WebsiteInfo{HostID: hostID})
	_ = DB.Set(WebSiteUrlPointTable, hostID, &entity.WebSitePoint{HostID: hostID})
	_ = DB.Set(WebSiteURITable, hostID, &entity.WebSiteUrl{HostID: hostID})

	// 报警 + 索引
	_ = DB.Set(AlertTable, "cascade-a1", &entity.AlertData{AlertId: "cascade-a1", HostId: hostID, Host: "https://cascade.com"})
	_ = DB.Set(AlertWebsiteTable, hostID, []string{"cascade-a1"})
	// 运行状态与冷却键
	_ = DB.Set(WebsiteStatusTable, statusKey(hostID, "p1"), &MonitorStatus{HostID: hostID, Probe: "p1", State: 2, AlertOpen: true})
	_ = DB.Set(AlertCooldownTable, hostID+"|health-open", 1)
	// 日志文件
	logDao := NewMonitorLogDao()
	logDao.Write(hostID, "Info|"+time.Now().Format("2006-01-02 15:04:05")+"|"+hostID+
		"|https://cascade.com|Health|https://cascade.com|200|10||||||||||")
	if files, _ := logDao.LogList(hostID); len(files) == 0 {
		t.Fatal("测试日志未写入")
	}
	t.Cleanup(func() { _ = logDao.DeleteLog(hostID) })

	if err := NewWebsite().Del(hostID); err != nil {
		t.Fatal(err)
	}

	// 配置表
	for _, table := range []string{
		WebSiteTable, WebsiteAlarmRuleTable, WebsiteScanCheckUpTable,
		WebSiteInfoTable, WebSiteUrlPointTable, WebSiteURITable,
	} {
		var raw map[string]any
		if err := DB.Get(table, hostID, &raw); err == nil {
			t.Errorf("表 %s 未清理", table)
		}
	}

	// 报警与索引
	var alert entity.AlertData
	if err := DB.Get(AlertTable, "cascade-a1", &alert); err == nil {
		t.Fatal("报警记录未级联删除")
	}
	var ids []string
	if err := DB.Get(AlertWebsiteTable, hostID, &ids); err == nil {
		t.Fatalf("站点报警索引未删除: %v", ids)
	}

	// 状态与冷却
	var st MonitorStatus
	if err := DB.Get(WebsiteStatusTable, statusKey(hostID, "p1"), &st); err == nil {
		t.Fatalf("运行状态未删除: %+v", st)
	}
	var v int
	if err := DB.Get(AlertCooldownTable, hostID+"|health-open", &v); err == nil {
		t.Fatal("冷却键未删除")
	}

	// 日志文件
	if files, _ := logDao.LogList(hostID); len(files) != 0 {
		t.Fatalf("日志文件未删除: %v", files)
	}
}

// 删除不存在的站点应幂等成功（配置表里没有该 key）
func TestWebsiteDeleteMissingSite(t *testing.T) {
	enterMasterDir(t)
	withTempDB(t, "./_website_cascade_empty.db")

	if err := NewWebsite().Del("not-exists"); err != nil {
		t.Fatalf("删除不存在的站点不应报错: %v", err)
	}
}
