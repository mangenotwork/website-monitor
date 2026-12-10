package dao

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func setupURLTestDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_url_scan_test.db"
	_ = os.Remove(dbPath)
	DB.Path = dbPath
	DB.Init()
	t.Cleanup(func() {
		DB.Close()
		_ = os.Remove(dbPath)
	})
}

// 删除采集 URL：只动 AllUri，不影响外链/死链等扫描产物；重复删除要报错。
func TestDelWebSiteUrl(t *testing.T) {
	setupURLTestDB(t)

	hostID := "h-url-del"
	err := DB.Set(WebSiteURITable, hostID, &entity.WebSiteUrl{
		HostID:  hostID,
		AllUri:  []string{"https://a.com/1", "https://a.com/2", "https://a.com/3"},
		ExtLink: []string{"https://b.com/x"},
		BadLink: []string{"https://a.com/bad"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := NewWebsite().DelWebSiteUrl(hostID, "https://a.com/2"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	data, err := NewWebsite().GetWebSiteUrl(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.AllUri) != 2 || data.AllUri[0] != "https://a.com/1" || data.AllUri[1] != "https://a.com/3" {
		t.Fatalf("AllUri 删除结果异常: %v", data.AllUri)
	}
	if len(data.ExtLink) != 1 || data.ExtLink[0] != "https://b.com/x" {
		t.Fatalf("外链不应被删除: %v", data.ExtLink)
	}
	if len(data.BadLink) != 1 {
		t.Fatalf("死链不应被删除: %v", data.BadLink)
	}

	// 重复删除同一个 URL 应返回明确的错误，而不是静默成功
	if err := NewWebsite().DelWebSiteUrl(hostID, "https://a.com/2"); err == nil {
		t.Fatal("重复删除应报错")
	}
	// 站点没有采集数据时也要返回错误
	if err := NewWebsite().DelWebSiteUrl("no-such-host", "https://a.com/1"); err == nil {
		t.Fatal("无采集结果的站点应报错")
	}
}

// 手动重新采集：状态在返回前即为 running，结束后转成 finished，并写入采集结果。
func TestStartScanAsyncStatus(t *testing.T) {
	setupURLTestDB(t)

	// 测试用 httptest 回环地址，需要临时放开 SSRF 内网限制
	SetAllowPrivateTargets(true)
	t.Cleanup(func() { SetAllowPrivateTargets(false) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>t</title></head><body><a href="/next">next</a></body></html>`))
	}))
	defer srv.Close()

	const hostID = "h-scan-async"
	if err := DB.Set(WebSiteTable, hostID, &entity.Website{Host: srv.URL, HostID: hostID}); err != nil {
		t.Fatal(err)
	}

	if !StartScanAsync(srv.URL, hostID, 0) {
		t.Fatal("首次采集应能开始")
	}

	// 开始是同步写入的，首次轮询就能看到「采集中」
	st := GetScanStatus(hostID)
	if !st.Running || st.StartedAt <= 0 {
		t.Fatalf("开始后状态异常: %+v", st)
	}

	// 采集进行中不能重复触发，避免并发抓取同一站点
	if StartScanAsync(srv.URL, hostID, 0) {
		t.Fatal("采集中不应重复开始")
	}

	deadline := time.Now().Add(10 * time.Second)
	for GetScanStatus(hostID).Running {
		if time.Now().After(deadline) {
			t.Fatal("采集超时未结束")
		}
		time.Sleep(20 * time.Millisecond)
	}

	st = GetScanStatus(hostID)
	if st.Running || st.FinishedAt <= 0 || st.Error != "" {
		t.Fatalf("采集结束状态异常: %+v", st)
	}

	data, err := NewWebsite().GetWebSiteUrl(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.AllUri) == 0 {
		t.Fatalf("采集结果应写入 AllUri: %+v", data)
	}
}
