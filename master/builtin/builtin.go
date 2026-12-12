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
	token := builtinDataToken()

	// main 中 HTTP 服务在 Start 之后才 ListenAndServe，这里等它就绪再拉配置。
	// /data 已启用共享口令，探活也必须带上，否则会一直 403。
	if !waitHTTP(masterHTTP+"/data/all/website", token, 30*time.Second) {
		log.Error("内置监测器启动失败：master HTTP 未就绪或 /data 鉴权不通过")
		return
	}

	client, dataToken, err := newBuiltinClient(udpPort)
	if err != nil {
		log.Error("内置监测器创建 UDP 客户端失败: ", err)
		return
	}

	configureMonitor(masterHTTP, dataToken)
	// 拉取站点配置并启动监测循环
	monitorBusiness.Initialize(client)

	registerHandlers(client)
	go client.Run()
	startupSync()

	log.Info("内置监测器已启动: ", displayName, " -> ", masterHTTP, " / udp ", udpPort)
}

// builtinDataToken 返回内置探针访问 /data 的口令：优先 dataToken，缺省复用 connSecret。
func builtinDataToken() string {
	if v, err := conf.YamlGetString("dataToken"); err == nil && v != "" {
		return v
	}
	if v, err := conf.YamlGetString("connSecret"); err == nil && v != "" {
		return v
	}
	return udp.DefaultSecretKey
}

// newBuiltinClient 创建连本机 UDP 服务的客户端，连接码/密钥缺省时用协议默认值。
// 同时返回 /data 口令（dataToken，缺省复用 connSecret）。
func newBuiltinClient(udpPort string) (*udp.Client, string, error) {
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
	return client, builtinDataToken(), err
}

// configureMonitor 覆盖 monitor/business 的全局配置，并设置按站点接管策略。
//
// 内置探针加载全部站点，再按站点判断是否接管：
//  1. 显式指定 builtin/内置探针 -> 始终执行；
//  2. 指定了外部探针且该探针正在上报该站点 -> 交给外部探针；
//  3. 未指定探针时，任一外部探针正在上报该站点 -> 让出；
//  4. 外部探针在 UDP 在线表里但从未上报、或上报已过期（例如启动时没拉到配置）
//     -> 内置探针兜底，避免站点永久显示「等待探针」。
func configureMonitor(masterHTTP, dataToken string) {
	monitorBusiness.MasterHTTP = masterHTTP
	// 内置探针与本机 master 使用同一份 /data 口令
	monitorBusiness.DataToken = dataToken
	monitorBusiness.GlobalName = displayName
	monitorBusiness.MyIP = &monitorBusiness.IPInfo{IP: "127.0.0.1", Address: "master 内置"}

	monitorBusiness.DisableAssignmentFilter = true
	monitorBusiness.MonitorEnabledFor = func(item *monitorBusiness.WebsiteItem) bool {
		return monitorEnabledFor(item, defaultProbeView)
	}
}

// registerHandlers 注册探针页查询与配置变更通知的回调。
func registerHandlers(client *udp.Client) {
	// 响应 master 探针页的 IP/OS 查询
	client.GetHandleFunc("ipAddr", monitorHandler.GetIPAddr)
	client.GetHandleFunc("osInfo", monitorHandler.GetOSInfo)

	// 接收站点配置变更通知
	client.NoticeHandleFunc("websiteAll", monitorHandler.NoticeUpdateWebsiteAll)
	client.NoticeHandleFunc("website", monitorHandler.NoticeUpdateWebsite)
	client.NoticeHandleFunc("websiteDel", monitorHandler.NoticeDelWebsite)
	client.NoticeHandleFunc("allUrl", monitorHandler.NoticeUpdateWebsiteAllUrl)
	client.NoticeHandleFunc("point", monitorHandler.NoticeUpdateWebsitePoint)
	// 内置探针同样可以执行请求器任务
	client.NoticeHandleFunc("requester", monitorHandler.NoticeRequester)
	// 内置探针同样可以执行端口扫描任务
	client.NoticeHandleFunc("portscan", monitorHandler.NoticePortScan)
	// 内置探针同样可以执行 MAC 地址扫描任务
	client.NoticeHandleFunc("macscan", monitorHandler.NoticeMacScan)
	// 内置探针同样可以执行压测与渗透任务
	client.NoticeHandleFunc("stress", monitorHandler.NoticeStress)
	client.NoticeHandleFunc("pentest", monitorHandler.NoticePenTest)
}

// startupSync 客户端上线前的配置变更通知可能收不到，上线后补拉一次站点配置。
func startupSync() {
	go func() {
		time.Sleep(10 * time.Second)
		monitorBusiness.StartWebsiteAllLoader("启动后补拉")
	}()
}

// probeView 读取外部探针列表与「最近一次上报该站点 Health 的时间」，
// 抽成结构是为了单测能替换成假数据，不依赖真实 UDP 在线表。
type probeView struct {
	online     func() []string
	lastReport func(hostID, probe string) int64
	now        func() int64
}

var defaultProbeView = probeView{
	online: func() []string {
		list := dao.GetClientList()
		names := make([]string, 0, len(list))
		for _, m := range list {
			names = append(names, m.Name)
		}
		return names
	},
	lastReport: dao.LastHealthReport,
	now:        func() int64 { return time.Now().Unix() },
}

// monitorEnabledFor 判断内置探针本轮是否要监测该站点。
// 关键点：外部探针「在线」不等于「在工作」。只有它确实在近期上报过该站点的
// Health 数据，内置探针才让出；否则兜底监测，避免站点一直停在「等待探针」。
func monitorEnabledFor(item *monitorBusiness.WebsiteItem, view probeView) bool {
	if item == nil || item.Website == nil {
		return true
	}

	rate := item.MonitorRate
	raw := strings.TrimSpace(item.MonitorProbes)
	if raw == "" {
		return !view.anyActiveExternal(item.HostID, rate)
	}

	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// 显式指定内置探针时始终执行，不受外部探针影响
		if p == clientName || p == displayName {
			return true
		}
		if view.activeForSite(item.HostID, p, rate) {
			return false
		}
	}

	// 指定的外部探针都没在线 / 没有新鲜上报，内置探针兜底
	return true
}

func (v probeView) activeForSite(hostID, probe string, rate int64) bool {
	if probe == "" {
		return false
	}
	last := v.lastReport(hostID, probe)
	if last <= 0 {
		return false
	}
	return v.now()-last <= probeFreshSeconds(rate)
}

func (v probeView) anyActiveExternal(hostID string, rate int64) bool {
	for _, name := range v.online() {
		if name == clientName || name == displayName {
			continue
		}
		if v.activeForSite(hostID, name, rate) {
			return true
		}
	}
	return false
}

// probeFreshSeconds 与 dao.SiteState 判断状态是否过期的窗口保持一致。
func probeFreshSeconds(rate int64) int64 {
	ttl := rate*2 + 30
	if ttl < 60 {
		ttl = 60
	}
	return ttl
}

// waitHTTP 轮询 master 的 /data 接口，直到返回 200 或超时。
// token 会通过 X-Monitor-Token 发送，与探针拉取配置时保持一致。
func waitHTTP(url, token string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}

	for time.Now().Before(deadline) {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return false
		}
		if token != "" {
			req.Header.Set("X-Monitor-Token", token)
		}

		resp, err := client.Do(req)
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
