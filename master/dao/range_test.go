package dao

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mangenotwork/common/conf"
)

func logLine(timeStr, uriType string, ms, contrastMs int) string {
	return fmt.Sprintf("Info|%s|testagg|https://x|%s|https://x|200|%d|https://www.baidu.com|200|%d|223.5.5.5|0|passed|||||",
		timeStr, uriType, ms, contrastMs)
}

func TestAggregateRange(t *testing.T) {
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir("dao") }()

	conf.InitConf("./conf/")
	if err := os.MkdirAll("./log", 0755); err != nil {
		t.Fatal(err)
	}

	day1 := filepath.Join("log", "testagg_20261201.log")
	day2 := filepath.Join("log", "testagg_20261202.log")
	defer os.Remove(day1)
	defer os.Remove(day2)

	lines1 := []string{
		logLine("2026-11-30 23:59:00", "Health", 999, 40), // 不在 12-01 当天，按天查询时应被过滤
		logLine("2026-12-01 00:05:00", "Health", 100, 50),
		logLine("2026-12-01 00:10:00", "Health", 200, 60),
		logLine("2026-12-01 00:15:00", "Health", 300, 70),
		logLine("2026-12-01 00:20:00", "Random", 888, 90), // URI 类型不匹配
		logLine("2026-12-01 00:25:00", "Health", 0, 80),   // ms=0 应跳过
	}
	lines2 := []string{
		logLine("2026-12-02 00:05:00", "Health", 400, 100),
		logLine("2026-12-02 00:10:00", "Health", 500, 110),
	}
	if err := os.WriteFile(day1, []byte(strings.Join(lines1, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(day2, []byte(strings.Join(lines2, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	dao := NewMonitorLogDao()

	raw, err := dao.AggregateRange("testagg", "2026-12-01", "2026-12-01", "Health", "raw")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("raw: count=%d list=%d p95=%d max=%d avg=%d gran=%s\n",
		raw.Count, len(raw.List), raw.P95, raw.Max, raw.Sum/maxInt64(raw.Count, 1), raw.Granularity)
	if raw.Count != 3 || len(raw.List) != 3 || raw.Max != 300 || raw.P95 != 300 || raw.Sum/raw.Count != 200 {
		t.Fatalf("raw 聚合异常: %+v", raw)
	}
	if raw.Granularity != "raw" || raw.Days != 1 {
		t.Fatalf("raw 元信息异常: %+v", raw)
	}
	if len(raw.ContrastList) != 4 || raw.ContrastList[3][1] != 80 {
		t.Fatalf("raw 对照组异常（站点失败时也应保留）: %v", raw.ContrastList)
	}

	twoDay, err := dao.AggregateRange("testagg", "2026-12-01", "2026-12-02", "Health", "day")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("day: count=%d list=%d max=%d gran=%s\n", twoDay.Count, len(twoDay.List), twoDay.Max, twoDay.Granularity)
	if twoDay.Count != 5 || len(twoDay.List) != 2 || twoDay.Max != 500 {
		t.Fatalf("day 聚合异常: %+v", twoDay)
	}
	if twoDay.List[0][1] != 300 || twoDay.List[1][1] != 500 {
		t.Fatalf("day 桶最大值异常: %v", twoDay.List)
	}
	if len(twoDay.ContrastList) != 2 || twoDay.ContrastList[0][1] != 80 || twoDay.ContrastList[1][1] != 110 {
		t.Fatalf("day 对照组异常: %v", twoDay.ContrastList)
	}

	hour, err := dao.AggregateRange("testagg", "2026-12-01", "2026-12-02", "Health", "hour")
	if err != nil {
		t.Fatal(err)
	}
	if len(hour.List) != 2 || hour.List[0][1] != 300 || hour.List[1][1] != 500 {
		t.Fatalf("hour 聚合异常: %v", hour.List)
	}

	year, err := dao.AggregateRange("testagg", "2026-01-01", "2026-12-31", "Health", "")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("year: days=%d count=%d list=%d gran=%s\n", year.Days, year.Count, len(year.List), year.Granularity)
	if year.Days != 365 || year.Granularity != "month" || year.Count != 6 || len(year.List) != 2 ||
		year.List[0][1] != 999 || year.List[1][1] != 500 {
		t.Fatalf("year 聚合异常: %+v", year)
	}
	if len(year.ContrastList) != 2 || year.ContrastList[0][1] != 40 || year.ContrastList[1][1] != 110 {
		t.Fatalf("year 对照组异常: %v", year.ContrastList)
	}

	// 精确到秒的“近 1 小时”范围
	hourRange, err := dao.AggregateRange("testagg", "2026-12-01 00:10:00", "2026-12-01 00:16:00", "Health", "raw")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("hour-range: count=%d max=%d start=%s end=%s days=%d\n",
		hourRange.Count, hourRange.Max, hourRange.Start, hourRange.End, hourRange.Days)
	if hourRange.Count != 2 || hourRange.Max != 300 || len(hourRange.ContrastList) != 2 ||
		hourRange.Start != "2026-12-01 00:10:00" || hourRange.End != "2026-12-01 00:16:00" {
		t.Fatalf("小时范围聚合异常: %+v", hourRange)
	}

	// 跨天的小时范围要同时读到两天的日志文件
	cross, err := dao.AggregateRange("testagg", "2026-12-01 23:50:00", "2026-12-02 00:10:00", "Health", "raw")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("cross-midnight: count=%d days=%d\n", cross.Count, cross.Days)
	if cross.Count != 2 || cross.Days != 2 {
		t.Fatalf("跨天小时范围异常: %+v", cross)
	}

	if _, err := dao.AggregateRange("testagg", "2026-12-02", "2026-12-01", "", ""); err == nil {
		t.Fatal("结束早于开始应报错")
	}
	if _, err := dao.AggregateRange("testagg", "2024-01-01", "2026-12-01", "", ""); err == nil {
		t.Fatal("超过 366 天应报错")
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
