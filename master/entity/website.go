package entity

import (
	"fmt"
	"time"

	"github.com/mangenotwork/common/log"
)

// Website 监测网站
type Website struct {
	// 默认取根url进行检测，主键
	Host string `json:"host"`

	HostID string `json:"hostID"`

	// 监测频率  单位 ms
	MonitorRate int64 `json:"monitorRate"`

	// 保证监测的有效性:每次监测前用过对照组+ping来确认当前监测器网络的情况，只有当网络情况好才执行监测请求
	// 对照组Url
	ContrastUrl string `json:"contrastUrl"`

	// 对照组响应超过这个时间判定为当前网络不稳定不执行本次监测请求
	ContrastTime int64 `json:"contrastTime"`

	// 用于检查当前网络
	Ping string `json:"ping"`

	// ping响应超过这个时间判定为当前网络不稳定不执行本次监测请求
	PingTime int64 `json:"pingTime"`

	Notes      string `json:"notes"`
	WebhookURL string `json:"webhookUrl"` // 站点级报警 Webhook；留空则使用全局 Webhook
	Created    int64  `json:"created"`
}

// WebsiteAlarmRule 报警规则
type WebsiteAlarmRule struct {
	Host                     string `json:"host"`                     // 主键与website Host对应
	HostID                   string `json:"hostID"`                   // key 键
	WebsiteSlowResponseTime  int64  `json:"websiteSlowResponseTime"`  // 单位ms  网站响应有多慢才记录报警
	WebsiteSlowResponseCount int64  `json:"websiteSlowResponseCount"` // 连续几次慢就发送邮件通知
	SSLCertificateExpire     int64  `json:"SSLCertificateExpire"`     // 单位天 证书还有几天过期就触发报警
	NotTDK                   bool   `json:"notTDK"`                   //  在随机监测中发现网站页面没有存在 title, description, keywords 就触发报警
	BadLink                  bool   `json:"badLink"`                  // 扫描的时候存在死链就报警
	ExtLinkChange            bool   `json:"extLinkChange"`            // 扫描间隔判断外链有变化则报警,可以监测到是否被劫持

	// 降噪 / 抖动抑制参数；0 表示使用默认值（见 constname.Default*）
	HealthFailN   int64 `json:"healthFailN"`   // 连续失败确认次数，默认 3
	RecoverN      int64 `json:"recoverN"`      // 连续恢复确认次数，默认 2
	WarmupSec     int64 `json:"warmupSec"`     // 启动宽限秒数，默认 60
	FlapWindowSec int64 `json:"flapWindowSec"` // 抖动窗口秒数，默认 600

	// 正文关键词报警（内容异常检测）
	KeywordAlert   bool     `json:"keywordAlert"`   // 是否启用；老站点为 false，新站点由全局配置决定
	Keywords       []string `json:"keywords"`       // 站点自定义词（与全局内置词库取并集）
	KeywordExcepts []string `json:"keywordExcepts"` // 例外词：页面同时包含这些词就不报警
	KeywordMinHits int64    `json:"keywordMinHits"` // 同一词命中次数阈值，默认 1
}

// WebsiteScanCheckUp 网站扫描检查内容
type WebsiteScanCheckUp struct {
	Host         string `json:"host"`         // 主键与website Host对应
	HostID       string `json:"hostID"`       // key 键
	ScanDepth    int64  `json:"uriDepth"`     // 扫描站点深度 默认 2
	ScanRate     int64  `json:"scanRate"`     // 扫描频率，单位小时（0 表示不扫描）
	ScanExtLinks bool   `json:"scanExtLinks"` // 是否检查外链,对比上一次扫描数据判别外链是否变化
	ScanBadLink  bool   `json:"scanBadLink"`  // 是否扫描死链接
	ScanTDK      bool   `json:"scanTDK"`      // 是否扫描进行TDK检查
	LastScan     int64  `json:"lastScan"`     // 上次扫描时间（unix 秒），用于计算下次扫描
	// TODO... 安全扫描， Sql注入, XSS等等...
}

