package main

import (
	"fmt"
	"strings"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	udp "github.com/mangenotwork/udp_comm"
	"math/rand"
	"time"
	"website-monitor/monitor/business"
	"website-monitor/monitor/handler"
)

const maxNameLen = 7

func init() {
	rand.Seed(time.Now().UnixNano())
}

func main() {
	conf.InitConf("./conf/")
	master, err := conf.YamlGetString("master")
	if err != nil {
		panic(err)
	}

	business.MasterHTTP, err = conf.YamlGetString("masterHTTP")
	if err != nil {
		panic(err)
	}

	log.Info(master)
	clientName, err := conf.YamlGetString("clientName")
	if err != nil {
		clientName = randStringBytes(maxNameLen)
	}
	business.GlobalName = clientName

	connectCode, err := conf.YamlGetString("connCode")
	if err != nil {
		connectCode = udp.DefaultConnectCode
	}

	secretKey, err := conf.YamlGetString("connSecret")
	if err != nil {
		secretKey = udp.DefaultSecretKey
	}

	// /data 接口要求与 master 相同的共享口令，优先使用 dataToken
	dataToken, err := conf.YamlGetString("dataToken")
	if err != nil || dataToken == "" {
		dataToken = secretKey
	}
	business.DataToken = dataToken

	// Nmap 深度扫描：二进制路径 / NSE 开关 / 单进程并发。
	nmapBinary, _ := conf.YamlGetString("nmap::binary")
	nmapScriptsStr, _ := conf.YamlGetString("nmap::allowScripts")
	nmapMaxConc, _ := conf.YamlGetInt64("nmap::maxConcurrency")
	business.InitNmapScan(nmapBinary, strings.EqualFold(strings.TrimSpace(nmapScriptsStr), "true") ||
		strings.TrimSpace(nmapScriptsStr) == "1", int(nmapMaxConc))

	if err := checkUDPConf(connectCode, secretKey); err != nil {
		panic("探针通道配置不安全: " + err.Error())
	}

	client, err := udp.NewClient(master, udp.ClientConf{
		Name:        clientName,
		ConnectCode: connectCode,
		SecretKey:   secretKey,
	})
	if err != nil {
		panic(err)
	}

	// 初始化监测
	business.Initialize(client)

	// 获取方法
	client.GetHandleFunc("ipAddr", handler.GetIPAddr) // 获取监测器ip属地
	client.GetHandleFunc("osInfo", handler.GetOSInfo) // 获取监测器宿主系统信息

	// 通知方法
	client.NoticeHandleFunc("websiteAll", handler.NoticeUpdateWebsiteAll) // 通知更新网站监测-所有
	client.NoticeHandleFunc("website", handler.NoticeUpdateWebsite)       // 通知更新网站监测-指定
	client.NoticeHandleFunc("websiteDel", handler.NoticeDelWebsite)       // 通知删除网站监测-指定
	client.NoticeHandleFunc("allUrl", handler.NoticeUpdateWebsiteAllUrl)  // 通知更新网站url
	client.NoticeHandleFunc("point", handler.NoticeUpdateWebsitePoint)    // 通知更新网站监测点
	client.NoticeHandleFunc("requester", handler.NoticeRequester)         // 通知在探针执行请求器任务
	client.NoticeHandleFunc("portscan", handler.NoticePortScan)           // 通知在探针执行端口扫描任务
	client.NoticeHandleFunc("macscan", handler.NoticeMacScan)             // 通知在探针执行 MAC 地址扫描任务
	client.NoticeHandleFunc("icmp", handler.NoticeIcmpScan)               // 通知在探针执行 ICMP 扫描
	client.NoticeHandleFunc("wwwscan", handler.NoticeWwwScan)             // 通知在探针执行 WWW 服务扫描
	client.NoticeHandleFunc("stress", handler.NoticeStress)               // 通知在探针执行压测
	client.NoticeHandleFunc("pentest", handler.NoticePenTest)             // 通知在探针执行渗透测试
	client.NoticeHandleFunc("nmap", handler.NoticeNmap)                   // 通知在探针执行 Nmap 深度扫描

	// 运行客户端
	client.Run()
}

const letterBytes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func randStringBytes(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letterBytes[rand.Intn(len(letterBytes))]
	}
	return string(b)
}

var weakUDPSecrets = map[string]struct{}{
	"":         {},
	"12345678": {},
	"abc123!@": {},
	"password": {},
	"00000000": {},
}

// checkUDPConf 校验 connCode/connSecret，弱口令直接拒绝启动。
func checkUDPConf(code, secret string) error {
	if len(secret) != 8 {
		return fmt.Errorf("connSecret 必须是 8 个字符（当前 %d）", len(secret))
	}
	if _, weak := weakUDPSecrets[secret]; weak {
		return fmt.Errorf("connSecret 使用了默认/示例弱口令，请修改")
	}
	if code == "" || code == "c" || code == "qwert" {
		return fmt.Errorf("connCode 不能为空或使用默认值")
	}
	return nil
}
