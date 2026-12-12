package business

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/monitor/macscan"
	"website-monitor/monitor/portscan"
)

// newScanTaskServer 模拟 master 的 /data 接口：返回任务配置并捕获探针回传结果。
func newScanTaskServer(t *testing.T, taskPath string, cfg any) (*httptest.Server, <-chan map[string]any) {
	t.Helper()
	posted := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == taskPath {
			body, _ := json.Marshal(map[string]any{"code": 0, "msg": "", "data": cfg})
			_, _ = w.Write(body)
			return
		}
		if r.Method == http.MethodPost {
			payload := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			select {
			case posted <- payload:
			default:
			}
			_, _ = w.Write([]byte(`{"code":0,"msg":"","data":"success"}`))
			return
		}
		http.NotFound(w, r)
	}))
	return srv, posted
}

func useMasterForTest(t *testing.T, url string) {
	t.Helper()
	oldHTTP, oldToken := MasterHTTP, DataToken
	MasterHTTP, DataToken = url, "test-token"
	t.Cleanup(func() { MasterHTTP, DataToken = oldHTTP, oldToken })
}

// 端口扫描任务：拉取配置 → 本地执行 → 回传结果。
func TestRunPortScanTaskPostsResult(t *testing.T) {
	// 先监听再关闭，得到确定关闭的端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	taskID := uniqueTaskID("scan-task-test")
	cfg := &portscan.Config{
		Host: "127.0.0.1", Protocol: portscan.ProtocolTCP, Ports: []int{port},
		TimeoutMs: 200, Concurrency: 1,
	}
	srv, posted := newScanTaskServer(t, "/data/portscan/task/"+taskID, cfg)
	defer srv.Close()
	useMasterForTest(t, srv.URL)

	RunPortScanTask(taskID)

	select {
	case payload := <-posted:
		if payload["taskId"] != taskID {
			t.Fatalf("回传 taskId 异常: %+v", payload)
		}
		res, _ := payload["result"].(map[string]any)
		if res == nil || res["host"] != "127.0.0.1" {
			t.Fatalf("回传结果异常: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("探针未回传端口扫描结果")
	}
}

// 拉取任务失败时也要回传 error，避免 master 任务一直 pending。
func TestRunPortScanTaskFetchErrorPostsError(t *testing.T) {
	taskID := uniqueTaskID("scan-task-fetch-error")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/data/portscan/task/"+taskID {
			_, _ = w.Write([]byte(`{"code":1,"msg":"db error","data":null}`))
			return
		}
		payload := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		res, _ := payload["result"].(map[string]any)
		if res == nil || res["error"] == "" {
			t.Errorf("失败回传缺少 error: %+v", payload)
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"","data":"success"}`))
	}))
	defer srv.Close()
	useMasterForTest(t, srv.URL)

	RunPortScanTask(taskID) // 同步执行，POST 在函数内完成
}

// MAC 扫描任务：拉取配置 → 本地执行 → 回传结果。
func TestRunMacScanTaskPostsResult(t *testing.T) {
	taskID := uniqueTaskID("mac-task-test")
	cfg := &macscan.Config{Target: "127.0.0.1", TimeoutMs: 100, Concurrency: 2}
	srv, posted := newScanTaskServer(t, "/data/macscan/task/"+taskID, cfg)
	defer srv.Close()
	useMasterForTest(t, srv.URL)

	RunMacScanTask(taskID)

	select {
	case payload := <-posted:
		if payload["taskId"] != taskID {
			t.Fatalf("回传 taskId 异常: %+v", payload)
		}
		res, _ := payload["result"].(map[string]any)
		if res == nil || res["target"] != "127.0.0.1/32" {
			t.Fatalf("回传结果异常: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("探针未回传 MAC 扫描结果")
	}
}

func TestClaimScanTaskDedup(t *testing.T) {
	id := uniqueTaskID("claim-port")
	if !claimPortScanTask(id) || claimPortScanTask(id) {
		t.Fatal("端口扫描任务应只允许执行一次")
	}
	macID := uniqueTaskID("claim-mac")
	if !claimMacScanTask(macID) || claimMacScanTask(macID) {
		t.Fatal("MAC 扫描任务应只允许执行一次")
	}
}
