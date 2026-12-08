package handler

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/constname"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
	"website-monitor/master/reqtask"
	"website-monitor/monitor/requester"
)

const (
	requesterMaxURLLen    = 2048
	requesterMaxNameLen   = 120
	requesterMaxNoteLen   = 500
	requesterMaxFolderLen = 50
	requesterMaxBodySize  = 1 << 20
	requesterMaxHistory   = 500
	requesterMaxUserAgent = 512
)

// requesterTasks 指定探针执行请求器的内存任务表。
var requesterTasks = reqtask.NewManager()

// newRequesterID 生成请求记录/标签/保存请求 ID。
func newRequesterID(prefix string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return prefix + "-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// RequesterExecuteParam 请求器执行参数。
type RequesterExecuteParam struct {
	ReqId     string            `json:"reqId"`   // 兼容旧字段
	TabID     string            `json:"tabId"`   // 当前标签页
	SavedID   string            `json:"savedId"` // 从保存请求打开时
	Monitor   string            `json:"monitor"` // 空/master 本机，其他为探针名
	Name      string            `json:"name"`
	Note      string            `json:"note"`
	Method    string            `json:"method"`
	Url       string            `json:"url"`
	UserAgent string            `json:"userAgent"`
	Header    map[string]string `json:"header"`
	Query     map[string]string `json:"query"`

	BodyType     string            `json:"bodyType"`
	BodyJson     string            `json:"bodyJson"`
	BodyText     string            `json:"bodyText"`
	BodyXml      string            `json:"bodyXml"`
	BodyFormData map[string]string `json:"bodyFormData"`
	BodyFromData map[string]string `json:"bodyFromData"` // 兼容旧字段名
	BodyXWWWForm map[string]string `json:"bodyXWWWForm"`
	BodyXWWWFrom map[string]string `json:"bodyXWWWFrom"` // 兼容旧字段名

	TimeoutMs   int64 `json:"timeoutMs"`
	InsecureTLS bool  `json:"insecureTLS"`
}

// parseRequesterExecuteParam 解析并校验执行参数。
func parseRequesterExecuteParam(c *ginHelper.GinCtx) (*RequesterExecuteParam, error) {
	param := &RequesterExecuteParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, err
	}
	if param.TabID == "" {
		param.TabID = param.ReqId
	}
	if param.ReqId == "" {
		param.ReqId = param.TabID
	}
	if param.TabID == "" {
		return nil, fmt.Errorf("请求标签 id 为空")
	}

	param.Name = strings.TrimSpace(param.Name)
	if param.Name == "" {
		param.Name = "新建请求"
	}
	if len([]rune(param.Name)) > requesterMaxNameLen {
		return nil, fmt.Errorf("请求名称过长")
	}
	param.Note = strings.TrimSpace(param.Note)
	if len([]rune(param.Note)) > requesterMaxNoteLen {
		return nil, fmt.Errorf("请求描述过长")
	}

	param.Method = strings.ToUpper(strings.TrimSpace(param.Method))
	if param.Method == "" {
		param.Method = http.MethodGet
	}
	if !requesterMethod(param.Method) {
		return nil, fmt.Errorf("不支持的请求方法: %s", param.Method)
	}

	param.Url = strings.TrimSpace(param.Url)
	if param.Url == "" {
		return nil, fmt.Errorf("请求地址为空")
	}
	if len(param.Url) > requesterMaxURLLen {
		return nil, fmt.Errorf("请求地址过长")
	}
	if err := validateRequesterURL(param.Url); err != nil {
		return nil, err
	}

	header, err := sanitizeAPITestHeader(param.Header, "请求 Header")
	if err != nil {
		return nil, err
	}
	param.Header = header
	query, err := sanitizeAPITestHeader(param.Query, "Query 参数")
	if err != nil {
		return nil, err
	}
	param.Query = query

	param.BodyType = requester.NormalizeBodyType(param.BodyType)
	if !requesterBodyType(param.BodyType) {
		return nil, fmt.Errorf("不支持的请求体类型: %s", param.BodyType)
	}
	if len(param.BodyJson) > requesterMaxBodySize || len(param.BodyText) > requesterMaxBodySize ||
		len(param.BodyXml) > requesterMaxBodySize {
		return nil, fmt.Errorf("请求体超过 %d 字节", requesterMaxBodySize)
	}
	if param.BodyFormData == nil {
		param.BodyFormData = param.BodyFromData
	}
	if param.BodyXWWWForm == nil {
		param.BodyXWWWForm = param.BodyXWWWFrom
	}
	form, err := sanitizeAPITestHeader(param.BodyFormData, "form-data 字段")
	if err != nil {
		return nil, err
	}
	param.BodyFormData = form
	xwww, err := sanitizeAPITestHeader(param.BodyXWWWForm, "表单字段")
	if err != nil {
		return nil, err
	}
	param.BodyXWWWForm = xwww

	if param.TimeoutMs == 0 {
		param.TimeoutMs = 15000
	}
	if param.TimeoutMs < 1000 || param.TimeoutMs > 60000 {
		return nil, fmt.Errorf("超时时间需在 1000-60000 ms 之间")
	}
	if len(param.UserAgent) > requesterMaxUserAgent {
		return nil, fmt.Errorf("User-Agent 过长")
	}
	param.UserAgent = strings.TrimSpace(param.UserAgent)

	param.Monitor = strings.TrimSpace(param.Monitor)
	if param.Monitor == "master" {
		param.Monitor = ""
	}
	if len(param.Monitor) > 7 {
		return nil, fmt.Errorf("探针名称过长")
	}
	return param, nil
}

func requesterMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

func requesterBodyType(v string) bool {
	switch v {
	case "none", "json", "form-data", "x-www-form-urlencoded", "xml", "text":
		return true
	}
	return false
}

func validateRequesterURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("请求地址必须是合法的 http/https URL")
	}
	return nil
}

func (p *RequesterExecuteParam) toShared() *requester.Request {
	return &requester.Request{
		Method:       p.Method,
		URL:          p.Url,
		Header:       p.Header,
		Query:        p.Query,
		BodyType:     p.BodyType,
		BodyJSON:     p.BodyJson,
		BodyText:     p.BodyText,
		BodyXML:      p.BodyXml,
		BodyFormData: p.BodyFormData,
		BodyXWWWForm: p.BodyXWWWForm,
		UserAgent:    p.UserAgent,
		TimeoutMs:    p.TimeoutMs,
		InsecureTLS:  p.InsecureTLS,
	}
}

// RequesterCreateTab 新建请求器标签页（同时创建草稿）。
func RequesterCreateTab(c *ginHelper.GinCtx) {
	tab, err := createRequesterTab("新建请求", http.MethodGet, "", "", "")
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(tab, "成功")
}

// RequesterCloseTab 关闭标签页并删除草稿。
func RequesterCloseTab(c *ginHelper.GinCtx) {
	tabID := c.Param("reqId")
	if tabID == "" {
		c.APIOutPutError(nil, "标签 id 为空")
		return
	}
	if err := dao.NewRequestTool().DelRequestNowList(tabID); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if err := dao.NewRequestTool().DeleteDraft(tabID); err != nil {
		log.Error("删除请求草稿失败: ", err)
	}
	c.APIOutPut("成功", "成功")
}

