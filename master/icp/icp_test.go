package icp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 判断 URL 校验：测试里允许回环地址。
func allowAll(string) error { return nil }

// 首页 footer 中带备案链接与公司信息。
func TestExtractFromFooter(t *testing.T) {
	page := `<!DOCTYPE html><html><head><title>某某科技 - 首页</title></head><body>
<div class="content">欢迎</div>
<footer class="site-footer">
  <p>© 2024 某某科技有限公司 版权所有</p>
  <p>地址：北京市海淀区中关村大街1号院3号楼 电话：010-88886666 邮箱：contact@example.com</p>
  <p><a href="https://beian.miit.gov.cn/" target="_blank">京ICP备12345678号-1</a></p>
</footer>
</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	if info.ICP != "京ICP备12345678号-1" {
		t.Fatalf("备案号提取异常: %q (note=%s)", info.ICP, info.Note)
	}
	if info.ICPType != icpTypeBeian {
		t.Fatalf("类型异常: %s", info.ICPType)
	}
	if info.Confidence < 90 {
		t.Fatalf("footer 命中的置信度应 >=90: %d", info.Confidence)
	}
	if !strings.Contains(info.Company, "某某科技有限公司") {
		t.Fatalf("公司提取异常: %q", info.Company)
	}
	if !strings.Contains(info.Address, "北京市海淀区") {
		t.Fatalf("地址提取异常: %q", info.Address)
	}
	if info.Phone != "010-88886666" {
		t.Fatalf("电话提取异常: %q", info.Phone)
	}
	if info.Email != "contact@example.com" {
		t.Fatalf("邮箱提取异常: %q", info.Email)
	}
	if info.WebsiteName != "某某科技 - 首页" {
		t.Fatalf("网站名异常: %q", info.WebsiteName)
	}
	if len(info.Pages) == 0 || !info.Pages[0].OK {
		t.Fatalf("页面抓取记录异常: %+v", info.Pages)
	}
}

// 只有 class=copyright 的底部容器，且备案号是全角字符。
func TestExtractFullWidthAndCopyright(t *testing.T) {
	page := `<html><body><div class="main">正文</div>
<div class="copyright">版权所有：某某网络科技有限公司 ｜ 沪ＩＣＰ备９８７６５４３２号</div>
</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	if info.ICP != "沪ICP备98765432号" {
		t.Fatalf("全角规范化异常: %q", info.ICP)
	}
}

// 页面最后 1500 字符里出现备案号（没有任何 footer 容器）。
func TestExtractFromPageTail(t *testing.T) {
	var body strings.Builder
	body.WriteString(`<html><body><div>`)
	body.WriteString(strings.Repeat("这里是正文内容。", 400))
	body.WriteString(`</div><p>粤ICP备2023123456号-3</p>`)
	body.WriteString(`</body></html>`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body.String()))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	if info.ICP != "粤ICP备2023123456号-3" {
		t.Fatalf("页面尾部提取异常: %q (note=%s)", info.ICP, info.Note)
	}
}

// 多个匹配时保留最完整的一条（带后缀）。
func TestDedupeKeepsMostComplete(t *testing.T) {
	page := `<html><body>
<div>京ICP备12345678号</div>
<footer>京ICP备12345678号-2 <a href="https://beian.miit.gov.cn">备案</a></footer>
<div>京ICP备99999999号-1</div>
</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	if info.ICP != "京ICP备12345678号-2" {
		t.Fatalf("应保留最完整的备案号: %q matches=%+v", info.ICP, info.Matches)
	}
}

// 许可证与公安备案的识别。
func TestExtractLicenseAndPolice(t *testing.T) {
	page := `<html><body><footer>
<p>沪ICP证15000001号</p>
<p>京公网安备 11010802030001号</p>
</footer></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	var license, police bool
	for _, m := range info.Matches {
		if m.Type == icpTypeLicense && m.Number == "沪ICP证15000001号" {
			license = true
		}
		if m.Type == icpTypePolice && strings.Contains(m.Number, "11010802030001号") {
			police = true
		}
	}
	if !license || !police {
		t.Fatalf("许可证/公安备案识别异常: %+v", info.Matches)
	}
	// 主展示优先 ICP 备案，没有备案时退而取许可证
	if info.ICP != "沪ICP证15000001号" {
		t.Fatalf("无备案号时应回退许可证: %q", info.ICP)
	}
}

