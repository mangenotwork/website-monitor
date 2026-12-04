package dao

import (
	"fmt"
	"strings"
	"sync"

	"github.com/mangenotwork/common/log"
	gt "github.com/mangenotwork/gathertool"
)

// IPInfo IP 与属地信息。
type IPInfo struct {
	IP      string
	Address string
}

// SetIP 缓存 IP 属地。
func SetIP(ipInfo *IPInfo) error {
	return DB.Set(IPTable, ipInfo.IP, ipInfo.Address)
}

// GetIP 查询 IP 属地，未缓存时走在线接口。
func GetIP(ip string) string {
	ipList := strings.Split(ip, ":")
	if len(ipList) > 0 {
		ip = ipList[0]
	}

	address := ""
	err := DB.Get(IPTable, ip, &address)
	if err != nil || address == "" {
		req := ReqIP(ip)
		address = req.Address
	}

	return address
}

const GetMyIPInfoUrl = "https://www.ip.cn/api/index?ip=&type=0"
const GetIPInfoUrl = "https://www.ip.cn/api/index?ip=%s&type=1"

var MyIP *IPInfo
var MyIPOnce sync.Once

// GetMyIP 返回本机公网 IP（进程内只查询一次）。
func GetMyIP() *IPInfo {
	MyIPOnce.Do(func() {
		MyIP = GetNativeIP()
	})
	return MyIP
}

// GetNativeIP 查询本机公网 IP 与属地。
func GetNativeIP() *IPInfo {
	ctx, _ := gt.Get(GetMyIPInfoUrl)
	ip, _ := gt.JsonFind2Str(ctx.Json, "/ip")
	address, _ := gt.JsonFind2Str(ctx.Json, "/address")
	ipInfo := &IPInfo{
		IP:      ip,
		Address: address,
	}

	_ = SetIP(ipInfo)
	return ipInfo
}

// ReqIP 在线查询指定 IP 的属地。
func ReqIP(ipStr string) *IPInfo {
	ctx, _ := gt.Get(fmt.Sprintf(GetIPInfoUrl, ipStr))
	ip, _ := gt.JsonFind2Str(ctx.Json, "/ip")
	log.Info("ip = ", ip)

	address, _ := gt.JsonFind2Str(ctx.Json, "/address")
	log.Info("address = ", address)
	ipInfo := &IPInfo{
		IP:      ip,
		Address: address,
	}

	_ = SetIP(ipInfo)
	return ipInfo
}
