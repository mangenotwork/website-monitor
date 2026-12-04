package dao

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
)

// 本地敏感字段加密：用 master 的会话密钥派生 AES-256-GCM 密钥。
// 目的不是对抗拿到机器权限的攻击者，而是避免明文凭据出现在
// data.db、备份和日志里。
const secretPrefix = "enc:v1:"

var (
	secretMu  sync.RWMutex
	secretKey []byte
)

// SetConfigSecret 设置用于加密敏感配置的密钥（启动时调用一次）。
func SetConfigSecret(key string) {
	secretMu.Lock()
	sum := sha256.Sum256([]byte(key))
	secretKey = sum[:]
	secretMu.Unlock()
}

// IsEncryptedSecret 判断字段是否已经是密文。
func IsEncryptedSecret(v string) bool {
	return strings.HasPrefix(v, secretPrefix)
}

// EncryptSecret 加密敏感字段；空串原样返回。
func EncryptSecret(plain string) (string, error) {
	if plain == "" || IsEncryptedSecret(plain) {
		return plain, nil
	}

	secretMu.RLock()
	key := append([]byte(nil), secretKey...)
	secretMu.RUnlock()
	if len(key) == 0 {
		// 未初始化时拒绝加密，避免把明文误当密文
		return "", errors.New("未初始化加密密钥")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}

	out := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return secretPrefix + base64.RawStdEncoding.EncodeToString(out), nil
}

// DecryptSecret 解密敏感字段；历史明文原样返回。
func DecryptSecret(v string) (string, error) {
	if v == "" || !IsEncryptedSecret(v) {
		return v, nil
	}

	secretMu.RLock()
	key := append([]byte(nil), secretKey...)
	secretMu.RUnlock()
	if len(key) == 0 {
		return "", errors.New("未初始化加密密钥")
	}

	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(v, secretPrefix))
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("密文长度异常")
	}

	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
