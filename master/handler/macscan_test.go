package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"website-monitor/master/mactask"
	"website-monitor/monitor/macscan"
)

func TestParseMacScanParam(t *testing.T) {
	param, err := parseMacScanParam(newGinCtx(t,
		`{"target":"192.168.1.0/24","timeoutMs":300,"concurrency":32}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.Target != "192.168.1.0/24" || param.TimeoutMs != 300 || param.Concurrency != 32 {
		t.Fatalf("解析结果异常: %+v", param)
	}

	bad := []string{
		`{}`,
		`{"target":"not-a-target"}`,
		`{"target":"10.0.0.0/8"}`,
		`{"target":"192.168.1.0/24","timeoutMs":50}`,
		`{"target":"192.168.1.0/24","concurrency":-1}`,
		`{"target":"192.168.1.0/24","concurrency":129}`,
		`{"target":"192.168.1.0/24","timeoutMs":3000,"concurrency":1}`,
	}
	for _, body := range bad {
		if _, err := parseMacScanParam(newGinCtx(t, body)); err == nil {
			t.Errorf("参数应被拒绝: %s", body)
		}
	}

	// 默认值
	param, err = parseMacScanParam(newGinCtx(t, `{"target":"127.0.0.1"}`))
	if err != nil || param.TimeoutMs != macscan.DefaultTimeoutMs || param.Concurrency != macscan.DefaultConcurrency {
		t.Fatalf("默认值异常: %+v err=%v", param, err)
	}
}

// 远端执行节点不在线时应明确拒绝。
func TestMacScanStartRejectsOfflineMonitor(t *testing.T) {
	ctx, w := newPortScanCtx(t, http.MethodPost, "/api/tool/macscan/start",
		`{"target":"127.0.0.1","monitor":"ghost-node"}`, nil)
	MacScanStart(ctx)
	if !strings.Contains(w.Body.String(), "不在线") {
		t.Fatalf("离线探针未拒绝: %s", w.Body.String())
	}
}

func TestMacScanStatusUnknownTask(t *testing.T) {
	ctx, w := newPortScanCtx(t, http.MethodGet, "/api/tool/macscan/status/not-exists", "",
		gin.Params{{Key: "taskId", Value: "not-exists"}})
	MacScanStatus(ctx)
	if !strings.Contains(w.Body.String(), "任务不存在") {
		t.Fatalf("未知任务未报错: %s", w.Body.String())
	}
}

// 本机扫描：启动接口立即返回，轮询状态能拿到结果。
func TestMacScanStartLocal(t *testing.T) {
	ctx, w := newPortScanCtx(t, http.MethodPost, "/api/tool/macscan/start",
		`{"target":"127.0.0.1","timeoutMs":200,"concurrency":2}`, nil)
	MacScanStart(ctx)

	resp := &struct {
		Code int `json:"code"`
		Data struct {
			TaskID string `json:"taskId"`
		} `json:"data"`
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), resp); err != nil || resp.Code != 0 || resp.Data.TaskID == "" {
		t.Fatalf("启动失败: %s", w.Body.String())
	}
	id := resp.Data.TaskID

	deadline := time.Now().Add(5 * time.Second)
	for {
		statusCtx, statusW := newPortScanCtx(t, http.MethodGet, "/api/tool/macscan/status/"+id, "",
			gin.Params{{Key: "taskId", Value: id}})
		MacScanStatus(statusCtx)

		out := &struct {
			Code int `json:"code"`
			Data struct {
				Status string          `json:"status"`
				Error  string          `json:"error"`
				Result *macscan.Result `json:"result"`
			} `json:"data"`
		}{}
		_ = json.Unmarshal(statusW.Body.Bytes(), out)
		if out.Data.Status == mactask.StatusDone {
			if out.Data.Result == nil || out.Data.Result.Error != "" {
				t.Fatalf("扫描结果异常: %s", statusW.Body.String())
			}
			if out.Data.Result.Scanned != 1 {
				t.Fatalf("扫描地址数异常: %+v", out.Data.Result)
			}
			return
		}
		if out.Data.Status == mactask.StatusError {
			t.Fatalf("扫描失败: %s", out.Data.Error)
		}
		if time.Now().After(deadline) {
			t.Fatal("扫描未在 5s 内完成")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 探针任务通道：配置下发、结果回传与节点校验。
func TestMacScanTaskChannel(t *testing.T) {
	cfg := &macscan.Config{Target: "192.168.1.0/30", TimeoutMs: 300, Concurrency: 4}
	task := macScanTasks.Create("probe1", cfg)

	ctx, w := newPortScanCtx(t, http.MethodGet, "/data/macscan/task/"+task.ID, "",
		gin.Params{{Key: "taskId", Value: task.ID}})
	MacScanTaskData(ctx)
	out := &struct {
		Code int `json:"code"`
		Data struct {
			Target string `json:"target"`
		} `json:"data"`
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil || out.Code != 0 || out.Data.Target != cfg.Target {
		t.Fatalf("配置下发异常: %s", w.Body.String())
	}

	// 节点不匹配
	ctx, w = newPortScanCtx(t, http.MethodPost, "/data/macscan/result",
		`{"taskId":"`+task.ID+`","monitor":"probe2","result":{"target":"192.168.1.0/30","hosts":[]}}`, nil)
	MacScanTaskResult(ctx)
	if !strings.Contains(w.Body.String(), "任务执行节点不匹配") {
		t.Fatalf("节点不匹配未拒绝: %s", w.Body.String())
	}

	// 正确节点回传
	ctx, w = newPortScanCtx(t, http.MethodPost, "/data/macscan/result",
		`{"taskId":"`+task.ID+`","monitor":"probe1","result":{"target":"192.168.1.0/30","hosts":[{"ip":"192.168.1.1","mac":"00:11:22:33:44:55"}],"scanned":2,"found":1}}`, nil)
	MacScanTaskResult(ctx)
	if !strings.Contains(w.Body.String(), `"code": 0`) {
		t.Fatalf("回传结果失败: %s", w.Body.String())
	}
	if done, ok := macScanTasks.Get(task.ID); !ok || done.Status != mactask.StatusDone || done.Result == nil {
		t.Fatalf("任务状态异常: %+v", done)
	}
}
