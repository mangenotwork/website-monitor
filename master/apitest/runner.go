package apitest

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"website-monitor/master/dao"
	"website-monitor/master/entity"
)

const (
	// DefaultTimeout 未配置超时时，单个接口请求的默认超时。
	DefaultTimeout = 15 * time.Second
	// MinTimeout 允许的最小超时，避免把监测端瞬间打满。
	MinTimeout = time.Second
	// MaxTimeout 允许的最大超时，防止请求长时间挂住。
	MaxTimeout = 60 * time.Second
	// reportBodyLimit 报告里保留的响应体长度；断言仍基于完整响应（上限 2MB）。
	reportBodyLimit = 16 << 10
	// reportHeaderLimit 报告里保留的响应头总字符预算，避免服务器用超大 Header 撑大 data.db。
	reportHeaderLimit = 32 << 10
	// reportHeaderValueLimit 单个响应头值的长度上限。
	reportHeaderValueLimit = 4 << 10
	// reportHeaderCountLimit 报告中保留的响应头条目数上限。
	reportHeaderCountLimit = 64
)

var runSeq int64

// NewRunID 生成运行记录 ID。
// 不直接复用 utils.IDStr：它每次新建 IdWorker，同一毫秒内连续触发会得到相同 ID，
// 而接口测试一次批跑可能在同一毫秒结束，报告会互相覆盖。
func NewRunID() string {
	return fmt.Sprintf("run-%d-%d", time.Now().UnixMilli(), atomic.AddInt64(&runSeq, 1))
}

// RunOptions 一次执行需要的输入。
type RunOptions struct {
	Collection *entity.APITestCollection
	Cases      []*entity.APITestCase
	Vars       map[string]string // 运行前追加/覆盖的临时变量
	StopOnFail bool              // 用例失败后是否停止后续用例
	Trigger    string            // collection / case
}

// Run 顺序执行用例并生成报告。
// 每个用例的提取结果会写回变量表，供后续用例使用；除非 StopOnFail，
// 单个用例失败不会中断整批执行。
func Run(opts *RunOptions) *entity.APITestRun {
	start := time.Now()
	run := &entity.APITestRun{
		ID:        NewRunID(),
		Trigger:   opts.Trigger,
		StartAt:   start.UnixMilli(),
		Status:    entity.APITestPass,
		Variables: map[string]string{},
		Cases:     make([]*entity.APITestCaseResult, 0),
	}
	if run.Trigger == "" {
		run.Trigger = entity.APITestTriggerCollection
	}

	if opts.Collection == nil {
		run.Status = entity.APITestError
		run.EndAt = time.Now().UnixMilli()
		run.DurationMs = time.Since(start).Milliseconds()
		return run
	}
	run.CollectionID = opts.Collection.ID
	run.CollectionName = opts.Collection.Name

	vars := buildVars(opts.Collection, opts.Vars)
	cases := sortCases(opts.Cases)

	for _, c := range cases {
		if c == nil {
			continue
		}
		result := executeCase(c, opts.Collection, vars)
		run.Cases = append(run.Cases, result)

		switch result.Status {
		case entity.APITestPass:
			run.Passed++
		case entity.APITestFail:
			run.Failed++
		default:
			run.Errored++
		}
		run.Total++

		if opts.StopOnFail && result.Status != entity.APITestPass {
			break
		}
	}

	run.EndAt = time.Now().UnixMilli()
	run.DurationMs = run.EndAt - run.StartAt
	if run.Total == 0 {
		// 防御：没有执行任何用例不能算通过，避免调用方误判
		run.Status = entity.APITestError
	} else {
		run.Status = overallStatus(run)
	}
	run.Variables = copyVars(vars)
	return run
}

// overallStatus 汇总整批状态：有错误优先，其次失败。
func overallStatus(run *entity.APITestRun) string {
	switch {
	case run.Errored > 0:
		return entity.APITestError
	case run.Failed > 0:
		return entity.APITestFail
	default:
		return entity.APITestPass
	}
}

