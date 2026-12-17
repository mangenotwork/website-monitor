package subdomain

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

type fakeDNS struct {
	records    map[string]map[uint16][]dnsx.Answer
	wildcardIP string
	delay      time.Duration
}

func (f *fakeDNS) Query(_ context.Context, name string, qtype uint16) ([]dnsx.Answer, error) {
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.wildcardIP != "" && (len(name) >= 2 && name[:2] == "wm") {
		if qtype == dnsx.TypeA {
			return []dnsx.Answer{{Name: name, Type: dnsx.TypeA, Value: f.wildcardIP}}, nil
		}
		return nil, nil
	}
	if byType, ok := f.records[name]; ok {
		if ans, ok := byType[qtype]; ok {
			return ans, nil
		}
	}
	return nil, nil
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("no network in test")
}

func newTestRunner(t *testing.T, cfg *Config, dns DNSResolver) *Runner {
	t.Helper()
	r, err := NewRunner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.dns = dns
	r.httpClient.Transport = failingTransport{}
	return r
}

func TestRunDictOnly(t *testing.T) {
	cfg := &Config{
		Root:          "example.com",
		Sources:       []string{"dict"},
		Dict:          "small",
		Concurrency:   20,
		MaxCandidates: 1000,
		MaxHTTPHosts:  20,
		QueryTimeout:  100 * time.Millisecond,
		HTTPTimeout:   200 * time.Millisecond,
		Budget:        5 * time.Second,
	}
	dns := &fakeDNS{records: map[string]map[uint16][]dnsx.Answer{
		"api.example.com": {dnsx.TypeA: {{Name: "api.example.com", Type: dnsx.TypeA, Value: "1.2.3.4"}}},
		"mail.example.com": {
			dnsx.TypeA:     {{Name: "mail.example.com", Type: dnsx.TypeA, Value: "5.6.7.8"}},
			dnsx.TypeCNAME: {{Name: "mail.example.com", Type: dnsx.TypeCNAME, Value: "mail.cdn.example.net"}},
		},
		"cdn.example.com": {dnsx.TypeCNAME: {{Name: "cdn.example.com", Type: dnsx.TypeCNAME, Value: "edge.example.net"}}},
	}}
	r := newTestRunner(t, cfg, dns)

	res, err := r.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolved != 3 || len(res.Hosts) != 3 {
		t.Fatalf("resolved=%d hosts=%d want 3/3: %+v", res.Resolved, len(res.Hosts), res.Hosts)
	}
	seen := map[string]bool{}
	for _, h := range res.Hosts {
		seen[h.Host] = true
		if h.State != entity.SubdomainStateDNSOnly {
			t.Fatalf("%s state=%s want dns-only", h.Host, h.State)
		}
		if len(h.Sources) != 1 || h.Sources[0] != "dict" {
			t.Fatalf("%s sources=%v", h.Host, h.Sources)
		}
	}
	if !seen["api.example.com"] || !seen["mail.example.com"] || !seen["cdn.example.com"] {
		t.Fatalf("缺少解析结果: %+v", seen)
	}
}

func TestRunWildcardMarksHosts(t *testing.T) {
	cfg := &Config{
		Root:          "example.com",
		Sources:       []string{"dict"},
		Dict:          "small",
		Concurrency:   20,
		MaxCandidates: 1000,
		MaxHTTPHosts:  20,
		QueryTimeout:  100 * time.Millisecond,
		HTTPTimeout:   200 * time.Millisecond,
		Budget:        5 * time.Second,
	}
	dns := &fakeDNS{
		wildcardIP: "9.9.9.9",
		records: map[string]map[uint16][]dnsx.Answer{
			"api.example.com": {dnsx.TypeA: {{Name: "api.example.com", Type: dnsx.TypeA, Value: "9.9.9.9"}}},
		},
	}
	r := newTestRunner(t, cfg, dns)

	res, err := r.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.WildcardIPs) == 0 {
		t.Fatal("应检测到泛解析 IP")
	}
	if res.Wildcard == 0 {
		t.Fatalf("api 与通配符同 IP，应标记泛解析: %+v", res.Hosts)
	}
	for _, h := range res.Hosts {
		if h.Host == "api.example.com" && !h.Wildcard {
			t.Fatalf("api.example.com 应标记 wildcard")
		}
	}
}

