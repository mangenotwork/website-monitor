package auth

import (
	"testing"
	"time"
)

func TestLoginLimiterLockout(t *testing.T) {
	l := NewLoginLimiter(3, time.Minute)
	key := "1.2.3.4|admin"

	for i := 0; i < 2; i++ {
		if ok, _ := l.Allowed(key); !ok {
			t.Fatalf("第 %d 次失败前不应锁定", i+1)
		}
		l.Fail(key)
	}

	// 第 3 次失败触发锁定
	l.Fail(key)
	ok, wait := l.Allowed(key)
	if ok {
		t.Fatal("达到阈值后应锁定")
	}
	if wait <= 0 || wait > time.Minute {
		t.Fatalf("剩余等待时间异常: %v", wait)
	}
}

func TestLoginLimiterReset(t *testing.T) {
	l := NewLoginLimiter(2, time.Minute)
	key := "ip|user"

	l.Fail(key)
	l.Fail(key)
	if ok, _ := l.Allowed(key); ok {
		t.Fatal("应处于锁定状态")
	}

	l.Reset(key)
	if ok, _ := l.Allowed(key); !ok {
		t.Fatal("Reset 后应恢复")
	}
}

func TestLoginLimiterWindowExpires(t *testing.T) {
	l := NewLoginLimiter(2, 10*time.Second)
	now := time.Now()
	l.now = func() time.Time { return now }

	key := "ip|user"
	l.Fail(key)
	l.Fail(key)
	if ok, _ := l.Allowed(key); ok {
		t.Fatal("应锁定")
	}

	// 锁定窗口过去后自动恢复
	now = now.Add(11 * time.Second)
	if ok, _ := l.Allowed(key); !ok {
		t.Fatal("窗口结束后应恢复")
	}

	// 失败计数也应随窗口重置：再失败一次不会立刻锁定
	l.Fail(key)
	if ok, _ := l.Allowed(key); !ok {
		t.Fatal("新窗口的第一次失败不应锁定")
	}
}

func TestLoginLimiterCleanup(t *testing.T) {
	l := NewLoginLimiter(1, time.Second)
	now := time.Now()
	l.now = func() time.Time { return now }

	l.Fail("a|u")
	l.Fail("b|u")
	if len(l.entries) != 2 {
		t.Fatalf("entries=%d", len(l.entries))
	}

	now = now.Add(2 * time.Second)
	l.Cleanup()
	if len(l.entries) != 0 {
		t.Fatalf("过期记录未清理: %d", len(l.entries))
	}
}

func TestLoginLimiterKeyIsolation(t *testing.T) {
	l := NewLoginLimiter(1, time.Minute)

	l.Fail("ip1|admin")
	if ok, _ := l.Allowed("ip1|admin"); ok {
		t.Fatal("ip1 应锁定")
	}
	if ok, _ := l.Allowed("ip2|admin"); !ok {
		t.Fatal("不同 IP 不应互相影响")
	}
}
