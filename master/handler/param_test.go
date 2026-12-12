package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/constname"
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

// 慢响应阈值 <100ms 时自动收敛到 100ms（不再阻断保存）
func TestAnalysisWebsiteAddParamSlowThreshold(t *testing.T) {
	param, err := analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com","websiteSlowResponseTime":99}`))
	if err != nil {
		t.Fatalf("越界阈值不应阻断保存: %v", err)
	}
	if param.WebsiteSlowResponseTime != 100 {
		t.Fatalf("阈值应收敛到 100ms: %d", param.WebsiteSlowResponseTime)
	}
	if len(param.AdjustNotes) == 0 {
		t.Fatal("应记录被修正的项")
	}

	param, err = analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com","websiteSlowResponseTime":100}`))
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
}

// 越界数值不再阻断保存：自动收敛到合法边界，并记录被修正的项。
func TestAnalysisWebsiteAddParamClampsOutOfRange(t *testing.T) {
	cases := []struct {
		body  string
		check func(*testing.T, *WebsiteAddParam)
	}{
		{
			`{"host":"https://a.com","monitorRate":-1}`,
			func(t *testing.T, p *WebsiteAddParam) {
				// 负数按「未填写」处理 → 补默认值
				if p.MonitorRate != constname.DefaultMonitorRate {
					t.Fatalf("负数应回落默认值: %d", p.MonitorRate)
				}
			},
		},
		{
			`{"host":"https://a.com","monitorRate":999999}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.MonitorRate != 86400 {
					t.Fatalf("超大值应收敛到上限: %d", p.MonitorRate)
				}
			},
		},
		{
			`{"host":"https://a.com","uriDepth":6}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.UriDepth != 5 {
					t.Fatalf("扫描深度应收敛到 5: %d", p.UriDepth)
				}
			},
		},
		{
			`{"host":"https://a.com","scanRate":721}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.ScanRate != 720 {
					t.Fatalf("扫描频率应收敛到 720: %d", p.ScanRate)
				}
			},
		},
		{
			`{"host":"https://a.com","websiteSlowResponseCount":101}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.WebsiteSlowResponseCount != 100 {
					t.Fatalf("连续失败次数应收敛到 100: %d", p.WebsiteSlowResponseCount)
				}
			},
		},
		{
			`{"host":"https://a.com","SSLCertificateExpire":4000}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.SSLCertificateExpire != 3650 {
					t.Fatalf("证书阈值应收敛到 3650: %d", p.SSLCertificateExpire)
				}
			},
		},
		{
			`{"host":"https://a.com","websiteSlowResponseTime":1}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.WebsiteSlowResponseTime != 100 {
					t.Fatalf("慢响应阈值应收敛到下限 100: %d", p.WebsiteSlowResponseTime)
				}
			},
		},
	}

	for _, c := range cases {
		param, err := analysisWebsiteAddParam(newGinCtx(t, c.body))
		if err != nil {
			t.Errorf("越界参数不应阻断保存: %s → %v", c.body, err)
			continue
		}
		c.check(t, param)
		if len(param.AdjustNotes) == 0 {
			t.Errorf("应记录被修正的项: %s", c.body)
		}
	}

	// 边界值原样保留，且不应产生修正记录
	ok := `{"host":"https://a.com","websiteSlowResponseTime":100000,"monitorRate":86400,"uriDepth":5,"scanRate":720,"websiteSlowResponseCount":100,"SSLCertificateExpire":3650}`
	param, err := analysisWebsiteAddParam(newGinCtx(t, ok))
	if err != nil {
		t.Fatalf("边界值应通过: %v", err)
	}
	if len(param.AdjustNotes) != 0 {
		t.Fatalf("边界值不应被修正: %+v", param.AdjustNotes)
	}

	// 只有真正无法继续的输入才报错
	if _, err := analysisWebsiteAddParam(newGinCtx(t, `{"websiteSlowResponseTime":3000}`)); err == nil {
		t.Fatal("host 为空必须报错")
	}
	if _, err := analysisWebsiteAddParam(newGinCtx(t, `{"host":"https://a.com","webhookUrl":"not-a-url"}`)); err == nil {
		t.Fatal("非法 Webhook 地址必须报错")
	}
}
