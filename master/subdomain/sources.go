package subdomain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"website-monitor/master/constname"
	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

// SourceDef 数据源定义。
type SourceDef struct {
	Key          string
	Label        string
	Kind         string // passive / active / crawl / record
	Free         bool
	Default      bool
	Experimental bool
	Note         string
	Run          func(ctx context.Context, r *Runner) ([]string, error)
}

// sourceRegistry 是工具页可选的全部数据源。默认只开免费、稳定的源；
// 付费/需要 key/不稳定的源即使以后加入，也应该默认关闭。
var sourceRegistry = []SourceDef{
	{Key: "certspotter", Label: "证书透明度 · CertSpotter", Kind: "passive", Free: true, Default: true,
		Note: "查询 CT 证书中的 DNS SAN，免费额度有限，失败不影响其他源", Run: runCertSpotter},
	{Key: "crt", Label: "证书透明度 · crt.sh", Kind: "passive", Free: true, Default: false,
		Note: "备用 CT 查询，接口经常 502/404/超时；需要时手动开启", Run: runCrtSh},
	{Key: "hackertarget", Label: "HackerTarget 主机搜索", Kind: "passive", Free: true, Default: true,
		Note: "免费接口，额度较小；返回结果通常较保守", Run: runHackerTarget},
	{Key: "wayback", Label: "Wayback 历史归档", Kind: "passive", Free: true, Default: true,
		Note: "从历史页面 URL 中提取 host，可能较慢", Run: runWayback},
	{Key: "commoncrawl", Label: "Common Crawl（实验）", Kind: "passive", Free: true, Default: false,
		Experimental: true, Note: "公共爬虫索引按域名查询偶发 504，默认关闭", Run: runCommonCrawl},
	{Key: "dict", Label: "字典枚举", Kind: "active", Free: true, Default: true,
		Note: "内置常用标签 + 环境/职责组合；主动 DNS 查询", Run: nil},
	{Key: "crawl", Label: "网页爬虫", Kind: "crawl", Free: true, Default: true,
		Note: "抓首页/robots/sitemap/JS/响应头/well-known，只访问目标域", Run: nil},
	{Key: "records", Label: "邮件 / SRV 记录", Kind: "record", Free: true, Default: true,
		Note: "从 MX/SPF/DMARC/MTA-STS/SRV 记录提取主机，成本低、命中高", Run: nil},
	{Key: "site-data", Label: "平台已采数据", Kind: "internal", Free: true, Default: true,
		Note: "目标已在平台监测时，用其采集 URL/外链/JS 作为种子（仅自有站点有效）", Run: nil},
}

// SourceInfos 返回给前端的源元信息。
func SourceInfos() []*entity.SubdomainSourceInfo {
	out := make([]*entity.SubdomainSourceInfo, 0, len(sourceRegistry))
	for _, def := range sourceRegistry {
		out = append(out, &entity.SubdomainSourceInfo{
			Key:          def.Key,
			Label:        def.Label,
			Kind:         def.Kind,
			Free:         def.Free,
			Default:      def.Default,
			Experimental: def.Experimental,
			Note:         def.Note,
		})
	}
	return out
}

// SourceKeys 返回全部合法源 key（参数校验用）。
func SourceKeys() map[string]bool {
	out := make(map[string]bool, len(sourceRegistry))
	for _, def := range sourceRegistry {
		out[def.Key] = true
	}
	return out
}

func sourceDef(key string) (SourceDef, bool) {
	for _, def := range sourceRegistry {
		if def.Key == key {
			return def, true
		}
	}
	return SourceDef{}, false
}

func defaultSources() []string {
	out := make([]string, 0, len(sourceRegistry))
	for _, def := range sourceRegistry {
		if def.Default {
			out = append(out, def.Key)
		}
	}
	return out
}

// DefaultSourceKeys 返回默认开启的源，供前端预设。
func DefaultSourceKeys() []string { return defaultSources() }

// NeedsAuthorize 判断选中的源里是否包含会主动请求目标的能力。
func NeedsAuthorize(sources []string) bool {
	for _, key := range sources {
		if key == "dict" || key == "crawl" {
			return true
		}
	}
	return false
}

// fetchSource 请求公开数据源，返回响应体；非 2xx 统一视为源失败。
func (r *Runner) fetchSource(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("请求构造失败: %w", err)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor/"+constname.MasterVersion+" (+subdomain-tool)")
	req.Header.Set("Accept", "*/*")

	resp, err := r.sourceClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return string(body), nil
}

// runCertSpotter 查询 certspotter 的 CT 颁发记录。
func runCertSpotter(ctx context.Context, r *Runner) ([]string, error) {
	u := "https://api.certspotter.com/v1/issuances?domain=" + url.QueryEscape(r.root) +
		"&include_subdomains=true&expand=dns_names"
	body, err := r.fetchSource(ctx, u)
	if err != nil {
		return nil, err
	}

	var rows []struct {
		DNSNames []string `json:"dns_names"`
	}
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		return nil, fmt.Errorf("解析 CertSpotter 响应失败: %w", err)
	}

	hosts := make([]string, 0, len(rows))
	for _, row := range rows {
		hosts = append(hosts, ExtractHosts(strings.Join(row.DNSNames, "\n"), r.root)...)
	}
	return hosts, nil
}

