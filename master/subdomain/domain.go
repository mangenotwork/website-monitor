// Package subdomain 实现在线工具「子域名探索」的发现、验证与结果整理。
//
// 设计原则：
//   - 数据源可插拔：单个源失败只影响自己，不阻塞整个任务；
//   - 免费源优先：默认不依赖任何 API key；
//   - 先发现再验证：DNS（A/AAAA/CNAME）与 HTTP/TLS 证据决定结果的可用性；
//   - 泛解析必须降噪：随机 label 探测不到通配符时，结果表会被假阳性淹没。
package subdomain

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// maxHostLen DNS 域名总长度上限。
const maxHostLen = 253

// NormalizeRoot 把用户输入（域名/URL/带 www 的地址）规范化为可注册根域（eTLD+1）。
//
//	https://www.example.com.cn/path -> example.com.cn
//	foo.github.io                   -> foo.github.io（github.io 在公共后缀表里）
func NormalizeRoot(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("请输入域名")
	}
	if strings.Contains(s, "*") {
		return "", fmt.Errorf("请输入具体域名，不要使用通配符")
	}

	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("域名格式不正确")
	}

	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", fmt.Errorf("域名为空")
	}
	if net.ParseIP(host) != nil {
		return "", fmt.Errorf("请输入域名而不是 IP")
	}

	// 中文/IDN 统一转 punycode，后续 DNS 查询与结果去重才一致。
	ascii, err := idna.ToASCII(host)
	if err != nil || ascii == "" {
		return "", fmt.Errorf("域名格式不正确")
	}
	host = strings.ToLower(ascii)

	if len(host) > maxHostLen {
		return "", fmt.Errorf("域名过长")
	}

	root, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return "", fmt.Errorf("无法识别可注册域名，请检查输入")
	}
	return root, nil
}

// NormalizeHost 把候选 host 规范化，并校验它确实属于 root。
// 返回空串表示不是 root 下的合法子域名（根域本身也返回空串）。
func NormalizeHost(host, root string) string {
	host = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	host = strings.TrimPrefix(host, "*.")
	if host == "" || root == "" {
		return ""
	}

	ascii, err := idna.ToASCII(host)
	if err != nil || ascii == "" {
		return ""
	}
	host = strings.ToLower(ascii)

	if host == root || !strings.HasSuffix(host, "."+root) {
		return ""
	}
	if len(host) > maxHostLen {
		return ""
	}

	labels := strings.Split(host, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return ""
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				continue
			}
			return ""
		}
	}
	return host
}

var (
	// URL 形式：https://host、//host、http://host:8080
	reURLHost = regexp.MustCompile(`(?i)(?:https?:)?//([a-z0-9._-]+)(?::[0-9]+)?`)
	// 文本中裸域名：任意匹配 root 后缀的 host
	reBareHost = func(root string) *regexp.Regexp {
		return regexp.MustCompile(`(?i)([a-z0-9][a-z0-9._-]*\.` + regexp.QuoteMeta(root) + `)`)
	}
)

// ExtractHosts 从任意文本（HTML/JS/响应头/纯文本）中提取属于 root 的 host。
func ExtractHosts(text, root string) []string {
	text = strings.TrimSpace(text)
	if text == "" || root == "" {
		return nil
	}

	out := make([]string, 0)
	seen := make(map[string]struct{})

	add := func(raw string) {
		h := NormalizeHost(raw, root)
		if h == "" {
			return
		}
		if _, ok := seen[h]; ok {
			return
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}

	for _, m := range reURLHost.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			add(m[1])
		}
	}
	for _, m := range reBareHost(root).FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			add(m[1])
		}
	}
	return out
}

// SplitLabels 解析用户额外输入的字典：支持逗号、空白、换行分隔。
// 只保留合法的单标签/多标签片段，拒绝协议、通配符与空标签。
func SplitLabels(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r", "\n")
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\n':
			return true
		}
		return false
	})

	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		f = strings.ToLower(strings.TrimSpace(f))
		f = strings.Trim(f, ".")
		if f == "" || strings.ContainsAny(f, "*/:#?&") {
			continue
		}
		if strings.HasPrefix(f, "http") || strings.HasPrefix(f, "www.") {
			// 允许用户直接把完整 host 粘进来：只取 www. 前面的部分
			f = strings.TrimPrefix(f, "http://")
			f = strings.TrimPrefix(f, "https://")
		}
		if strings.Contains(f, "://") || strings.Contains(f, "/") {
			continue
		}
		labels := strings.Split(f, ".")
		ok := true
		for _, label := range labels {
			if label == "" || len(label) > 63 {
				ok = false
				break
			}
			for _, r := range label {
				if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
					continue
				}
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if _, dup := seen[f]; dup {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}
