package business

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/monitor/icmpscan"
	"website-monitor/monitor/wwwscan"
)

// 探针执行 ICMP 扫描任务：拉配置 → 执行 → 回传结果。
func TestRunIcmpScanTaskPostsResult(t *testing.T) {
	restore := icmpscan.SetPingForTest(func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		rtts := make([]float64, 0, count)
		for i := 0; i < count; i++ {
			rtts = append(rtts, 6)
		}
		return rtts, 64, nil
	})
	t.Cleanup(restore)

	taskID := uniqueTaskID("icmp-task-test")
	cfg := &icmpscan.Config{Target: "127.0.0.1", TimeoutMs: 300, Count: 1, Concurrency: 1}
	srv, posted := newTaskServer(t, "/data/icmp/task/"+taskID, cfg)
	defer srv.Close()
	useMaster(t, srv.URL)

	RunIcmpScanTask(taskID)

	select {
	case payload := <-posted:
		if payload["taskId"] != taskID {
			t.Fatalf("回传 taskId 异常: %+v", payload)
		}
		res, _ := payload["result"].(map[string]any)
		if res == nil {
			t.Fatalf("回传结果缺失: %+v", payload)
		}
		if n, _ := res["total"].(float64); n != 1 {
			t.Fatalf("结果目标数异常: %+v", res)
		}
		if n, _ := res["alive"].(float64); n != 1 {
			t.Fatalf("结果存活数异常: %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("探针未回传 ICMP 扫描结果")
	}
}

// 探针执行 WWW 服务扫描任务。
func TestRunWwwScanTaskPostsResult(t *testing.T) {
	// 起一个真实 HTTP 服务，确保能采集到指纹
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "nginx")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>W</title></head></html>`))
	}))
	defer web.Close()

	host, port := splitTestHostPort(t, web.URL)

	taskID := uniqueTaskID("www-task-test")
	cfg := &wwwscan.Config{Host: host, Ports: []int{port}, TimeoutMs: 2000, Concurrency: 1}
	srv, posted := newTaskServer(t, "/data/wwwscan/task/"+taskID, cfg)
	defer srv.Close()
	useMaster(t, srv.URL)

	RunWwwScanTask(taskID)

	select {
	case payload := <-posted:
		if payload["taskId"] != taskID {
			t.Fatalf("回传 taskId 异常: %+v", payload)
		}
		res, _ := payload["result"].(map[string]any)
		if res == nil {
			t.Fatalf("回传结果缺失: %+v", payload)
		}
		if n, _ := res["open"].(float64); n != 1 {
			t.Fatalf("应识别到 1 个 Web 服务: %+v", res)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("探针未回传 WWW 服务扫描结果")
	}
}

// 任务重复投递只执行一次。
func TestClaimIcmpAndWwwTaskDedup(t *testing.T) {
	icmpID := uniqueTaskID("claim-icmp")
	if !claimTask(icmpTaskSeen, &icmpTaskSeenMu, icmpID) || claimTask(icmpTaskSeen, &icmpTaskSeenMu, icmpID) {
		t.Fatal("ICMP 任务应只执行一次")
	}
	wwwID := uniqueTaskID("claim-www")
	if !claimTask(wwwTaskSeen, &wwwTaskSeenMu, wwwID) || claimTask(wwwTaskSeen, &wwwTaskSeenMu, wwwID) {
		t.Fatal("WWW 任务应只执行一次")
	}
	// 空 id 一律拒绝
	if claimTask(icmpTaskSeen, &icmpTaskSeenMu, "") {
		t.Fatal("空任务 id 应被拒绝")
	}
}

// 拉取任务失败时也要回传一条带错误的结果，避免 master 一直 pending。
func TestRunIcmpScanTaskFetchFailure(t *testing.T) {
	// master 指向一个不存在的路径
	taskID := uniqueTaskID("icmp-fetch-error")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":"success"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	useMaster(t, srv.URL)

	RunIcmpScanTask(taskID)

	// 回传内容不方便从外部断言，这里只验证配置拉取确实失败
	if _, err := FetchIcmpTask(taskID); err == nil {
		t.Fatal("不存在的任务应拉取失败")
	}
}

func splitTestHostPort(t *testing.T, rawURL string) (string, int) {
	t.Helper()
	u := rawURL
	for _, prefix := range []string{"http://", "https://"} {
		if len(u) >= len(prefix) && u[:len(prefix)] == prefix {
			u = u[len(prefix):]
			break
		}
	}
	host, portStr, err := net.SplitHostPort(u)
	if err != nil {
		t.Fatalf("无法解析测试地址 %s: %v", rawURL, err)
	}
	p, err := net.LookupPort("tcp", portStr)
	if err != nil {
		t.Fatalf("无法解析端口 %s: %v", portStr, err)
	}
	return host, p
}

// 保证回传 JSON 结构可被 master 侧同名字段解析（防止两端字段漂移）。
func TestScanResultJSONShape(t *testing.T) {
	icmpRes := &icmpscan.Result{
		Target: "10.0.0.1", Total: 1, Alive: 1,
		Hosts: []*icmpscan.HostResult{{IP: "10.0.0.1", Alive: true, Recv: 1, AvgMs: 5}},
	}
	raw, err := json.Marshal(icmpRes)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"target"`, `"hosts"`, `"alive"`, `"probes"`} {
		if !containsJSONKey(raw, key) {
			t.Fatalf("ICMP 结果缺少字段 %s: %s", key, raw)
		}
	}

	wwwRes := &wwwscan.Result{
		Host: "a.com", Open: 1,
		Services: []*wwwscan.Service{{Port: 443, Scheme: "https", Code: 200}},
	}
	raw, err = json.Marshal(wwwRes)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"host"`, `"services"`, `"open"`, `"closed"`} {
		if !containsJSONKey(raw, key) {
			t.Fatalf("WWW 结果缺少字段 %s: %s", key, raw)
		}
	}
}

func containsJSONKey(raw []byte, key string) bool {
	return len(raw) > 0 && json.Valid(raw) && indexOf(string(raw), key) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
