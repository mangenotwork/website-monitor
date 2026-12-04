package dao

import (
	"testing"
	"time"

	"website-monitor/master/entity"
)

// 深度与单页数必须有上限，避免大站/链接陷阱把扫描拖垮
func TestNewHostScanClampsLimits(t *testing.T) {
	s := newHostScan("example.com", 99)
	if s.Depth != maxScanDepth {
		t.Fatalf("深度未夹取: %d", s.Depth)
	}
	if s.MaxCount != defaultScanMaxPages {
		t.Fatalf("页数上限未设置: %d", s.MaxCount)
	}

	s = newHostScan("example.com", -5)
	if s.Depth != 0 {
		t.Fatalf("负深度应归零: %d", s.Depth)
	}
}

// 同一站点不允许并发扫描
func TestLockScan(t *testing.T) {
	const hostID = "h-scan-lock"

	mu, ok := lockScan(hostID)
	if !ok {
		t.Fatal("首次加锁应成功")
	}
	if _, ok := lockScan(hostID); ok {
		t.Fatal("并发加锁应失败")
	}

	mu.Unlock()
	mu2, ok := lockScan(hostID)
	if !ok {
		t.Fatal("释放后应可再次加锁")
	}
	mu2.Unlock()
}

// 邮件未配置/未开启时应返回错误，而不是静默"发送成功"
func TestMailSendSyncRequiresReadyConfig(t *testing.T) {
	withTempDB(t, "./_mail_ready.db")
	m := NewMail()

	if err := m.SendSync("t", "b"); err == nil {
		t.Fatal("无配置时应返回错误")
	}

	_ = m.SetMail(&entity.Mail{Open: false, Host: "smtp.qq.com", From: "a@b.com", AuthCode: "x", ToList: "c@d.com"})
	if err := m.SendSync("t", "b"); err == nil {
		t.Fatal("未开启时应返回错误")
	}

	_ = m.SetMail(&entity.Mail{Open: true, Host: "", From: "a@b.com", AuthCode: "x", ToList: "c@d.com"})
	if err := m.SendSync("t", "b"); err == nil {
		t.Fatal("配置不完整时应返回错误")
	}

	// Send（异步）在未配置时必须是纯 no-op，不阻塞、不 panic
	done := make(chan struct{})
	go func() {
		m.Send("t", "b")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Send 在未配置时阻塞了")
	}
}

func TestMailConfigReady(t *testing.T) {
	if mailConfigReady(nil) {
		t.Fatal("nil 不应 ready")
	}
	if mailConfigReady(&entity.Mail{Open: true, Host: "h", From: "f", AuthCode: "a"}) {
		t.Fatal("缺少收件人不应 ready")
	}
	if !mailConfigReady(&entity.Mail{Open: true, Host: "h", From: "f", AuthCode: "a", ToList: "t"}) {
		t.Fatal("完整配置应 ready")
	}
}
