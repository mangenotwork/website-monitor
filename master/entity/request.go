package entity

import "net/http"

// RequestTool 请求器的一次请求记录 / 标签草稿。
// 逻辑上分两种用途：
//   - 请求记录：ID 唯一，TabID 指向来源标签，保存请求与响应；
//   - 标签草稿：ID = TabID，只保存请求配置，不含响应。
type RequestTool struct {
	ID                 string              `json:"id"`                 // 记录 ID（请求历史唯一键）
	TabID              string              `json:"tabId"`              // 来源标签页 ID
	SavedID            string              `json:"savedId"`            // 从哪个“保存的请求”发起
	Monitor            string              `json:"monitor"`            // 执行节点：空/master 或探针名
	Name               string              `json:"name"`               // 请求名称
	Note               string              `json:"note"`               // 请求描述
	Url                string              `json:"url"`                //
	Method             string              `json:"method"`             // 请求方法
	UserAgent          string              `json:"userAgent"`          // 指定userAgent
	UserAgentRandom    int                 `json:"userAgentRandom"`    // userAgent 随机
	Header             map[string]string   `json:"header"`             // header
	Query              map[string]string   `json:"query"`              // url上的请求参数
	BodyType           string              `json:"bodyType"`           // none/json/form-data/x-www-form-urlencoded/xml/text
	BodyFormData       map[string]string   `json:"bodyFormData"`       // multipart/from-data
	BodyFromUrlEncoded map[string]string   `json:"bodyFromUrlEncoded"` // application/x-www-from-urlencoded
	BodyJson           string              `json:"bodyJson"`           // application/json
	BodyXml            string              `json:"bodyXml"`            // application/xml
	BodyText           string              `json:"bodyText"`           // text/plain
	TimeoutMs          int64               `json:"timeoutMs"`          // 单请求超时
	InsecureTLS        bool                `json:"insecureTLS"`        // 是否跳过证书校验
	IsOpenRetry        int                 `json:"isOpenRetry"`        // 是否开启重试 0:关  1:开
	RetryItems         int                 `json:"retryItems"`         // 重试次数
	RequestTime        string              `json:"reqTime"`            // 请求时间 什么时候开始请求的
	ResponseCode       int                 `json:"respCode"`           // Response code
	ResponseTime       string              `json:"respTime"`           // Response time
	ResponseHeader     map[string][]string `json:"respHeader"`         // 响应头
	ResponseCookie     []*http.Cookie      `json:"respCookie"`         // Response cookie
	ResponseBody       string              `json:"respBody"`           // Response body text
	ResponseBodyCut    bool                `json:"respBodyCut"`        // 响应体是否被截断
	ResponseSize       int                 `json:"respSize"`           // 响应体大小
	RequestHeader      map[string][]string `json:"reqHeader"`          // request header
	HostIP             string              `json:"hostIP"`             // 请求主机的ip
	HostIPAddr         string              `json:"hostIPAddr"`         // 请求主机的ip属地
	ClientName         string              `json:"clientName"`         // 请求器昵称
	ClientIP           string              `json:"clientIP"`           // 内网
	ClientPublicIP     string              `json:"clientPublicIP"`     // 公网
	Error              string              `json:"error"`              // 执行失败原因
	Created            int64               `json:"created"`            // 记录创建时间（毫秒）
	Updated            int64               `json:"updated"`            // 最近更新时间（毫秒）
}

// SavedRequest 保存的请求（可增删改查，支持 folder 分组）。
type SavedRequest struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Note         string            `json:"note"`
	Folder       string            `json:"folder"`
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	UserAgent    string            `json:"userAgent"`
	Header       map[string]string `json:"header"`
	Query        map[string]string `json:"query"`
	BodyType     string            `json:"bodyType"`
	BodyJSON     string            `json:"bodyJson"`
	BodyText     string            `json:"bodyText"`
	BodyXML      string            `json:"bodyXml"`
	BodyFormData map[string]string `json:"bodyFormData"`
	BodyXWWWForm map[string]string `json:"bodyXWWWForm"`
	TimeoutMs    int64             `json:"timeoutMs"`
	InsecureTLS  bool              `json:"insecureTLS"`
	Monitor      string            `json:"monitor"`
	Created      int64             `json:"created"`
	Updated      int64             `json:"updated"`
	LastUseAt    int64             `json:"lastUseAt"`
}

// RequestToolDir 请求目录
type RequestToolDir struct {
	Name         string            `json:"name"`         // 目录名
	Notes        string            `json:"notes"`        // 目录描述
	PublicHeader map[string]string `json:"publicHeader"` // 公共Header
	Created      string            `json:"created"`      // Created
}

// CookieManage cookie管理
type CookieManage struct {
	Host   string            `json:"host"`   // host
	Cookie map[string]string `json:"cookie"` // cookie
}

// RequesterGlobalHeader 全局header
type RequesterGlobalHeader struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Enable bool   `json:"enable"`
	Note   string `json:"note"` // 描述
}

// RequestNowList 当前请求列表
type RequestNowList struct {
	Id      string `json:"id"`
	Method  string `json:"method"`
	Url     string `json:"url"`
	Name    string `json:"name"`
	Monitor string `json:"monitor"`
	SavedID string `json:"savedId"`
	IsNow   bool   `json:"isNow"`
	Time    int64  `json:"time"` // 主要用于排序
}
