package dao

import (
	"os"
	"testing"

	"website-monitor/master/entity"
)

func TestWebsiteConfigVersionStable(t *testing.T) {
	site := &entity.Website{
		HostID: "h1", Host: "https://a.example", MonitorRate: 15,
		ContrastUrl: "https://www.baidu.com", ContrastTime: 1000,
		Ping: "8.8.8.8", PingTime: 1000,
	}
	rule := &entity.WebsiteAlarmRule{
		HostID: "h1", Host: "https://a.example",
		WebsiteSlowResponseTime: 3000,
		KeywordAlert:            true,
		Keywords:                []string{" 错误B ", "错误A", "错误A"},
		KeywordExcepts:          []string{"帮助"},
		KeywordMinHits:          2,
	}
	points := []string{" https://a.example/p2 ", "https://a.example/p1", "https://a.example/p1"}

	v1 := WebsiteConfigVersion(site, rule, points)
	v2 := WebsiteConfigVersion(site, rule, points)
	if v1 == "" || v1 != v2 {
		t.Fatalf("同一配置版本应稳定: %q / %q", v1, v2)
	}

	// 关键词/监测点顺序与重复不影响版本（内部会去重排序）
	rule2 := *rule
	rule2.Keywords = []string{"错误A", "错误B"}
	points2 := []string{"https://a.example/p1", "https://a.example/p2"}
	if got := WebsiteConfigVersion(site, &rule2, points2); got != v1 {
		t.Fatalf("语义相同配置版本不应变化: %q != %q", got, v1)
	}

	// 影响探针行为的字段变化必须改变版本
	site2 := *site
	site2.MonitorRate = 30
	if got := WebsiteConfigVersion(&site2, rule, points); got == v1 {
		t.Fatal("监测频率变化应改变配置版本")
	}

	rule3 := *rule
	rule3.KeywordMinHits = 3
	if got := WebsiteConfigVersion(site, &rule3, points); got == v1 {
		t.Fatal("关键词阈值变化应改变配置版本")
	}

	points3 := []string{"https://a.example/p1", "https://a.example/p3"}
	if got := WebsiteConfigVersion(site, rule, points3); got == v1 {
		t.Fatal("监测点变化应改变配置版本")
	}

	// 备注/Webhook 不影响探针监测行为，不参与版本
	site3 := *site
	site3.Notes = "换个备注"
	site3.WebhookURL = "https://hook.example/x"
	if got := WebsiteConfigVersion(&site3, rule, points); got != v1 {
		t.Fatal("备注/Webhook 不应改变探针配置版本")
	}

	if got := WebsiteConfigVersion(nil, rule, points); got != "" {
		t.Fatalf("空站点版本应为空: %q", got)
	}
}

func TestExpectedProbeConfigVersions(t *testing.T) {
	const dbPath = "./_probe_config_test.db"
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

	site := &entity.Website{HostID: "h1", Host: "https://a.example", MonitorRate: 15}
	rule := &entity.WebsiteAlarmRule{HostID: "h1", WebsiteSlowResponseTime: 3000}
	if err := DB.Set(WebSiteTable, "h1", site); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(WebsiteAlarmRuleTable, "h1", rule); err != nil {
		t.Fatal(err)
	}
	if err := DB.Set(WebSiteUrlPointTable, "h2", &entity.WebSitePoint{HostID: "h2", URL: []string{"https://b.example/p"}}); err != nil {
		t.Fatal(err)
	}

	versions, err := ExpectedProbeConfigVersions()
	if err != nil {
		t.Fatalf("计算期望版本失败: %v", err)
	}
	if len(versions) != 1 || versions["h1"] == "" {
		t.Fatalf("期望版本异常: %+v", versions)
	}
	if got := WebsiteConfigVersion(site, rule, nil); got != versions["h1"] {
		t.Fatalf("期望版本与下发版本口径不一致: %q != %q", got, versions["h1"])
	}
}

func TestEvaluateProbeSync(t *testing.T) {
	now := int64(1700000000)
	expected := map[string]string{"h1": "v1", "h2": "v2", "h3": "v3"}

	// 未上报
	st := EvaluateProbeSync(nil, expected, now)
	if st.Status != ProbeSyncUnknown || st.Expected != 3 {
		t.Fatalf("未上报结论异常: %+v", st)
	}

	// 完全一致
	report := &ProbeReconcileReport{
		Probe: "p1", Version: "v0.0.8", At: now - 10, IntervalSec: 300,
		HostIDs:  []string{"h1", "h2", "h3"},
		Versions: map[string]string{"h1": "v1", "h2": "v2", "h3": "v3"},
	}
	st = EvaluateProbeSync(report, expected, now)
	if st.Status != ProbeSyncSynced || st.Reported != 3 || st.Stale || len(st.Missing) != 0 {
		t.Fatalf("一致结论异常: %+v", st)
	}

	// 缺失 / 多出 / 版本漂移
	report.Versions = map[string]string{"h1": "old", "h2": "v2", "h4": "v4"}
	st = EvaluateProbeSync(report, expected, now)
	if st.Status != ProbeSyncDrift {
		t.Fatalf("漂移结论异常: %+v", st)
	}
	if len(st.Missing) != 1 || st.Missing[0] != "h3" ||
		len(st.Extra) != 1 || st.Extra[0] != "h4" ||
		len(st.VersionMismatch) != 1 || st.VersionMismatch[0] != "h1" {
		t.Fatalf("漂移明细异常: %+v", st)
	}

	// 探针拉取失败
	report.Error = "master HTTP 未就绪"
	st = EvaluateProbeSync(report, expected, now)
	if st.Status != ProbeSyncError || st.Error == "" {
		t.Fatalf("拉取失败结论异常: %+v", st)
	}

	// 上报过期
	report.Error = ""
	report.IntervalSec = 300
	report.At = now - 1000
	st = EvaluateProbeSync(report, expected, now)
	if !st.Stale {
		t.Fatalf("超过 2 个周期应标记 stale: %+v", st)
	}
}

func TestProbeSyncStoreCopy(t *testing.T) {
	report := &ProbeReconcileReport{
		Probe: "p-copy", At: 100, Versions: map[string]string{"h1": "v1"}, HostIDs: []string{"h1"},
	}
	SaveProbeReconcileReport(report)
	report.Versions["h1"] = "mutated"
	report.HostIDs[0] = "mutated"

	got, ok := GetProbeReconcileReport("p-copy")
	if !ok || got.Versions["h1"] != "v1" || got.HostIDs[0] != "h1" {
		t.Fatalf("上报存储应做深拷贝: %+v", got)
	}

	st := &ProbeSyncStatus{Probe: "p-copy", Status: ProbeSyncDrift, Missing: []string{"h1"}}
	SaveProbeSyncStatus(st)
	st.Missing[0] = "mutated"
	gotSt, ok := GetProbeSyncStatus("p-copy")
	if !ok || gotSt.Missing[0] != "h1" {
		t.Fatalf("状态存储应做深拷贝: %+v", gotSt)
	}
}
