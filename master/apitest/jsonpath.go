package apitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// JSONPathGet 按一个精简的 JSONPath 取值。
// 支持 $、.key、['key']、[n]（n 可为负数表示倒数），不引入第三方依赖：
// 接口测试的断言大多只需要取一个具体字段，复杂的过滤/通配交给正则断言。
// 返回值 found 与 error 分开：字段不存在是正常的断言失败，JSON 非法才是解析错误。
func JSONPathGet(data []byte, path string) (value any, found bool, err error) {
	path = strings.TrimSpace(path)
	if path == "" || path == "$" {
		var root any
		if err := decodeJSON(data, &root); err != nil {
			return nil, false, err
		}
		return root, true, nil
	}

	var root any
	if err := decodeJSON(data, &root); err != nil {
		return nil, false, err
	}

	cur := root
	rest := strings.TrimSpace(path)
	if strings.HasPrefix(rest, "$") {
		rest = rest[1:]
	}

	for len(rest) > 0 {
		rest = strings.TrimSpace(rest)
		if rest == "" {
			break
		}

		switch rest[0] {
		case '.':
			rest = rest[1:]
			key, left := readDotKey(rest)
			if key == "" {
				return nil, false, fmt.Errorf("JSONPath 语法错误: %s", path)
			}
			next, ok := mapValue(cur, key)
			if !ok {
				return nil, false, nil
			}
			cur, rest = next, left

		case '[':
			token, quoted, left, err := readBracket(rest)
			if err != nil {
				return nil, false, fmt.Errorf("%w: %s", err, path)
			}
			rest = left
			if quoted {
				next, ok := mapValue(cur, token)
				if !ok {
					return nil, false, nil
				}
				cur = next
				break
			}
			if idx, isIdx, _ := parseIndex(token); isIdx {
				if next, ok := sliceValue(cur, idx); ok {
					cur = next
					break
				}
				// 对象里恰好有 "0" 这类数字键时，[0] 也按 key 取，避免必须写 ['0']
				if next, ok := mapValue(cur, token); ok {
					cur = next
					break
				}
				return nil, false, nil
			}
			next, ok := mapValue(cur, token)
			if !ok {
				return nil, false, nil
			}
			cur = next

		default:
			// 兼容不写前导 . 的写法：data.token
			key, left := readDotKey(rest)
			if key == "" {
				return nil, false, fmt.Errorf("JSONPath 语法错误: %s", path)
			}
			next, ok := mapValue(cur, key)
			if !ok {
				return nil, false, nil
			}
			cur, rest = next, left
		}
	}

	return cur, true, nil
}

// decodeJSON 用 UseNumber 保留数字原始文本，避免大整数被 float64 截断。
// 同时要求整个响应体只能有一个 JSON 值，避免 {"a":1}garbage 被当成合法 JSON。
func decodeJSON(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("响应体不是合法 JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("响应体包含多余内容")
	}
	return nil
}

// readDotKey 读取 .key 形式的键名，遇到 . 或 [ 停止，并原样保留剩余路径
// （剩余部分由调用方继续解析，不能在这里丢掉中间的 . 或 [）。
func readDotKey(s string) (key, rest string) {
	i := 0
	for i < len(s) && s[i] != '.' && s[i] != '[' {
		i++
	}
	return strings.TrimSpace(s[:i]), s[i:]
}

// readBracket 读取 [ ... ] 里的 token，支持 'key' / "key" / 0 / -1。
// quoted 表示 token 明确用引号包着，此时一定按对象键名处理（避免 ['0'] 被当成下标）。
func readBracket(s string) (token string, quoted bool, rest string, err error) {
	if len(s) < 2 || s[0] != '[' {
		return "", false, s, fmt.Errorf("JSONPath 缺少 [")
	}

	i := 1
	quote := byte(0)
	if i < len(s) && (s[i] == '\'' || s[i] == '"') {
		quote = s[i]
		i++
	}

	if quote != 0 {
		out := make([]rune, 0)
		for i < len(s) {
			ch := s[i]
			if ch == '\\' && i+1 < len(s) {
				out = append(out, rune(s[i+1]))
				i += 2
				continue
			}
			if ch == quote {
				i++
				break
			}
			out = append(out, rune(ch))
			i++
		}
		// 跳过空白后要求紧跟 ]
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i >= len(s) || s[i] != ']' {
			return "", false, s, fmt.Errorf("JSONPath 缺少 ]")
		}
		return string(out), true, s[i+1:], nil
	}

	for i < len(s) && s[i] != ']' {
		i++
	}
	if i >= len(s) {
		return "", false, s, fmt.Errorf("JSONPath 缺少 ]")
	}
	return strings.TrimSpace(s[1:i]), false, s[i+1:], nil
}

// parseIndex 判断 bracket 内是数组下标还是对象键名。
func parseIndex(token string) (idx int, isIndex bool, err error) {
	if token == "" {
		return 0, false, fmt.Errorf("JSONPath 下标为空")
	}
	// 只有纯数字（含负号）才按下标解析；01 这类仍按下标处理
	n, convErr := strconv.Atoi(token)
	if convErr != nil {
		return 0, false, nil
	}
	return n, true, nil
}

// mapValue 在 map[string]any 中取值。
func mapValue(cur any, key string) (any, bool) {
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, false
	}
	v, exists := m[key]
	return v, exists
}

// sliceValue 在 []any 中按下标取值，负下标从末尾计算。
func sliceValue(cur any, idx int) (any, bool) {
	list, ok := cur.([]any)
	if !ok {
		return nil, false
	}
	if idx < 0 {
		idx = len(list) + idx
	}
	if idx < 0 || idx >= len(list) {
		return nil, false
	}
	return list[idx], true
}

// JSONString 把 JSON 值转成可比较、可展示的文本。
func JSONString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprintf("%v", t)
		}
		return string(b)
	}
}
