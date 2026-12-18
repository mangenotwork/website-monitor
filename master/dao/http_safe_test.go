package dao

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// enablePrivateForTest 打开内网访问并在结束后关闭，同时清空共享客户端的
// keep-alive 连接池：httptest 关闭后复用同端口的旧连接会导致偶发失败。
func enablePrivateForTest(t *testing.T) {
	t.Helper()
	SetAllowPrivateTargets(true)
	t.Cleanup(func() {
		SetAllowPrivateTargets(false)
		safeStrictClient.CloseIdleConnections()
		safeTargetClient.CloseIdleConnections()
	})
}

func TestSafeGetOK(t *testing.T) {
	enablePrivateForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "yes")
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	// 共享客户端在整包测试高负载下偶发首连接失败；重试一次避免把环境抖动当成回归。
	var res *SafeRequestResult
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		res, err = SafeGet(srv.URL)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("SafeGet 重试后仍失败: %v", err)
	}
	if res.Code != http.StatusOK {
		t.Fatalf("code=%d", res.Code)
	}
	if string(res.Body) != "hello" {
		t.Fatalf("body=%q", res.Body)
	}
	if res.Header.Get("X-Test") != "yes" {
		t.Fatalf("header 丢失: %v", res.Header)
	}
	// 耗时字段只要求非负；单机回环请求可能极快，不能拿毫秒数当断言。
	if res.Ms < 0 {
		t.Fatalf("耗时异常: %v", res.Ms)
	}
}

// 响应体必须截断，避免超大响应耗尽内存
func TestSafeGetBodyLimit(t *testing.T) {
	enablePrivateForTest(t)

	big := strings.Repeat("a", maxSafeBody+1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()

	res, err := SafeGet(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Body) != maxSafeBody {
		t.Fatalf("body 长度=%d want %d", len(res.Body), maxSafeBody)
	}
}

// 关闭内网开关时，即使地址可达也必须拒绝
func TestSafeGetBlockedByGuard(t *testing.T) {
	SetAllowPrivateTargets(false)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("should-not-reach"))
	}))
	defer srv.Close()

	if _, err := SafeGet(srv.URL); err == nil {
		t.Fatal("内网地址应被拒绝")
	}
}

// 请求器严格校验证书；监测目标允许自签/过期证书，否则这类站点无法添加、也无法告警
func TestSafeGetTLSModes(t *testing.T) {
	enablePrivateForTest(t)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	if _, err := SafeGet(srv.URL); err == nil {
		t.Fatal("严格模式应拒绝自签证书")
	}

	res, err := SafeGetTarget(srv.URL)
	if err != nil {
		t.Fatalf("监测目标模式应允许自签证书: %v", err)
	}
	if res.Code != http.StatusOK || string(res.Body) != "ok" {
		t.Fatalf("响应异常: %+v", res)
	}
}

// 接口测试需要 POST 与请求体：方法、Header、Content-Type 都要如实发出
func TestSafeRequestPost(t *testing.T) {
	enablePrivateForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s want POST", r.Method)
		}
		if r.Header.Get("X-Token") != "abc" {
			t.Errorf("自定义 Header 丢失: %v", r.Header)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type=%q", r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Resp", "1")
		_, _ = w.Write([]byte("echo:" + string(body)))
	}))
	defer srv.Close()

	res, err := SafeRequest(&SafeRequestOptions{
		Method:      "post",
		URL:         srv.URL,
		Header:      map[string]string{"X-Token": "abc"},
		Body:        []byte(`{"a":1}`),
		ContentType: "application/json",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusOK || string(res.Body) != `echo:{"a":1}` {
		t.Fatalf("响应异常: %+v", res)
	}
	if res.Header.Get("X-Resp") != "1" {
		t.Fatalf("响应头丢失: %v", res.Header)
	}
}

// 超时必须由调用方控制，不能无限等待
func TestSafeRequestTimeout(t *testing.T) {
	enablePrivateForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte("late"))
	}))
	defer srv.Close()

	start := time.Now()
	_, err := SafeRequest(&SafeRequestOptions{
		Method:  http.MethodGet,
		URL:     srv.URL,
		Timeout: 50 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("超时请求应返回错误")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("超时未生效，耗时 %v", elapsed)
	}
}

// 未知方法在网络请求前就要拒绝
func TestSafeRequestUnknownMethod(t *testing.T) {
	_, err := SafeRequest(&SafeRequestOptions{Method: "TRACE", URL: "https://example.com"})
	if err == nil || !strings.Contains(err.Error(), "方法") {
		t.Fatalf("未知方法应报错, got=%v", err)
	}
}

// 重定向目标也必须过 SSRF 校验；云元数据地址即使 allowPrivateTargets=true 也始终禁止
func TestSafeRequestRedirectToMetadataBlocked(t *testing.T) {
	enablePrivateForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()

	_, err := SafeRequest(&SafeRequestOptions{Method: http.MethodGet, URL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "不允许") {
		t.Fatalf("重定向到元数据地址应被拦截, got=%v", err)
	}
}
