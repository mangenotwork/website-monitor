package entity

// Webhook 全局报警通知配置。
// 站点级 webhook 存在 Website.WebhookURL 里，留空表示使用本全局配置。
//
// 除了默认的「Website Monitor 自有 JSON」，也支持按厂商要求自定义请求：
// 企业微信/钉钉/飞书群机器人、Slack Incoming Webhook 等都只要改 Method/ContentType/Body 即可。
type Webhook struct {
	URL  string `json:"url"`  // 接收报警的 HTTP(S) 地址
	Open bool   `json:"open"` // 是否开启全局 webhook（零值即关闭）

	Method      string            `json:"method"`      // GET / POST，默认 POST
	ContentType string            `json:"contentType"` // 请求体类型，默认 application/json
	Header      map[string]string `json:"header"`      // 自定义请求头
	Body        string            `json:"body"`        // 请求体模板，支持 {msg}/{event}/{host} 等占位符；留空用默认 JSON
}

// WebhookPreset 预置厂商模板，方便页面一键填充。
type WebhookPreset struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Method      string `json:"method"`
	ContentType string `json:"contentType"`
	Body        string `json:"body"`
	Note        string `json:"note"`
}

// WebhookPresets 返回内置厂商模板。
// 占位符：{msg} 事件描述、{event} 事件类型、{host} 站点、{date} 时间、{alertType} 报警类型。
func WebhookPresets() []*WebhookPreset {
	return []*WebhookPreset{
		{
			Key: "default", Name: "Website Monitor JSON（默认）", Method: "POST",
			ContentType: "application/json",
			Body:        "",
			Note:        "推送给自建接收端的结构化 JSON，字段见「Webhook 数据格式」。",
		},
		{
			Key: "wecom", Name: "企业微信群机器人", Method: "POST",
			ContentType: "application/json",
			Body: `{
  "msgtype": "text",
  "text": {
    "content": "{msg}"
  }
}`,
			Note: "地址形如 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxx；key 已在 URL 里，无需额外请求头。",
		},
		{
			Key: "wecom_markdown", Name: "企业微信（Markdown）", Method: "POST",
			ContentType: "application/json",
			Body: `{
  "msgtype": "markdown",
  "markdown": {
    "content": "**{event}** > {msg}\n> 站点：{host}\n> 时间：{date}"
  }
}`,
			Note: "Markdown 版企业微信消息，排版更清晰。",
		},
		{
			Key: "dingtalk", Name: "钉钉群机器人", Method: "POST",
			ContentType: "application/json",
			Body: `{
  "msgtype": "text",
  "text": {
    "content": "{msg}"
  }
}`,
			Note: "钉钉若开了「加签」，需要在 URL 里带 timestamp/sign（或改用自定义请求头）。",
		},
		{
			Key: "feishu", Name: "飞书群机器人", Method: "POST",
			ContentType: "application/json",
			Body: `{
  "msg_type": "text",
  "content": {
    "text": "{msg}"
  }
}`,
			Note: "飞书自定义机器人地址形如 https://open.feishu.cn/open-apis/bot/v2/hook/xxx。",
		},
		{
			Key: "slack", Name: "Slack Incoming Webhook", Method: "POST",
			ContentType: "application/json",
			Body: `{
  "text": "{msg}"
}`,
			Note: "Slack Incoming Webhook 只需要 text 字段。",
		},
		{
			Key: "serverchan", Name: "Server 酱（GET）", Method: "GET",
			ContentType: "",
			Body:        "",
			Note:        "Server 酱用 GET + query（title/desp）投递；本工具只拼接 URL，请把参数直接写在 URL 里。",
		},
		{
			Key: "custom", Name: "自定义（自己填）", Method: "POST",
			ContentType: "application/json", Body: "", Note: "完全自定义：方法、请求头、请求体都可编辑。",
		},
	}
}
