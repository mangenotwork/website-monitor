package handler

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/scantask"
	"website-monitor/monitor/icmpscan"
)

// icmpTasks ICMP 扫描任务（本机/指定探针）。
var icmpTasks = scantask.NewManager()

// IcmpScanParam ICMP 扫描请求参数。
type IcmpScanParam struct {
	Target      string `json:"target"`
	TimeoutMs   int64  `json:"timeoutMs"`
	Count       int    `json:"count"`
	Concurrency int    `json:"concurrency"`
	Monitor     string `json:"monitor"` // 空表示 master 本机
}

// parseIcmpScanParam 校验 ICMP 扫描参数。
func parseIcmpScanParam(c *ginHelper.GinCtx) (*icmpscan.Config, string, error) {
	param := &IcmpScanParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, "", err
	}

	target := strings.TrimSpace(param.Target)
	if target == "" {
		return nil, "", fmt.Errorf("目标不能为空")
	}
	if len(target) > 4096 {
		return nil, "", fmt.Errorf("目标列表过长")
	}

	// ICMP 扫描是网络诊断工具，和端口扫描一样不套用 SSRF 策略：
	// 内网/回环地址本来就是它的主要使用场景。
	if _, err := icmpscan.ParseTargets(target); err != nil {
		return nil, "", err
	}

	if param.TimeoutMs == 0 {
		param.TimeoutMs = icmpscan.DefaultTimeoutMs
	}
	if param.TimeoutMs < icmpscan.MinTimeoutMs || param.TimeoutMs > icmpscan.MaxTimeoutMs {
		return nil, "", fmt.Errorf("单目标超时需在 %d-%d ms 之间", icmpscan.MinTimeoutMs, icmpscan.MaxTimeoutMs)
	}

	if param.Count == 0 {
		param.Count = icmpscan.DefaultCount
	}
	if param.Count < 1 || param.Count > icmpscan.MaxCount {
		return nil, "", fmt.Errorf("探测次数需在 1-%d 之间", icmpscan.MaxCount)
	}

	if param.Concurrency == 0 {
		param.Concurrency = icmpscan.DefaultConcurrency
	}
	if param.Concurrency < 1 || param.Concurrency > icmpscan.MaxConcurrency {
		return nil, "", fmt.Errorf("并发需在 1-%d 之间", icmpscan.MaxConcurrency)
	}

	cfg := &icmpscan.Config{
		Target:      target,
		TimeoutMs:   param.TimeoutMs,
		Count:       param.Count,
		Concurrency: param.Concurrency,
	}
	monitor := strings.TrimSpace(param.Monitor)
	if monitor == "master" {
		monitor = ""
	}
	return cfg, monitor, nil
}

// icmpScanTTL 任务 TTL：按最坏耗时放宽。
func icmpScanTTL(cfg *icmpscan.Config) time.Duration {
	ttl := time.Duration(icmpscan.EstimateWorstMs(cfg))*time.Millisecond + time.Minute
	if ttl < 2*time.Minute {
		ttl = 2 * time.Minute
	}
	return ttl
}

