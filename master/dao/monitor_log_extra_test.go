package dao

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mangenotwork/common/conf"
	"website-monitor/master/entity"
)

// 进入 master 目录，让 conf 的 ./conf/ 与 ./log/ 相对路径可用。
func enterMasterDir(t *testing.T) {
	t.Helper()
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir("dao") })
	if err := os.MkdirAll("./log", 0o755); err != nil {
		t.Fatal(err)
	}
	conf.InitConf("./conf/")
}

// 旧探针格式：18 个字段 + master 追加的客户端地址
func TestParseMonitorLogLegacyFormat(t *testing.T) {
	d := new(monitorLogDao)
	line := "Info|2026-12-01 10:00:00|h1|https://a.com|Health|https://a.com|200|120|" +
		"https://www.baidu.com|200|50|223.5.5.5|6|passed||内置探针|||127.0.0.1:1234|"

	mLog := d.ToMonitorLogObj(line)
	if mLog == nil {
		t.Fatal("旧格式应能解析")
	}
	if mLog.UriCode != 200 || mLog.UriMs != 120 {
		t.Fatalf("code/ms 解析错误: %d/%d", mLog.UriCode, mLog.UriMs)
	}
	if mLog.Ping != "223.5.5.5" || mLog.PingMs != 6 {
		t.Fatalf("ping 解析错误: %s/%d", mLog.Ping, mLog.PingMs)
	}
	if mLog.AlertType != "" || mLog.Msg != "passed" {
		t.Fatalf("msg/alertType 解析错误: %q/%q", mLog.Msg, mLog.AlertType)
	}
	if mLog.Metrics != "" {
		t.Fatalf("旧格式不应有 metrics: %q", mLog.Metrics)
	}
	if mLog.ClientIP != "127.0.0.1:1234" {
		t.Fatalf("ClientIP=%q", mLog.ClientIP)
	}
}

// 新探针格式：第 19 个字段是 metrics JSON，客户端地址顺延到第 20 个
func TestParseMonitorLogNewFormat(t *testing.T) {
	d := new(monitorLogDao)
	metrics := `{"dnsMs":12,"connectMs":18,"tlsMs":26,"ttfbMs":630,"totalMs":780,"size":64213,"redirects":1,"certDays":23,"tlsVersion":"TLS1.3"}`
	line := "Alert|2026-12-01 10:00:05|h1|https://a.com|Health|https://a.com|503|980|" +
		"https://www.baidu.com|200|50|223.5.5.5|6|请求失败，状态码:503|code|内置探针|1.2.3.4|中国 四川|" +
		metrics + "|127.0.0.1:1234|"

	mLog := d.ToMonitorLogObj(line)
	if mLog == nil {
		t.Fatal("新格式应能解析")
	}
	if mLog.Metrics != metrics {
		t.Fatalf("metrics 未保留: %q", mLog.Metrics)
	}
	if mLog.ClientIP != "127.0.0.1:1234" {
		t.Fatalf("ClientIP 错位: %q", mLog.ClientIP)
	}
	if mLog.MonitorAddr != "中国 四川" {
		t.Fatalf("MonitorAddr 错位: %q", mLog.MonitorAddr)
	}
}

// 字段不足时应返回 nil，而不是带着空字段进入报警链路
func TestParseMonitorLogTooFewFields(t *testing.T) {
	d := new(monitorLogDao)
	cases := []string{
		"",
		"Info|2026-12-01 10:00:00|h1",
		"Info|2026-12-01 10:00:00|h1|https://a.com|Health|https://a.com|200|120|" +
			"https://www.baidu.com|200|50|223.5.5.5|6|passed||内置探针|",
	}
	for _, c := range cases {
		if mLog := d.ToMonitorLogObj(c); mLog != nil {
			t.Fatalf("字段不足应返回 nil: %q -> %+v", c, mLog)
		}
	}
}

