package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

func withHandlerDB(t *testing.T, path string) {
	t.Helper()
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	_ = os.Remove(path)
	dao.DB.Path = path
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(path)
		dao.ResetKeywordConfCache()
	})
}

// 全局关键词接口：返回配置 + 内置词库目录，前端靠 groups 渲染分组勾选。
func TestKeywordConfGetAndSave(t *testing.T) {
	withHandlerDB(t, "./_handler_keyword_conf_test.db")
	dao.ResetKeywordConfCache()

	gin.SetMode(gin.TestMode)

	// GET
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/keyword/conf", nil)
	KeywordConfGet(&ginHelper.GinCtx{Context: c})

	var got struct {
		Code int `json:"code"`
		Data struct {
			Conf   map[string]any   `json:"conf"`
			Groups []map[string]any `json:"groups"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析失败: %v body=%s", err, w.Body.String())
	}
	if len(got.Data.Groups) != 4 {
		t.Fatalf("内置词库应有 4 组，实际 %d", len(got.Data.Groups))
	}
	for _, g := range got.Data.Groups {
		if _, ok := g["words"]; !ok {
			t.Fatalf("分组应带词表: %+v", g)
		}
	}
	if _, ok := got.Data.Conf["enabledGroups"]; !ok {
		t.Fatalf("配置应带 enabledGroups: %+v", got.Data.Conf)
	}

	// POST 保存
	body := `{"enabledGroups":["database","gateway"],"extraWords":["系统繁忙"],"defaultOnNewSite":false}`
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/api/keyword/conf",
		strings.NewReader(body))
	c2.Request.Header.Set("Content-Type", "application/json")
	KeywordConfSave(&ginHelper.GinCtx{Context: c2})

	var saved struct {
		Code int `json:"code"`
		Data struct {
			EnabledGroups    []string `json:"enabledGroups"`
			ExtraWords       []string `json:"extraWords"`
			DefaultOnNewSite bool     `json:"defaultOnNewSite"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &saved); err != nil {
		t.Fatalf("解析保存响应失败: %v body=%s", err, w2.Body.String())
	}
	if saved.Code != 0 {
		t.Fatalf("保存应成功: %s", w2.Body.String())
	}
	if len(saved.Data.EnabledGroups) != 2 || !containsStr(saved.Data.EnabledGroups, "gateway") {
		t.Fatalf("分组未保存: %+v", saved.Data.EnabledGroups)
	}
	if !containsStr(saved.Data.ExtraWords, "系统繁忙") {
		t.Fatalf("追加词未保存: %+v", saved.Data.ExtraWords)
	}
	if saved.Data.DefaultOnNewSite {
		t.Fatalf("默认开关未保存")
	}
}

// 下发给探针的站点配置：开启关键词时词表 = 内置生效词 ∪ 站点自定义词。
func TestWebsiteDataOutKeywordMerge(t *testing.T) {
	withHandlerDB(t, "./_handler_keyword_deliver_test.db")
	dao.ResetKeywordConfCache()

	if _, err := dao.SaveKeywordConf(&entity.KeywordConf{
		EnabledGroups:    []string{"database"},
		ExtraWords:       []string{"全局追加词"},
		DefaultOnNewSite: true,
	}); err != nil {
		t.Fatal(err)
	}

	site := &entity.Website{Host: "https://a.com", HostID: "h1"}

	// 未开启：不下发词表
	off := newWebsiteDataOut(site, &entity.WebsiteAlarmRule{HostID: "h1", KeywordAlert: false, Keywords: []string{"站点词"}})
	if off.KeywordAlert || len(off.Keywords) != 0 {
		t.Fatalf("未开启时不应下发词表: %+v", off)
	}
	if off.KeywordMinHits != 1 {
		t.Fatalf("命中阈值应有默认值: %d", off.KeywordMinHits)
	}

	// 开启：内置词 + 全局追加词 + 站点自定义词
	on := newWebsiteDataOut(site, &entity.WebsiteAlarmRule{
		HostID: "h1", KeywordAlert: true,
		Keywords: []string{"站点词"}, KeywordMinHits: 2, KeywordExcepts: []string{"说明"},
	})
	if !on.KeywordAlert {
		t.Fatal("应标记为开启")
	}
	if !containsStr(on.Keywords, "站点词") || !containsStr(on.Keywords, "全局追加词") {
		t.Fatalf("词表未合并: %+v", on.Keywords)
	}
	if !containsStr(on.Keywords, "数据库错误") {
		t.Fatalf("内置词未下发: %+v", on.Keywords)
	}
	if on.KeywordMinHits != 2 || len(on.KeywordExcepts) != 1 {
		t.Fatalf("阈值/例外词未下发: %+v", on)
	}
}

// 新建站点默认开启（决策 5B）：请求里不带 keywordAlert 时按全局配置取默认值。
func TestWebsiteAddParamKeywordDefaultOn(t *testing.T) {
	withHandlerDB(t, "./_handler_keyword_default_test.db")
	dao.ResetKeywordConfCache()

	// 全局默认开启
	param, err := analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !param.KeywordAlert {
		t.Fatal("新站点默认应开启正文关键词（全局 defaultOnNewSite=true）")
	}
	if param.KeywordMinHits != 1 {
		t.Fatalf("命中阈值默认应为 1: %d", param.KeywordMinHits)
	}

	// 显式关闭要生效（编辑场景）
	param, err = analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com","keywordAlert":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.KeywordAlert {
		t.Fatal("显式关闭应生效")
	}

	// 全局改为默认关闭后，不带字段应为关闭
	if _, err := dao.SaveKeywordConf(&entity.KeywordConf{DefaultOnNewSite: false}); err != nil {
		t.Fatal(err)
	}
	param, err = analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.KeywordAlert {
		t.Fatal("全局关闭后新站点不应默认开启")
	}
}

func containsStr(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
