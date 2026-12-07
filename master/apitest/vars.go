package apitest

import (
	"fmt"
	"regexp"
	"strings"

	"website-monitor/master/entity"
)

// 变量占位符：{{name}}，允许下划线、点、短横线，方便表达 token.user_id 这类命名。
var varPattern = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_.\-]*)\s*\}\}`)

// Expand 替换字符串中的 {{name}}。
// 有变量缺失时直接报错而不是保留原样：用例地址里残留 {{token}} 只会得到
// 一个必然失败的请求，报出缺失变量名更容易定位问题。
func Expand(input string, vars map[string]string) (string, error) {
	if input == "" {
		return "", nil
	}

	missing := make([]string, 0)
	out := varPattern.ReplaceAllStringFunc(input, func(raw string) string {
		name := strings.TrimSpace(varPattern.FindStringSubmatch(raw)[1])
		if v, ok := vars[name]; ok {
			return v
		}
		missing = append(missing, name)
		return raw
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("缺少变量: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

// ExpandMap 批量替换 map 的 value，key 保持不变。
func ExpandMap(input map[string]string, vars map[string]string) (map[string]string, error) {
	if len(input) == 0 {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(input))
	for k, v := range input {
		expanded, err := Expand(v, vars)
		if err != nil {
			return nil, err
		}
		out[k] = expanded
	}
	return out, nil
}

// VarsFromCollection 把集合变量转成 map；禁用的变量不参与执行。
func VarsFromCollection(list []*entity.APITestVariable) map[string]string {
	out := make(map[string]string, len(list))
	for _, v := range list {
		if v == nil || !v.Enable || v.Key == "" {
			continue
		}
		out[v.Key] = v.Value
	}
	return out
}
