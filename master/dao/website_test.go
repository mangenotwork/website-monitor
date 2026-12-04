package dao

import (
	"testing"

	"website-monitor/master/entity"
)

// 删除站点必须同时清掉关联配置，否则用同一个 host（hostID = md5(host)）
// 重新添加时会继承旧的报警规则、扫描配置和采集到的 URL 池。
func TestWebsiteDeleteCleansRelatedTables(t *testing.T) {
	withTempDB(t, "./_website_del.db")

	const hostID = "h-del"
	if err := DB.Set(WebSiteTable, hostID, &entity.Website{Host: "https://del.com", HostID: hostID}); err != nil {
		t.Fatal(err)
	}
	_ = DB.Set(WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		Host: "https://del.com", HostID: hostID, WebsiteSlowResponseTime: 3000,
	})
	_ = DB.Set(WebsiteScanCheckUpTable, hostID, &entity.WebsiteScanCheckUp{
		Host: "https://del.com", HostID: hostID, ScanRate: 24,
	})
	_ = DB.Set(WebSiteInfoTable, hostID, &entity.WebsiteInfo{Host: "https://del.com", HostID: hostID})
	_ = DB.Set(WebSiteUrlPointTable, hostID, &entity.WebSitePoint{
		HostID: hostID, URL: []string{"https://del.com/point"},
	})
	_ = DB.Set(WebSiteURITable, hostID, &entity.WebSiteUrl{
		HostID: hostID, AllUri: []string{"https://del.com/a", "https://del.com/b"},
	})

	if err := NewWebsite().Del(hostID); err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		table string
		name  string
	}{
		{WebSiteTable, "站点"},
		{WebsiteAlarmRuleTable, "报警规则"},
		{WebsiteScanCheckUpTable, "扫描配置"},
		{WebSiteInfoTable, "站点信息"},
		{WebSiteUrlPointTable, "监测点"},
		{WebSiteURITable, "采集URL"},
	}
	for _, c := range checks {
		var raw map[string]any
		if err := DB.Get(c.table, hostID, &raw); err == nil {
			t.Errorf("删除站点后 %s 未清理（表 %s）", c.name, c.table)
		}
	}
}