// RequesterExecute 执行请求。
// monitor 为空/master 时在本机同步执行；否则创建任务，由探针拉取配置并执行，
// 前端通过 /api/requester/task/:taskId 轮询结果。
func RequesterExecute(c *ginHelper.GinCtx) {
	param, err := parseRequesterExecuteParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	sharedReq := param.toShared()
	if param.Monitor == "" {
		record, saveMsg := executeRequesterLocal(param, sharedReq)
		c.APIOutPut(record, saveMsg)
		return
	}

	// 远程执行前在 master 统一做 SSRF 校验，避免把危险目标交给探针
	if err := dao.CheckURLAllowed(param.Url); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if !requesterMonitorOnline(param.Monitor) {
		c.APIOutPutError(nil, fmt.Sprintf("探针 %s 不在线", param.Monitor))
		return
	}
	if dao.Servers == nil {
		c.APIOutPutError(nil, "探针通道未初始化")
		return
	}

	task := requesterTasks.Create(param.Monitor, param.TabID, param.SavedID, param.Name, param.Note, sharedReq)
	if _, err := dao.Servers.Notice(param.Monitor, constname.NoticeRequesterLabel, []byte(task.ID),
		dao.Servers.SetNoticeRetry(3, 1500)); err != nil {
		requesterTasks.Fail(task.ID, "通知探针失败: "+err.Error())
		c.APIOutPutError(nil, "通知探针失败: "+err.Error())
		return
	}

	// 保存当前标签草稿，保证切换/刷新后配置还在
	if err := saveRequesterDraft(param.TabID, param.SavedID, param.Name, param.Note, param.Monitor, sharedReq); err != nil {
		log.Error("保存请求草稿失败: ", err)
	}

	c.APIOutPut(map[string]interface{}{
		"mode":    "remote",
		"taskId":  task.ID,
		"monitor": param.Monitor,
		"status":  reqtask.StatusPending,
	}, "请求已下发到探针")
}

// executeRequesterLocal 在 master 本机执行并保存记录/草稿。
func executeRequesterLocal(param *RequesterExecuteParam, req *requester.Request) (*entity.RequestTool, string) {
	res := requester.Execute(req, dao.CheckURLAllowed)
	record := requesterRecordFromResult(newRequesterID("req"), param.TabID, param.SavedID,
		param.Name, param.Note, "master", req, res, 0)
	if err := dao.NewRequestTool().Add(record); err != nil {
		log.Error("保存请求记录失败: ", err)
		return record, "请求完成，但记录保存失败: " + err.Error()
	}
	if err := saveRequesterDraft(param.TabID, param.SavedID, param.Name, param.Note, "", req); err != nil {
		log.Error("保存请求草稿失败: ", err)
	}
	return record, ""
}

// RequesterTaskStatus 查询指定探针任务；完成后附带请求记录。
func RequesterTaskStatus(c *ginHelper.GinCtx) {
	taskID := c.Param("taskId")
	task, ok := requesterTasks.Get(taskID)
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}

	out := &struct {
		TaskID  string              `json:"taskId"`
		Monitor string              `json:"monitor"`
		Status  string              `json:"status"`
		Error   string              `json:"error"`
		Record  *entity.RequestTool `json:"record,omitempty"`
	}{TaskID: task.ID, Monitor: task.Monitor, Status: task.Status, Error: task.Error}
	if task.Status == reqtask.StatusDone && task.Result != nil {
		record, err := dao.NewRequestTool().GetAtID(task.ID)
		if err == nil && record.ID != "" {
			out.Record = record
		} else {
			// 探针结果已到但历史尚未落库时，先返回内存构造的记录
			out.Record = requesterRecordFromResult(task.ID, task.TabID, task.SavedID,
				task.Name, task.Note, task.Monitor, task.Request, task.Result, task.Created)
		}
	}
	c.APIOutPut(out, "")
}

// RequesterTaskData 供探针拉取任务配置。
func RequesterTaskData(c *ginHelper.GinCtx) {
	task, ok := requesterTasks.Get(c.Param("taskId"))
	if !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	if task.Status != reqtask.StatusPending {
		c.APIOutPutError(nil, "任务已结束")
		return
	}
	c.APIOutPut(task.Request, "")
}

