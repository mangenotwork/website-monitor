package entity

// 通知投递方式。
const (
	NotifyChannelMail    = "mail"
	NotifyChannelWebhook = "webhook"
)

// 通知记录状态。
const (
	NotifyStatusPending = "pending" // 已入库、等待重试（首次投递失败后）
	NotifyStatusSuccess = "success" // 最终投递成功（含首次成功）
	NotifyStatusFailed  = "failed"  // 重试耗尽，最终失败
)

// NotifyRecord 一次通知投递记录（邮件 / Webhook）。
//
// 以前发送失败只写一条日志就丢掉，页面上看不出「到底发没发出去」。
// 现在每次投递都先落库，异步发送成功/失败后回写状态与重试次数，
// 用户可以在「通知记录」页看到送达状态、失败原因，并手动重试。
type NotifyRecord struct {
	ID      string `json:"id"`
	Channel string `json:"channel"` // mail / webhook
	Event   string `json:"event"`   // alert / recovery / test / ...
	HostID  string `json:"hostID"`
	Host    string `json:"host"`
	Target  string `json:"target"`        // 收件人摘要 / webhook 地址（截断后，页面展示）
	URL     string `json:"url,omitempty"` // Webhook 完整地址（重试用；列表不回显，见 Target）

	Title string `json:"title"`
	Body  string `json:"body"` // 邮件 HTML 或 webhook 已渲染的请求体（可能较长，列表只显示摘要）

	// Webhook 重试需要的请求快照：记录当时的方法/Content-Type/请求头与已渲染请求体，
	// 这样重试时不再依赖当前配置（配置后来被改掉也不会把旧消息发错格式）。
	Method      string            `json:"method,omitempty"`
	ContentType string            `json:"contentType,omitempty"`
	Header      map[string]string `json:"header,omitempty"`

	Status  string `json:"status"`  // pending / success / failed
	Attempt int    `json:"attempt"` // 已尝试次数
	MaxTry  int    `json:"maxTry"`  // 最大尝试次数（0 表示用默认值）

	LastError string `json:"lastError"` // 最近一次失败原因

	CreatedAt  int64 `json:"createdAt"`
	UpdatedAt  int64 `json:"updatedAt"`
	NextRetry  int64 `json:"nextRetryAt"` // 下次重试时间（pending 时有意义）
	FinishedAt int64 `json:"finishedAt"`  // 最终结果时间（success/failed）

	// HTTPCode 是 Webhook 接收端状态码（邮件无此字段）
	HTTPCode int `json:"httpCode,omitempty"`
}

// NotifyRecordSummary 列表页统计。
type NotifyRecordSummary struct {
	Total   int `json:"total"`
	Success int `json:"success"`
	Failed  int `json:"failed"`
	Pending int `json:"pending"`
	Mail    int `json:"mail"`
	Webhook int `json:"webhook"`
}