// buildVars 合并集合变量、隐式 baseURL 与运行临时变量。
func buildVars(coll *entity.APITestCollection, extra map[string]string) map[string]string {
	vars := VarsFromCollection(coll.Variables)
	if coll.BaseURL != "" {
		// 只提供一个隐式变量，报告里的变量快照不会出现大小写绕名的重复键。
		if _, exists := vars["baseURL"]; !exists {
			vars["baseURL"] = coll.BaseURL
		}
	}
	for k, v := range extra {
		if strings.TrimSpace(k) == "" {
			continue
		}
		vars[k] = v
	}
	return vars
}

// sortCases 按 Sort 升序，Sort 相同再按创建时间。
func sortCases(cases []*entity.APITestCase) []*entity.APITestCase {
	out := make([]*entity.APITestCase, 0, len(cases))
	for _, c := range cases {
		if c != nil {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].Created < out[j].Created
	})
	return out
}

// executeCase 执行一个用例：构造请求、判定断言、提取变量。
func executeCase(c *entity.APITestCase, coll *entity.APITestCollection, vars map[string]string) *entity.APITestCaseResult {
	result := &entity.APITestCaseResult{
		CaseID:    c.ID,
		Name:      c.Name,
		Method:    strings.ToUpper(c.Method),
		Status:    entity.APITestError,
		StartedAt: time.Now().UnixMilli(),
	}

	req, finalURL, err := prepareRequest(c, coll, vars)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.URL = finalURL

	// 断言也会引用变量，先展开再发请求：变量缺失应在请求前就暴露，而不是发完再报断言失败。
	checks, err := runnableAssertions(c.Assertions, vars)
	if err != nil {
		result.Error = err.Error()
		return result
	}

	res, err := dao.SafeRequest(req)
	if err != nil {
		result.Error = err.Error()
		return result
	}

	result.RespCode = res.Code
	result.RespSize = len(res.Body)
	result.RespTimeMs = res.Ms.Milliseconds()
	result.RespHeader = previewHeaders(res.Header)
	result.RespBody = previewBody(res.Body)

	ctx := &AssertContext{
		Code:     res.Code,
		Header:   res.Header,
		Cookies:  res.Cookies,
		Body:     res.Body,
		Duration: res.Ms,
	}

	passed := true
	for _, a := range checks {
		assertResult := EvalAssertion(a, ctx)
		result.Assertions = append(result.Assertions, assertResult)
		if !assertResult.Pass {
			passed = false
		}
	}

	extracted, exErrs := applyExtractors(c.Extractors, ctx, vars)
	result.Extracted = extracted
	if len(exErrs) > 0 {
		result.Error = strings.Join(exErrs, "; ")
		result.Status = entity.APITestError
		return result
	}

	if passed {
		result.Status = entity.APITestPass
	} else {
		result.Status = entity.APITestFail
	}
	return result
}

// prepareRequest 展开变量、合并集合 Header、拼接 Query 并构造请求体。
func prepareRequest(c *entity.APITestCase, coll *entity.APITestCollection, vars map[string]string) (*dao.SafeRequestOptions, string, error) {
	rawURL, err := Expand(strings.TrimSpace(c.URL), vars)
	if err != nil {
		return nil, "", err
	}
	fullURL, err := resolveURL(coll.BaseURL, rawURL)
	if err != nil {
		return nil, "", err
	}

	query, err := ExpandMap(c.Query, vars)
	if err != nil {
		return nil, "", err
	}
	if len(query) > 0 {
		if fullURL, err = appendQuery(fullURL, query); err != nil {
			return nil, "", err
		}
	}

	header := make(map[string]string)
	collHeader, err := ExpandMap(coll.Header, vars)
	if err != nil {
		return nil, "", err
	}
	for k, v := range collHeader {
		header[k] = v
	}
	caseHeader, err := ExpandMap(c.Header, vars)
	if err != nil {
		return nil, "", err
	}
	for k, v := range caseHeader {
		header[k] = v
	}

	body, contentType, err := buildBody(c, vars)
	if err != nil {
		return nil, "", err
	}

	return &dao.SafeRequestOptions{
		Method:      strings.ToUpper(c.Method),
		URL:         fullURL,
		Header:      header,
		Body:        body,
		ContentType: contentType,
		Timeout:     effectiveTimeout(c.TimeoutMs),
	}, fullURL, nil
}

