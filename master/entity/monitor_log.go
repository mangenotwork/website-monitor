package entity

// MonitorLog 监测日志
type MonitorLog struct {
	LogType         string // Info  Alert Error
	Time            string //
	HostId          string //
	Host            string //
	UriType         string // 监测的URI类型 Health:根URI,健康URI  Random:随机URI  Point:监测点URI
	Uri             string // URI
	UriCode         int    // URI响应码
	UriMs           int64  // URI响应时间
	ContrastUri     string // 对照组URI
	ContrastUriCode int    // 对照组URI响应码
	ContrastUriMs   int64  // 对照组URI响应时间
	Ping            string //
	PingMs          int64  //
	Msg             string //
	AlertType       string //
	MonitorName     string // 监测器名称
	MonitorIP       string // 监测器 ip地域信息
	MonitorAddr     string //
	Metrics         string // 请求耗时分解 JSON（DNS/TCP/TLS/TTFB/总耗时/证书等）
	ClientIP        string //

	// 探针上报的规范化时间：TimeUnix 是 UTC Unix 秒，TZOffset 是探针本地时区相对 UTC 的分钟数。
	// 老探针/老日志没有这两个字段时为 0；Time 字段始终保留（master 归一化后的本地时间字符串）。
	TimeUnix int64 `json:"timeUnix,omitempty"`
	TZOffset int   `json:"tzOffset,omitempty"`

	// 降噪相关：本次报警的连续确认次数与抖动重复次数（内存态，不写进管道日志行）
	ConfirmCount int
	RepeatCount  int

	// 正文关键词命中（由 metrics 里的 keyword 字段解出）
	Keyword        string
	KeywordSnippet string
}

// RequestMetrics 与探针上报的 metrics JSON 对应
type RequestMetrics struct {
	DNSMs      int64  `json:"dnsMs"`
	ConnectMs  int64  `json:"connectMs"`
	TLSMs      int64  `json:"tlsMs"`
	TTFBMs     int64  `json:"ttfbMs"`
	TotalMs    int64  `json:"totalMs"`
	Size       int64  `json:"size"`
	Redirects  int    `json:"redirects"`
	CertDays   int    `json:"certDays"`
	TLSVersion string `json:"tlsVersion"`
	Proto      string `json:"proto"`
	ErrorKind  string `json:"errorKind,omitempty"`
	// Keyword 正文关键词命中信息，跟着 metrics 一起上报（老探针没有该字段）
	Keyword *KeywordHit `json:"keyword,omitempty"`
}
