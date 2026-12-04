package business

import "testing"

// 与探针侧保持同一口径：400/404 和 5xx 视为异常，其余（含 401/403/429）不拦。
func TestAlertRuleCode(t *testing.T) {
	cases := map[int]bool{
		0:   false,
		200: false,
		301: false,
		400: true,
		401: false,
		403: false,
		404: true,
		429: false,
		499: false,
		500: true,
		503: true,
	}
	for code, want := range cases {
		if got := AlertRuleCode(code); got != want {
			t.Errorf("AlertRuleCode(%d)=%v want %v", code, got, want)
		}
	}
}

// InspectCode 用于“能不能添加站点”：>=400 一律拒绝（在 dao 包，见 dao/util_test.go）
