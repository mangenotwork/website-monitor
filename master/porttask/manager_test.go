package porttask

import (
	"testing"
	"time"

	"website-monitor/monitor/portscan"
)

func testConfig() *portscan.Config {
	return &portscan.Config{Host: "example.com", Protocol: portscan.ProtocolTCP, Ports: []int{80}, TimeoutMs: 1000, Concurrency: 1}
}

func TestManagerLifecycle(t *testing.T) {
	m := NewManager()

	task := m.Create("probe1", testConfig())
	got, ok := m.Get(task.ID)
	if !ok || got.Status != StatusPending || got.Monitor != "probe1" {
		t.Fatalf("创建任务异常: %+v", got)
	}

	res := &portscan.Result{Host: "example.com", Protocol: "tcp", Open: 1, Ports: []*portscan.PortResult{{Port: 80, State: portscan.StateOpen}}}
	done, err := m.Complete(task.ID, "probe1", res)
	if err != nil || done.Status != StatusDone || done.Result == nil {
		t.Fatalf("完成任务异常: %+v err=%v", done, err)
	}
	// 重复回传幂等
	if _, err := m.Complete(task.ID, "probe1", res); err != nil {
		t.Fatalf("重复回传应幂等: %v", err)
	}

	// 节点不匹配
	task2 := m.Create("probe2", testConfig())
	if _, err := m.Complete(task2.ID, "probe3", res); err == nil {
		t.Fatal("节点不匹配应报错")
	}

	// 本机任务只允许 master 完成；任意探针/空节点都应拒绝
	local := m.Create("", testConfig())
	for _, monitor := range []string{"probe1", ""} {
		if _, err := m.Complete(local.ID, monitor, res); err == nil {
			t.Fatalf("本机任务不应接受节点 %q", monitor)
		}
	}
	if _, err := m.Complete(local.ID, "master", res); err != nil {
		t.Fatalf("本机任务应接受 master: %v", err)
	}

	// 远端任务必须带非空节点
	remote := m.Create("probe1", testConfig())
	if _, err := m.Complete(remote.ID, "", res); err == nil {
		t.Fatal("远端任务不应接受空节点")
	}

	// 内置探针两种名字视为同一节点
	task3 := m.Create("builtin", testConfig())
	if _, err := m.Complete(task3.ID, "内置探针", res); err != nil {
		t.Fatalf("内置探针别名应允许: %v", err)
	}

	// 空结果标记失败而不是 done
	task4 := m.Create("probe1", testConfig())
	if done, err := m.Complete(task4.ID, "probe1", nil); err != nil || done.Status != StatusError {
		t.Fatalf("空结果应标记 error: %+v err=%v", done, err)
	}

	// Fail 只在 pending 生效
	task5 := m.Create("probe1", testConfig())
	m.Fail(task5.ID, "通知失败")
	if got, _ := m.Get(task5.ID); got.Status != StatusError || got.Error != "通知失败" {
		t.Fatalf("Fail 异常: %+v", got)
	}

	// pending 超时会自动转 error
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
	// 5000 个端口、单端口 5s、并发 1：估算约 6.9 小时，TTL 应覆盖整个扫描
	cfg := &portscan.Config{Ports: make([]int, 5000), TimeoutMs: portscan.MaxTimeoutMs, Concurrency: 1}
	for i := range cfg.Ports {
		cfg.Ports[i] = i + 1
	}
	task := m.Create("probe1", cfg)
	ttl := time.Until(time.UnixMilli(task.ExpireAt))
	if ttl < 6*time.Hour || ttl > maxTaskTTL+time.Second {
		t.Fatalf("长扫描 TTL 超出范围: %v", ttl)
	}
}

// 长时间 pending 的任务不能被 cleanup 提前删除，否则扫描结束后结果无处可写。
func TestCleanupKeepsRunningTask(t *testing.T) {
	m := NewManager()
	pending := m.Create("probe1", &portscan.Config{Ports: []int{80}, TimeoutMs: 1000, Concurrency: 1})

	m.mu.Lock()
	pending.Updated = time.Now().Add(-time.Hour).UnixMilli()
	pending.ExpireAt = time.Now().Add(time.Hour).UnixMilli()
	pending.Status = StatusPending
	m.mu.Unlock()

	_ = m.Create("probe1", &portscan.Config{Ports: []int{443}, TimeoutMs: 1000, Concurrency: 1}) // 触发 cleanup
	if _, ok := m.Get(pending.ID); !ok {
		t.Fatal("运行中的长任务被 cleanup 误删")
	}
}
