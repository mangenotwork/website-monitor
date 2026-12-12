package udpServer

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
	"website-monitor/master/stressguard"
)

// buildLineWithHost 构造一行含指定站点 host / 探针 IP 的上报，便于验证压测静默规则。
func buildLineWithHost(logType, hostID, host, uriType, uri string, code int, ms int64,
	msg, alertType, probe, monitorIP, metrics string) []byte {
	return []byte(fmt.Sprintf(
		"%s|2026-12-05 10:00:00|%s|%s|%s|%s|%d|%d|https://www.baidu.com|200|50|223.5.5.5|6|%s|%s|%s|%s|中国 四川|%s|",
		logType, hostID, host, uriType, uri, code, ms, msg, alertType, probe, monitorIP, metrics))
}

// 压测期间的报警静默：内置探针超时/连接类静默，状态码类保留；
// 压测目标站点的所有报警静默；外部探针监测其他站点完全不受影响。
func TestMonitorRseStressGuard(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-stress"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	// 该用例只验证压测静默规则，把确认次数设为 1 并关闭启动宽限，避免被降噪逻辑干扰
	if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, hostID, &entity.WebsiteAlarmRule{
		HealthFailN: 1, RecoverN: 1, WarmupSec: -1,
	}); err != nil {
		t.Fatal(err)
	}

	release := stressguard.Begin("guard-test-run", "https://stressed.com")
	defer release()

	newestLog := func() *entity.MonitorLog {
		t.Helper()
		list := dao.NewMonitorLogDao().ReadLog(hostID, time.Now().Format("20060102"))
		if len(list) == 0 {
			t.Fatal("没有读到日志")
		}
		return list[0]
	}
	alertCount := func() int {
		t.Helper()
		list, err := dao.NewAlert().GetList()
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	// 1. 内置探针 + 超时报警 + 非目标站点：降级为带标注的 Info，不报警、不写状态
	MonitorRse(nil, client(), buildLineWithHost("Alert", hostID, "https://other.com", "Health",
		"https://other.com", 0, 0, "请求超时 : timeout", "timeout", "内置探针", "127.0.0.1", "{}"))
	l := newestLog()
	if l.LogType != "Info" || !strings.Contains(l.Msg, "压测期间") || !strings.Contains(l.Msg, "请求超时") {
		t.Fatalf("内置探针超时报警应降级并标注: %+v", l)
	}
	if l.ClientIP == "" {
		t.Fatal("降级后重新序列化的日志应保留客户端地址")
	}
	if n := alertCount(); n != 0 {
		t.Fatalf("降级日志不应写入报警: %d", n)
	}
	if statuses, _ := dao.GetMonitorStatuses(); len(statuses) != 0 {
		t.Fatalf("降级日志不应创建站点状态: %+v", statuses)
	}

	// 2. 内置探针 + 状态码报警 + 非目标站点：属于站点的明确响应，保留报警
	MonitorRse(nil, client(), buildLineWithHost("Alert", hostID, "https://other.com", "Random",
		"https://other.com/x", 503, 900, "请求失败，状态码:503", "code", "内置探针", "127.0.0.1", "{}"))
	if l = newestLog(); l.LogType != "Alert" {
		t.Fatalf("状态码报警不应被静默: %+v", l)
	}
	if n := alertCount(); n != 1 {
		t.Fatalf("状态码报警应写入 1 条报警，实际 %d", n)
	}

	// 3. 外部探针 + 压测目标站点：不管报警类型都静默
	MonitorRse(nil, client(), buildLineWithHost("Alert", hostID, "https://stressed.com", "Random",
		"https://stressed.com/x", 503, 900, "请求失败，状态码:503", "code", "p1", "1.2.3.4", "{}"))
	if l = newestLog(); l.LogType != "Info" || !strings.Contains(l.Msg, "压测目标站点") {
		t.Fatalf("目标站点的报警应被静默: %+v", l)
	}
	if n := alertCount(); n != 1 {
		t.Fatalf("目标站点报警不应新增报警记录，实际 %d", n)
	}

	// 4. 外部探针 + 其他站点：不受压测影响，照常报警
	MonitorRse(nil, client(), buildLineWithHost("Alert", hostID, "https://other.com", "Random",
		"https://other.com/y", 404, 40, "请求失败，状态码:404", "code", "p1", "1.2.3.4", "{}"))
	if l = newestLog(); l.LogType != "Alert" {
		t.Fatalf("外部探针监测其他站点应照常报警: %+v", l)
	}
	if n := alertCount(); n != 2 {
		t.Fatalf("外部探针监测其他站点应新增报警，实际 %d", n)
	}

	// 5. 压测目标站点的 Health 超时：同样静默，且不改站点状态
	MonitorRse(nil, client(), buildLineWithHost("Alert", hostID, "https://stressed.com", "Health",
		"https://stressed.com", 0, 0, "请求超时 : timeout", "timeout", "内置探针", "127.0.0.1", "{}"))
	if l = newestLog(); l.LogType != "Info" || !strings.Contains(l.Msg, "压测期间") {
		t.Fatalf("目标站点 Health 报警应被静默: %+v", l)
	}
	if statuses, _ := dao.GetMonitorStatuses(); len(statuses) != 0 {
		t.Fatalf("目标站点降级 Health 不应创建状态: %+v", statuses)
	}
}
