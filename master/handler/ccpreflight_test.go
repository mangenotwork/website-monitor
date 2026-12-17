package handler

import (
	"testing"

	"website-monitor/master/dao"
)

func TestParseCCParamValidation(t *testing.T) {
	old := dao.AllowPrivateTargets()
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(old) })

	cases := []struct {
		name string
		body string
		bad  bool
	}{
		{"未授权", `{"url":"http://127.0.0.1:1/x","confirmAuthorized":false}`, true},
		{"非法方法", `{"url":"http://127.0.0.1:1/x","method":"PUT","confirmAuthorized":true}`, true},
		{"并发超限", `{"url":"http://127.0.0.1:1/x","concurrency":21,"confirmAuthorized":true}`, true},
		{"时长太短", `{"url":"http://127.0.0.1:1/x","durationSec":4,"confirmAuthorized":true}`, true},
		{"QPS 超限", `{"url":"http://127.0.0.1:1/x","qps":101,"confirmAuthorized":true}`, true},
		{"超时太短", `{"url":"http://127.0.0.1:1/x","timeoutMs":500,"confirmAuthorized":true}`, true},
		{"连续拦截次数过小", `{"url":"http://127.0.0.1:1/x","blockConsecutive":2,"confirmAuthorized":true}`, true},
		{"合法", `{"url":"http://127.0.0.1:1/x","method":"POST","concurrency":5,"durationSec":10,"qps":20,"timeoutMs":5000,"blockConsecutive":5,"confirmAuthorized":true}`, false},
	}
	for _, c := range cases {
		ctx, _ := subdomainTestCtx(t, "POST", "/api/ccpreflight/start", c.body)
		cfg, err := parseCCParam(ctx)
		if c.bad {
			if err == nil {
				t.Fatalf("%s 应被拒绝: %+v", c.name, cfg)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s 应通过: %v", c.name, err)
		}
		if cfg.StopOnBlock != true || cfg.BlockConsecutive != 5 {
			t.Fatalf("安全参数未生效: %+v", cfg)
		}
	}
}
