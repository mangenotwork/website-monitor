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
	MasterVersion = "v0.0.7"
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
	NoticeStressLabel              = "stress"     // 通知探针执行压测任务
	NoticePenTestLabel             = "pentest"    // 通知探针执行渗透测试任务
)

// log & alert
const (
	URIHealth         = "Health"
	URIRandom         = "Random"
	URIPoint          = "Point"
	URIProbe          = "Probe"
	URISSL            = "SSL"
	LogTypeInfo       = "Info"
	LogTypeAlert      = "Alert"
	LogTypeError      = "Error"
	AlertTypeNone     = ""
	AlertTypeErr      = "err"
	AlertTypeCode     = "code"
	AlertTypeTimeout  = "timeout"
	AlertTypeProbe    = "probe"
	AlertTypeRecovery = "recovery"
	AlertTypeSSL      = "ssl"
)

// mail
const (
	MailSendOpen  = 0
	MailSendClose = 1
)
