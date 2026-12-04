// Package auth 负责 master 的会话令牌、口令校验与探针数据面口令。
//
// 这里没有复用 common/utils.JWT：它把过期时间写在自定义 claim "Expire"，
// 而 jwt.Parse 只识别标准 exp，导致令牌实际永不过期。本包用标准库实现
// HS256 JWT，签发 exp/iat，并在校验时强制检查过期。
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	// ErrInvalidToken 令牌格式、签名或算法不合法。
	ErrInvalidToken = errors.New("令牌无效")
	// ErrExpiredToken 令牌已过期。
	ErrExpiredToken = errors.New("令牌已过期")
)

// Claims 是会话令牌里携带的信息。
type Claims struct {
	Subject   string `json:"sub"`            // 登录用户名
	Name      string `json:"name,omitempty"` // 展示名，暂与 Subject 相同
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"` // 标准过期时间，秒
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// Config 是 auth 包的初始化参数。
type Config struct {
	JWTSecret        string // app.yaml: jwt.secret，弱值会被随机密钥替换
	JWTExpireSeconds int    // app.yaml: jwt.expire
	DataToken        string // 探针 /data 接口口令，留空则回退 ConnSecret
	ConnSecret       string // app.yaml: connSecret
}

var (
	cfgMu           sync.RWMutex
	signingSecret   []byte
	sessionTTL      = 7 * 24 * time.Hour
	dataToken       string
	secretGenerated bool
)

// 已知的弱/占位密钥，命中后自动换成进程内随机密钥。
var weakSecrets = map[string]struct{}{
	"":                {},
	"website-monitor": {},
	"mange-common":    {},
	"secret":          {},
	"123456":          {},
	"jwt-secret":      {},
	"changeme":        {},
}

// IsWeakSecret 判断配置的 JWT 密钥是否为空或属于已知弱值。
func IsWeakSecret(s string) bool {
	_, weak := weakSecrets[strings.TrimSpace(s)]
	return weak
}

// GenerateSecret 生成 32 字节（64 位十六进制）随机密钥。
func GenerateSecret() string {
	return randomHex(32)
}

// Init 初始化签名密钥、会话有效期与数据面口令。
// 返回 generatedSecret=true 表示配置里的密钥不可用，已临时生成随机密钥
// （进程重启后旧会话失效，需要在配置里写一个随机长字符串）。
func Init(c Config) (generatedSecret bool) {
	secret := strings.TrimSpace(c.JWTSecret)
	if _, weak := weakSecrets[secret]; weak {
		secret = randomHex(32)
		generatedSecret = true
	}

	ttl := time.Duration(c.JWTExpireSeconds) * time.Second
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	if ttl < 5*time.Minute {
		ttl = 5 * time.Minute
	}
	if ttl > 30*24*time.Hour {
		ttl = 30 * 24 * time.Hour
	}

	token := strings.TrimSpace(c.DataToken)
	if token == "" {
		token = strings.TrimSpace(c.ConnSecret)
	}
	if token == "" {
		// 没有配置时用随机值，等于关闭 /data 外部访问；探针会拿到 403 并在日志里报错
		token = randomHex(16)
	}

	cfgMu.Lock()
	signingSecret = []byte(secret)
	sessionTTL = ttl
	dataToken = token
	secretGenerated = generatedSecret
	cfgMu.Unlock()
	return generatedSecret
}

// SigningKey 返回当前签名密钥副本，供 CSRF/本地加密复用。
func SigningKey() string {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return string(signingSecret)
}

// TTL 返回会话有效期。
func TTL() time.Duration {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return sessionTTL
}

// SecretGenerated 返回当前签名密钥是否由程序随机生成。
func SecretGenerated() bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return secretGenerated
}

// Issue 按当前配置的有效期签发会话令牌。
func Issue(subject, name string) (string, error) {
	return IssueWithTTL(subject, name, TTL())
}

// IssueWithTTL 按指定有效期签发令牌。
// ttl<=0 会立刻过期，测试过期逻辑时使用。
func IssueWithTTL(subject, name string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(subject) == "" {
		return "", errors.New("subject 不能为空")
	}

	cfgMu.RLock()
	secret := append([]byte(nil), signingSecret...)
	cfgMu.RUnlock()

	head, err := json.Marshal(jwtHeader{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	now := time.Now()
	payload, err := json.Marshal(Claims{
		Subject:   subject,
		Name:      name,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
	})
	if err != nil {
		return "", err
	}

	signingInput := b64(head) + "." + b64(payload)
	signature := sign(secret, signingInput)
	return signingInput + "." + b64(signature), nil
}

// Parse 校验签名与过期时间，返回令牌内容。
func Parse(token string) (*Claims, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrInvalidToken
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}

	headRaw, err := unb64(parts[0])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var head jwtHeader
	if err := json.Unmarshal(headRaw, &head); err != nil || head.Alg != "HS256" {
		return nil, ErrInvalidToken
	}

	cfgMu.RLock()
	secret := append([]byte(nil), signingSecret...)
	cfgMu.RUnlock()

	sig, err := unb64(parts[2])
	if err != nil {
		return nil, ErrInvalidToken
	}
	// 必须用 hmac.Equal，普通 bytes.Equal 会提前返回，存在时序侧信道
	if !hmac.Equal(sig, sign(secret, parts[0]+"."+parts[1])) {
		return nil, ErrInvalidToken
	}

	payload, err := unb64(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, ErrInvalidToken
	}
	if claims.Subject == "" {
		return nil, ErrInvalidToken
	}
	if claims.ExpiresAt <= time.Now().Unix() {
		return nil, ErrExpiredToken
	}
	return &claims, nil
}

// VerifyDataToken 校验探针访问 /data 的口令，空口令一律拒绝。
func VerifyDataToken(got string) bool {
	cfgMu.RLock()
	want := dataToken
	cfgMu.RUnlock()

	if want == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// DataTokenValue 仅用于启动日志里提示是否已配置（不返回明文）。
func DataTokenValue() string {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return dataToken
}

func sign(secret []byte, input string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(input))
	return mac.Sum(nil)
}

func b64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func unb64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand 失败属于系统级异常，退回时间派生值只会更弱，这里直接 panic 更安全
		panic("auth: 无法生成随机密钥: " + err.Error())
	}
	return hex.EncodeToString(buf)
}
