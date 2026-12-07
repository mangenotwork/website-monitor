package apitest

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"website-monitor/master/entity"
)

// AssertContext 断言与变量提取需要的响应信息。
type AssertContext struct {
	Code     int
	Header   http.Header
	Cookies  []*http.Cookie
	Body     []byte
	Duration time.Duration
}

// EvalAssertion 判定一条断言，永远返回结果对象，失败原因写在 Msg 里。
func EvalAssertion(a *entity.APITestAssertion, ctx *AssertContext) *entity.APITestAssertResult {
	res := &entity.APITestAssertResult{}
	if a == nil {
		res.Pass = false
		res.Msg = "断言为空"
		return res
	}
	res.AssertionID = a.ID
	res.Type = a.Type
	res.Target = a.Target
	res.Op = a.Op
	res.Expected = a.Expected

	switch a.Type {
	case entity.APITestAssertStatus:
		actual := strconv.Itoa(ctx.Code)
		ok, err := matchStatus(a.Op, ctx.Code, a.Expected)
		if err != nil {
			return fail(res, actual, err.Error())
		}
		return done(res, actual, ok, "")

	case entity.APITestAssertRespTime:
		actual := strconv.FormatInt(ctx.Duration.Milliseconds(), 10)
		ok, err := numericCompare(a.Op, actual, a.Expected)
		if err != nil {
			return fail(res, actual, err.Error())
		}
		return done(res, actual, ok, "")

	case entity.APITestAssertBodyContains:
		if a.Expected == "" {
			return fail(res, "", "断言文本为空")
		}
		return done(res, a.Expected, strings.Contains(string(ctx.Body), a.Expected), "")

	case entity.APITestAssertBodyNotContains:
		if a.Expected == "" {
			return fail(res, "", "断言文本为空")
		}
		return done(res, a.Expected, !strings.Contains(string(ctx.Body), a.Expected), "")

	case entity.APITestAssertBodyRegex:
		if a.Expected == "" {
			return fail(res, "", "正则表达式为空")
		}
		re, err := regexp.Compile(a.Expected)
		if err != nil {
			return fail(res, "", "正则表达式非法: "+err.Error())
		}
		matched := re.Match(ctx.Body)
		if matched {
			return done(res, re.FindString(string(ctx.Body)), true, "")
		}
		return done(res, "", false, "")

	case entity.APITestAssertJSON:
		return evalJSONAssertion(res, a, ctx)

	case entity.APITestAssertHeader:
		return evalHeaderAssertion(res, a, ctx)
	}

	res.Msg = "未知的断言类型: " + a.Type
	return res
}

// evalJSONAssertion 按 JSONPath 取实际值再比较。
func evalJSONAssertion(res *entity.APITestAssertResult, a *entity.APITestAssertion, ctx *AssertContext) *entity.APITestAssertResult {
	if a.Target == "" {
		return fail(res, "", "JSONPath 为空")
	}

	val, found, err := JSONPathGet(ctx.Body, a.Target)
	if err != nil {
		return fail(res, "", err.Error())
	}

	switch strings.ToLower(a.Op) {
	case "", entity.APITestOpExists:
		return done(res, JSONString(val), found, "")
	case entity.APITestOpNotExists:
		return done(res, JSONString(val), !found, "")
	}

	if !found {
		return fail(res, "", "JSONPath 未匹配到字段")
	}

	actual := JSONString(val)
	expected := normalizeJSONExpected(a.Expected)

	if isNumericOp(a.Op) {
		ok, err := numericCompare(a.Op, actual, expected)
		if err != nil {
			return fail(res, actual, err.Error())
		}
		return done(res, actual, ok, "")
	}

	ok, err := stringCompare(a.Op, actual, expected)
	if err != nil {
		if a.Op == entity.APITestOpEq || a.Op == entity.APITestOpNe {
			// 字符串与数字混比时退化为原文比较，避免断言“1” vs 1 误报
			ok = actual == expected
			if a.Op == entity.APITestOpNe {
				ok = actual != expected
			}
			return done(res, actual, ok, "")
		}
		return fail(res, actual, err.Error())
	}
	return done(res, actual, ok, "")
}

// evalHeaderAssertion 比较响应头。
func evalHeaderAssertion(res *entity.APITestAssertResult, a *entity.APITestAssertion, ctx *AssertContext) *entity.APITestAssertResult {
	if a.Target == "" {
		return fail(res, "", "响应头名称为空")
	}

	values, exists := ctx.Header[http.CanonicalHeaderKey(a.Target)]
	actual := strings.Join(values, ", ")

	switch strings.ToLower(a.Op) {
	case "", entity.APITestOpExists:
		return done(res, actual, exists, "")
	case entity.APITestOpNotExists:
		return done(res, actual, !exists, "")
	}
	if !exists {
		return fail(res, actual, "响应头不存在")
	}

	switch strings.ToLower(a.Op) {
	case entity.APITestOpEq:
		return done(res, actual, len(values) > 0 && values[0] == a.Expected, "")
	case entity.APITestOpNe:
		return done(res, actual, len(values) == 0 || values[0] != a.Expected, "")
	case entity.APITestOpContains:
		return done(res, actual, strings.Contains(actual, a.Expected), "")
	case entity.APITestOpNotContains:
		return done(res, actual, !strings.Contains(actual, a.Expected), "")
	case entity.APITestOpRegex:
		re, err := regexp.Compile(a.Expected)
		if err != nil {
			return fail(res, actual, "正则表达式非法: "+err.Error())
		}
		return done(res, actual, re.MatchString(actual), "")
	}

	return fail(res, actual, "未知的比较操作符: "+a.Op)
}

