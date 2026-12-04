package business

import (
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

// 对照组失败只产生 Probe 报警，不改站点 Health 结论
func TestContrastActiveFailureIsProbeAlert(t *testing.T) {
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
	if mLog.UriType != URIProbe || mLog.AlertType != AlertTypeProbe || mLog.LogType != LogTypeAlert {
		t.Fatalf("对照组失败应转成 Probe 报警: %+v", mLog)
	}
	if !strings.Contains(mLog.Msg, "对照组异常") {
		t.Fatalf("对照组消息异常: %q", mLog.Msg)
	}
}

func TestPingActiveSkipsWhenEmpty(t *testing.T) {
	item := newTestItem("https://a.com", 3000)
	if _, ok := item.PingActive(&MonitorLog{HostId: "h-test"}); !ok {
		t.Fatal("未配置 Ping 时应直接通过")
	}
}
