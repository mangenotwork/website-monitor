package nmaptask

import (
	"testing"
	"time"

	"website-monitor/monitor/nmapscan"
)

func testCfg() *nmapscan.Config {
	return &nmapscan.Config{Targets: []string{"1.1.1.1"}, Profile: nmapscan.ProfileService,
		Technique: nmapscan.TechniqueConnect, TimeoutMs: nmapscan.DefaultTimeoutMs}
}

func TestCreateAndComplete(t *testing.T) {
	m := NewManager()
	task := m.Create("", testCfg(), 5*time.Minute)
	if task.ID == "" || task.Status != StatusPending || task.Monitor != "" {
		t.Fatalf("创建异常: %+v", task)
	}

	res := &nmapscan.Result{Targets: []string{"1.1.1.1"}, Hosts: []nmapscan.HostItem{{Address: "1.1.1.1"}}}
	done, err := m.Complete(task.ID, "master", res)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != StatusDone || done.Result == nil {
		t.Fatalf("完成状态异常: %+v", done)
	}

	// 幂等：重复完成同一任务返回当前快照，不报错。
	if again, err := m.Complete(task.ID, "master", res); err != nil || again.Status != StatusDone {
		t.Fatalf("幂等完成异常: %v %+v", err, again)
	}

	// 节点不匹配。
	if _, err := m.Complete(task.ID, "probe-x", res); err == nil {
		t.Fatal("节点不匹配应拒绝")
	}
}

func TestCompleteRemoteMonitor(t *testing.T) {
	m := NewManager()
	task := m.Create("probe-1", testCfg(), 5*time.Minute)
	if _, err := m.Complete(task.ID, "probe-1", &nmapscan.Result{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Complete(task.ID, "master", &nmapscan.Result{}); err == nil {
		t.Fatal("远程任务不应接受 master 回传")
	}
	// 内置探针别名
	task2 := m.Create("内置探针", testCfg(), 5*time.Minute)
	if _, err := m.Complete(task2.ID, "builtin", &nmapscan.Result{}); err != nil {
		t.Fatalf("内置探针别名应视为同一节点: %v", err)
	}
}

func TestCancelAndExpire(t *testing.T) {
	m := NewManager()
	task := m.Create("", testCfg(), 5*time.Minute)
	if !m.Cancel(task.ID) {
		t.Fatal("pending 任务应可取消")
	}
	got, _ := m.Get(task.ID)
	if got.Status != StatusCanceled {
		t.Fatalf("取消状态异常: %+v", got)
	}
	if m.Cancel(task.ID) {
		t.Fatal("已取消任务不应再次取消")
	}
	if _, err := m.Complete(task.ID, "master", &nmapscan.Result{}); err == nil {
		t.Fatal("已取消任务不应接受结果")
	}

	// TTL 有 2 分钟下限；这里直接改 ExpireAt 模拟过期。
	expired := m.Create("probe-x", testCfg(), time.Second)
	if expired.ExpireAt < time.Now().Add(time.Minute).UnixMilli() {
		t.Fatalf("TTL 下限未生效: %d", expired.ExpireAt)
	}
	expired.ExpireAt = time.Now().Add(-time.Second).UnixMilli()
	gone, _ := m.Get(expired.ID)
	if gone.Status != StatusError {
		t.Fatalf("过期任务应转 error: %+v", gone)
	}
}

func TestFail(t *testing.T) {
	m := NewManager()
	task := m.Create("probe-1", testCfg(), 5*time.Minute)
	m.Fail(task.ID, "通知探针失败")
	got, _ := m.Get(task.ID)
	if got.Status != StatusError || got.Error != "通知探针失败" {
		t.Fatalf("Fail 异常: %+v", got)
	}
}
