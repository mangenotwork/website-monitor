package dao

import (
	"testing"

	"website-monitor/master/entity"
)

func seedAlertState(t *testing.T, hostID string) {
	t.Helper()

	if err := DB.Set(AlertTable, hostID+"-a1", &entity.AlertData{
		AlertId: hostID + "-a1", HostId: hostID, Host: "https://" + hostID + ".com",
		AlertType: "timeout", Date: "2026-12-05 10:00:00", Msg: "请求超时",
	}); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(AlertWebsiteTable, hostID, []string{hostID + "-a1"}); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(WebsiteStatusTable, statusKey(hostID, "p1"), &MonitorStatus{
		HostID: hostID, Probe: "p1", State: 2, AlertOpen: true, Consecutive: 3, FirstAlert: 100,
	}); err != nil {
		t.Fatal(err)
	}
	_ = DB.Set(AlertCooldownTable, hostID+"|health-open", 1)
	_ = DB.Set(AlertCooldownTable, hostID+"|Random|code|https://"+hostID+".com/x", 123)
}

func assertHostStateReset(t *testing.T, hostID string) {
	t.Helper()

	st := &MonitorStatus{}
	if err := DB.Get(WebsiteStatusTable, statusKey(hostID, "p1"), &st); err != nil {
		t.Fatalf("状态不应被删除: %v", err)
	}
	if st.AlertOpen || st.Consecutive != 0 || st.FirstAlert != 0 {
		t.Fatalf("报警状态未重置: %+v", st)
	}
	if st.State != 2 {
		t.Fatalf("清空报警不应改变当前健康状态: %+v", st)
	}

	var v int
	if err := DB.Get(AlertCooldownTable, hostID+"|health-open", &v); err == nil {
		t.Fatal("站点级冷却键未清理")
	}
	if err := DB.Get(AlertCooldownTable, hostID+"|Random|code|https://"+hostID+".com/x", &v); err == nil {
		t.Fatal("二级报警冷却键未清理")
	}
}

// Clear 站点报警后必须重置 AlertOpen 与冷却键，否则站点持续故障时不再产生新报警
func TestAlertClearResetsStateAndCooldown(t *testing.T) {
	withTempDB(t, "./_alert_clear.db")
	seedAlertState(t, "h1")

	if err := NewAlert().Clear("h1"); err != nil {
		t.Fatal(err)
	}

	var alert entity.AlertData
	if err := DB.Get(AlertTable, "h1-a1", &alert); err == nil {
		t.Fatalf("报警记录未删除: %+v", alert)
	}
	var ids []string
	if err := DB.Get(AlertWebsiteTable, "h1", &ids); err == nil {
		t.Fatalf("站点报警索引未删除: %v", ids)
	}

	assertHostStateReset(t, "h1")
}

// ClearAll 必须同时清索引、冷却键并重置所有站点状态，且清空后列表接口仍可用
func TestAlertClearAllCascades(t *testing.T) {
	withTempDB(t, "./_alert_clearall.db")
	seedAlertState(t, "h1")
	seedAlertState(t, "h2")

	if err := NewAlert().ClearAll(); err != nil {
		t.Fatal(err)
	}

	list, err := NewAlert().GetList()
	if err != nil {
		t.Fatalf("清空后列表不应报错: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("报警未清空: %d", len(list))
	}

	counts, err := NewAlert().GetAllWebsiteAlertCounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 0 {
		t.Fatalf("站点报警索引未清空: %+v", counts)
	}

	assertHostStateReset(t, "h1")
	assertHostStateReset(t, "h2")

	// 清空后重新写报警/状态应正常工作（bucket 保留）
	if err := DB.Set(AlertTable, "new", &entity.AlertData{AlertId: "new", HostId: "h1"}); err != nil {
		t.Fatalf("清空后写入失败: %v", err)
	}
	if err := DB.Set(WebsiteStatusTable, statusKey("h1", "p1"), &MonitorStatus{HostID: "h1", Probe: "p1", State: 1}); err != nil {
		t.Fatalf("清空后写状态失败: %v", err)
	}
}
