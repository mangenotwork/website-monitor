package business

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// clearProbeMemory 清理探针内存作用域，避免测试之间互相污染。
func clearProbeMemory() {
	AllWebsiteData.Range(func(key, _ any) bool { AllWebsiteData.Delete(key); return true })
	WebsitePointDataMap.Range(func(key, _ any) bool { WebsitePointDataMap.Delete(key); return true })
	WebsiteUrlDataMap.Range(func(key, _ any) bool { WebsiteUrlDataMap.Delete(key); return true })
}

// 全量对账应是 diff：未变站点保留调度状态，新增/变更重建，删除站点清出内存。
func TestGetWebsiteAllReconcileDiff(t *testing.T) {
	clearProbeMemory()
	defer clearProbeMemory()

	unchanged := &WebsiteItem{Website: &Website{HostID: "h1", Host: "https://h1.example", ConfigVersion: "v1"}, RateItem: 7, LoopPoint: 2}
	unchanged.Add()
	changed := &WebsiteItem{Website: &Website{HostID: "h4", Host: "https://h4.example", ConfigVersion: "old"}, RateItem: 5}
	changed.Add()
	removed := &WebsiteItem{Website: &Website{HostID: "h-del", Host: "https://del.example", ConfigVersion: "v1"}}
	removed.Add()
	WebsitePointDataMap.Store("h-del", &WebSitePoint{HostID: "h-del", URL: []string{"https://del.example/x"}})
	WebsiteUrlDataMap.Store("h-del", []string{"https://del.example/x"})

	var reportCh = make(chan ReconcileReport, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == GetAllWebsiteAPI:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "msg": "", "data": []map[string]any{
					{"hostID": "h1", "host": "https://h1.example", "monitorRate": 15, "configVersion": "v1", "point": []string{"https://h1.example/point"}},
					{"hostID": "h2", "host": "https://h2.example", "monitorRate": 15, "configVersion": "v2", "point": []string{"https://h2.example/point"}},
					{"hostID": "h4", "host": "https://h4.example", "monitorRate": 30, "configVersion": "v2", "point": []string{}},
				},
			})
		case r.URL.Path == "/data/reconcile":
			var report ReconcileReport
			_ = json.NewDecoder(r.Body).Decode(&report)
			select {
			case reportCh <- report:
			default:
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"ok": true}})
		case len(r.URL.Path) > len("/data/allUrl/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "", "data": []string{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "", "data": nil})
		}
	}))
	defer server.Close()

	oldHTTP := MasterHTTP
	MasterHTTP = server.URL
	defer func() { MasterHTTP = oldHTTP }()

	if err := GetWebsiteAll(); err != nil {
		t.Fatalf("对账失败: %v", err)
	}

	// 未变站点保留原 item 与调度状态
	gotAny, ok := AllWebsiteData.Load("h1")
	if !ok {
		t.Fatal("未变站点 h1 丢失")
	}
	got := gotAny.(*WebsiteItem)
	if got != unchanged || got.RateItem != 7 || got.LoopPoint != 2 {
		t.Fatalf("未变站点应保留调度状态: %+v", got)
	}
	points, n := GetWebSitePoint("h1")
	if n != 1 || len(points) != 1 || points[0] != "https://h1.example/point" {
		t.Fatalf("未变站点监测点未刷新: %v", points)
	}

	// 新站与变更站点重建
	if _, ok := AllWebsiteData.Load("h2"); !ok {
		t.Fatal("新增站点 h2 未加入")
	}
	h4Any, ok := AllWebsiteData.Load("h4")
	if !ok {
		t.Fatal("变更站点 h4 丢失")
	}
	h4 := h4Any.(*WebsiteItem)
	if h4 == changed || h4.RateItem != 0 || h4.ConfigVersion != "v2" {
		t.Fatalf("变更站点应重建并重置调度: %+v", h4)
	}

	// master 已删除的站点与缓存一起清掉
	if _, ok := AllWebsiteData.Load("h-del"); ok {
		t.Fatal("已删除站点仍在内存")
	}
	if _, ok := WebsitePointDataMap.Load("h-del"); ok {
		t.Fatal("已删除站点监测点缓存未清理")
	}
	if _, ok := WebsiteUrlDataMap.Load("h-del"); ok {
		t.Fatal("已删除站点 URL 缓存未清理")
	}

	// 上报统计应反映本次 diff
	var report ReconcileReport
	select {
	case report = <-reportCh:
	case <-time.After(2 * time.Second):
		t.Fatal("未向 master 上报对账结果")
	}
	if report.Added != 1 || report.Updated != 1 || report.Removed != 1 || report.Unchanged != 1 {
		t.Fatalf("对账统计异常: %+v", report)
	}
	if report.Probe != probeClientName() || report.Version != ProbeVersion {
		t.Fatalf("对账上报探针信息异常: %+v", report)
	}
}

// 探针可能先于 master HTTP 启动：首次拉取失败后必须继续重试，
// 否则探针会一直在线但没有任何站点可监测（表现为站点永远「等待探针」）。
func TestStartWebsiteLoaderRetriesUntilSuccess(t *testing.T) {
	var attempts int32
	done := make(chan struct{})

	startWebsiteLoader("测试", func() error {
		if atomic.AddInt32(&attempts, 1) < 3 {
			return errors.New("master HTTP 未就绪")
		}
		close(done)
		return nil
	}, time.Millisecond, 5*time.Millisecond)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("站点配置加载失败后没有重试成功")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		websiteLoaderMu.Lock()
		running := websiteLoaderRunning
		websiteLoaderMu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("加载成功后 loader 未退出")
		}
		time.Sleep(time.Millisecond)
	}

	if got := atomic.LoadInt32(&attempts); got < 3 {
		t.Fatalf("重试次数异常: %d", got)
	}
}

// master 返回业务错误时不能把探针本地已有站点清空（否则又会变成 0 站点空转）。
func TestGetWebsiteAllKeepsSitesWhenMasterErrors(t *testing.T) {
	const hostID = "loader-test-host"
	item := &WebsiteItem{Website: &Website{HostID: hostID, Host: "https://example.com"}}
	item.Add()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == GetAllWebsiteAPI {
			_, _ = w.Write([]byte(`{"code":1,"msg":"db error","data":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"","data":[]}`))
	}))
	defer server.Close()

	oldHTTP := MasterHTTP
	MasterHTTP = server.URL
	defer func() {
		MasterHTTP = oldHTTP
		AllWebsiteData.Delete(hostID)
	}()

	if err := GetWebsiteAll(); err == nil {
		t.Fatal("master 返回 code!=0 时应报错")
	}
	if _, ok := AllWebsiteData.Load(hostID); !ok {
		t.Fatal("加载失败不应清空已有站点")
	}
}

// 连续失败时退避时间翻倍并封顶，避免对 master 造成密集重试。
func TestNextLoadDelayCapped(t *testing.T) {
	if got := nextLoadDelay(time.Second, 30*time.Second); got != 2*time.Second {
		t.Fatalf("首次退避应为 2s，got=%v", got)
	}
	if got := nextLoadDelay(4*time.Second, 5*time.Second); got != 5*time.Second {
		t.Fatalf("退避应封顶 5s，got=%v", got)
	}
	if got := nextLoadDelay(30*time.Second, 30*time.Second); got != 30*time.Second {
		t.Fatalf("退避应保持 30s，got=%v", got)
	}
}
