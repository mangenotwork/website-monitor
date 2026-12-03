package dao

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mangenotwork/common/conf"
)

func metricsLine(logType, timeStr, code, ms, alertType, msg, metrics string) string {
	fields := []string{
		logType, timeStr, "testmetric", "https://x", "Health", "https://x",
		code, ms, "https://www.baidu.com", "200", "50", "223.5.5.5", "5",
		msg, alertType, "", "", "", metrics,
	}
	return strings.Join(fields, "|") + "|"
}

func TestAggregateMetrics(t *testing.T) {
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir("dao") }()

	conf.InitConf("./conf/")
	if err := os.MkdirAll("./log", 0755); err != nil {
		t.Fatal(err)
	}

	day := filepath.Join("log", "testmetric_20261201.log")
	defer os.Remove(day)

	m1 := `{"dnsMs":10,"connectMs":20,"tlsMs":30,"ttfbMs":100,"totalMs":110,"size":1234,"redirects":1,"certDays":20,"tlsVersion":"TLS1.3"}`
	m2 := `{"dnsMs":30,"connectMs":40,"tlsMs":50,"ttfbMs":300,"totalMs":320,"size":2048,"redirects":2,"certDays":19,"tlsVersion":"TLS1.3"}`
	lines := []string{
		metricsLine("Info", "2026-12-01 00:05:00", "200", "100", "", "passed", m1),
		metricsLine("Alert", "2026-12-01 00:10:00", "0", "0", "timeout", "请求超时", m2),
	}
	if err := os.WriteFile(day, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	res, err := NewMonitorLogDao().AggregateRange("testmetric", "2026-12-01", "2026-12-01", "Health", "raw")
	if err != nil {
		t.Fatal(err)
	}
	m := res.Metrics
	if m == nil {
		t.Fatal("metrics 为空")
	}
	if m.Total != 2 || m.Up != 1 || m.Alert != 1 || m.Samples != 2 || m.Availability != 50 {
		t.Fatalf("基础指标异常: %+v", m)
	}
	if m.AvgDNS != 20 || m.AvgConnect != 30 || m.AvgTLS != 40 || m.AvgTTFB != 200 ||
		m.AvgTotal != 215 || m.AvgSize != 1641 || m.AvgRedirects != 1 {
		t.Fatalf("平均指标异常: %+v", fmt.Sprintf("%+v", m))
	}
	if m.CertDays != 19 || m.TLSVersion != "TLS1.3" {
		t.Fatalf("证书指标异常: %+v", m)
	}
}