// WebsiteCertSummary 站点信息里的证书摘要。
// 站点列表/首页每 30 秒刷新一次，只需要证书到期与采集时间，
// 用这个轻量结构避免把 Whois/ICP/DNS 等大字段整条反序列化。
type WebsiteCertSummary struct {
	HostID             string              `json:"hostID"`
	CollectedAt        int64               `json:"collectedAt"`
	SSLCertificateInfo *SSLCertificateInfo `json:"SSLCertificateInfo"`
}

// WebsiteInfo 网站基本信息
type WebsiteInfo struct {
	Host               string              `json:"host"`               // 主键与website Host对应
	HostID             string              `json:"hostID"`             // key 键
	CollectedAt        int64               `json:"collectedAt"`        // 最近一次采集/证书检测时间（unix 秒）
	Title              string              `json:"title"`              // Title
	Description        string              `json:"description"`        // Description
	Keywords           string              `json:"keywords"`           // Keywords
	Icon               string              `json:"icon"`               // Icon
	DNS                *DNSInfo            `json:"DNS"`                // 网站DNS信息
	IPAddr             []*IPAddr           `json:"IPAddr"`             // 网站IP和属地
	Server             string              `json:"server"`             // response Headers 读取 headers Server
	ContentEncoding    string              `json:"contentEncoding"`    //  response Headers 是否压缩 读取 headers Content-Encoding
	ContentLanguage    string              `json:"contentLanguage"`    // response Headers 语言 读取 headers Content-Language
	SSLCertificateInfo *SSLCertificateInfo `json:"SSLCertificateInfo"` // 证书信息
	Filing             string              `json:"filing"`             // 网站备案信息
	Whois              *WhoisInfo          `json:"whois"`              // Whois信息
	IPC                *ICPInfo            `json:"IPC"`                // ipc 信息
}

// WebSiteUrl 网站的URL存储
type WebSiteUrl struct {
	Host    string            `json:"host"`    // 主键与website Host对应
	HostID  string            `json:"hostID"`  // key 键
	AllUri  []string          `json:"allUri"`  // 抓取到的所有链接
	ExtLink []string          `json:"extLink"` // 外链
	BadLink []string          `json:"badLink"` // 死链
	NoneTDK map[string]string `json:"noneTDK"` // 空TDK的链接
	JsLink  []string          `json:"jsLink"`  // 资源文件 js
	CssLink []string          `json:"cssLink"` // 资源文件 css
	ImgLink []string          `json:"imgLink"` // 采集到的图片文件链接
}

// WebSiteUrlPoint 指定网站监测Url
type WebSiteUrlPoint struct {
	Host   string   `json:"host"`   // 主键与website Host对应
	HostID string   `json:"hostID"` // key 键
	Url    []string `json:"url"`
}

// WebSiteAlert 监控报警信息
type WebSiteAlert struct {
	Host   string       `json:"host"`   // 主键与website Host对应
	HostID string       `json:"hostID"` // key 键
	List   []*AlertData `json:"list"`
}

type IPAddr struct {
	IP      string `json:"ip"`
	Address string `json:"address"` // ip的地址信息
}

type SSLCertificateInfo struct {
	Url                   string `json:"url"`                   // url
	EffectiveTime         string `json:"effectiveTime"`         // 有效时间
	NotBefore             int64  `json:"notBefore"`             // 起始
	NotAfter              int64  `json:"notAfter"`              // 结束
	DNSName               string `json:"dnsName"`               // DNSName
	OCSPServer            string `json:"ocspServer"`            // OCSPServer
	CRLDistributionPoints string `json:"crlDistributionPoints"` // CRL分发点
	Issuer                string `json:"issuer"`                // 颁发者
	IssuingCertificateURL string `json:"issuingCertificateURL"` // 颁发证书URL
	PublicKeyAlgorithm    string `json:"publicKeyAlgorithm"`    // 公钥算法
	Subject               string `json:"subject"`               // 颁发对象
	Version               string `json:"version"`               // 版本
	SignatureAlgorithm    string `json:"signatureAlgorithm"`    // 证书算法
}

func (s SSLCertificateInfo) Echo() {

	txt := `
Url: %s 
有效时间: %s 
颁发对象: %s 
颁发者: %s 
颁发证书URL: %s 
公钥算法: %s 
证书算法: %s 
版本: %s 
DNSName: %s 
CRL分发点: %s 
OCSPServer: %s `

	log.Info(fmt.Sprintf(txt, s.Url, s.EffectiveTime, s.Subject, s.Issuer, s.IssuingCertificateURL, s.PublicKeyAlgorithm,
		s.SignatureAlgorithm, s.Version, s.DNSName, s.CRLDistributionPoints, s.OCSPServer))
}