// runCrtSh 查询 crt.sh 的 CT 记录。该接口经常 502，失败时只影响本数据源。
func runCrtSh(ctx context.Context, r *Runner) ([]string, error) {
	u := "https://crt.sh/?q=" + url.QueryEscape("%."+r.root) + "&output=json"
	body, err := r.fetchSource(ctx, u)
	if err != nil {
		return nil, err
	}
	body = strings.TrimSpace(body)
	if !strings.HasPrefix(body, "[") {
		return nil, fmt.Errorf("crt.sh 返回非 JSON（接口可能繁忙）")
	}

	var rows []struct {
		NameValue  string `json:"name_value"`
		CommonName string `json:"common_name"`
	}
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		return nil, fmt.Errorf("解析 crt.sh 响应失败: %w", err)
	}

	hosts := make([]string, 0, len(rows))
	for _, row := range rows {
		hosts = append(hosts, ExtractHosts(row.NameValue+"\n"+row.CommonName, r.root)...)
	}
	return hosts, nil
}

// runHackerTarget 查询 HackerTarget 的 hostsearch。
func runHackerTarget(ctx context.Context, r *Runner) ([]string, error) {
	u := "https://api.hackertarget.com/hostsearch/?q=" + url.QueryEscape(r.root)
	body, err := r.fetchSource(ctx, u)
	if err != nil {
		return nil, err
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, nil
	}
	lower := strings.ToLower(body)
	if strings.Contains(lower, "api count exceeded") ||
		(strings.HasPrefix(lower, "error") && !strings.Contains(body, ",")) {
		return nil, fmt.Errorf("HackerTarget 额度或接口错误: %s", truncateText(body, 120))
	}

	hosts := make([]string, 0)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		first := strings.TrimSpace(strings.SplitN(line, ",", 2)[0])
		if h := NormalizeHost(first, r.root); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts, nil
}

// runWayback 查询 Wayback CDX 的历史 URL。
func runWayback(ctx context.Context, r *Runner) ([]string, error) {
	u := "https://web.archive.org/cdx/search/cdx?url=" + url.QueryEscape(r.root) +
		"&matchType=domain&fl=original&collapse=urlkey&limit=10000&output=txt"
	body, err := r.fetchSource(ctx, u)
	if err != nil {
		return nil, err
	}
	hosts := ExtractHosts(body, r.root)

	// Wayback 有时会返回「too many requests」纯文本；没有 host 时按失败处理更利于页面提示。
	if len(hosts) == 0 && strings.Contains(strings.ToLower(body), "too many") {
		return nil, fmt.Errorf("Wayback 限流")
	}
	return hosts, nil
}

// runCommonCrawl 查询 Common Crawl 最新索引。该接口对域名查询较慢，默认关闭。
func runCommonCrawl(ctx context.Context, r *Runner) ([]string, error) {
	info, err := r.fetchSource(ctx, "https://index.commoncrawl.org/collinfo.json")
	if err != nil {
		return nil, err
	}
	var collections []struct {
		ID     string `json:"id"`
		CDXAPI string `json:"cdx-api"`
	}
	if err := json.Unmarshal([]byte(info), &collections); err != nil {
		return nil, fmt.Errorf("解析 Common Crawl 索引列表失败: %w", err)
	}
	if len(collections) == 0 || collections[0].CDXAPI == "" {
		return nil, fmt.Errorf("Common Crawl 没有可用索引")
	}

	u := collections[0].CDXAPI + "?url=" + url.QueryEscape("*."+r.root) +
		"&output=json&limit=5000"
	body, err := r.fetchSource(ctx, u)
	if err != nil {
		return nil, err
	}

	hosts := make([]string, 0)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		hosts = append(hosts, ExtractHosts(row.URL, r.root)...)
	}
	return hosts, nil
}

// dnsQuery 是 dnsx 客户端 + 指定服务器的薄适配层。
type dnsQuery struct {
	client *dnsx.Client
	server string
}

func (d *dnsQuery) Query(ctx context.Context, name string, qtype uint16) ([]dnsx.Answer, error) {
	res, err := d.client.Query(ctx, d.server, name, qtype)
	if err != nil {
		return nil, err
	}
	return res.Answers, nil
}

// multiDNS 按顺序尝试多台解析器：第一台超时/SERVFAIL 时换下一台，
// NXDOMAIN 视为确定结果，不再重试（否则每个不存在的候选都要多打一轮）。
type multiDNS struct {
	client  *dnsx.Client
	servers []string
}

func (m *multiDNS) Query(ctx context.Context, name string, qtype uint16) ([]dnsx.Answer, error) {
	var lastErr error
	for _, server := range m.servers {
		res, err := m.client.Query(ctx, server, name, qtype)
		if err == nil {
			return res.Answers, nil
		}
		lastErr = err
		if res == nil {
			continue
		}
		if res.Status == dnsx.StatusTimeout || strings.Contains(res.Message, "SERVFAIL") {
			continue
		}
		return nil, err
	}
	return nil, lastErr
}

func truncateText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// runSiteData 用平台已监测站点的 URL/外链/JS 作为种子。
// 未注入 provider（单测）或目标不在监测列表时返回空，不影响其他源。
func (r *Runner) runSiteData(ctx context.Context) ([]string, error) {
	if r.siteData == nil {
		return nil, nil
	}
	raw, err := r.siteData(r.root)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	return ExtractHosts(strings.Join(raw, "\n"), r.root), nil
}
