package handler

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/porttask"
	"website-monitor/monitor/portscan"
)

const (
	portScanWarnEstimateMs = 120000 // 预计耗时超过 2 分钟时只提示，不拒绝
	portScanMaxHostLen     = 255
)

// portScanTasks 本机/探针端口扫描任务的内存状态。
var portScanTasks = porttask.NewManager()

// PortScanParam 端口扫描请求参数。
type PortScanParam struct {
	Host        string   `json:"host"`
	Protocol    string   `json:"protocol"`
	Ports       string   `json:"ports"`
	TimeoutMs   int64    `json:"timeoutMs"`
	Concurrency int      `json:"concurrency"`
	Monitor     string   `json:"monitor"`  // 空表示 master 本机
	Monitors    []string `json:"monitors"` // 多探针并发时使用；>1 个时端口切片分发
}

// parsePortScanParam 校验目标、端口范围与执行参数；monitor 非空时还要求在线。
func parsePortScanParam(c *ginHelper.GinCtx) (*PortScanParam, []int, error) {
	param := &PortScanParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, nil, err
	}

	host, err := normalizePortScanHost(param.Host)
	if err != nil {
		return nil, nil, err
	}
	param.Host = host

	// 注意：端口扫描/SYN 扫描是网络诊断工具，目标本身经常就是内网/回环地址，
	// 这里不套用请求器/压测的 SSRF 策略（allowPrivateTargets），否则局域网自查无法使用。
	// 请求器、接口测试、压测、Webhook 等会读取/发送内容的场景仍保留 SSRF 校验。

	protocol, ok := portscan.NormalizeProtocol(param.Protocol)
	if !ok {
		return nil, nil, fmt.Errorf("协议只支持 tcp 或 udp")
	}
	param.Protocol = protocol

	ports, err := portscan.ParsePorts(param.Ports)
	if err != nil {
		return nil, nil, err
	}

	if param.TimeoutMs == 0 {
		param.TimeoutMs = portscan.DefaultTimeoutMs
	}
	if param.TimeoutMs < portscan.MinTimeoutMs || param.TimeoutMs > portscan.MaxTimeoutMs {
		return nil, nil, fmt.Errorf("单端口超时需在 %d-%d ms 之间", portscan.MinTimeoutMs, portscan.MaxTimeoutMs)
	}

	if param.Concurrency == 0 {
		param.Concurrency = portscan.DefaultConcurrency
	}
	if param.Concurrency < 1 || param.Concurrency > portscan.MaxConcurrency {
		return nil, nil, fmt.Errorf("并发需在 1-%d 之间", portscan.MaxConcurrency)
	}

	param.Monitor = strings.TrimSpace(param.Monitor)

	// 多探针并发：去重、去空；只有 1 个时退化为单节点执行
	monitors := make([]string, 0, len(param.Monitors))
	seenMonitor := make(map[string]bool, len(param.Monitors))
	for _, m := range param.Monitors {
		m = strings.TrimSpace(m)
		if m == "" || seenMonitor[m] {
			continue
		}
		seenMonitor[m] = true
		monitors = append(monitors, m)
	}
	if len(monitors) == 1 && param.Monitor == "" {
		param.Monitor = monitors[0]
		monitors = nil
	}
	if len(monitors) > 1 {
		param.Monitor = ""
	}
	param.Monitors = monitors

	return param, ports, nil
}

// portScanEstimateWarning 只对耗时给出提示，不做硬性拒绝。
func portScanEstimateWarning(cfg *portscan.Config) string {
	estimate := portscan.EstimateWorstMs(cfg)
	if estimate <= portScanWarnEstimateMs {
		return ""
	}
	return fmt.Sprintf("端口较多，预计最坏耗时约 %d 秒；可提高并发或缩短单端口超时以加快扫描", estimate/1000)
}

// normalizePortScanHost 接受域名、IP 或完整 URL，统一成不带端口的 host。
func normalizePortScanHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("目标 host 不能为空")
	}
	if len(raw) > portScanMaxHostLen {
		return "", fmt.Errorf("目标 host 过长")
	}

	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil {
			return "", fmt.Errorf("目标 URL 非法")
		}
		if u.Port() != "" {
			return "", fmt.Errorf("目标只填 host/IP，端口请写在端口列表里")
		}
		return u.Hostname(), nil
	}

	if strings.ContainsAny(raw, "/?# \t@") {
		return "", fmt.Errorf("目标只填 host/IP，不要带路径、参数或用户信息")
	}

	bare := strings.Trim(raw, "[]")
	if ip := net.ParseIP(bare); ip != nil {
		return bare, nil
	}
	if strings.Contains(raw, ":") {
		return "", fmt.Errorf("目标只填 host/IP，端口请写在端口列表里")
	}
	return raw, nil
}

