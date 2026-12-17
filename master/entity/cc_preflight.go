package entity

// CC 预演任务状态。
const (
	CCStatusRunning  = "running"
	CCStatusFinished = "finished"
	CCStatusStopped  = "stopped"
	CCStatusError    = "error"
)

// CCPreflightConfig 一次 CC 预演的配置快照。
// 强度被刻意限制在“预演”范围（低并发、短时长、低 QPS），不是攻击工具。
type CCPreflightConfig struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Header    map[string]string `json:"header"`
	Query     map[string]string `json:"query"`
	BodyType  string            `json:"bodyType"` // none/json/text/x-www-form-urlencoded
	BodyJSON  string            `json:"bodyJson"`
	BodyText  string            `json:"bodyText"`
	BodyForm  map[string]string `json:"bodyForm"`
	TimeoutMs int64             `json:"timeoutMs"`

	Concurrency int   `json:"concurrency"`
	DurationSec int   `json:"durationSec"`
	RampSec     int   `json:"rampSec"`
	QPS         int   `json:"qps"`
	MaxRequests int64 `json:"maxRequests"`

	InsecureTLS   bool `json:"insecureTLS"`
	RandomUA      bool `json:"randomUA"`
	RandomReferer bool `json:"randomReferer"`
	CacheBuster   bool `json:"cacheBuster"`
	SpoofXFF      bool `json:"spoofXFF"` // 仅使用 TEST-NET 文档地址，不伪造真实 IP

	StopOnBlock      bool `json:"stopOnBlock"`
	BlockConsecutive int  `json:"blockConsecutive"`
}

// CCPreflightLatency 延迟统计（毫秒）。
type CCPreflightLatency struct {
	MinMs int64   `json:"minMs"`
	MaxMs int64   `json:"maxMs"`
	AvgMs float64 `json:"avgMs"`
	P50Ms int64   `json:"p50Ms"`
	P90Ms int64   `json:"p90Ms"`
	P95Ms int64   `json:"p95Ms"`
	P99Ms int64   `json:"p99Ms"`
}

// CCPreflightWindow 时间轴上的秒级窗口。
type CCPreflightWindow struct {
	Second  int     `json:"second"`
	Total   int64   `json:"total"`
	Success int64   `json:"success"`
	Blocked int64   `json:"blocked"`
	Errors  int64   `json:"errors"`
	AvgMs   float64 `json:"avgMs"`
	MaxMs   int64   `json:"maxMs"`
	RPS     float64 `json:"rps"`
}

// CCPreflightMetrics 预演指标。
type CCPreflightMetrics struct {
	Total   int64   `json:"total"`
	Success int64   `json:"success"`
	Blocked int64   `json:"blocked"`
	Errors  int64   `json:"errors"`
	Bytes   int64   `json:"bytes"`
	RPS     float64 `json:"rps"`

	Latency     CCPreflightLatency   `json:"latency"`
	StatusCodes map[int]int64        `json:"statusCodes"`
	ErrorTypes  map[string]int64     `json:"errorTypes"`
	Timeline    []*CCPreflightWindow `json:"timeline"`

	FirstBlockSecond int     `json:"firstBlockSecond"`
	FirstBlockAt     int64   `json:"firstBlockAt"`
	BlockRate        float64 `json:"blockRate"`
	StopReason       string  `json:"stopReason,omitempty"`
	Verdict          string  `json:"verdict"`
}

// CCPreflightProgress 实时进度（启动/轮询返回）。
type CCPreflightProgress struct {
	JobID      string              `json:"jobId"`
	Status     string              `json:"status"`
	Config     *CCPreflightConfig  `json:"config"`
	StartAt    int64               `json:"startAt"`
	EndAt      int64               `json:"endAt"`
	ElapsedMs  int64               `json:"elapsedMs"`
	RemainMs   int64               `json:"remainMs"`
	Done       bool                `json:"done"`
	Metrics    *CCPreflightMetrics `json:"metrics"`
	StopReason string              `json:"stopReason,omitempty"`
}

// CCPreflightRun 一次预演的完整报告。
type CCPreflightRun struct {
	ID         string              `json:"id"`
	Config     *CCPreflightConfig  `json:"config"`
	Status     string              `json:"status"`
	StartAt    int64               `json:"startAt"`
	EndAt      int64               `json:"endAt"`
	DurationMs int64               `json:"durationMs"`
	Metrics    *CCPreflightMetrics `json:"metrics"`
}

// CCPreflightSummary 历史列表摘要。
type CCPreflightSummary struct {
	ID               string  `json:"id"`
	URL              string  `json:"url"`
	Method           string  `json:"method"`
	Status           string  `json:"status"`
	StartAt          int64   `json:"startAt"`
	DurationMs       int64   `json:"durationMs"`
	Concurrency      int     `json:"concurrency"`
	QPS              int     `json:"qps"`
	Total            int64   `json:"total"`
	Success          int64   `json:"success"`
	Blocked          int64   `json:"blocked"`
	Errors           int64   `json:"errors"`
	RPS              float64 `json:"rps"`
	P95Ms            int64   `json:"p95Ms"`
	FirstBlockSecond int     `json:"firstBlockSecond"`
	Verdict          string  `json:"verdict"`
}
