package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"
)

func newGinCtx(t *testing.T, body string) *ginHelper.GinCtx {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/website/add", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	return &ginHelper.GinCtx{Context: c}
}

// 必填项缺失应报错，不进入后续网络校验
func TestAnalysisWebsiteAddParamMissingHost(t *testing.T) {
	_, err := analysisWebsiteAddParam(newGinCtx(t, `{"monitorRate":15}`))
	if err == nil {
		t.Fatal("host 为空应报错")
	}

	_, err = analysisWebsiteAddParam(newGinCtx(t, `not-json`))
	if err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

// 慢响应阈值 <100ms 视为无效配置
func TestAnalysisWebsiteAddParamSlowThreshold(t *testing.T) {
	_, err := analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com","websiteSlowResponseTime":99}`))
	if err == nil {
		t.Fatal("慢响应阈值小于 100ms 应报错")
	}

	param, err := analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com","websiteSlowResponseTime":100}`))
	if err != nil {
		t.Fatalf("阈值 100ms 应通过: %v", err)
	}
	if param.WebsiteSlowResponseTime != 100 {
		t.Fatalf("阈值=%d want 100", param.WebsiteSlowResponseTime)
	}
}

// 缺省值必须补齐，且对照组 / Ping 允许留空
func TestAnalysisWebsiteAddParamDefaults(t *testing.T) {
	param, err := analysisWebsiteAddParam(newGinCtx(t, `{
		"host":"https://a.com",
		"websiteSlowResponseTime":3000
	}`))
	if err != nil {
		t.Fatal(err)
	}

	if param.MonitorRate != 15 {
		t.Errorf("monitorRate=%d want 15", param.MonitorRate)
	}
	if param.ContrastTime != 1000 {
		t.Errorf("contrastTime=%d want 1000", param.ContrastTime)
	}
	if param.PingTime != 1000 {
		t.Errorf("pingTime=%d want 1000", param.PingTime)
	}
	if param.UriDepth != 2 {
		t.Errorf("uriDepth=%d want 2", param.UriDepth)
	}
	if param.ScanRate != 24 {
		t.Errorf("scanRate=%d want 24", param.ScanRate)
	}
	if param.WebsiteSlowResponseCount != 3 {
		t.Errorf("slowResponseCount=%d want 3", param.WebsiteSlowResponseCount)
	}
	if param.SSLCertificateExpire != 14 {
		t.Errorf("sslExpire=%d want 14", param.SSLCertificateExpire)
	}
	// 不再强制填默认对照组 / Ping
	if param.ContrastUrl != "" || param.Ping != "" {
		t.Errorf("应保持留空: contrast=%q ping=%q", param.ContrastUrl, param.Ping)
	}
}

// 显式传入的值不能被默认值覆盖
func TestAnalysisWebsiteAddParamKeepsValues(t *testing.T) {
	param, err := analysisWebsiteAddParam(newGinCtx(t, `{
		"host":"https://a.com",
		"monitorRate":30,
		"contrastUrl":"https://www.baidu.com",
		"contrastTime":2500,
		"ping":"8.8.8.8",
		"pingTime":1500,
		"uriDepth":3,
		"scanRate":6,
		"monitorProbes":"builtin,node2",
		"websiteSlowResponseTime":5000,
		"websiteSlowResponseCount":5,
		"SSLCertificateExpire":30
	}`))
	if err != nil {
		t.Fatal(err)
	}

	if param.MonitorRate != 30 || param.ContrastTime != 2500 || param.PingTime != 1500 ||
		param.UriDepth != 3 || param.ScanRate != 6 || param.WebsiteSlowResponseCount != 5 ||
		param.SSLCertificateExpire != 30 || param.WebsiteSlowResponseTime != 5000 {
		t.Fatalf("显式值被覆盖: %+v", param)
	}
	if param.MonitorProbes != "builtin,node2" {
		t.Fatalf("monitorProbes 丢失: %q", param.MonitorProbes)
	}
}

// 非法数值必须报错，不再静默改成默认值
func TestAnalysisWebsiteAddParamRejectsOutOfRange(t *testing.T) {
	cases := []string{
		`{"host":"https://a.com","websiteSlowResponseTime":3000,"monitorRate":-1}`,
		`{"host":"https://a.com","websiteSlowResponseTime":3000,"monitorRate":999999}`,
		`{"host":"https://a.com","websiteSlowResponseTime":3000,"uriDepth":6}`,
		`{"host":"https://a.com","websiteSlowResponseTime":3000,"scanRate":721}`,
		`{"host":"https://a.com","websiteSlowResponseTime":3000,"websiteSlowResponseCount":101}`,
		`{"host":"https://a.com","websiteSlowResponseTime":3000,"SSLCertificateExpire":4000}`,
		`{"host":"https://a.com","websiteSlowResponseTime":1}`,
	}
	for _, body := range cases {
		if _, err := analysisWebsiteAddParam(newGinCtx(t, body)); err == nil {
			t.Errorf("非法参数应报错: %s", body)
		}
	}

	// 边界值应通过
	ok := `{"host":"https://a.com","websiteSlowResponseTime":100000,"monitorRate":86400,"uriDepth":5,"scanRate":720,"websiteSlowResponseCount":100,"SSLCertificateExpire":3650}`
	if _, err := analysisWebsiteAddParam(newGinCtx(t, ok)); err != nil {
		t.Fatalf("边界值应通过: %v", err)
	}
}