func (s SSLCertificateInfo) Expire() int64 {
	return s.NotAfter - time.Now().Unix()
}

// DNSInfo 信息
type DNSInfo struct {
	IPs           []string `json:"ips"`           // A 记录
	AAAA          []string `json:"aaaa"`          // AAAA 记录
	LookupCNAME   string   `json:"cname"`         // CNAME（取链上最后一个）
	CnameChain    []string `json:"cnameChain"`    // CNAME 链
	DnsServerIP   string   `json:"dnsServerIP"`   // DNS 服务器
	DnsServerName string   `json:"dnsServerName"` // DNS 服务器名称
	IsCDN         bool     `json:"isCDN"`         // 是否疑似 CDN（CNAME 与域名不同源）
	Ms            float64  `json:"ms"`            // 查询耗时（毫秒）
	Status        string   `json:"status"`        // ok/timeout/error，兼容旧数据为空
	Message       string   `json:"message"`       // 失败原因
}

// WhoisInfo Whois 信息
type WhoisInfo struct {
	Root string `json:"root"`
	Rse  string `json:"rse"`
}

type TDKI struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Keywords    string `json:"keywords"`
	Icon        string `json:"icon"`
}

// ICPInfo ICP 备案号提取结果。
// 说明：只做网页公示信息的提取，不做官方核验；AuditDate/Nature/RestrictAccess
// 为旧版第三方接口字段，保留是为了兼容已落库的老数据。
type ICPInfo struct {
	Host        string           `json:"host"`        // 域名
	ICP         string           `json:"ipc"`         // 规范化后的最佳备案号，如 京ICP备12345678号-1
	ICPType     string           `json:"icpType"`     // ICP备案 / ICP许可证 / 公安备案
	ICPLink     string           `json:"icpLink"`     // 页面上指向 beian.miit.gov.cn 的链接
	Confidence  int              `json:"confidence"`  // 0-100，依据命中位置（footer/页面尾部/全文）给出的参考值
	Company     string           `json:"company"`     // 公司/主办单位
	Contact     string           `json:"contact"`     // 联系人
	Phone       string           `json:"phone"`       // 联系电话
	Email       string           `json:"email"`       // 联系邮箱
	Address     string           `json:"address"`     // 公司地址
	WebsiteName string           `json:"websiteName"` // 网站名称
	Note        string           `json:"note"`        // 说明（未提取到时的原因等）
	Ms          int64            `json:"ms"`          // 总耗时（毫秒）
	Matches     []*ICPMatch      `json:"matches"`     // 命中的全部备案号（去重后）
	Pages       []*ICPSourcePage `json:"pages"`       // 抓取过的页面与状态

	// 旧字段：兼容历史数据，新的提取流程不再填充
	Nature         string `json:"nature"`
	AuditDate      string `json:"auditDate"`
	WebsiteIndex   string `json:"websiteIndex"`
	RestrictAccess string `json:"restrictAccess"`
}

// ICPMatch 一条备案号命中记录。
type ICPMatch struct {
	Number     string `json:"number"`     // 规范化后的备案号
	Type       string `json:"type"`       // ICP备案 / ICP许可证 / 公安备案
	SourceURL  string `json:"sourceUrl"`  // 命中的页面
	Scope      string `json:"scope"`      // footer / beian-link / page-tail / body
	Confidence int    `json:"confidence"` // 命中位置对应的参考置信度
	Context    string `json:"context"`    // 命中位置附近的文本（截断）
}

// ICPSourcePage 一次页面抓取的结果，便于解释“为什么没提取到”。
type ICPSourcePage struct {
	URL   string `json:"url"`
	Code  int    `json:"code"`
	Ms    int64  `json:"ms"`
	OK    bool   `json:"ok"`
	ICP   string `json:"icp"`
	Error string `json:"error"`
}

// WebSitePoint 指定监测点(URL)
type WebSitePoint struct {
	HostID string   `json:"hostID"`
	URL    []string `json:"url"`
}
