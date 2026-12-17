package handler

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/ccpreflight"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
	"website-monitor/master/stressguard"
)

// ccManager 本进程内的 CC 预演任务管理器（最多 2 个）。
var ccManager = ccpreflight.NewManager()

func init() {
	ccManager.SetOnStart(func(id, targetURL string) func() {
		return stressguard.Begin(id, targetURL)
	})
	ccManager.SetOnFinish(func(run *entity.CCPreflightRun) {
		if err := dao.NewCCPreflight().Save(run); err != nil {
			log.Error("保存 CC 预演报告失败: ", err)
		}
	})
}

const (
	ccMaxConcurrency  = 20
	ccMaxDuration     = 60
	ccMaxQPS          = 100
	ccMaxRequests     = 10000
	ccMaxBody         = 32 << 10
	ccDefaultConc     = 5
	ccDefaultDuration = 10
	ccDefaultQPS      = 20
	ccDefaultTimeout  = 5000
)

// CCPreflightParam 启动参数。
type CCPreflightParam struct {
	entity.CCPreflightConfig
	ConfirmAuthorized bool `json:"confirmAuthorized"`
}

// CCPreflightMeta 前端元信息与上限。
type CCPreflightMeta struct {
	Methods            []string `json:"methods"`
	BodyTypes          []string `json:"bodyTypes"`
	MaxConcurrency     int      `json:"maxConcurrency"`
	MaxDurationSec     int      `json:"maxDurationSec"`
	MinDurationSec     int      `json:"minDurationSec"`
	MaxQPS             int      `json:"maxQPS"`
	MaxRequests        int64    `json:"maxRequests"`
	MaxTimeoutMs       int64    `json:"maxTimeoutMs"`
	DefaultTimeoutMs   int64    `json:"defaultTimeoutMs"`
	DefaultConcurrency int      `json:"defaultConcurrency"`
	DefaultDurationSec int      `json:"defaultDurationSec"`
	DefaultQPS         int      `json:"defaultQPS"`
	MaxRunning         int      `json:"maxRunning"`
	Disclaimer         string   `json:"disclaimer"`
}

// CCPreflightMetaInfo 返回参数上限与说明。
func CCPreflightMetaInfo(c *ginHelper.GinCtx) {
	c.APIOutPut(&CCPreflightMeta{
		Methods:            []string{"GET", "POST"},
		BodyTypes:          []string{"none", "json", "text", "x-www-form-urlencoded"},
		MaxConcurrency:     ccMaxConcurrency,
		MaxDurationSec:     ccMaxDuration,
		MinDurationSec:     5,
		MaxQPS:             ccMaxQPS,
		MaxRequests:        ccMaxRequests,
		MaxTimeoutMs:       15000,
		DefaultTimeoutMs:   ccDefaultTimeout,
		DefaultConcurrency: ccDefaultConc,
		DefaultDurationSec: ccDefaultDuration,
		DefaultQPS:         ccDefaultQPS,
		MaxRunning:         2,
		Disclaimer:         "仅用于已获授权的站点做防护预演：低强度、短时长、达到拦截阈值自动停止；不是攻击工具，不用于压垮目标。",
	}, "")
}

