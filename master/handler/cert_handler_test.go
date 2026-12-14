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

	"website-monitor/master/certtask"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

// setupCertTestDB 初始化临时 DB；返回清理函数由 t.Cleanup 注册。
func setupCertTestDB(t *testing.T) {
	t.Helper()
	const dbPath = "./_handler_cert_test.db"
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
}

func newCertCtx(t *testing.T, method, target, hostID string) (*ginHelper.GinCtx, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	if hostID != "" {
		c.Params = gin.Params{{Key: "hostId", Value: hostID}}
	}
	return &ginHelper.GinCtx{Context: c}, w
}

func addCertSite(t *testing.T, site *entity.Website, rule *entity.WebsiteAlarmRule) {
	t.Helper()
	if err := dao.DB.Set(dao.WebSiteTable, site.HostID, site); err != nil {
		t.Fatalf("写入站点失败: %v", err)
	}
	if rule != nil {
		rule.HostID = site.HostID
		rule.Host = site.Host
		if err := dao.DB.Set(dao.WebsiteAlarmRuleTable, site.HostID, rule); err != nil {
			t.Fatalf("写入报警规则失败: %v", err)
		}
	}
}

func TestDaysUntil(t *testing.T) {
	now := int64(1700000000)
	cases := []struct {
		notAfter int64
		want     int64
	}{
		{now + 30*86400, 30},
		{now + 30*86400 + 86399, 30}, // 不满一天向下取整
		{now, 0},
		{now - 1, -1}, // 过期按天向下取整
		{now - 86400 - 1, -2},
	}
	for _, c := range cases {
		if got := daysUntil(c.notAfter, now); got != c.want {
			t.Fatalf("daysUntil(%d)=%d want %d", c.notAfter-now, got, c.want)
		}
	}
}

func TestBuildCertItem(t *testing.T) {
	now := time.Now().Unix()
	site := &entity.Website{HostID: "h1", Host: "https://a.com", Notes: "A"}
	rule := &entity.WebsiteAlarmRule{SSLCertificateExpire: 14}

	// HTTP 站点
	httpItem := buildCertItem(&entity.Website{HostID: "h2", Host: "http://b.com"}, nil, nil,
		&entity.WebsiteInfo{HostID: "h2"}, now)
	if httpItem.Status != CertStatusNoHTTPS || httpItem.HTTPS {
		t.Fatalf("HTTP 证书状态异常: %+v", httpItem)
	}

	// HTTPS 但没有任何证书数据
	unchecked := buildCertItem(site, rule, nil, &entity.WebsiteInfo{HostID: "h1"}, now)
	if unchecked.Status != CertStatusUnchecked || unchecked.Source != "none" {
		t.Fatalf("未检测状态异常: %+v", unchecked)
	}

	// 探针数据更新：按探针剩余天数判断，详情来自旧采集
	probe := &certProbeSnapshot{Days: 5, TLSVersion: "TLS 1.3", At: now - 60, Probe: "p1"}
	info := &entity.WebsiteInfo{
		HostID: "h1", CollectedAt: now - 3600,
		SSLCertificateInfo: &entity.SSLCertificateInfo{
			NotAfter: now + 100*86400, Issuer: "CN=Old CA", DNSName: "a.com",
		},
	}
	item := buildCertItem(site, rule, probe, info, now)
	if item.Status != CertStatusWarn || item.Source != "probe" || item.Days != 5 {
		t.Fatalf("探针临期状态异常: %+v", item)
	}
	if !item.DetailStale {
		t.Fatalf("探针比采集新时应标记详情可能过期: %+v", item)
	}

	// 采集比探针新：以采集到期时间为准
	freshInfo := &entity.WebsiteInfo{
		HostID: "h1", CollectedAt: now - 60,
		SSLCertificateInfo: &entity.SSLCertificateInfo{NotAfter: now - 2*86400, Issuer: "CN=New CA"},
	}
	olderProbe := &certProbeSnapshot{Days: -1, TLSVersion: "TLS 1.2", At: now - 3600, Probe: "p1"}
	expiredItem := buildCertItem(site, rule, olderProbe, freshInfo, now)
	if expiredItem.Status != CertStatusExpired || expiredItem.Source != "collect" {
		t.Fatalf("采集已过期状态异常: %+v", expiredItem)
	}
	if expiredItem.Days >= 0 || expiredItem.Issuer != "CN=New CA" {
		t.Fatalf("过期天数或颁发者异常: %+v", expiredItem)
	}

	// 正常与阈值边界
	okItem := buildCertItem(site, rule, &certProbeSnapshot{Days: 90, TLSVersion: "TLS 1.3", At: now, Probe: "p1"}, nil, now)
	if okItem.Status != CertStatusOK || okItem.NotAfter != now+90*86400 {
		t.Fatalf("正常证书状态异常: %+v", okItem)
	}
	limitItem := buildCertItem(site, rule, &certProbeSnapshot{Days: 14, TLSVersion: "TLS 1.3", At: now, Probe: "p1"}, nil, now)
	if limitItem.Status != CertStatusWarn {
		t.Fatalf("剩余天数等于阈值应为临期: %+v", limitItem)
	}
}