// DataFormat 与 ToMonitorLogObj 必须能互相还原（含 metrics）。
func TestDataFormatRoundTrip(t *testing.T) {
	d := new(monitorLogDao)
	src := &entity.MonitorLog{
		LogType: "Alert", Time: "2026-12-01 10:00:05", HostId: "h1", Host: "https://a.com",
		UriType: "Health", Uri: "https://a.com", UriCode: 503, UriMs: 980,
		ContrastUri: "https://www.baidu.com", ContrastUriCode: 200, ContrastUriMs: 50,
		Ping: "223.5.5.5", PingMs: 6, Msg: "请求失败，状态码:503", AlertType: "code",
		MonitorName: "内置探针", MonitorIP: "1.2.3.4", MonitorAddr: "中国 四川",
		Metrics: `{"dnsMs":12,"ttfbMs":630}`,
	}

	line := d.DataFormat(src)
	got := d.ToMonitorLogObj(line)
	if got == nil {
		t.Fatalf("DataFormat 结果无法解析: %q", line)
	}

	// 逐字段比对，任何一个错位都能定位
	pairs := [][2]string{
		{src.LogType, got.LogType}, {src.Time, got.Time}, {src.HostId, got.HostId},
		{src.Host, got.Host}, {src.UriType, got.UriType}, {src.Uri, got.Uri},
		{src.ContrastUri, got.ContrastUri}, {src.Ping, got.Ping},
		{src.Msg, got.Msg}, {src.AlertType, got.AlertType},
		{src.MonitorName, got.MonitorName}, {src.MonitorIP, got.MonitorIP},
		{src.MonitorAddr, got.MonitorAddr}, {src.Metrics, got.Metrics},
	}
	for _, p := range pairs {
		if p[0] != p[1] {
			t.Fatalf("字段不一致: want %q got %q (line=%q)", p[0], p[1], line)
		}
	}
	if got.UriCode != src.UriCode || got.UriMs != src.UriMs ||
		got.ContrastUriCode != src.ContrastUriCode || got.ContrastUriMs != src.ContrastUriMs ||
		got.PingMs != src.PingMs {
		t.Fatalf("数值字段不一致: %+v", got)
	}
}

// DataFormat 在 Metrics 为空时也要留出占位，否则客户端地址会被当成 metrics。
func TestDataFormatWithoutMetrics(t *testing.T) {
	d := new(monitorLogDao)
	line := d.DataFormat(&entity.MonitorLog{
		LogType: "Info", Time: "2026-12-01 10:00:00", HostId: "h1", Host: "https://a.com",
		UriType: "Health", Uri: "https://a.com", UriCode: 200, UriMs: 100,
		Msg: "passed", MonitorName: "p1",
	})
	parts := strings.Split(line, "|")
	if len(parts) != 20 {
		t.Fatalf("字段数=%d want 20: %q", len(parts), line)
	}
	if parts[18] != "{}" {
		t.Fatalf("空 metrics 应写 {}，实际 %q", parts[18])
	}
}

// 尾部倒读：只返回最近 maxCount 行，且按时间倒序（新 -> 旧）
func TestReadLogTailWindow(t *testing.T) {
	enterMasterDir(t)

	const hostID = "testlogtail"
	file := filepath.Join("log", hostID+"_20261201.log")
	_ = os.Remove(file)
	t.Cleanup(func() { _ = os.Remove(file) })

	var b strings.Builder
	for i := 0; i < 420; i++ {
		b.WriteString(fmt.Sprintf(
			"Info|2026-12-01 %02d:%02d:%02d|%s|https://a.com|Health|https://a.com|200|%d|"+
				"https://www.baidu.com|200|50|223.5.5.5|0|passed||||||\n",
			(i/3600)%24, (i/60)%60, i%60, hostID, i))
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	list := NewMonitorLogDao().ReadLog(hostID, "20261201")
	if len(list) != 300 {
		t.Fatalf("返回行数=%d want 300", len(list))
	}
	// 最后写入的是 419，倒读时应该是第一条
	if list[0].UriMs != 419 {
		t.Fatalf("首条应为最新记录 419，实际 %d", list[0].UriMs)
	}
	if list[len(list)-1].UriMs != 120 {
		t.Fatalf("末条应为 120，实际 %d", list[len(list)-1].UriMs)
	}
}

// 日志文件不存在时应返回空切片而不是 nil，避免前端拿到 null
func TestReadLogMissingFile(t *testing.T) {
	enterMasterDir(t)
	list := NewMonitorLogDao().ReadLog("not-exists-host", "20260101")
	if list == nil {
		t.Fatal("应返回空切片而不是 nil")
	}
	if len(list) != 0 {
		t.Fatalf("不应有数据: %d", len(list))
	}
}

// Write + ReadLog 往返，确认写入的就是能解析的
func TestWriteThenReadLog(t *testing.T) {
	enterMasterDir(t)

	const hostID = "testlogwrite"
	d := NewMonitorLogDao()
	d.DeleteLog(hostID)
	t.Cleanup(func() { _ = d.DeleteLog(hostID) })

	day := time.Now().Format("20060102")
	line := "Info|" + time.Now().Format("2006-01-02 15:04:05") + "|" + hostID + "|https://a.com|Health|https://a.com|200|88|" +
		"https://www.baidu.com|200|50|223.5.5.5|0|passed||p1||"
	d.Write(hostID, line)

	list := d.ReadLog(hostID, day)
	if len(list) != 1 {
		t.Fatalf("读取行数=%d want 1", len(list))
	}
	if list[0].UriMs != 88 || list[0].MonitorName != "p1" {
		t.Fatalf("解析结果异常: %+v", list[0])
	}

	days, err := d.LogListDay(hostID)
	if err != nil || len(days) != 1 || days[0] != day {
		t.Fatalf("LogListDay=%v err=%v", days, err)
	}
}
