package reqtask

import (
	"testing"
	"time"

	"website-monitor/monitor/requester"
)

func TestTaskLifecycle(t *testing.T) {
	m := NewManager()
	req := &requester.Request{Method: "GET", URL: "http://example.com", TimeoutMs: 15000}
	task := m.Create("node1", "tab1", "s1", "登录", "备注", req)
	if task.ID == "" || task.Status != StatusPending {
		t.Fatalf("任务创建异常: %+v", task)
	}

	got, ok := m.Get(task.ID)
	if !ok || got.Monitor != "node1" || got.Name != "登录" || got.TabID != "tab1" {
		t.Fatalf("任务读取异常: %+v", got)
	}

	result := &requester.Result{Code: 200, Ms: 10, Body: "ok"}
	completed, err := m.Complete(task.ID, "node1", result)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != StatusDone || completed.Result.Code != 200 {
		t.Fatalf("任务完成异常: %+v", completed)
	}

	// 重复回传幂等
	if _, err := m.Complete(task.ID, "node1", &requester.Result{Code: 500}); err != nil {
		t.Fatalf("重复回传应幂等: %v", err)
	}
	got, _ = m.Get(task.ID)
	if got.Result.Code != 200 {
		t.Fatalf("重复回传覆盖了结果: %+v", got)
	}

	// 节点不匹配
	other := m.Create("node2", "tab2", "", "x", "", req)
	if _, err := m.Complete(other.ID, "node1", result); err == nil {
		t.Fatal("节点不匹配应报错")
	}

	// 失败标记
	m.Fail(other.ID, "通知失败")
	got, _ = m.Get(other.ID)
	if got.Status != StatusError || got.Error != "通知失败" {
		t.Fatalf("Fail 未生效: %+v", got)
	}
}

func TestTaskExpire(t *testing.T) {
	m := NewManager()
	task := m.Create("node1", "tab1", "", "x", "", &requester.Request{
		Method: "GET", URL: "http://example.com", TimeoutMs: 1000,
	})

	m.mu.Lock()
	m.tasks[task.ID].ExpireAt = time.Now().Add(-time.Second).UnixMilli()
	m.mu.Unlock()

	got, ok := m.Get(task.ID)
	if !ok {
		t.Fatal("任务应仍在表里（等待清理）")
	}
	if got.Status != StatusError || got.Error == "" {
		t.Fatalf("过期任务应标记 error: %+v", got)
	}
}
