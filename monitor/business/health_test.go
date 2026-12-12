package business

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTestItem 构造一个只做 Health 检查的站点：Ping / 对照组留空，
// 这样 Put 在 defaultClient 为 nil 时是空操作，不需要真实 UDP。
func newTestItem(host string, slowMs int) *WebsiteItem {
	return &WebsiteItem{
		Website: &Website{
			Host:                    host,
			HostID:                  "h-test",
			MonitorRate:             15,
			WebsiteSlowResponseTime: slowMs,
		},
	}
}

func TestMonitorHealthPassed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 3000)
	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL, MonitorName: "p1"}

	// 预置上一阶段的脏数据，确认 Health 阶段不会串台
	mLog.UriType = URIRandom
	mLog.Uri = "https://old/uri"
	mLog.UriCode = 404
	mLog.UriMs = 999
	mLog.Msg = "old-msg"
	mLog.AlertType = AlertTypeCode
	mLog.LogType = LogTypeAlert

	item.MonitorHealthUri(mLog)

	if mLog.UriType != URIHealth || mLog.Uri != srv.URL {
		t.Fatalf("阶段字段异常: %+v", mLog)
	}
	if mLog.UriCode != 200 {
		t.Fatalf("code=%d want 200", mLog.UriCode)
	}
	if mLog.LogType != LogTypeInfo || mLog.Msg != "passed" || mLog.AlertType != AlertTypeNone {
		t.Fatalf("正常站点判定异常: logType=%q msg=%q alertType=%q", mLog.LogType, mLog.Msg, mLog.AlertType)
	}
	if mLog.Metrics == nil || mLog.Metrics.TotalMs < 0 {
		t.Fatalf("metrics 未采集: %+v", mLog.Metrics)
	}
}

func TestMonitorHealthCodeAlert(t *testing.T) {
	for _, code := range []int{400, 404, 500, 503} {
		code := code
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))

		item := newTestItem(srv.URL, 3000)
		mLog := &MonitorLog{HostId: "h-test", Host: srv.URL}
		item.MonitorHealthUri(mLog)

		if mLog.LogType != LogTypeAlert || mLog.AlertType != AlertTypeCode {
			t.Errorf("状态码 %d 应产生 code 报警: logType=%q alertType=%q", code, mLog.LogType, mLog.AlertType)
		}
		if !strings.Contains(mLog.Msg, "状态码") {
			t.Errorf("状态码 %d 报警消息异常: %q", code, mLog.Msg)
		}
		if mLog.UriCode != code {
			t.Errorf("码值未记录: got %d want %d", mLog.UriCode, code)
		}
		srv.Close()
	}
}

// 3xx / 401 / 403 / 429 目前不算报警，这里固化口径。
func TestMonitorHealthNonAlertCodes(t *testing.T) {
	for _, code := range []int{301, 401, 403, 429} {
		code := code
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))

		item := newTestItem(srv.URL, 3000)
		mLog := &MonitorLog{HostId: "h-test", Host: srv.URL}
		item.MonitorHealthUri(mLog)

		if mLog.LogType != LogTypeInfo {
			t.Errorf("状态码 %d 不应报警，实际 logType=%q msg=%q", code, mLog.LogType, mLog.Msg)
		}
		srv.Close()
	}
}

func TestMonitorHealthSlowResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("slow"))
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 50)
	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL}
	item.MonitorHealthUri(mLog)

	if mLog.LogType != LogTypeAlert || mLog.AlertType != AlertTypeTimeout {
		t.Fatalf("慢响应应产生 timeout 报警: logType=%q alertType=%q ms=%d", mLog.LogType, mLog.AlertType, mLog.UriMs)
	}
	if !strings.Contains(mLog.Msg, "响应时间超过设置的报警时间(50ms)") {
		t.Fatalf("慢响应消息异常: %q", mLog.Msg)
	}
}

