package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func newURLGinCtx(t *testing.T, hostID, path, body string) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Params = gin.Params{{Key: "hostId", Value: hostID}}
	return &ginHelper.GinCtx{Context: c}, w
}

// 删除采集 URL 必须先校验参数，空 URL / 非法 JSON 不进入 DB 操作。
func TestWebsiteUrlDelRejectsEmptyURL(t *testing.T) {
	cases := []struct {
		body string
		msg  string
	}{
		{`{"url":""}`, "URL 不能为空"},
		{`{"url":"   "}`, "URL 不能为空"},
		{`{}`, "URL 不能为空"},
		{`not-json`, "参数或参数类型错误"},
	}

	for _, c := range cases {
		ctx, w := newURLGinCtx(t, "h1", "/api/website/url/del/h1", c.body)
		WebsiteUrlDel(ctx)
		if !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("body=%s 响应=%s 应包含 %q", c.body, w.Body.String(), c.msg)
		}
		if strings.Contains(w.Body.String(), `"code": 0`) {
			t.Errorf("body=%s 不应返回成功: %s", c.body, w.Body.String())
		}
	}
}

// 重新采集：接口立即返回成功，后台扫描完成后采集结果可读。
func TestWebsiteUrlRescanStartsScan(t *testing.T) {
	const dbPath = "./_handler_url_scan_test.db"
	_ = os.Remove(dbPath)
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	// httptest 是回环地址，临时放开 SSRF 内网限制
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>t</title></head><body>无链接页面</body></html>`))
	}))
	defer srv.Close()

	const hostID = "h-rescan"
	if err := dao.DB.Set(dao.WebSiteTable, hostID, &entity.Website{Host: srv.URL, HostID: hostID}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebsiteScanCheckUpTable, hostID, &entity.WebsiteScanCheckUp{
		HostID: hostID, Host: srv.URL, ScanDepth: 0,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, w := newURLGinCtx(t, hostID, "/api/website/url/rescan/"+hostID, `{}`)
	WebsiteUrlRescan(ctx)
	if !strings.Contains(w.Body.String(), `"code": 0`) {
		t.Fatalf("重新采集应返回成功: %s", w.Body.String())
	}

	deadline := time.Now().Add(10 * time.Second)
	for dao.GetScanStatus(hostID).Running {
		if time.Now().After(deadline) {
			t.Fatal("采集超时未结束")
		}
		time.Sleep(20 * time.Millisecond)
	}

	data, err := dao.NewWebsite().GetWebSiteUrl(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.AllUri) == 0 {
		t.Fatalf("采集结果应写入 AllUri: %+v", data)
	}
}
