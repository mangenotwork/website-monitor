package entity

// AlertData 报警信息
type AlertData struct {
	AlertId         string `json:"alertId"`            //
	HostId          string `json:"hostId"`             //
	Host            string `json:"host"`               //
	AlertType       string `json:"alertType"`          // 报警类型 timeout / code / err 等，老数据可能为空
	Date            string `json:"date"`               // 监测的时间（master 本地时间字符串，兼容旧前端）
	TimeUnix        int64  `json:"timeUnix,omitempty"` // 规范化 Unix 时间戳；老数据为 0
	Uri             string `json:"uri"`                // 出现问题的URI
	UriCode         int    `json:"uriCode"`            // URI响应码
	UriMs           int64  `json:"uriMs"`              // URI响应时间
	UriType         string `json:"uriType"`            // 监测的URI类型 Health:根URI,健康URI  Random:随机URI  Point:监测点URI
	ContrastUri     string `json:"contrastUri"`        // 对照组URI
	ContrastUriCode int    `json:"contrastUriCode"`    // 对照组URI响应码
	ContrastUriMs   int64  `json:"contrastUriMs"`      // 对照组URI响应时间
	Ping            string `json:"ping"`               // 对照组Ping
	PingMs          int64  `json:"pingMs"`             // 对照组Ping响应时间
	Msg             string `json:"msg"`                // 报警信息
	MonitorName     string `json:"monitorName"`        // 监测器名称
	MonitorIP       string `json:"monitorIP"`          // 监测器 公网ip
	MonitorAddr     string `json:"monitorAddr"`        // 监测器 ip属地
	ClientIP        string `json:"clientIP"`           // 监测器连接地址
	Read            int    `json:"read"`               // 报警信息已读  0: 未读  1: 已读

	// 降噪相关：连续确认次数与抖动窗口内的重复次数（老数据为 0）
	ConfirmCount int `json:"confirmCount"`
	RepeatCount  int `json:"repeatCount"`

	// 正文关键词命中信息（alertType=keyword 时有值）
	Keyword        string `json:"keyword,omitempty"`        // 命中的敏感词
	KeywordSnippet string `json:"keywordSnippet,omitempty"` // 命中位置片段
}
