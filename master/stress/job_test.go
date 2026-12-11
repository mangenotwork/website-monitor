package stress

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func allowPrivateStress(t *testing.T) {
	t.Helper()
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })
}

func waitJob(t *testing.T, job *Job, timeout time.Duration) {
	t.Helper()
	select {
	case <-job.Done():
	case <-time.After(timeout):
		t.Fatalf("压测任务未在 %v 内结束, status=%s", timeout, job.Status())
	}
}

func baseStressCfg(url string) *entity.StressTestConfig {
	return &entity.StressTestConfig{
		URL:          url,
		Method:       "GET",
		Concurrency:  2,
		DurationSec:  2,
		TimeoutMs:    3000,
		ExpectStatus: "2xx",
	}
}

func TestStressJobMaxRequestsAndConcurrency(t *testing.T) {
	allowPrivateStress(t)

	var mu sync.Mutex
	var current, peak int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		current++
		if current > peak {
			peak = current
		}
		mu.Unlock()
		time.Sleep(15 * time.Millisecond)
		mu.Lock()
		current--
		mu.Unlock()
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	cfg.Concurrency = 5
	cfg.DurationSec = 3
	cfg.MaxRequests = 100

	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 6*time.Second)

	run := job.Result()
	if run.Status != entity.StressStatusFinished {
		t.Fatalf("状态异常: %+v", run)
	}
	if run.Metrics.Total != 100 || run.Metrics.Success != 100 || run.Metrics.Errors != 0 {
		t.Fatalf("总量异常: %+v", run.Metrics)
	}
	if run.Metrics.Latency.P95Ms <= 0 || run.Metrics.RPS <= 0 {
		t.Fatalf("指标异常: %+v", run.Metrics)
	}
	mu.Lock()
	peakConcurrency := peak
	mu.Unlock()
	if peakConcurrency < 2 || peakConcurrency > 5 {
		t.Fatalf("实际并发=%d，未落在 2..5", peakConcurrency)
	}
}

// 连接被拒绝时，报告里要能看到原始错误信息，而不是只有一个分类计数。
func TestStressJobRecordsErrorLogs(t *testing.T) {
	allowPrivateStress(t)

	// 先监听再关闭，得到一个确定会被拒绝的地址
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg := baseStressCfg("http://" + addr + "/health")
	cfg.Concurrency = 3
	cfg.DurationSec = 1
	cfg.TimeoutMs = 1000
	cfg.MaxRequests = 3

	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 5*time.Second)

	run := job.Result()
	if run.Metrics.Errors == 0 {
		t.Fatalf("连接拒绝应计入错误: %+v", run.Metrics)
	}
	if len(run.Metrics.ErrorLogs) == 0 {
		t.Fatal("应记录错误明细")
	}
	for _, e := range run.Metrics.ErrorLogs {
		if e == nil || e.Msg == "" || e.Type == "" || e.Count < 1 {
			t.Fatalf("错误明细字段不完整: %+v", e)
		}
	}
}

func TestStressJobStop(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte("slow"))
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	cfg.Concurrency = 2
	cfg.DurationSec = 10
	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	time.Sleep(200 * time.Millisecond)

	if !job.Stop() {
		t.Fatal("运行中的任务应能停止")
	}
	waitJob(t, job, 3*time.Second)

	run := job.Result()
	if run.Status != entity.StressStatusStopped {
		t.Fatalf("状态=%s want stopped", run.Status)
	}
	if run.DurationMs > 2000 {
		t.Fatalf("停止后耗时过长: %dms", run.DurationMs)
	}
	if run.Metrics.Total == 0 {
		t.Fatalf("停止前应已完成部分请求: %+v", run.Metrics)
	}
}

func TestStressJobExpectStatusFailure(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	cfg.MaxRequests = 10
	cfg.DurationSec = 1
	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 4*time.Second)

	run := job.Result()
	if run.Metrics.Total != 10 || run.Metrics.Failed != 10 || run.Metrics.Success != 0 {
		t.Fatalf("失败计数异常: %+v", run.Metrics)
	}
	if run.Metrics.StatusCodes[500] != 10 {
		t.Fatalf("状态码分布异常: %+v", run.Metrics.StatusCodes)
	}
}

