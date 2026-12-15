package business

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	gt "github.com/mangenotwork/gathertool"
	udp "github.com/mangenotwork/udp_comm"
)

var AllWebsiteData sync.Map

// WebsiteItem 内存中的站点，附带调度与上报所需状态。
type WebsiteItem struct {
	*Website
	RateItem  int64 // 用于计算
	Conn      *udp.Client
	LoopPoint int64
	Busy      int32 // 防止同一站点并发执行

	// 基线诊断（Ping / 对照组）的连续异常次数。
	// 基线异常属于探针侧网络问题，不是站点可用性问题：只写系统日志、不报警。
	probeStreak int32
	// baselineProblems 本轮基线诊断发现的问题，由 runBaseline 汇总成一条系统日志。
	baselineProblems []string
}

// Website 监测网站
type Website struct {
	Host                    string `json:"host"`
	HostID                  string `json:"hostID"`
	MonitorRate             int64  `json:"monitorRate"`
	ContrastUrl             string `json:"contrastUrl"`
	ContrastTime            int64  `json:"contrastTime"`
	Ping                    string `json:"ping"`
	PingTime                int64  `json:"pingTime"`
	Notes                   string `json:"notes"`
	Created                 int64  `json:"created"`
	WebsiteSlowResponseTime int    `json:"websiteSlowResponseTime"`

	// ConfigVersion master 为本站点配置计算的版本，探针只保存并在对账时回传。
	ConfigVersion string `json:"configVersion"`

	// Point 监测点随 /data/all/website 一起下发，全量对账时无需逐站点再拉一次。
	Point []string `json:"point"`

	// 正文关键词报警（master 已把内置词库与站点自定义词合并后下发）
	KeywordAlert   bool     `json:"keywordAlert"`
	Keywords       []string `json:"keywords"`
	KeywordExcepts []string `json:"keywordExcepts"`
	KeywordMinHits int64    `json:"keywordMinHits"`
}

// keywordRule 把站点配置转成匹配规则。
func (w *Website) keywordRule() *KeywordRule {
	if !w.KeywordAlert {
		return nil
	}
	return &KeywordRule{
		Enabled: true,
		Words:   w.Keywords,
		Excepts: w.KeywordExcepts,
		MinHits: int(w.KeywordMinHits),
	}
}

// consumeDue 判断本轮是否到期，到期返回 true。
// RateItem 用原子操作维护：只在调度循环里递减，避免和 Business 并发读写。
func (item *WebsiteItem) consumeDue() bool {
	for {
		cur := atomic.LoadInt64(&item.RateItem)
		if cur > 0 {
			if atomic.CompareAndSwapInt64(&item.RateItem, cur, cur-1) {
				return false
			}
			continue
		}

		rate := atomic.LoadInt64(&item.MonitorRate)
		if rate <= 0 {
			rate = 30
		}
		if atomic.CompareAndSwapInt64(&item.RateItem, cur, rate-1) {
			return true
		}
	}
}

// Add 把站点放入内存表，供调度循环使用。
func (item *WebsiteItem) Add() {
	AllWebsiteData.Store(item.HostID, item)
}

// sameTarget 判断两个地址是否指向同一主机（忽略协议与路径）。
func sameTarget(a, b string) bool {
	return normalizeTarget(a) == normalizeTarget(b)
}

