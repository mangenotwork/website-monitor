package constname

import (
	"time"
)

var (
	UserToken          = "sign"
	LastSendMail int64 = 0
	TimeStamp          = time.Now().Unix()
)

const (
	DayLayout     = "20060102"
	MasterVersion = "v0.0.8"
)

// default param
var (
	DefaultMonitorRate              int64 = 15
	DefaultContrastUrl                    = "https://www.baidu.com"
	DefaultContrastTime             int64 = 1000
	DefaultPing                           = "8.8.8.8"
	DefaultPingTime                 int64 = 1000
	DefaultUriDepth                 int64 = 2
	DefaultScanRate                 int64 = 24
	DefaultWebsiteSlowResponseCount int64 = 3
	DefaultSSLCertificateExpire     int64 = 14

	// 降噪 / 抖动抑制默认值
	DefaultHealthFailN   int64 = 3   // 连续失败确认次数
	DefaultRecoverN      int64 = 2   // 连续恢复确认次数
	DefaultWarmupSec     int64 = 60  // 启动宽限（秒）
	DefaultFlapWindowSec int64 = 600 // 抖动窗口（秒）

	// 正文关键词相关默认值
	DefaultKeywordMinHits  int64 = 1              // 同一词命中次数阈值
	DefaultKeywordSampleKB int64 = 256            // 只读响应体前 N KB 做匹配
	KeywordSampleMaxKB     int64 = 1024           // 采样上限，超过则截断为上限
	KeywordSnippetRunes          = 40             // 命中片段前后各取多少字
	KeywordMaxWords              = 200            // 单站点最多生效词数，防止暴力匹配
	KeywordConfKeyName           = "keyword_conf" // 全局关键词配置的存储键
)

// notice 通知相关
const (
	NoticeUpdateWebsiteAllLabel    = "websiteAll" // 通知更新网站监测所有
	NoticeUpdateWebsiteLabel       = "website"    // 通知更新网站监测
	NoticeDelWebsiteLabel          = "websiteDel" // 通知删除网站监测
	NoticeUpdateWebsiteAllUrlLabel = "allUrl"     // 通知更新网站url
	NoticeUpdateWebsitePointLabel  = "point"      // 通知更新网站监测点
	NoticeRequesterLabel           = "requester"  // 通知探针执行请求器任务
	NoticePortScanLabel            = "portscan"   // 通知探针执行端口扫描任务
	NoticeMacScanLabel             = "macscan"    // 通知探针执行 MAC 地址扫描任务
	NoticeIcmpScanLabel            = "icmp"       // 通知探针执行 ICMP 扫描任务
	NoticeWwwScanLabel             = "wwwscan"    // 通知探针执行 WWW 服务扫描任务
	NoticeStressLabel              = "stress"     // 通知探针执行压测任务
	NoticePenTestLabel             = "pentest"    // 通知探针执行渗透测试任务
	NoticeNmapLabel                = "nmap"       // 通知探针执行 Nmap 深度扫描
)

// log & alert
const (
	URIHealth    = "Health"
	URIRandom    = "Random"
	URIPoint     = "Point"
	URIProbe     = "Probe"
	URISSL       = "SSL"
	LogTypeInfo  = "Info"
	LogTypeAlert = "Alert"
	LogTypeError = "Error"
	// LogTypeSystem 系统日志：对照组分/Ping 基线异常等探针侧网络问题。
	// 只落盘与展示，**不写报警表、不发通知**。
	LogTypeSystem     = "System"
	AlertTypeNone     = ""
	AlertTypeErr      = "err"
	AlertTypeCode     = "code"
	AlertTypeTimeout  = "timeout"
	AlertTypeProbe    = "probe"
	AlertTypeRecovery = "recovery"
	AlertTypeSSL      = "ssl"
	AlertTypeKeyword  = "keyword" // 正文命中敏感词（内容异常，不改变站点可用性状态）
)

// mail
const (
	MailSendOpen  = 0
	MailSendClose = 1
)
