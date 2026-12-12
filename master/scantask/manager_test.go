package scantask

import (
	"testing"
	"time"
)

func TestCreateAndGet(t *testing.T) {
	m := NewManager()
	cfg := map[string]any{"target": "10.0.0.0/30"}
	task := m.Create(KindIcmp, "p1", cfg, 5*time.Minute)

	if task.ID == "" || task.Status != StatusPending {
		t.Fatalf("任务创建异常: %+v", task)
	}
	if task.Kind != KindIcmp || task.Monitor != "p1" {
		t.Fatalf("任务属性异常: %+v", task)
	}
	if task.ExpireAt <= task.Created {
		t.Fatalf("过期时间应大于创建时间: %+v", task)
	}

	got, ok := m.Get(task.ID)
	if !ok || got.ID != task.ID {
		t.Fatal("读取任务失败")
	}

	// 类型不匹配时视为不存在，避免跨工具串任务
	if _, ok := m.GetByKind(KindWWW, task.ID); ok {
		t.Fatal("类型不匹配不应返回任务")
	}
	if _, ok := m.GetByKind(KindIcmp, task.ID); !ok {
		t.Fatal("类型匹配应返回任务")
	}
}

func TestCompleteNodeBinding(t *testing.T) {
	m := NewManager()

	// 远程任务：只接受同名节点
	remote := m.Create(KindWWW, "p1", nil, time.Minute)
	if _, err := m.Complete(remote.ID, "", nil); err == nil {
		t.Fatal("空节点回传应被拒绝")
	}
	if _, err := m.Complete(remote.ID, "p2", map[string]any{}); err == nil {
		t.Fatal("异节点回传应被拒绝")
	}
	if _, err := m.Complete(remote.ID, "p1", map[string]any{"ok": true}); err != nil {
		t.Fatalf("同节点回传应成功: %v", err)
	}

	// 本机任务：只接受 master
	local := m.Create(KindIcmp, "", nil, time.Minute)
	if _, err := m.Complete(local.ID, "p1", nil); err == nil {
		t.Fatal("本机任务不接受探针回传")
	}
	if _, err := m.Complete(local.ID, "master", map[string]any{}); err != nil {
		t.Fatalf("本机回传应成功: %v", err)
	}
}

func TestCompleteIdempotent(t *testing.T) {
	m := NewManager()
	task := m.Create(KindIcmp, "p1", nil, time.Minute)

	if _, err := m.Complete(task.ID, "p1", "first"); err != nil {
		t.Fatal(err)
	}
	// 重复回传：幂等成功，且结果不被覆盖
	if _, err := m.Complete(task.ID, "p1", "second"); err != nil {
		t.Fatalf("重复回传应幂等成功: %v", err)
	}
	got, _ := m.Get(task.ID)
	if got.Status != StatusDone || got.Result != "first" {
		t.Fatalf("重复回传不应覆盖结果: %+v", got)
	}
}

func TestCompleteAfterError(t *testing.T) {
	m := NewManager()
	task := m.Create(KindWWW, "p1", nil, time.Minute)
	m.Fail(task.ID, "通知探针失败")

	if _, err := m.Complete(task.ID, "p1", nil); err == nil {
		t.Fatal("已失败的任务不应接受回传")
	}
}

func TestGetExpiresPending(t *testing.T) {
	m := NewManager()
	// ttl 极短，读取时应已过期
	task := m.Create(KindIcmp, "p1", nil, 10*time.Millisecond)
	time.Sleep(30 * time.Millisecond)

	got, ok := m.Get(task.ID)
	if !ok {
		t.Fatal("过期任务仍应可读取（转为 error）")
	}
	if got.Status != StatusError || got.Error == "" {
		t.Fatalf("超时任务应转 error: %+v", got)
	}
}

func TestSameMonitorBuiltin(t *testing.T) {
	m := NewManager()
	task := m.Create(KindIcmp, "builtin", nil, time.Minute)

	for _, name := range []string{"builtin", "内置探针", "BUILTIN"} {
		m2 := NewManager()
		_ = m2
		if !sameMonitor("builtin", name) {
			t.Errorf("内置探针两种写法应等价: %q", name)
		}
	}
	if sameMonitor("p1", "p2") {
		t.Fatal("不同节点不应等价")
	}
	_ = task
}

func TestNewIDPrefix(t *testing.T) {
	if id := NewID(KindIcmp); id[:5] != "icmp-" {
		t.Fatalf("ICMP 任务 ID 前缀异常: %s", id)
	}
	if id := NewID(KindWWW); id[:4] != "www-" {
		t.Fatalf("WWW 任务 ID 前缀异常: %s", id)
	}
	// 唯一性
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id := NewID(KindIcmp)
		if seen[id] {
			t.Fatalf("任务 ID 重复: %s", id)
		}
		seen[id] = true
	}
}

func TestCleanupKeepsPending(t *testing.T) {
	m := NewManager()
	// 未过期的 pending 任务不能被清理
	task := m.Create(KindIcmp, "p1", nil, time.Hour)
	for i := 0; i < 5; i++ {
		m.Create(KindWWW, "p1", nil, time.Hour)
	}
	if _, ok := m.Get(task.ID); !ok {
		t.Fatal("未过期的 pending 任务不应被清理")
	}
}
