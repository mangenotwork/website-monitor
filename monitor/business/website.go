package business

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/common/log"
	"github.com/mangenotwork/common/utils"
	gt "github.com/mangenotwork/gathertool"
	udp "github.com/mangenotwork/udp_comm"
)

var AllWebsiteData sync.Map

func EmptyAllWebsiteData() {
	AllWebsiteData = sync.Map{}
}

type WebsiteItem struct {
	*Website
	RateItem  int64 // 用于计算
	Conn      *udp.Client
	LoopPoint int64
	Busy      int32 // 防止同一站点并发执行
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
	MonitorProbes           string `json:"monitorProbes"`
	Created                 int64  `json:"created"`
	WebsiteSlowResponseTime int    `json:"websiteSlowResponseTime"`
}

// Assigned 判断当前探针是否负责该站点；为空表示全部探针。
func (w *Website) Assigned(probe string) bool {
	raw := strings.TrimSpace(w.MonitorProbes)
	if raw == "" {
		return true
	}
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == probe {
			return true
		}
		// 内置探针在探针页显示 builtin，日志显示“内置探针”，两种写法都兼容
		if probe == "内置探针" && (p == "builtin" || p == "内置探针") {
			return true
		}
	}
	return false
}

func (item *WebsiteItem) Add() {
	AllWebsiteData.Store(item.HostID, item)
}

func sameTarget(a, b string) bool {
	return normalizeTarget(a) == normalizeTarget(b)
}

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

func (item *WebsiteItem) mLogSerialize(mLog *MonitorLog) []byte {
	metrics := "{}"
	if mLog.Metrics != nil {
		if b, err := json.Marshal(mLog.Metrics); err == nil {
			metrics = string(b)
		}
	}

	buf := new(bytes.Buffer)
	buf.WriteString(fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d|%d|%s|%d|%d|%s|%d|%s|%s|%s|%s|%s|%s|",
		mLog.LogType, mLog.Time, mLog.HostId, mLog.Host, mLog.UriType, mLog.Uri, mLog.UriCode, mLog.UriMs,
		mLog.ContrastUri, mLog.ContrastUriCode, mLog.ContrastUriMs, mLog.Ping, mLog.PingMs, mLog.Msg, mLog.AlertType,
		mLog.MonitorName, mLog.MonitorIP, mLog.MonitorAddr, metrics))
	return buf.Bytes()
}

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
		item.probeAlert(mLog, "Ping 失败，请检查探针网络: "+err.Error())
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
		item.probeAlert(mLog, fmt.Sprintf("Ping 超过 %dms（当前 %dms），请检查探针网络", limit, pingMs))
		return pingMs, false
	}

	return pingMs, true
}

func (item *WebsiteItem) probeAlert(mLog *MonitorLog, msg string) {
	mLog.UriType = URIProbe
	mLog.Uri = item.Host
	mLog.UriCode = 0
	mLog.UriMs = 0
	mLog.LogType = LogTypeAlert
	mLog.AlertType = AlertTypeProbe
	mLog.Msg = msg
	item.Put(item.mLogSerialize(mLog))
}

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

func (item *WebsiteItem) ContrastActive(mLog *MonitorLog) bool {
	if strings.TrimSpace(item.ContrastUrl) == "" || sameTarget(item.ContrastUrl, item.Host) {
		return false
	}

	contrastCode, contrastMs, _, err := request(item.ContrastUrl)
	mLog.ContrastUriCode = contrastCode
	mLog.ContrastUriMs = contrastMs

	limit := item.ContrastTime
	if limit <= 0 {
		limit = 2000
	}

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
		item.probeAlert(mLog, "对照组异常: "+strings.Join(problems, "; "))
		return true
	}
	return false
}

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

func (item *WebsiteItem) MonitorHealthUri(mLog *MonitorLog) {
	item.resetStage(mLog, URIHealth, item.Host)
	log.Info("=================================  监测生命URI... ", item.Host)

	healthCode, healthMs, metrics, err := request(item.Host)
	mLog.Metrics = metrics
	if err != nil {
		mLog.UriCode = healthCode
		mLog.UriMs = healthMs
		mLog.LogType = LogTypeAlert
		errStr := err.Error()

		if isTimeoutError(err) {
			mLog.AlertType = AlertTypeTimeout
			mLog.Msg = "请求超时 : " + errStr
		} else {
			mLog.AlertType = AlertTypeErr
			mLog.Msg = "请求失败，err=" + errStr
		}

		item.Put(item.mLogSerialize(mLog))
		return
	}

	mLog.UriCode = healthCode
	mLog.UriMs = healthMs

	// 监测规则
	if item.AlertRuleCode(healthCode) {
		mLog.LogType = LogTypeAlert
		mLog.Msg = fmt.Sprintf("请求失败，状态码:%d;", healthCode)
		mLog.AlertType = AlertTypeCode
		item.Put(item.mLogSerialize(mLog))
		return
	}

	// 请求超时报警
	if item.AlertRuleMs(healthMs) {
		mLog.LogType = LogTypeAlert
		mLog.Msg += fmt.Sprintf("响应时间超过设置的报警时间(%dms)，响应时间:%dms;", item.WebsiteSlowResponseTime, healthMs)
		mLog.AlertType = AlertTypeTimeout
		item.Put(item.mLogSerialize(mLog))
		return
	}

	mLog.Msg = "passed"
	item.Put(item.mLogSerialize(mLog))
	return
}

