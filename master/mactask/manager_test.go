package mactask

import (
	"testing"
	"time"

	"website-monitor/monitor/macscan"
)

func testConfig() *macscan.Config {
	return &macscan.Config{Target: "192.168.1.0/30", TimeoutMs: 500, Concurrency: 4}
}

func TestManagerLifecycle(t *testing.T) {
	m := NewManager()

	task := m.Create("probe1", testConfig())
	got, ok := m.Get(task.ID)
	if !ok || got.Status != StatusPending || got.Monitor != "probe1" {
		t.Fatalf("创建任务异常: %+v", got)
	}

	res := &macscan.Result{Target: "192.168.1.0/30", Found: 1, Hosts: []*macscan.Host{{IP: "192.168.1.1", MAC: "00:11:22:33:44:55"}}}
	done, err := m.Complete(task.ID, "probe1", res)
	if err != nil || done.Status != StatusDone || done.Result == nil {
		t.Fatalf("完成任务异常: %+v err=%v", done, err)
	}
	if _, err := m.Complete(task.ID, "probe1", res); err != nil {
		t.Fatalf("重复回传应幂等: %v", err)
	}

	task2 := m.Create("probe2", testConfig())
	if _, err := m.Complete(task2.ID, "probe3", res); err == nil {
		t.Fatal("节点不匹配应报错")
	}

	// 本机任务只允许 master 完成；远端任务必须带非空节点
	local := m.Create("", testConfig())
	for _, monitor := range []string{"probe1", ""} {
		if _, err := m.Complete(local.ID, monitor, res); err == nil {
			t.Fatalf("本机任务不应接受节点 %q", monitor)
		}
	}
	if _, err := m.Complete(local.ID, "master", res); err != nil {
		t.Fatalf("本机任务应接受 master: %v", err)
	}
	remote := m.Create("probe1", testConfig())
	if _, err := m.Complete(remote.ID, "", res); err == nil {
		t.Fatal("远端任务不应接受空节点")
	}

	// 内置探针两种名字视为同一节点
	task3 := m.Create("builtin", testConfig())
	if _, err := m.Complete(task3.ID, "内置探针", res); err != nil {
		t.Fatalf("内置探针别名应允许: %v", err)
	}

	task4 := m.Create("probe1", testConfig())
	if done, err := m.Complete(task4.ID, "probe1", nil); err != nil || done.Status != StatusError {
		t.Fatalf("空结果应标记 error: %+v err=%v", done, err)
	}

	task5 := m.Create("probe1", testConfig())
	m.Fail(task5.ID, "通知失败")
	if got, _ := m.Get(task5.ID); got.Status != StatusError || got.Error != "通知失败" {
		t.Fatalf("Fail 异常: %+v", got)
	}

	task6 := m.Create("probe1", testConfig())
	m.mu.Lock()
	task6.ExpireAt = time.Now().Add(-time.Second).UnixMilli()
	m.mu.Unlock()
	if got, _ := m.Get(task6.ID); got.Status != StatusError {
		t.Fatalf("过期任务应转 error: %+v", got)
	}
}

func TestTaskTTL(t *testing.T) {
	m := NewManager()
	// 254 个地址、并发 1、超时 3000ms → 估算 12 分钟，TTL 应被夹到 10 分钟
	task := m.Create("probe1", &macscan.Config{Target: "192.168.1.0/24", TimeoutMs: 3000, Concurrency: 1})
	ttl := time.Until(time.UnixMilli(task.ExpireAt))
	if ttl < 2*time.Minute || ttl > 10*time.Minute+time.Second {
		t.Fatalf("TTL 超出范围: %v", ttl)
	}
}
