package business

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func kwRule(words ...string) *KeywordRule {
	return &KeywordRule{Enabled: true, Words: words, MinHits: 1}
}

// 只匹配可见文本：JS 里的 Exception、数字 504、URL 参数都不算命中。
func TestKeywordIgnoresScriptAndStyle(t *testing.T) {
	html := `<html><head>
<style>.err{color:red;content:"数据库错误"}</style>
<script>var e = "Exception thrown"; var code = 504; // 系统异常
</script>
</head><body><p>欢迎访问</p></body></html>`

	if hit := matchKeyword("text/html; charset=utf-8", []byte(html), kwRule("Exception thrown", "系统异常", "数据库错误")); hit != nil {
		t.Fatalf("JS/样本文本不应命中: %+v", hit)
	}

	// 数字不加边界时也不该被 5040 命中
	if hit := matchKeyword("text/html", []byte(`<body><span>订单号 5040123</span></body>`), kwRule("504")); hit != nil {
		t.Fatalf("504 不应命中 5040123: %+v", hit)
	}
}

// 真实错误页（HTTP 200 + 正文写着数据库错误）必须命中。
func TestKeywordMatchesRealErrorPage(t *testing.T) {
	html := `<html><body><h1>系统异常</h1><p>数据库连接失败，请联系管理员</p></body></html>`
	hit := matchKeyword("text/html", []byte(html), kwRule("数据库连接失败"))
	if hit == nil {
		t.Fatal("错误页应命中")
	}
	if hit.Word != "数据库连接失败" || hit.Source != "html" {
		t.Fatalf("命中信息异常: %+v", hit)
	}
	if !strings.Contains(hit.Snippet, "数据库连接失败") {
		t.Fatalf("片段应包含命中词: %q", hit.Snippet)
	}
}

// HTML 实体要能被解码后再匹配（PHP 报错常用 &#039; 等）。
func TestKeywordDecodesEntities(t *testing.T) {
	html := `<p>Fatal error&colon; Uncaught Exception</p>`
	hit := matchKeyword("text/html", []byte(html), kwRule("Fatal error:"))
	if hit != nil {
		t.Fatalf("&colon; 未实现解码时不应误命中: %+v", hit)
	}
	// 常规实体
	html2 := `<p>Tom &amp; Jerry 数据库错误</p>`
	hit = matchKeyword("text/html", []byte(html2), kwRule("数据库错误"))
	if hit == nil {
		t.Fatal("实体旁边的词应命中")
	}
}

// 例外词：文档/帮助中心页面同时提到这些词时不应该报警。
func TestKeywordExceptionWords(t *testing.T) {
	html := `<html><body><h1>错误码说明</h1>
<p>当后端返回「数据库错误」时，请检查连接池配置。</p></body></html>`

	rule := kwRule("数据库错误")
	if hit := matchKeyword("text/html", []byte(html), rule); hit == nil {
		t.Fatal("无例外词时应命中（说明这是文档页）")
	}

	rule.Excepts = []string{"错误码说明"}
	if hit := matchKeyword("text/html", []byte(html), rule); hit != nil {
		t.Fatalf("例外词存在时不应命中: %+v", hit)
	}
}

// 命中次数阈值：页面底部偶然出现一次不算。
func TestKeywordMinHits(t *testing.T) {
	html := `<html><body><p>数据库错误</p></body></html>`
	rule := kwRule("数据库错误")
	rule.MinHits = 2
	if hit := matchKeyword("text/html", []byte(html), rule); hit != nil {
		t.Fatalf("命中 1 次但阈值 2，不应命中: %+v", hit)
	}

	html2 := `<p>数据库错误</p><p>数据库错误</p>`
	hit := matchKeyword("text/html", []byte(html2), rule)
	if hit == nil || hit.Count != 2 {
		t.Fatalf("命中 2 次应触发: %+v", hit)
	}
}

// 内容类型白名单：图片/二进制不参与匹配。
func TestKeywordContentTypes(t *testing.T) {
	body := []byte("数据库错误")
	rule := kwRule("数据库错误")

	if hit := matchKeyword("image/png", body, rule); hit != nil {
		t.Fatalf("图片不应匹配: %+v", hit)
	}
	if hit := matchKeyword("application/octet-stream", body, rule); hit != nil {
		t.Fatalf("二进制不应匹配: %+v", hit)
	}
	if hit := matchKeyword("text/html", body, rule); hit == nil {
		t.Fatal("html 应匹配")
	}
	if hit := matchKeyword("text/plain", body, rule); hit == nil {
		t.Fatal("text/plain 应匹配")
	}

	// JSON：只匹配值，不匹配 key（"error" 作为 key 几乎总存在）
	js := []byte(`{"error":"none","data":{"message":"数据库错误"}}`)
	if hit := matchKeyword("application/json", js, kwRule("error")); hit != nil {
		t.Fatalf("JSON key 不应命中: %+v", hit)
	}
	if hit := matchKeyword("application/json", js, kwRule("数据库错误")); hit == nil {
		t.Fatal("JSON 值应命中")
	}
}

// 关闭时不采样、不匹配，避免无谓开销。
func TestKeywordDisabledNoWork(t *testing.T) {
	rule := &KeywordRule{Enabled: false, Words: []string{"数据库错误"}}
	if rule.enabled() {
		t.Fatal("关闭时 enabled() 应为 false")
	}
	if hit := matchKeyword("text/html", []byte("数据库错误"), rule); hit != nil {
		t.Fatalf("关闭时不应命中: %+v", hit)
	}
	if hit := matchKeyword("text/html", []byte("数据库错误"), nil); hit != nil {
		t.Fatal("nil 规则不应命中")
	}
}