// resolveURL 把相对地址拼到集合 BaseURL 上。
func resolveURL(base, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("请求地址为空")
	}

	u, err := url.Parse(raw)
	if err == nil && u.IsAbs() {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", fmt.Errorf("仅支持 http/https 地址")
		}
		return raw, nil
	}

	base = strings.TrimSpace(base)
	if base == "" {
		return "", fmt.Errorf("用例地址不是绝对 URL，且集合未配置 BaseURL")
	}
	b, err := url.Parse(base)
	if err != nil || !b.IsAbs() {
		return "", fmt.Errorf("集合 BaseURL 非法: %s", base)
	}
	if b.Scheme != "http" && b.Scheme != "https" {
		return "", fmt.Errorf("集合 BaseURL 仅支持 http/https")
	}

	ref, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("用例地址非法: %w", err)
	}
	if !strings.HasPrefix(raw, "/") && !strings.HasSuffix(b.Path, "/") {
		// https://api.example.com/v1 + orders → /v1/orders，而不是把 v1 当文件名替换掉
		b.Path += "/"
	}
	return b.ResolveReference(ref).String(), nil
}

// appendQuery 合并已有 Query 与新参数，同名参数以新值为准。
func appendQuery(rawURL string, query map[string]string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("请求地址非法: %w", err)
	}
	q := u.Query()
	for k, v := range query {
		if strings.TrimSpace(k) == "" {
			continue
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// buildBody 按 BodyType 构造请求体与默认 Content-Type。
func buildBody(c *entity.APITestCase, vars map[string]string) ([]byte, string, error) {
	switch strings.ToLower(strings.TrimSpace(c.BodyType)) {
	case "", "none":
		return nil, "", nil

	case "json":
		if c.BodyJSON == "" {
			return nil, "application/json", nil
		}
		body, err := Expand(c.BodyJSON, vars)
		if err != nil {
			return nil, "", err
		}
		return []byte(body), "application/json", nil

	case "text":
		body, err := Expand(c.BodyText, vars)
		if err != nil {
			return nil, "", err
		}
		return []byte(body), "text/plain; charset=utf-8", nil

	case "xml":
		body, err := Expand(c.BodyText, vars)
		if err != nil {
			return nil, "", err
		}
		return []byte(body), "application/xml; charset=utf-8", nil

	case "x-www-form-urlencoded":
		form, err := ExpandMap(c.BodyXWWWForm, vars)
		if err != nil {
			return nil, "", err
		}
		values := url.Values{}
		for k, v := range form {
			if strings.TrimSpace(k) == "" {
				continue
			}
			values.Set(k, v)
		}
		return []byte(values.Encode()), "application/x-www-form-urlencoded", nil

	case "form-data":
		form, err := ExpandMap(c.BodyFormData, vars)
		if err != nil {
			return nil, "", err
		}
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		for k, v := range form {
			if strings.TrimSpace(k) == "" {
				continue
			}
			if err := writer.WriteField(k, v); err != nil {
				_ = writer.Close()
				return nil, "", fmt.Errorf("构造 form-data 失败: %w", err)
			}
		}
		if err := writer.Close(); err != nil {
			return nil, "", fmt.Errorf("构造 form-data 失败: %w", err)
		}
		return buf.Bytes(), writer.FormDataContentType(), nil
	}

	return nil, "", fmt.Errorf("未知的请求体类型: %s", c.BodyType)
}

// effectiveTimeout 夹取超时范围。
func effectiveTimeout(ms int64) time.Duration {
	if ms <= 0 {
		return DefaultTimeout
	}
	d := time.Duration(ms) * time.Millisecond
	if d < MinTimeout {
		d = MinTimeout
	}
	if d > MaxTimeout {
		d = MaxTimeout
	}
	return d
}

// runnableAssertions 展开断言里可引用的变量，并补齐默认断言。
// 没有配置断言时默认要求 2xx，否则任何一个 500 都会被当成通过。
// 变量缺失返回错误而不是静默保留原样，避免断言把 "{{token}}" 当普通文本比较。
func runnableAssertions(list []*entity.APITestAssertion, vars map[string]string) ([]*entity.APITestAssertion, error) {
	out := make([]*entity.APITestAssertion, 0, len(list)+1)
	for _, a := range list {
		if a == nil || !a.Enable {
			continue
		}
		cp := *a
		expanded, err := Expand(cp.Target, vars)
		if err != nil {
			return nil, err
		}
		cp.Target = expanded
		expanded, err = Expand(cp.Expected, vars)
		if err != nil {
			return nil, err
		}
		cp.Expected = expanded
		out = append(out, &cp)
	}
	if len(out) == 0 {
		out = append(out, &entity.APITestAssertion{
			ID:       "default-status",
			Enable:   true,
			Type:     entity.APITestAssertStatus,
			Op:       entity.APITestOpEq,
			Expected: "2xx",
		})
	}
	return out, nil
}

// applyExtractors 提取变量并写回 vars，返回本次提取成功的键值与错误信息。
func applyExtractors(list []*entity.APITestExtractor, ctx *AssertContext, vars map[string]string) (map[string]string, []string) {
	extracted := make(map[string]string)
	errs := make([]string, 0)

	for _, ex := range list {
		if ex == nil || !ex.Enable {
			continue
		}
		if ex.Name == "" {
			errs = append(errs, "提取变量名为空")
			continue
		}

		value, err := Extract(ex, ctx)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", ex.Name, err))
			continue
		}
		extracted[ex.Name] = value
		vars[ex.Name] = value
	}
	return extracted, errs
}

// previewBody 截断响应体后转成文本，避免一次大响应撑大 data.db。
func previewBody(body []byte) string {
	s := string(body)
	if len(s) <= reportBodyLimit {
		return s
	}
	return s[:reportBodyLimit] + "\n...(响应体超过 " + strconv.Itoa(reportBodyLimit) + " 字节，已截断)"
}

// previewHeaders 截断响应头，控制报告体积。
// 单个 Header 值超过 4KB 会被截断；累计超过 32KB 后剩余 Header 不再写入报告
// （断言用的是完整响应头，不受这里影响）。
func previewHeaders(header http.Header) map[string][]string {
	out := make(map[string][]string, len(header))
	if len(header) == 0 {
		return out
	}

	budget := reportHeaderLimit
	for k, values := range header {
		if len(out) >= reportHeaderCountLimit || budget <= len(k)+4 {
			break
		}
		budget -= len(k) + 4
		trimmed := make([]string, 0, len(values))
		for _, v := range values {
			if budget <= 0 {
				break
			}
			if len(v) > reportHeaderValueLimit {
				v = v[:reportHeaderValueLimit] + "...(已截断)"
			}
			if len(v) > budget {
				v = v[:budget] + "...(已截断)"
			}
			trimmed = append(trimmed, v)
			budget -= len(v)
		}
		if len(trimmed) > 0 {
			out[k] = trimmed
		}
	}
	return out
}

// copyVars 拷贝变量快照，避免报告与后续执行共享同一个 map。
func copyVars(vars map[string]string) map[string]string {
	out := make(map[string]string, len(vars))
	for k, v := range vars {
		out[k] = v
	}
	return out
}
