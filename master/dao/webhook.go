package dao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"website-monitor/master/entity"

	"github.com/mangenotwork/common/log"
)

// WebhookEr 全局 Webhook 配置与发送接口。
// 站点级 URL 存在 entity.Website.WebhookURL，留空时回退到全局配置。
type WebhookEr interface {
	// Set 保存全局 Webhook 配置。
	Set(data *entity.Webhook) error

	// Get 读取全局 Webhook 配置。
	Get() (*entity.Webhook, error)

	// IsOpen 全局 Webhook 是否已开启且 URL 可用。
	IsOpen() bool

	// Check 校验并规范化配置。
	Check(data *entity.Webhook) error

	// Send 异步发送报警消息，不阻塞监测链路。
	Send(rawURL string, data *WebhookPayload)

	// SendSync 同步发送（测试接口用），返回接收端响应摘要。
	SendSync(rawURL string, cfg *entity.Webhook, data *WebhookPayload) (*WebhookSendResult, error)

	// SendTest 发送一条测试消息。
	SendTest(rawURL string, cfg *entity.Webhook) (*WebhookSendResult, error)
}

// NewWebhook 返回 Webhook DAO 实例。
func NewWebhook() WebhookEr {
	return new(webhookDao)
}

type webhookDao struct{}

const (
	webhookQueueSize = 256
	webhookWorkers   = 4
	webhookTimeout   = 10 * time.Second
	webhookRespLimit = 4096
)

// webhookJob 异步发送任务。
type webhookJob struct {
	url  string
	cfg  *entity.Webhook
	data *WebhookPayload
}

var (
	webhookQueue     = make(chan webhookJob, webhookQueueSize)
	webhookStartOnce sync.Once

	webhookHTTPClient = &http.Client{
		Timeout: webhookTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("Webhook 跳转次数超过 5 次")
			}
			// 重定向后的地址同样要过 SSRF 校验，避免用 302 绕过首次检查
			return CheckWebhookTarget(req.URL.String())
		},
	}
)

func startWebhookWorkers() {
	webhookStartOnce.Do(func() {
		for i := 0; i < webhookWorkers; i++ {
			go func() {
				for job := range webhookQueue {
					if _, err := sendWebhook(job.url, job.cfg, job.data); err != nil {
						log.Error("异步发送 Webhook 失败: ", err)
					}
				}
			}()
		}
	})
}

func (w *webhookDao) Set(data *entity.Webhook) error {
	if data == nil {
		return errors.New("Webhook 配置为空")
	}
	// 只做本地规范化与落库；目标可达性由 Check 校验（避免保存时依赖外网/解析）
	normalizeWebhook(data)
	return DB.Set(WebhookTable, WebhookConfKeyName, data)
}

func (w *webhookDao) Get() (*entity.Webhook, error) {
	data := &entity.Webhook{}
	if err := DB.Get(WebhookTable, WebhookConfKeyName, data); err != nil {
		normalizeWebhook(data)
		return data, err
	}
	normalizeWebhook(data)
	return data, nil
}

func (w *webhookDao) IsOpen() bool {
	data, err := w.Get()
	if err != nil {
		return false
	}
	return data.Open && data.URL != ""
}

func (w *webhookDao) Check(data *entity.Webhook) error {
	if data == nil {
		return errors.New("Webhook 配置为空")
	}
	data.URL = strings.TrimSpace(data.URL)
	if data.Open && data.URL == "" {
		return errors.New("开启 Webhook 通知后，URL 不能为空")
	}
	normalizeWebhook(data)
	if err := validateWebhookRequest(data); err != nil {
		return err
	}
	if data.URL == "" {
		return nil
	}
	return CheckWebhookTarget(data.URL)
}

// normalizeWebhook 补齐默认值并清理空白。
func normalizeWebhook(data *entity.Webhook) {
	if data == nil {
		return
	}
	data.URL = strings.TrimSpace(data.URL)
	data.Method = strings.ToUpper(strings.TrimSpace(data.Method))
	if data.Method == "" {
		data.Method = http.MethodPost
	}
	data.ContentType = strings.TrimSpace(data.ContentType)
	if data.ContentType == "" {
		data.ContentType = "application/json"
	}
	data.Body = strings.TrimSpace(data.Body)
	clean := make(map[string]string, len(data.Header))
	for k, v := range data.Header {

		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		clean[k] = strings.TrimSpace(v)
	}
	if len(clean) > 0 {
		data.Header = clean
	} else {
		data.Header = nil
	}
}

