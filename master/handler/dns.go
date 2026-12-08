package handler

import (
	"fmt"

	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// DNSLookUpAllOut 多 DNS 服务器查询结果。
type DNSLookUpAllOut struct {
	List    []*entity.DNSInfo `json:"list"`
	IPs     []string          `json:"ips"`
	Elapsed float64           `json:"elapsedMs"`
}

// DNSLookUp 查询本机 DNS 解析结果。
func DNSLookUp(c *ginHelper.GinCtx) {
	host := c.GetQuery("host")
	if len(host) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	data := dao.NsLookUpLocal(host)
	c.APIOutPut(data, "")
	return
}

// DNSLookUpAll 并发查询配置的公共 DNS 并汇总。
func DNSLookUpAll(c *ginHelper.GinCtx) {
	host := c.GetQuery("host")
	if len(host) < 1 {
		c.APIOutPutError(fmt.Errorf("参数为空"), "参数为空")
		return
	}

	list, allIP := dao.NsLookUpAll(host)

	c.APIOutPut(&DNSLookUpAllOut{
		List: list,
		IPs:  allIP,
	}, "")
	return
}

// DNSServerCheck 检测配置的 DNS 服务器是否可用，供工具页运维使用。
func DNSServerCheck(c *ginHelper.GinCtx) {
	c.APIOutPut(dao.DNSHealthCheck(), "")
}