// 5xx 会重试一次，最终成功则不应报警
func TestMonitorHealthRetryOn500(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 3000)
	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL}
	item.MonitorHealthUri(mLog)

	if got := atomic.LoadInt32(&n); got != 2 {
		t.Fatalf("5xx 应重试一次，实际请求 %d 次", got)
	}
	if mLog.LogType != LogTypeInfo || mLog.Msg != "passed" {
		t.Fatalf("重试成功后应判定正常: %+v", mLog)
	}
}

// 4xx 是明确结果，不应重试
func TestMonitorHealthNoRetryOn404(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 3000)
	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL}
	item.MonitorHealthUri(mLog)

	if got := atomic.LoadInt32(&n); got != 1 {
		t.Fatalf("4xx 不应重试，实际请求 %d 次", got)
	}
	if mLog.AlertType != AlertTypeCode {
		t.Fatalf("404 应产生 code 报警: %q", mLog.AlertType)
	}
}

// 对照组与站点同域名时跳过，避免自己跟自己比
func TestContrastActiveSkipsSameTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 3000)
	item.ContrastUrl = srv.URL + "/"

	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL}
	if item.ContrastActive(mLog) {
		t.Fatal("同目标不应执行对照组")
	}
	if mLog.ContrastUriCode != 0 {
		t.Fatalf("跳过时不应写对照组状态: %+v", mLog)
	}
}

func TestContrastActiveRecordsResult(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer ok.Close()

	item := newTestItem("https://target.com", 3000)
	item.ContrastUrl = ok.URL
	item.ContrastTime = 2000

	mLog := &MonitorLog{HostId: "h-test", Host: "https://target.com"}
	if item.ContrastActive(mLog) {
		t.Fatal("对照组正常时不应报警")
	}
	if mLog.ContrastUriCode != 200 {
		t.Fatalf("对照组状态码未记录: %+v", mLog)
	}
}

// 对照组失败只记系统日志，不产生报警（对照组异常属于探针侧网络问题，不该报站点故障）
func TestContrastActiveFailureIsSystemLog(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer bad.Close()

	item := newTestItem("https://target.com", 3000)
	item.ContrastUrl = bad.URL
	item.ContrastTime = 2000

	mLog := &MonitorLog{HostId: "h-test", Host: "https://target.com", UriType: URIHealth}
	if !item.ContrastActive(mLog) {
		t.Fatal("对照组 404 应判定异常")
	}
	// ContrastActive 只记录问题，不再改 mLog（写日志由 runBaseline 统一处理）
	if len(item.baselineProblems) == 0 {
		t.Fatalf("应记录基线问题: %+v", item)
	}
	if !strings.Contains(item.baselineProblems[0], "对照组异常") {
		t.Fatalf("基线问题描述异常: %q", item.baselineProblems[0])
	}

	// runBaseline 汇总成系统日志，且连续异常次数递增
	item.runBaseline(mLog)
	if mLog.LogType != LogTypeSystem || mLog.AlertType != AlertTypeNone {
		t.Fatalf("对照组异常应写系统日志而不是报警: %+v", mLog)
	}
	if !strings.Contains(mLog.Msg, "连续第 1 次") {
		t.Fatalf("系统日志应带连续次数: %q", mLog.Msg)
	}
}

// 连续异常的次数要在系统日志里体现出来，恢复时也要有一条记录。
func TestBaselineStreakInSystemLog(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer ok.Close()

	item := newTestItem("https://target.com", 3000)
	item.ContrastUrl = bad.URL
	item.ContrastTime = 2000

	// 连续 3 轮异常：第 N 轮的日志应写「连续第 N 次」
	for i := 1; i <= 3; i++ {
		mLog := &MonitorLog{HostId: "h-test", Host: "https://target.com", UriType: URIHealth}
		item.runBaseline(mLog)
		want := fmt.Sprintf("连续第 %d 次", i)
		if mLog.LogType != LogTypeSystem || !strings.Contains(mLog.Msg, want) {
			t.Fatalf("第 %d 轮系统日志异常: type=%q msg=%q", i, mLog.LogType, mLog.Msg)
		}
	}
	if got := atomic.LoadInt32(&item.probeStreak); got != 3 {
		t.Fatalf("连续次数=%d want 3", got)
	}

	// 恢复正常：再写一条恢复记录，并把计数清零
	item.ContrastUrl = ok.URL
	mLog := &MonitorLog{HostId: "h-test", Host: "https://target.com", UriType: URIHealth}
	item.runBaseline(mLog)
	if mLog.LogType != LogTypeSystem || !strings.Contains(mLog.Msg, "恢复正常") {
		t.Fatalf("恢复应写系统日志: type=%q msg=%q", mLog.LogType, mLog.Msg)
	}
	if !strings.Contains(mLog.Msg, "此前连续 3 次") {
		t.Fatalf("恢复日志应带上此前的连续次数: %q", mLog.Msg)
	}
	if got := atomic.LoadInt32(&item.probeStreak); got != 0 {
		t.Fatalf("恢复后计数应清零，实际 %d", got)
	}
}

