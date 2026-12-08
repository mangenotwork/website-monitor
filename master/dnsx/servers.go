package dnsx

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/utils"
)

// maxServers 单次查询最多使用多少个服务器，避免配置写太多导致请求风暴。
const maxServers = 30

// Server 一个可查询的 DNS 服务器。
type Server struct {
	IP       string `json:"ip"`
	Provider string `json:"provider"`
}

// DefaultServers 默认服务器列表。
//
// 2026-12 实测（从本机对 www.baidu.com / www.qq.com 发查询）：
//   - 可用且稳定：阿里 223.5.5.5/223.6.6.6、腾讯 119.29.29.29、114DNS、百度 180.76.76.76、
//     字节 180.184.1.1/180.184.2.2、CNNIC 1.2.4.8/210.2.4.8、Cloudflare 1.1.1.1、
//     Google 8.8.8.8/8.8.4.4、Quad9 9.9.9.9、OpenDNS、DNS.SB；
//   - 已移除：140.207.198.6、202.101.224.69、221.7.1.21（连接超时），
//     202.106.46.151（可用但经常 10s+，不适合放在工具页）。
//
// 运营商/地区 DNS 变化很快，不建议写死在代码里；部署时用 app.yaml 的 dnsServers 覆盖。
var DefaultServers = []Server{
	{IP: "223.5.5.5", Provider: "阿里云公共DNS"},
	{IP: "223.6.6.6", Provider: "阿里云公共DNS"},
	{IP: "119.29.29.29", Provider: "腾讯DNSPod"},
	{IP: "182.254.116.116", Provider: "腾讯DNSPod"},
	{IP: "114.114.114.114", Provider: "114DNS"},
	{IP: "114.114.115.115", Provider: "114DNS"},
	{IP: "180.76.76.76", Provider: "百度公共DNS"},
	{IP: "180.184.1.1", Provider: "字节跳动DNS"},
	{IP: "180.184.2.2", Provider: "字节跳动DNS"},
	{IP: "1.2.4.8", Provider: "CNNIC DNS"},
	{IP: "210.2.4.8", Provider: "CNNIC DNS"},
	{IP: "1.1.1.1", Provider: "Cloudflare DNS"},
	{IP: "8.8.8.8", Provider: "Google DNS"},
	{IP: "8.8.4.4", Provider: "Google DNS"},
	{IP: "9.9.9.9", Provider: "Quad9 DNS"},
	{IP: "208.67.222.222", Provider: "OpenDNS"},
	{IP: "185.222.222.222", Provider: "DNS.SB"},
}

// LoadServers 返回本次查询要用的服务器：配置优先，否则用默认列表。
//
// app.yaml 支持两种写法（每项一个字符串）：
//
//	dnsServers:
//	  - "223.5.5.5|阿里云公共DNS"
//	  - "119.29.29.29"          # 只写 IP，展示为「自定义」
//
// 传入空列表或配置缺失时回落到 DefaultServers；非法项会被跳过，
// 这样改配置写错一个 IP 不会把整个工具弄挂。
func LoadServers() ([]Server, []string) {
	servers := make([]Server, 0, len(DefaultServers))
	servers = append(servers, DefaultServers...)

	raw, ok := conf.YamlGet("dnsServers")
	if !ok {
		return servers, nil
	}
	items := utils.AnyToStrings(raw)
	if len(items) == 0 {
		return servers, nil
	}

	parsed := make([]Server, 0, len(items))
	warnings := make([]string, 0)
	seen := map[string]bool{}
	for _, item := range items {
		s, err := parseServer(item)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("忽略 dnsServers 配置项 %q: %v", item, err))
			continue
		}
		if seen[s.IP] {
			continue
		}
		seen[s.IP] = true
		parsed = append(parsed, s)
		if len(parsed) >= maxServers {
			warnings = append(warnings, fmt.Sprintf("dnsServers 超过 %d 项，其余已忽略", maxServers))
			break
		}
	}
	if len(parsed) == 0 {
		// 配置全错时用默认列表兜底，避免工具直接不可用
		warnings = append(warnings, "dnsServers 配置没有有效项，已回退默认列表")
		return servers, warnings
	}
	return parsed, warnings
}

// parseServer 解析 "ip|provider" 或 "ip"。
func parseServer(item string) (Server, error) {
	item = strings.TrimSpace(item)
	if item == "" {
		return Server{}, fmt.Errorf("空配置")
	}
	parts := strings.SplitN(item, "|", 2)
	ip := strings.TrimSpace(parts[0])
	provider := "自定义DNS"
	if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		provider = strings.TrimSpace(parts[1])
	}

	// 允许写 host:port（测试或自建 DNS 用），展示时只保留 IP
	host := ip
	if h, _, err := net.SplitHostPort(ip); err == nil {
		host = h
	}
	if net.ParseIP(host) == nil {
		return Server{}, fmt.Errorf("不是合法 IP")
	}
	return Server{IP: ip, Provider: provider}, nil
}

// ServerSet 返回按 IP 去重后的服务器，供健康检查等场景复用。
func ServerSet(servers []Server) []Server {
	seen := map[string]bool{}
	out := make([]Server, 0, len(servers))
	for _, s := range servers {
		if s.IP == "" || seen[s.IP] {
			continue
		}
		seen[s.IP] = true
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}
