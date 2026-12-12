package handler

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/scantask"
	"website-monitor/monitor/wwwscan"
)

// wwwScanTasks WWW 服务扫描任务（本机/指定探针）。
var wwwScanTasks = scantask.NewManager()

// WwwScanParam WWW 服务扫描请求参数。
type WwwScanParam struct {
	Host           string `json:"host"`
	Ports          string `json:"ports"`
	Path           string `json:"path"`
	TimeoutMs      int64  `json:"timeoutMs"`
	Concurrency    int    `json:"concurrency"`
	FollowRedirect bool   `json:"followRedirect"`
	Monitor        string `json:"monitor"`
}

// parseWwwScanParam 校验 WWW 服务扫描参数。
func parseWwwScanParam(c *ginHelper.GinCtx) (*wwwscan.Config, string, error) {
	param := &WwwScanParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, "", err
	}

	host, err := wwwscan.NormalizeHost(param.Host)
	if err != nil {
		return nil, "", err
	}

	// 与端口扫描一致：Web 服务识别是网络诊断能力，不套用 SSRF 限制。
	if len(param.Ports) > 0 {
		if _, err := wwwscan.ParsePorts(param.Ports); err != nil {
			return nil, "", err
		}
	}
	ports := wwwscan.DefaultPorts
	if spec := strings.TrimSpace(param.Ports); spec != "" {
		parsed, err := wwwscan.ParsePorts(spec)
		if err != nil {
			return nil, "", err
		}
		if len(parsed) > wwwscan.MaxPorts {
			return nil, "", fmt.Errorf("端口数量需在 1-%d 之间", wwwscan.MaxPorts)
		}
		ports = parsed
	}

	path := strings.TrimSpace(param.Path)
	if len(path) > 512 {
		return nil, "", fmt.Errorf("请求路径过长")
	}
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	if param.TimeoutMs == 0 {
		param.TimeoutMs = wwwscan.DefaultTimeoutMs
	}
	if param.TimeoutMs < wwwscan.MinTimeoutMs || param.TimeoutMs > wwwscan.MaxTimeoutMs {
		return nil, "", fmt.Errorf("单端口超时需在 %d-%d ms 之间", wwwscan.MinTimeoutMs, wwwscan.MaxTimeoutMs)
	}

	if param.Concurrency == 0 {
		param.Concurrency = wwwscan.DefaultConcurrency
	}
	if param.Concurrency < 1 || param.Concurrency > wwwscan.MaxConcurrency {
		return nil, "", fmt.Errorf("并发需在 1-%d 之间", wwwscan.MaxConcurrency)
	}

	cfg := &wwwscan.Config{
		Host:           host,
		Ports:          ports,
		Path:           path,
		TimeoutMs:      param.TimeoutMs,
		Concurrency:    param.Concurrency,
		FollowRedirect: param.FollowRedirect,
	}
	monitor := strings.TrimSpace(param.Monitor)
	if monitor == "master" {
		monitor = ""
	}
	return cfg, monitor, nil
}

// wwwScanTTL 任务 TTL：按最坏耗时放宽。
func wwwScanTTL(cfg *wwwscan.Config) time.Duration {
	ttl := time.Duration(wwwscan.EstimateWorstMs(cfg))*time.Millisecond + time.Minute
	if ttl < 2*time.Minute {
		ttl = 2 * time.Minute
	}
	return ttl
}

// WwwScanStart 启动 WWW 服务扫描：monitor 为空在本机执行，否则下发到指定探针。
func WwwScanStart(c *ginHelper.GinCtx) {
	cfg, monitor, err := parseWwwScanParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	warning := ""
	if est := wwwscan.EstimateWorstMs(cfg); est > 60000 {
		warning = fmt.Sprintf("端口较多，预计最坏耗时约 %d 秒；可提高并发或缩短单端口超时", est/1000)
	}

	if monitor == "" {
		task := wwwScanTasks.Create(scantask.KindWWW, "", cfg, wwwScanTTL(cfg))
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error("WWW 服务扫描异常: ", r)
					wwwScanTasks.Fail(task.ID, fmt.Sprintf("扫描异常: %v", r))
				}
			}()
			res := wwwscan.Scan(cfg)
			if _, err := wwwScanTasks.Complete(task.ID, "master", res); err != nil {
				log.Error("保存 WWW 服务扫描结果失败: ", err)
			}
		}()

		c.APIOutPut(map[string]any{
			"taskId":  task.ID,
			"mode":    "master",
			"monitor": "",
			"status":  scantask.StatusPending,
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

	task := wwwScanTasks.Create(scantask.KindWWW, monitor, cfg, wwwScanTTL(cfg))
	if _, err := dao.Servers.Notice(monitor, constname.NoticeWwwScanLabel, []byte(task.ID),
		dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
		wwwScanTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		c.APIOutPutError(nil, "通知探针失败: "+err.Error())
		return
	}

	c.APIOutPut(map[string]any{
		"taskId":  task.ID,
		"mode":    "remote",
		"monitor": monitor,
		"status":  scantask.StatusPending,
		"warning": warning,
	}, "扫描已下发到探针")
}

// WwwScanStatus 返回任务状态与结果，供前端轮询。
func WwwScanStatus(c *ginHelper.GinCtx) {
	task, ok := wwwScanTasks.GetByKind(scantask.KindWWW, c.Param("taskId"))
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
		Result  *wwwscan.Result `json:"result"`
	}{TaskID: task.ID, Mode: mode, Monitor: task.Monitor, Status: task.Status, Error: task.Error,
		Result: wwwResult(task)}, "")
}

// wwwResult 只在任务完成时返回结果。
func wwwResult(task *scantask.Task) *wwwscan.Result {
	if task == nil || task.Status != scantask.StatusDone {
		return nil
	}
	if res, ok := task.Result.(*wwwscan.Result); ok {
		return res
	}
	return nil
}

// WwwScanTaskData 供探针拉取扫描配置（/data 接口）。
func WwwScanTaskData(c *ginHelper.GinCtx) {
	task, ok := wwwScanTasks.GetByKind(scantask.KindWWW, c.Param("taskId"))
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

// WwwScanTaskResult 探针回传扫描结果（/data 接口）。
func WwwScanTaskResult(c *ginHelper.GinCtx) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)

	payload := &struct {
		TaskID  string          `json:"taskId"`
		Monitor string          `json:"monitor"`
		Result  *wwwscan.Result `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.TaskID == "" || payload.Result == nil {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}
	if _, ok := wwwScanTasks.GetByKind(scantask.KindWWW, payload.TaskID); !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if _, err := wwwScanTasks.Complete(payload.TaskID, payload.Monitor, payload.Result); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "success")
}
