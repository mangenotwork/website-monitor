package handler

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
	"website-monitor/master/stressguard"
	"website-monitor/monitor/stress"
)

const (
	stressMaxConcurrency  = 200
	stressMaxDuration     = 1800 // 30 分钟
	stressMaxQPS          = 1000 // 单机定时器粒度约 1ms，再高只能用并发压，不能精确限速
	stressMaxRequests     = 1_000_000
	stressMaxBodySize     = 1 << 20
	stressMaxURLLen       = 2048
	stressDefaultConc     = 10
	stressDefaultDuration = 30
	stressDefaultTimeout  = 10000
)

var stressMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

var stressBodyTypes = map[string]bool{
	"": true, "none": true, "json": true, "text": true,
	"xml": true, "x-www-form-urlencoded": true,
}

// stressManager 本进程内的压力测试任务管理器。
// 同时最多 2 个任务，结束后回调写入 BoltDB。
var stressManager = stress.NewManager(2)

func init() {
	// 引擎现在由 master 与探针共用（monitor/stress）：
	// master 侧注入 SSRF 校验、版本号，以及压测期间静默监测报警的影响窗口。
	stress.Version = constname.MasterVersion
	stress.ValidateURL = dao.CheckURLAllowed

	stressManager.SetOnStart(func(jobID, targetURL string) func() {
		return stressguard.Begin(jobID, targetURL)
	})
	stressManager.SetOnFinish(func(run *entity.StressTestRun) {
		if err := dao.NewStressTest().RunAdd(run); err != nil {
			log.Error("保存压力测试报告失败: ", err)
		}
	})
}

// stressParam 压测请求参数：配置 + 参与执行的探针列表（多选）。
type stressParam struct {
	entity.StressTestConfig
	Monitors []string `json:"monitors"`
}

// parseStressTestParam 解析并校验压力测试配置。
// 第二个返回值是归一化后的执行节点列表（空表示 master 本机执行）。
func parseStressTestParam(c *ginHelper.GinCtx) (*entity.StressTestConfig, []string, error) {
	param := &stressParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, nil, err
	}
	cfg := &param.StressTestConfig
	monitors := normalizeRunMonitors(param.Monitors)

	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, nil, fmt.Errorf("请求地址不能为空")
	}
	if len(rawURL) > stressMaxURLLen {
		return nil, nil, fmt.Errorf("请求地址过长")
	}
	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, fmt.Errorf("请求地址必须是合法的 http/https URL")
	}
	if u.Fragment != "" {
		return nil, nil, fmt.Errorf("请求地址不要带 Fragment")
	}
	cfg.URL = rawURL

	cfg.Method = strings.ToUpper(strings.TrimSpace(cfg.Method))
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	if !stressMethods[cfg.Method] {
		return nil, nil, fmt.Errorf("不支持的请求方法: %s", cfg.Method)
	}

	header, err := sanitizeAPITestHeader(cfg.Header, "压力测试 Header")
	if err != nil {
		return nil, nil, err
	}
	cfg.Header = header
	query, err := sanitizeAPITestHeader(cfg.Query, "压力测试 Query")
	if err != nil {
		return nil, nil, err
	}
	cfg.Query = query

	cfg.BodyType = strings.ToLower(strings.TrimSpace(cfg.BodyType))
	if !stressBodyTypes[cfg.BodyType] {
		return nil, nil, fmt.Errorf("不支持的请求体类型: %s", cfg.BodyType)
	}
	if len(cfg.BodyJSON) > stressMaxBodySize || len(cfg.BodyText) > stressMaxBodySize {
		return nil, nil, fmt.Errorf("请求体超过 %d 字节", stressMaxBodySize)
	}
	form, err := sanitizeAPITestHeader(cfg.BodyForm, "表单字段")
	if err != nil {
		return nil, nil, err
	}
	cfg.BodyForm = form

	if cfg.Concurrency == 0 {
		cfg.Concurrency = stressDefaultConc
	}
	if cfg.Concurrency < 1 || cfg.Concurrency > stressMaxConcurrency {
		return nil, nil, fmt.Errorf("并发数需在 1-%d 之间", stressMaxConcurrency)
	}

	if cfg.DurationSec == 0 {
		cfg.DurationSec = stressDefaultDuration
	}
	if cfg.DurationSec < 1 || cfg.DurationSec > stressMaxDuration {
		return nil, nil, fmt.Errorf("持续时间需在 1-%d 秒之间", stressMaxDuration)
	}

	if cfg.RampSec < 0 || cfg.RampSec > cfg.DurationSec {
		return nil, nil, fmt.Errorf("爬坡时间需在 0-持续时间 之间")
	}
	if cfg.QPS < 0 || cfg.QPS > stressMaxQPS {
		return nil, nil, fmt.Errorf("目标 QPS 需在 0-%d 之间（0 表示不限）", stressMaxQPS)
	}
	if cfg.MaxRequests < 0 || cfg.MaxRequests > stressMaxRequests {
		return nil, nil, fmt.Errorf("总请求数上限需在 0-%d 之间（0 表示不限）", stressMaxRequests)
	}

	if cfg.TimeoutMs == 0 {
		cfg.TimeoutMs = stressDefaultTimeout
	}
	if cfg.TimeoutMs < 1000 || cfg.TimeoutMs > 60000 {
		return nil, nil, fmt.Errorf("单请求超时需在 1000-60000 ms 之间")
	}

	cfg.ExpectStatus = strings.TrimSpace(cfg.ExpectStatus)
	if cfg.ExpectStatus == "" {
		cfg.ExpectStatus = "2xx"
	}
	if err := validateStressStatusSpec(cfg.ExpectStatus); err != nil {
		return nil, nil, err
	}

	return cfg, monitors, nil
}

