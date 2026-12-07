package apitest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// allowPrivateTargets 允许访问 httptest 的回环地址；用例结束后恢复默认。
func allowPrivateTargets(t *testing.T) {
	t.Helper()
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })
}

func TestRunPropagatesExtractedVariables(t *testing.T) {
	allowPrivateTargets(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Request-Id", "req-1")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":        0,
				"token":       "tk-123",
				"body":        string(body),
				"collection":  r.Header.Get("X-Collection"),
				"userHeader":  r.Header.Get("X-User"),
				"contentType": r.Header.Get("Content-Type"),
			})
		case "/profile":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  0,
				"name":  "Alice",
				"roles": []string{"admin", "user"},
				"auth":  r.Header.Get("Authorization"),
				"lang":  r.URL.Query().Get("lang"),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	coll := &entity.APITestCollection{
		ID:      "col1",
		Name:    "演示服务",
		BaseURL: srv.URL,
		Header: map[string]string{
			"X-Collection": "yes",
			"X-User":       "{{user}}", // 集合级 Header 也必须展开变量
		},
		Variables: []*entity.APITestVariable{
			{Key: "user", Value: "alice", Enable: true},
			{Key: "disabled", Value: "should-not-expand", Enable: false},
		},
	}

	login := &entity.APITestCase{
		ID: "case1", CollectionID: "col1", Name: "登录", Method: "post", URL: "/login",
		BodyType: "json", BodyJSON: `{"user":"{{user}}"}`,
		Assertions: []*entity.APITestAssertion{
			{ID: "a1", Enable: true, Type: entity.APITestAssertStatus, Op: entity.APITestOpEq, Expected: "2xx"},
			{ID: "a2", Enable: true, Type: entity.APITestAssertJSON, Target: "$.body", Op: entity.APITestOpEq, Expected: `{"user":"alice"}`},
			{ID: "a3", Enable: true, Type: entity.APITestAssertJSON, Target: "$.collection", Op: entity.APITestOpEq, Expected: "yes"},
			{ID: "a4", Enable: true, Type: entity.APITestAssertHeader, Target: "X-Request-Id", Op: entity.APITestOpExists},
			{ID: "a5", Enable: true, Type: entity.APITestAssertJSON, Target: "$.userHeader", Op: entity.APITestOpEq, Expected: "alice"},
		},
		Extractors: []*entity.APITestExtractor{
			{ID: "e1", Enable: true, Type: entity.APITestExtractJSON, Name: "token", Expression: "$.token"},
		},
		Sort: 1,
	}

	profile := &entity.APITestCase{
		ID: "case2", CollectionID: "col1", Name: "查询资料", Method: "GET", URL: "/profile",
		Header: map[string]string{"Authorization": "Bearer {{token}}"},
		Query:  map[string]string{"lang": "zh"},
		Assertions: []*entity.APITestAssertion{
			{ID: "b1", Enable: true, Type: entity.APITestAssertJSON, Target: "$.name", Op: entity.APITestOpEq, Expected: "Alice"},
			{ID: "b2", Enable: true, Type: entity.APITestAssertJSON, Target: "$.roles[0]", Op: entity.APITestOpEq, Expected: "admin"},
			{ID: "b3", Enable: true, Type: entity.APITestAssertJSON, Target: "$.auth", Op: entity.APITestOpEq, Expected: "Bearer tk-123"},
			{ID: "b4", Enable: true, Type: entity.APITestAssertJSON, Target: "$.lang", Op: entity.APITestOpEq, Expected: "zh"},
		},
		Sort: 2,
	}

	run := Run(&RunOptions{
		Collection: coll,
		Cases:      []*entity.APITestCase{profile, login}, // 故意乱序，验证按 Sort 执行
		Trigger:    entity.APITestTriggerCollection,
	})

	if run.Status != entity.APITestPass {
		t.Fatalf("整批应通过: status=%s cases=%+v", run.Status, run.Cases)
	}
	if run.Total != 2 || run.Passed != 2 {
		t.Fatalf("统计异常: %+v", run)
	}
	if run.Cases[0].CaseID != "case1" {
		t.Fatalf("用例未按 Sort 执行: %s", run.Cases[0].CaseID)
	}
	if run.Cases[0].Extracted["token"] != "tk-123" {
		t.Fatalf("token 未提取: %+v", run.Cases[0].Extracted)
	}
	if run.Variables["token"] != "tk-123" {
		t.Fatalf("提取变量未写回运行变量: %+v", run.Variables)
	}
	if run.Variables["baseURL"] != srv.URL {
		t.Fatalf("隐式 baseURL 变量缺失: %+v", run.Variables)
	}
	if strings.Contains(run.Cases[1].URL, "{{") {
		t.Fatalf("URL 变量未展开: %s", run.Cases[1].URL)
	}
	if !strings.Contains(run.Cases[1].URL, "lang=zh") {
		t.Fatalf("Query 未拼接: %s", run.Cases[1].URL)
	}
}