// RequesterTaskResult 探针回传执行结果。
func RequesterTaskResult(c *ginHelper.GinCtx) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 6<<20)

	payload := &struct {
		TaskID  string            `json:"taskId"`
		Monitor string            `json:"monitor"`
		Result  *requester.Result `json:"result"`
	}{}
	if err := c.GetPostArgs(payload); err != nil {
		c.APIOutPutError(nil, "解析结果失败: "+err.Error())
		return
	}
	if payload.Result == nil || payload.TaskID == "" {
		c.APIOutPutError(nil, "任务 id 或结果为空")
		return
	}

	if _, ok := requesterTasks.Get(payload.TaskID); !ok {
		c.APIOutPutError(nil, "任务不存在或已过期")
		return
	}
	completed, err := requesterTasks.Complete(payload.TaskID, payload.Monitor, payload.Result)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if completed.Result == nil {
		c.APIOutPutError(nil, "任务没有结果")
		return
	}

	record := requesterRecordFromResult(completed.ID, completed.TabID, completed.SavedID,
		completed.Name, completed.Note, completed.Monitor, completed.Request, completed.Result, completed.Created)
	if err := dao.NewRequestTool().Add(record); err != nil {
		log.Error("保存探针请求记录失败: ", err)
		c.APIOutPutError(nil, "保存记录失败: "+err.Error())
		return
	}
	c.APIOutPut("成功", "success")
}

// RequesterGetData 读取标签页草稿。
func RequesterGetData(c *ginHelper.GinCtx) {
	tabID := c.Param("reqId")
	data, err := dao.NewRequestTool().GetDraft(tabID)
	if err != nil {
		if err == dao.ISNULL {
			c.APIOutPutError(nil, "标签不存在")
			return
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "成功")
}

// RequesterList 返回当前打开的标签页列表。
func RequesterList(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().GetRequestNowList()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "成功")
}

// RequesterHistoryItem 历史列表项。
type RequesterHistoryItem struct {
	ID          string `json:"id"`
	TabID       string `json:"tabId"`
	SavedID     string `json:"savedId"`
	Name        string `json:"name"`
	Method      string `json:"method"`
	URL         string `json:"url"`
	Monitor     string `json:"monitor"`
	ClientName  string `json:"clientName"`
	RespCode    int    `json:"respCode"`
	RespTime    string `json:"respTime"`
	RequestTime string `json:"reqTime"`
	Error       string `json:"error"`
	Created     int64  `json:"created"`
}

// RequesterHistoryList 返回请求记录列表（默认 200 条）。
func RequesterHistoryList(c *ginHelper.GinCtx) {
	limit := c.GetQueryInt("limit")
	if limit <= 0 {
		limit = 200
	}
	if limit > requesterMaxHistory {
		limit = requesterMaxHistory
	}
	data, err := dao.NewRequestTool().History(limit)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	list := make([]*RequesterHistoryItem, 0, len(data))
	for _, v := range data {
		list = append(list, &RequesterHistoryItem{
			ID: v.ID, TabID: v.TabID, SavedID: v.SavedID,
			Name: v.Name, Method: v.Method, URL: v.Url,
			Monitor: v.Monitor, ClientName: v.ClientName,
			RespCode: v.ResponseCode, RespTime: v.ResponseTime,
			RequestTime: v.RequestTime, Error: v.Error, Created: v.Created,
		})
	}
	c.APIOutPut(list, "成功")
}

