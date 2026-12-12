package udpServer

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// 对照组异常不报警：只落系统日志，并且连续次数递增。
func TestMonitorRseSystemLogNoAlert(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-syslog"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	var webhookHits int32
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload dao.WebhookPayload
		_ = json.Unmarshal(body, &payload)
		if payload.Event == "alert" {
			atomic.AddInt32(&webhookHits, 1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()

	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })

	if err := dao.DB.Set(dao.WebSiteTable, hostID, &entity.Website{
		Host: "https://syslog.example.com", HostID: hostID,
		WebhookURL: webhook.URL, Created: time.Now().Unix() - 7200,
	}); err != nil {
		t.Fatal(err)
	}

	// 连续 3 条「系统日志」：对照组基线异常，连续次数依次为 1/2/3
	for i := 1; i <= 3; i++ {
		msg := "网络基线异常（连续第 " + itoa(i) + " 次）：对照组异常: 状态码=500"
		MonitorRse(nil, client(), buildLine("System", hostID, "Probe",
			"https://syslog.example.com", 0, 0, msg, "", "p1", "{}"))
	}

	// 1. 一条报警都不应产生
	if alerts, _ := dao.NewAlert().GetList(); len(alerts) != 0 {
		t.Fatalf("系统日志不应产生报警，实际 %d 条: %+v", len(alerts), alerts)
	}
	// 2. 也不应触发 Webhook
	time.Sleep(300 * time.Millisecond)
	if h := atomic.LoadInt32(&webhookHits); h != 0 {
		t.Fatalf("系统日志不应触发 Webhook，实际 %d 次", h)
	}
	// 3. 站点状态表不应被写（基线异常不代表站点故障）
	if st, _ := dao.GetMonitorStatuses(); len(st) != 0 {
		t.Fatalf("系统日志不应写站点状态: %+v", st)
	}

	// 4. 三条日志都应落盘，类型为 System，并带连续次数
	list := dao.NewMonitorLogDao().ReadLog(hostID, time.Now().Format("20060102"))
	if len(list) != 3 {
		t.Fatalf("日志行数=%d want 3", len(list))
	}
	seen := map[int]bool{}
	for _, l := range list {
		if l.LogType != "System" {
			t.Fatalf("日志类型应为 System: %+v", l)
		}
		if !strings.Contains(l.Msg, "连续第") {
			t.Fatalf("系统日志应带连续次数: %q", l.Msg)
		}
		seen[streakOf(l.Msg)] = true
	}
	if !seen[1] || !seen[2] || !seen[3] {
		t.Fatalf("连续次数应覆盖 1/2/3，实际 %v", seen)
	}
}

// 系统日志不会出现在报警列表里（用报警分段筛选也查不到）。
func TestSystemLogNotInAlertSegments(t *testing.T) {
	enterMasterDir(t)

	const hostID = "ingest-syslog-seg"
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog(hostID)
	})

	MonitorRse(nil, client(), buildLine("System", hostID, "Probe", "https://a.com",
		0, 0, "网络基线异常（连续第 1 次）：对照组异常: 状态码=502", "", "p1", "{}"))

	page, err := dao.NewAlert().Page(1, 50, dao.AlertFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 {
		t.Fatalf("系统日志不应进入报警列表，实际 %d 条: %+v", page.Total, page.List)
	}
}

func streakOf(msg string) int {
	for i := 0; i < len(msg); i++ {
		if msg[i] < '0' || msg[i] > '9' {
			continue
		}
		n := 0
		for ; i < len(msg) && msg[i] >= '0' && msg[i] <= '9'; i++ {
			n = n*10 + int(msg[i]-'0')
		}
		return n
	}
	return 0
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	return out
}
