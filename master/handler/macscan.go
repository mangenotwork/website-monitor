package handler

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/mactask"
	"website-monitor/monitor/macscan"
)

const macScanMaxEstimateMs = 120000 // MAC 扫描最坏耗时上限 2 分钟

// MacScanParam MAC 地址扫描请求参数。
type MacScanParam struct {
	Target      string `json:"target"` // CIDR 或 IPv4
	TimeoutMs   int64  `json:"timeoutMs"`
	Concurrency int    `json:"concurrency"`
	Monitor     string `json:"monitor"` // 空表示 master 本机
}

// macScanTasks 本机/探针 MAC 扫描任务的内存状态。
var macScanTasks = mactask.NewManager()

// parseMacScanParam 校验目标与参数；局域网范围由执行节点（本机/探针）在扫描时校验。
func parseMacScanParam(c *ginHelper.GinCtx) (*MacScanParam, error) {
	param := &MacScanParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, err
	}

	target := strings.TrimSpace(param.Target)
	if target == "" {
		return nil, fmt.Errorf("目标网段不能为空")
	}
	if _, _, err := macscan.ParseTarget(target); err != nil {
		return nil, err
	}
	param.Target = target
	if param.TimeoutMs == 0 {
		param.TimeoutMs = macscan.DefaultTimeoutMs
	}
	if param.TimeoutMs < macscan.MinTimeoutMs || param.TimeoutMs > macscan.MaxTimeoutMs {
		return nil, fmt.Errorf("单地址超时需在 %d-%d ms 之间", macscan.MinTimeoutMs, macscan.MaxTimeoutMs)
	}

	if param.Concurrency == 0 {
		param.Concurrency = macscan.DefaultConcurrency
	}
	if param.Concurrency < 1 || param.Concurrency > macscan.MaxConcurrency {
		return nil, fmt.Errorf("并发需在 1-%d 之间", macscan.MaxConcurrency)
	}

	if estimate := macscan.EstimateWorstMs(&macscan.Config{
		Target: param.Target, TimeoutMs: param.TimeoutMs, Concurrency: param.Concurrency,
	}); estimate > macScanMaxEstimateMs {
		return nil, fmt.Errorf("预计最坏耗时 %d 秒，请缩小网段或提高并发", estimate/1000)
	}

	param.Monitor = strings.TrimSpace(param.Monitor)
	return param, nil
}

// MacScanStart 启动一次 MAC 地址扫描：monitor 为空在本机执行，否则下发到指定探针。
func MacScanStart(c *ginHelper.GinCtx) {
	param, err := parseMacScanParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	cfg := &macscan.Config{Target: param.Target, TimeoutMs: param.TimeoutMs, Concurrency: param.Concurrency}

	if param.Monitor == "" {
		task := macScanTasks.Create("", cfg)
		go runMacScanLocal(task.ID, cfg)
		c.APIOutPut(map[string]any{"taskId": task.ID, "mode": "master", "monitor": "", "status": mactask.StatusPending}, "扫描已开始")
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

	task := macScanTasks.Create(param.Monitor, cfg)
	if _, err := dao.Servers.Notice(param.Monitor, constname.NoticeMacScanLabel, []byte(task.ID),
		dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
		macScanTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		c.APIOutPutError(nil, "通知探针失败: "+err.Error())
		return
	}

	c.APIOutPut(map[string]any{"taskId": task.ID, "mode": "remote", "monitor": param.Monitor, "status": mactask.StatusPending}, "扫描已下发到探针")
}

// runMacScanLocal 在 master 本机执行扫描。
func runMacScanLocal(taskID string, cfg *macscan.Config) {
	defer func() {
		if r := recover(); r != nil {
			log.Error("MAC 扫描异常: ", r)
			macScanTasks.Fail(taskID, fmt.Sprintf("扫描异常: %v", r))
		}
	}()
	res := macscan.Scan(cfg)
	if _, err := macScanTasks.Complete(taskID, "master", res); err != nil {
		log.Error("保存 MAC 扫描结果失败: ", err)
	}
}

// MacScanStatus 返回任务状态与结果。
func MacScanStatus(c *ginHelper.GinCtx) {
	task, ok := macScanTasks.Get(c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	mode := "master"
	if task.Monitor != "" {
		mode = "remote"
	}
	c.APIOutPut(&struct {
		TaskID  string          `json:"taskId"`
		Mode    string          `json:"mode"`
		Monitor string          `json:"monitor"`
		Status  string          `json:"status"`
		Error   string          `json:"error"`
		Result  *macscan.Result `json:"result"`
	}{TaskID: task.ID, Mode: mode, Monitor: task.Monitor, Status: task.Status, Error: task.Error, Result: task.Result}, "")
}

// MacScanTaskData 供探针拉取扫描配置（/data 接口）。
func MacScanTaskData(c *ginHelper.GinCtx) {
	task, ok := macScanTasks.Get(c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if task.Status != mactask.StatusPending {
		c.APIOutPutError(nil, "任务已结束")
		return
	}
	c.APIOutPut(task.Config, "")
}

// MacScanTaskResult 探针回传扫描结果（/data 接口）。
func MacScanTaskResult(c *ginHelper.GinCtx) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 6<<20)

	payload := &struct {
		TaskID  string          `json:"taskId"`
		Monitor string          `json:"monitor"`
		Result  *macscan.Result `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.TaskID == "" || payload.Result == nil {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}
	if _, ok := macScanTasks.Get(payload.TaskID); !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if _, err := macScanTasks.Complete(payload.TaskID, payload.Monitor, payload.Result); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "success")
}
