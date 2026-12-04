package auth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const testSecret = "unit-test-secret-8f3a1c2b"

func initTestAuth(t *testing.T) {
	t.Helper()
	Init(Config{
		JWTSecret:        testSecret,
		JWTExpireSeconds: 3600,
		DataToken:        "data-token",
	})
}

func TestIssueAndParse(t *testing.T) {
	initTestAuth(t)

	token, err := Issue("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(token, ".") != 2 {
		t.Fatalf("JWT 应该是三段: %q", token)
	}

	claims, err := Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "admin" || claims.Name != "admin" {
		t.Fatalf("claims 异常: %+v", claims)
	}

	// 标准 exp 必须存在且是未来时间，否则又会退化成永不过期
	if claims.ExpiresAt <= time.Now().Unix() {
		t.Fatalf("exp 未正确签发: %d", claims.ExpiresAt)
	}

	// 载荷里必须能看到标准字段 exp，而不是自定义 Expire
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["exp"]; !ok {
		t.Fatalf("载荷缺少标准 exp: %s", string(payload))
	}
	if _, ok := raw["Expire"]; ok {
		t.Fatalf("不应再写自定义 Expire: %s", string(payload))
	}
}

func TestParseExpired(t *testing.T) {
	initTestAuth(t)

	token, err := IssueWithTTL("admin", "admin", -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(token); err != ErrExpiredToken {
		t.Fatalf("过期令牌应返回 ErrExpiredToken, got %v", err)
	}
}

func TestParseRejectsTamperedPayload(t *testing.T) {
	initTestAuth(t)

	token, _ := Issue("admin", "admin")
	parts := strings.Split(token, ".")

	// 把 subject 改成 root，签名不变
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	_ = json.Unmarshal(payload, &claims)
	claims["sub"] = "root"
	changed, _ := json.Marshal(claims)
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString(changed) + "." + parts[2]

	if _, err := Parse(tampered); err != ErrInvalidToken {
		t.Fatalf("篡改载荷应校验失败, got %v", err)
	}
}

func TestParseRejectsAlgNone(t *testing.T) {
	initTestAuth(t)

	// 手工构造 alg=none 的令牌
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"root","exp":9999999999}`))
	token := head + "." + payload + "."

	if _, err := Parse(token); err != ErrInvalidToken {
		t.Fatalf("alg=none 必须拒绝, got %v", err)
	}
}

func TestParseRejectsWrongSecret(t *testing.T) {
	initTestAuth(t)
	token, _ := Issue("admin", "admin")

	// 换一个密钥后旧令牌应失效
	Init(Config{JWTSecret: "another-strong-secret-value", JWTExpireSeconds: 3600})
	if _, err := Parse(token); err != ErrInvalidToken {
		t.Fatalf("换密钥后应校验失败, got %v", err)
	}
}

func TestInitGeneratesSecretForWeakConfig(t *testing.T) {
	generated := Init(Config{JWTSecret: "", JWTExpireSeconds: 3600})
	if !generated {
		t.Fatal("空密钥应触发生成")
	}
	cfgMu.RLock()
	secretLen := len(signingSecret)
	cfgMu.RUnlock()
	if secretLen < 32 {
		t.Fatalf("生成的密钥太短: %d", secretLen)
	}

	generated = Init(Config{JWTSecret: "website-monitor", JWTExpireSeconds: 3600})
	if !generated {
		t.Fatal("已知弱密钥应触发生成")
	}

	generated = Init(Config{JWTSecret: testSecret, JWTExpireSeconds: 3600})
	if generated {
		t.Fatal("强密钥不应触发生成")
	}
}

func TestInitTTLClamp(t *testing.T) {
	Init(Config{JWTSecret: testSecret, JWTExpireSeconds: 1})
	if TTL() < 5*time.Minute {
		t.Fatalf("过期时间下限未生效: %v", TTL())
	}

	Init(Config{JWTSecret: testSecret, JWTExpireSeconds: 400 * 24 * 3600})
	if TTL() > 30*24*time.Hour {
		t.Fatalf("过期时间上限未生效: %v", TTL())
	}
}

func TestVerifyDataToken(t *testing.T) {
	Init(Config{JWTSecret: testSecret, DataToken: "abc"})
	if !VerifyDataToken("abc") {
		t.Fatal("正确口令应通过")
	}
	if VerifyDataToken("abd") || VerifyDataToken("") {
		t.Fatal("错误/空口令应拒绝")
	}

	// 未配置 dataToken 时回退 connSecret
	Init(Config{JWTSecret: testSecret, ConnSecret: "conn-secret"})
	if !VerifyDataToken("conn-secret") {
		t.Fatal("应回退 connSecret")
	}

	// 两者都为空时拒绝一切请求
	Init(Config{JWTSecret: testSecret})
	if VerifyDataToken("") || VerifyDataToken("anything") {
		t.Fatal("无口令配置时应拒绝")
	}
}