// validateStressStatusSpec 校验 2xx / 200 / 200,201,204 这类期望状态码。
func validateStressStatusSpec(spec string) error {
	if len(spec) > 100 {
		return fmt.Errorf("期望状态码过长")
	}
	for _, token := range strings.Split(spec, ",") {
		token = strings.ToLower(strings.TrimSpace(token))
		if token == "" {
			return fmt.Errorf("期望状态码包含空项")
		}
		if len(token) == 3 && strings.HasSuffix(token, "xx") {
			d, err := strconv.Atoi(token[:1])
			if err != nil || d < 1 || d > 5 {
				return fmt.Errorf("期望状态码非法: %s", token)
			}
			continue
		}
		n, err := strconv.Atoi(token)
		if err != nil || n < 100 || n > 599 {
			return fmt.Errorf("期望状态码非法: %s", token)
		}
	}
	return nil
}

// StressTestStart 启动一次压力测试，立即返回任务快照。
// monitors 为空时在 master 本机执行；否则按节点数分摊并发并下发到选中的探针。
func StressTestStart(c *ginHelper.GinCtx) {
	cfg, monitors, err := parseStressTestParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	if len(monitors) > 0 {
		progress, err := startStressRemote(cfg, monitors)
		if err != nil {
			c.APIOutPutError(nil, err.Error())
			return
		}
		c.APIOutPut(progress, "压测已下发到 "+fmt.Sprint(len(monitors))+" 个探针")
		return
	}

	job, err := stressManager.Start(cfg)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(job.Snapshot(), "压力测试已启动")
}