func (item *WebsiteItem) MonitorRandomUri(mLog *MonitorLog) {
	uri := GetWebsiteUrlDataMap(item.HostID)
	if len(uri) > 0 {

		time.Sleep(1 * time.Second) // 强行休息1s
		randomUri := utils.RandomString(uri)
		item.resetStage(mLog, URIRandom, randomUri)

		log.Info("=================================  随机取一个URI监测... ", randomUri)
		randomCode, randomMs, metrics, err := request(randomUri)
		mLog.Metrics = metrics
		if err != nil {
			mLog.UriCode = randomCode
			mLog.UriMs = randomMs
			mLog.LogType = LogTypeAlert
			errStr := err.Error()

			if isTimeoutError(err) {
				mLog.AlertType = AlertTypeTimeout
				mLog.Msg = "请求超时 : " + errStr
			} else {
				mLog.AlertType = AlertTypeErr
				mLog.Msg = "请求失败，err=" + errStr
			}

			item.Put(item.mLogSerialize(mLog))
			return
		}

		mLog.UriCode = randomCode
		mLog.UriMs = randomMs

		if item.AlertRuleCode(randomCode) {
			mLog.LogType = LogTypeAlert
			mLog.Msg = fmt.Sprintf("请求失败，状态码:%d", randomCode)
			mLog.AlertType = AlertTypeCode
			item.Put(item.mLogSerialize(mLog))
			return
		}

		if item.AlertRuleMs(randomMs) {
			mLog.LogType = LogTypeAlert
			mLog.Msg += fmt.Sprintf("响应时间超过设置的报警时间(%dms)，响应时间:%dms", item.WebsiteSlowResponseTime, randomMs)
			mLog.AlertType = AlertTypeTimeout
			item.Put(item.mLogSerialize(mLog))
			return
		}

		mLog.Msg = "passed"
		item.Put(item.mLogSerialize(mLog))

	}
}

func (item *WebsiteItem) MonitorPointUri(mLog *MonitorLog, pointUrl string) {
	log.Info("=================================  执行监测点监测... ", pointUrl)
	time.Sleep(1 * time.Second) // 强行休息1s
	item.resetStage(mLog, URIPoint, pointUrl)
	pointCode, pointMs, metrics, err := request(pointUrl)
	mLog.Metrics = metrics

	if err != nil {
		mLog.UriCode = pointCode
		mLog.UriMs = pointMs
		mLog.LogType = LogTypeAlert
		errStr := err.Error()

		if isTimeoutError(err) {
			mLog.AlertType = AlertTypeTimeout
			mLog.Msg = "请求超时 : " + errStr
		} else {
			mLog.AlertType = AlertTypeErr
			mLog.Msg = "请求失败，err=" + errStr
		}

		item.Put(item.mLogSerialize(mLog))
		return
	}

	mLog.UriCode = pointCode
	mLog.UriMs = pointMs

	// 监测规则
	if item.AlertRuleCode(pointCode) {
		mLog.LogType = LogTypeAlert
		mLog.Msg = fmt.Sprintf("请求失败，状态码:%d", pointCode)
		mLog.AlertType = AlertTypeCode
		item.Put(item.mLogSerialize(mLog))
		return
	}

	if item.AlertRuleMs(pointMs) {
		mLog.LogType = LogTypeAlert
		mLog.Msg += fmt.Sprintf("响应时间超过设置的报警时间(%dms)，响应时间:%dms", item.WebsiteSlowResponseTime, pointMs)
		mLog.AlertType = AlertTypeTimeout
		item.Put(item.mLogSerialize(mLog))
		return
	}

	mLog.Msg = "passed"
	item.Put(item.mLogSerialize(mLog))
	return
}

var WebsiteAllUrlData sync.Map

// WebsiteAllUrl 监测网站的所有Url
type WebsiteAllUrl struct {
	HostID string   `json:"hostID"`
	Url    []string `json:"url"`
}

func (w *WebsiteAllUrl) Add() {
	WebsiteAllUrlData.Store(w.HostID, w)
}
