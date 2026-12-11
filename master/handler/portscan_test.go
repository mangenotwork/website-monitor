package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/dao"
	"website-monitor/master/porttask"
	"website-monitor/monitor/portscan"
)

func newPortScanCtx(t *testing.T, method, path, body string, params gin.Params) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	return &ginHelper.GinCtx{Context: c}, w
}

func allowPrivatePortScan(t *testing.T) {
	t.Helper()
	dao.SetAllowPrivateTargets(true)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(false) })
}

func TestNormalizePortScanHost(t *testing.T) {
	cases := map[string]string{
		"example.com":              "example.com",
		" https://example.com/x ":  "example.com",
		"http://example.com:8080/": "",
		"example.com/path":         "",
		"127.0.0.1":                "127.0.0.1",
		"[::1]":                    "::1",
		"example.com:443":          "",
		"user@example.com":         "",
	}
	for raw, want := range cases {
		got, err := normalizePortScanHost(raw)
		if want == "" {
			if err == nil {
				t.Errorf("normalizePortScanHost(%q) 应报错, got=%q", raw, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("normalizePortScanHost(%q)=%q err=%v want %q", raw, got, err, want)
		}
	}
}

func TestParsePortScanParam(t *testing.T) {
	allowPrivatePortScan(t)

	param, ports, err := parsePortScanParam(newGinCtx(t,
		`{"host":"127.0.0.1","protocol":"udp","ports":"53,80-81","timeoutMs":500,"concurrency":4}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.Host != "127.0.0.1" || param.Protocol != portscan.ProtocolUDP ||
		len(ports) != 3 || ports[0] != 53 || ports[1] != 80 || ports[2] != 81 {
		t.Fatalf("解析结果异常: %+v ports=%v", param, ports)
	}

	bad := []string{
		`{}`,
		`{"host":"http://127.0.0.1:8080/x","ports":"80"}`,
		`{"host":"127.0.0.1","protocol":"icmp","ports":"80"}`,
		`{"host":"127.0.0.1","ports":""}`,
		`{"host":"127.0.0.1","ports":"80","timeoutMs":100}`,
		`{"host":"127.0.0.1","ports":"80","concurrency":-1}`,
		`{"host":"127.0.0.1","ports":"80","concurrency":101}`,
	}
	for _, body := range bad {
		if _, _, err := parsePortScanParam(newGinCtx(t, body)); err == nil {
			t.Errorf("参数应被拒绝: %s", body)
		}
	}

	// 默认值
	param, ports, err = parsePortScanParam(newGinCtx(t, `{"host":"127.0.0.1","ports":"443"}`))
	if err != nil || param.Protocol != portscan.ProtocolTCP ||
		param.TimeoutMs != portscan.DefaultTimeoutMs || param.Concurrency != portscan.DefaultConcurrency {
		t.Fatalf("默认值异常: %+v", param)
	}
	_ = ports
}

// SYN 半开扫描与普通端口扫描共用参数校验，protocol=syn 应被接受并原样下发。
func TestParsePortScanParamSYN(t *testing.T) {
	allowPrivatePortScan(t)

	param, ports, err := parsePortScanParam(newGinCtx(t,
		`{"host":"127.0.0.1","protocol":"syn","ports":"80,443","timeoutMs":500,"concurrency":4}`))
	if err != nil {
		t.Fatal(err)
	}
	if param.Protocol != portscan.ProtocolSYN || len(ports) != 2 || ports[0] != 80 || ports[1] != 443 {
		t.Fatalf("SYN 参数解析异常: %+v ports=%v", param, ports)
	}
}

// 端口扫描/SYN 是局域网诊断工具，内网目标不应再被请求器的 SSRF 策略拦截。
func TestParsePortScanParamAllowsPrivateTarget(t *testing.T) {
	old := dao.AllowPrivateTargets()
	dao.SetAllowPrivateTargets(false)
	t.Cleanup(func() { dao.SetAllowPrivateTargets(old) })

	param, ports, err := parsePortScanParam(newGinCtx(t,
		`{"host":"10.0.40.9","protocol":"syn","ports":"80,443"}`))
	if err != nil {
		t.Fatalf("内网目标应允许扫描: %v", err)
	}
	if param.Host != "10.0.40.9" || param.Protocol != portscan.ProtocolSYN || len(ports) != 2 {
		t.Fatalf("解析结果异常: %+v ports=%v", param, ports)
	}
}

// 大端口列表不应被拒绝，耗时超过阈值只返回 warning。
func TestParsePortScanParamLargePortRange(t *testing.T) {
	param, ports, err := parsePortScanParam(newGinCtx(t,
		`{"host":"10.0.40.9","ports":"1-20000","timeoutMs":1000,"concurrency":20}`))
	if err != nil {
		t.Fatalf("1-20000 不应被拒绝: %v", err)
	}
	if len(ports) != 20000 || param.Host != "10.0.40.9" {
		t.Fatalf("端口解析异常: n=%d param=%+v", len(ports), param)
	}

	cfg := &portscan.Config{Ports: ports, TimeoutMs: param.TimeoutMs, Concurrency: param.Concurrency}
	if warning := portScanEstimateWarning(cfg); warning == "" {
		t.Fatal("大端口列表应给出耗时提示")
	}
	if warning := portScanEstimateWarning(&portscan.Config{Ports: []int{80}, TimeoutMs: 1000, Concurrency: 20}); warning != "" {
		t.Fatalf("小端口列表不应提示耗时: %q", warning)
	}
}

// 远端执行节点不在线时应明确拒绝，而不是创建永远 pending 的任务。
func TestPortScanStartRejectsOfflineMonitor(t *testing.T) {
	allowPrivatePortScan(t)

	ctx, w := newPortScanCtx(t, http.MethodPost, "/api/tool/portscan/start",
		`{"host":"127.0.0.1","protocol":"tcp","ports":"80","monitor":"ghost-node"}`, nil)
	PortScanStart(ctx)
	if !strings.Contains(w.Body.String(), "不在线") {
		t.Fatalf("离线探针未拒绝: %s", w.Body.String())
	}
}

func TestPortScanStatusUnknownTask(t *testing.T) {
	ctx, w := newPortScanCtx(t, http.MethodGet, "/api/tool/portscan/status/not-exists", "",
		gin.Params{{Key: "taskId", Value: "not-exists"}})
	PortScanStatus(ctx)
	if !strings.Contains(w.Body.String(), "任务不存在") {
		t.Fatalf("未知任务未报错: %s", w.Body.String())
	}
}

// 本机扫描：启动接口立即返回，轮询状态能拿到最终结果。
func TestPortScanStartLocal(t *testing.T) {
	allowPrivatePortScan(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	u := srv.URL
	u = strings.TrimPrefix(u, "http://")
	colon := strings.LastIndex(u, ":")
	port := u[colon+1:]
	if _, err := strconv.Atoi(port); err != nil {
		t.Fatalf("测试端口异常: %s", port)
	}

	ctx, w := newPortScanCtx(t, http.MethodPost, "/api/tool/portscan/start",
		`{"host":"127.0.0.1","protocol":"tcp","ports":"`+port+`","timeoutMs":500,"concurrency":2}`, nil)
	PortScanStart(ctx)

	resp := &ginHelper.ResponseJson{}
	if err := json.Unmarshal(w.Body.Bytes(), resp); err != nil {
		t.Fatalf("响应解析失败: %v %s", err, w.Body.String())
	}
	if resp.Code != 0 {
		t.Fatalf("启动失败: %s", w.Body.String())
	}
	id := resp.Date.(map[string]interface{})["taskId"].(string)

	deadline := time.Now().Add(5 * time.Second)
	for {
		statusCtx, statusW := newPortScanCtx(t, http.MethodGet, "/api/tool/portscan/status/"+id, "",
			gin.Params{{Key: "taskId", Value: id}})
		PortScanStatus(statusCtx)

		out := &struct {
			Code int `json:"code"`
			Data struct {
				Status string           `json:"status"`
				Error  string           `json:"error"`
				Result *portscan.Result `json:"result"`
			} `json:"data"`
		}{}
		_ = json.Unmarshal(statusW.Body.Bytes(), out)
		if out.Data.Status == porttask.StatusDone {
			if out.Data.Result == nil || len(out.Data.Result.Ports) != 1 || out.Data.Result.Ports[0].State != portscan.StateOpen {
				t.Fatalf("扫描结果异常: %+v", out.Data.Result)
			}
			return
		}
		if out.Data.Status == porttask.StatusError {
			t.Fatalf("扫描失败: %s", out.Data.Error)
		}
		if time.Now().After(deadline) {
			t.Fatal("扫描未在 5s 内完成")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 探针任务通道：配置只下发 Config；结果回传后任务完成，节点不匹配会被拒绝。
func TestPortScanTaskChannel(t *testing.T) {
	cfg := &portscan.Config{Host: "example.com", Protocol: portscan.ProtocolTCP, Ports: []int{80}, TimeoutMs: 500, Concurrency: 1}
	task := portScanTasks.Create("probe1", cfg)

	ctx, w := newPortScanCtx(t, http.MethodGet, "/data/portscan/task/"+task.ID, "",
		gin.Params{{Key: "taskId", Value: task.ID}})
	PortScanTaskData(ctx)
	out := &struct {
		Code int `json:"code"`
		Data struct {
			Host  string `json:"host"`
			Ports []int  `json:"ports"`
		} `json:"data"`
	}{}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatalf("配置解析失败: %v %s", err, w.Body.String())
	}
	if out.Code != 0 || out.Data.Host != "example.com" || len(out.Data.Ports) != 1 || out.Data.Ports[0] != 80 {
		t.Fatalf("下发的配置异常: %s", w.Body.String())
	}

	// 节点不匹配应被拒绝
	ctx, w = newPortScanCtx(t, http.MethodPost, "/data/portscan/result",
		`{"taskId":"`+task.ID+`","monitor":"probe2","result":{"host":"example.com","ports":[]}}`, nil)
	PortScanTaskResult(ctx)
	if !strings.Contains(w.Body.String(), "任务执行节点不匹配") {
		t.Fatalf("节点不匹配未拒绝: %s", w.Body.String())
	}

	// 正确节点回传后任务完成
	ctx, w = newPortScanCtx(t, http.MethodPost, "/data/portscan/result",
		`{"taskId":"`+task.ID+`","monitor":"probe1","result":{"host":"example.com","protocol":"tcp","resolvedIp":"1.2.3.4","ports":[{"port":80,"state":"open","ms":12}],"open":1}}`, nil)
	PortScanTaskResult(ctx)
	if !strings.Contains(w.Body.String(), `"code": 0`) {
		t.Fatalf("回传结果失败: %s", w.Body.String())
	}
	if done, ok := portScanTasks.Get(task.ID); !ok || done.Status != porttask.StatusDone || done.Result == nil {
		t.Fatalf("任务状态异常: %+v", done)
	}
}
