package handler

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mangenotwork/common/ginHelper"

	"website-monitor/master/scantask"
	"website-monitor/monitor/icmpscan"
	"website-monitor/monitor/wwwscan"
)

func postCtx(t *testing.T, path, body string) *ginHelper.GinCtx {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "taskId", Value: ""}}
	return &ginHelper.GinCtx{Context: c}
}

// ICMP 参数：默认值、范围校验、非法目标。
func TestParseIcmpScanParam(t *testing.T) {
	cfg, monitor, err := parseIcmpScanParam(postCtx(t, "/api/tool/icmp/start", `{"target":"10.0.0.0/30"}`))
	if err != nil {
		t.Fatalf("默认参数应通过: %v", err)
	}
	if cfg.TimeoutMs != icmpscan.DefaultTimeoutMs || cfg.Count != icmpscan.DefaultCount ||
		cfg.Concurrency != icmpscan.DefaultConcurrency {
		t.Fatalf("默认值异常: %+v", cfg)
	}
	if monitor != "" {
		t.Fatalf("未指定探针时应为 master 本机: %q", monitor)
	}

	// 显式参数与探针
	cfg, monitor, err = parseIcmpScanParam(postCtx(t, "/api/tool/icmp/start",
		`{"target":"10.0.0.1","timeoutMs":500,"count":5,"concurrency":64,"monitor":"p1"}`))
	if err != nil {
		t.Fatalf("显式参数应通过: %v", err)
	}
	if cfg.TimeoutMs != 500 || cfg.Count != 5 || cfg.Concurrency != 64 || monitor != "p1" {
		t.Fatalf("显式参数未保留: %+v monitor=%q", cfg, monitor)
	}

	// master 别名归一成空（表示本机）
	_, monitor, err = parseIcmpScanParam(postCtx(t, "/api/tool/icmp/start", `{"target":"10.0.0.1","monitor":"master"}`))
	if err != nil {
		t.Fatal(err)
	}
	if monitor != "" {
		t.Fatalf("master 应归一为空: %q", monitor)
	}

	bad := []string{
		`{"target":""}`,
		`{"target":"10.0.0.0/8"}`,                        // 超上限
		`{"target":"10.0.0.1","timeoutMs":100}`,          // 超时过小
		`{"target":"10.0.0.1","timeoutMs":9000}`,         // 超时过大
		`{"target":"10.0.0.1","count":0,"timeoutMs":-1}`, // 负数
		`{"target":"10.0.0.1","count":11}`,               // 次数超限
		`{"target":"10.0.0.1","concurrency":300}`,        // 并发超限
		`{"target":"not-a-real-cidr/x"}`,
	}
	for _, body := range bad {
		if _, _, err := parseIcmpScanParam(postCtx(t, "/api/tool/icmp/start", body)); err == nil {
			t.Errorf("应被拒绝: %s", body)
		}
	}
}

