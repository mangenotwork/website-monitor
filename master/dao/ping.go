package dao

import (
	"fmt"
	"time"

	"website-monitor/master/iploc"

	"github.com/mangenotwork/common/utils"
	gt "github.com/mangenotwork/gathertool"
)

// PingRse 单次 Ping 结果。
type PingRse struct {
	Item int    `json:"item"`
	Date string `json:"date"`
	Ms   string `json:"ms"`
	Err  string `json:"err"`
}

// PingOut Ping 探测的完整结果：目标（可能是域名/URL）+ 实际探测 IP + 4 次结果。
type PingOut struct {
	Target string     `json:"target"` // 归一化后的目标（IP 或域名）
	IP     string     `json:"ip"`     // 实际用于 ICMP 探测的 IP
	List   []*PingRse `json:"list"`   // 4 次探测结果
	Error  string     `json:"error"`  // 目标解析失败 / 不支持的原因
}

// Ping 对目标执行 4 次 ICMP 探测并返回统计结果。
//
// 入参可能是 https://a.com/x、a.com:8080 这类地址：ICMP 只能打 IP，所以先用
// iploc.ResolveTarget 去掉协议/端口/路径并把域名解析成 IP，避免“带 http/https 就失败”。
func Ping(raw string) *PingOut {
	out := &PingOut{List: make([]*PingRse, 0, 4)}
	if len(raw) < 1 {
		out.Error = "参数为空"
		return out
	}

	target, ip, err := iploc.ResolveTarget(raw)
	out.Target = target
	out.IP = ip
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if iploc.IsIPv6(ip) {
		out.Error = "ICMP 探测暂不支持 IPv6 地址: " + ip
		return out
	}

	for i := 0; i < 4; i++ {
		ping, pingErr := gt.Ping(ip)
		errStr := ""
		ms := fmt.Sprintf("%.2f ms", float64(ping)/1000000)
		if pingErr != nil {
			errStr = pingErr.Error()
			ms = "—"
		}

		out.List = append(out.List, &PingRse{
			Item: i + 1,
			Date: utils.NowDate(),
			Ms:   ms,
			Err:  errStr,
		})

		time.Sleep(500 * time.Millisecond)
	}

	return out
}