// IcmpScanStart 启动 ICMP 扫描：monitor 为空在本机执行，否则下发到指定探针。
func IcmpScanStart(c *ginHelper.GinCtx) {
	cfg, monitor, err := parseIcmpScanParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	warning := ""
	if icmpscan.EstimateWorstMs(cfg) > 120000 {
		warning = fmt.Sprintf("目标较多，预计最坏耗时约 %d 秒；可提高并发或减少探测次数",
			icmpscan.EstimateWorstMs(cfg)/1000)
	}

	if monitor == "" {
		task := icmpTasks.Create(scantask.KindIcmp, "", cfg, icmpScanTTL(cfg))
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error("ICMP 扫描异常: ", r)
					icmpTasks.Fail(task.ID, fmt.Sprintf("扫描异常: %v", r))
				}
			}()
			res := icmpscan.Scan(cfg)
			if _, err := icmpTasks.Complete(task.ID, "master", res); err != nil {
				log.Error("保存 ICMP 扫描结果失败: ", err)
			}
		}()

		c.APIOutPut(map[string]any{
			"taskId":  task.ID,
			"mode":    "master",
			"monitor": "",
			"status":  scantask.StatusPending,
			"note":    icmpscan.PermissionHint(),
			"warning": warning,
		}, "扫描已开始")
		return
	}

	if !requesterMonitorOnline(monitor) {
		c.APIOutPutError(nil, fmt.Sprintf("探针 %s 不在线", monitor))
		return
	}
	if dao.Servers == nil {
		c.APIOutPutError(nil, "探针通道未初始化")
		return
	}

	task := icmpTasks.Create(scantask.KindIcmp, monitor, cfg, icmpScanTTL(cfg))
	if _, err := dao.Servers.Notice(monitor, constname.NoticeIcmpScanLabel, []byte(task.ID),
		dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
		icmpTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		c.APIOutPutError(nil, "通知探针失败: "+err.Error())
		return
	}

	c.APIOutPut(map[string]any{
		"taskId":  task.ID,
		"mode":    "remote",
		"monitor": monitor,
		"status":  scantask.StatusPending,
		"note":    icmpscan.PermissionHint(),
		"warning": warning,
	}, "扫描已下发到探针")
}

// IcmpScanStatus 返回任务状态与结果，供前端轮询。
func IcmpScanStatus(c *ginHelper.GinCtx) {
	task, ok := icmpTasks.GetByKind(scantask.KindIcmp, c.Param("taskId"))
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
		Result  *icmpscan.Result `json:"result"`
	}{TaskID: task.ID, Mode: mode, Monitor: task.Monitor, Status: task.Status, Error: task.Error,
		Result: icmpResult(task)}, "")
}

// icmpResult 只在任务完成时返回结果，避免前端拿到半成品。
func icmpResult(task *scantask.Task) *icmpscan.Result {
	if task == nil || task.Status != scantask.StatusDone {
		return nil
	}
	if res, ok := task.Result.(*icmpscan.Result); ok {
		return res
	}
	return nil
}

// IcmpScanTaskData 供探针拉取扫描配置（/data 接口）。
func IcmpScanTaskData(c *ginHelper.GinCtx) {
	task, ok := icmpTasks.GetByKind(scantask.KindIcmp, c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if task.Status != scantask.StatusPending {
		c.APIOutPutError(nil, "任务已结束")
		return
	}
	c.APIOutPut(task.Config, "")
}

// IcmpScanTaskResult 探针回传扫描结果（/data 接口）。
func IcmpScanTaskResult(c *ginHelper.GinCtx) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)

	payload := &struct {
		TaskID  string           `json:"taskId"`
		Monitor string           `json:"monitor"`
		Result  *icmpscan.Result `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.TaskID == "" || payload.Result == nil {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}
	if _, ok := icmpTasks.GetByKind(scantask.KindIcmp, payload.TaskID); !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if _, err := icmpTasks.Complete(payload.TaskID, payload.Monitor, payload.Result); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "success")
}

// icmpTargetHint 供前端提示当前目标展开后的地址数量（无法解析时返回空串）。
func icmpTargetHint(target string) string {
	targets, err := icmpscan.ParseTargets(target)
	if err != nil {
		return ""
	}
	// 只统计可解析的 IP
	ips := 0
	for _, t := range targets {
		if t.IP != nil {
			ips++
		}
	}
	var example string
	for _, t := range targets {
		if t.IP != nil && net.ParseIP(t.IP.String()) != nil {
			example = t.IP.String()
			break
		}
	}
	if example == "" {
		return fmt.Sprintf("共 %d 个目标", len(targets))
	}
	return fmt.Sprintf("共 %d 个地址，首个 %s", ips, example)
}
