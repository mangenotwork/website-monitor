package entity

// Webhook 全局报警通知配置。
// 站点级 webhook 存在 Website.WebhookURL 里，留空表示使用本全局配置。
type Webhook struct {
	URL  string `json:"url"`  // 接收报警的 HTTP(S) 地址
	Open bool   `json:"open"` // 是否开启全局 webhook（零值即关闭）
}