// 站点慢响应 + 对照组也慢：判定为探针网络波动，只写标注日志，不产生报警
func TestMonitorHealthSlowWithSlowContrastAnnotated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("slow"))
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 50)
	item.ContrastUrl = "https://contrast.example.com"
	item.ContrastTime = 100

	// 本轮对照组已测得 120ms，超过其 100ms 阈值
	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL, ContrastUriMs: 120}
	item.MonitorHealthUri(mLog)

	if mLog.LogType != LogTypeInfo || mLog.AlertType != AlertTypeNone {
		t.Fatalf("两边同时变慢不应报警: logType=%q alertType=%q msg=%q", mLog.LogType, mLog.AlertType, mLog.Msg)
	}
	if !strings.Contains(mLog.Msg, "疑似网络波动") || !strings.Contains(mLog.Msg, "目标网站与对照组同时出现延迟现象") {
		t.Fatalf("标注日志缺少疑似网络波动说明: %q", mLog.Msg)
	}
	if mLog.UriMs <= 50 || mLog.UriCode != 200 {
		t.Fatalf("慢响应样本应完整记录: code=%d ms=%d", mLog.UriCode, mLog.UriMs)
	}
}

// 站点慢、对照组正常：仍是站点自身问题，照常报警
func TestMonitorHealthSlowWithFastContrastAlerts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("slow"))
	}))
	defer srv.Close()

	item := newTestItem(srv.URL, 50)
	item.ContrastUrl = "https://contrast.example.com"
	item.ContrastTime = 100

	mLog := &MonitorLog{HostId: "h-test", Host: srv.URL, ContrastUriMs: 50}
	item.MonitorHealthUri(mLog)

	if mLog.LogType != LogTypeAlert || mLog.AlertType != AlertTypeTimeout {
		t.Fatalf("对照组正常时慢响应仍应报警: logType=%q alertType=%q", mLog.LogType, mLog.AlertType)
	}
}

func TestContrastSlow(t *testing.T) {
	item := newTestItem("https://target.com", 3000)
	item.ContrastTime = 100

	cases := []struct {
		name string
		url  string
		ms   int64
		want bool
	}{
		{"未配置对照组", "", 500, false},
		{"与站点同目标", "https://target.com/", 500, false},
		{"对照组未测到耗时", "https://contrast.example.com", 0, false},
		{"低于阈值", "https://contrast.example.com", 99, false},
		{"等于阈值", "https://contrast.example.com", 100, true},
		{"超过阈值", "https://contrast.example.com", 150, true},
	}
	for _, c := range cases {
		mLog := &MonitorLog{HostId: "h-test", Host: "https://target.com", ContrastUriMs: c.ms}
		item.ContrastUrl = c.url
		if got := item.contrastSlow(mLog); got != c.want {
			t.Errorf("%s: contrastSlow=%v want %v", c.name, got, c.want)
		}
	}
}

func TestPingActiveSkipsWhenEmpty(t *testing.T) {
	item := newTestItem("https://a.com", 3000)
	if _, ok := item.PingActive(&MonitorLog{HostId: "h-test"}); !ok {
		t.Fatal("未配置 Ping 时应直接通过")
	}
}
