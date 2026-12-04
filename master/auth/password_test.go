package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("S3cure-pass")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, passwordPrefix) {
		t.Fatalf("哈希缺少前缀: %q", hash)
	}
	if strings.Contains(hash, "S3cure-pass") {
		t.Fatal("哈希里不能出现明文")
	}

	ok, legacy := VerifyPassword(hash, "S3cure-pass")
	if !ok || legacy {
		t.Fatalf("正确口令应通过且不是 legacy: ok=%v legacy=%v", ok, legacy)
	}

	ok, _ = VerifyPassword(hash, "wrong-pass")
	if ok {
		t.Fatal("错误口令不应通过")
	}
}

// 相同口令每次哈希都不同（随机 salt），但都能校验通过
func TestHashPasswordUsesRandomSalt(t *testing.T) {
	h1, _ := HashPassword("same-pass")
	h2, _ := HashPassword("same-pass")
	if h1 == h2 {
		t.Fatal("盐未随机化，两次哈希相同")
	}
	if ok, _ := VerifyPassword(h1, "same-pass"); !ok {
		t.Fatal("h1 校验失败")
	}
	if ok, _ := VerifyPassword(h2, "same-pass"); !ok {
		t.Fatal("h2 校验失败")
	}
}

// 历史明文口令仍可登录，但必须返回 legacy=true 以便提示升级
func TestVerifyLegacyPlaintext(t *testing.T) {
	ok, legacy := VerifyPassword("123", "123")
	if !ok || !legacy {
		t.Fatalf("明文校验异常: ok=%v legacy=%v", ok, legacy)
	}
	if ok, _ := VerifyPassword("123", "1234"); ok {
		t.Fatal("错误明文不应通过")
	}

	// 空口令不能因为“都为空”而通过
	if ok, _ := VerifyPassword("", ""); ok {
		t.Fatal("空口令不应通过")
	}
}

func TestVerifyMalformedHash(t *testing.T) {
	cases := []string{
		passwordPrefix,
		passwordPrefix + "abc",
		passwordPrefix + "120000$onlysalt",
		passwordPrefix + "notanumber$c2FsdA$aGFzaA",
		passwordPrefix + "120000$!!!$aGFzaA",
		passwordPrefix + "120000$c2FsdA$",
	}
	for _, c := range cases {
		if ok, legacy := VerifyPassword(c, "x"); ok || legacy {
			t.Errorf("畸形哈希应拒绝: %q -> ok=%v legacy=%v", c, ok, legacy)
		}
	}
}

func TestIsWeakPassword(t *testing.T) {
	for _, p := range []string{"", "123", "123456", "admin", "password", "Admin123"} {
		if !IsWeakPassword(p) {
			t.Errorf("%q 应判定为弱口令", p)
		}
	}
	for _, p := range []string{"Wm7f-Qp2xR9t-Lk4", "a-long-random-passphrase"} {
		if IsWeakPassword(p) {
			t.Errorf("%q 不应判定为弱口令", p)
		}
	}
}

func TestIsHashedPassword(t *testing.T) {
	hash, _ := HashPassword("x")
	if !IsHashedPassword(hash) {
		t.Fatal("哈希应被识别")
	}
	if IsHashedPassword("123") || IsHashedPassword("") {
		t.Fatal("明文不应被识别为哈希")
	}
}
