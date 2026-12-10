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

// 真实站点完整回归（https://www.ecosmos.vip/cn 的页脚结构）：
// 客户 logo 墙 + 多个“XX运营中心”地址 + 版权所有 + 蜀ICP备…号-1 + 客服邮箱。
// 关键点：公司名不能取到 logo 墙里的公司或“深圳运营中心”，地址要抽到不带“省”的写法。
func TestExtractEcosmosLikeFooter(t *testing.T) {
	page := `<html><head><title>Ecosmos丨电子产业营销数字化平台</title></head><body>
<section><footer class="footer" data-v-9cc586ca>
  <div class="logos" data-v-9cc586ca>
    <span>深圳市绿联科技股份有限公司</span><span>鹏鼎控股（深圳）股份有限公司</span>
    <span>京东方华灿光电股份有限公司</span><span>台湾积体电路制造股份有限公司</span>
  </div>
  <div class="contact" data-v-9cc586ca>业务咨询 客服支持： kefu@nestclouds.cn 扫码添加客服</div>
  <div class="addr" data-v-9cc586ca>公司地址
    深圳运营中心： 深圳市南山区科技生态园1区2栋A座805
    成都运营中心： 成都市高新区新程大道999号AI创新中心D区1栋15楼
    西安运营中心： 西安市雁塔区高新二路荣民玖号1603
  </div>
  <div class="r" data-v-9cc586ca>
    <span class="cr-link" data-v-9cc586ca>版权所有：成都巢云互动科技有限公司</span>
    <span class="cr-link" data-v-9cc586ca><a href="https://beian.miit.gov.cn/" target="_blank" data-v-9cc586ca>蜀ICP备2023038354号-1</a></span>
    <span class="cr-link" data-v-9cc586ca>© 2024 ECOSMOS, Inc</span>
  </div>
</footer></section></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL+"/cn", Options{ValidateURL: allowAll})
	if info.ICP != "蜀ICP备2023038354号-1" {
		t.Fatalf("备案号提取异常: %q", info.ICP)
	}
	if info.Company != "成都巢云互动科技有限公司" {
		t.Fatalf("公司名应取版权声明处的主体，实际: %q", info.Company)
	}
	if info.Email != "kefu@nestclouds.cn" {
		t.Fatalf("邮箱提取异常: %q", info.Email)
	}
	for _, want := range []string{"深圳市南山区", "成都市高新区", "西安市雁塔区"} {
		if !strings.Contains(info.Address, want) {
			t.Fatalf("地址缺少 %q: %q", want, info.Address)
		}
	}
	if strings.Count(info.Address, "；") < 1 {
		t.Fatalf("多个分支地址应以“；”分隔: %q", info.Address)
	}
	if info.WebsiteName == "" {
		t.Fatalf("网站名称为空")
	}
}

// 真实站点回归：页脚结构为 footer > div.r > span.cr-link > a，且省份简称为“蜀”（不在最初的 33 个字符集里）。
// 这是 https://www.ecosmos.vip/cn 的实际布局，之前因省份字符集不含“蜀”整条漏掉。
func TestExtractSichuanAliasFooter(t *testing.T) {
	page := `<html><body><main><section><footer class="footer" data-v-9cc586ca>
<div class="l" data-v-9cc586ca><a href="/cn/about">关于我们</a></div>
<div class="r" data-v-9cc586ca>
  <span class="cr-link" data-v-9cc586ca>版权所有：成都巢云互动科技有限公司</span>
  <span class="cr-link" data-v-9cc586ca><a href="https://beian.miit.gov.cn/" target="_blank" data-v-9cc586ca>蜀ICP备2023038354号-1</a></span>
  <span class="cr-link" data-v-9cc586ca>© 2024 ECOSMOS, Inc</span>
</div></footer></section></main></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	info := Extract(srv.URL+"/cn", Options{ValidateURL: allowAll})
	if info.ICP != "蜀ICP备2023038354号-1" {
		t.Fatalf("“蜀”前缀备案号未提取: %q matches=%+v pages=%+v", info.ICP, info.Matches, info.Pages)
	}
	if !strings.Contains(info.Company, "成都巢云互动科技有限公司") {
		t.Fatalf("公司提取异常: %q", info.Company)
	}
	// 抓取台账应回填命中号码，页面列表才能显示「命中」
	if len(info.Pages) == 0 || info.Pages[0].ICP != "蜀ICP备2023038354号-1" {
		t.Fatalf("抓取台账未回填备案号: %+v", info.Pages)
	}
	// 带路径的输入不应被截成根路径
	if info.Pages[0].URL != srv.URL+"/cn" {
		t.Fatalf("带路径的地址被截断: %s", info.Pages[0].URL)
	}
}

// 未收录的省份写法不应导致整条漏掉（前缀可选）。
func TestUnknownProvincePrefixStillMatches(t *testing.T) {
	for _, raw := range []string{"蜀ICP备2023038354号-1", "黔ICP备12345678号", "滇ICP备12345678号-2", "ICP备12345678号"} {
		got := findICP(raw)
		if len(got) == 0 {
			t.Fatalf("%q 未命中", raw)
		}
		if got[0].Number != raw && !strings.Contains(got[0].Number, "ICP备") {
			t.Fatalf("%q 规范化异常: %q", raw, got[0].Number)
		}
	}
}

// homeURLs 保留路径与协议。
func TestHomeURLs(t *testing.T) {
	cases := []struct {
		in    string
		wants []string
	}{
		{"https://www.example.com/cn", []string{"https://www.example.com/cn", "http://www.example.com/cn"}},
		{"http://example.com/a/b", []string{"http://example.com/a/b", "https://example.com/a/b"}},
		{"example.com", []string{"https://example.com/", "http://example.com/"}},
		{"https://example.com", []string{"https://example.com/", "http://example.com/"}},
	}
	for _, c := range cases {
		got := homeURLs(c.in)
		if len(got) != len(c.wants) {
			t.Fatalf("homeURLs(%q)=%v want %v", c.in, got, c.wants)
		}
		for i := range got {
			if got[i] != c.wants[i] {
				t.Fatalf("homeURLs(%q)=%v want %v", c.in, got, c.wants)
			}
		}
	}
}

// 全角+零宽字符混排的备案号。
func TestNormalizeWithZeroWidth(t *testing.T) {
	text := "蜀\u200bICP备2023038354号-1"
	if got := normalizeText(text); got != "蜀ICP备2023038354号-1" {
		t.Fatalf("零宽字符未清理: %q", got)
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
