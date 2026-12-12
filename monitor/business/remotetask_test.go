package business

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/monitor/pentestmodel"
	"website-monitor/monitor/stressmodel"
)

// newTaskServer 模拟 master 的 /data 接口：返回任务配置并捕获回传结果。
func newTaskServer(t *testing.T, taskPath string, cfg any) (*httptest.Server, <-chan map[string]any) {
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

func useMaster(t *testing.T, url string) {
	t.Helper()
	oldHTTP, oldToken := MasterHTTP, DataToken
	MasterHTTP, DataToken = url, "test-token"
	t.Cleanup(func() { MasterHTTP, DataToken = oldHTTP, oldToken })
}

// 探针执行压测任务：拉配置 → 压目标 → 回传指标。
func TestRunStressTaskPostsResult(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer target.Close()

	taskID := uniqueTaskID("stress-remote-test")
	cfg := &stressmodel.Config{
		URL: target.URL, Method: "GET", Concurrency: 2, DurationSec: 1,
		MaxRequests: 6, TimeoutMs: 2000, ExpectStatus: "2xx",
	}
	srv, posted := newTaskServer(t, "/data/stress/task/"+taskID, cfg)
	defer srv.Close()
	useMaster(t, srv.URL)

	RunStressTask(taskID)

	select {
	case payload := <-posted:
		if payload["taskId"] != taskID {
			t.Fatalf("回传 taskId 异常: %+v", payload)
		}
		res, _ := payload["result"].(map[string]any)
		if res == nil || res["status"] != stressmodel.StressStatusFinished {
			t.Fatalf("回传压测结果异常: %+v", payload)
		}
		metrics, _ := res["metrics"].(map[string]any)
		if metrics == nil || metrics["total"].(float64) <= 0 {
			t.Fatalf("压测指标缺失: %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("探针未回传压测结果")
	}
}

// 探针执行渗透任务：拉配置 → 扫描 → 回传报告。
func TestRunPenTestTaskPostsResult(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>t</title></head><body>ok</body></html>`))
	}))
	defer target.Close()

	taskID := uniqueTaskID("pen-remote-test")
	cfg := &pentestmodel.Config{
		URL: target.URL, Method: "GET", TimeoutMs: 3000, Rate: 20,
		MaxRequests: 20, Checks: []string{pentestmodel.PenTestCheckHeaders},
		ConfirmAuthorized: true,
	}
	srv, posted := newTaskServer(t, "/data/pentest/task/"+taskID, cfg)
	defer srv.Close()
	useMaster(t, srv.URL)

	RunPenTestTask(taskID)

	select {
	case payload := <-posted:
		if payload["taskId"] != taskID {
			t.Fatalf("回传 taskId 异常: %+v", payload)
		}
		res, _ := payload["result"].(map[string]any)
		if res == nil || res["target"] != target.URL {
			t.Fatalf("回传渗透结果异常: %+v", payload)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("探针未回传渗透结果")
	}
}

func TestClaimRemoteTaskDedup(t *testing.T) {
	id := uniqueTaskID("claim-stress")
	if !claimStressTask(id) || claimStressTask(id) {
		t.Fatal("压测任务应只执行一次")
	}
	penID := uniqueTaskID("claim-pen")
	if !claimPenTestTask(penID) || claimPenTestTask(penID) {
		t.Fatal("渗透任务应只执行一次")
	}
}
