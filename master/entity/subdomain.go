package entity

// 子域名探索任务状态。
const (
	SubdomainStatusPending  = "pending"
	SubdomainStatusRunning  = "running"
	SubdomainStatusDone     = "done"
	SubdomainStatusError    = "error"
	SubdomainStatusCanceled = "canceled"
)

// 子域名结果状态。
const (
	SubdomainStateAlive   = "alive"    // 解析且 HTTP 有响应
	SubdomainStateDNSOnly = "dns-only" // 有 DNS 记录但没有 HTTP 响应
	SubdomainStateDead    = "dead"     // 仅被数据源提到，当前无法解析
)

// SubdomainSourceInfo 在线工具页展示的数据源元信息。
type SubdomainSourceInfo struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Kind         string `json:"kind"` // passive / active / crawl / record
	Free         bool   `json:"free"`
	Default      bool   `json:"default"`
	Experimental bool   `json:"experimental,omitempty"`
	Note         string `json:"note,omitempty"`
}

// SubdomainTaskCounts 任务计数。
type SubdomainTaskCounts struct {
	Candidates int `json:"candidates"`
	Resolved   int `json:"resolved"`
	Alive      int `json:"alive"`
	Dead       int `json:"dead"`
	Wildcard   int `json:"wildcard"`
	Unique     int `json:"unique"`
	Ignored    int `json:"ignored,omitempty"`
	Takeover   int `json:"takeover,omitempty"`
}

// SubdomainSourceProgress 单个数据源执行进度。
type SubdomainSourceProgress struct {
	Key        string `json:"key"`
	Status     string `json:"status"` // pending / running / done / error / skipped
	Candidates int    `json:"candidates"`
	Ms         int64  `json:"ms"`
	Error      string `json:"error,omitempty"`
}

// SubdomainDNSRecord 子域名 DNS 记录。
type SubdomainDNSRecord struct {
	A     []string `json:"a,omitempty"`
	AAAA  []string `json:"aaaa,omitempty"`
	CNAME []string `json:"cname,omitempty"`
	MX    []string `json:"mx,omitempty"`
	TXT   []string `json:"txt,omitempty"`
	SRV   []string `json:"srv,omitempty"`
}

// SubdomainHTTPInfo HTTP 存活验证信息。
type SubdomainHTTPInfo struct {
	Code      int    `json:"code"`
	Title     string `json:"title,omitempty"`
	Server    string `json:"server,omitempty"`
	PoweredBy string `json:"poweredBy,omitempty"`
	FinalURL  string `json:"finalUrl,omitempty"`
	CDN       string `json:"cdn,omitempty"`
	Ms        int64  `json:"ms"`
	Error     string `json:"error,omitempty"`
}

// SubdomainCertInfo 证书摘要（只保留页面需要的字段）。
type SubdomainCertInfo struct {
	Subject    string   `json:"subject,omitempty"`
	Issuer     string   `json:"issuer,omitempty"`
	DNSNames   []string `json:"dnsNames,omitempty"`
	NotAfter   int64    `json:"notAfter,omitempty"`
	Days       int      `json:"days,omitempty"`
	TLSVersion string   `json:"tlsVersion,omitempty"`
}