func parseCCParam(c *ginHelper.GinCtx) (*entity.CCPreflightConfig, error) {
	param := &CCPreflightParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, err
	}
	if !param.ConfirmAuthorized {
		return nil, fmt.Errorf("请先确认已获得目标站点授权")
	}
	cfg := &param.CCPreflightConfig

	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, fmt.Errorf("目标 URL 不能为空")
	}
	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("目标必须是合法的 http/https URL")
	}
	if u.Fragment != "" {
		return nil, fmt.Errorf("目标 URL 不要带 Fragment")
	}
	if err := dao.CheckURLAllowed(rawURL); err != nil {
		return nil, err
	}
	cfg.URL = rawURL

	cfg.Method = strings.ToUpper(strings.TrimSpace(cfg.Method))
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	if cfg.Method != "GET" && cfg.Method != "POST" {
		return nil, fmt.Errorf("方法仅支持 GET/POST")
	}

	header, err := sanitizeAPITestHeader(cfg.Header, "CC 预演 Header")
	if err != nil {
		return nil, err
	}
	cfg.Header = header
	query, err := sanitizeAPITestHeader(cfg.Query, "CC 预演 Query")
	if err != nil {
		return nil, err
	}
	cfg.Query = query

	cfg.BodyType = strings.ToLower(strings.TrimSpace(cfg.BodyType))
	switch cfg.BodyType {
	case "", "none":
		cfg.BodyType = "none"
	case "json", "text", "x-www-form-urlencoded":
	default:
		return nil, fmt.Errorf("仅支持 none/json/text/x-www-form-urlencoded 请求体")
	}
	if len(cfg.BodyJSON) > ccMaxBody || len(cfg.BodyText) > ccMaxBody {
		return nil, fmt.Errorf("请求体超过 %d 字节", ccMaxBody)
	}
	form, err := sanitizeAPITestHeader(cfg.BodyForm, "CC 预演 Body 表单")
	if err != nil {
		return nil, err
	}
	cfg.BodyForm = form

	if cfg.Concurrency == 0 {
		cfg.Concurrency = ccDefaultConc
	}
	if cfg.Concurrency < 1 || cfg.Concurrency > ccMaxConcurrency {
		return nil, fmt.Errorf("并发需在 1-%d", ccMaxConcurrency)
	}
	if cfg.DurationSec == 0 {
		cfg.DurationSec = ccDefaultDuration
	}
	if cfg.DurationSec < 5 || cfg.DurationSec > ccMaxDuration {
		return nil, fmt.Errorf("持续时间需在 5-%d 秒", ccMaxDuration)
	}
	if cfg.RampSec < 0 || cfg.RampSec > cfg.DurationSec {
		return nil, fmt.Errorf("爬坡需在 0-持续时间")
	}
	if cfg.QPS == 0 {
		cfg.QPS = ccDefaultQPS
	}
	if cfg.QPS < 1 || cfg.QPS > ccMaxQPS {
		return nil, fmt.Errorf("QPS 需在 1-%d", ccMaxQPS)
	}
	if cfg.MaxRequests < 0 || cfg.MaxRequests > ccMaxRequests {
		return nil, fmt.Errorf("总请求上限需在 0-%d", ccMaxRequests)
	}
	if cfg.TimeoutMs == 0 {
		cfg.TimeoutMs = ccDefaultTimeout
	}
	if cfg.TimeoutMs < 1000 || cfg.TimeoutMs > 15000 {
		return nil, fmt.Errorf("单请求超时需在 1000-15000ms")
	}
	if cfg.BlockConsecutive == 0 {
		cfg.BlockConsecutive = 5
	}
	if cfg.BlockConsecutive < 3 || cfg.BlockConsecutive > 20 {
		return nil, fmt.Errorf("拦截连续次数需在 3-20")
	}

	// 安全兜底：无论前端传什么，都启用自动停止；预演的目标是观察防护，不是压垮目标。
	cfg.StopOnBlock = true
	return cfg, nil
}

// CCPreflightStart 启动一次 CC 预演。
func CCPreflightStart(c *ginHelper.GinCtx) {
	cfg, err := parseCCParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	task, err := ccManager.Start(cfg)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(map[string]any{
		"jobId":  task.ID,
		"status": task.Status,
		"config": cfg,
		"note":   "已启动低强度预演；触发拦截会自动停止",
	}, "CC 预演已启动")
}

// CCPreflightStatus 返回实时进度；内存没有时回落历史报告。
func CCPreflightStatus(c *ginHelper.GinCtx) {
	jobID := strings.TrimSpace(c.Param("jobId"))
	if jobID == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	if progress, ok := ccManager.Get(jobID); ok {
		c.APIOutPut(progress, "")
		return
	}
	run, err := dao.NewCCPreflight().Get(jobID)
	if err != nil {
		c.APIOutPutError(nil, "任务不存在或已被清理")
		return
	}
	c.APIOutPut(ccProgressFromRun(run), "")
}

func ccProgressFromRun(run *entity.CCPreflightRun) *entity.CCPreflightProgress {
	return &entity.CCPreflightProgress{
		JobID:     run.ID,
		Status:    run.Status,
		Config:    run.Config,
		StartAt:   run.StartAt,
		EndAt:     run.EndAt,
		ElapsedMs: run.DurationMs,
		Done:      true,
		Metrics:   run.Metrics,
	}
}

// CCPreflightStop 手动停止预演。
func CCPreflightStop(c *ginHelper.GinCtx) {
	jobID := strings.TrimSpace(c.Param("jobId"))
	if jobID == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	if !ccManager.Stop(jobID) {
		c.APIOutPutError(nil, "任务不在运行中或已结束")
		return
	}
	c.APIOutPut("已停止", "已请求停止 CC 预演")
}

// CCPreflightRunList 历史摘要。
func CCPreflightRunList(c *ginHelper.GinCtx) {
	limit := c.GetQueryInt("limit")
	if limit <= 0 || limit > 50 {
		limit = 30
	}
	list, err := dao.NewCCPreflight().List(limit)
	if err != nil {
		c.APIOutPutError(err, err.Error())
		return
	}
	c.APIOutPut(list, "")
}

// CCPreflightRunGet 完整报告。
func CCPreflightRunGet(c *ginHelper.GinCtx) {
	run, err := dao.NewCCPreflight().Get(c.Param("runId"))
	if err != nil {
		c.APIOutPutError(nil, "报告不存在")
		return
	}
	c.APIOutPut(run, "")
}

// CCPreflightRunDelete 删除报告。
func CCPreflightRunDelete(c *ginHelper.GinCtx) {
	if err := dao.NewCCPreflight().Delete(c.Param("runId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已删除")
}

// CCPreflightRunClear 清空报告。
func CCPreflightRunClear(c *ginHelper.GinCtx) {
	if err := dao.NewCCPreflight().Clear(); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已清空")
}

// CCPreflightPage 渲染 CC 预演页。
func CCPreflightPage(c *gin.Context) {
	c.HTML(200, "test_cc.html", ginH(gin.H{"nav": "cc-preflight"}))
}