// validateWebhookRequest 校验方法、Content-Type 与请求体模板。
func validateWebhookRequest(data *entity.Webhook) error {
	if data == nil {
		return nil
	}
	switch data.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		return fmt.Errorf("不支持的请求方法: %s（可选 GET/POST/PUT/PATCH）", data.Method)
	}
	if data.Body != "" && data.Method == http.MethodGet {
		return errors.New("GET 请求不能带请求体，请改用 POST，或把参数写进 URL")
	}
	if data.Body != "" && strings.Contains(strings.ToLower(data.ContentType), "json") {
		// 模板里带占位符时无法直接校验，先做占位符替换再解析
		sample := renderWebhookTemplate(data.Body, &WebhookPayload{
			Event: "test", Host: "https://example.com", Msg: "test",
			Date: time.Now().Format("2006-01-02 15:04:05"),
		}, false)
		if !json.Valid([]byte(sample)) {
			return errors.New("请求体不是合法 JSON（模板替换后解析失败），请检查引号/逗号或改用自定义 Content-Type")
		}
	}
	for k := range data.Header {
		if strings.ContainsAny(k, " \t\r\n") || strings.Contains(k, ":") {
			return fmt.Errorf("请求头名称不合法: %q", k)
		}
	}
	return nil
}

// ValidateWebhookURL 只做格式校验；空地址表示未配置，直接通过。
func ValidateWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("Webhook URL 格式错误: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("Webhook URL 只支持 http/https")
	}
	if u.Host == "" {
		return errors.New("Webhook URL 缺少域名")
	}
	return nil
}

// CheckWebhookTarget 校验格式 + SSRF 目标限制。
// 与站点/请求器一致：默认禁止回环、内网与云元数据地址；
// 自建内网 Webhook 需在 app.yaml 设置 allowPrivateTargets: true。
func CheckWebhookTarget(raw string) error {
	if err := ValidateWebhookURL(raw); err != nil {
		return err
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return CheckURLAllowed(raw)
}

func (w *webhookDao) Send(rawURL string, data *WebhookPayload) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || data == nil {
		return
	}
	cfg, err := w.Get()
	if err != nil {
		cfg = &entity.Webhook{}
		normalizeWebhook(cfg)
	}
	// 站点级只覆盖 URL，方法/请求头/模板沿用全局配置
	cfgCopy := *cfg
	cfgCopy.URL = rawURL

	startWebhookWorkers()
	select {
	case webhookQueue <- webhookJob{url: rawURL, cfg: &cfgCopy, data: data}:
	default:
		log.Error("Webhook 队列已满，丢弃本次通知: ", rawURL)
	}
}

// WebhookSendResult 一次发送的结果摘要（页面「测试」直接展示，便于排错）。
type WebhookSendResult struct {
	URL          string `json:"url"`
	Method       string `json:"method"`
	Code         int    `json:"code"`
	Ms           int64  `json:"ms"`
	RequestBody  string `json:"requestBody"`
	ResponseBody string `json:"responseBody"`
	Message      string `json:"message"`
	OK           bool   `json:"ok"`
}

func (w *webhookDao) SendSync(rawURL string, cfg *entity.Webhook, data *WebhookPayload) (*WebhookSendResult, error) {
	if cfg == nil {
		cfg = &entity.Webhook{}
	}
	cfgCopy := *cfg
	cfgCopy.URL = rawURL
	normalizeWebhook(&cfgCopy)
	return sendWebhook(rawURL, &cfgCopy, data)
}

func (w *webhookDao) SendTest(rawURL string, cfg *entity.Webhook) (*WebhookSendResult, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("Webhook URL 不能为空")
	}
	return w.SendSync(rawURL, cfg, NewWebhookTestPayload())
}