// PortScanStart 启动一次端口扫描：monitor 为空在本机异步执行，否则下发到指定探针。
func PortScanStart(c *ginHelper.GinCtx) {
	param, ports, err := parsePortScanParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	cfg := &portscan.Config{
		Host:        param.Host,
		Protocol:    param.Protocol,
		Ports:       ports,
		TimeoutMs:   param.TimeoutMs,
		Concurrency: param.Concurrency,
	}

	warning := portScanEstimateWarning(cfg)

	// 多探针并发：端口切片分发，父任务在状态接口汇总
	if len(param.Monitors) > 1 {
		out, err := startMultiPortScan(param, cfg)
		if err != nil {
			c.APIOutPutError(nil, err.Error())
			return
		}
		c.APIOutPut(out, fmt.Sprintf("扫描已分发到 %d 个探针并发执行", len(param.Monitors)))
		return
	}

	mode := "master"
	if param.Monitor == "" {
		task := portScanTasks.Create("", cfg)
		go runPortScanLocal(task.ID, cfg)
		c.APIOutPut(map[string]any{
			"taskId":  task.ID,
			"mode":    mode,
			"monitor": "",
			"status":  porttask.StatusPending,
			"warning": warning,
		}, "扫描已开始")
		return
	}

	if !requesterMonitorOnline(param.Monitor) {
		c.APIOutPutError(nil, fmt.Sprintf("探针 %s 不在线", param.Monitor))
		return
	}
	if dao.Servers == nil {
		c.APIOutPutError(nil, "探针通道未初始化")
		return
	}

	mode = "remote"
	task := portScanTasks.Create(param.Monitor, cfg)
	if _, err := dao.Servers.Notice(param.Monitor, constname.NoticePortScanLabel, []byte(task.ID),
		dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
		portScanTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		c.APIOutPutError(nil, "通知探针失败: "+err.Error())
		return
	}

	c.APIOutPut(map[string]any{
		"taskId":  task.ID,
		"mode":    mode,
		"monitor": param.Monitor,
		"status":  porttask.StatusPending,
		"warning": warning,
	}, "扫描已下发到探针")
}

// runPortScanLocal 在 master 本机执行扫描，panic 也不能把任务永远留在 pending。
func runPortScanLocal(taskID string, cfg *portscan.Config) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("端口扫描异常: ", r)
			portScanTasks.Fail(taskID, fmt.Sprintf("扫描异常: %v", r))
		}
	}()
	res := portscan.Scan(cfg)
	if _, err := portScanTasks.Complete(taskID, "master", res); err != nil {
		log.Error("保存端口扫描结果失败: ", err)
	}
}

// PortScanStatus 返回任务状态与结果，供前端轮询。
func PortScanStatus(c *ginHelper.GinCtx) {
	// 多探针父任务优先：其子任务 ID 与父任务 ID 不同
	if group, ok := getMultiScanGroup(c.Param("taskId")); ok {
		c.APIOutPut(buildMultiScanStatus(group), "")
		return
	}

	task, ok := portScanTasks.Get(c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}

	mode := "master"
	if task.Monitor != "" {
		mode = "remote"
	}
	c.APIOutPut(&struct {
		TaskID  string           `json:"taskId"`
		Mode    string           `json:"mode"`
		Monitor string           `json:"monitor"`
		Status  string           `json:"status"`
		Error   string           `json:"error"`
		Result  *portscan.Result `json:"result"`
	}{TaskID: task.ID, Mode: mode, Monitor: task.Monitor, Status: task.Status, Error: task.Error, Result: task.Result}, "")
}

// PortScanTaskData 供探针拉取扫描配置（/data 接口）。
func PortScanTaskData(c *ginHelper.GinCtx) {
	task, ok := portScanTasks.Get(c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if task.Status != porttask.StatusPending {
		c.APIOutPutError(nil, "任务已结束")
		return
	}
	c.APIOutPut(task.Config, "")
}

// PortScanTaskResult 探针回传扫描结果（/data 接口）。
func PortScanTaskResult(c *ginHelper.GinCtx) {
	// 与请求器回传保持一致：限制请求体大小，避免超大 JSON 拖垮 master
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 6<<20)

	payload := &struct {
		TaskID  string           `json:"taskId"`
		Monitor string           `json:"monitor"`
		Result  *portscan.Result `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.TaskID == "" || payload.Result == nil {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}

	if _, ok := portScanTasks.Get(payload.TaskID); !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if _, err := portScanTasks.Complete(payload.TaskID, payload.Monitor, payload.Result); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "success")
}
