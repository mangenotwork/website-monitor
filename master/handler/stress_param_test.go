package handler

import (
	"strings"
	"testing"
)

func TestParseStressTestParamDefaults(t *testing.T) {
	cfg, _, err := parseStressTestParam(newGinCtx(t, `{"url":"http://127.0.0.1:8080/api"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Method != "GET" || cfg.Concurrency != stressDefaultConc ||
		cfg.DurationSec != stressDefaultDuration || cfg.TimeoutMs != stressDefaultTimeout ||
		cfg.ExpectStatus != "2xx" {
		t.Fatalf("默认值异常: %+v", cfg)
	}
}

func TestParseStressTestParamNormalizes(t *testing.T) {
	cfg, _, err := parseStressTestParam(newGinCtx(t, `{
		"url":" http://127.0.0.1:8080/api?x=1 ",
		"method":"post",
		"bodyType":"JSON",
		"bodyJson":"{\"a\":1}",
		"concurrency":20,
		"durationSec":60,
		"rampSec":10,
		"qps":100,
		"maxRequests":10000,
		"timeoutMs":3000,
		"expectStatus":" 2xx,301 ",
		"insecureTLS":true,
		"header":{"X-Token":"t"},
		"query":{"q":"a b"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Method != "POST" || cfg.BodyType != "json" || cfg.URL != "http://127.0.0.1:8080/api?x=1" {
		t.Fatalf("规范化异常: %+v", cfg)
	}
	if cfg.ExpectStatus != "2xx,301" || !cfg.InsecureTLS || cfg.Concurrency != 20 {
		t.Fatalf("参数丢失: %+v", cfg)
	}
}

func TestParseStressTestParamRejectsBadValues(t *testing.T) {
	base := `"url":"http://127.0.0.1:8080/api"`
	cases := []string{
		`{"url":"","method":"GET"}`,
		`{"url":"ftp://127.0.0.1/api"}`,
		`{"url":"http://127.0.0.1/api#frag"}`,
		`{` + base + `,"method":"TRACE"}`,
		`{` + base + `,"bodyType":"yaml"}`,
		`{` + base + `,"concurrency":201}`,
		`{` + base + `,"durationSec":1801}`,
		`{` + base + `,"durationSec":5,"rampSec":6}`,
		`{` + base + `,"qps":1001}`,
		`{` + base + `,"maxRequests":1000001}`,
		`{` + base + `,"timeoutMs":999}`,
		`{` + base + `,"expectStatus":"abc"}`,
		`{` + base + `,"expectStatus":"2xx,"}`,
	}
	for _, body := range cases {
		if _, _, err := parseStressTestParam(newGinCtx(t, body)); err == nil {
			t.Fatalf("非法参数应报错: %s", body)
		}
	}
}

func TestValidateStressStatusSpec(t *testing.T) {
	for _, spec := range []string{"2xx", "200", "200,201,204", "3xx,404", "5xx"} {
		if err := validateStressStatusSpec(spec); err != nil {
			t.Fatalf("%q 应通过: %v", spec, err)
		}
	}
	for _, spec := range []string{"", "2xx,", "abc", "99", "600", "2x"} {
		if err := validateStressStatusSpec(spec); err == nil {
			t.Fatalf("%q 应报错", spec)
		}
	}
}

func TestParseStressTestParamBodySize(t *testing.T) {
	body := strings.Repeat("x", stressMaxBodySize+1)
	payload := `{"url":"http://127.0.0.1/api","bodyType":"text","bodyText":"` + body + `"}`
	if _, _, err := parseStressTestParam(newGinCtx(t, payload)); err == nil {
		t.Fatal("超大请求体应报错")
	}
}