// renderWebhookTemplate 替换占位符。
// jsonEscaped=true 时按 JSON 字符串转义（用于插进 JSON 请求体），否则用原始文本。
func renderWebhookTemplate(tpl string, data *WebhookPayload, jsonEscaped bool) string {
	if data == nil {
		return tpl
	}
	if jsonEscaped {
		return renderPlaceholders(tpl, func(v string) string { return jsonEscapeInner(v) }, data)
	}
	return renderPlaceholders(tpl, func(v string) string { return v }, data)
}

func renderPlaceholders(tpl string, conv func(string) string, data *WebhookPayload) string {
	title := webhookTitle(data)
	content := webhookContent(data)
	pairs := []struct{ key, val string }{
		{"{msg}", data.Msg},
		{"{content}", content},
		{"{title}", title},
		{"{event}", eventLabel(data.Event)},
		{"{eventCode}", data.Event},
		{"{scope}", data.Scope},
		{"{host}", data.Host},
		{"{hostId}", data.HostID},
		{"{alertId}", data.AlertID},
		{"{alertType}", data.AlertType},
		{"{date}", data.Date},
		{"{uri}", data.Uri},
		{"{uriCode}", strconv.Itoa(data.UriCode)},
		{"{uriMs}", strconv.FormatInt(data.UriMs, 10)},
		{"{uriType}", data.UriType},
		{"{monitorName}", data.MonitorName},
		{"{monitorIP}", data.MonitorIP},
		{"{monitorAddr}", data.MonitorAddr},
		{"{clientIP}", data.ClientIP},
		{"{source}", data.Source},
		{"{timestamp}", strconv.FormatInt(data.Timestamp, 10)},
	}
	r := make([]string, 0, len(pairs)*2)
	for _, p := range pairs {
		r = append(r, p.key, conv(p.val))
	}
	return strings.NewReplacer(r...).Replace(tpl)
}

// jsonEscapeInner 转义为可放进 JSON 字符串内部的形式（不带外层引号）。
func jsonEscapeInner(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return s
	}
	out := string(b)
	if len(out) >= 2 {
		out = out[1 : len(out)-1]
	}
	return out
}

// eventLabel 事件的中文描述。
func eventLabel(event string) string {
	switch event {
	case "alert":
		return "报警"
	case "recovery":
		return "恢复"
	case "test":
		return "测试"
	default:
		return event
	}
}

// webhookTitle 消息标题。
func webhookTitle(data *WebhookPayload) string {
	if data == nil {
		return ""
	}
	kind := eventLabel(data.Event)
	if data.Host != "" {
		return fmt.Sprintf("【%s】%s", kind, data.Host)
	}
	return "【" + kind + "】Website Monitor"
}

// webhookContent 适合直接发到群机器人文本框的整段消息。
func webhookContent(data *WebhookPayload) string {
	if data == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(webhookTitle(data))
	if data.AlertType != "" {
		sb.WriteString("\n报警类型：")
		sb.WriteString(data.AlertType)
	}
	if data.Uri != "" {
		sb.WriteString("\n地址：")
		sb.WriteString(data.Uri)
		if data.UriCode != 0 {
			sb.WriteString(fmt.Sprintf("（HTTP %d）", data.UriCode))
		}
		if data.UriMs > 0 {
			sb.WriteString(fmt.Sprintf(" %dms", data.UriMs))
		}
	}
	if data.Msg != "" {
		sb.WriteString("\n详情：")
		sb.WriteString(data.Msg)
	}
	if data.Date != "" {
		sb.WriteString("\n时间：")
		sb.WriteString(data.Date)
	}
	if data.MonitorName != "" {
		sb.WriteString("\n监测点：")
		sb.WriteString(data.MonitorName)
	}
	return sb.String()
}

