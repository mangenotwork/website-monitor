package stress

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"website-monitor/master/entity"
	"website-monitor/master/stressguard"
)

// 压测启动即进入影响窗口，结束后（含 grace）退出；目标站点按 host 识别。
func TestManagerRegistersStressGuard(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	cfg.Concurrency = 2
	cfg.DurationSec = 2
	cfg.MaxRequests = 20

	m := NewManager(1)
	job, err := m.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if !stressguard.Active() {
		t.Fatal("压测开始后应处于 stressguard 影响窗口")
	}
	if imp := stressguard.Analyze("node1", "1.2.3.4", srv.URL); imp.Reason == "" || !imp.All {
		t.Fatalf("压测目标站点应被识别: %+v", imp)
	}
	if imp := stressguard.Analyze("内置探针", "", "https://other.com"); imp.Reason == "" {
		t.Fatalf("内置探针在压测期间应受影响: %+v", imp)
	}

	waitJob(t, job, 5*time.Second)
	if job.Status() != entity.StressStatusFinished {
		t.Fatalf("状态异常: %s", job.Status())
	}
}
