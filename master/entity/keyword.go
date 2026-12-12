package entity

// KeywordHit 一次正文关键词命中的结构化信息。
// 跟着 metrics JSON 一起上报：不改变日志行的字段个数，老探针/老 master 都能兼容。
type KeywordHit struct {
	Word    string `json:"word"`              // 命中的敏感词
	Snippet string `json:"snippet,omitempty"` // 命中位置附近的片段（已裁剪）
	Count   int    `json:"count,omitempty"`   // 该词在正文中的命中次数
	Source  string `json:"source,omitempty"`  // html / plain / json
}

// 内置词库的分组标识。
const (
	KeywordGroupDatabase = "database" // 数据库 / 存储错误
	KeywordGroupApp      = "app"      // 应用异常
	KeywordGroupGateway  = "gateway"  // 网关 / 可用性
	KeywordGroupRisk     = "risk"     // 入侵 / 风险
)

// KeywordGroup 内置词库的一个分组。
type KeywordGroup struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Desc  string   `json:"desc"`
	Words []string `json:"words"`
	// DefaultOn 该分组是否默认启用（只启用误报风险最低的两组）
	DefaultOn bool `json:"defaultOn"`
}

// KeywordConf 全局正文关键词配置。
type KeywordConf struct {
	// EnabledGroups 启用哪些内置分组
	EnabledGroups []string `json:"enabledGroups"`
	// ExtraWords 全局追加词（对所有站点生效）
	ExtraWords []string `json:"extraWords"`
	// DefaultOnNewSite 新建站点时是否默认开启正文关键词报警
	DefaultOnNewSite bool `json:"defaultOnNewSite"`
}

// KeywordGroups 内置词库。刻意不收裸数字（504/500）与 error/exception 之外的
// 泛化短词：它们会命中 JS 压缩包、时间戳、资源哈希，是最大的误报来源。
func KeywordGroups() []KeywordGroup {
	return []KeywordGroup{
		{
			ID: KeywordGroupDatabase, Name: "数据库 / 存储", DefaultOn: true,
			Desc: "数据库连接失败、SQL 报错、死锁等后端错误",
			Words: []string{
				"数据库错误", "数据库连接失败", "数据库连接异常", "数据库连接超时",
				"SQL 语法错误", "SQL Syntax", "SQLSTATE", "ORA-0", "ORA-1",
				"too many connections", "Deadlock found", "表不存在", "Unknown database",
				"Redis 连接失败", "MongoDB 连接失败", "connection refused",
			},
		},
		{
			ID: KeywordGroupApp, Name: "应用异常", DefaultOn: true,
			Desc: "PHP/Java/Python 等语言的未捕获异常与堆栈",
			Words: []string{
				"系统异常", "系统错误", "内部错误", "服务器内部错误",
				"Fatal error", "Parse error", "Uncaught", "StackTrace", "Stack trace",
				"Traceback (most recent call last)", "Undefined index", "Call to undefined",
				"Exception thrown", "java.lang.NullPointerException",
				"Whitelabel Error Page", "An application error occurred",
			},
		},
		{
			ID: KeywordGroupGateway, Name: "网关 / 可用性", DefaultOn: false,
			Desc: "网关错误页、维护页；完整短语而非裸状态码，避免误报",
			Words: []string{
				"502 Bad Gateway", "503 Service Unavailable", "504 Gateway Time-out",
				"500 Internal Server Error", "服务暂不可用", "站点正在维护",
				"正在维护中", "该网站暂时无法访问", "系统维护通知",
			},
		},
		{
			ID: KeywordGroupRisk, Name: "入侵 / 风险", DefaultOn: false,
			Desc: "被入侵、域名过期等风险提示",
			Words: []string{
				"网站被黑", "网站被入侵", "域名已过期", "域名过期提醒",
				"SSL 证书错误", "证书已过期", "certificate has expired",
			},
		},
	}
}

// DefaultKeywordConf 默认全局配置：只启用误报风险最低的两组，新站点默认开启。
func DefaultKeywordConf() *KeywordConf {
	groups := KeywordGroups()
	enabled := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.DefaultOn {
			enabled = append(enabled, g.ID)
		}
	}
	return &KeywordConf{
		EnabledGroups:    enabled,
		ExtraWords:       []string{},
		DefaultOnNewSite: true,
	}
}

// EffectiveWords 按全局配置算出内置词库的生效词表。
func (c *KeywordConf) EffectiveWords() []string {
	if c == nil {
		return nil
	}
	groups := KeywordGroups()
	byID := make(map[string]KeywordGroup, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
	}

	out := make([]string, 0, 64)
	for _, id := range c.EnabledGroups {
		g, ok := byID[id]
		if !ok {
			continue
		}
		out = append(out, g.Words...)
	}
	out = append(out, c.ExtraWords...)
	return out
}