// buildWebhookRequest 按配置构造请求体与请求方法。
func buildWebhookRequest(rawURL string, cfg *entity.Webhook, data *WebhookPayload) (*http.Request, string, error) {
	if cfg == nil {
		cfg = &entity.Webhook{}
	}
	normalizeWebhook(cfg)

	var bodyText string
	if cfg.Body != "" {
		bodyText = renderWebhookTemplate(cfg.Body, data, true)
	} else {
		// 默认：Website Monitor 自有 JSON
		b, err := json.Marshal(data)
		if err != nil {
			return nil, "", fmt.Errorf("序列化 Webhook 消息失败: %w", err)
		}
		bodyText = string(b)
	}

	var bodyReader io.Reader
	if bodyText != "" && cfg.Method != http.MethodGet {
		bodyReader = bytes.NewReader([]byte(bodyText))
	}
	req, err := http.NewRequest(cfg.Method, rawURL, bodyReader)
	if err != nil {
		return nil, bodyText, fmt.Errorf("创建 Webhook 请求失败: %w", err)
	}

	if bodyReader != nil && cfg.ContentType != "" {
		req.Header.Set("Content-Type", cfg.ContentType)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor-Webhook/1.0")
	if data != nil && data.Event != "" {
		req.Header.Set("X-WM-Event", data.Event)
	}
	for k, v := range cfg.Header {
		req.Header.Set(k, v)
	}
	return req, bodyText, nil
}

// sendWebhook 同步发送并检查接收端业务返回值。
func sendWebhook(rawURL string, cfg *entity.Webhook, data *WebhookPayload) (*WebhookSendResult, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("Webhook URL 不能为空")
	}
	if err := CheckWebhookTarget(rawURL); err != nil {
		return nil, err
	}

	req, bodyText, err := buildWebhookRequest(rawURL, cfg, data)
	if err != nil {
		return nil, err
	}

	res := &WebhookSendResult{
		URL:         rawURL,
		Method:      req.Method,
		RequestBody: truncateText(bodyText, 1500),
	}
	start := time.Now()
	resp, err := webhookHTTPClient.Do(req)
	res.Ms = time.Since(start).Milliseconds()
	if err != nil {
		return res, fmt.Errorf("请求 Webhook 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, webhookRespLimit))
	res.Code = resp.StatusCode
	res.ResponseBody = truncateText(strings.TrimSpace(string(body)), 1500)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Message = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, res.ResponseBody)
		return res, fmt.Errorf("Webhook 返回状态码 %d: %s", resp.StatusCode, res.ResponseBody)
	}

	// 群机器人普遍用 HTTP 200 + errcode/code 表达业务失败，只看状态码会误判成功
	if msg := webhookBusinessError(body); msg != "" {
		res.Message = msg
		return res, fmt.Errorf("%s", msg)
	}

	res.OK = true
	res.Message = "接收端返回成功"
	return res, nil
}

// webhookBusinessError 检查常见厂商的业务错误码。
// 企业微信/钉钉：errcode + errmsg；飞书：code/msg 或 StatusCode；
// 部分自建服务：success/ok 布尔值。
func webhookBusinessError(body []byte) string {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return ""
	}

	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		// 非 JSON 响应（如 Slack 返回 "ok"）不做业务码判断
		return ""
	}

	num := func(key string) (int, bool) {
		v, ok := obj[key]
		if !ok {
			return 0, false
		}
		switch t := v.(type) {
		case float64:
			return int(t), true
		case json.Number:
			n, err := t.Int64()
			return int(n), err == nil
		case string:
			n, err := strconv.Atoi(strings.TrimSpace(t))
			return n, err == nil
		}
		return 0, false
	}
	str := func(keys ...string) string {
		for _, key := range keys {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}

	for _, key := range []string{"errcode", "StatusCode", "status_code"} {
		if code, ok := num(key); ok && code != 0 {
			return fmt.Sprintf("接收端返回错误码 %d: %s（原始响应: %s）", code, str("errmsg", "message", "msg", "status_message"), truncateText(text, 200))
		}
	}
	if code, ok := num("code"); ok && code != 0 {
		return fmt.Sprintf("接收端返回错误码 %d: %s（原始响应: %s）", code, str("msg", "message", "errmsg"), truncateText(text, 200))
	}
	if v, ok := obj["success"].(bool); ok && !v {
		return fmt.Sprintf("接收端返回 success=false: %s", truncateText(text, 200))
	}
	if v, ok := obj["ok"].(bool); ok && !v {
		return fmt.Sprintf("接收端返回 ok=false: %s", truncateText(text, 200))
	}
	return ""
}

