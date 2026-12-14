package certtask

import "testing"

func TestManagerLifecycle(t *testing.T) {
	m := NewManager()

	task := m.Create(2)
	if task == nil || task.Status != StatusPending || task.Total != 2 {
		t.Fatalf("创建任务异常: %+v", task)
	}

	m.Add(task.ID, &Result{HostID: "h1", Host: "https://a", Status: "ok", Days: 30})
	got, ok := m.Get(task.ID)
	if !ok || got.Done != 1 || got.Status != StatusPending {
		t.Fatalf("中途进度异常: %+v", got)
	}
	if len(got.Results) != 1 || got.Results[0].HostID != "h1" {
		t.Fatalf("结果未写入: %+v", got.Results)
	}

	m.Add(task.ID, &Result{HostID: "h2", Host: "https://b", Status: "expired", Days: -1})
	got, _ = m.Get(task.ID)
	if got.Status != StatusDone || got.Done != 2 || len(got.Results) != 2 {
		t.Fatalf("完成后状态异常: %+v", got)
	}
}

func TestManagerEmptyAndUnknown(t *testing.T) {
	m := NewManager()
	task := m.Create(0)
	if task.Status != StatusDone || task.Error == "" {
		t.Fatalf("空任务应直接完成并给出提示: %+v", task)
	}

	if _, ok := m.Get("not-exists"); ok {
		t.Fatal("不存在的任务不应返回")
	}

	// 任务已完成后再 Add 不应改变状态
	m.Add(task.ID, &Result{HostID: "h1"})
	got, _ := m.Get(task.ID)
	if len(got.Results) != 0 {
		t.Fatalf("已完成任务不应再追加结果: %+v", got)
	}
}

func TestManagerFail(t *testing.T) {
	m := NewManager()
	task := m.Create(3)
	m.Fail(task.ID, "读取站点列表失败")

	got, ok := m.Get(task.ID)
	if !ok || got.Status != StatusError || got.Error != "读取站点列表失败" {
		t.Fatalf("失败任务状态异常: %+v", got)
	}
}

func TestManagerCopyIsolation(t *testing.T) {
	m := NewManager()
	task := m.Create(1)
	m.Add(task.ID, &Result{HostID: "h1"})

	got, _ := m.Get(task.ID)
	got.Results[0].HostID = "mutated"
	again, _ := m.Get(task.ID)
	if again.Results[0].HostID != "h1" {
		t.Fatalf("Get 返回的结果不应与内部状态共享: %+v", again.Results)
	}
}
