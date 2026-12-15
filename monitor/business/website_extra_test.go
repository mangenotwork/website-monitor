package business

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMonitorAlertRuleCode(t *testing.T) {
	item := &WebsiteItem{Website: &Website{}}
	cases := map[int]bool{
		0:   false,
		200: false,
		204: false,
		301: false,
		400: true,
		401: false, // 目前只把 400/404/5xx 当报警
		403: false,
		404: true,
		429: false,
		500: true,
		502: true,
		503: true,
	}
	for code, want := range cases {
		if got := item.AlertRuleCode(code); got != want {
			t.Errorf("AlertRuleCode(%d)=%v want %v", code, got, want)
		}
	}
}

func TestMonitorAlertRuleMs(t *testing.T) {
	item := &WebsiteItem{Website: &Website{WebsiteSlowResponseTime: 3000}}
	cases := map[int64]bool{
		0:    false,
		2999: false,
		3000: false, // 等于阈值不算超
		3001: true,
		9000: true,
	}
	for ms, want := range cases {
		if got := item.AlertRuleMs(ms); got != want {
			t.Errorf("AlertRuleMs(%d)=%v want %v", ms, got, want)
		}
	}

	// 阈值为 0 时任何耗时都会报警，调用方必须先兜默认值
	zero := &WebsiteItem{Website: &Website{}}
	if !zero.AlertRuleMs(1) {
		t.Error("阈值 0 时 1ms 也会命中，提醒调用方需要默认值")
	}
}

// 每个阶段开始前必须清掉上一阶段的响应码/耗时/消息，否则报警会串台
func TestResetStage(t *testing.T) {
	item := &WebsiteItem{Website: &Website{}}
	mLog := &MonitorLog{
		UriType:   URIRandom,
		Uri:       "https://a.com/old",
		UriCode:   404,
		UriMs:     1234,
		Msg:       "请求失败，状态码:404",
		AlertType: AlertTypeCode,
		LogType:   LogTypeAlert,
	}

	item.resetStage(mLog, URIHealth, "https://a.com")
	if mLog.UriType != URIHealth || mLog.Uri != "https://a.com" {
		t.Fatalf("阶段字段未重写: %+v", mLog)
	}
	if mLog.UriCode != 0 || mLog.UriMs != 0 {
		t.Fatalf("code/ms 未复位: %+v", mLog)
	}
	if mLog.Msg != "" || mLog.AlertType != AlertTypeNone {
		t.Fatalf("msg/alertType 未复位: %+v", mLog)
	}
	if mLog.LogType != LogTypeInfo {
		t.Fatalf("logType 未复位: %q", mLog.LogType)
	}
}

// 日志序列化格式必须与 master 的解析保持一致：
// 19 个业务字段 + metrics JSON，末尾一个分隔符。
func TestMLogSerializeFieldLayout(t *testing.T) {
	item := &WebsiteItem{Website: &Website{}}
	mLog := &MonitorLog{
		LogType: "Info", Time: "2026-12-05 10:00:00", HostId: "h1", Host: "https://a.com",
		UriType: URIHealth, Uri: "https://a.com", UriCode: 200, UriMs: 88,
		ContrastUri: "https://www.baidu.com", ContrastUriCode: 200, ContrastUriMs: 50,
		Ping: "223.5.5.5", PingMs: 6, Msg: "passed", AlertType: "",
		MonitorName: "p1", MonitorIP: "1.2.3.4", MonitorAddr: "中国 四川",
		Metrics: &RequestMetrics{DNSMs: 12, TTFBMs: 70, TotalMs: 88, TLSVersion: "TLS1.3"},
	}

	line := string(item.mLogSerialize(mLog))
	parts := strings.Split(line, "|")
	// 尾部分隔符会多出一个空串
	if len(parts) != 20 {
		t.Fatalf("字段数=%d want 20: %q", len(parts), line)
	}
	if parts[0] != "Info" || parts[4] != URIHealth || parts[6] != "200" || parts[13] != "passed" {
		t.Fatalf("基础字段错位: %v", parts)
	}
	if parts[17] != "中国 四川" {
		t.Fatalf("MonitorAddr 错位: %q", parts[17])
	}
	if !strings.HasPrefix(parts[18], "{") {
		t.Fatalf("第 19 个字段应是 metrics JSON: %q", parts[18])
	}

	var m RequestMetrics
	if err := json.Unmarshal([]byte(parts[18]), &m); err != nil {
		t.Fatalf("metrics JSON 非法: %v", err)
	}
	if m.TTFBMs != 70 || m.TLSVersion != "TLS1.3" {
		t.Fatalf("metrics 内容异常: %+v", m)
	}
	if parts[19] != "" {
		t.Fatalf("尾部应为空串: %q", parts[19])
	}
}

// Metrics 为空时也要写 {}，保证第 19 个字段位置稳定
func TestMLogSerializeNilMetrics(t *testing.T) {
	item := &WebsiteItem{Website: &Website{}}
	line := string(item.mLogSerialize(&MonitorLog{UriType: URIHealth, Uri: "https://a.com"}))
	parts := strings.Split(line, "|")
	if len(parts) != 20 || parts[18] != "{}" {
		t.Fatalf("空 metrics 输出异常: %q", line)
	}
}