func truncateText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// webhookEventOf 兼容旧调用：从 payload 里取事件类型。
func webhookEventOf(payload []byte) (string, bool) {
	var probe struct {
		Event string `json:"event"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return "", false
	}
	return probe.Event, probe.Event != ""
}

// WebhookPayload 报警/恢复事件推送给 Webhook 的结构（也是默认请求体）。
type WebhookPayload struct {
	Event       string `json:"event"` // alert / recovery / test
	Scope       string `json:"scope"` // site / global / test
	AlertID     string `json:"alertId"`
	HostID      string `json:"hostId"`
	Host        string `json:"host"`
	AlertType   string `json:"alertType"`
	Date        string `json:"date"`
	Uri         string `json:"uri"`
	UriCode     int    `json:"uriCode"`
	UriMs       int64  `json:"uriMs"`
	UriType     string `json:"uriType"`
	Msg         string `json:"msg"`
	MonitorName string `json:"monitorName"`
	MonitorIP   string `json:"monitorIP"`
	MonitorAddr string `json:"monitorAddr"`
	ClientIP    string `json:"clientIP"`
	Source      string `json:"source"`
	Timestamp   int64  `json:"timestamp"`
}

func buildWebhookPayload(alert *entity.AlertData, event, scope string) *WebhookPayload {
	if alert == nil {
		return nil
	}
	return &WebhookPayload{
		Event:       event,
		Scope:       scope,
		AlertID:     alert.AlertId,
		HostID:      alert.HostId,
		Host:        alert.Host,
		AlertType:   alert.AlertType,
		Date:        alert.Date,
		Uri:         alert.Uri,
		UriCode:     alert.UriCode,
		UriMs:       alert.UriMs,
		UriType:     alert.UriType,
		Msg:         alert.Msg,
		MonitorName: alert.MonitorName,
		MonitorIP:   alert.MonitorIP,
		MonitorAddr: alert.MonitorAddr,
		ClientIP:    alert.ClientIP,
		Source:      "website-monitor",
		Timestamp:   time.Now().Unix(),
	}
}

// NewWebhookTestPayload 构造一条测试消息，供配置页「测试」使用。
func NewWebhookTestPayload() *WebhookPayload {
	now := time.Now()
	return &WebhookPayload{
		Event:       "test",
		Scope:       "test",
		AlertID:     "test",
		HostID:      "test",
		Host:        "https://example.com",
		AlertType:   "test",
		Date:        now.Format("2006-01-02 15:04:05"),
		Uri:         "https://example.com",
		UriCode:     200,
		UriMs:       1,
		UriType:     "Health",
		Msg:         "这是一条 Website Monitor Webhook 测试消息，收到说明配置成功",
		MonitorName: "Webhook Test",
		Source:      "website-monitor",
		Timestamp:   now.Unix(),
	}
}

// resolveWebhookURL 计算某站点报警应该发往哪个地址：站点级优先，否则全局。
func resolveWebhookURL(hostID string) (rawURL, scope string) {
	if hostID != "" {
		site, err := NewWebsite().Select(hostID)
		if err == nil && site != nil {
			if u := strings.TrimSpace(site.WebhookURL); u != "" {
				return u, "site"
			}
		}
	}

	cfg, err := NewWebhook().Get()
	if err != nil || cfg == nil || !cfg.Open || strings.TrimSpace(cfg.URL) == "" {
		return "", ""
	}
	return cfg.URL, "global"
}

// NotifyWebhook 根据站点配置解析地址并异步发送报警/恢复事件；无配置时直接跳过。
func NotifyWebhook(alert *entity.AlertData, event string) {
	if alert == nil {
		return
	}
	rawURL, scope := resolveWebhookURL(alert.HostId)
	if rawURL == "" {
		return
	}
	payload := buildWebhookPayload(alert, event, scope)
	if payload == nil {
		return
	}
	NewWebhook().Send(rawURL, payload)
}