func TestRunDefaultAssertionRejects5xx(t *testing.T) {
	allowPrivateTargets(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	coll := &entity.APITestCollection{ID: "col1", Name: "服务", BaseURL: srv.URL}
	c := &entity.APITestCase{ID: "c1", CollectionID: "col1", Name: "5xx", Method: "GET", URL: "/"}
	run := Run(&RunOptions{Collection: coll, Cases: []*entity.APITestCase{c}})

	if run.Status != entity.APITestFail {
		t.Fatalf("5xx 无断言时应判失败, got=%s", run.Status)
	}
	if len(run.Cases[0].Assertions) != 1 || run.Cases[0].Assertions[0].AssertionID != "default-status" {
		t.Fatalf("默认断言异常: %+v", run.Cases[0].Assertions)
	}
}

func TestRunStopOnFail(t *testing.T) {
	allowPrivateTargets(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	coll := &entity.APITestCollection{ID: "col1", Name: "服务", BaseURL: srv.URL}
	pass := &entity.APITestCase{ID: "c1", CollectionID: "col1", Name: "通过", Method: "GET", URL: "/", Sort: 1}
	fail := &entity.APITestCase{
		ID: "c2", CollectionID: "col1", Name: "失败", Method: "GET", URL: "/", Sort: 2,
		Assertions: []*entity.APITestAssertion{
			{ID: "a1", Enable: true, Type: entity.APITestAssertStatus, Op: entity.APITestOpEq, Expected: "404"},
		},
	}
	next := &entity.APITestCase{ID: "c3", CollectionID: "col1", Name: "不应执行", Method: "GET", URL: "/", Sort: 3}

	run := Run(&RunOptions{
		Collection: coll, Cases: []*entity.APITestCase{pass, fail, next}, StopOnFail: true,
	})
	if run.Total != 2 || run.Failed != 1 || len(run.Cases) != 2 {
		t.Fatalf("StopOnFail 未生效: %+v", run)
	}
	if run.Status != entity.APITestFail {
		t.Fatalf("整批状态=%s want fail", run.Status)
	}
}

func TestRunErrorResult(t *testing.T) {
	coll := &entity.APITestCollection{ID: "col1", Name: "服务", BaseURL: "https://example.com"}
	c := &entity.APITestCase{ID: "c1", CollectionID: "col1", Name: "非法协议", Method: "GET", URL: "ftp://example.com"}
	run := Run(&RunOptions{Collection: coll, Cases: []*entity.APITestCase{c}})
	if run.Status != entity.APITestError || run.Errored != 1 {
		t.Fatalf("非法协议应记为错误: %+v", run)
	}
	if run.Cases[0].Error == "" {
		t.Fatalf("错误原因未记录: %+v", run.Cases[0])
	}
}

func TestRunBlocksPrivateTargetsByDefault(t *testing.T) {
	dao.SetAllowPrivateTargets(false)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("should-not-reach"))
	}))
	defer srv.Close()

	coll := &entity.APITestCollection{ID: "col1", Name: "服务", BaseURL: srv.URL}
	c := &entity.APITestCase{ID: "c1", CollectionID: "col1", Name: "内网", Method: "GET", URL: "/"}
	run := Run(&RunOptions{Collection: coll, Cases: []*entity.APITestCase{c}})
	if run.Status != entity.APITestError {
		t.Fatalf("默认应拦截内网目标: %+v", run)
	}
	if !strings.Contains(run.Cases[0].Error, "不允许") {
		t.Fatalf("错误信息应说明 SSRF 拦截: %s", run.Cases[0].Error)
	}
}

func TestRunFormAndURLEncodedBody(t *testing.T) {
	allowPrivateTargets(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ct":   r.Header.Get("Content-Type"),
			"body": string(body),
		})
	}))
	defer srv.Close()

	coll := &entity.APITestCollection{ID: "col1", Name: "服务", BaseURL: srv.URL}
	cases := []*entity.APITestCase{
		{
			ID: "xwww", CollectionID: "col1", Name: "urlencoded", Method: "POST", URL: "/",
			BodyType:     "x-www-form-urlencoded",
			BodyXWWWForm: map[string]string{"a": "1", "b": "two"},
			Assertions: []*entity.APITestAssertion{
				{ID: "a1", Enable: true, Type: entity.APITestAssertJSON, Target: "$.body", Op: entity.APITestOpContains, Expected: "a=1"},
			},
		},
		{
			ID: "form", CollectionID: "col1", Name: "form-data", Method: "POST", URL: "/",
			BodyType:     "form-data",
			BodyFormData: map[string]string{"field": "value"},
			Assertions: []*entity.APITestAssertion{
				{ID: "b1", Enable: true, Type: entity.APITestAssertJSON, Target: "$.ct", Op: entity.APITestOpContains, Expected: "multipart/form-data"},
				{ID: "b2", Enable: true, Type: entity.APITestAssertJSON, Target: "$.body", Op: entity.APITestOpContains, Expected: "value"},
			},
		},
	}
	run := Run(&RunOptions{Collection: coll, Cases: cases})
	if run.Status != entity.APITestPass {
		t.Fatalf("表单请求应通过: %+v", run.Cases)
	}
}

