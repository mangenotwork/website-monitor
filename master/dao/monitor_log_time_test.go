package dao

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"website-monitor/master/entity"
)

func TestNormalizeMonitorLogTimeByTimestamp(t *testing.T) {
	ts := time.Date(2026, 12, 15, 4, 0, 0, 0, time.UTC).Unix()
	mLog := &entity.MonitorLog{
		Time:     "2026-12-15 04:00:00",
		TimeUnix: ts,
		TZOffset: 0,
		Metrics:  `{"ts":1750000000,"tzOffset":0}`,
	}

	NormalizeMonitorLogTime(mLog)
	want := time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04:05")
	if mLog.Time != want || mLog.TimeUnix != ts {
		t.Fatalf("归一化结果异常: time=%q want=%q ts=%d", mLog.Time, want, mLog.TimeUnix)
	}
	if got := MonitorLogDay(mLog); got != time.Unix(ts, 0).In(time.Local).Format("20060102") {
		t.Fatalf("日志日期=%q", got)
	}
}

func TestNormalizeMonitorLogTimeByOffset(t *testing.T) {
	// 探针在 UTC+8，本地时间 12:00 对应 UTC 04:00；metrics 只有时区偏移没有 ts
	probeLoc := time.FixedZone("probe", 8*3600)
	localTime := time.Date(2026, 12, 15, 12, 0, 0, 0, probeLoc)
	ts := localTime.Unix()

	mLog := &entity.MonitorLog{Time: "2026-12-15 12:00:00", Metrics: `{"tzOffset":480}`}
	NormalizeMonitorLogTime(mLog)
	if mLog.TimeUnix != ts {
		t.Fatalf("偏移解析出的时间戳=%d want %d", mLog.TimeUnix, ts)
	}
	want := time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04:05")
	if mLog.Time != want {
		t.Fatalf("归一化本地时间=%q want %q", mLog.Time, want)
	}
}

func TestNormalizeOldLogNoop(t *testing.T) {
	mLog := &entity.MonitorLog{Time: "2026-12-15 10:00:00", Metrics: `{"dnsMs":5}`}
	if NormalizeMonitorLogTime(mLog) {
		t.Fatal("老日志没有时间元数据时不应改写")
	}
	if mLog.Time != "2026-12-15 10:00:00" || mLog.TimeUnix != 0 {
		t.Fatalf("老日志被改动: %+v", mLog)
	}
}

func TestToMonitorLogObjTimeMetadata(t *testing.T) {
	ts := time.Date(2026, 12, 15, 4, 0, 0, 0, time.UTC).Unix()
	metrics := `{"ts":` + strconv.FormatInt(ts, 10) + `,"tzOffset":480,"dnsMs":5}`
	line := strings.Join([]string{
		"Info", "2026-12-15 12:00:00", "h1", "https://a.com", "Health", "https://a.com",
		"200", "100", "", "0", "0", "", "0", "passed", "", "p1", "1.2.3.4", "中国 四川",
		metrics,
	}, "|") + "|"

	mLog := NewMonitorLogDao().ToMonitorLogObj(line)
	if mLog == nil {
		t.Fatal("合法日志行解析失败")
	}
	if mLog.TimeUnix != ts || mLog.TZOffset != 480 {
		t.Fatalf("日志时间元数据未还原: %+v", mLog)
	}
}
