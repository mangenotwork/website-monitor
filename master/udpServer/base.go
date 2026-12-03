package udpServer

import (
	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/utils"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/master/constname"
	"website-monitor/master/dao"
)

func RunUDPServer() {
	var err error
	connCode, err := conf.YamlGetString("connCode")
	if err != nil {
		connCode = udp.DefaultConnectCode
	}

	connSecret, err := conf.YamlGetString("connSecret")
	if err != nil {
		connSecret = udp.DefaultSecretKey
	}

	// 初始化 s端
	dao.Servers, err = udp.NewServers("0.0.0.0",
		utils.AnyToInt(conf.Conf.Default.UdpServer.Prod),
		udp.SetServersConf("s", connCode, connSecret))

	if err != nil {
		panic(err)
	}

	// 定义put方法

	// 监测结果
	dao.Servers.PutHandleFunc("monitor", MonitorRse)

	// TODO... 并发请求结果
	dao.Servers.PutHandleFunc("stress", StressRse)

	// 启动servers
	dao.Servers.Run()
}

func MonitorRse(s *udp.Servers, c *udp.ClientInfo, param []byte) {
	//udp.Info("接收到监测结果  param = ", string(param))
	ip := c.Addr.String()
	mLogStr := string(param) + ip + "|"
	mLogDao := dao.NewMonitorLogDao()
	mLog := mLogDao.ToMonitorLogObj(mLogStr)

	// 写日志
	mLogDao.Write(mLog.HostId, mLogStr)

	if mLog.UriType == constname.URIHealth {
		// Health 决定站点当前状态；连续失败达到阈值才写报警
		_, shouldAlert, recovered := dao.UpdateHealthStatus(mLog)
		if shouldAlert && dao.OpenHealthAlert(mLog.HostId) {
			dao.AddAlert(mLog)
		}
		if recovered && dao.CloseHealthAlertIfAllUp(mLog.HostId) {
			dao.AddRecoveryAlert(mLog)
		}
		dao.CheckCertificateAlert(mLog)
		return
	}

	if mLog.LogType == constname.LogTypeAlert {
		// Random / Point / Probe 只做冷却去重，不影响站点当前状态
		if dao.ShouldEmitSecondaryAlert(mLog) {
			dao.AddAlert(mLog)
		}
	}
}

func StressRse(s *udp.Servers, c *udp.ClientInfo, param []byte) {

}
