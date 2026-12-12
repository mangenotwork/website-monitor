// Package stressmodel 压测的数据模型。
// 独立成包是为了让 master 与 monitor 共用同一份结构体：
// master/entity 通过类型别名声明确保 dao、handler 等既有代码不受影响。
package stressmodel

// 压力测试任务与报告状态。
const (
	StressStatusRunning  = "running"
	StressStatusFinished = "finished"
	StressStatusStopped  = "stopped"
	StressStatusError    = "error"
)

// Config 一次压力测试的配置快照。
// 报告里保存整份配置，便于以后回看“当时用什么参数打的”。
type Config struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Header    map[string]string `json:"header"`
	Query     map[string]string `json:"query"`
	BodyType  string            `json:"bodyType"` // none/json/text/xml/x-www-form-urlencoded
	BodyJSON  string            `json:"bodyJson"`
	BodyText  string            `json:"bodyText"`
	BodyForm  map[string]string `json:"bodyForm"` // x-www-form-urlencoded 字段
	TimeoutMs int64             `json:"timeoutMs"`

	Concurrency int   `json:"concurrency"` // 并发 worker 数
	DurationSec int   `json:"durationSec"` // 持续秒数
	RampSec     int   `json:"rampSec"`     // 并发爬坡秒数，0 表示同时启动
	QPS         int   `json:"qps"`         // 全局目标 QPS，0 表示不限
	MaxRequests int64 `json:"maxRequests"` // 总请求数上限，0 表示不限

	ExpectStatus string `json:"expectStatus"` // 成功状态码：2xx / 200 / 200,201,204
	InsecureTLS  bool   `json:"insecureTLS"`  // 是否跳过证书校验（自签测试环境用）
}

// Latency 延迟统计（毫秒）。
type Latency struct {
	MinMs int64   `json:"minMs"`
	MaxMs int64   `json:"maxMs"`
	AvgMs float64 `json:"avgMs"`
	P50Ms int64   `json:"p50Ms"`
	P90Ms int64   `json:"p90Ms"`
	P95Ms int64   `json:"p95Ms"`
	P99Ms int64   `json:"p99Ms"`
}

// Window 时间轴上的一个秒级窗口。
type Window struct {
	Second int     `json:"second"` // 从任务开始算起的第几秒（0 开始）
	Total  int64   `json:"total"`
	OK     int64   `json:"ok"`
	Failed int64   `json:"failed"`
	Errors int64   `json:"errors"`
	AvgMs  float64 `json:"avgMs"`
	MaxMs  int64   `json:"maxMs"`
	RPS    float64 `json:"rps"` // 该窗口的每秒请求数（窗口恒为 1 秒）
}

// ErrorSample 一条压测错误样本；相同错误合并计数，避免报告被大量重复信息撑大。
type ErrorSample struct {
	At     int64  `json:"at"`     // 最近一次发生时间（unix 毫秒）
	Second int    `json:"second"` // 最近一次发生在压测的第几秒
	Type   string `json:"type"`   // 错误分类：timeout/dns/refused/tls/read/...
	Msg    string `json:"msg"`    // 原始错误信息（超长会截断）
	Count  int64  `json:"count"`  // 累计出现次数
}

// Metrics 压测指标快照。
type Metrics struct {
	Total       int64               `json:"total"`
	Success     int64               `json:"success"`
	Failed      int64               `json:"failed"` // 收到响应但状态码不符合预期
	Errors      int64               `json:"errors"` // 连接/超时/TLS 等请求失败
	Bytes       int64               `json:"bytes"`
	RPS         float64             `json:"rps"`
	Latency     Latency             `json:"latency"`
	StatusCodes map[int]int64       `json:"statusCodes"`
	ErrorTypes  map[string]int64    `json:"errorTypes"`
	ErrorLogs   []*ErrorSample      `json:"errorLogs,omitempty"` // 错误明细样本（最多保留若干类）
	Timeline    []*Window           `json:"timeline"`
}

// Progress 运行中的实时快照，也是启动接口的返回值。
type Progress struct {
	JobID     string   `json:"jobId"`
	Status    string   `json:"status"`
	Config    *Config  `json:"config"`
	StartAt   int64    `json:"startAt"` // 毫秒
	EndAt     int64    `json:"endAt"`   // 毫秒，未结束为 0
	ElapsedMs int64    `json:"elapsedMs"`
	RemainMs  int64    `json:"remainMs"`
	Done      bool     `json:"done"`
	Metrics   *Metrics `json:"metrics"`
	Node      string   `json:"node,omitempty"`   // 多探针执行时的来源节点
	Nodes     []string `json:"nodes,omitempty"`  // 参与执行的节点
}

// Run 一次压力测试的完整报告。
type Run struct {
	ID         string   `json:"id"`
	Config     *Config  `json:"config"`
	Status     string   `json:"status"`
	StartAt    int64    `json:"startAt"` // 毫秒
	EndAt      int64    `json:"endAt"`   // 毫秒
	DurationMs int64    `json:"durationMs"`
	Metrics    *Metrics `json:"metrics"`
	Node       string   `json:"node,omitempty"`
	Nodes      []string `json:"nodes,omitempty"`
}

// RunSummary 历史列表用的摘要。
type RunSummary struct {
	ID          string  `json:"id"`
	URL         string  `json:"url"`
	Method      string  `json:"method"`
	Status      string  `json:"status"`
	StartAt     int64   `json:"startAt"`
	DurationMs  int64   `json:"durationMs"`
	Concurrency int     `json:"concurrency"`
	Total       int64   `json:"total"`
	Success     int64   `json:"success"`
	Failed      int64   `json:"failed"`
	Errors      int64   `json:"errors"`
	RPS         float64 `json:"rps"`
	P95Ms       int64   `json:"p95Ms"`
}
