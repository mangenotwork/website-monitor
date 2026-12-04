package dao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

	// Send 异步发送原始 JSON（报警用），不阻塞监测链路。
	Send(rawURL string, payload []byte)

	// SendSync 同步发送并返回错误（测试接口用）。
	SendSync(rawURL string, payload []byte) error

	// SendTest 发送一条测试消息。
	SendTest(rawURL string) error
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
)

type webhookJob struct {
	url     string
	payload []byte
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
					if err := sendWebhookNow(job.url, job.payload); err != nil {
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
	data.URL = strings.TrimSpace(data.URL)
	return DB.Set(WebhookTable, WebhookConfKeyName, data)
}

func (w *webhookDao) Get() (*entity.Webhook, error) {
	data := &entity.Webhook{}
	if err := DB.Get(WebhookTable, WebhookConfKeyName, data); err != nil {
		return data, err
	}
	data.URL = strings.TrimSpace(data.URL)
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
	if data.URL == "" {
		return nil
	}
	return CheckWebhookTarget(data.URL)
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

func (w *webhookDao) Send(rawURL string, payload []byte) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}

	startWebhookWorkers()
	select {
	case webhookQueue <- webhookJob{url: rawURL, payload: payload}:
	default:
		log.Error("Webhook 队列已满，丢弃本次通知: ", rawURL)
	}
}

func (w *webhookDao) SendSync(rawURL string, payload []byte) error {
	return sendWebhookNow(rawURL, payload)
}

func (w *webhookDao) SendTest(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("Webhook URL 不能为空")
	}
	payload, err := json.Marshal(NewWebhookTestPayload())
	if err != nil {
		return err
	}
	return w.SendSync(rawURL, payload)
}

func sendWebhookNow(rawURL string, payload []byte) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("Webhook URL 不能为空")
	}
	if err := CheckWebhookTarget(rawURL); err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("创建 Webhook 请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "WebsiteMonitor-Webhook/1.0")
	if ev, ok := webhookEventOf(payload); ok {
		req.Header.Set("X-WM-Event", ev)
	}

	resp, err := webhookHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("请求 Webhook 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook 返回状态码 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// webhookEventOf 只用于设置请求头，解析失败不影响发送。
func webhookEventOf(payload []byte) (string, bool) {
	var probe struct {
		Event string `json:"event"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return "", false
	}
	return probe.Event, probe.Event != ""
}

// WebhookPayload 报警/恢复事件推送给 Webhook 的 JSON 结构。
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
	return &WebhookPayload{
		Event:       "test",
		Scope:       "test",
		AlertID:     "test",
		HostID:      "test",
		Host:        "https://example.com",
		AlertType:   "test",
		Date:        time.Now().Format("2006-01-02 15:04:05"),
		Uri:         "https://example.com",
		UriCode:     200,
		UriMs:       1,
		UriType:     "Health",
		Msg:         "这是一条 Website Monitor Webhook 测试消息，收到说明配置成功",
		MonitorName: "Webhook Test",
		Source:      "website-monitor",
		Timestamp:   time.Now().Unix(),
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
	if err == nil && cfg != nil && cfg.Open {
		if u := strings.TrimSpace(cfg.URL); u != "" {
			return u, "global"
		}
	}
	return "", ""
}

// NotifyWebhook 根据站点配置解析地址并异步发送报警/恢复事件；无配置时直接跳过。
// event: alert / recovery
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
	b, err := json.Marshal(payload)
	if err != nil {
		log.Error("序列化 Webhook 消息失败: ", err)
		return
	}
	NewWebhook().Send(rawURL, b)
}
