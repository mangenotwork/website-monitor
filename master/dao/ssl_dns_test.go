package dao

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// ns → ms 必须是除以 1e6；原来除以 1e5 会把耗时放大 10 倍
func TestNsToMs(t *testing.T) {
	cases := map[int64]float64{
		0:             0,
		1_000_000:     1,    // 1ms
		10_000_000:    10,   // 10ms
		1_000_000_000: 1000, // 1s
		250_000:       0.25,
	}
	for ns, want := range cases {
		if got := nsToMs(ns); got != want {
			t.Errorf("nsToMs(%d)=%v want %v", ns, got, want)
		}
	}
}

// 自签/过期证书也要能读到，否则证书监测失去意义
func TestGetCertificateInfoSelfSigned(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	info, ok := GetCertificateInfo(srv.URL)
	if !ok {
		t.Fatal("自签证书也应采集成功")
	}
	if info.NotAfter <= time.Now().Unix() {
		t.Fatalf("NotAfter 异常: %d", info.NotAfter)
	}
	// httptest 内置证书的 NotBefore 就是 Unix 0，这里只校验时间关系与字段非空
	if info.NotAfter <= info.NotBefore {
		t.Fatalf("证书有效期异常: %+v", info)
	}
	if info.Issuer == "" || info.Subject == "" || info.Version == "" {
		t.Fatalf("证书字段不完整: %+v", info)
	}
	if info.Url != srv.URL {
		t.Fatalf("URL=%q", info.Url)
	}
}

// HTTP 站点没有证书，应明确返回 false
func TestGetCertificateInfoHTTP(t *testing.T) {
	info, ok := GetCertificateInfo("http://example.com")
	if ok {
		t.Fatal("HTTP 站点不应返回证书")
	}
	if info == nil {
		t.Fatal("应返回非空结构")
	}
}

// 无法握手的地址应返回 false 而不是 panic
func TestGetCertificateInfoDialFail(t *testing.T) {
	info, ok := GetCertificateInfo("https://127.0.0.1:1/")
	if ok {
		t.Fatal("不可达地址不应返回证书")
	}
	if info == nil {
		t.Fatal("应返回非空结构")
	}
}
