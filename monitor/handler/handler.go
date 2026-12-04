package handler

import (
	"encoding/json"
	"github.com/mangenotwork/common/log"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/monitor/business"
)

// NoticeUpdateWebsiteAll 处理全量站点更新通知。
func NoticeUpdateWebsiteAll(c *udp.Client, data []byte) {
	log.Info("更新监测网站")
	log.Info("获取参数: ", string(data))
	business.StartWebsiteAllLoader("收到全量配置通知")
}

// NoticeUpdateWebsite 处理单站点配置更新通知。
func NoticeUpdateWebsite(c *udp.Client, data []byte) {
	log.Info("更新监测网站指定")
	log.Info("获取参数: ", string(data))
	hostID := string(data)
	business.GetWebsite(hostID)
}

// NoticeDelWebsite 处理站点删除通知。
func NoticeDelWebsite(c *udp.Client, data []byte) {
	log.Info("删除监测网站指定")
	log.Info("获取参数: ", string(data))
	hostID := string(data)
	business.DelWebsite(hostID)
}

// NoticeUpdateWebsiteAllUrl 处理 URL 池刷新通知。
func NoticeUpdateWebsiteAllUrl(c *udp.Client, data []byte) {
	log.Info("更新监测网站url")
	log.Info("获取参数: ", string(data))
	business.SetWebsiteUrlData(string(data))
}

// NoticeUpdateWebsitePoint 处理监测点刷新通知。
func NoticeUpdateWebsitePoint(c *udp.Client, data []byte) {
	log.Info("更新监测网站监测点")
	log.Info("获取参数: ", string(data))
	hostID := string(data)
	business.GetWebsitePoint(hostID)
}

// GetIPAddr 响应 master 的探针 IP 查询。
func GetIPAddr(c *udp.Client, param []byte) (int, []byte) {
	log.Info("获取ip地址与属地")
	data := business.GetMyIP()
	log.Info("data = ", data)

	b, err := json.Marshal(data)
	if err != nil {
		log.Error(err)
	}

	return 0, b
}

// GetOSInfo 响应 master 的探针系统信息查询。
func GetOSInfo(c *udp.Client, param []byte) (int, []byte) {
	log.Info("获取监测器宿主系统信息")
	data := &OSInfo{
		HostName:      GetHostName(),
		OSType:        GetSysType(),
		OSArch:        GetSysArch(),
		CpuCoreNumber: GetCpuCoreNumber(),
		InterfaceInfo: GetInterfaceInfo(),
	}

	b, err := json.Marshal(data)
	if err != nil {
		log.Error(err)
	}

	return 0, b
}
