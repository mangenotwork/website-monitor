package business

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// 探针可能先于 master HTTP 启动：首次拉取失败后必须继续重试，
// 否则探针会一直在线但没有任何站点可监测（表现为站点永远「等待探针」）。
func TestStartWebsiteLoaderRetriesUntilSuccess(t *testing.T) {
	var attempts int32
	done := make(chan struct{})

	startWebsiteLoader("测试", func() error {
		if atomic.AddInt32(&attempts, 1) < 3 {
			return errors.New("master HTTP 未就绪")
		}
		close(done)
		return nil
	}, time.Millisecond, 5*time.Millisecond)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("站点配置加载失败后没有重试成功")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		websiteLoaderMu.Lock()
		running := websiteLoaderRunning
		websiteLoaderMu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("加载成功后 loader 未退出")
		}
		time.Sleep(time.Millisecond)
	}

	if got := atomic.LoadInt32(&attempts); got < 3 {
		t.Fatalf("重试次数异常: %d", got)
	}
}

// master 返回业务错误时不能把探针本地已有站点清空（否则又会变成 0 站点空转）。
func TestGetWebsiteAllKeepsSitesWhenMasterErrors(t *testing.T) {
	const hostID = "loader-test-host"
	item := &WebsiteItem{Website: &Website{HostID: hostID, Host: "https://example.com"}}
	item.Add()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == GetAllWebsiteAPI {
			_, _ = w.Write([]byte(`{"code":1,"msg":"db error","data":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"","data":[]}`))
	}))
	defer server.Close()

	oldHTTP, oldFilter := MasterHTTP, DisableAssignmentFilter
	MasterHTTP, DisableAssignmentFilter = server.URL, true
	defer func() {
		MasterHTTP, DisableAssignmentFilter = oldHTTP, oldFilter
		AllWebsiteData.Delete(hostID)
	}()

	if err := GetWebsiteAll(); err == nil {
		t.Fatal("master 返回 code!=0 时应报错")
	}
	if _, ok := AllWebsiteData.Load(hostID); !ok {
		t.Fatal("加载失败不应清空已有站点")
	}
}

// 连续失败时退避时间翻倍并封顶，避免对 master 造成密集重试。
func TestNextLoadDelayCapped(t *testing.T) {
	if got := nextLoadDelay(time.Second, 30*time.Second); got != 2*time.Second {
		t.Fatalf("首次退避应为 2s，got=%v", got)
	}
	if got := nextLoadDelay(4*time.Second, 5*time.Second); got != 5*time.Second {
		t.Fatalf("退避应封顶 5s，got=%v", got)
	}
	if got := nextLoadDelay(30*time.Second, 30*time.Second); got != 30*time.Second {
		t.Fatalf("退避应保持 30s，got=%v", got)
	}
}