func TestRunRecordsSource(t *testing.T) {
	cfg := &Config{
		Root:          "example.com",
		Sources:       []string{"records"},
		Concurrency:   10,
		MaxCandidates: 1000,
		MaxHTTPHosts:  10,
		QueryTimeout:  100 * time.Millisecond,
		HTTPTimeout:   200 * time.Millisecond,
		Budget:        3 * time.Second,
	}
	dns := &fakeDNS{records: map[string]map[uint16][]dnsx.Answer{
		"example.com": {
			dnsx.TypeMX:  {{Name: "example.com", Type: dnsx.TypeMX, Value: "10 mail.example.com", Target: "mail.example.com"}},
			dnsx.TypeTXT: {{Name: "example.com", Type: dnsx.TypeTXT, Value: "v=spf1 a:spf.example.com include:_spf.google.com -all"}},
		},
		"_mta-sts.example.com": {dnsx.TypeTXT: {{Name: "_mta-sts.example.com", Type: dnsx.TypeTXT, Value: "v=STSv1; id=1"}}},
		"_autodiscover._tcp.example.com": {dnsx.TypeSRV: {{
			Name: "_autodiscover._tcp.example.com", Type: dnsx.TypeSRV,
			Value: "1 1 443 autodiscover.example.com", Target: "autodiscover.example.com",
		}}},
	}}
	r := newTestRunner(t, cfg, dns)

	hosts, err := r.runRecords(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, h := range hosts {
		seen[h] = true
	}
	for _, want := range []string{"mail.example.com", "spf.example.com", "autodiscover.example.com", "mta-sts.example.com"} {
		if !seen[want] {
			t.Fatalf("缺少 %s: %v", want, hosts)
		}
	}
	if seen["-all"] || seen["_spf.google.com"] {
		t.Fatalf("不应收第三方/无效主机: %v", hosts)
	}
}

func TestParseSPFHosts(t *testing.T) {
	got := ParseSPFHosts("v=spf1 a:mail.example.com mx:mx.example.com include:_spf.google.com exists:%{i}.example.com -all")
	want := []string{"mail.example.com", "mx.example.com", "_spf.google.com"}
	if len(got) != len(want) {
		t.Fatalf("ParseSPFHosts=%v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ParseSPFHosts=%v want %v", got, want)
		}
	}
}

func TestWildcardMatch(t *testing.T) {
	rec := entity.SubdomainDNSRecord{A: []string{"1.1.1.1"}}
	if !wildcardMatch(rec, []string{"1.1.1.1"}) {
		t.Fatal("同 IP 应命中泛解析")
	}
	if wildcardMatch(rec, []string{"1.1.1.2"}) {
		t.Fatal("不同 IP 不应命中")
	}
	if wildcardMatch(rec, nil) {
		t.Fatal("没有泛解析时不应命中")
	}
}

func TestRunSiteDataSource(t *testing.T) {
	cfg := &Config{
		Root: "example.com", Sources: []string{"site-data"}, Dict: "small",
		Concurrency: 5, MaxCandidates: 100, MaxHTTPHosts: 5,
		QueryTimeout: 100 * time.Millisecond, HTTPTimeout: 200 * time.Millisecond,
		Budget: 3 * time.Second,
	}
	r := newTestRunner(t, cfg, &fakeDNS{})
	r.siteData = func(root string) ([]string, error) {
		if root != "example.com" {
			return nil, nil
		}
		return []string{
			"https://api.example.com/v1",
			"https://www.example.com/",
			"https://other.com/",
		}, nil
	}
	hosts, err := r.runSiteData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0] != "api.example.com" || hosts[1] != "www.example.com" {
		t.Fatalf("site-data hosts=%v", hosts)
	}
}

func TestCollectCertSAN(t *testing.T) {
	hosts := []*entity.SubdomainHost{
		{Host: "www.example.com", Cert: &entity.SubdomainCertInfo{DNSNames: []string{"www.example.com", "cdn.example.com"}}},
		{Host: "api.example.com", Cert: &entity.SubdomainCertInfo{DNSNames: []string{"api.example.com", "*.example.com"}}},
		{Host: "mail.example.com", Cert: nil},
	}
	got := (&Runner{root: "example.com"}).collectCertSAN(hosts)
	if len(got) != 1 || got[0] != "cdn.example.com" {
		t.Fatalf("collectCertSAN=%v want [cdn.example.com]", got)
	}
}

func TestExpandRecursive(t *testing.T) {
	cands := map[string]*candidate{
		"dev.api.example.com": {host: "dev.api.example.com", sources: map[string]bool{"crawl": true}},
		"api.example.com":     {host: "api.example.com", sources: map[string]bool{"dict": true}},
	}
	r := &Runner{root: "example.com", cfg: &Config{ExtraLabels: []string{"v2"}, MaxCandidates: 100}}
	added := r.expandRecursive(cands, 10)
	if added == 0 {
		t.Fatal("多级子域应产生递归候选")
	}
	if _, ok := cands["v2.dev.api.example.com"]; !ok {
		t.Fatalf("缺少递归候选: %v", keysOf(cands))
	}
	if _, ok := cands["v2.api.example.com"]; ok {
		t.Fatal("单级子域不应递归")
	}
}

func keysOf(m map[string]*candidate) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
