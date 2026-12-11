package handler

import (
	"net/http"
	"strings"
	"testing"
)

// /data 结果接口必须限制请求体，避免超大 JSON 消耗 master 内存。
func TestScanResultRejectsOversizedBody(t *testing.T) {
	big := strings.Repeat("x", 7<<20)

	cases := []struct {
		name string
		path string
	}{
		{"portscan", "/data/portscan/result"},
		{"macscan", "/data/macscan/result"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, w := newPortScanCtx(t, http.MethodPost, c.path, `{"padding":"`+big+`"}`, nil)
			if c.name == "portscan" {
				PortScanTaskResult(ctx)
			} else {
				MacScanTaskResult(ctx)
			}
			if strings.Contains(w.Body.String(), `"code": 0`) {
				t.Fatalf("%s 超大请求体未被拒绝: %s", c.name, w.Body.String())
			}
		})
	}
}
