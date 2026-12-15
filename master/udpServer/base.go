package udpServer

import (
	"encoding/json"
	"sync/atomic"

	"github.com/mangenotwork/common/conf"
	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	udp "github.com/mangenotwork/udp_comm"
	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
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

	// 跨时区归一化：探针 metrics 里带 UTC 时间戳时，先把 Time 转成 master 本地时间，
	// 再统一写日志/报警；老探针没有时间戳时保持原有行为。
	normalized := dao.NormalizeMonitorLogTime(mLog)
	// 压测窗口内把误报风险高的报警降级；降级后按修改内容重新序列化再落盘，
	// 否则日志里仍是原始的 Alert 行，与报警表对不上。
	stressRewritten := applyStressGuard(mLog)
	if normalized || stressRewritten {
		mLogStr = mLogDao.DataFormat(mLog) + mLog.ClientIP + "|"
	}

	// 日志文件按归一化后的 master 本地日期命名，保证行内时间与文件名日期一致；
	// 老探针没有 ts 时沿用原来的「接收日期」行为。
	day := utils.NowDateLayout(constname.DayLayout)
	if mLog.TimeUnix > 0 {
		day = dao.MonitorLogDay(mLog)
	}
	mLogDao.WriteAt(mLog.HostId, day, mLogStr)

	// 系统日志（对照组/Ping 基线异常等探针侧网络信息）只落盘展示，不参与任何报警判定。
	if mLog.LogType == constname.LogTypeSystem {
		return
	}

	// 正文关键词命中属于「内容异常」而不是「可用性异常」：
	// 不进入 Health 状态机（站点可能完全是 200 正常响应的错误页），
	// 改为走二级报警通道（连续 N 次确认 + 冷却 + 抖动窗口）。
	isKeyword := mLog.AlertType == constname.AlertTypeKeyword
	extractKeywordHit(mLog)

	if mLog.UriType == constname.URIHealth {
		if !isKeyword {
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
			// Health 成功样本不会进入二级报警计数，但站点恢复正常时
			// 必须把「正文关键词」通道的连续计数一起复位，否则会一直累计。
			if mLog.LogType != constname.LogTypeAlert {
				dao.ResetSecondaryAlert(mLog)
			}
		} else {
			// 跳过状态机时仍要记录“探针确实在上报”，否则内置探针会误判外部探针失联
			dao.TouchHealthReport(mLog)
			// 关键词报警不改变站点可用状态，但证书状态仍要更新，否则证书页一直显示未检测
			dao.RecordCertStatus(mLog)
		}
		dao.CheckCertificateAlert(mLog)
		if !isKeyword {
			return
		}
	}

	// Random / Point / Probe / 关键词：连续 N 次确认 + 冷却 + 抖动窗口。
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

// extractKeywordHit 从 metrics JSON 里解出关键词命中信息。
// 放在 metrics 里而不是新增日志字段：日志行字段个数不变，老探针上报仍按原格式解析。
func extractKeywordHit(mLog *entity.MonitorLog) {
	if mLog.AlertType != constname.AlertTypeKeyword {
		return
	}
	if mLog.Metrics == "" {
		return
	}
	metrics := &entity.RequestMetrics{}
	if err := json.Unmarshal([]byte(mLog.Metrics), metrics); err != nil {
		return
	}
	if metrics.Keyword == nil {
		return
	}
	mLog.Keyword = metrics.Keyword.Word
	mLog.KeywordSnippet = metrics.Keyword.Snippet
}

// StressRse 压力测试结果处理（预留）。
func StressRse(s *udp.Servers, c *udp.ClientInfo, param []byte) {

}
