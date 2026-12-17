package ccpreflight

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func ccTestConfig(url string, duration int) *entity.CCPreflightConfig {
	return &entity.CCPreflightConfig{
		URL: url, Method: "GET", TimeoutMs: 1000,
		Concurrency: 3, DurationSec: duration, QPS: 30, MaxRequests: 0,
		RandomUA: true, RandomReferer: true, CacheBuster: true,
		StopOnBlock: true, BlockConsecutive: 3,
	}
}

func TestRunMetricsAndHeaders(t *testing.T) {
	var count int64
	var sawBuster, sawUA int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&count, 1)
		if r.URL.Query().Get("_cc") != "" {
			atomic.StoreInt64(&sawBuster, 1)
		}
		if strings.TrimSpace(r.Header.Get("User-Agent")) != "" {
			atomic.StoreInt64(&sawUA, 1)
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	cfg := ccTestConfig(srv.URL, 5)
	cfg.QPS = 10
	metrics, err := Run(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 测试机负载抖动可能产生个别超时，允许少量误差；重点是请求确实发出且大部分成功。
	if metrics.Total == 0 || metrics.Success < 9 || metrics.Success*10 < metrics.Total*9 {
		t.Fatalf("指标异常: %+v", metrics)
	}
	if atomic.LoadInt64(&sawBuster) != 1 {
		t.Fatal("未观察到 _cc 缓存穿透参数")
	}
	if atomic.LoadInt64(&sawUA) != 1 {
		t.Fatal("未观察到随机 UA")
	}
	if metrics.RPS <= 0 || metrics.StatusCodes[200] == 0 {
		t.Fatalf("RPS/状态码异常: %+v", metrics)
	}
}

func TestAutoStopOnBlock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
	}))
	defer srv.Close()

	cfg := ccTestConfig(srv.URL, 10)
	cfg.Concurrency = 2
	cfg.QPS = 50
	cfg.BlockConsecutive = 3
	start := time.Now()
	metrics, err := Run(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.Blocked < 3 {
		t.Fatalf("应记录至少 3 次拦截: %+v", metrics)
	}
	if !strings.Contains(metrics.StopReason, "拦截") {
		t.Fatalf("缺少自动停止原因: %q", metrics.StopReason)
	}
	if elapsed := time.Since(start); elapsed >= 10*time.Second {
		t.Fatalf("自动停止未生效: %v", elapsed)
	}
}

func TestMaxRequests(t *testing.T) {
	var count int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&count, 1)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	cfg := ccTestConfig(srv.URL, 5)
	cfg.MaxRequests = 5
	cfg.Concurrency = 2
	cfg.QPS = 50
	metrics, err := Run(context.Background(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.Total != 5 || atomic.LoadInt64(&count) != 5 {
		t.Fatalf("总请求上限异常: metrics=%d server=%d", metrics.Total, count)
	}
}

func TestVerdict(t *testing.T) {
	cases := []struct {
		m    *entity.CCPreflightMetrics
		want string
	}{
		{&entity.CCPreflightMetrics{Total: 0}, "未发出请求"},
		{&entity.CCPreflightMetrics{Total: 10, Blocked: 1, StatusCodes: map[int]int64{429: 1}}, "触发应用层拦截/限速"},
		{&entity.CCPreflightMetrics{Total: 10, Success: 10, StatusCodes: map[int]int64{200: 10}}, "未触发明显拦截"},
		{&entity.CCPreflightMetrics{Total: 10, StatusCodes: map[int]int64{500: 5, 200: 5}}, "服务端错误率升高"},
	}
	for _, c := range cases {
		if got := verdict(c.m); got != c.want {
			t.Fatalf("verdict=%q want %q", got, c.want)
		}
	}
}
