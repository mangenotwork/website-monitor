package handler

import (
	"strings"
	"testing"

	"website-monitor/master/constname"
)

// 版本号只维护在 constname.MasterVersion，避免页面展示与实际版本不一致。
func TestAppVersion(t *testing.T) {
	got := appVersion()
	if got != constname.MasterVersion {
		t.Fatalf("appVersion()=%q 应等于 constname.MasterVersion=%q", got, constname.MasterVersion)
	}
	if !strings.HasPrefix(got, "v") {
		t.Fatalf("版本号格式异常: %q", got)
	}
}
