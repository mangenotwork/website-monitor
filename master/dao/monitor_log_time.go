package dao

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/mangenotwork/common/utils"
	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

// logTimeMeta 探针 metrics JSON 里的规范化时间字段。
// 老探针没有这两个字段时返回 0，走旧的本地时间字符串路径。
type logTimeMeta struct {
	Timestamp int64 `json:"ts"`
	TZOffset  int   `json:"tzOffset"`
}

func parseLogTimeMeta(metrics string) *logTimeMeta {
	raw := strings.TrimSpace(metrics)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return nil
	}
	meta := &logTimeMeta{}
	if err := json.Unmarshal([]byte(raw), meta); err != nil {
		return nil
	}
	if meta.Timestamp <= 0 && meta.TZOffset == 0 {
		return nil
	}
	return meta
}

// NormalizeMonitorLogTime 把探针上报的本地时间归一化为 master 本地时间。
//
// 优先用 metrics 的 ts（UTC Unix 秒）；只有 tzOffset 没有 ts 时按偏移解析 Time；
// 两者都没有（老探针/老日志）则保持原样。返回 true 表示 Time 发生了变化，
// 调用方需要用 DataFormat 重新序列化日志行，保证写盘时间与报警时间一致。
func NormalizeMonitorLogTime(mLog *entity.MonitorLog) bool {
	if mLog == nil || strings.TrimSpace(mLog.Time) == "" {
		return false
	}

	ts := mLog.TimeUnix
	if ts <= 0 {
		meta := parseLogTimeMeta(mLog.Metrics)
		if meta == nil {
			return false
		}
		if meta.Timestamp > 0 {
			ts = meta.Timestamp
		} else if meta.TZOffset != 0 {
			// 只带时区偏移：按探针本地时区解析 Time，再转 UTC
			fixed := time.FixedZone("probe", meta.TZOffset*60)
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", mLog.Time, fixed); err == nil {
				ts = t.Unix()
			}
		}
	}
	if ts <= 0 {
		return false
	}

	t := time.Unix(ts, 0).In(time.Local)
	newTime := t.Format("2006-01-02 15:04:05")
	mLog.TimeUnix = ts
	if newTime == mLog.Time {
		return false
	}
	mLog.Time = newTime
	return true
}

// MonitorLogDay 返回归一化日志时间所属的 master 本地日期（YYYYMMDD）。
// 日志文件按这个日期命名，保证「行内日期 + 文件名日期」一致。
func MonitorLogDay(mLog *entity.MonitorLog) string {
	if mLog != nil {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(mLog.Time), time.Local); err == nil {
			return t.Format("20060102")
		}
	}
	return utils.NowDateLayout(constname.DayLayout)
}
