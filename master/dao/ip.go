package dao

import (
	"strings"
	"sync"

	"website-monitor/master/iploc"

	"github.com/mangenotwork/common/log"
)

// IPInfo IP 与属地信息（兼容旧接口的轻量结构）。
type IPInfo struct {
	IP      string
	Address string
}

// SetIP 缓存 IP 属地文本（兼容旧调用；结构化结果见 writeIPLocCache）。
func SetIP(ipInfo *IPInfo) error {
	if ipInfo == nil || strings.TrimSpace(ipInfo.IP) == "" {
		return nil
	}
	return DB.Set(IPTable, ipInfo.IP, ipInfo.Address)
}

var (
	myIPMu   sync.Mutex
	myIPInfo *IPInfo
)

// GetMyIP 返回 master 本机公网 IP 与属地（进程内只查询一次，失败允许重试）。
func GetMyIP() *IPInfo {
	myIPMu.Lock()
	defer myIPMu.Unlock()
	if myIPInfo != nil && myIPInfo.IP != "" {
		return myIPInfo
	}
	myIPInfo = GetNativeIP()
	return myIPInfo
}

// GetNativeIP 发现本机公网 IP，并用本地 iploc 解析属地。
// 只依赖第三方返回 IP；属地一律本地解析，避免第三方地址字段失效或格式不一致。
func GetNativeIP() *IPInfo {
	ip := discoverPublicIP()
	info := &IPInfo{IP: ip}
	if ip == "" {
		log.Warn("未能获取本机公网 IP（可检查出网/代理设置）")
		return info
	}
	info.Address = GetIP(ip)
	_ = SetIP(info)
	return info
}

// ReqIP 查询指定 IP 的属地（保留旧函数名，内部走统一的 iploc）。
func ReqIP(ipStr string) *IPInfo {
	res := ResolveIP(ipStr)
	if res == nil {
		return &IPInfo{IP: ipStr}
	}
	return &IPInfo{IP: res.IP, Address: res.Text()}
}

// MyIPAddress 返回本机公网 IP 的属地文本，供探针/页面展示。
func MyIPAddress() string {
	if r := GetMyIP(); r != nil {
		return r.Address
	}
	return ""
}

var _ = iploc.ProviderOffline
