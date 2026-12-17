package subdomain

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"website-monitor/master/dnsx"
	"website-monitor/master/entity"
)

func TestAttributeHost(t *testing.T) {
	rootIPs := []string{"1.2.3.4"}

	high := &entity.SubdomainHost{
		Host: "www.example.com", Root: "example.com", State: entity.SubdomainStateAlive,
		Sources: []string{"crawl"}, IPs: []string{"1.2.3.4"},
		Cert: &entity.SubdomainCertInfo{DNSNames: []string{"example.com", "www.example.com"}},
	}
	attributeHost(high, rootIPs)
	if high.Attribution != "high" || len(high.AttributionReasons) == 0 {
		t.Fatalf("高相关评分异常: %+v", high)
	}

	low := &entity.SubdomainHost{
		Host: "maybe.example.com", Root: "example.com", State: entity.SubdomainStateDNSOnly,
		Sources: []string{"dict"}, Wildcard: true,
	}
	attributeHost(low, rootIPs)
	if low.Attribution != "low" {
		t.Fatalf("低相关评分异常: %+v", low)
	}

	// 证书通配符覆盖根域也算证据。
	cert := &entity.SubdomainCertInfo{DNSNames: []string{"*.example.com"}}
	if !certCoversRoot(cert.DNSNames, "example.com") {
		t.Fatal("通配符证书应覆盖根域")
	}
}

func TestMatchTakeoverVendor(t *testing.T) {
	cases := []struct {
		cnames []string
		name   string
	}{
		{[]string{"foo.s3.amazonaws.com"}, "AWS S3"},
		{[]string{"foo.github.io"}, "GitHub Pages"},
		{[]string{"foo.herokuapp.com"}, "Heroku"},
		{[]string{"foo.example.com"}, ""},
	}
	for _, c := range cases {
		v, target := matchTakeoverVendor(c.cnames)
		if c.name == "" {
			if v != nil || target != "" {
				t.Fatalf("%v 不应匹配接管厂商: %+v %q", c.cnames, v, target)
			}
			continue
		}
		if v == nil || v.name != c.name || target == "" {
			t.Fatalf("%v -> %+v %q want %s", c.cnames, v, target, c.name)
		}
	}
}

func TestFilterIgnored(t *testing.T) {
	r := &Runner{root: "example.com", ignore: func(root, host string) bool {
		return host == "ignored.example.com"
	}}
	hosts := []*entity.SubdomainHost{
		{Host: "ignored.example.com"},
		{Host: "keep.example.com"},
	}
	out, n := r.filterIgnored(hosts)
	if n != 1 || len(out) != 1 || out[0].Host != "keep.example.com" {
		t.Fatalf("忽略过滤异常: n=%d out=%+v", n, out)
	}
}

func TestRootIPs(t *testing.T) {
	cfg := &Config{Root: "example.com", Sources: []string{"dict"}, Dict: "small",
		Concurrency: 5, MaxCandidates: 10, MaxHTTPHosts: 2,
		QueryTimeout: 100 * time.Millisecond, HTTPTimeout: 200 * time.Millisecond,
		Budget: 3 * time.Second}
	r := newTestRunner(t, cfg, &fakeDNS{records: map[string]map[uint16][]dnsx.Answer{
		"example.com": {dnsx.TypeA: {{Name: "example.com", Type: dnsx.TypeA, Value: "1.2.3.4"}}},
	}})
	ips := r.rootIPs(context.Background())
	if len(ips) != 1 || ips[0] != "1.2.3.4" {
		t.Fatalf("根域 IP=%v", ips)
	}
}

type takeoverTransport struct{ body string }

func (t takeoverTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: 404,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
		Body:       io.NopCloser(strings.NewReader(t.body)),
		Request:    &http.Request{},
	}, nil
}

func TestDetectTakeover(t *testing.T) {
	hosts := []*entity.SubdomainHost{
		{Host: "assets.example.com", DNS: entity.SubdomainDNSRecord{CNAME: []string{"foo.s3.amazonaws.com"}}},
		{Host: "ok.example.com", DNS: entity.SubdomainDNSRecord{CNAME: []string{"foo.herokuapp.com"}},
			HTTP: &entity.SubdomainHTTPInfo{Code: 200}},
	}
	r := &Runner{cfg: &Config{HTTPTimeout: time.Second}, root: "example.com"}
	r.httpClient = &http.Client{Transport: takeoverTransport{body: "NoSuchBucket"}}
	if n := r.detectTakeover(context.Background(), hosts); n != 1 {
		t.Fatalf("接管命中数=%d want 1", n)
	}
	if hosts[0].Takeover == nil || hosts[0].Takeover.Provider != "AWS S3" {
		t.Fatalf("接管标记异常: %+v", hosts[0].Takeover)
	}
	if hosts[1].Takeover != nil {
		t.Fatal("200 的正常 SaaS 不应标记接管")
	}
}
