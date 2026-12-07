package handler

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mangenotwork/common/ginHelper"
	"github.com/mangenotwork/common/log"

	"website-monitor/master/apitest"
	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

const (
	maxAPITestNameLen     = 120
	maxAPITestNoteLen     = 2000
	maxAPITestURLen       = 2048
	maxAPITestVariable    = 100
	maxAPITestAssertion   = 30
	maxAPITestExtractor   = 30
	maxAPITestHeaderItem  = 50
	maxAPITestHeaderValue = 10_000  // 单个 Header/Query/表单值上限
	maxAPITestCases       = 300     // 单集合用例上限，避免报告累计过大
	maxAPITestBodySize    = 1 << 20 // 1MB，请求体落库前先限制大小
	maxAPITestVarValue    = 10_000
)

// apiTestVarNamePattern 变量/提取器名称必须是合法标识符，避免 {{a b}} 这类无法表达的变量。
var apiTestVarNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]*$`)

// 接口测试支持的 HTTP 方法与请求体类型。
var apiTestMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "HEAD": true, "OPTIONS": true,
}

var apiTestBodyTypes = map[string]bool{
	"": true, "none": true, "json": true, "text": true,
	"xml": true, "x-www-form-urlencoded": true, "form-data": true,
}

// newAPITestID 生成集合/用例 ID，随机前缀便于人工区分。
func newAPITestID(prefix string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err == nil {
		return prefix + "-" + hex.EncodeToString(buf)
	}
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// APITestCollectionParam 集合的创建/编辑参数。
type APITestCollectionParam struct {
	Name      string                    `json:"name"`
	Note      string                    `json:"note"`
	BaseURL   string                    `json:"baseURL"`
	Header    map[string]string         `json:"header"`
	Variables []*entity.APITestVariable `json:"variables"`
}

// parseAPITestCollectionParam 校验集合参数并做去空白处理。
// BaseURL 可以是空串（用例全用绝对地址），但一旦填写就必须是合法的 http/https 地址。
func parseAPITestCollectionParam(c *ginHelper.GinCtx) (*APITestCollectionParam, error) {
	param := &APITestCollectionParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, err
	}

	param.Name = strings.TrimSpace(param.Name)
	if param.Name == "" {
		return nil, fmt.Errorf("集合名称不能为空")
	}
	if len([]rune(param.Name)) > maxAPITestNameLen {
		return nil, fmt.Errorf("集合名称不能超过 %d 个字符", maxAPITestNameLen)
	}

	param.Note = strings.TrimSpace(param.Note)
	if len([]rune(param.Note)) > maxAPITestNoteLen {
		return nil, fmt.Errorf("集合描述不能超过 %d 个字符", maxAPITestNoteLen)
	}

	base := strings.TrimSpace(param.BaseURL)
	if base != "" {
		u, err := url.Parse(base)
		if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("BaseURL 必须是 http/https 地址")
		}
		if u.Host == "" {
			return nil, fmt.Errorf("BaseURL 缺少主机名")
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("BaseURL 不要带 Query 或 Fragment")
		}
		base = strings.TrimSuffix(base, "/")
	}
	param.BaseURL = base

	header, err := sanitizeAPITestHeader(param.Header, "集合 Header")
	if err != nil {
		return nil, err
	}
	param.Header = header

	vars, err := sanitizeAPITestVariables(param.Variables)
	if err != nil {
		return nil, err
	}
	param.Variables = vars

	return param, nil
}

// sanitizeAPITestHeader 去掉空 key，并限制 Header 数量。
func sanitizeAPITestHeader(header map[string]string, label string) (map[string]string, error) {
	out := make(map[string]string, len(header))
	for k, v := range header {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if len(out) >= maxAPITestHeaderItem {
			return nil, fmt.Errorf("%s 最多 %d 项", label, maxAPITestHeaderItem)
		}
		if len(v) > maxAPITestHeaderValue {
			return nil, fmt.Errorf("%s 的 %s 值超过 %d 字节", label, k, maxAPITestHeaderValue)
		}
		out[k] = v
	}
	return out, nil
}

// sanitizeAPITestVariables 校验变量名唯一且合法，丢弃空行。
func sanitizeAPITestVariables(list []*entity.APITestVariable) ([]*entity.APITestVariable, error) {
	out := make([]*entity.APITestVariable, 0, len(list))
	seen := make(map[string]bool, len(list))

	for _, v := range list {
		if v == nil {
			continue
		}
		key := strings.TrimSpace(v.Key)
		if key == "" {
			continue
		}
		if !apiTestVarNamePattern.MatchString(key) {
			return nil, fmt.Errorf("变量名非法: %s（只允许字母、数字、下划线、点和短横线）", key)
		}
		if seen[key] {
			return nil, fmt.Errorf("变量名重复: %s", key)
		}
		if len(out) >= maxAPITestVariable {
			return nil, fmt.Errorf("变量最多 %d 个", maxAPITestVariable)
		}
		if len(v.Value) > maxAPITestVarValue {
			return nil, fmt.Errorf("变量 %s 的值过长", key)
		}
		seen[key] = true
		note := strings.TrimSpace(v.Note)
		if len([]rune(note)) > maxAPITestNoteLen {
			return nil, fmt.Errorf("变量 %s 的备注过长", key)
		}
		out = append(out, &entity.APITestVariable{
			Key:    key,
			Value:  v.Value,
			Enable: v.Enable,
			Note:   note,
		})
	}
	return out, nil
}

// APITestCollectionList 返回接口测试集合列表。
func APITestCollectionList(c *ginHelper.GinCtx) {
	list, err := dao.NewAPITest().CollectionList()
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(list, "")
}

// APITestCollectionGet 返回单个集合。
func APITestCollectionGet(c *ginHelper.GinCtx) {
	data, err := loadAPITestCollection(c.Param("colId"))
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "")
}

// APITestCollectionAdd 创建集合。
func APITestCollectionAdd(c *ginHelper.GinCtx) {
	param, err := parseAPITestCollectionParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	now := time.Now().Unix()
	col := &entity.APITestCollection{
		ID:        newAPITestID("col"),
		Name:      param.Name,
		Note:      param.Note,
		BaseURL:   param.BaseURL,
		Header:    param.Header,
		Variables: param.Variables,
		Created:   now,
		Updated:   now,
	}
	if err := dao.NewAPITest().CollectionSave(col); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(col, "集合已创建")
}

// APITestCollectionEdit 编辑集合，保留用例数与最近执行摘要。
func APITestCollectionEdit(c *ginHelper.GinCtx) {
	old, err := loadAPITestCollection(c.Param("colId"))
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	param, err := parseAPITestCollectionParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	col := *old
	col.Name = param.Name
	col.Note = param.Note
	col.BaseURL = param.BaseURL
	col.Header = param.Header
	col.Variables = param.Variables
	col.Updated = time.Now().Unix()

	if err := dao.NewAPITest().CollectionSave(&col); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(&col, "集合已保存")
}

// APITestCollectionDelete 删除集合（含用例与报告）。
func APITestCollectionDelete(c *ginHelper.GinCtx) {
	if err := dao.NewAPITest().CollectionDelete(c.Param("colId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "集合已删除")
}

// loadAPITestCollection 读取集合并把 ISNULL 转成更友好的错误。
func loadAPITestCollection(id string) (*entity.APITestCollection, error) {
	col, err := dao.NewAPITest().CollectionGet(id)
	if err != nil {
		if err == dao.ISNULL {
			return nil, fmt.Errorf("集合不存在")
		}
		return nil, err
	}
	return col, nil
}

// APITestCaseParam 用例的保存参数。
type APITestCaseParam struct {
	ID           string                     `json:"id"`
	Name         string                     `json:"name"`
	Note         string                     `json:"note"`
	Method       string                     `json:"method"`
	URL          string                     `json:"url"`
	Header       map[string]string          `json:"header"`
	Query        map[string]string          `json:"query"`
	BodyType     string                     `json:"bodyType"`
	BodyJSON     string                     `json:"bodyJson"`
	BodyText     string                     `json:"bodyText"`
	BodyFormData map[string]string          `json:"bodyFormData"`
	BodyXWWWForm map[string]string          `json:"bodyXWWWForm"`
	TimeoutMs    int64                      `json:"timeoutMs"`
	Assertions   []*entity.APITestAssertion `json:"assertions"`
	Extractors   []*entity.APITestExtractor `json:"extractors"`
	Sort         int                        `json:"sort"`
}

// parseAPITestCaseParam 校验用例参数，包括断言/提取器的类型、操作符与必填字段。
func parseAPITestCaseParam(c *ginHelper.GinCtx) (*APITestCaseParam, error) {
	param := &APITestCaseParam{}
	if err := c.GetPostArgs(param); err != nil {
		return nil, err
	}

	param.Name = strings.TrimSpace(param.Name)
	if param.Name == "" {
		return nil, fmt.Errorf("用例名称不能为空")
	}
	if len([]rune(param.Name)) > maxAPITestNameLen {
		return nil, fmt.Errorf("用例名称不能超过 %d 个字符", maxAPITestNameLen)
	}
	param.Note = strings.TrimSpace(param.Note)
	if len([]rune(param.Note)) > maxAPITestNoteLen {
		return nil, fmt.Errorf("用例描述不能超过 %d 个字符", maxAPITestNoteLen)
	}

	param.Method = strings.ToUpper(strings.TrimSpace(param.Method))
	if param.Method == "" {
		param.Method = "GET"
	}
	if !apiTestMethods[param.Method] {
		return nil, fmt.Errorf("不支持的请求方法: %s", param.Method)
	}

	param.URL = strings.TrimSpace(param.URL)
	if param.URL == "" {
		return nil, fmt.Errorf("请求地址不能为空")
	}
	if len(param.URL) > maxAPITestURLen {
		return nil, fmt.Errorf("请求地址过长")
	}

	param.BodyType = strings.ToLower(strings.TrimSpace(param.BodyType))
	if !apiTestBodyTypes[param.BodyType] {
		return nil, fmt.Errorf("不支持的请求体类型: %s", param.BodyType)
	}
	if len(param.BodyJSON) > maxAPITestBodySize || len(param.BodyText) > maxAPITestBodySize {
		return nil, fmt.Errorf("请求体超过 %d 字节", maxAPITestBodySize)
	}

	header, err := sanitizeAPITestHeader(param.Header, "用例 Header")
	if err != nil {
		return nil, err
	}
	param.Header = header
	query, err := sanitizeAPITestHeader(param.Query, "Query 参数")
	if err != nil {
		return nil, err
	}
	param.Query = query
	form, err := sanitizeAPITestHeader(param.BodyFormData, "form-data 字段")
	if err != nil {
		return nil, err
	}
	param.BodyFormData = form
	xwww, err := sanitizeAPITestHeader(param.BodyXWWWForm, "x-www-form-urlencoded 字段")
	if err != nil {
		return nil, err
	}
	param.BodyXWWWForm = xwww

	switch {
	case param.TimeoutMs == 0:
		// 0 表示使用默认超时
	case param.TimeoutMs < 1000 || param.TimeoutMs > 60000:
		return nil, fmt.Errorf("超时时间需在 1000-60000 ms 之间")
	}

	assertions, err := sanitizeAPITestAssertions(param.Assertions)
	if err != nil {
		return nil, err
	}
	param.Assertions = assertions

	extractors, err := sanitizeAPITestExtractors(param.Extractors)
	if err != nil {
		return nil, err
	}
	param.Extractors = extractors

	if param.Sort < 0 {
		return nil, fmt.Errorf("排序值不能为负数")
	}
	return param, nil
}

// sanitizeAPITestAssertions 校验断言类型、操作符与必填字段，并为新断言补 ID。
func sanitizeAPITestAssertions(list []*entity.APITestAssertion) ([]*entity.APITestAssertion, error) {
	out := make([]*entity.APITestAssertion, 0, len(list))
	if len(list) > maxAPITestAssertion {
		return nil, fmt.Errorf("断言最多 %d 条", maxAPITestAssertion)
	}

	for _, a := range list {
		if a == nil {
			continue
		}
		item := *a
		item.Type = strings.TrimSpace(item.Type)
		item.Op = strings.ToLower(strings.TrimSpace(item.Op))
		item.Target = strings.TrimSpace(item.Target)
		item.Expected = strings.TrimSpace(item.Expected)
		if item.ID == "" {
			item.ID = newAPITestID("assert")
		}

		switch item.Type {
		case entity.APITestAssertStatus:
			if item.Op == "" {
				item.Op = entity.APITestOpEq
			}
			if !apiTestCompareOpAllowed(item.Op) {
				return nil, fmt.Errorf("状态码断言不支持操作符: %s", item.Op)
			}
			if item.Expected == "" {
				return nil, fmt.Errorf("状态码断言需要填写期望状态码")
			}
		case entity.APITestAssertRespTime:
			if item.Op == "" {
				item.Op = entity.APITestOpLt
			}
			if !apiTestNumericOpAllowed(item.Op) {
				return nil, fmt.Errorf("响应时间断言只支持数字比较")
			}
			if item.Expected == "" {
				return nil, fmt.Errorf("响应时间断言需要填写毫秒数")
			}
			if _, err := strconv.ParseFloat(item.Expected, 64); err != nil {
				return nil, fmt.Errorf("响应时间断言的期望值不是数字: %s", item.Expected)
			}
		case entity.APITestAssertBodyContains, entity.APITestAssertBodyNotContains:
			if item.Expected == "" {
				return nil, fmt.Errorf("响应体文本断言需要填写期望文本")
			}
		case entity.APITestAssertBodyRegex:
			if item.Expected == "" {
				return nil, fmt.Errorf("响应体正则断言需要填写正则表达式")
			}
			if _, err := regexp.Compile(item.Expected); err != nil {
				return nil, fmt.Errorf("正则表达式非法: %w", err)
			}
		case entity.APITestAssertJSON:
			if item.Target == "" {
				return nil, fmt.Errorf("JSON 断言需要填写 JSONPath")
			}
			if item.Op == "" {
				item.Op = entity.APITestOpEq
			}
			if !apiTestOpAllowed(item.Op) {
				return nil, fmt.Errorf("JSON 断言不支持操作符: %s", item.Op)
			}
			if item.Op == entity.APITestOpRegex {
				if item.Expected == "" {
					return nil, fmt.Errorf("正则断言需要填写正则表达式")
				}
				if _, err := regexp.Compile(item.Expected); err != nil {
					return nil, fmt.Errorf("正则表达式非法: %w", err)
				}
			}
		case entity.APITestAssertHeader:
			if item.Target == "" {
				return nil, fmt.Errorf("响应头断言需要填写响应头名")
			}
			if item.Op == "" {
				item.Op = entity.APITestOpEq
			}
			if !apiTestHeaderOpAllowed(item.Op) {
				return nil, fmt.Errorf("响应头断言不支持操作符: %s", item.Op)
			}
			if item.Op == entity.APITestOpRegex {
				if item.Expected == "" {
					return nil, fmt.Errorf("正则断言需要填写正则表达式")
				}
				if _, err := regexp.Compile(item.Expected); err != nil {
					return nil, fmt.Errorf("正则表达式非法: %w", err)
				}
			}
		default:
			return nil, fmt.Errorf("未知的断言类型: %s", item.Type)
		}

		if len([]rune(item.Target)) > maxAPITestURLen {
			return nil, fmt.Errorf("断言目标过长")
		}
		if len([]rune(item.Expected)) > maxAPITestVarValue {
			return nil, fmt.Errorf("断言期望值过长")
		}
		out = append(out, &item)
	}
	return out, nil
}

// apiTestCompareOpAllowed 状态码只做数值比较，不允许 contains/regex/exists。
func apiTestCompareOpAllowed(op string) bool {
	switch op {
	case entity.APITestOpEq, entity.APITestOpNe, entity.APITestOpGt, entity.APITestOpGte,
		entity.APITestOpLt, entity.APITestOpLte:
		return true
	}
	return false
}

// apiTestHeaderOpAllowed 响应头只做文本比较；数值比较没有实际意义，
// 留在这里会让断言保存成功但运行时永远失败。
func apiTestHeaderOpAllowed(op string) bool {
	switch op {
	case entity.APITestOpEq, entity.APITestOpNe, entity.APITestOpContains, entity.APITestOpNotContains,
		entity.APITestOpRegex, entity.APITestOpExists, entity.APITestOpNotExists:
		return true
	}
	return false
}

// apiTestOpAllowed 返回操作符是否在通用白名单内。
func apiTestOpAllowed(op string) bool {
	switch op {
	case entity.APITestOpEq, entity.APITestOpNe, entity.APITestOpContains, entity.APITestOpNotContains,
		entity.APITestOpRegex, entity.APITestOpExists, entity.APITestOpNotExists,
		entity.APITestOpGt, entity.APITestOpGte, entity.APITestOpLt, entity.APITestOpLte:
		return true
	}
	return false
}

// apiTestNumericOpAllowed 返回操作符是否只做数字比较。
func apiTestNumericOpAllowed(op string) bool {
	switch op {
	case entity.APITestOpEq, entity.APITestOpNe, entity.APITestOpGt, entity.APITestOpGte,
		entity.APITestOpLt, entity.APITestOpLte:
		return true
	}
	return false
}

// sanitizeAPITestExtractors 校验提取器，变量名必须唯一。
func sanitizeAPITestExtractors(list []*entity.APITestExtractor) ([]*entity.APITestExtractor, error) {
	out := make([]*entity.APITestExtractor, 0, len(list))
	if len(list) > maxAPITestExtractor {
		return nil, fmt.Errorf("变量提取最多 %d 条", maxAPITestExtractor)
	}
	seen := make(map[string]bool)

	for _, ex := range list {
		if ex == nil {
			continue
		}
		item := *ex
		item.Type = strings.TrimSpace(item.Type)
		item.Name = strings.TrimSpace(item.Name)
		item.Expression = strings.TrimSpace(item.Expression)
		if item.ID == "" {
			item.ID = newAPITestID("extract")
		}

		switch item.Type {
		case entity.APITestExtractJSON:
			if item.Expression == "" {
				return nil, fmt.Errorf("JSONPath 提取需要填写表达式")
			}
		case entity.APITestExtractHeader:
			if item.Expression == "" {
				return nil, fmt.Errorf("响应头提取需要填写响应头名")
			}
		case entity.APITestExtractRegex:
			if item.Expression == "" {
				return nil, fmt.Errorf("正则提取需要填写正则表达式")
			}
			if _, err := regexp.Compile(item.Expression); err != nil {
				return nil, fmt.Errorf("正则表达式非法: %w", err)
			}
		case entity.APITestExtractCookie:
			if item.Expression == "" {
				return nil, fmt.Errorf("Cookie 提取需要填写 Cookie 名")
			}
		default:
			return nil, fmt.Errorf("未知的提取类型: %s", item.Type)
		}

		if !apiTestVarNamePattern.MatchString(item.Name) {
			return nil, fmt.Errorf("提取变量名非法: %s", item.Name)
		}
		if len([]rune(item.Name)) > 80 {
			return nil, fmt.Errorf("提取变量名过长: %s", item.Name)
		}
		if len([]rune(item.Expression)) > maxAPITestURLen {
			return nil, fmt.Errorf("提取表达式过长")
		}
		if seen[item.Name] {
			return nil, fmt.Errorf("提取变量名重复: %s", item.Name)
		}
		seen[item.Name] = true
		out = append(out, &item)
	}
	return out, nil
}

// APITestCaseList 返回集合下的全部用例。
func APITestCaseList(c *ginHelper.GinCtx) {
	list, err := dao.NewAPITest().CaseList(c.Param("colId"))
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(list, "")
}

// APITestCaseGet 返回单个用例。
func APITestCaseGet(c *ginHelper.GinCtx) {
	colID := c.Param("colId")
	caseID := c.Param("caseId")
	data, err := dao.NewAPITest().CaseGet(colID, caseID)
	if err != nil {
		if err == dao.ISNULL {
			err = fmt.Errorf("用例不存在")
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(data, "")
}

// APITestCaseSave 新增或更新用例。
func APITestCaseSave(c *ginHelper.GinCtx) {
	colID := c.Param("colId")
	col, err := loadAPITestCollection(colID)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	param, err := parseAPITestCaseParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	now := time.Now().Unix()
	item := &entity.APITestCase{
		ID:           param.ID,
		CollectionID: col.ID,
		Name:         param.Name,
		Note:         param.Note,
		Method:       param.Method,
		URL:          param.URL,
		Header:       param.Header,
		Query:        param.Query,
		BodyType:     param.BodyType,
		BodyJSON:     param.BodyJSON,
		BodyText:     param.BodyText,
		BodyFormData: param.BodyFormData,
		BodyXWWWForm: param.BodyXWWWForm,
		TimeoutMs:    param.TimeoutMs,
		Assertions:   param.Assertions,
		Extractors:   param.Extractors,
		Sort:         param.Sort,
		Updated:      now,
	}

	if item.ID == "" {
		if col.CaseCount >= maxAPITestCases {
			c.APIOutPutError(nil, fmt.Sprintf("单个集合最多 %d 个用例", maxAPITestCases))
			return
		}
		item.ID = newAPITestID("case")
		item.Created = now
		if item.Sort == 0 {
			item.Sort = nextAPITestSort(col.ID)
		}
	} else {
		old, getErr := dao.NewAPITest().CaseGet(col.ID, item.ID)
		if getErr != nil {
			c.APIOutPutError(nil, "用例不存在")
			return
		}
		item.Created = old.Created
		if item.Sort == 0 {
			item.Sort = old.Sort
		}
	}

	if err := dao.NewAPITest().CaseSave(item); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(item, "用例已保存")
}

// nextAPITestSort 返回集合内下一个排序值。
func nextAPITestSort(colID string) int {
	list, err := dao.NewAPITest().CaseList(colID)
	if err != nil {
		return 1
	}
	max := 0
	for _, c := range list {
		if c.Sort > max {
			max = c.Sort
		}
	}
	return max + 1
}

// APITestCaseDelete 删除用例。
func APITestCaseDelete(c *ginHelper.GinCtx) {
	colID := c.Param("colId")
	caseID := c.Param("caseId")
	if err := dao.NewAPITest().CaseDelete(colID, caseID); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "用例已删除")
}

// APITestRunParam 执行接口测试的附加参数。
type APITestRunParam struct {
	Vars       map[string]string `json:"vars"`
	StopOnFail bool              `json:"stopOnFail"`
}

// parseAPITestRunParam 校验运行变量。
func parseAPITestRunParam(c *ginHelper.GinCtx) (*APITestRunParam, error) {
	param := &APITestRunParam{}
	if err := c.GetPostArgs(param); err != nil {
		// 允许不传 body：前端在“直接运行”时可能发空请求
		if err == io.EOF {
			return &APITestRunParam{Vars: map[string]string{}}, nil
		}
		return nil, err
	}
	if param.Vars == nil {
		param.Vars = map[string]string{}
	}
	if len(param.Vars) > maxAPITestVariable {
		return nil, fmt.Errorf("运行变量最多 %d 个", maxAPITestVariable)
	}
	for k, v := range param.Vars {
		if !apiTestVarNamePattern.MatchString(strings.TrimSpace(k)) {
			return nil, fmt.Errorf("运行变量名非法: %s", k)
		}
		if len(v) > maxAPITestVarValue {
			return nil, fmt.Errorf("运行变量 %s 的值过长", k)
		}
	}
	return param, nil
}

// APITestRunCollection 执行整个集合，保存报告并返回。
func APITestRunCollection(c *ginHelper.GinCtx) {
	col, err := loadAPITestCollection(c.Param("colId"))
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	param, err := parseAPITestRunParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	cases, err := dao.NewAPITest().CaseList(col.ID)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	if len(cases) == 0 {
		c.APIOutPutError(nil, "集合下还没有用例")
		return
	}

	run := apitest.Run(&apitest.RunOptions{
		Collection: col,
		Cases:      cases,
		Vars:       param.Vars,
		StopOnFail: param.StopOnFail,
		Trigger:    entity.APITestTriggerCollection,
	})
	saveAPITestRun(c, run)
}

// APITestRunCase 执行单个用例，保存一份单用例报告。
func APITestRunCase(c *ginHelper.GinCtx) {
	col, err := loadAPITestCollection(c.Param("colId"))
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	param, err := parseAPITestRunParam(c)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}

	item, getErr := dao.NewAPITest().CaseGet(col.ID, c.Param("caseId"))
	if getErr != nil {
		c.APIOutPutError(nil, "用例不存在")
		return
	}

	run := apitest.Run(&apitest.RunOptions{
		Collection: col,
		Cases:      []*entity.APITestCase{item},
		Vars:       param.Vars,
		Trigger:    entity.APITestTriggerCase,
	})
	saveAPITestRun(c, run)
}

// saveAPITestRun 保存报告并返回；保存失败时仍然返回报告，避免用户白跑一次。
func saveAPITestRun(c *ginHelper.GinCtx, run *entity.APITestRun) {
	if err := dao.NewAPITest().RunAdd(run); err != nil {
		log.Error("保存接口测试报告失败: ", err)
		c.APIOutPut(run, "执行完成，但报告保存失败: "+err.Error())
		return
	}
	c.APIOutPut(run, "")
}

// APITestRunList 返回集合最近的执行记录。
func APITestRunList(c *ginHelper.GinCtx) {
	limit := c.GetQueryInt("limit")
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	list, err := dao.NewAPITest().RunList(c.Param("colId"), limit)
	if err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(list, "")
}

// APITestRunGet 返回一份完整报告。
func APITestRunGet(c *ginHelper.GinCtx) {
	colID := c.Param("colId")
	runID := c.Param("runId")
	run, err := dao.NewAPITest().RunGet(colID, runID)
	if err != nil {
		if err == dao.ISNULL {
			err = fmt.Errorf("报告不存在")
		}
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut(run, "")
}

// APITestRunDelete 删除一份报告。
func APITestRunDelete(c *ginHelper.GinCtx) {
	if err := dao.NewAPITest().RunDelete(c.Param("colId"), c.Param("runId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "报告已删除")
}

// APITestRunClear 清空集合的执行记录。
func APITestRunClear(c *ginHelper.GinCtx) {
	if err := dao.NewAPITest().RunClear(c.Param("colId")); err != nil {
		c.APIOutPutError(nil, err.Error())
		return
	}
	c.APIOutPut("成功", "执行记录已清空")
}

// APITestMeta 返回前端需要的枚举与说明，避免前后端各维护一份常量。
type APITestMeta struct {
	Methods      []string            `json:"methods"`
	BodyTypes    []string            `json:"bodyTypes"`
	AssertTypes  []APITestMetaOption `json:"assertTypes"`
	Ops          []APITestMetaOption `json:"ops"`
	ExtractTypes []APITestMetaOption `json:"extractTypes"`
}

// APITestMetaOption 枚举项：值 + 展示名。
type APITestMetaOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// APITestMetaInfo 返回接口测试枚举元数据。
func APITestMetaInfo(c *ginHelper.GinCtx) {
	c.APIOutPut(&APITestMeta{
		Methods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		BodyTypes: []string{"none", "json", "x-www-form-urlencoded", "form-data", "xml", "text"},
		AssertTypes: []APITestMetaOption{
			{entity.APITestAssertStatus, "状态码"},
			{entity.APITestAssertRespTime, "响应时间(ms)"},
			{entity.APITestAssertJSON, "JSON 字段"},
			{entity.APITestAssertHeader, "响应头"},
			{entity.APITestAssertBodyContains, "响应体包含"},
			{entity.APITestAssertBodyNotContains, "响应体不包含"},
			{entity.APITestAssertBodyRegex, "响应体正则"},
		},
		Ops: []APITestMetaOption{
			{entity.APITestOpEq, "等于"},
			{entity.APITestOpNe, "不等于"},
			{entity.APITestOpContains, "包含"},
			{entity.APITestOpNotContains, "不包含"},
			{entity.APITestOpRegex, "匹配正则"},
			{entity.APITestOpExists, "存在"},
			{entity.APITestOpNotExists, "不存在"},
			{entity.APITestOpGt, "大于"},
			{entity.APITestOpGte, "大于等于"},
			{entity.APITestOpLt, "小于"},
			{entity.APITestOpLte, "小于等于"},
		},
		ExtractTypes: []APITestMetaOption{
			{entity.APITestExtractJSON, "JSONPath"},
			{entity.APITestExtractHeader, "响应头"},
			{entity.APITestExtractRegex, "正则"},
			{entity.APITestExtractCookie, "Cookie"},
		},
	}, "")
}
