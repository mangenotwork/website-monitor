package iploc

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// ResolveTarget 把用户输入整理成可探测的目标，并返回解析出的 IP。
//
// 支持：纯 IP、域名、带协议/端口/路径的完整地址（如 https://www.ecosmos.vip、a.com:8080/x）。
// 返回的 target 是归一化后的输入（IP 或域名），ip 是实际可用于 ICMP/TCP 探测的地址。
// 域名解析沿用 resolveHost 的策略（系统 DNS → 公共 DNS 回退）。
func ResolveTarget(raw string) (target, ip string, err error) {
	target = NormalizeTarget(raw)
	if target == "" {
		return "", "", errors.New("目标为空")
	}
	if p := net.ParseIP(target); p != nil {
		return p.String(), p.String(), nil
	}
	resolved := resolveHost(target)
	if resolved == "" {
		return target, "", fmt.Errorf("无法解析域名（系统 DNS 与公共 DNS 均失败）: %s", target)
	}
	return target, resolved, nil
}

// IsIPv6 判断地址是否为 IPv6（ICMP 探测只支持 IPv4）。
func IsIPv6(addr string) bool {
	p := net.ParseIP(strings.TrimSpace(addr))
	return p != nil && p.To4() == nil
}
