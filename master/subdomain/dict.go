package subdomain

import (
	_ "embed"
	"strings"
)

//go:embed data/small.txt
var smallWordlist string

// 环境词与职责词用于生成 medium 字典；组合数量受 size 限制。
var (
	envWords = []string{
		"dev", "test", "testing", "stage", "staging", "uat", "pre", "preprod", "prod",
		"beta", "alpha", "demo", "sandbox", "qa", "local", "old", "new", "tmp", "backup", "bak",
	}
	serviceWords = []string{
		"api", "web", "app", "admin", "portal", "mail", "cdn", "static", "img", "file",
		"db", "cache", "search", "monitor", "status", "git", "ci", "registry", "vpn",
		"sso", "auth", "pay", "order", "report", "data", "log", "docs", "help", "test",
		"gateway", "proxy", "node", "server", "host", "ws", "open", "internal",
	}
	regionWords = []string{"cn", "us", "hk", "sg", "jp", "eu", "ap"}
)

// baseLabels 返回 small 字典（内嵌列表）。
func baseLabels() []string {
	lines := strings.Split(smallWordlist, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.ToLower(strings.TrimSpace(line))
		if line == "" || strings.HasPrefix(line, "#") || strings.Contains(line, ".") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// DictLabels 根据字典档位返回候选标签。
//   - small：内嵌常用标签；
//   - medium：常用标签 + 环境/职责/地区的组合，上限 4000；
//   - 自定义标签永远排在前面，保证用户输入必被包含。
func DictLabels(size string, extra []string) []string {
	seen := make(map[string]struct{}, 4096)
	out := make([]string, 0, 4096)
	add := func(label string) bool {
		label = strings.ToLower(strings.TrimSpace(strings.Trim(label, ".")))
		if label == "" || len(label) > 63 || strings.Contains(label, "..") {
			return false
		}
		if _, ok := seen[label]; ok {
			return false
		}
		seen[label] = struct{}{}
		out = append(out, label)
		return true
	}

	for _, label := range extra {
		add(label)
	}

	base := baseLabels()
	for _, label := range base {
		add(label)
	}

	// small 档到这里就够了；medium 继续加组合。
	if size == "small" || size == "" {
		return out
	}

	for _, env := range envWords {
		for _, svc := range serviceWords {
			add(env + "-" + svc)
			add(svc + "-" + env)
			add(env + "." + svc) // 多级子域，例如 dev.api.example.com
			if len(out) >= 4000 {
				return out
			}
		}
	}

	for _, svc := range serviceWords {
		for _, region := range regionWords {
			add(svc + "-" + region)
			add(region + "-" + svc)
			if len(out) >= 4000 {
				return out
			}
		}
		add(svc + "1")
		add(svc + "2")
		add(svc + "-old")
		add(svc + "-new")
		add(svc + "-backup")
		if len(out) >= 4000 {
			return out
		}
	}

	return out
}

// PermuteLabels 基于已有标签生成排列组合，补充字典的盲区。
// 只做有限、可预测的组合，避免把候选数指数放大。
func PermuteLabels(labels []string, max int) []string {
	if max <= 0 {
		max = 800
	}
	envs := []string{"dev", "test", "staging", "prod", "pre", "beta", "old", "new", "backup"}
	suffixes := []string{"1", "2", "-old", "-new", "-backup", "-test"}

	seen := make(map[string]struct{}, max)
	out := make([]string, 0, max)
	add := func(v string) bool {
		if len(out) >= max {
			return false
		}
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || len(v) > 63 || strings.Contains(v, "..") {
			return false
		}
		if _, ok := seen[v]; ok {
			return false
		}
		seen[v] = struct{}{}
		out = append(out, v)
		return true
	}

	for _, label := range labels {
		label = strings.TrimSpace(label)
		if label == "" {
			continue
		}
		for _, env := range envs {
			add(env + "-" + label)
			if len(out) >= max {
				return out
			}
			add(label + "-" + env)
			if len(out) >= max {
				return out
			}
		}
		for _, suffix := range suffixes {
			add(label + suffix)
			if len(out) >= max {
				return out
			}
		}
		// api-dev -> dev-api；多段只交换前两段。
		if strings.Contains(label, "-") && !strings.Contains(label, ".") {
			parts := strings.SplitN(label, "-", 2)
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				add(parts[1] + "-" + parts[0])
			}
		}
		if len(out) >= max {
			return out
		}
	}
	return out
}
