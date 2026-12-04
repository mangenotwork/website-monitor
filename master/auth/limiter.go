package auth

import (
	"sync"
	"time"
)

// LoginLimiter 是按 key（通常是 IP + 用户名）计数的登录失败限流器。
// 达到阈值后在窗口内拒绝该 key 的登录，成功登录会清零。
type LoginLimiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	entries map[string]*loginAttempt
	now     func() time.Time
}

type loginAttempt struct {
	fails       int
	windowStart time.Time
	lockedUntil time.Time
}

// NewLoginLimiter 创建限流器；max<=0 时使用 5 次，window<=0 时使用 15 分钟。
func NewLoginLimiter(max int, window time.Duration) *LoginLimiter {
	if max <= 0 {
		max = 5
	}
	if window <= 0 {
		window = 15 * time.Minute
	}
	return &LoginLimiter{
		max:     max,
		window:  window,
		entries: make(map[string]*loginAttempt),
		now:     time.Now,
	}
}

// Allowed 判断该 key 是否还能尝试登录；被锁定时返回剩余等待时间。
func (l *LoginLimiter) Allowed(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry := l.entries[key]
	if entry == nil {
		return true, 0
	}

	if now.Before(entry.lockedUntil) {
		return false, entry.lockedUntil.Sub(now)
	}

	// 窗口已过，重新开始计数
	if now.Sub(entry.windowStart) > l.window {
		delete(l.entries, key)
		return true, 0
	}
	return true, 0
}

// Fail 记录一次失败；达到阈值后锁定一个窗口。
func (l *LoginLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry := l.entries[key]
	if entry == nil || now.Sub(entry.windowStart) > l.window {
		entry = &loginAttempt{windowStart: now}
		l.entries[key] = entry
	}

	entry.fails++
	if entry.fails >= l.max {
		entry.lockedUntil = now.Add(l.window)
		entry.fails = 0
		entry.windowStart = now
	}
}

// Reset 在登录成功后清除该 key 的失败记录。
func (l *LoginLimiter) Reset(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

// Cleanup 清理已经过期的记录，避免 map 无限增长。
func (l *LoginLimiter) Cleanup() {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	for key, entry := range l.entries {
		if now.After(entry.lockedUntil) && now.Sub(entry.windowStart) > l.window {
			delete(l.entries, key)
		}
	}
}