func TestStressJobDoesNotFollowRedirect(t *testing.T) {
	allowPrivateStress(t)

	var okHits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			atomic.AddInt64(&okHits, 1)
			_, _ = w.Write([]byte("ok"))
			return
		}
		http.Redirect(w, r, "/ok", http.StatusFound)
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL + "/redir")
	cfg.MaxRequests = 5
	cfg.DurationSec = 1
	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 4*time.Second)

	run := job.Result()
	if run.Metrics.Total != 5 || run.Metrics.StatusCodes[302] != 5 {
		t.Fatalf("302 未按不跟随跳转统计: %+v", run.Metrics)
	}
	if atomic.LoadInt64(&okHits) != 0 {
		t.Fatalf("压测不应跟随跳转，/ok 被请求了 %d 次", okHits)
	}
}

func TestStressJobConnectionErrors(t *testing.T) {
	allowPrivateStress(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	cfg := baseStressCfg("http://" + addr)
	cfg.Concurrency = 1
	cfg.MaxRequests = 5
	cfg.DurationSec = 2
	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 4*time.Second)

	run := job.Result()
	if run.Status != entity.StressStatusFinished {
		t.Fatalf("状态异常: %+v", run)
	}
	if run.Metrics.Errors != 5 || run.Metrics.Total != 5 {
		t.Fatalf("错误计数异常: %+v", run.Metrics)
	}
	if len(run.Metrics.ErrorTypes) == 0 {
		t.Fatalf("错误分类为空: %+v", run.Metrics)
	}
}

func TestStressJobQPSLimit(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	cfg.Concurrency = 5
	cfg.DurationSec = 1
	cfg.QPS = 20
	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 4*time.Second)

	run := job.Result()
	// 1 秒 20 QPS，考虑启动/收尾误差，允许 10-30
	if run.Metrics.Total < 10 || run.Metrics.Total > 30 {
		t.Fatalf("QPS 限制未生效: total=%d status=%s run=%+v", run.Metrics.Total, run.Status, run)
	}
}

func TestStressJobInsecureTLS(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cfg := baseStressCfg(srv.URL)
	cfg.InsecureTLS = true
	cfg.MaxRequests = 5
	cfg.DurationSec = 1
	job, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job.run()
	waitJob(t, job, 4*time.Second)
	if run := job.Result(); run.Metrics.Success != 5 {
		t.Fatalf("InsecureTLS 自签服务器应成功: %+v", run.Metrics)
	}

	// 关闭 InsecureTLS 后自签证书应失败，且归类为 tls
	cfg.InsecureTLS = false
	job2, err := newJob(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go job2.run()
	waitJob(t, job2, 4*time.Second)
	run := job2.Result()
	if run.Metrics.Errors != 5 {
		t.Fatalf("严格 TLS 应全部失败: %+v", run.Metrics)
	}
	if run.Metrics.ErrorTypes["tls"] != 5 {
		t.Fatalf("TLS 错误分类异常: %+v", run.Metrics.ErrorTypes)
	}
}

func TestStressManagerLimitAndCallback(t *testing.T) {
	allowPrivateStress(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	finished := make(chan *entity.StressTestRun, 1)
	m := NewManager(1)
	m.SetOnFinish(func(run *entity.StressTestRun) { finished <- run })

	cfg := baseStressCfg(srv.URL)
	cfg.DurationSec = 5
	job, err := m.Start(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Start(cfg); err == nil {
		t.Fatal("超过并发上限应报错")
	}
	if m.RunningCount() != 1 {
		t.Fatalf("运行中任务数=%d want 1", m.RunningCount())
	}

	// 先让任务实际发出一些请求，避免停止太快导致报告为空
	time.Sleep(150 * time.Millisecond)
	if !m.Stop(job.ID()) {
		t.Fatal("Stop 应返回 true")
	}
	select {
	case run := <-finished:
		if run.Status != entity.StressStatusStopped || run.Metrics.Total == 0 {
			t.Fatalf("回调报告异常: %+v", run)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("任务结束后没有调用持久化回调")
	}
	if m.RunningCount() != 0 {
		t.Fatalf("结束后运行数=%d", m.RunningCount())
	}
}
