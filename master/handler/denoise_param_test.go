package handler

import (
	"os"
	"testing"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// 降噪参数：默认值补齐 + 范围校验。
func TestAnalysisWebsiteAddParamDenoise(t *testing.T) {
	param, err := analysisWebsiteAddParam(newGinCtx(t, `{
		"host":"https://a.com",
		"websiteSlowResponseTime":3000
	}`))
	if err != nil {
		t.Fatalf("默认参数应通过: %v", err)
	}
	if param.HealthFailN != constname.DefaultHealthFailN ||
		param.RecoverN != constname.DefaultRecoverN ||
		param.WarmupSec != constname.DefaultWarmupSec ||
		param.FlapWindowSec != constname.DefaultFlapWindowSec {
		t.Fatalf("降噪默认值异常: failN=%d recoverN=%d warmup=%d flap=%d",
			param.HealthFailN, param.RecoverN, param.WarmupSec, param.FlapWindowSec)
	}

	// 显式传入应保留
	param, err = analysisWebsiteAddParam(newGinCtx(t, `{
		"host":"https://a.com",
		"websiteSlowResponseTime":3000,
		"healthFailN":5,
		"recoverN":3,
		"warmupSec":120,
		"flapWindowSec":900
	}`))
	if err != nil {
		t.Fatalf("显式参数应通过: %v", err)
	}
	if param.HealthFailN != 5 || param.RecoverN != 3 || param.WarmupSec != 120 || param.FlapWindowSec != 900 {
		t.Fatalf("显式参数未保留: %+v", param)
	}

	// 越界/负数不再阻断保存，改为自动收敛并记录修正项
	clampCases := []struct {
		body  string
		check func(*testing.T, *WebsiteAddParam)
	}{
		{
			`{"host":"https://a.com","healthFailN":101}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.HealthFailN != 100 {
					t.Fatalf("healthFailN 应收敛到 100: %d", p.HealthFailN)
				}
			},
		},
		{
			`{"host":"https://a.com","healthFailN":-1}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.HealthFailN != constname.DefaultHealthFailN {
					t.Fatalf("负数应回落默认值: %d", p.HealthFailN)
				}
			},
		},
		{
			`{"host":"https://a.com","recoverN":11}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.RecoverN != 10 {
					t.Fatalf("recoverN 应收敛到 10: %d", p.RecoverN)
				}
			},
		},
		{
			`{"host":"https://a.com","warmupSec":3601}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.WarmupSec != 3600 {
					t.Fatalf("warmupSec 应收敛到 3600: %d", p.WarmupSec)
				}
			},
		},
		{
			`{"host":"https://a.com","flapWindowSec":86401}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.FlapWindowSec != 86400 {
					t.Fatalf("flapWindowSec 应收敛到 86400: %d", p.FlapWindowSec)
				}
			},
		},
		{
			`{"host":"https://a.com","warmupSec":-5}`,
			func(t *testing.T, p *WebsiteAddParam) {
				if p.WarmupSec != constname.DefaultWarmupSec {
					t.Fatalf("负数应回落默认值: %d", p.WarmupSec)
				}
			},
		},
	}
	for _, c := range clampCases {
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
}

// buildAlarmRule 必须把降噪参数写进规则，否则保存后不生效。
func TestBuildAlarmRuleCarriesDenoise(t *testing.T) {
	param := &WebsiteAddParam{
		Host:                     "https://a.com",
		WebsiteSlowResponseTime:  3000,
		WebsiteSlowResponseCount: 3,
		SSLCertificateExpire:     14,
		HealthFailN:              4,
		RecoverN:                 2,
		WarmupSec:                30,
		FlapWindowSec:            300,
	}
	rule := buildAlarmRule("h1", param)
	if rule.HealthFailN != 4 || rule.RecoverN != 2 || rule.WarmupSec != 30 || rule.FlapWindowSec != 300 {
		t.Fatalf("规则未携带降噪参数: %+v", rule)
	}
	// 慢响应次数保持独立语义
	if rule.WebsiteSlowResponseCount != 3 {
		t.Fatalf("慢响应次数被误改: %d", rule.WebsiteSlowResponseCount)
	}
	if rule.HostID != "h1" || rule.Host != "https://a.com" {
		t.Fatalf("规则主键异常: %+v", rule)
	}
}

// 规则落库后能被 dao 读回；老站点 0 值不会被写成默认值。
func TestDenoiseRuleRoundTrip(t *testing.T) {
	const dbPath = "./_handler_denoise_rule_test.db"
	_ = os.Remove(dbPath)

	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	rule := &entity.WebsiteAlarmRule{
		Host: "https://a.com", HostID: "h1",
		HealthFailN: 5, RecoverN: 3, WarmupSec: 90, FlapWindowSec: 450,
	}
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, "h1", rule); err != nil {
		t.Fatal(err)
	}
	got, err := dao.NewWebsite().GetAlarmRule("h1")
	if err != nil {
		t.Fatal(err)
	}
	if got.HealthFailN != 5 || got.RecoverN != 3 || got.WarmupSec != 90 || got.FlapWindowSec != 450 {
		t.Fatalf("规则读回异常: %+v", got)
	}

	// 老站点（字段缺失/为 0）保持 0，由 dao 侧回落默认值
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, "h2", &entity.WebsiteAlarmRule{HostID: "h2"}); err != nil {
		t.Fatal(err)
	}
	old, err := dao.NewWebsite().GetAlarmRule("h2")
	if err != nil {
		t.Fatal(err)
	}
	if old.HealthFailN != 0 || old.WarmupSec != 0 {
		t.Fatalf("老规则不应被写成非零默认值: %+v", old)
	}
}
