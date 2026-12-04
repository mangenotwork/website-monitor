package dao

import (
	"strings"
	"testing"
)

func TestCheckURLAllowedRejectsInternal(t *testing.T) {
	// 默认不允许内网
	SetAllowPrivateTargets(false)

	blocked := []string{
		"http://127.0.0.1/",
		"http://127.0.0.1:8080/x",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"http://172.16.0.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/",
		"http://0.0.0.0/",
	}
	for _, u := range blocked {
		if err := CheckURLAllowed(u); err == nil {
			t.Errorf("内网地址应被拒绝: %s", u)
		}
	}

	// 公网 IP 允许（不做真实请求，只做规则判断）
	for _, u := range []string{"http://1.1.1.1/", "https://8.8.8.8/"} {
		if err := CheckURLAllowed(u); err != nil {
			t.Errorf("公网地址应允许: %s err=%v", u, err)
		}
	}
}

func TestCheckURLAllowedRejectsBadScheme(t *testing.T) {
	for _, u := range []string{"", "   ", "ftp://example.com/x", "file:///etc/passwd", "javascript:alert(1)", "example.com"} {
		if err := CheckURLAllowed(u); err == nil {
			t.Errorf("非法地址应被拒绝: %q", u)
		}
	}
}

func TestAllowPrivateTargets(t *testing.T) {
	t.Cleanup(func() { SetAllowPrivateTargets(false) })

	SetAllowPrivateTargets(true)
	if err := CheckURLAllowed("http://10.0.0.1/"); err != nil {
		t.Fatalf("开启后内网地址应允许: %v", err)
	}
	// 云元数据地址始终禁止，避免误开内网后泄露凭据
	if err := CheckURLAllowed("http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("元数据地址必须始终拒绝")
	}
}

func TestCheckURLAllowedErrorMessage(t *testing.T) {
	SetAllowPrivateTargets(false)
	err := CheckURLAllowed("http://127.0.0.1/")
	if err == nil {
		t.Fatal("应返回错误")
	}
	if !strings.Contains(err.Error(), "不允许访问") {
		t.Fatalf("错误信息应可定位: %v", err)
	}
}
