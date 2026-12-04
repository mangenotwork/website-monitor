package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// 口令哈希格式：$pbkdf2-sha256$<迭代次数>$<salt b64>$<hash b64>
// 保留前缀便于以后平滑升级算法；没有前缀的值按历史明文处理。
const (
	passwordPrefix     = "$pbkdf2-sha256$"
	passwordIterations = 120000
	passwordKeyLen     = 32
	passwordSaltLen    = 16
)

// 常见弱口令，命中后会在启动/登录时提示，prod 环境直接拒绝登录。
var weakPasswords = map[string]struct{}{
	"":         {},
	"123":      {},
	"1234":     {},
	"12345":    {},
	"123456":   {},
	"12345678": {},
	"admin":    {},
	"password": {},
	"passw0rd": {},
	"qwerty":   {},
	"abc123":   {},
	"admin123": {},
}

// HashPassword 生成 PBKDF2-HMAC-SHA256 哈希，用于写入 app.yaml。
func HashPassword(plain string) (string, error) {
	if plain == "" {
		return "", errors.New("密码不能为空")
	}

	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := pbkdf2SHA256([]byte(plain), salt, passwordIterations, passwordKeyLen)
	return fmt.Sprintf("%s%d$%s$%s",
		passwordPrefix, passwordIterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword 校验口令。
// legacy=true 表示配置里仍是明文（历史格式），调用方应提示升级为哈希。
func VerifyPassword(stored, plain string) (ok bool, legacy bool) {
	stored = strings.TrimSpace(stored)
	if stored == "" {
		return false, true
	}

	if !strings.HasPrefix(stored, passwordPrefix) {
		// 历史明文：用常量时间比较，避免逐字符提前返回
		return subtle.ConstantTimeCompare([]byte(stored), []byte(plain)) == 1, true
	}

	rest := strings.TrimPrefix(stored, passwordPrefix)
	parts := strings.Split(rest, "$")
	if len(parts) != 3 {
		return false, false
	}

	iter, err := strconv.Atoi(parts[0])
	if err != nil || iter < 1000 || iter > 2_000_000 {
		return false, false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[1])
	if err != nil {
		return false, false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(expected) == 0 {
		return false, false
	}

	got := pbkdf2SHA256([]byte(plain), salt, iter, len(expected))
	return hmac.Equal(got, expected), false
}

// IsWeakPassword 判断是否是常见弱口令（仅用于提示与 prod 拦截）。
func IsWeakPassword(plain string) bool {
	_, weak := weakPasswords[strings.ToLower(strings.TrimSpace(plain))]
	return weak
}

// IsHashedPassword 判断配置里的口令是否已是哈希格式。
func IsHashedPassword(stored string) bool {
	return strings.HasPrefix(strings.TrimSpace(stored), passwordPrefix)
}

// pbkdf2SHA256 是 RFC 8018 PBKDF2 的 HMAC-SHA256 实现。
// 用标准库拼装而不是引入 x/crypto，避免额外依赖。
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	if iter < 1 {
		iter = 1
	}
	hashLen := sha256.Size
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)

	var counter [4]byte
	for block := 1; block <= blocks; block++ {
		binary.BigEndian.PutUint32(counter[:], uint32(block))

		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		mac.Write(counter[:])
		u := mac.Sum(nil)

		t := make([]byte, len(u))
		copy(t, u)

		for n := 2; n <= iter; n++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(nil)
			for i := range t {
				t[i] ^= u[i]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}
