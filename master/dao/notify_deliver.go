package dao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"website-monitor/master/entity"
)

// jsonUnmarshalNotify 解析通知记录，兼容单条脏数据。
func jsonUnmarshalNotify(v []byte, rec *entity.NotifyRecord) error {
	return json.Unmarshal(v, rec)
}

// deliverMailRecord 读取当前 SMTP 配置发送邮件。
func deliverMailRecord(rec *entity.NotifyRecord) error {
	return NewMail().SendSync(rec.Title, rec.Body)
}

// deliverWebhookRecord 用记录里的请求快照发送 Webhook。
func deliverWebhookRecord(rec *entity.NotifyRecord) error {
	rawURL := strings.TrimSpace(rec.URL)
	if rawURL == "" {
		return errors.New("Webhook 地址为空")
	}
	if err := CheckWebhookTarget(rawURL); err != nil {
		return err
	}

	method := strings.ToUpper(strings.TrimSpace(rec.Method))
	if method == "" {
		method = http.MethodPost
	}

	var bodyReader io.Reader
	if rec.Body != "" && method != http.MethodGet {
		bodyReader = bytes.NewReader([]byte(rec.Body))
	}

	req, err := http.NewRequest(method, rawURL, bodyReader)
	if err != nil {
		return fmt.Errorf("创建 Webhook 请求失败: %w", err)
	}
	if rec.ContentType != "" && bodyReader != nil {
		req.Header.Set("Content-Type", rec.ContentType)
	}
	req.Header.Set("User-Agent", "WebsiteMonitor-Webhook/1.0")
	if rec.Event != "" {
		req.Header.Set("X-WM-Event", rec.Event)
	}
	for k, v := range rec.Header {
		req.Header.Set(k, v)
	}

	resp, err := webhookHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("请求 Webhook 失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, webhookRespLimit))
	rec.HTTPCode = resp.StatusCode

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook 返回状态码 %d: %s", resp.StatusCode, truncateText(strings.TrimSpace(string(body)), 200))
	}
	if msg := webhookBusinessError(body); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}
