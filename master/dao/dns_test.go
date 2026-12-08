package dao

import (
	"testing"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

func TestSortDNSResultsLocalFirst(t *testing.T) {
	list := []*entity.DNSInfo{
		{DnsServerIP: "8.8.8.8", Status: dnsx.StatusOK, Ms: 200},
		{DnsServerIP: "203.0.113.9", Status: dnsx.StatusTimeout, Ms: 1500},
		{DnsServerIP: "Local", Status: dnsx.StatusOK, Ms: 30},
		{DnsServerIP: "223.5.5.5", Status: dnsx.StatusOK, Ms: 10},
		{DnsServerIP: "1.1.1.1", Status: dnsx.StatusError, Ms: 50},
	}
	sortDNSResults(list)

	if list[0].DnsServerIP != "Local" {
		t.Fatalf("本机结果应置顶: %s", list[0].DnsServerIP)
	}
	if list[1].DnsServerIP != "223.5.5.5" || list[2].DnsServerIP != "8.8.8.8" {
		t.Fatalf("成功的服务器应按耗时排序: %v %v", list[1].DnsServerIP, list[2].DnsServerIP)
	}
	// 超时排在 error 之前：超时多半是网络抖动/被过滤，可以重试；error 是明确失败
	if list[3].Status != dnsx.StatusTimeout || list[4].Status != dnsx.StatusError {
		t.Fatalf("超时/失败排序异常: %+v", list)
	}
}

func TestSortDNSResultsWithoutLocal(t *testing.T) {
	list := []*entity.DNSInfo{
		{DnsServerIP: "b", Status: dnsx.StatusTimeout, Ms: 1},
		{DnsServerIP: "a", Status: dnsx.StatusOK, Ms: 9},
	}
	sortDNSResults(list)
	if list[0].DnsServerIP != "a" || list[1].DnsServerIP != "b" {
		t.Fatalf("排序异常: %+v", list)
	}
}

func TestDedupeSorted(t *testing.T) {
	got := dedupeSorted([]string{"1.2.3.4", " 1.2.3.4 ", "", "5.6.7.8", "1.2.3.4"})
	if len(got) != 2 || got[0] != "1.2.3.4" || got[1] != "5.6.7.8" {
		t.Fatalf("去重异常: %v", got)
	}
}

func TestIsCDNCName(t *testing.T) {
	cases := []struct {
		host, cname string
		cdn         bool
	}{
		{"www.example.com", "www.example.com", false},
		{"www.example.com", "www.a.shifen.com", true},
		{"example.com", "example.com.", false},
		{"www.example.com", "", false},
	}
	for _, c := range cases {
		if got := isCDNCName(c.host, c.cname); got != c.cdn {
			t.Fatalf("isCDNCName(%q,%q)=%v want %v", c.host, c.cname, got, c.cdn)
		}
	}
}

func TestNsLookUpLocalEmpty(t *testing.T) {
	info := NsLookUpLocal("")
	if info.Status != dnsx.StatusError || info.Message == "" {
		t.Fatalf("空域名应返回错误: %+v", info)
	}
	if info.IPs != nil && len(info.IPs) != 0 {
		t.Fatalf("空域名不应有 IP: %+v", info.IPs)
	}
}

func TestToDNSInfoMapsPartialResult(t *testing.T) {
	info := &entity.DNSInfo{DnsServerIP: "223.5.5.5", DnsServerName: "阿里"}
	res := &dnsx.Result{
		Server: "223.5.5.5", Status: dnsx.StatusOK, Ms: 42,
		A: []string{"1.2.3.4"}, AAAA: []string{"240e::1"}, CNAME: []string{"a.example.com"},
	}
	toDNSInfo(res, "www.example.com", info, 0)
	if info.Status != dnsx.StatusOK || info.Ms != 42 {
		t.Fatalf("映射异常: %+v", info)
	}
	if len(info.IPs) != 1 || len(info.AAAA) != 1 || info.LookupCNAME != "a.example.com" {
		t.Fatalf("字段映射异常: %+v", info)
	}
	if !info.IsCDN {
		t.Fatalf("别名不同源应标记 CDN: %+v", info)
	}

	// 超时结果必须带原因
	info2 := &entity.DNSInfo{}
	toDNSInfo(&dnsx.Result{Status: dnsx.StatusTimeout, Ms: 1500, Message: "i/o timeout"}, "www.example.com", info2, 0)
	if info2.Status != dnsx.StatusTimeout || info2.Message == "" || info2.Ms != 1500 {
		t.Fatalf("超时映射异常: %+v", info2)
	}
}
