package ccpreflight

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func TestManagerStartStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	m := NewManager()
	var finished *entity.CCPreflightRun
	m.SetOnFinish(func(run *entity.CCPreflightRun) { finished = run })
	task, err := m.Start(&entity.CCPreflightConfig{
		URL: srv.URL, Method: "GET", TimeoutMs: 1000,
		Concurrency: 1, DurationSec: 30, QPS: 5,
		StopOnBlock: true, BlockConsecutive: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if task == nil {
		t.Fatal("任务为空")
	}
	time.Sleep(300 * time.Millisecond)
	if !m.Stop(task.ID) {
		t.Fatal("运行中的任务应可停止")
	}
	select {
	case <-task.done:
	case <-time.After(5 * time.Second):
		t.Fatal("停止后任务未结束")
	}
	progress, ok := m.Get(task.ID)
	if !ok || progress.Status != entity.CCStatusStopped {
		t.Fatalf("停止后状态异常: %+v", progress)
	}
	if finished == nil || finished.Status != entity.CCStatusStopped {
		t.Fatalf("完成回调异常: %+v", finished)
	}
	if finished.Metrics == nil || finished.Metrics.StopReason == "" {
		t.Fatalf("缺少手动停止原因: %+v", finished.Metrics)
	}
}
