package handler

// IP 属地相关的接口：工具页查询、来源配置（内置离线库/厂商 HTTP 接口）与联调测试。

import (
	"fmt"
	"strings"

	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/iploc"
)

// IPInfo 查询指定 IP 的属地（结构化结果）。
func IPInfo(c *ginHelper.GinCtx) {
	ip := strings.TrimSpace(c.GetQuery("ip"))
	if ip == "" {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data := dao.ResolveIP(ip)
	c.APIOutPut(data, "")
	return
}

// MyIPInfo 返回 master 本机公网 IP 与属地。
func MyIPInfo(c *ginHelper.GinCtx) {
	ipInfo := dao.GetMyIP()
	out := &struct {
		IP      string `json:"ip"`
		Address string `json:"address"`
	}{}
	if ipInfo != nil {
		out.IP = ipInfo.IP
		out.Address = ipInfo.Address
	}
	c.APIOutPut(out, "")
	return
}

// IPLocConfGet 返回当前 IP 属地来源配置（密钥掩码）。
func IPLocConfGet(c *ginHelper.GinCtx) {
	c.APIOutPut(dao.IPLocPublicConfig(), "")
	return
}

// IPLocConfSave 保存 IP 属地来源配置并立即生效。
func IPLocConfSave(c *ginHelper.GinCtx) {
	param := &iploc.Config{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	// 页面回传的是掩码：密钥未改时沿用已保存的密钥
	current := dao.IPLocConfig()
	if param.Key != "" && strings.Contains(param.Key, "****") {
		param.Key = current.Key
	}
	if param.Provider != current.Provider && param.Key == "" && param.Provider != iploc.ProviderOffline {
		c.APIOutPutError(nil, "切换来源后需要填写接口密钥")
		return
	}

	saved, err := dao.SaveIPLocConfig(param)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	// 来源变化后旧缓存可能来自另一家的规则，清空避免混淆
	if current.Provider != saved.Provider {
		if err := dao.ClearIPLocCache(); err != nil {
			c.APIOutPutError(nil, err.Error())
			return
		}
	}
	c.APIOutPut(saved.ToPublic(), "已保存")
	return
}

// IPLocPreset 返回厂商预设（页面“使用预设”按钮）。
func IPLocPreset(c *ginHelper.GinCtx) {
	provider := strings.TrimSpace(c.GetQuery("provider"))
	preset := iploc.Preset(provider)
	if preset == nil {
		c.APIOutPutError(nil, "未知的 IP 属地来源")
		return
	}
	c.APIOutPut(preset, "")
	return
}

// IPLocTestParam 联调测试参数。
type IPLocTestParam struct {
	Config *iploc.Config `json:"config"`
	IP     string        `json:"ip"`
}

// IPLocTest 用页面当前填写的配置测试一个 IP，返回结果与原始响应。
func IPLocTest(c *ginHelper.GinCtx) {
	param := &IPLocTestParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if param.Config == nil {
		c.APIOutPutError(nil, "缺少配置")
		return
	}
	// 掩码密钥回填已保存的明文
	if param.Config.Key != "" && strings.Contains(param.Config.Key, "****") {
		param.Config.Key = dao.IPLocConfig().Key
	}

	res, raw := iploc.Default().Test(param.Config, param.IP)
	if res == nil {
		c.APIOutPutError(nil, raw)
		return
	}
	c.APIOutPut(&struct {
		Result *iploc.Result `json:"result"`
		Raw    string        `json:"raw"`
	}{Result: res, Raw: raw}, "")
	return
}

// IPLocMeta 返回来源与内置库信息（工具页展示“更新至 2026-12”）。
func IPLocMeta(c *ginHelper.GinCtx) {
	c.APIOutPut(dao.IPLocMetaInfo(), "")
	return
}

// IPLocCacheClear 清空 IP 属地缓存。
func IPLocCacheClear(c *ginHelper.GinCtx) {
	if err := dao.ClearIPLocCache(); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "缓存已清空")
	return
}