func TestResolveURL(t *testing.T) {
	cases := []struct {
		name string
		base string
		raw  string
		want string
		bad  bool
	}{
		{"绝对地址", "https://api.example.com", "https://other.example.com/x", "https://other.example.com/x", false},
		{"根相对", "https://api.example.com/v1", "/users", "https://api.example.com/users", false},
		{"路径相对补斜杠", "https://api.example.com/v1", "users", "https://api.example.com/v1/users", false},
		{"路径相对已有斜杠", "https://api.example.com/v1/", "users", "https://api.example.com/v1/users", false},
		{"无 BaseURL", "", "/users", "", true},
		{"非法 BaseURL", "ftp://api.example.com", "/users", "", true},
		{"非法协议", "https://api.example.com", "ftp://x", "", true},
	}
	for _, c := range cases {
		got, err := resolveURL(c.base, c.raw)
		if c.bad {
			if err == nil {
				t.Fatalf("%s: 应报错, got=%q", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Fatalf("%s: got=%q want %q", c.name, got, c.want)
		}
	}
}

func TestEffectiveTimeout(t *testing.T) {
	cases := []struct {
		ms   int64
		want time.Duration
	}{
		{0, DefaultTimeout},
		{500, MinTimeout},
		{15000, 15 * time.Second},
		{999999, MaxTimeout},
	}
	for _, c := range cases {
		if got := effectiveTimeout(c.ms); got != c.want {
			t.Fatalf("effectiveTimeout(%d)=%v want %v", c.ms, got, c.want)
		}
	}
}

func TestRunNilCollection(t *testing.T) {
	run := Run(&RunOptions{})
	if run.Status != entity.APITestError || len(run.Cases) != 0 {
		t.Fatalf("空集合执行应返回错误报告: %+v", run)
	}
}

func TestRunNoCases(t *testing.T) {
	coll := &entity.APITestCollection{ID: "col1", Name: "空集合"}
	run := Run(&RunOptions{Collection: coll})
	if run.Status != entity.APITestError || run.Total != 0 {
		t.Fatalf("没有用例时不应判为通过: %+v", run)
	}
}

func TestRunExpandsAssertionVariables(t *testing.T) {
	allowPrivateTargets(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":"ok"}`))
	}))
	defer srv.Close()

	coll := &entity.APITestCollection{
		ID: "col1", Name: "服务", BaseURL: srv.URL,
		Variables: []*entity.APITestVariable{{Key: "want", Value: "ok", Enable: true}},
	}
	c := &entity.APITestCase{
		ID: "c1", CollectionID: "col1", Name: "变量断言", Method: "GET", URL: "/",
		Assertions: []*entity.APITestAssertion{
			{ID: "a1", Enable: true, Type: entity.APITestAssertJSON, Target: "$.value", Op: entity.APITestOpEq, Expected: "{{want}}"},
		},
	}
	run := Run(&RunOptions{Collection: coll, Cases: []*entity.APITestCase{c}})
	if run.Status != entity.APITestPass {
		t.Fatalf("断言变量未展开: %+v", run.Cases[0])
	}

	// 断言引用不存在的变量应直接报错，而不是把字面量当成期望值
	coll.Variables = nil
	run = Run(&RunOptions{Collection: coll, Cases: []*entity.APITestCase{c}})
	if run.Status != entity.APITestError {
		t.Fatalf("缺失断言变量应记为错误: %+v", run.Cases[0])
	}
	if !strings.Contains(run.Cases[0].Error, "want") {
		t.Fatalf("错误信息应包含变量名: %s", run.Cases[0].Error)
	}
}

func TestPreviewHeadersLimit(t *testing.T) {
	header := http.Header{}
	header.Set("X-Big", strings.Repeat("x", reportHeaderValueLimit+1000))
	header.Set("X-Small", "ok")

	out := previewHeaders(header)
	if len(out["X-Big"]) != 1 || len(out["X-Big"][0]) > reportHeaderValueLimit+20 {
		t.Fatalf("大响应头未截断: %d", len(out["X-Big"][0]))
	}
	if out["X-Small"][0] != "ok" {
		t.Fatalf("小响应头不应受影响: %+v", out)
	}
	if len(out) > reportHeaderCountLimit {
		t.Fatalf("响应头数量未受限: %d", len(out))
	}
}

func TestPreviewBodyTruncates(t *testing.T) {
	body := strings.Repeat("x", reportBodyLimit+10)
	got := previewBody([]byte(body))
	if len(got) <= reportBodyLimit {
		t.Fatalf("预览未截断: %d", len(got))
	}
	if !strings.Contains(got, "已截断") {
		t.Fatalf("预览应提示截断: %q", got[len(got)-30:])
	}
}