// SubdomainTakeover 子域接管风险（仅标记，不做利用）。
type SubdomainTakeover struct {
	Provider string `json:"provider,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// SubdomainIPGeo 一个 IP 的属地信息。
type SubdomainIPGeo struct {
	IP      string `json:"ip"`
	Address string `json:"address,omitempty"`
	ISP     string `json:"isp,omitempty"`
}

// SubdomainHost 一个子域名结果。
type SubdomainHost struct {
	Host               string             `json:"host"`
	Root               string             `json:"root"`
	Sources            []string           `json:"sources"`
	FirstSeen          int64              `json:"firstSeen"`
	DNS                SubdomainDNSRecord `json:"dns"`
	IPs                []string           `json:"ips,omitempty"`
	Geo                []*SubdomainIPGeo  `json:"geo,omitempty"`
	HTTP               *SubdomainHTTPInfo `json:"http,omitempty"`
	Cert               *SubdomainCertInfo `json:"cert,omitempty"`
	Takeover           *SubdomainTakeover `json:"takeover,omitempty"`
	Wildcard           bool               `json:"wildcard"`
	Confidence         int                `json:"confidence"`
	Attribution        string             `json:"attribution,omitempty"` // high/medium/low
	AttributionReasons []string           `json:"attributionReasons,omitempty"`
	Tags               []string           `json:"tags,omitempty"`
	State              string             `json:"state"`
}

// SubdomainTask 一次子域名探索任务，完成后会把 Hosts 一起落库。
type SubdomainTask struct {
	ID          string                     `json:"id"`
	Root        string                     `json:"root"`
	Input       string                     `json:"input,omitempty"`
	Mode        string                     `json:"mode"`
	Sources     []string                   `json:"sources"`
	Dict        string                     `json:"dict"`
	Status      string                     `json:"status"`
	Error       string                     `json:"error,omitempty"`
	CreatedAt   int64                      `json:"createdAt"`
	FinishedAt  int64                      `json:"finishedAt,omitempty"`
	DurationMs  int64                      `json:"durationMs,omitempty"`
	Counts      SubdomainTaskCounts        `json:"counts"`
	Progress    []*SubdomainSourceProgress `json:"progress"`
	WildcardIPs []string                   `json:"wildcardIps,omitempty"`
	Hosts       []*SubdomainHost           `json:"hosts,omitempty"`
	Notes       []string                   `json:"notes,omitempty"`
}

// SubdomainHistoryItem 历史任务摘要。
type SubdomainHistoryItem struct {
	ID         string              `json:"id"`
	Root       string              `json:"root"`
	Mode       string              `json:"mode"`
	Sources    []string            `json:"sources"`
	Status     string              `json:"status"`
	Error      string              `json:"error,omitempty"`
	CreatedAt  int64               `json:"createdAt"`
	FinishedAt int64               `json:"finishedAt,omitempty"`
	DurationMs int64               `json:"durationMs,omitempty"`
	Counts     SubdomainTaskCounts `json:"counts"`
}

// SubdomainHostBrief diff 面板用的轻量 host 摘要。
type SubdomainHostBrief struct {
	Host        string   `json:"host"`
	State       string   `json:"state"`
	Sources     []string `json:"sources,omitempty"`
	Confidence  int      `json:"confidence,omitempty"`
	HTTPCode    int      `json:"httpCode,omitempty"`
	Title       string   `json:"title,omitempty"`
	Wildcard    bool     `json:"wildcard,omitempty"`
	Attribution string   `json:"attribution,omitempty"`
	Takeover    string   `json:"takeover,omitempty"`
}

// SubdomainHostChange 同一 host 在两次任务之间的变化。
type SubdomainHostChange struct {
	Host   string              `json:"host"`
	Before *SubdomainHostBrief `json:"before"`
	After  *SubdomainHostBrief `json:"after"`
	Fields []string            `json:"fields"` // state/httpCode/title/wildcard/confidence
}

// SubdomainDiff 两个同根域任务的对比结果。
type SubdomainDiff struct {
	TaskID        string                 `json:"taskId"`
	BaseTaskID    string                 `json:"baseTaskId"`
	Root          string                 `json:"root"`
	BaseCreatedAt int64                  `json:"baseCreatedAt"`
	Added         []*SubdomainHostBrief  `json:"added"`
	Removed       []*SubdomainHostBrief  `json:"removed"`
	Changed       []*SubdomainHostChange `json:"changed"`
	Counts        SubdomainDiffCounts    `json:"counts"`
}

// SubdomainDiffCounts diff 计数。
type SubdomainDiffCounts struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Changed int `json:"changed"`
}

// SubdomainDict 用户保存的自定义字典。
type SubdomainDict struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Labels    []string `json:"labels"`
	Count     int      `json:"count"`
	CreatedAt int64    `json:"createdAt"`
	UpdatedAt int64    `json:"updatedAt"`
}

// SubdomainDictSummary 字典列表摘要，避免把大字典整条返回列表页。
type SubdomainDictSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Count     int    `json:"count"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// SubdomainIgnore 用户在子域探索里标记的忽略项；后续同根域扫描自动排除。
type SubdomainIgnore struct {
	Root      string `json:"root"`
	Host      string `json:"host"`
	Note      string `json:"note,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}