// 跨时区时间语义：metrics 里必须带 UTC Unix 秒与探针时区偏移。
func TestMLogSerializeTimeMetadata(t *testing.T) {
	item := &WebsiteItem{Website: &Website{}}
	now := time.Now()
	mLog := &MonitorLog{
		Time: now.Format("2006-01-02 15:04:05"), TimeUnix: now.Unix(), TZOffset: 480,
		Metrics: &RequestMetrics{},
	}
	line := string(item.mLogSerialize(mLog))
	parts := strings.Split(line, "|")
	if len(parts) != 20 {
		t.Fatalf("字段数=%d: %q", len(parts), line)
	}

	var m RequestMetrics
	if err := json.Unmarshal([]byte(parts[18]), &m); err != nil {
		t.Fatalf("metrics JSON 非法: %v", err)
	}
	if m.TimeUnix != now.Unix() || m.TZOffset != 480 {
		t.Fatalf("时间元数据未写入 metrics: %+v", m)
	}

	// 没显式设置 TimeUnix 时，按 Time 字符串兜底解析
	fallback := &MonitorLog{Time: "2026-12-05 10:00:00", Metrics: &RequestMetrics{}}
	line = string(item.mLogSerialize(fallback))
	parts = strings.Split(line, "|")
	m = RequestMetrics{}
	if err := json.Unmarshal([]byte(parts[18]), &m); err != nil {
		t.Fatalf("fallback metrics JSON 非法: %v", err)
	}
	if m.TimeUnix <= 0 {
		t.Fatalf("Time 字符串兜底未生成 Unix 时间戳: %+v", m)
	}
}

// 协议转义：Message 里带 "|" 或换行时，字段布局必须仍然稳定。
func TestMLogSerializeEscapesSeparators(t *testing.T) {
	item := &WebsiteItem{Website: &Website{}}
	mLog := &MonitorLog{
		LogType: "Alert", Time: "2026-12-05 10:00:00", HostId: "h1", Host: "https://a.com",
		UriType: URIHealth, Uri: "https://a.com", UriCode: 0, UriMs: 0,
		Msg:     "请求失败，err=Get \"https://a.com/?a=1|b=2\":\n i/o timeout",
		Metrics: &RequestMetrics{},
	}

	line := string(item.mLogSerialize(mLog))
	parts := strings.Split(line, "|")
	if len(parts) != 20 {
		t.Fatalf("字段数=%d want 20，Message 里的分隔符未转义: %q", len(parts), line)
	}
	if strings.Contains(line, "\n") {
		t.Fatalf("换行未被转义: %q", line)
	}
	if !strings.Contains(line, `\p`) || !strings.Contains(line, `\n`) {
		t.Fatalf("应包含 \\p / \\n 转义: %q", line)
	}
	// 转义后 message 仍在第 14 个字段
	if !strings.Contains(parts[13], "a=1") {
		t.Fatalf("Msg 字段错位: %q", parts[13])
	}
}

func TestSameTarget(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"https://a.com", "https://a.com/", true},
		{"https://A.com", "http://a.com", true},
		{"https://a.com/x", "https://a.com/y", true}, // 只比较 host
		{"https://a.com", "https://b.com", false},
		{"https://a.com", "https://a.com.evil.com", false},
		{"a.com", "a.com:443", false}, // 端口参与比较
		{"", "", true},
	}
	for _, c := range cases {
		if got := sameTarget(c.a, c.b); got != c.want {
			t.Errorf("sameTarget(%q,%q)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestNormalizeTarget(t *testing.T) {
	cases := map[string]string{
		"  HTTPS://A.COM/Path?q=1 ": "a.com",
		"a.com/":                    "a.com",
		"http://a.com:8080/x":       "a.com:8080",
		"":                          "",
	}
	for in, want := range cases {
		if got := normalizeTarget(in); got != want {
			t.Errorf("normalizeTarget(%q)=%q want %q", in, got, want)
		}
	}
}

// 首次到期后，每 MonitorRate 秒到期一次；RateItem 只由调度循环消费
func TestConsumeDue(t *testing.T) {
	item := &WebsiteItem{Website: &Website{MonitorRate: 3}}

	if !item.consumeDue() {
		t.Fatal("首个周期应到期")
	}
	for i := 0; i < 2; i++ {
		if item.consumeDue() {
			t.Fatalf("第 %d 次不应到期", i+1)
		}
	}
	if !item.consumeDue() {
		t.Fatal("间隔结束后应再次到期")
	}

	// MonitorRate 为 0 时按 30 秒兜底
	zero := &WebsiteItem{Website: &Website{MonitorRate: 0}}
	if !zero.consumeDue() {
		t.Fatal("0 频率首轮应到期")
	}
	if atomic.LoadInt64(&zero.RateItem) != 29 {
		t.Fatalf("兜底频率异常: %d", zero.RateItem)
	}
}