// StressTestStatus 返回任务实时进度；任务已结束但内存里没有时回落到数据库报告。
func StressTestStatus(c *ginHelper.GinCtx) {
	jobID := c.Param("jobId")
	if jobID == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}

	// 多探针任务优先：其节点任务 ID 与父任务 ID 不同
	if progress, ok := stressRemoteStatus(jobID); ok {
		c.APIOutPut(progress, "")
		return
	}

	if job, ok := stressManager.Get(jobID); ok {
		c.APIOutPut(job.Snapshot(), "")
		return
	}

	run, err := dao.NewStressTest().RunGet(jobID)
	if err != nil {
		if err == dao.ISNULL {
			c.APIOutPutError(nil, "任务不存在或已被清理")
			return
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(stressProgressFromRun(run), "")
}

// stressProgressFromRun 把已结束的报告转成前端统一的进度结构。
func stressProgressFromRun(run *entity.StressTestRun) *entity.StressTestProgress {
	return &entity.StressTestProgress{
		JobID:     run.ID,
		Status:    run.Status,
		Config:    run.Config,
		StartAt:   run.StartAt,
		EndAt:     run.EndAt,
		ElapsedMs: run.DurationMs,
		RemainMs:  0,
		Done:      true,
		Metrics:   run.Metrics,
	}
}

// StressTestStop 停止正在运行的压力测试。
func StressTestStop(c *ginHelper.GinCtx) {
	jobID := c.Param("jobId")
	if jobID == "" {
		c.APIOutPutError(nil, "任务 id 为空")
		return
	}
	if stopStressRemote(jobID) {
		c.APIOutPut("已停止", "已请求停止探针上的压测（节点会在本轮结束后返回结果）")
		return
	}
	if !stressManager.Stop(jobID) {
		c.APIOutPutError(nil, "任务不在运行中或已结束")
		return
	}
	c.APIOutPut("已停止", "已请求停止压力测试")
}

// StressTestRunList 返回历史压力测试摘要。
func StressTestRunList(c *ginHelper.GinCtx) {
	limit := c.GetQueryInt("limit")
	if limit <= 0 || limit > 50 {
		limit = 30
	}
	list, err := dao.NewStressTest().RunList(limit)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(list, "")
}

// StressTestRunGet 返回一份完整压力测试报告。
func StressTestRunGet(c *ginHelper.GinCtx) {
	run, err := dao.NewStressTest().RunGet(c.Param("runId"))
	if err != nil {
		if err == dao.ISNULL {
			err = fmt.Errorf("报告不存在")
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(run, "")
}

// StressTestRunDelete 删除一份压力测试报告。
func StressTestRunDelete(c *ginHelper.GinCtx) {
	if err := dao.NewStressTest().RunDelete(c.Param("runId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已删除")
}

// StressTestRunClear 清空全部压力测试报告。
func StressTestRunClear(c *ginHelper.GinCtx) {
	if err := dao.NewStressTest().RunClear(); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已清空")
}

// StressTestMeta 返回前端需要的参数上限与枚举。
type StressTestMeta struct {
	Methods          []string `json:"methods"`
	BodyTypes        []string `json:"bodyTypes"`
	MaxConcurrency   int      `json:"maxConcurrency"`
	MaxDurationSec   int      `json:"maxDurationSec"`
	MaxQPS           int      `json:"maxQPS"`
	MaxRequests      int64    `json:"maxRequests"`
	MaxTimeoutMs     int64    `json:"maxTimeoutMs"`
	DefaultTimeoutMs int64    `json:"defaultTimeoutMs"`
	MaxRunning       int      `json:"maxRunning"`
}

// StressTestMetaInfo 返回压力测试参数限制。
func StressTestMetaInfo(c *ginHelper.GinCtx) {
	c.APIOutPut(&StressTestMeta{
		Methods:          []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		BodyTypes:        []string{"none", "json", "x-www-form-urlencoded", "text", "xml"},
		MaxConcurrency:   stressMaxConcurrency,
		MaxDurationSec:   stressMaxDuration,
		MaxQPS:           stressMaxQPS,
		MaxRequests:      stressMaxRequests,
		MaxTimeoutMs:     60000,
		DefaultTimeoutMs: stressDefaultTimeout,
		MaxRunning:       2,
	}, "")
}