// 中文没有词边界；ASCII 词要求边界。
func TestKeywordBoundaries(t *testing.T) {
	text := "An Exception occurred while rendering"
	if hit := matchKeyword("text/plain", []byte(text), kwRule("Exception")); hit == nil {
		t.Fatal("独立单词应命中")
	}
	if hit := matchKeyword("text/plain", []byte("ExceptionsHandler"), kwRule("Exception")); hit != nil {
		t.Fatalf("英文子串不应命中: %+v", hit)
	}

	// 中文子串按原样匹配
	if hit := matchKeyword("text/plain", []byte("发生系统异常情况"), kwRule("系统异常")); hit == nil {
		t.Fatal("中文子串应命中")
	}
}

// 大小写不敏感。
func TestKeywordCaseInsensitive(t *testing.T) {
	if hit := matchKeyword("text/plain", []byte("FATAL ERROR here"), kwRule("fatal error")); hit == nil {
		t.Fatal("应大小写不敏感")
	}
}

// stripHTML 的基本行为：注释、属性、嵌套 script。
func TestStripHTMLBasics(t *testing.T) {
	cases := []struct {
		in   string
		want string
		not  string
	}{
		{`<div class="a" data-x="数据库错误">正文</div>`, "正文", "数据库错误"},
		{`<!-- 数据库错误 --><p>正文</p>`, "正文", "数据库错误"},
		{`<script type="text/javascript">var a="数据库错误"</script><p>正文</p>`, "正文", "数据库错误"},
		{`<style>p{content:"数据库错误"}</style><p>正文</p>`, "正文", "数据库错误"},
		{`<SCRIPT>数据库错误</SCRIPT><p>正文</p>`, "正文", "数据库错误"},
		{`<p>a &amp; b</p>`, "a & b", ""},
	}
	for _, c := range cases {
		got := stripHTML(c.in)
		if !strings.Contains(got, c.want) {
			t.Errorf("stripHTML(%q) = %q，应包含 %q", c.in, got, c.want)
		}
		if c.not != "" && strings.Contains(got, c.not) {
			t.Errorf("stripHTML(%q) = %q，不应包含 %q", c.in, got, c.not)
		}
	}
}

// 端到端：开启关键词的站点请求到错误页 → 生成 keyword 报警日志；关闭时不采样。
func TestCheckUriKeywordEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><h1>数据库错误</h1><p>请联系管理员</p></body></html>`))
	}))
	defer srv.Close()

	item := &WebsiteItem{
		Website: &Website{
			Host: srv.URL, HostID: "h-kw", MonitorRate: 1,
			WebsiteSlowResponseTime: 3000,
			KeywordAlert:            true,
			Keywords:                []string{"数据库错误"},
			KeywordMinHits:          1,
		},
		Conn: nil,
	}

	// 直接调用 checkUri，Put 会写日志文件；这里只关心生成的对象
	mLog := &MonitorLog{Time: time.Now().Format("2006-01-02 15:04:05")}
	item.resetStage(mLog, "Health", srv.URL)
	item.checkUri(mLog, srv.URL, "test: ")

	if mLog.AlertType != AlertTypeKeyword {
		t.Fatalf("应产生 keyword 报警，实际: type=%q msg=%q", mLog.AlertType, mLog.Msg)
	}
	if !strings.Contains(mLog.Msg, "数据库错误") {
		t.Fatalf("报警文案应包含命中词: %q", mLog.Msg)
	}
	if mLog.Metrics == nil || mLog.Metrics.Keyword == nil {
		t.Fatalf("metrics 应带 keyword 命中信息: %+v", mLog.Metrics)
	}
	if mLog.Metrics.BodySample != "" {
		t.Fatalf("采样内容用完应清空，避免上报: %q", mLog.Metrics.BodySample)
	}

	// 关闭关键词：相同页面应判为 passed，且不采样本体
	item.Website.KeywordAlert = false
	mLog2 := &MonitorLog{Time: time.Now().Format("2006-01-02 15:04:05")}
	item.resetStage(mLog2, "Health", srv.URL)
	item.checkUri(mLog2, srv.URL, "test: ")

	if mLog2.Msg != "passed" {
		t.Fatalf("关闭关键词时应 passed，实际: %q", mLog2.Msg)
	}
	if mLog2.Metrics != nil && mLog2.Metrics.BodySample != "" {
		t.Fatalf("关闭关键词时不应采样本体: %q", mLog2.Metrics.BodySample)
	}
}

// 状态码异常优先：502 页面正文即使含敏感词也只报 code。
func TestCheckUriKeywordAfterCodeCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<p>数据库错误</p>`))
	}))
	defer srv.Close()

	item := &WebsiteItem{Website: &Website{
		Host: srv.URL, HostID: "h-kw2",
		WebsiteSlowResponseTime: 5000,
		KeywordAlert:            true,
		Keywords:                []string{"数据库错误"},
		KeywordMinHits:          1,
	}}

	mLog := &MonitorLog{Time: time.Now().Format("2006-01-02 15:04:05")}
	item.resetStage(mLog, "Health", srv.URL)
	item.checkUri(mLog, srv.URL, "test: ")

	if mLog.AlertType != AlertTypeCode {
		t.Fatalf("状态码异常应优先: type=%q msg=%q", mLog.AlertType, mLog.Msg)
	}
}