// WWW 参数：默认端口、路径归一、范围校验。
func TestParseWwwScanParam(t *testing.T) {
	cfg, monitor, err := parseWwwScanParam(postCtx(t, "/api/tool/wwwscan/start", `{"host":"example.com"}`))
	if err != nil {
		t.Fatalf("默认参数应通过: %v", err)
	}
	if len(cfg.Ports) != len(wwwscan.DefaultPorts) {
		t.Fatalf("未指定端口时应使用默认端口: %+v", cfg.Ports)
	}
	if cfg.TimeoutMs != wwwscan.DefaultTimeoutMs || cfg.Concurrency != wwwscan.DefaultConcurrency {
		t.Fatalf("默认值异常: %+v", cfg)
	}
	if monitor != "" {
		t.Fatalf("未指定探针时应为本机: %q", monitor)
	}

	// 自定义端口与路径
	cfg, _, err = parseWwwScanParam(postCtx(t, "/api/tool/wwwscan/start",
		`{"host":"https://example.com/x","ports":"80,443,8000-8001","path":"health","monitor":"p1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "example.com" {
		t.Fatalf("host 未归一: %q", cfg.Host)
	}
	if len(cfg.Ports) != 4 {
		t.Fatalf("端口数=%d want 4", len(cfg.Ports))
	}
	if cfg.Path != "/health" {
		t.Fatalf("路径未补前导斜杠: %q", cfg.Path)
	}

	bad := []string{
		`{"host":""}`,
		`{"host":"example.com","ports":"0"}`,
		`{"host":"example.com","ports":"80,443","timeoutMs":100}`,
		`{"host":"example.com","timeoutMs":20000}`,
		`{"host":"example.com","concurrency":100}`,
		`{"host":"ftp://example.com"}`,
	}
	for _, body := range bad {
		if _, _, err := parseWwwScanParam(postCtx(t, "/api/tool/wwwscan/start", body)); err == nil {
			t.Errorf("应被拒绝: %s", body)
		}
	}
}

// 端口数量上限：超过 MaxPorts 要拒绝。
func TestParseWwwScanParamPortCap(t *testing.T) {
	// 301 个端口（10000-10300）
	if _, _, err := parseWwwScanParam(postCtx(t, "/x", `{"host":"example.com","ports":"10000-10300"}`)); err == nil {
		t.Fatal("301 个端口应被拒绝")
	}
	// 正好 200 个允许
	if _, _, err := parseWwwScanParam(postCtx(t, "/x", `{"host":"example.com","ports":"10000-10199"}`)); err != nil {
		t.Fatalf("200 个端口应允许: %v", err)
	}
}

// ICMP 本机执行：任务完成并能从状态接口读到结果。
func TestIcmpScanLocalEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 注入假 ping，避免 CI 没有原始套接字权限
	restore := icmpscan.SetPingForTest(func(ip net.IP, timeout time.Duration, count int) ([]float64, int, error) {
		rtts := make([]float64, 0, count)
		for i := 0; i < count; i++ {
			rtts = append(rtts, 8)
		}
		return rtts, 64, nil
	})
	t.Cleanup(restore)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/tool/icmp/start",
		strings.NewReader(`{"target":"127.0.0.1","count":2,"concurrency":2,"timeoutMs":500}`))
	c.Request.Header.Set("Content-Type", "application/json")

	IcmpScanStart(&ginHelper.GinCtx{Context: c})

	var start struct {
		Code int `json:"code"`
		Data struct {
			TaskID string `json:"taskId"`
			Mode   string `json:"mode"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &start); err != nil {
		t.Fatalf("解析启动响应失败: %v body=%s", err, w.Body.String())
	}
	if start.Code != 0 || start.Data.TaskID == "" {
		t.Fatalf("启动失败: %s", w.Body.String())
	}
	if start.Data.Mode != "master" {
		t.Fatalf("应为本机模式: %+v", start.Data)
	}

	// 轮询直到完成
	taskID := start.Data.TaskID
	var final *struct {
		Status string           `json:"status"`
		Result *icmpscan.Result `json:"result"`
	}
	for i := 0; i < 100; i++ {
		w2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(w2)
		c2.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
		c2.Params = gin.Params{{Key: "taskId", Value: taskID}}
		IcmpScanStatus(&ginHelper.GinCtx{Context: c2})

		var st struct {
			Data struct {
				Status string           `json:"status"`
				Result *icmpscan.Result `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w2.Body.Bytes(), &st); err != nil {
			t.Fatalf("解析状态失败: %v", err)
		}
		final = &st.Data
		if st.Data.Status == scantask.StatusDone || st.Data.Status == scantask.StatusError {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if final == nil || final.Status != scantask.StatusDone {
		t.Fatalf("任务未完成: %+v", final)
	}
	if final.Result == nil || final.Result.Total != 1 || final.Result.Alive != 1 {
		t.Fatalf("结果异常: %+v", final.Result)
	}
}

// WWW 本机执行：对 httptest 服务采集指纹。
func TestWwwScanLocalEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "nginx")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>T</title></head></html>`))
	}))
	defer srv.Close()

	host, port := splitHostPort(t, srv.URL)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/tool/wwwscan/start",
		strings.NewReader(`{"host":"`+host+`","ports":"`+port+`","timeoutMs":3000}`))
	c.Request.Header.Set("Content-Type", "application/json")

	WwwScanStart(&ginHelper.GinCtx{Context: c})

	var start struct {
		Code int `json:"code"`
		Data struct {
			TaskID string `json:"taskId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &start); err != nil || start.Code != 0 {
		t.Fatalf("启动失败: %s", w.Body.String())
	}

	taskID := start.Data.TaskID
	var final *struct {
		Status string          `json:"status"`
		Result *wwwscan.Result `json:"result"`
	}
	for i := 0; i < 100; i++ {
		w2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(w2)
		c2.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
		c2.Params = gin.Params{{Key: "taskId", Value: taskID}}
		WwwScanStatus(&ginHelper.GinCtx{Context: c2})

		var st struct {
			Data struct {
				Status string          `json:"status"`
				Result *wwwscan.Result `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w2.Body.Bytes(), &st); err != nil {
			t.Fatalf("解析状态失败: %v", err)
		}
		final = &st.Data
		if st.Data.Status == scantask.StatusDone || st.Data.Status == scantask.StatusError {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if final == nil || final.Status != scantask.StatusDone {
		t.Fatalf("任务未完成: %+v", final)
	}
	if final.Result == nil || final.Result.Open != 1 {
		t.Fatalf("结果异常: %+v", final.Result)
	}
	svc := final.Result.Services[0]
	if svc.Code != 200 || svc.Server == "" || svc.Title != "T" {
		t.Fatalf("指纹异常: %+v", svc)
	}
}

func splitHostPort(t *testing.T, rawURL string) (string, string) {
	t.Helper()
	raw := strings.TrimPrefix(rawURL, "http://")
	i := strings.LastIndex(raw, ":")
	if i < 0 {
		t.Fatalf("无法解析测试地址: %s", rawURL)
	}
	return raw[:i], raw[i+1:]
}

// 探针拉取与回传：走 /data 接口的完整链路。
func TestIcmpTaskDataAndResult(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 造一个远程任务
	cfg := &icmpscan.Config{Target: "10.0.0.1", TimeoutMs: 500, Count: 1, Concurrency: 1}
	task := icmpTasks.Create(scantask.KindIcmp, "p1", cfg, 5*60*1e9)

	// 拉取配置
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/data/icmp/task/"+task.ID, nil)
	c.Params = gin.Params{{Key: "taskId", Value: task.ID}}
	IcmpScanTaskData(&ginHelper.GinCtx{Context: c})
	if w.Code != http.StatusOK {
		t.Fatalf("拉取配置状态码=%d body=%s", w.Code, w.Body.String())
	}

	// 错误节点回传应被拒绝
	body := `{"taskId":"` + task.ID + `","monitor":"p2","result":{"total":1}}`
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/data/icmp/result", strings.NewReader(body))
	c2.Request.Header.Set("Content-Type", "application/json")
	IcmpScanTaskResult(&ginHelper.GinCtx{Context: c2})

	var reply struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &reply)
	if reply.Code == 0 {
		t.Fatalf("错误节点不应被接受: %s", w2.Body.String())
	}

	// 正确节点回传
	body = `{"taskId":"` + task.ID + `","monitor":"p1","result":{"target":"10.0.0.1","total":1,"alive":1}}`
	w3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(w3)
	c3.Request = httptest.NewRequest(http.MethodPost, "/data/icmp/result", strings.NewReader(body))
	c3.Request.Header.Set("Content-Type", "application/json")
	IcmpScanTaskResult(&ginHelper.GinCtx{Context: c3})

	_ = json.Unmarshal(w3.Body.Bytes(), &reply)
	if reply.Code != 0 {
		t.Fatalf("正确回传应成功: %s", w3.Body.String())
	}

	got, ok := icmpTasks.Get(task.ID)
	if !ok || got.Status != scantask.StatusDone {
		t.Fatalf("任务应完成: %+v", got)
	}
}

// WWW 任务类型隔离：用 ICMP 的 taskId 调 WWW 状态接口应报不存在。
func TestScanTaskKindIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := &wwwscan.Config{Host: "example.com", Ports: []int{80}, TimeoutMs: 1000, Concurrency: 1}
	task := wwwScanTasks.Create(scantask.KindWWW, "", cfg, 5*60*1e9)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	c.Params = gin.Params{{Key: "taskId", Value: task.ID}}
	IcmpScanStatus(&ginHelper.GinCtx{Context: c})

	var reply struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if reply.Code == 0 {
		t.Fatal("ICMP 状态接口不应返回 WWW 任务")
	}
}