// normalizeTarget 提取用于比较的 host（小写、去协议、去路径）。
func normalizeTarget(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	raw = strings.TrimPrefix(raw, "http://")
	raw = strings.TrimPrefix(raw, "https://")
	raw = strings.TrimSuffix(raw, "/")
	if i := strings.Index(raw, "/"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

// Put 上报一条日志；连接未就绪时静默丢弃，避免阻塞监测。
func (item *WebsiteItem) Put(data []byte) {
	c := item.Conn
	if c == nil {
		c = defaultClient
	}
	if c == nil {
		return
	}
	c.Put("monitor", data)
}

// 日志字段分隔符是 "|"，字段里出现分隔符/换行会破坏解析，因此统一转义。
const (
	escBackslash = `\\`
	escPipe      = `\p`
	escNewline   = `\n`
	escCR        = `\r`
)

// escapeField 转义文本字段：\ -> \\，| -> \p，换行 -> \n/\r。
func escapeField(s string) string {
	if s == "" {
		return ""
	}
	if !strings.ContainsAny(s, "\\|\n\r") {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(escBackslash)
		case '|':
			b.WriteString(escPipe)
		case '\n':
			b.WriteString(escNewline)
		case '\r':
			b.WriteString(escCR)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (item *WebsiteItem) mLogSerialize(mLog *MonitorLog) []byte {
	// 把规范化时间写进 metrics JSON（日志行字段个数不变，老 master 会忽略这两个字段）：
	// TimeUnix 是 UTC 秒，TZOffset 是探针本地时区相对 UTC 的分钟数。
	if mLog.TimeUnix <= 0 && mLog.Time != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", mLog.Time, time.Local); err == nil {
			mLog.TimeUnix = t.Unix()
			if _, sec := t.Zone(); sec != 0 {
				mLog.TZOffset = sec / 60
			}
		}
	}
	// 没有 metrics 时保持原来的 "{}"（老探针兼容）；只有拿到规范化时间才补出 time 字段。
	if mLog.Metrics == nil && mLog.TimeUnix > 0 {
		mLog.Metrics = &RequestMetrics{}
	}
	if mLog.Metrics != nil {
		mLog.Metrics.TimeUnix = mLog.TimeUnix
		mLog.Metrics.TZOffset = mLog.TZOffset
	}

	metrics := "{}"
	if mLog.Metrics != nil {
		if b, err := json.Marshal(mLog.Metrics); err == nil {
			metrics = string(b)
		}
	}

	// metrics 是程序生成的 JSON，不参与转义（避免破坏 JSON 结构）
	buf := new(bytes.Buffer)
	buf.WriteString(fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d|%d|%s|%d|%d|%s|%d|%s|%s|%s|%s|%s|%s|",
		escapeField(mLog.LogType), escapeField(mLog.Time), escapeField(mLog.HostId), escapeField(mLog.Host),
		escapeField(mLog.UriType), escapeField(mLog.Uri), mLog.UriCode, mLog.UriMs,
		escapeField(mLog.ContrastUri), mLog.ContrastUriCode, mLog.ContrastUriMs,
		escapeField(mLog.Ping), mLog.PingMs, escapeField(mLog.Msg), escapeField(mLog.AlertType),
		escapeField(mLog.MonitorName), escapeField(mLog.MonitorIP), escapeField(mLog.MonitorAddr), metrics))
	return buf.Bytes()
}

// PingActive 执行 Ping 诊断，失败时先用 TCP 可达性兜底。
// 异常不再产生报警，只把问题记到本轮基线问题里（由 runBaseline 写系统日志）。
func (item *WebsiteItem) PingActive(mLog *MonitorLog) (int64, bool) {
	if strings.TrimSpace(item.Ping) == "" {
		return 0, true
	}

	ping, err := gt.Ping(item.Ping)
	if err != nil {
		// ICMP 可能被目标/中间设备拦截，TCP 可达就不算探针网络故障
		if tcpReachable(item.Host, 2*time.Second) {
			return 0, true
		}
		item.noteBaselineProblem("Ping 失败（请检查探针网络）: " + err.Error())
		return 0, false
	}

	pingMs := ping.Milliseconds()
	mLog.PingMs = pingMs

	limit := item.PingTime
	if limit <= 0 {
		limit = 1000
	}
	if pingMs >= limit {
		if tcpReachable(item.Host, 2*time.Second) {
			return pingMs, true
		}
		item.noteBaselineProblem(fmt.Sprintf("Ping 超过 %dms（当前 %dms），请检查探针网络", limit, pingMs))
		return pingMs, false
	}

	return pingMs, true
}

// noteBaselineProblem 记录一条本轮基线异常（只收集，不直接写日志）。
func (item *WebsiteItem) noteBaselineProblem(msg string) {
	for _, v := range item.baselineProblems {
		if v == msg {
			return
		}
	}
	item.baselineProblems = append(item.baselineProblems, msg)
}

// tcpReachable 尝试 TCP 443/80，用于区分 ICMP 被拦截与网络真不可达。
func tcpReachable(raw string, timeout time.Duration) bool {
	host := normalizeTarget(raw)
	if host == "" {
		return false
	}

	for _, port := range []string{"443", "80"} {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), timeout)
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}

