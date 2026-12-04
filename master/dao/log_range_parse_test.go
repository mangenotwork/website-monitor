package dao

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mangenotwork/common/conf"
)

func TestParseLogTime(t *testing.T) {
	cases := []struct {
		in      string
		hasTime bool
		want    string
	}{
		{"2026-12-01", false, "2026-12-01T00:00:00"},
		{"20261201", false, "2026-12-01T00:00:00"},
		{"2026-12-01 10:20:30", true, "2026-12-01T10:20:30"},
		{"2026-12-01 10:20", true, "2026-12-01T10:20:00"},
		{"2026-12-01T10:20:30", true, "2026-12-01T10:20:30"},
		{" 2026-12-01 ", false, "2026-12-01T00:00:00"},
	}
	for _, c := range cases {
		got, hasTime, err := ParseLogTime(c.in)
		if err != nil {
			t.Fatalf("ParseLogTime(%q) err=%v", c.in, err)
		}
		if hasTime != c.hasTime {
			t.Fatalf("ParseLogTime(%q) hasTime=%v want %v", c.in, hasTime, c.hasTime)
		}
		if got.Format("2006-01-02T15:04:05") != c.want {
			t.Fatalf("ParseLogTime(%q)=%v want %s", c.in, got, c.want)
		}
	}

	for _, bad := range []string{"", "   ", "2026-13-01", "2026-12-32", "abc", "12/01/2026"} {
		if _, _, err := ParseLogTime(bad); err == nil {
			t.Fatalf("非法时间 %q 应返回错误", bad)
		}
	}
}

func TestFormatLogPoint(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 20, 30, 0, time.Local)
	if got := formatLogPoint(ts, true); got != "2026-12-01 10:20:30" {
		t.Fatalf("带时间格式=%q", got)
	}
	if got := formatLogPoint(ts, false); got != "2026-12-01" {
		t.Fatalf("日期格式=%q", got)
	}
}

func TestNormalizeGranularity(t *testing.T) {
	cases := []struct {
		in   string
		days int
		want string
	}{
		{"raw", 1, "raw"},
		{"raw", 3, "hour"}, // 原始点太多，降级到小时
		{"raw", 2, "raw"},
		{"hour", 30, "hour"},
		{"hour", 100, "day"}, // 跨度太大
		{"day", 100, "day"},
		{"day", 500, "week"},
		{"week", 400, "week"},
		{"month", 900, "month"},
		{"", 1, "raw"},
		{"", 2, "hour"},
		{"", 30, "day"},
		{"", 100, "week"},
		{"", 400, "month"},
		{" RAW ", 1, "raw"},
	}
	for _, c := range cases {
		if got := normalizeGranularity(c.in, c.days); got != c.want {
			t.Errorf("normalizeGranularity(%q,%d)=%q want %q", c.in, c.days, got, c.want)
		}
	}
}

func TestBucketTime(t *testing.T) {
	ts := time.Date(2026, 12, 3, 15, 42, 33, 0, time.Local) // 周四

	if got := bucketTime(ts, "hour").Format("15:04:05"); got != "15:00:00" {
		t.Fatalf("hour 桶=%s", got)
	}
	if got := bucketTime(ts, "day").Format("2006-01-02 15:04:05"); got != "2026-12-03 00:00:00" {
		t.Fatalf("day 桶=%s", got)
	}
	// 周一为一周起点
	if got := bucketTime(ts, "week").Format("2006-01-02"); got != "2026-11-30" {
		t.Fatalf("week 桶=%s", got)
	}
	if got := bucketTime(ts, "month").Format("2006-01-02"); got != "2026-12-01" {
		t.Fatalf("month 桶=%s", got)
	}
	if got := bucketTime(ts, "unknown"); !got.Equal(ts) {
		t.Fatalf("未知粒度应原样返回: %v", got)
	}
}

func TestP95FromHist(t *testing.T) {
	if got := p95FromHist(make([]int64, 6001), 0); got != 0 {
		t.Fatalf("count=0 应返回 0: %d", got)
	}

	hist := make([]int64, 6001)
	// 95 个 100ms（idx 10），5 个 500ms（idx 50） => p95 应为 100
	hist[10] = 95
	hist[50] = 5
	if got := p95FromHist(hist, 100); got != 100 {
		t.Fatalf("p95=%d want 100", got)
	}

	// 全部集中在最后一档时返回上限
	top := make([]int64, 6001)
	top[6000] = 10
	if got := p95FromHist(top, 10); got != 60000 {
		t.Fatalf("p95 上限=%d want 60000", got)
	}

	// 累计数不足时兜底 60000
	if got := p95FromHist(hist, 1000); got != 60000 {
		t.Fatalf("累计不足时应兜底 60000: %d", got)
	}
}

