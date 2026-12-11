package stress

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func TestStatusMatches(t *testing.T) {
	cases := []struct {
		expect string
		code   int
		want   bool
	}{
		{"", 200, true},
		{"", 302, false},
		{"2xx", 201, true},
		{"2xx", 500, false},
		{"200", 200, true},
		{"200", 201, false},
		{"200,201,204", 204, true},
		{"200,201,204", 500, false},
		{"3xx", 302, true},
	}
	for _, c := range cases {
		if got := statusMatches(c.expect, c.code); got != c.want {
			t.Fatalf("statusMatches(%q,%d)=%v want %v", c.expect, c.code, got, c.want)
		}
	}
}

func TestBuildBody(t *testing.T) {
	if _, ct, err := buildBody(&entity.StressTestConfig{BodyType: "none"}); err != nil || ct != "" {
		t.Fatalf("none: %v %q", err, ct)
	}
	if body, ct, err := buildBody(&entity.StressTestConfig{BodyType: "json", BodyJSON: `{"a":1}`}); err != nil || string(body) != `{"a":1}` || ct != "application/json" {
		t.Fatalf("json: %v %q %q", err, body, ct)
	}
	if body, ct, err := buildBody(&entity.StressTestConfig{
		BodyType: "x-www-form-urlencoded",
		BodyForm: map[string]string{"a": "1", "b": "two"},
	}); err != nil || ct != "application/x-www-form-urlencoded" || len(body) == 0 {
		t.Fatalf("form: %v %q %q", err, body, ct)
	}
	if _, _, err := buildBody(&entity.StressTestConfig{BodyType: "yaml"}); err == nil {
		t.Fatal("未知 body 类型应报错")
	}
}

func TestCollectorSnapshot(t *testing.T) {
	c := newCollector(10)
	for i := 1; i <= 10; i++ {
		c.record(0, time.Duration(i)*time.Millisecond, 200, outcomeOK, "", "", 100)
	}
	m := c.snapshot(1000)
	if m.Total != 10 || m.Success != 10 || m.RPS != 10 || m.Bytes != 1000 {
		t.Fatalf("总量异常: %+v", m)
	}
	if m.Latency.MinMs != 1 || m.Latency.MaxMs != 10 || m.Latency.P50Ms != 5 ||
		m.Latency.P90Ms != 9 || m.Latency.P95Ms != 10 || m.Latency.P99Ms != 10 {
		t.Fatalf("分位值异常: %+v", m.Latency)
	}
	if m.Latency.AvgMs < 5.4 || m.Latency.AvgMs > 5.6 {
		t.Fatalf("平均值异常: %v", m.Latency.AvgMs)
	}
	if len(m.Timeline) != 2 || m.Timeline[0].Total != 10 || m.Timeline[0].RPS != 10 {
		t.Fatalf("时间轴异常: %+v", m.Timeline)
	}
}

func TestCollectorFailureAndErrors(t *testing.T) {
	c := newCollector(5)
	c.record(0, 10*time.Millisecond, 500, outcomeFailed, "", "", 10)
	c.record(1, 200*time.Millisecond, 0, outcomeError, "timeout", "context deadline exceeded", 0)
	m := c.snapshot(2000)
	if m.Total != 2 || m.Failed != 1 || m.Errors != 1 || m.Success != 0 {
		t.Fatalf("计数异常: %+v", m)
	}
	if m.StatusCodes[500] != 1 || m.ErrorTypes["timeout"] != 1 {
		t.Fatalf("分布异常: %+v %+v", m.StatusCodes, m.ErrorTypes)
	}
	if len(m.Timeline) != 3 || m.Timeline[1].Errors != 1 {
		t.Fatalf("timeout 未落到对应秒: %+v", m.Timeline)
	}
	if len(m.ErrorLogs) != 1 || m.ErrorLogs[0].Type != "timeout" ||
		!strings.Contains(m.ErrorLogs[0].Msg, "context deadline exceeded") {
		t.Fatalf("错误明细异常: %+v", m.ErrorLogs)
	}
}

// 相同错误合并计数；不同错误分别保留；快照是深拷贝；样本与信息长度都有上限。
func TestCollectorErrorLogs(t *testing.T) {
	c := newCollector(5)
	const refusedMsg = "dial tcp 127.0.0.1:80: connect: connection refused"

	c.record(1, 10*time.Millisecond, 0, outcomeError, "refused", refusedMsg, 0)
	c.record(2, 12*time.Millisecond, 0, outcomeError, "refused", refusedMsg, 0)
	c.record(3, 20*time.Millisecond, 0, outcomeError, "timeout", "context deadline exceeded", 0)

	m := c.snapshot(3000)
	if len(m.ErrorLogs) != 2 {
		t.Fatalf("应有 2 类错误样本: %+v", m.ErrorLogs)
	}

	var refused *entity.StressTestError
	for _, e := range m.ErrorLogs {
		if e.Type == "refused" {
			refused = e
		}
	}
	if refused == nil || refused.Count != 2 || refused.Msg != refusedMsg || refused.Second != 2 {
		t.Fatalf("相同错误应合并计数: %+v", refused)
	}

	// 快照必须是深拷贝，修改快照不能影响收集器
	refused.Count = 99
	m2 := c.snapshot(3000)
	for _, e := range m2.ErrorLogs {
		if e.Type == "refused" && e.Count == 99 {
			t.Fatal("snapshot 暴露了收集器内部指针")
		}
	}

	// 样本数量上限：超过后不再新增，但已有错误计数继续累加
	for i := 0; i < maxErrorSamples+10; i++ {
		c.record(4, time.Millisecond, 0, outcomeError, "other", "unique error "+strconv.Itoa(i), 0)
	}
	m3 := c.snapshot(5000)
	if len(m3.ErrorLogs) != maxErrorSamples {
		t.Fatalf("错误样本数量=%d want %d", len(m3.ErrorLogs), maxErrorSamples)
	}

	// 超长错误信息按字符截断，避免报告体积失控
	c2 := newCollector(5)
	longMsg := strings.Repeat("错", maxErrorMsgRunes+10)
	c2.record(4, time.Millisecond, 0, outcomeError, "tls", longMsg, 0)
	m4 := c2.snapshot(5000)
	var tlsErr *entity.StressTestError
	for _, e := range m4.ErrorLogs {
		if e.Type == "tls" {
			tlsErr = e
		}
	}
	if tlsErr == nil {
		t.Fatal("未记录 tls 错误样本")
	}
	if got := len([]rune(tlsErr.Msg)); got > maxErrorMsgRunes+1 {
		t.Fatalf("错误信息未截断: %d 字符", got)
	}
}

func TestClassifyError(t *testing.T) {
	cases := map[string]string{
		"context deadline exceeded":         "timeout",
		"Client.Timeout exceeded":           "timeout",
		"no such host":                      "dns",
		"tls: failed to verify certificate": "tls",
		"connection refused":                "refused",
		"connection reset by peer":          "reset",
		"unexpected EOF":                    "eof",
		"something else":                    "other",
	}
	for msg, want := range cases {
		if got := classifyError(errString(msg)); got != want {
			t.Fatalf("classifyError(%q)=%q want %q", msg, got, want)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
