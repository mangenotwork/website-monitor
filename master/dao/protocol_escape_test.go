package dao

import (
	"strings"
	"testing"

	"website-monitor/master/entity"
)

func TestLogFieldEscapeRoundTrip(t *testing.T) {
	cases := []string{
		"",
		"passed",
		"请求失败，状态码:503",
		"a|b",
		`C:\path\file`,
		"line1\nline2",
		"cr\rlf",
		`mix|\\|\n`,
		"中文|管道符",
	}
	for _, in := range cases {
		escaped := escapeLogField(in)
		if got := unescapeLogField(escaped); got != in {
			t.Errorf("round trip 失败: %q -> %q -> %q", in, escaped, got)
		}
	}
}

// 转义后的消息不能再包含裸分隔符
func TestEscapeLogFieldRemovesSeparators(t *testing.T) {
	out := escapeLogField("a|b\nc")
	if strings.Contains(out, "|") || strings.Contains(out, "\n") {
		t.Fatalf("仍含裸分隔符: %q", out)
	}
}

// 历史数据里的未知转义保持原样，避免把 Windows 路径吃掉
func TestUnescapeKeepsUnknownEscape(t *testing.T) {
	if got := unescapeLogField(`C:\temp`); got != `C:\temp` {
		t.Fatalf("未知转义应保留: %q", got)
	}
}

// 解析一行被转义的日志：Msg 应还原为带 | 和换行的原文
func TestParseEscapedLogLine(t *testing.T) {
	d := new(monitorLogDao)
	line := "Alert|2026-12-05 10:00:00|h1|https://a.com|Health|https://a.com|0|0|" +
		"https://www.baidu.com|200|50|223.5.5.5|6|" +
		escapeLogField("请求失败|换行\n第二行") + "|err|p1|1.2.3.4|中国 四川|{}|127.0.0.1:5555|"

	mLog := d.ToMonitorLogObj(line)
	if mLog == nil {
		t.Fatal("解析失败")
	}
	if mLog.Msg != "请求失败|换行\n第二行" {
		t.Fatalf("Msg 未还原: %q", mLog.Msg)
	}
	if mLog.ClientIP != "127.0.0.1:5555" {
		t.Fatalf("ClientIP 错位: %q", mLog.ClientIP)
	}
}

// DataFormat 写出的行必须能被自己解析回来（含特殊字符）
func TestDataFormatEscapesFields(t *testing.T) {
	d := new(monitorLogDao)
	src := &entity.MonitorLog{
		LogType: "Alert", Time: "2026-12-05 10:00:00", HostId: "h1", Host: "https://a.com",
		UriType: "Health", Uri: "https://a.com/?a=1|b=2", UriCode: 0, UriMs: 0,
		Msg:       "请求失败|第二行\n结束",
		AlertType: "err", MonitorName: "p1", MonitorIP: "1.2.3.4", MonitorAddr: "中国 四川",
		Metrics: "{}",
	}

	line := d.DataFormat(src)
	if strings.Count(line, "|") != 19 {
		t.Fatalf("分隔符数量被字段内容污染: %q", line)
	}

	got := d.ToMonitorLogObj(line)
	if got == nil {
		t.Fatal("解析失败")
	}
	if got.Msg != src.Msg || got.Uri != src.Uri {
		t.Fatalf("字段还原异常: msg=%q uri=%q", got.Msg, got.Uri)
	}
}