// matchStatus 比较状态码，支持精确值、逗号分隔的多个值以及 2xx 这类范围写法。
func matchStatus(op string, code int, expected string) (bool, error) {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return false, fmt.Errorf("期望状态码为空")
	}

	switch strings.ToLower(op) {
	case "", entity.APITestOpEq, entity.APITestOpNe:
		matched := false
		for _, one := range strings.Split(expected, ",") {
			one = strings.TrimSpace(strings.ToLower(one))
			if one == "" {
				continue
			}
			if strings.HasSuffix(one, "xx") && len(one) == 3 {
				d, err := strconv.Atoi(one[:1])
				if err != nil {
					continue
				}
				if code >= d*100 && code <= d*100+99 {
					matched = true
				}
				continue
			}
			n, err := strconv.Atoi(one)
			if err != nil {
				return false, fmt.Errorf("期望状态码非法: %s", one)
			}
			if code == n {
				matched = true
			}
		}
		if strings.ToLower(op) == entity.APITestOpNe {
			return !matched, nil
		}
		return matched, nil
	default:
		ok, err := numericCompare(op, strconv.Itoa(code), expected)
		return ok, err
	}
}

// numericCompare 按数字比较，actual/expected 必须能解析为数字。
func numericCompare(op, actual, expected string) (bool, error) {
	a, err := strconv.ParseFloat(strings.TrimSpace(actual), 64)
	if err != nil {
		return false, fmt.Errorf("实际值不是数字: %s", actual)
	}
	e, err := strconv.ParseFloat(strings.TrimSpace(expected), 64)
	if err != nil {
		return false, fmt.Errorf("期望值不是数字: %s", expected)
	}

	switch strings.ToLower(op) {
	case "", entity.APITestOpEq:
		return a == e, nil
	case entity.APITestOpNe:
		return a != e, nil
	case entity.APITestOpGt:
		return a > e, nil
	case entity.APITestOpGte:
		return a >= e, nil
	case entity.APITestOpLt:
		return a < e, nil
	case entity.APITestOpLte:
		return a <= e, nil
	}
	return false, fmt.Errorf("未知的比较操作符: %s", op)
}

// isNumericOp 判断操作符是否应该走数字比较。
func isNumericOp(op string) bool {
	switch strings.ToLower(op) {
	case entity.APITestOpGt, entity.APITestOpGte, entity.APITestOpLt, entity.APITestOpLte:
		return true
	}
	return false
}

// stringCompare 比较文本，供 JSON 断言的字符串场景使用。
func stringCompare(op, actual, expected string) (bool, error) {
	switch strings.ToLower(op) {
	case "", entity.APITestOpEq:
		return actual == expected, nil
	case entity.APITestOpNe:
		return actual != expected, nil
	case entity.APITestOpContains:
		return strings.Contains(actual, expected), nil
	case entity.APITestOpNotContains:
		return !strings.Contains(actual, expected), nil
	case entity.APITestOpRegex:
		re, err := regexp.Compile(expected)
		if err != nil {
			return false, fmt.Errorf("正则表达式非法: %w", err)
		}
		return re.MatchString(actual), nil
	}
	return false, fmt.Errorf("未知的比较操作符: %s", op)
}

// normalizeJSONExpected 去掉用户从响应里复制出来的 JSON 引号，便于字符串比较。
func normalizeJSONExpected(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if unquoted, err := strconv.Unquote(s); err == nil {
			return unquoted
		}
	}
	return s
}

// Extract 从响应中提取一个变量；失败返回错误，由调用方决定是否中断执行。
func Extract(ex *entity.APITestExtractor, ctx *AssertContext) (string, error) {
	if ex == nil {
		return "", fmt.Errorf("提取器为空")
	}

	switch ex.Type {
	case entity.APITestExtractJSON:
		val, found, err := JSONPathGet(ctx.Body, ex.Expression)
		if err != nil {
			return "", err
		}
		if !found {
			return "", fmt.Errorf("JSONPath 未匹配: %s", ex.Expression)
		}
		return JSONString(val), nil

	case entity.APITestExtractHeader:
		values, exists := ctx.Header[http.CanonicalHeaderKey(ex.Expression)]
		if !exists || len(values) == 0 {
			return "", fmt.Errorf("响应头不存在: %s", ex.Expression)
		}
		return values[0], nil

	case entity.APITestExtractRegex:
		if ex.Expression == "" {
			return "", fmt.Errorf("正则表达式为空")
		}
		re, err := regexp.Compile(ex.Expression)
		if err != nil {
			return "", fmt.Errorf("正则表达式非法: %w", err)
		}
		matched := re.FindStringSubmatch(string(ctx.Body))
		if matched == nil {
			return "", fmt.Errorf("正则未匹配: %s", ex.Expression)
		}
		if len(matched) > 1 {
			return matched[1], nil
		}
		return matched[0], nil

	case entity.APITestExtractCookie:
		for _, c := range ctx.Cookies {
			if c.Name == ex.Expression {
				return c.Value, nil
			}
		}
		return "", fmt.Errorf("Cookie 不存在: %s", ex.Expression)
	}

	return "", fmt.Errorf("未知的提取类型: %s", ex.Type)
}

// done 填充断言结果。
func done(res *entity.APITestAssertResult, actual string, pass bool, msg string) *entity.APITestAssertResult {
	res.Actual = truncateText(actual, 240)
	res.Pass = pass
	res.Msg = msg
	if !pass && msg == "" {
		res.Msg = "断言未通过"
	}
	return res
}

// fail 填充一条失败断言。
func fail(res *entity.APITestAssertResult, actual, msg string) *entity.APITestAssertResult {
	res.Actual = truncateText(actual, 240)
	res.Pass = false
	res.Msg = msg
	return res
}

// truncateText 截断过长文本，避免报告里单行内容过大。
func truncateText(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