// 站点重复添加：同一 host 计算出的 hostID 相同，必须能识别为已存在。
func TestWebsiteAddDuplicate(t *testing.T) {
	withTempDB(t, "./_website_dup.db")

	const hostID = "h-dup"
	if err := DB.Set(WebSiteTable, hostID, &entity.Website{Host: "https://dup.com", HostID: hostID}); err != nil {
		t.Fatal(err)
	}

	got, err := NewWebsite().Select(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "https://dup.com" {
		t.Fatalf("Select 结果异常: %+v", got)
	}

	// 不存在时应返回错误，调用方据此判断是否可添加
	if _, err := NewWebsite().Select("not-exists"); err == nil {
		t.Fatal("不存在的站点应返回错误")
	}
}

// GetPoint 在无数据时应返回空对象 + nil 错误，
// 否则探针侧会把 ISNULL 当字符串解析失败。
func TestGetPointEmpty(t *testing.T) {
	withTempDB(t, "./_website_point.db")

	point, err := NewWebsite().GetPoint("h-none")
	if err != nil {
		t.Fatalf("无监测点不应报错: %v", err)
	}
	if point == nil || point.HostID != "h-none" || len(point.URL) != 0 {
		t.Fatalf("空监测点结构异常: %+v", point)
	}
}

func TestSetPointAndDelPoint(t *testing.T) {
	withTempDB(t, "./_website_point2.db")

	const hostID = "h-point"
	w := NewWebsite()
	if err := w.SetPoint(hostID, "https://a.com/1"); err != nil {
		t.Fatal(err)
	}
	if err := w.SetPoint(hostID, "https://a.com/2"); err != nil {
		t.Fatal(err)
	}
	// 重复添加应报错
	if err := w.SetPoint(hostID, "https://a.com/1"); err == nil {
		t.Fatal("重复监测点应报错")
	}

	point, err := w.GetPoint(hostID)
	if err != nil || len(point.URL) != 2 {
		t.Fatalf("监测点数量异常: %+v err=%v", point, err)
	}

	if err := w.DelPoint(hostID, "https://a.com/1"); err != nil {
		t.Fatal(err)
	}
	point, _ = w.GetPoint(hostID)
	if len(point.URL) != 1 || point.URL[0] != "https://a.com/2" {
		t.Fatalf("删除监测点异常: %+v", point.URL)
	}

	if err := w.ClearPoint(hostID); err != nil {
		t.Fatal(err)
	}
	point, _ = w.GetPoint(hostID)
	if len(point.URL) != 0 {
		t.Fatalf("清空监测点异常: %+v", point.URL)
	}
}

// 编辑不存在的站点必须报错，且不能借 Edit 凭空写入（DB.Set 就是 Put）
func TestWebsiteEditRequiresExistingSite(t *testing.T) {
	withTempDB(t, "./_website_edit_missing.db")

	base := &entity.Website{Host: "https://ghost.com", HostID: "not-exists", MonitorRate: 15}
	rule := &entity.WebsiteAlarmRule{Host: "https://ghost.com", HostID: "not-exists", WebsiteSlowResponseTime: 3000}
	scan := &entity.WebsiteScanCheckUp{Host: "https://ghost.com", HostID: "not-exists", ScanRate: 24}

	if err := NewWebsite().Edit(base, rule, scan); err == nil {
		t.Fatal("编辑不存在的站点应报错")
	}

	var raw map[string]any
	if err := DB.Get(WebSiteTable, "not-exists", &raw); err == nil {
		t.Fatal("Edit 不应凭空创建站点")
	}
}

// 不允许通过编辑把站点指向别的域名
func TestWebsiteEditRejectsHostChange(t *testing.T) {
	withTempDB(t, "./_website_edit_host.db")

	const hostID = "h-edit"
	_ = DB.Set(WebSiteTable, hostID, &entity.Website{
		Host: "https://origin.com", HostID: hostID, Created: 100,
	})

	base := &entity.Website{Host: "https://attacker.com", HostID: hostID}
	rule := &entity.WebsiteAlarmRule{}
	scan := &entity.WebsiteScanCheckUp{}
	if err := NewWebsite().Edit(base, rule, scan); err == nil {
		t.Fatal("修改 Host 应被拒绝")
	}

	got, err := NewWebsite().Select(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "https://origin.com" {
		t.Fatalf("站点已被篡改: %+v", got)
	}
}

// Edit 必须以库里的 host/hostID/created 为准，忽略请求体伪造值
func TestWebsiteEditOverridesForgedFields(t *testing.T) {
	withTempDB(t, "./_website_edit_forge.db")

	const hostID = "h-forge"
	_ = DB.Set(WebSiteTable, hostID, &entity.Website{
		Host: "https://site.com", HostID: hostID, Created: 111, MonitorRate: 15,
	})

	base := &entity.Website{
		Host: "https://site.com", HostID: hostID,
		Created: 999, MonitorRate: 30, Notes: "edited",
	}
	// 伪造规则的 HostID，试图写到其他站点名下
	rule := &entity.WebsiteAlarmRule{HostID: "victim", WebsiteSlowResponseTime: 5000}
	scan := &entity.WebsiteScanCheckUp{HostID: "victim", ScanRate: 6}

	if err := NewWebsite().Edit(base, rule, scan); err != nil {
		t.Fatal(err)
	}

	got, _ := NewWebsite().Select(hostID)
	if got.Created != 111 {
		t.Fatalf("Created 被覆盖: %d", got.Created)
	}
	if got.MonitorRate != 30 || got.Notes != "edited" {
		t.Fatalf("正常字段未保存: %+v", got)
	}

	savedRule, err := NewWebsite().GetAlarmRule(hostID)
	if err != nil || savedRule.HostID != hostID {
		t.Fatalf("规则应写在原 hostID 下: %+v err=%v", savedRule, err)
	}
	savedScan, err := NewWebsite().GetScanCheckUp(hostID)
	if err != nil || savedScan.HostID != hostID {
		t.Fatalf("扫描配置应写在原 hostID 下: %+v err=%v", savedScan, err)
	}

	// victim 名下不应出现配置
	var raw map[string]any
	if err := DB.Get(WebsiteAlarmRuleTable, "victim", &raw); err == nil {
		t.Fatal("伪造的 HostID 不应被写入")
	}
}
