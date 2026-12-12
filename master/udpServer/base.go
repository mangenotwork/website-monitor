package udpServer

import (
	"sync/atomic"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/master/constname"
	"website-monitor/master/dao"
)

const (
	// monitorWorkers 处理探针上报的并发数；写日志/报警是 IO 操作，不宜过大。
	monitorWorkers = 4
	// monitorQueueSize 缓冲队列，瞬时高峰时先积压再处理。
	monitorQueueSize = 2048
)

// monitorJob 一条待处理的探针上报。
// body 必须拷贝：udp_comm 复用接收缓冲区，直接持有会读到下一条数据。
type monitorJob struct {
	info *udp.ClientInfo
	body []byte
}

var droppedReports uint64

// RunUDPServer 启动 UDP 服务并注册上报处理函数。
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

	if err := dao.CheckUDPConf(connCode, connSecret); err != nil {
		log.Panic("探针通道配置不安全: ", err)
	}

	// 初始化 s端
	dao.Servers, err = udp.NewServers("0.0.0.0",
		utils.AnyToInt(conf.Conf.Default.UdpServer.Prod),
		udp.SetServersConf("s", connCode, connSecret))
	if err != nil {
		panic(err)
	}

	// 业务处理放到自有 worker 池：
	// 1) udp_comm 在收包 goroutine 里直接调 handler，且没有 recover，业务 panic 会带崩进程；
	// 2) 高频上报会无限起 goroutine。
	// 这里只做入队，真正的处理由固定数量 worker 完成，并逐个 recover。
	jobs := make(chan monitorJob, monitorQueueSize)
	for i := 0; i < monitorWorkers; i++ {
		go monitorWorker(jobs)
	}

	// 监测结果
	dao.Servers.PutHandleFunc("monitor", func(_ *udp.Servers, c *udp.ClientInfo, param []byte) {
		enqueueMonitor(jobs, c, param)
	})

	// TODO... 并发请求结果
	dao.Servers.PutHandleFunc("stress", StressRse)

	// 启动servers
	dao.Servers.Run()
}

// enqueueMonitor 拷贝上报内容后入队；队列满时丢弃并限频告警。
func enqueueMonitor(jobs chan<- monitorJob, c *udp.ClientInfo, param []byte) {
	job := monitorJob{
		info: cloneClientInfo(c),
		body: append([]byte(nil), param...),
	}

	select {
	case jobs <- job:
	default:
		n := atomic.AddUint64(&droppedReports, 1)
		// 每 200 条提示一次，避免日志被刷爆
		if n%200 == 1 {
			log.ErrorF("探针上报队列已满，累计丢弃 %d 条，请检查报警/日志写入是否过慢", n)
		}
	}
}

// cloneClientInfo 复制客户端信息，避免持有库内部的指针。
func cloneClientInfo(c *udp.ClientInfo) *udp.ClientInfo {
	if c == nil {
		return &udp.ClientInfo{}
	}

	info := *c
	if c.Addr != nil {
		addr := *c.Addr
		info.Addr = &addr
	}
	return &info
}

func monitorWorker(jobs <-chan monitorJob) {
	for job := range jobs {
		processMonitorJob(job)
	}
}

// processMonitorJob 单条上报的处理入口，panic 不会影响其他上报。
func processMonitorJob(job monitorJob) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("处理探针上报异常: ", r)
		}
	}()

	MonitorRse(nil, job.info, job.body)
}

// MonitorRse 处理探针上报：写日志、更新状态、按阈值生成报警。
func MonitorRse(s *udp.Servers, c *udp.ClientInfo, param []byte) {
	ip := ""
	if c != nil && c.Addr != nil {
		ip = c.Addr.String()
	}
	mLogStr := string(param) + ip + "|"

	mLogDao := dao.NewMonitorLogDao()
	mLog := mLogDao.ToMonitorLogObj(mLogStr)
	if mLog == nil {
		log.Error("解析探针上报失败，字段不足: ", mLogStr)
		return
	}

	// 压测窗口内把误报风险高的报警降级；降级后按修改内容重新序列化再落盘，
	// 否则日志里仍是原始的 Alert 行，与报警表对不上。
	if applyStressGuard(mLog) {
		mLogStr = mLogDao.DataFormat(mLog) + mLog.ClientIP + "|"
	}

	// 写日志
	mLogDao.Write(mLog.HostId, mLogStr)

	if mLog.UriType == constname.URIHealth {
		// Health 决定站点当前状态；连续 N 次失败才报警、连续 M 次正常才恢复；
		// 抖动窗口内的重复异常只写记录、不发通知。
		_, decision := dao.UpdateHealthStatus(mLog)
		if decision.Alert {
			mLog.ConfirmCount = decision.Consecutive
			mLog.RepeatCount = decision.Repeat
			if dao.OpenHealthAlert(mLog.HostId) {
				if decision.Quiet {
					dao.AddAlertQuiet(mLog)
				} else {
					dao.AddAlert(mLog)
				}
			}
		}
		if decision.Recover && dao.CloseHealthAlertIfAllUp(mLog.HostId) {
			dao.AddRecoveryAlert(mLog)
		}
		dao.CheckCertificateAlert(mLog)
		return
	}

	// Random / Point / Probe：连续 N 次确认 + 冷却 + 抖动窗口。
	// 成功（passed）日志也走一遍，用于复位确认计数、记录恢复时间。
	emit, quiet, confirm, repeat := dao.ShouldEmitSecondaryAlert(mLog)
	if mLog.LogType == constname.LogTypeAlert && emit {
		mLog.ConfirmCount = confirm
		mLog.RepeatCount = repeat
		if quiet {
			dao.AddAlertQuiet(mLog)
		} else {
			dao.AddAlert(mLog)
		}
	}
}

// StressRse 压力测试结果处理（预留）。
func StressRse(s *udp.Servers, c *udp.ClientInfo, param []byte) {

}