func TestAggregateRangeInvalidParams(t *testing.T) {
	d := NewMonitorLogDao()

	if _, err := d.AggregateRange("h1", "bad-date", "2026-12-01", "Health", "raw"); err == nil {
		t.Fatal("开始时间非法应报错")
	}
	if _, err := d.AggregateRange("h1", "2026-12-01", "bad", "Health", "raw"); err == nil {
		t.Fatal("结束时间非法应报错")
	}
	if _, err := d.AggregateRange("h1", "2026-12-02", "2026-12-01", "Health", "raw"); err == nil {
		t.Fatal("结束早于开始应报错")
	}
	if _, err := d.AggregateRange("h1", "2020-01-01", "2026-12-01", "Health", "raw"); err == nil {
		t.Fatal("超过最大天数应报错")
	}
}

// 无日志文件时应返回空结果而不是报错
func TestAggregateRangeNoFile(t *testing.T) {
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("dao") })
	conf.InitConf("./conf/")

	res, err := NewMonitorLogDao().AggregateRange("no-such-host", "2026-12-01", "2026-12-01", "Health", "raw")
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 0 || len(res.List) != 0 {
		t.Fatalf("空结果异常: %+v", res)
	}
	if res.Metrics == nil || res.Metrics.Total != 0 {
		t.Fatalf("metrics 应为空统计: %+v", res.Metrics)
	}
	// 没有样本时不应把可用率算成 0 或 NaN
	if res.Metrics.Availability != 0 {
		t.Fatalf("可用率=%v want 0", res.Metrics.Availability)
	}
}

// 可用率口径：4xx 视为“服务可达”，超时/5xx/连接失败才算不可用；
// 探针字段缺失时回退到 MonitorIP。
func TestAggregateRangeAvailabilityAndProbe(t *testing.T) {
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("dao") })
	conf.InitConf("./conf/")
	if err := os.MkdirAll("./log", 0o755); err != nil {
		t.Fatal(err)
	}

	const hostID = "testavail"
	file := filepath.Join("log", hostID+"_20261205.log")
	t.Cleanup(func() { _ = os.Remove(file) })

	lines := []string{
		// 200 正常，p1
		"Info|2026-12-05 10:00:00|" + hostID + "|https://a.com|Health|https://a.com|200|100|https://www.baidu.com|200|50|223.5.5.5|0|passed||p1|||{}|",
		// 404：服务可达
		"Alert|2026-12-05 10:00:05|" + hostID + "|https://a.com|Health|https://a.com|404|120|https://www.baidu.com|200|50|223.5.5.5|0|请求失败，状态码:404|code|p1|||{}|",
		// 503：不可用
		"Alert|2026-12-05 10:00:10|" + hostID + "|https://a.com|Health|https://a.com|503|130|https://www.baidu.com|200|50|223.5.5.5|0|请求失败，状态码:503|code|p1|||{}|",
		// 超时：code=0，不可用；MonitorName 为空，回退到 MonitorIP
		"Alert|2026-12-05 10:00:15|" + hostID + "|https://a.com|Health|https://a.com|0|0|https://www.baidu.com|200|50|223.5.5.5|0|请求超时|timeout||9.9.9.9|||{}|",
	}
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := NewMonitorLogDao().AggregateRange(hostID, "2026-12-05", "2026-12-05", "Health", "raw")
	if err != nil {
		t.Fatal(err)
	}
	m := res.Metrics
	if m.Total != 4 || m.Up != 2 || m.Alert != 3 {
		t.Fatalf("统计异常: %+v", m)
	}
	if m.Availability != 50 {
		t.Fatalf("可用率=%v want 50", m.Availability)
	}
	if m.Probes["p1"] != 3 || m.Probes["9.9.9.9"] != 1 {
		t.Fatalf("探针归属异常: %+v", m.Probes)
	}
	// 图表只包含 ms>0 的样本
	if res.Count != 3 {
		t.Fatalf("响应曲线样本=%d want 3", res.Count)
	}
}