// RequesterHistoryGet 返回单条完整请求记录（含响应）。
func RequesterHistoryGet(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().GetAtID(c.Param("recordId"))
	if err != nil {
		if err == dao.ISNULL {
			c.APIOutPutError(nil, "记录不存在")
			return
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "成功")
}

// RequesterHistoryOpen 把一条历史记录恢复为新标签页并返回 tabId。
func RequesterHistoryOpen(c *ginHelper.GinCtx) {
	record, err := dao.NewRequestTool().GetAtID(c.Param("recordId"))
	if err != nil {
		if err == dao.ISNULL {
			c.APIOutPutError(nil, "记录不存在")
			return
		}
		c.APIOutPutError(nil, err.Error())
		return
	}

	sharedReq := requesterRequestFromRecord(record)
	tab, err := createRequesterTab(record.Name, record.Method, record.Url, record.Monitor, "")
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if err := saveRequesterDraft(tab.Id, "", record.Name, record.Note, record.Monitor, sharedReq); err != nil {
		log.Error("恢复历史请求草稿失败: ", err)
	}
	c.APIOutPut(map[string]interface{}{"tabId": tab.Id}, "已打开")
}

// RequesterHistoryDelete 删除一条历史记录（不影响当前标签）。
func RequesterHistoryDelete(c *ginHelper.GinCtx) {
	if err := dao.NewRequestTool().HistoryDelete(c.Param("recordId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "成功")
}

// RequesterHistoryClear 清空全部历史记录。
func RequesterHistoryClear(c *ginHelper.GinCtx) {
	if err := dao.NewRequestTool().HistoryClear(); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "成功")
}

// SavedRequestParam 保存请求的写入参数。
type SavedRequestParam struct {
	ID           string            `json:"id"`
	TabID        string            `json:"tabId"`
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
}

// parseSavedRequestParam 校验保存请求参数。
func parseSavedRequestParam(c *ginHelper.GinCtx) (*SavedRequestParam, error) {
	p := &SavedRequestParam{}
	if err := c.GetPostArgs(p); err != nil {
		return nil, err
	}

	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return nil, fmt.Errorf("请求名称不能为空")
	}
	if len([]rune(p.Name)) > requesterMaxNameLen {
		return nil, fmt.Errorf("请求名称过长")
	}
	p.Note = strings.TrimSpace(p.Note)
	if len([]rune(p.Note)) > requesterMaxNoteLen {
		return nil, fmt.Errorf("请求描述过长")
	}
	p.Folder = strings.TrimSpace(p.Folder)
	if len([]rune(p.Folder)) > requesterMaxFolderLen {
		return nil, fmt.Errorf("目录名过长")
	}

	p.Method = strings.ToUpper(strings.TrimSpace(p.Method))
	if p.Method == "" {
		p.Method = http.MethodGet
	}
	if !requesterMethod(p.Method) {
		return nil, fmt.Errorf("不支持的请求方法: %s", p.Method)
	}
	p.URL = strings.TrimSpace(p.URL)
	if p.URL == "" {
		return nil, fmt.Errorf("请求地址不能为空")
	}
	if len(p.URL) > requesterMaxURLLen {
		return nil, fmt.Errorf("请求地址过长")
	}
	if err := validateRequesterURL(p.URL); err != nil {
		return nil, err
	}

	header, err := sanitizeAPITestHeader(p.Header, "请求 Header")
	if err != nil {
		return nil, err
	}
	p.Header = header
	query, err := sanitizeAPITestHeader(p.Query, "Query 参数")
	if err != nil {
		return nil, err
	}
	p.Query = query
	p.BodyType = requester.NormalizeBodyType(p.BodyType)
	if !requesterBodyType(p.BodyType) {
		return nil, fmt.Errorf("不支持的请求体类型: %s", p.BodyType)
	}
	if len(p.BodyJSON) > requesterMaxBodySize || len(p.BodyText) > requesterMaxBodySize ||
		len(p.BodyXML) > requesterMaxBodySize {
		return nil, fmt.Errorf("请求体超过 %d 字节", requesterMaxBodySize)
	}
	form, err := sanitizeAPITestHeader(p.BodyFormData, "form-data 字段")
	if err != nil {
		return nil, err
	}
	p.BodyFormData = form
	xwww, err := sanitizeAPITestHeader(p.BodyXWWWForm, "表单字段")
	if err != nil {
		return nil, err
	}
	p.BodyXWWWForm = xwww
	if p.TimeoutMs == 0 {
		p.TimeoutMs = 15000
	}
	if p.TimeoutMs < 1000 || p.TimeoutMs > 60000 {
		return nil, fmt.Errorf("超时时间需在 1000-60000 ms 之间")
	}
	p.Monitor = strings.TrimSpace(p.Monitor)
	if p.Monitor == "master" {
		p.Monitor = ""
	}
	if len(p.Monitor) > 7 {
		return nil, fmt.Errorf("探针名称过长")
	}
	return p, nil
}

func (p *SavedRequestParam) toEntity(old *entity.SavedRequest) *entity.SavedRequest {
	created := int64(0)
	lastUse := int64(0)
	if old != nil {
		created = old.Created
		lastUse = old.LastUseAt
	}
	return &entity.SavedRequest{
		ID: p.ID, Name: p.Name, Note: p.Note, Folder: p.Folder,
		Method: p.Method, URL: p.URL, UserAgent: p.UserAgent,
		Header: p.Header, Query: p.Query,
		BodyType: p.BodyType, BodyJSON: p.BodyJSON, BodyText: p.BodyText, BodyXML: p.BodyXML,
		BodyFormData: p.BodyFormData, BodyXWWWForm: p.BodyXWWWForm,
		TimeoutMs: p.TimeoutMs, InsecureTLS: p.InsecureTLS, Monitor: p.Monitor,
		Created: created, LastUseAt: lastUse,
	}
}

// RequesterSavedList 返回保存的请求。
func RequesterSavedList(c *ginHelper.GinCtx) {
	limit := c.GetQueryInt("limit")
	if limit <= 0 {
		limit = 200
	}
	list, err := dao.NewSavedRequest().List(c.GetQuery("kw"), c.GetQuery("folder"), limit)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(list, "成功")
}

// RequesterSavedFolders 返回保存请求的目录列表。
func RequesterSavedFolders(c *ginHelper.GinCtx) {
	folders, err := dao.NewSavedRequest().Folders()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(folders, "成功")
}

// RequesterSavedGet 读取一条保存的请求。
func RequesterSavedGet(c *ginHelper.GinCtx) {
	data, err := dao.NewSavedRequest().Get(c.Param("savedId"))
	if err != nil {
		if err == dao.ISNULL {
			c.APIOutPutError(nil, "保存的请求不存在")
			return
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "成功")
}

// RequesterSavedSave 新增/更新保存的请求。
func RequesterSavedSave(c *ginHelper.GinCtx) {
	p, err := parseSavedRequestParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	var old *entity.SavedRequest
	daoObj := dao.NewSavedRequest()
	if p.ID == "" {
		p.ID = newRequesterID("saved")
	} else {
		old, err = daoObj.Get(p.ID)
		if err != nil {
			c.APIOutPutError(nil, "保存的请求不存在")
			return
		}
	}

	saved := p.toEntity(old)
	if err := daoObj.Save(saved); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	// 保存时如果是从标签页发起，把当前标签同步成这条保存请求
	if p.TabID != "" {
		req := requesterRequestFromSaved(saved)
		if err := saveRequesterDraft(p.TabID, saved.ID, saved.Name, saved.Note, saved.Monitor, req); err != nil {
			log.Error("同步标签草稿失败: ", err)
		}
	}
	c.APIOutPut(saved, "已保存")
}

// RequesterSavedDelete 删除一条保存的请求。
func RequesterSavedDelete(c *ginHelper.GinCtx) {
	if err := dao.NewSavedRequest().Delete(c.Param("savedId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "成功")
}

// RequesterSavedOpen 把保存的请求打开为新标签页并返回 tabId。
func RequesterSavedOpen(c *ginHelper.GinCtx) {
	saved, err := dao.NewSavedRequest().Get(c.Param("savedId"))
	if err != nil {
		if err == dao.ISNULL {
			c.APIOutPutError(nil, "保存的请求不存在")
			return
		}
		c.APIOutPutError(nil, err.Error())
		return
	}

	tab, err := createRequesterTab(saved.Name, saved.Method, saved.URL, saved.Monitor, saved.ID)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if err := saveRequesterDraft(tab.Id, saved.ID, saved.Name, saved.Note, saved.Monitor,
		requesterRequestFromSaved(saved)); err != nil {
		log.Error("打开保存请求失败: ", err)
	}
	c.APIOutPut(map[string]interface{}{"tabId": tab.Id}, "已打开")
}

// RequesterGlobalHeaderSetParam 全局 Header 参数。
type RequesterGlobalHeaderSetParam struct {
	List []*entity.RequesterGlobalHeader `json:"list"`
}

// RequesterGlobalHeaderSet 保存全局请求头。
func RequesterGlobalHeaderSet(c *ginHelper.GinCtx) {
	param := &RequesterGlobalHeaderSetParam{}
	if err := c.GetPostArgs(param); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if err := dao.NewRequestTool().SetGlobalHeader(param.List); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "成功")
}

// RequesterGlobalHeaderGet 读取全局请求头。
func RequesterGlobalHeaderGet(c *ginHelper.GinCtx) {
	data, err := dao.NewRequestTool().GetGlobalHeader()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "成功")
}

// RequesterGlobalHeaderDel 删除全局请求头。
func RequesterGlobalHeaderDel(c *ginHelper.GinCtx) {
	if err := dao.NewRequestTool().DelGlobalHeader(c.Query("key")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "成功")
}

// RequesterDirCreat 创建请求器目录（暂未实现，保留兼容路由）。
func RequesterDirCreat(c *ginHelper.GinCtx) {
	c.APIOutPutError(nil, "请求器目录功能暂未实现，可使用保存请求的目录字段")
}

// RequesterDirList 返回请求器目录列表（暂未实现）。
func RequesterDirList(c *ginHelper.GinCtx) {
	c.APIOutPutError(nil, "请求器目录功能暂未实现，可使用保存请求的目录字段")
}

// RequesterDirJoin 把请求加入目录（暂未实现）。
func RequesterDirJoin(c *ginHelper.GinCtx) {
	c.APIOutPutError(nil, "请求器目录功能暂未实现，可使用保存请求的目录字段")
}

/* ---------------- 内部工具 ---------------- */

func requesterMonitorOnline(name string) bool {
	name = strings.TrimSpace(name)
	for _, info := range dao.GetClientList() {
		if info.Online && strings.TrimSpace(info.Name) == name {
			return true
		}
	}
	return false
}

// createRequesterTab 创建标签页与草稿。
func createRequesterTab(name, method, rawURL, monitor, savedID string) (*entity.RequestNowList, error) {
	id := newRequesterID("tab")
	tab := &entity.RequestNowList{
		Id: id, Name: name, Method: method, Url: rawURL, Monitor: monitor,
		SavedID: savedID, Time: time.Now().Unix(),
	}
	if err := dao.NewRequestTool().SetRequestNowList(tab); err != nil {
		return nil, err
	}
	req := &requester.Request{
		Method: method, URL: rawURL, BodyType: "none", TimeoutMs: 15000,
	}
	if err := saveRequesterDraft(id, savedID, name, "", monitor, req); err != nil {
		log.Error("创建标签草稿失败: ", err)
	}
	return tab, nil
}

// saveRequesterDraft 保存标签草稿并同步标签页显示信息。
func saveRequesterDraft(tabID, savedID, name, note, monitor string, req *requester.Request) error {
	if tabID == "" {
		return nil
	}
	draft := requesterDraftFromRequest(tabID, savedID, name, note, monitor, req)
	if err := dao.NewRequestTool().SaveDraft(draft); err != nil {
		return err
	}
	return dao.NewRequestTool().SetRequestNowList(&entity.RequestNowList{
		Id: tabID, Name: name, Method: req.Method, Url: req.URL,
		Monitor: monitor, SavedID: savedID, Time: time.Now().Unix(),
	})
}

func requesterDraftFromRequest(tabID, savedID, name, note, monitor string, req *requester.Request) *entity.RequestTool {
	if req == nil {
		req = &requester.Request{Method: http.MethodGet, BodyType: "none", TimeoutMs: 15000}
	}
	return &entity.RequestTool{
		ID: tabID, TabID: tabID, SavedID: savedID, Name: name, Note: note, Monitor: monitor,
		Url: req.URL, Method: req.Method, UserAgent: req.UserAgent,
		Header: req.Header, Query: req.Query,
		BodyType: req.BodyType, BodyJson: req.BodyJSON, BodyText: req.BodyText, BodyXml: req.BodyXML,
		BodyFormData: req.BodyFormData, BodyFromUrlEncoded: req.BodyXWWWForm,
		TimeoutMs: req.TimeoutMs, InsecureTLS: req.InsecureTLS,
		Created: time.Now().UnixMilli(), Updated: time.Now().UnixMilli(),
	}
}

func requesterRequestFromRecord(record *entity.RequestTool) *requester.Request {
	if record == nil {
		return &requester.Request{Method: http.MethodGet, BodyType: "none", TimeoutMs: 15000}
	}
	return &requester.Request{
		Method: record.Method, URL: record.Url, Header: record.Header, Query: record.Query,
		BodyType: record.BodyType, BodyJSON: record.BodyJson, BodyText: record.BodyText, BodyXML: record.BodyXml,
		BodyFormData: record.BodyFormData, BodyXWWWForm: record.BodyFromUrlEncoded,
		UserAgent: record.UserAgent, TimeoutMs: record.TimeoutMs, InsecureTLS: record.InsecureTLS,
	}
}

func requesterRequestFromSaved(saved *entity.SavedRequest) *requester.Request {
	if saved == nil {
		return &requester.Request{Method: http.MethodGet, BodyType: "none", TimeoutMs: 15000}
	}
	return &requester.Request{
		Method: saved.Method, URL: saved.URL, Header: saved.Header, Query: saved.Query,
		BodyType: saved.BodyType, BodyJSON: saved.BodyJSON, BodyText: saved.BodyText, BodyXML: saved.BodyXML,
		BodyFormData: saved.BodyFormData, BodyXWWWForm: saved.BodyXWWWForm,
		UserAgent: saved.UserAgent, TimeoutMs: saved.TimeoutMs, InsecureTLS: saved.InsecureTLS,
	}
}

// requesterRecordFromResult 把请求配置 + 执行结果整理成请求记录。
func requesterRecordFromResult(id, tabID, savedID, name, note, monitor string,
	req *requester.Request, res *requester.Result, created int64) *entity.RequestTool {
	now := time.Now()
	if created <= 0 {
		created = now.UnixMilli()
	}
	reqTime := now.Format("2006-01-02 15:04:05")
	if req == nil {
		req = &requester.Request{Method: http.MethodGet}
	}
	if res == nil {
		res = &requester.Result{}
	}
	client := "master"
	if monitor != "" && monitor != "master" {
		client = monitor
	}

	// 请求目标主机的 IP 属地统一走 iploc（只有目标是 IP 时才解析，域名不额外消耗）
	hostIPAddr := ""
	if host := strings.TrimSpace(res.RemoteAddr); host != "" {
		if ip, _, err := net.SplitHostPort(host); err == nil {
			host = ip
		}
		if net.ParseIP(host) != nil {
			hostIPAddr = dao.GetIP(host)
		}
	}

	return &entity.RequestTool{
		ID: id, TabID: tabID, SavedID: savedID,
		Name: name, Note: note, Monitor: monitor,
		Url: req.URL, Method: req.Method, UserAgent: req.UserAgent,
		Header: req.Header, Query: req.Query,
		BodyType: req.BodyType, BodyJson: req.BodyJSON, BodyText: req.BodyText, BodyXml: req.BodyXML,
		BodyFormData: req.BodyFormData, BodyFromUrlEncoded: req.BodyXWWWForm,
		TimeoutMs: req.TimeoutMs, InsecureTLS: req.InsecureTLS,
		RequestTime:     reqTime,
		ResponseCode:    res.Code,
		ResponseTime:    fmt.Sprintf("%dms", res.Ms),
		ResponseHeader:  res.Header,
		ResponseCookie:  res.Cookies,
		ResponseBody:    res.Body,
		ResponseBodyCut: res.BodyTruncated,
		ResponseSize:    len(res.Body),
		RequestHeader:   res.RequestHeader,
		HostIP:          res.RemoteAddr,
		HostIPAddr:      hostIPAddr,
		ClientName:      client,
		Error:           res.Error,
		Created:         created,
		Updated:         now.UnixMilli(),
	}
}
