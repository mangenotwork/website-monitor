package handler

import (
	"strconv"
	"strings"
	"testing"

	"website-monitor/master/entity"
)

func TestParseAPITestCollectionParam(t *testing.T) {
	if _, err := parseAPITestCollectionParam(newGinCtx(t, `{"name":"  "}`)); err == nil {
		t.Fatal("空集合名应报错")
	}

	if _, err := parseAPITestCollectionParam(newGinCtx(t, `{"name":"x","baseURL":"ftp://a.com"}`)); err == nil {
		t.Fatal("非 http/https BaseURL 应报错")
	}

	if _, err := parseAPITestCollectionParam(newGinCtx(t, `{"name":"x","baseURL":"https://a.com/?a=1"}`)); err == nil {
		t.Fatal("BaseURL 带 Query 应报错")
	}

	param, err := parseAPITestCollectionParam(newGinCtx(t, `{
		"name":" 订单服务 ",
		"baseURL":" https://api.example.com/ ",
		"header":{" X-Env ":"test","":"skip"},
		"variables":[{"key":"token","value":"t","enable":true,"note":" 登录态 "}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.Name != "订单服务" || param.BaseURL != "https://api.example.com" {
		t.Fatalf("去空白/去尾斜杠异常: %+v", param)
	}
	if _, ok := param.Header["X-Env"]; !ok {
		t.Fatalf("Header key 未去空白: %+v", param.Header)
	}
	if _, ok := param.Header[""]; ok {
		t.Fatalf("空 Header key 应被丢弃: %+v", param.Header)
	}
	if len(param.Variables) != 1 || param.Variables[0].Note != "登录态" {
		t.Fatalf("变量解析异常: %+v", param.Variables)
	}
}

func TestParseAPITestCollectionParamRejectsBadVariables(t *testing.T) {
	cases := []string{
		`{"name":"x","variables":[{"key":"bad name","value":"v","enable":true}]}`,
		`{"name":"x","variables":[{"key":"a","value":"1","enable":true},{"key":"a","value":"2","enable":true}]}`,
		`{"name":"x","variables":[{"key":"1a","value":"v","enable":true}]}`,
	}
	for _, body := range cases {
		if _, err := parseAPITestCollectionParam(newGinCtx(t, body)); err == nil {
			t.Fatalf("非法变量应报错: %s", body)
		}
	}
}

func TestParseAPITestCaseParam(t *testing.T) {
	if _, err := parseAPITestCaseParam(newGinCtx(t, `{"name":"x","url":"","method":"GET"}`)); err == nil {
		t.Fatal("空 URL 应报错")
	}
	if _, err := parseAPITestCaseParam(newGinCtx(t, `{"name":"x","url":"/a","method":"TRACE"}`)); err == nil {
		t.Fatal("未知方法应报错")
	}
	if _, err := parseAPITestCaseParam(newGinCtx(t, `{"name":"x","url":"/a","method":"GET","bodyType":"yaml"}`)); err == nil {
		t.Fatal("未知 Body 类型应报错")
	}
	if _, err := parseAPITestCaseParam(newGinCtx(t, `{"name":"x","url":"/a","method":"GET","timeoutMs":600000}`)); err == nil {
		t.Fatal("超时越界应报错")
	}

	param, err := parseAPITestCaseParam(newGinCtx(t, `{
		"name":" 登录 ",
		"method":"post",
		"url":" /login ",
		"bodyType":"JSON",
		"bodyJson":"{\"a\":1}",
		"header":{" X-Token ":" t "},
		"timeoutMs":15000,
		"assertions":[{"type":"status","op":"eq","expected":"200","enable":true}],
		"extractors":[{"type":"json","name":"token","expression":"$.data.token","enable":true}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.Name != "登录" || param.Method != "POST" || param.URL != "/login" || param.BodyType != "json" {
		t.Fatalf("规范化异常: %+v", param)
	}
	if param.Header["X-Token"] != " t " {
		t.Fatalf("Header 值不应被 trim: %q", param.Header["X-Token"])
	}
	if len(param.Assertions) != 1 || param.Assertions[0].ID == "" {
		t.Fatalf("断言 ID 未补齐: %+v", param.Assertions)
	}
	if len(param.Extractors) != 1 || param.Extractors[0].Name != "token" {
		t.Fatalf("提取器解析异常: %+v", param.Extractors)
	}
}

func TestParseAPITestCaseParamRejectsBadAssertions(t *testing.T) {
	base := `{"name":"x","url":"/a","method":"GET","assertions":[`
	cases := []string{
		base + `{"type":"status","op":"exists","expected":"200"}]}`,
		base + `{"type":"status","op":"eq","expected":""}]}`,
		base + `{"type":"resp_time","op":"eq","expected":"abc"}]}`,
		base + `{"type":"json","op":"eq","expected":"1"}]}`,
		base + `{"type":"body_regex","op":"","expected":"["}]}`,
		base + `{"type":"json","op":"regex","target":"$.a","expected":""}]}`,
		base + `{"type":"unknown","op":"eq","expected":"1"}]}`,
		base + `{"type":"json","op":"bad","target":"$.a","expected":"1"}]}`,
		base + `{"type":"header","op":"gt","target":"X-Rate","expected":"1"}]}`,
	}
	for _, body := range cases {
		if _, err := parseAPITestCaseParam(newGinCtx(t, body)); err == nil {
			t.Fatalf("非法断言应报错: %s", body)
		}
	}
}

func TestParseAPITestCaseParamRejectsBadExtractors(t *testing.T) {
	base := `{"name":"x","url":"/a","method":"GET","extractors":[`
	cases := []string{
		base + `{"type":"json","name":"bad name","expression":"$.a"}]}`,
		base + `{"type":"json","name":"a","expression":""}]}`,
		base + `{"type":"regex","name":"a","expression":"["}]}`,
		base + `{"type":"json","name":"a","expression":"$.a"},{"type":"json","name":"a","expression":"$.b"}]}`,
		base + `{"type":"nope","name":"a","expression":"$.a"}]}`,
	}
	for _, body := range cases {
		if _, err := parseAPITestCaseParam(newGinCtx(t, body)); err == nil {
			t.Fatalf("非法提取器应报错: %s", body)
		}
	}
}

func TestParseAPITestRunParam(t *testing.T) {
	param, err := parseAPITestRunParam(newGinCtx(t, `{"vars":{"token":"t"},"stopOnFail":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.Vars["token"] != "t" || !param.StopOnFail {
		t.Fatalf("运行参数解析异常: %+v", param)
	}

	if _, err := parseAPITestRunParam(newGinCtx(t, `{"vars":{"bad name":"v"}}`)); err == nil {
		t.Fatal("非法运行变量名应报错")
	}

	// 空 body 视为无附加参数
	if _, err := parseAPITestRunParam(newGinCtx(t, ``)); err != nil {
		t.Fatalf("空 body 应允许: %v", err)
	}
}

func TestSanitizeAPITestVariablesKeepsEnable(t *testing.T) {
	list, err := sanitizeAPITestVariables([]*entity.APITestVariable{
		{Key: "a", Value: "1", Enable: true},
		{Key: "b", Value: "2", Enable: false},
		{Key: "", Value: "skip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || !list[0].Enable || list[1].Enable {
		t.Fatalf("变量启用状态异常: %+v", list)
	}
}

func TestAPITestVarNamePattern(t *testing.T) {
	for _, name := range []string{"token", "_x", "a.b", "a-b", "A1"} {
		if !apiTestVarNamePattern.MatchString(name) {
			t.Fatalf("%q 应是合法变量名", name)
		}
	}
	for _, name := range []string{"", "1a", "a b", "a/b", "变量"} {
		if apiTestVarNamePattern.MatchString(name) {
			t.Fatalf("%q 不应是合法变量名", name)
		}
	}
}

func TestSanitizeAPITestHeaderRejectsHugeValue(t *testing.T) {
	_, err := sanitizeAPITestHeader(map[string]string{
		"X-Big": strings.Repeat("x", maxAPITestHeaderValue+1),
	}, "Header")
	if err == nil {
		t.Fatalf("超长 Header 值应报错")
	}

	out, err := sanitizeAPITestHeader(map[string]string{"X-Ok": "v"}, "Header")
	if err != nil || out["X-Ok"] != "v" {
		t.Fatalf("正常 Header 应通过: %+v %v", out, err)
	}
}

func TestAPITestRunParamTooManyVars(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"vars":{`)
	for i := 0; i < 120; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"v`)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`":1`)
	}
	b.WriteString(`}}`)
	if _, err := parseAPITestRunParam(newGinCtx(t, b.String())); err == nil {
		t.Fatal("变量数量超限应报错")
	}
}
