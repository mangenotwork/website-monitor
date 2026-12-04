package dao

import (
	"strings"
	"testing"

	"website-monitor/master/entity"
)

// 授权码落库必须是密文，读取时自动还原
func TestMailAuthCodeEncrypted(t *testing.T) {
	withTempDB(t, "./_mail_secure.db")
	SetConfigSecret("unit-test-config-secret")

	m := NewMail()
	if err := m.SetMail(&entity.Mail{
		Open: true, Host: "smtp.qq.com", From: "a@b.com", AuthCode: "super-secret", ToList: "c@d.com", Port: 465,
	}); err != nil {
		t.Fatal(err)
	}

	var raw entity.Mail
	if err := DB.Get(MailTable, MailConfKeyName, &raw); err != nil {
		t.Fatal(err)
	}
	if !IsEncryptedSecret(raw.AuthCode) {
		t.Fatalf("落库授权码未加密: %q", raw.AuthCode)
	}
	if strings.Contains(raw.AuthCode, "super-secret") {
		t.Fatal("落库内容包含明文")
	}

	got, err := m.GetMail()
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthCode != "super-secret" {
		t.Fatalf("读取未解密: %q", got.AuthCode)
	}
	if !m.IsMail() {
		t.Fatal("配置完整时应可用")
	}
}

// 历史明文配置仍可读取（升级兼容）
func TestMailAuthCodeLegacyPlaintext(t *testing.T) {
	withTempDB(t, "./_mail_legacy.db")
	SetConfigSecret("unit-test-config-secret")

	if err := DB.Set(MailTable, MailConfKeyName, &entity.Mail{
		Open: true, Host: "smtp.qq.com", From: "a@b.com", AuthCode: "legacy-plain", ToList: "c@d.com",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := NewMail().GetMail()
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthCode != "legacy-plain" {
		t.Fatalf("历史明文应原样返回: %q", got.AuthCode)
	}
}

func TestSecretRoundTrip(t *testing.T) {
	SetConfigSecret("key-1")

	enc, err := EncryptSecret("hello")
	if err != nil {
		t.Fatal(err)
	}
	if enc == "hello" || !IsEncryptedSecret(enc) {
		t.Fatalf("加密结果异常: %q", enc)
	}

	plain, err := DecryptSecret(enc)
	if err != nil || plain != "hello" {
		t.Fatalf("解密失败: %q err=%v", plain, err)
	}

	// 换密钥后解不开，但不能 panic
	SetConfigSecret("key-2")
	if _, err := DecryptSecret(enc); err == nil {
		t.Fatal("换密钥后应解密失败")
	}
}