func TestCertListHandler(t *testing.T) {
	setupCertTestDB(t)
	now := time.Now().Unix()

	// a：探针临期（先写采集信息并把采集时间调旧，确保列表以更新的探针样本为主）
	addCertSite(t, &entity.Website{HostID: "aaaa", Host: "https://a.example", Notes: "A", MonitorRate: 15},
		&entity.WebsiteAlarmRule{SSLCertificateExpire: 30})
	_ = dao.NewWebsite().SaveCertificateInfo("aaaa", &entity.SSLCertificateInfo{
		NotAfter: now + 5*86400, Issuer: "CN=CA A", DNSName: "a.example",
	})
	if info, _ := dao.NewWebsite().GetInfo("aaaa"); info != nil {
		info.CollectedAt = now - 3600
		_ = dao.DB.Set(dao.WebSiteInfoTable, "aaaa", info)
	}
	if err := dao.DB.Set(dao.WebsiteStatusTable, "aaaa|p1", &dao.MonitorStatus{
		HostID: "aaaa", Probe: "p1", CertDays: 5, CertTLSVersion: "TLS 1.3", CertAt: now - 30,
	}); err != nil {
		t.Fatal(err)
	}

	// b：只有采集数据，正常
	addCertSite(t, &entity.Website{HostID: "bbbb", Host: "https://b.example", Notes: "B"}, nil)
	_ = dao.NewWebsite().SaveCertificateInfo("bbbb", &entity.SSLCertificateInfo{
		NotAfter: now + 100*86400, Issuer: "CN=CA B",
	})

	// c：HTTP 站点
	addCertSite(t, &entity.Website{HostID: "cccc", Host: "http://c.example", Notes: "C"}, nil)

	// d：HTTPS 未检测
	addCertSite(t, &entity.Website{HostID: "dddd", Host: "https://d.example", Notes: "D"}, nil)

	ctx, w := newCertCtx(t, http.MethodGet, "/api/cert/list", "")
	CertList(ctx)

	var out struct {
		Code int         `json:"code"`
		Data CertListOut `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if out.Code != 0 {
		t.Fatalf("接口应成功: %s", w.Body.String())
	}

	s := out.Data.Summary
	if s.Total != 4 || s.HTTPS != 3 || s.OK != 1 || s.Warn != 1 || s.Unchecked != 1 || s.NoHTTPS != 1 {
		t.Fatalf("证书总览统计异常: %+v", s)
	}
	if len(out.Data.List) != 4 {
		t.Fatalf("列表行数=%d", len(out.Data.List))
	}

	byID := map[string]*CertItemOut{}
	for _, item := range out.Data.List {
		byID[item.HostID] = item
	}
	if a := byID["aaaa"]; a == nil || a.Status != CertStatusWarn || a.Days != 5 || a.Source != "probe" || a.Issuer != "CN=CA A" {
		t.Fatalf("站点 A 证书状态异常: %+v", a)
	}
	if b := byID["bbbb"]; b == nil || b.Status != CertStatusOK || b.Source != "collect" || b.Days < 90 {
		t.Fatalf("站点 B 证书状态异常: %+v", b)
	}
	if c := byID["cccc"]; c == nil || c.Status != CertStatusNoHTTPS || c.HTTPS {
		t.Fatalf("站点 C 证书状态异常: %+v", c)
	}
	if d := byID["dddd"]; d == nil || d.Status != CertStatusUnchecked {
		t.Fatalf("站点 D 证书状态异常: %+v", d)
	}
}

func TestCertCheckHandler(t *testing.T) {
	setupCertTestDB(t)

	// 本地 TLS 服务器：证书是自签的，GetCertificateInfo 只读证书不校验证书链
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	addCertSite(t, &entity.Website{HostID: "tls1", Host: srv.URL, Notes: "TLS"}, &entity.WebsiteAlarmRule{SSLCertificateExpire: 14})

	ctx, w := newCertCtx(t, http.MethodPost, "/api/cert/check/tls1", "tls1")
	CertCheck(ctx)

	var out struct {
		Code int         `json:"code"`
		Msg  string      `json:"msg"`
		Data CertItemOut `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	if out.Code != 0 {
		t.Fatalf("立即检测应成功: %s", w.Body.String())
	}
	if !out.Data.HTTPS || out.Data.Source != "collect" || out.Data.NotAfter <= 0 || out.Data.Days <= 0 {
		t.Fatalf("检测结果异常: %+v", out.Data)
	}

	info, err := dao.NewWebsite().GetInfo("tls1")
	if err != nil || info.SSLCertificateInfo == nil || info.SSLCertificateInfo.NotAfter <= 0 {
		t.Fatalf("检测结果未回写站点信息: %+v err=%v", info, err)
	}
	if info.CollectedAt <= 0 {
		t.Fatalf("采集时间未更新: %+v", info)
	}

	// HTTP 站点检测应给出明确错误
	addCertSite(t, &entity.Website{HostID: "http1", Host: "http://h.example"}, nil)
	ctx, w = newCertCtx(t, http.MethodPost, "/api/cert/check/http1", "http1")
	CertCheck(ctx)
	if body := w.Body.String(); !json.Valid([]byte(body)) || body == "" {
		t.Fatalf("HTTP 站点应返回 JSON 错误: %s", body)
	}
	if got := bodyOf(w); got == "" || !contains(got, "HTTP") {
		t.Fatalf("HTTP 站点错误提示异常: %s", got)
	}
}

// bodyOf 读取响应体，便于只做包含判断。
func bodyOf(w *httptest.ResponseRecorder) string { return w.Body.String() }

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestWebsiteListCertificateFields(t *testing.T) {
	setupCertTestDB(t)
	now := time.Now().Unix()

	addCertSite(t, &entity.Website{HostID: "aaaa", Host: "https://a.example", Notes: "A", MonitorRate: 15}, nil)
	addCertSite(t, &entity.Website{HostID: "bbbb", Host: "http://b.example", Notes: "B", MonitorRate: 15}, nil)
	if err := dao.DB.Set(dao.WebsiteStatusTable, "aaaa|p1", &dao.MonitorStatus{
		HostID: "aaaa", Probe: "p1", CertDays: 3, CertTLSVersion: "TLS 1.3", CertAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, w := newCertCtx(t, http.MethodGet, "/api/website/list", "")
	WebsiteList(ctx)

	var out struct {
		Code int                  `json:"code"`
		Data []WebsiteListOutItem `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析站点列表失败: %v body=%s", err, w.Body.String())
	}
	if out.Code != 0 || len(out.Data) != 2 {
		t.Fatalf("站点列表异常: %s", w.Body.String())
	}

	for _, item := range out.Data {
		switch item.HostID {
		case "aaaa":
			if item.CertStatus != CertStatusWarn || item.CertDays != 3 || item.CertTLS != "TLS 1.3" ||
				item.CertAt != now || item.CertLimit != int64(14) {
				t.Fatalf("HTTPS 站点证书字段异常: %+v", item)
			}
		case "bbbb":
			if item.CertStatus != CertStatusNoHTTPS || item.CertDays != 0 {
				t.Fatalf("HTTP 站点证书字段异常: %+v", item)
			}
		}
	}
}

func TestCertCheckAllAndTaskStatus(t *testing.T) {
	setupCertTestDB(t)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	addCertSite(t, &entity.Website{HostID: "tls1", Host: srv.URL, Notes: "TLS"}, nil)
	addCertSite(t, &entity.Website{HostID: "bad1", Host: "https://127.0.0.1:1", Notes: "连不上"}, nil)
	addCertSite(t, &entity.Website{HostID: "http1", Host: "http://h.example", Notes: "HTTP"}, nil)

	ctx, w := newCertCtx(t, http.MethodPost, "/api/cert/checkAll", "")
	CertCheckAll(ctx)

	var start struct {
		Code int `json:"code"`
		Data struct {
			TaskID string `json:"taskId"`
			Total  int    `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &start); err != nil {
		t.Fatalf("解析批量检测响应失败: %v body=%s", err, w.Body.String())
	}
	if start.Code != 0 || start.Data.TaskID == "" || start.Data.Total != 2 {
		t.Fatalf("批量检测启动异常: %s", w.Body.String())
	}

	// 等待后台任务完成（本地 TLS 与不可达地址都应很快）
	deadline := time.Now().Add(8 * time.Second)
	var task *certtask.Task
	for time.Now().Before(deadline) {
		task, _ = certTaskManager.Get(start.Data.TaskID)
		if task != nil && task.Status != certtask.StatusPending {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if task == nil || task.Status != certtask.StatusDone || task.Done != 2 || len(task.Results) != 2 {
		t.Fatalf("批量检测任务未正常完成: %+v", task)
	}

	okCount, errCount := 0, 0
	for _, r := range task.Results {
		if r.Status == "error" {
			errCount++
		} else {
			okCount++
		}
	}
	if okCount != 1 || errCount != 1 {
		t.Fatalf("批量检测结果异常: ok=%d err=%d results=%+v", okCount, errCount, task.Results)
	}

	// 任务状态接口
	ctx, w = newCertCtx(t, http.MethodGet, "/api/cert/task/"+start.Data.TaskID, "")
	ctx.Params = gin.Params{{Key: "taskId", Value: start.Data.TaskID}}
	CertTaskStatus(ctx)
	var taskOut struct {
		Code int `json:"code"`
		Data struct {
			Status string `json:"status"`
			Done   int    `json:"done"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &taskOut); err != nil || taskOut.Code != 0 ||
		taskOut.Data.Status != "done" || taskOut.Data.Done != 2 {
		t.Fatalf("任务状态接口异常: %s err=%v", w.Body.String(), err)
	}
}
