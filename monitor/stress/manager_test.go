package stress

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/monitor/stressmodel"
)

// 压测启动时 onStart 钩子被调用，结束后 release 一定执行（供 master 登记影响窗口）。
func TestManagerStartHook(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	started := make(chan string, 1)
	released := make(chan struct{}, 1)

	m := NewManager(1)
	m.SetOnStart(func(jobID, targetURL string) func() {
		started <- jobID
		return func() { released <- struct{}{} }
	})

	cfg := baseStressCfg(srv.URL)
	cfg.MaxRequests = 10
	cfg.DurationSec = 1
	job, err := m.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case id := <-started:
		if id != job.ID() {
			t.Fatalf("钩子收到 jobID=%q want %q", id, job.ID())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("onStart 钩子未调用")
	}

	waitJob(t, job, 5*time.Second)
	if job.Status() != stressmodel.StressStatusFinished {
		t.Fatalf("状态异常: %s", job.Status())
	}

	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("release 未在任务结束后调用")
	}
}
