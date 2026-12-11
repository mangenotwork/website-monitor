package handler

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// 站点采集 URL 的查询与删除接口走完整 HTTP 参数/DB 路径。
func TestWebsiteUrlsQueryAndDelete(t *testing.T) {
	const dbPath = "./_handler_website_url_test.db"
	_ = os.Remove(dbPath)
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	const hostID = "h-url-api"
	if err := dao.DB.Set(dao.WebSiteTable, hostID, &entity.Website{
		Host: "https://a.com", HostID: hostID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Set(dao.WebSiteURITable, hostID, &entity.WebSiteUrl{
		Host: "https://a.com", HostID: hostID,
		AllUri:  []string{"https://a.com/1", "https://a.com/2"},
		BadLink: []string{"https://a.com/bad"},
	}); err != nil {
		t.Fatal(err)
	}

	// 查询：返回全量（loadSiteURLs 会清洗但不应丢有效 URL）
	ctx, w := newPortScanCtx(t, http.MethodGet, "/api/website/urls/"+hostID, "",
		gin.Params{{Key: "hostId", Value: hostID}})
	WebsiteUrls(ctx)
	out := &struct {
		Code int `json:"code"`
		Data struct {
			AllUri []string `json:"allUri"`
		} `json:"data"`
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil || out.Code != 0 {
		t.Fatalf("查询结果异常: %s", w.Body.String())
	}
	if len(out.Data.AllUri) != 2 {
		t.Fatalf("AllUri=%v want 2 条", out.Data.AllUri)
	}

	// 删除：接口返回成功，并且只移除指定 URL
	ctx, w = newPortScanCtx(t, http.MethodPost, "/api/website/url/del/"+hostID,
		`{"url":"https://a.com/2"}`, gin.Params{{Key: "hostId", Value: hostID}})
	WebsiteUrlDel(ctx)
	if !strings.Contains(w.Body.String(), `"code": 0`) {
		t.Fatalf("删除 URL 失败: %s", w.Body.String())
	}
	data, err := dao.NewWebsite().GetWebSiteUrl(hostID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.AllUri) != 1 || data.AllUri[0] != "https://a.com/1" {
		t.Fatalf("删除后 AllUri 异常: %v", data.AllUri)
	}
	if len(data.BadLink) != 1 {
		t.Fatalf("死链列表不应受影响: %v", data.BadLink)
	}
}
