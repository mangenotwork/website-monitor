package dao

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSafeGetOK(t *testing.T) {
	SetAllowPrivateTargets(true)
	t.Cleanup(func() { SetAllowPrivateTargets(false) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "yes")
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	res, err := SafeGet(srv.URL)
	if err != nil {
		t.Fatal(err)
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
	if res.Ms <= 0 {
		t.Fatalf("耗时异常: %v", res.Ms)
	}
}

// 响应体必须截断，避免超大响应耗尽内存
func TestSafeGetBodyLimit(t *testing.T) {
	SetAllowPrivateTargets(true)
	t.Cleanup(func() { SetAllowPrivateTargets(false) })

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
	SetAllowPrivateTargets(true)
	t.Cleanup(func() { SetAllowPrivateTargets(false) })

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
