package builtin

import (
	"net/http"
	"strings"
	"time"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/master/dao"
	monitorBusiness "website-monitor/monitor/business"
	monitorHandler "website-monitor/monitor/handler"
)

const (
	clientName  = "builtin" // UDP 客户端名，最多 7 个字符
	displayName = "内置探针"    // 日志/报警里显示的监测器名称
)

// Enabled 是否启用 master 内置监测器；默认开启。
// 已部署外部探针时可在 app.yaml 设置 builtinMonitor: false，避免重复采样。
func Enabled() bool {
	v, err := conf.YamlGetString("builtinMonitor")
	if err != nil {
		return true
	}
	return strings.ToLower(strings.TrimSpace(v)) != "false"
}

// Start 启动内置监测器。
// 复用 monitor/business 的完整监测逻辑，通过本机 UDP 上报给 master 自己的 UDP 服务，
// 因此日志、报警、在线状态、图表与外部探针完全一致。
func Start() {
	defer func() {
		if r := recover(); r != nil {
			log.Error("内置监测器异常退出: ", r)
		}
	}()

	if !Enabled() {
		log.Info("内置监测器未启用（builtinMonitor=false）")
		return
	}

	httpPort := conf.Conf.Default.HttpServer.Prod
	udpPort := conf.Conf.Default.UdpServer.Prod
	if httpPort == "" || udpPort == "" {
		log.Error("内置监测器启动失败：http/udp 端口未配置")
		return
	}

	masterHTTP := "http://127.0.0.1:" + httpPort
	// main 中 HTTP 服务在 Start 之后才 ListenAndServe，这里等它就绪再拉配置
	if !waitHTTP(masterHTTP+"/data/all/website", 30*time.Second) {
		log.Error("内置监测器启动失败：master HTTP 未就绪")
		return
	}

	connectCode, err := conf.YamlGetString("connCode")
	if err != nil || connectCode == "" {
		connectCode = udp.DefaultConnectCode
	}
	secretKey, err := conf.YamlGetString("connSecret")
	if err != nil || secretKey == "" {
		secretKey = udp.DefaultSecretKey
	}

	client, err := udp.NewClient("127.0.0.1:"+udpPort, udp.ClientConf{
		Name:        clientName,
		ConnectCode: connectCode,
		SecretKey:   secretKey,
	})
	if err != nil {
		log.Error("内置监测器创建 UDP 客户端失败: ", err)
		return
	}

	// monitor/business 的全局配置：本机地址、内置探针名称
	monitorBusiness.MasterHTTP = masterHTTP
	monitorBusiness.GlobalName = displayName
	monitorBusiness.MyIP = &monitorBusiness.IPInfo{IP: "127.0.0.1", Address: "master 内置"}
	// 外部探针在线时暂停内置探针，全部离线时自动接管，避免重复采样
	monitorBusiness.MonitorEnabled = func() bool { return !hasExternalMonitor() }

	// 拉取站点配置并启动监测循环
	monitorBusiness.Initialize(client)

	// 响应 master 探针页的 IP/OS 查询
	client.GetHandleFunc("ipAddr", monitorHandler.GetIPAddr)
	client.GetHandleFunc("osInfo", monitorHandler.GetOSInfo)

	// 接收站点配置变更通知
	client.NoticeHandleFunc("websiteAll", monitorHandler.NoticeUpdateWebsiteAll)
	client.NoticeHandleFunc("website", monitorHandler.NoticeUpdateWebsite)
	client.NoticeHandleFunc("websiteDel", monitorHandler.NoticeDelWebsite)
	client.NoticeHandleFunc("allUrl", monitorHandler.NoticeUpdateWebsiteAllUrl)
	client.NoticeHandleFunc("point", monitorHandler.NoticeUpdateWebsitePoint)

	go client.Run()
	// 客户端上线前的配置变更通知可能收不到，上线后补拉一次
	go func() {
		time.Sleep(10 * time.Second)
		monitorBusiness.GetWebsiteAll()
	}()
	log.Info("内置监测器已启动: ", displayName, " -> ", masterHTTP, " / udp ", udpPort)
}

// hasExternalMonitor 是否存在除内置探针外的在线探针
func hasExternalMonitor() bool {
	for _, m := range dao.GetClientList() {
		if !m.Online {
			continue
		}
		if m.Name == clientName {
			continue
		}
		return true
	}
	return false
}

func waitHTTP(url string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}

	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return false
}
