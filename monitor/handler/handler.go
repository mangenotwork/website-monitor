package handler

import (
	"encoding/json"
	"strings"

	"github.com/mangenotwork/common/log"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/monitor/business"
)

// NoticeRequester 处理 master 下发的“请求器在探针执行”任务。
// 通知只需要携带任务 ID；真正的请求配置通过 /data HTTP 接口拉取。
func NoticeRequester(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("请求器任务 id 为空")
		return
	}
	// 立刻返回让 UDP 通知先 ACK；实际拉取/执行在后台完成
	go business.RunRequesterTask(taskID)
}

// NoticePortScan 处理 master 下发的“端口扫描在探针执行”任务。
// 通知只携带任务 ID；端口扫描配置通过 /data HTTP 接口拉取。
func NoticePortScan(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("端口扫描任务 id 为空")
		return
	}
	// 立刻返回让 UDP 通知先 ACK；实际拉取/执行在后台完成
	go business.RunPortScanTask(taskID)
}

// NoticeMacScan 处理 master 下发的“MAC 地址扫描在探针执行”任务。
func NoticeMacScan(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("MAC 扫描任务 id 为空")
		return
	}
	go business.RunMacScanTask(taskID)
}

// NoticeIcmpScan 处理 master 下发的「ICMP 扫描在探针执行」任务。
func NoticeIcmpScan(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("ICMP 扫描任务 id 为空")
		return
	}
	go business.RunIcmpScanTask(taskID)
}

// NoticeWwwScan 处理 master 下发的「WWW 服务扫描在探针执行」任务。
func NoticeWwwScan(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("WWW 服务扫描任务 id 为空")
		return
	}
	go business.RunWwwScanTask(taskID)
}

// NoticeStress 处理 master 下发的“压测在探针执行”任务。
func NoticeStress(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("压测任务 id 为空")
		return
	}
	go business.RunStressTask(taskID)
}

// NoticePenTest 处理 master 下发的“渗透测试在探针执行”任务。
func NoticePenTest(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("渗透任务 id 为空")
		return
	}
	go business.RunPenTestTask(taskID)
}

// NoticeNmap 处理 master 下发的「Nmap 深度扫描在探针执行」任务。
func NoticeNmap(c *udp.Client, data []byte) {
	taskID := strings.TrimSpace(string(data))
	if taskID == "" {
		log.Error("Nmap 任务 id 为空")
		return
	}
	go business.RunNmapTask(taskID)
}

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
// 监测点现在随站点配置一起下发，直接拉单站配置可同时更新点与 ConfigVersion，
// 否则探针会保留旧版本号，master 对账会误判为配置漂移。
func NoticeUpdateWebsitePoint(c *udp.Client, data []byte) {
	log.Info("更新监测网站监测点")
	log.Info("获取参数: ", string(data))
	hostID := string(data)
	business.GetWebsite(hostID)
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
