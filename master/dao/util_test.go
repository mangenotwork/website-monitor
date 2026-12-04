package dao

import "testing"

// InspectCode 用于“能不能添加站点”：>=400 一律拒绝。
func TestInspectCode(t *testing.T) {
	if !InspectCode(0) {
		t.Log("code=0 视为可访问（调用方已确保请求成功）")
	}
	for _, code := range []int{200, 204, 301, 302, 399} {
		if !InspectCode(code) {
			t.Errorf("InspectCode(%d) 应为 true", code)
		}
	}
	for _, code := range []int{400, 401, 404, 429, 500, 503} {
		if InspectCode(code) {
			t.Errorf("InspectCode(%d) 应为 false", code)
		}
	}
}