// 兜底规则：只有数字+-N 时用附近省份补全。
func TestFallbackNumberWithProvince(t *testing.T) {
	page := `<html><body><footer>苏 ICP备 12345678-5</footer></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	if info.ICP != "苏ICP备12345678号-5" {
		t.Fatalf("兜底规则异常: %q matches=%+v", info.ICP, info.Matches)
	}
}

// HTTPS 不可用时降级到 HTTP。
func TestHTTPFallback(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><footer>浙ICP备2024012345号</footer></body></html>`))
	}))
	defer srv.Close()

	// 把 https 指向一个不可用端口：https://127.0.0.1:1/
	host := strings.TrimPrefix(srv.URL, "http://")
	info := Extract(host, Options{ValidateURL: allowAll})
	if info.ICP != "浙ICP备2024012345号" {
		t.Fatalf("HTTP 降级失败: %q pages=%+v", info.ICP, info.Pages)
	}
	if hits == 0 {
		t.Fatalf("没有请求到 HTTP 页面")
	}
}

// 深度模式：首页没有备案号时抓 about 页面。
func TestDeepFetch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><div>首页，没有备案号</div></body></html>`))
	})
	mux.HandleFunc("/about", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body>
<footer>某某信息技术有限公司 京ICP备87654321号-9 电话 400-800-1234</footer>
</body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	info := Extract(srv.URL, Options{Deep: true, ValidateURL: allowAll})
	if info.ICP != "京ICP备87654321号-9" {
		t.Fatalf("深度抓取未提取到备案号: %q pages=%+v", info.ICP, info.Pages)
	}
	if len(info.Pages) < 2 {
		t.Fatalf("深度模式应记录至少 2 个页面: %+v", info.Pages)
	}
	if info.Phone != "400-800-1234" {
		t.Fatalf("深度页电话提取异常: %q", info.Phone)
	}
}

// 抓取失败时给出明确说明，不 panic。
func TestExtractUnreachable(t *testing.T) {
	info := Extract("127.0.0.1:1", Options{ValidateURL: allowAll, Budget: 2 * time.Second})
	if info.ICP != "" {
		t.Fatalf("不可达站点不应有备案号: %q", info.ICP)
	}
	if info.Note == "" {
		t.Fatalf("不可达站点应给出原因")
	}
	if len(info.Pages) == 0 {
		t.Fatalf("应记录尝试过的页面")
	}
}

// 非 HTML 响应不解析。
func TestNonHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ipc":"京ICP备12345678号"}`)
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll, Budget: 2 * time.Second})
	if info.ICP != "" {
		t.Fatalf("JSON 响应不应被解析为备案号: %q", info.ICP)
	}
	if info.Note == "" {
		t.Fatalf("应给出失败说明")
	}
}

// 无备案号时仍能提取联系方式。
func TestContactWithoutICP(t *testing.T) {
	page := `<html><body><footer>某某商贸有限公司 联系人：李四 电话：13800138000 邮箱：info@example.org</footer></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL, Options{ValidateURL: allowAll})
	if info.ICP != "" {
		t.Fatalf("本页不应有备案号: %q", info.ICP)
	}
	if info.Contact != "李四" || info.Phone != "13800138000" || info.Email != "info@example.org" {
		t.Fatalf("联系方式提取异常: contact=%q phone=%q email=%q", info.Contact, info.Phone, info.Email)
	}
	if !strings.Contains(info.Company, "某某商贸有限公司") {
		t.Fatalf("公司提取异常: %q", info.Company)
	}
}

// 规范化单元测试。
func TestNormalizeICPNumber(t *testing.T) {
	cases := []struct{ in, want string }{
		{"京ICP备12345678号", "京ICP备12345678号"},
		{"京ICP备12345678号-1", "京ICP备12345678号-1"},
		{"京ＩＣＰ备１２３４５６７８号", "京ICP备12345678号"},
		{"京 ICP 备 12345678 号", "京ICP备12345678号"},
		{"ICP备12345678", "ICP备12345678号"},
		{"12345678-3", "ICP备12345678号-3"},
		{"沪ICP证15000001号", "沪ICP证15000001号"},
		{"京公网安备11010802030001号", "京公网安备11010802030001号"},
		{"京公网安备 11010802030001号", "京公网安备11010802030001号"},
	}
	for _, c := range cases {
		if got := normalizeICPNumber(c.in); got != c.want {
			t.Fatalf("normalizeICPNumber(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeText(t *testing.T) {
	in := "京\u200bＩＣＰ备１２３４５６７８号\u3000 \u00a0"
	want := "京ICP备12345678号"
	if got := normalizeText(in); got != want {
		t.Fatalf("normalizeText=%q want %q", got, want)
	}
}