// ContrastActive 执行对照组诊断；返回 true 表示对照组异常。
// 异常不再产生报警，只把问题记到本轮基线问题里（由 runBaseline 写系统日志）。
func (item *WebsiteItem) ContrastActive(mLog *MonitorLog) bool {
	if strings.TrimSpace(item.ContrastUrl) == "" || sameTarget(item.ContrastUrl, item.Host) {
		return false
	}

	contrastCode, contrastMs, _, err := request(item.ContrastUrl)
	mLog.ContrastUriCode = contrastCode
	mLog.ContrastUriMs = contrastMs

	limit := item.contrastLimit()

	problems := make([]string, 0, 3)
	if err != nil {
		problems = append(problems, "请求失败 err="+err.Error())
	}
	if contrastCode == 0 || item.AlertRuleCode(contrastCode) {
		problems = append(problems, fmt.Sprintf("状态码=%d", contrastCode))
	}
	if contrastMs >= limit {
		problems = append(problems, fmt.Sprintf("耗时 %dms 超过 %dms", contrastMs, limit))
	}

	if len(problems) > 0 {
		item.noteBaselineProblem("对照组异常: " + strings.Join(problems, "; "))
		return true
	}
	return false
}

// contrastLimit 返回对照组耗时阈值；与 ContrastActive 的判定口径保持一致。
func (item *WebsiteItem) contrastLimit() int64 {
	if item.ContrastTime > 0 {
		return item.ContrastTime
	}
	return 2000
}

// contrastSlow 判断本轮对照组响应时间是否也超过了阈值（且确实测到了耗时）。
// 站点与对照组同时变慢时，延迟更可能来自探针所在网络（同机压测、出口拥塞、
// 运营商抖动等），不能归因于站点，调用方应只记日志标注、不产生报警。
func (item *WebsiteItem) contrastSlow(mLog *MonitorLog) bool {
	if mLog == nil || strings.TrimSpace(item.ContrastUrl) == "" || sameTarget(item.ContrastUrl, item.Host) {
		return false
	}
	// 请求失败时耗时记为 0，无法证明对照组也变慢，仍按站点问题处理
	if mLog.ContrastUriMs <= 0 {
		return false
	}
	return mLog.ContrastUriMs >= item.contrastLimit()
}

// resetStage 在进入每个监测阶段前复位响应字段，避免上一阶段的值串台。
func (item *WebsiteItem) resetStage(mLog *MonitorLog, uriType, uri string) {
	mLog.UriType = uriType
	mLog.Uri = uri
	mLog.UriCode = 0
	mLog.UriMs = 0
	mLog.LogType = LogTypeInfo
	mLog.Msg = ""
	mLog.AlertType = AlertTypeNone
}

// AlertRuleCode 报警规则 出现 400, 404, >500 的状态码视为出现问题
func (item *WebsiteItem) AlertRuleCode(code int) bool {
	if code == 400 || code == 404 || code >= 500 {
		return true
	}
	return false
}

// AlertRuleMs 响应时间超过设置的响应时间视为出现问题
func (item *WebsiteItem) AlertRuleMs(resMs int64) bool {
	if resMs > int64(item.WebsiteSlowResponseTime) {
		return true
	}
	return false
}

// MonitorHealthUri 监测站点首页，结果决定站点当前状态。
func (item *WebsiteItem) MonitorHealthUri(mLog *MonitorLog) {
	item.resetStage(mLog, URIHealth, item.Host)
	item.checkUri(mLog, item.Host, "=================================  监测生命URI... ")
}

// MonitorRandomUri 从 URL 池随机取一个页面监测，覆盖站内其他路径。
func (item *WebsiteItem) MonitorRandomUri(mLog *MonitorLog) {
	uriList := GetWebsiteUrlDataMap(item.HostID)
	if len(uriList) == 0 {
		return
	}

	// 强行休息 1s，避免与 Health 阶段连续打击站点
	time.Sleep(1 * time.Second)

	randomUri := utils.RandomString(uriList)
	item.resetStage(mLog, URIRandom, randomUri)
	item.checkUri(mLog, randomUri, "=================================  随机取一个URI监测... ")
}

// MonitorPointUri 监测指定的监测点 URL。
func (item *WebsiteItem) MonitorPointUri(mLog *MonitorLog, pointUrl string) {
	// 强行休息 1s，避免与上一阶段连续打击站点
	time.Sleep(1 * time.Second)

	item.resetStage(mLog, URIPoint, pointUrl)
	item.checkUri(mLog, pointUrl, "=================================  执行监测点监测... ")
}

