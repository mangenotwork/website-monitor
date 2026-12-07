package apitest

import (
	"net/http"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func testContext(body string) *AssertContext {
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("X-Trace", "trace-1")
	header.Add("Set-Cookie", "sid=s-1; Path=/")
	return &AssertContext{
		Code:     200,
		Header:   header,
		Cookies:  []*http.Cookie{{Name: "sid", Value: "s-1"}},
		Body:     []byte(body),
		Duration: 120 * time.Millisecond,
	}
}

func TestEvalStatusAssertion(t *testing.T) {
	cases := []struct {
		op       string
		expected string
		code     int
		pass     bool
	}{
		{entity.APITestOpEq, "200", 200, true},
		{entity.APITestOpEq, "200", 500, false},
		{entity.APITestOpNe, "200", 500, true},
		{entity.APITestOpEq, "2xx", 201, true},
		{entity.APITestOpEq, "2xx", 500, false},
		{entity.APITestOpEq, "200,201,204", 204, true},
		{entity.APITestOpEq, "200,201,204", 500, false},
		{entity.APITestOpGte, "200", 200, true},
		{entity.APITestOpLt, "300", 200, true},
	}
	for _, c := range cases {
		ctx := testContext("")
		ctx.Code = c.code
		res := EvalAssertion(&entity.APITestAssertion{
			Type: entity.APITestAssertStatus, Op: c.op, Expected: c.expected,
		}, ctx)
		if res.Pass != c.pass {
			t.Fatalf("status %s %s code=%d pass=%v want %v (%s)", c.op, c.expected, c.code, res.Pass, c.pass, res.Msg)
		}
	}
}

func TestEvalJSONAssertions(t *testing.T) {
	body := `{"code":0,"data":{"token":"tk-1","count":3,"ok":true,"nil":null}}`

	cases := []struct {
		name     string
		assert   *entity.APITestAssertion
		expected bool
	}{
		{"字符串相等", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.token", Op: entity.APITestOpEq, Expected: "tk-1"}, true},
		{"字符串带引号", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.token", Op: entity.APITestOpEq, Expected: `"tk-1"`}, true},
		{"数字相等", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.count", Op: entity.APITestOpEq, Expected: "3"}, true},
		{"数字大于", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.count", Op: entity.APITestOpGt, Expected: "1"}, true},
		{"数字小于失败", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.count", Op: entity.APITestOpLt, Expected: "1"}, false},
		{"布尔值", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.ok", Op: entity.APITestOpEq, Expected: "true"}, true},
		{"字段存在", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.token", Op: entity.APITestOpExists}, true},
		{"字段不存在", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.nope", Op: entity.APITestOpNotExists}, true},
		{"字段不存在失败", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.nope", Op: entity.APITestOpExists}, false},
		{"包含子串", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.token", Op: entity.APITestOpContains, Expected: "tk"}, true},
		{"正则", &entity.APITestAssertion{Type: entity.APITestAssertJSON, Target: "$.data.token", Op: entity.APITestOpRegex, Expected: `^tk-`}, true},
	}
	for _, c := range cases {
		res := EvalAssertion(c.assert, testContext(body))
		if res.Pass != c.expected {
			t.Fatalf("%s: pass=%v want %v (%s)", c.name, res.Pass, c.expected, res.Msg)
		}
	}
}

func TestEvalBodyAndHeaderAssertions(t *testing.T) {
	ctx := testContext(`{"msg":"ok"}`)

	res := EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertBodyContains, Expected: `"msg"`,
	}, ctx)
	if !res.Pass {
		t.Fatalf("body_contains 应通过: %s", res.Msg)
	}

	res = EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertBodyNotContains, Expected: "error",
	}, ctx)
	if !res.Pass {
		t.Fatalf("body_not_contains 应通过: %s", res.Msg)
	}

	res = EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertBodyRegex, Expected: `"msg"\s*:\s*"ok"`,
	}, ctx)
	if !res.Pass {
		t.Fatalf("body_regex 应通过: %s", res.Msg)
	}

	res = EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertHeader, Target: "X-Trace", Op: entity.APITestOpEq, Expected: "trace-1",
	}, ctx)
	if !res.Pass {
		t.Fatalf("header 相等应通过: %s", res.Msg)
	}

	res = EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertHeader, Target: "Missing", Op: entity.APITestOpNotExists,
	}, ctx)
	if !res.Pass {
		t.Fatalf("header not_exists 应通过: %s", res.Msg)
	}
}

func TestEvalResponseTimeAssertion(t *testing.T) {
	res := EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertRespTime, Op: entity.APITestOpLt, Expected: "500",
	}, testContext(""))
	if !res.Pass {
		t.Fatalf("120ms < 500ms 应通过: %s", res.Msg)
	}

	res = EvalAssertion(&entity.APITestAssertion{
		Type: entity.APITestAssertRespTime, Op: entity.APITestOpGt, Expected: "500",
	}, testContext(""))
	if res.Pass {
		t.Fatalf("120ms > 500ms 不应通过")
	}
}

func TestEvalUnknownAssertion(t *testing.T) {
	res := EvalAssertion(&entity.APITestAssertion{Type: "nope"}, testContext(""))
	if res.Pass {
		t.Fatal("未知断言类型不应通过")
	}
}

func TestExtractValues(t *testing.T) {
	ctx := testContext(`{"data":{"token":"tk-9"}}`)

	token, err := Extract(&entity.APITestExtractor{Type: entity.APITestExtractJSON, Name: "token", Expression: "$.data.token"}, ctx)
	if err != nil || token != "tk-9" {
		t.Fatalf("JSON 提取异常: token=%q err=%v", token, err)
	}

	header, err := Extract(&entity.APITestExtractor{Type: entity.APITestExtractHeader, Name: "trace", Expression: "X-Trace"}, ctx)
	if err != nil || header != "trace-1" {
		t.Fatalf("Header 提取异常: %q %v", header, err)
	}

	re, err := Extract(&entity.APITestExtractor{Type: entity.APITestExtractRegex, Name: "id", Expression: `"token":"(tk-\d+)"`}, ctx)
	if err != nil || re != "tk-9" {
		t.Fatalf("正则提取异常: %q %v", re, err)
	}

	cookie, err := Extract(&entity.APITestExtractor{Type: entity.APITestExtractCookie, Name: "sid", Expression: "sid"}, ctx)
	if err != nil || cookie != "s-1" {
		t.Fatalf("Cookie 提取异常: %q %v", cookie, err)
	}

	if _, err := Extract(&entity.APITestExtractor{Type: entity.APITestExtractJSON, Expression: "$.missing"}, ctx); err == nil {
		t.Fatal("JSONPath 未匹配应报错")
	}
}
