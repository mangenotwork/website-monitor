package dao

import (
	"testing"

	"website-monitor/master/entity"
)

func TestNmapRunCRUD(t *testing.T) {
	cleanup := initWebhookTestDB(t, "_nmap_run_test")
	defer cleanup()

	d := NewNmap()
	run := &entity.NmapRun{
		ID: "nmap-test-1", Status: entity.NmapStatusDone, Targets: []string{"example.com"},
		Monitor: "", Created: 1000, FinishedAt: 1100, DurationMs: 100,
		Config: &entity.NmapConfig{Targets: []string{"example.com"}, Profile: entity.NmapProfileService,
			Technique: entity.NmapTechniqueConnect, TimeoutMs: 60000},
		Result: &entity.NmapResult{Targets: []string{"example.com"}, Hosts: []entity.NmapHost{
			{Address: "1.1.1.1", Ports: []entity.NmapPort{{Port: 80, Proto: "tcp", State: "open", Service: "http"}}},
		}},
	}
	if err := d.Save(run); err != nil {
		t.Fatal(err)
	}

	list, err := d.List(10)
	if err != nil || len(list) != 1 {
		t.Fatalf("列表异常: %+v err=%v", list, err)
	}
	if list[0].ID != run.ID || list[0].Hosts != 1 || list[0].Open != 1 || list[0].Profile != entity.NmapProfileService {
		t.Fatalf("摘要异常: %+v", list[0])
	}

	got, err := d.Get(run.ID)
	if err != nil || got.Result == nil || len(got.Result.Hosts) != 1 {
		t.Fatalf("读取异常: %+v err=%v", got, err)
	}

	if err := d.Delete(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(run.ID); err == nil {
		t.Fatal("删除后不应读到报告")
	}
	if err := d.Clear(); err != nil {
		t.Fatal(err)
	}
}