// checkUri 对单个 URI 执行请求，并按统一规则生成日志与报警。
// Health / Random / Point 三个阶段共用这套判定，避免各自实现出现口径差异。
func (item *WebsiteItem) checkUri(mLog *MonitorLog, uri, logPrefix string) {
	log.Info(logPrefix, uri)

	rule := item.keywordRule()
	code, ms, metrics, err := requestWithCapture(uri, rule.enabled())
	mLog.Metrics = metrics

	if err != nil {
		mLog.UriCode = code
		mLog.UriMs = ms
		mLog.LogType = LogTypeAlert
		if isTimeoutError(err) {
			mLog.AlertType = AlertTypeTimeout
			mLog.Msg = "请求超时 : " + err.Error()
		} else {
			mLog.AlertType = AlertTypeErr
			mLog.Msg = "请求失败，err=" + err.Error()
		}
		item.Put(item.mLogSerialize(mLog))
		return
	}

	mLog.UriCode = code
	mLog.UriMs = ms

	if item.AlertRuleCode(code) {
		mLog.LogType = LogTypeAlert
		mLog.AlertType = AlertTypeCode
		mLog.Msg = fmt.Sprintf("请求失败，状态码:%d", code)
		item.Put(item.mLogSerialize(mLog))
		return
	}

	if item.AlertRuleMs(ms) {
		// 站点与对照组同时变慢：更可能是探针网络波动（同机压测、出口拥塞等），
		// 归因于站点会产生大量误报。这里只写一条带标注的 Info 日志，
		// LogType 保持 Info，master 就不会据此生成报警/邮件/Webhook。
		if item.contrastSlow(mLog) {
			mLog.LogType = LogTypeInfo
			mLog.AlertType = AlertTypeNone
			mLog.Msg = fmt.Sprintf(
				"疑似网络波动：目标网站与对照组同时出现延迟现象（站点 %dms，阈值 %dms；对照组 %dms，阈值 %dms）",
				ms, item.WebsiteSlowResponseTime, mLog.ContrastUriMs, item.contrastLimit())
			item.Put(item.mLogSerialize(mLog))
			return
		}

		mLog.LogType = LogTypeAlert
		mLog.AlertType = AlertTypeTimeout
		mLog.Msg = fmt.Sprintf("响应时间超过设置的报警时间(%dms)，响应时间:%dms",
			item.WebsiteSlowResponseTime, ms)
		item.Put(item.mLogSerialize(mLog))
		return
	}

	// 正文关键词：页面能访问但内容显示"数据库错误/系统异常"时也要报警。
	// 放在状态码与慢响应之后：状态码异常已经报警时不再重复。
	if rule.enabled() && metrics != nil {
		if hit := matchKeyword(metrics.ContentType, []byte(metrics.BodySample), rule); hit != nil {
			metrics.Keyword = hit
			// 采样内容用完即丢，不落日志、不进上报 JSON
			metrics.BodySample = ""

			mLog.LogType = LogTypeAlert
			mLog.AlertType = AlertTypeKeyword
			mLog.Msg = keywordAlertMsg(hit)
			item.Put(item.mLogSerialize(mLog))
			return
		}
	}

	mLog.Msg = "passed"
	item.Put(item.mLogSerialize(mLog))
}

// keywordAlertMsg 生成报警文案：命中词 + 片段，便于人工复核。
func keywordAlertMsg(hit *KeywordHit) string {
	msg := fmt.Sprintf("页面正文命中敏感词「%s」", hit.Word)
	if hit.Count > 1 {
		msg += fmt.Sprintf("（共 %d 处）", hit.Count)
	}
	if hit.Snippet != "" {
		msg += "，片段：" + hit.Snippet
	}
	return msg
}

var WebsiteAllUrlData sync.Map

// WebsiteAllUrl 监测网站的所有Url
type WebsiteAllUrl struct {
	HostID string   `json:"hostID"`
	Url    []string `json:"url"`
}

// Add 把 URL 池放入内存表。
func (w *WebsiteAllUrl) Add() {
	WebsiteAllUrlData.Store(w.HostID, w)
}
