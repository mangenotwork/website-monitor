package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// 系统日志接口：只挑 System 行，并解析「连续第 N 次」「此前连续 N 次」。
func TestSystemLogHandler(t *testing.T) {
	const dbPath = "./_handler_syslog_test.db"
	_ = os.Remove(dbPath)
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		_ = dao.NewMonitorLogDao().DeleteLog("h-sys")
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	// 造日志文件：3 条系统日志 + 1 条普通日志
	logDao := dao.NewMonitorLogDao()
	hostID := "h-sys"
	data := []string{
		"System|2026-12-12 10:00:00|" + hostID + "|https://a.com|Probe|https://a.com|0|0||0|0||0|网络基线异常（连续第 2 次）：对照组异常: 状态码=502||p1|1.1.1.1||{}|",
		"System|2026-12-12 10:01:00|" + hostID + "|https://a.com|Probe|https://a.com|0|0||0|0||0|网络基线异常（连续第 3 次）：对照组异常: 状态码=502||p1|1.1.1.1||{}|",
		"System|2026-12-12 10:02:00|" + hostID + "|https://a.com|Probe|https://a.com|0|0||0|0||0|网络基线恢复正常（此前连续 3 次异常）||p1|1.1.1.1||{}|",
		"Info|2026-12-12 10:03:00|" + hostID + "|https://a.com|Health|https://a.com|200|80||200|200|||passed||p1|1.1.1.1||{}|",
	}
	for _, line := range data {
		logDao.Write(hostID, line)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	c.Params = gin.Params{{Key: "hostId", Value: hostID}}
	c.Request.URL.RawQuery = "day=" + time.Now().Format("20060102")

	SystemLog(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int `json:"code"`
		Data []struct {
			Time     string `json:"time"`
			Msg      string `json:"msg"`
			Streak   int    `json:"streak"`
			Recovery bool   `json:"recovery"`
			Monitor  string `json:"monitorName"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if reply.Code != 0 {
		t.Fatalf("接口应成功: %s", w.Body.String())
	}
	if len(reply.Data) != 3 {
		t.Fatalf("系统日志条数=%d want 3（普通日志不应混进来）", len(reply.Data))
	}

	// 按时间倒序：第一条是恢复记录
	var recovery *struct {
		Time     string `json:"time"`
		Msg      string `json:"msg"`
		Streak   int    `json:"streak"`
		Recovery bool   `json:"recovery"`
		Monitor  string `json:"monitorName"`
	}
	for i := range reply.Data {
		if reply.Data[i].Recovery {
			recovery = &reply.Data[i]
		}
	}
	if recovery == nil {
		t.Fatalf("应识别出恢复记录: %+v", reply.Data)
	}
	if recovery.Streak != 3 {
		t.Fatalf("恢复记录应解析出「此前连续 3 次」，实际 %d", recovery.Streak)
	}
	if recovery.Monitor != "p1" {
		t.Fatalf("应带探针名: %+v", recovery)
	}

	// 异常记录的连续次数应解析为 2 / 3
	streaks := map[int]bool{}
	for _, d := range reply.Data {
		if d.Recovery {
			continue
		}
		streaks[d.Streak] = true
	}
	if !streaks[2] || !streaks[3] {
		t.Fatalf("异常记录连续次数解析异常: %v", streaks)
	}
}

// 没有系统日志时返回空数组（而不是 null），前端好判断。
func TestSystemLogHandlerEmpty(t *testing.T) {
	const dbPath = "./_handler_syslog_empty_test.db"
	_ = os.Remove(dbPath)
	if dao.DB.Conn != nil {
		dao.DB.Close()
	}
	dao.DB.Path = dbPath
	dao.DB.Init()
	t.Cleanup(func() {
		dao.DB.Close()
		_ = os.Remove(dbPath)
	})

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	c.Params = gin.Params{{Key: "hostId", Value: "no-such-site"}}
	SystemLog(&ginHelper.GinCtx{Context: c})

	if body := w.Body.String(); !containsAll(body, `"data": []`) && !containsAll(body, `"data":[]`) {
		t.Fatalf("空结果应返回空数组: %s", body)
	}
}

func containsAll(haystack string, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}

var _ = entity.MonitorLog{}
