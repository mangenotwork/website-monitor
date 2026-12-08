package iploc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPresetAndValidate(t *testing.T) {
	for _, p := range []string{ProviderAliyun, ProviderTencent, ProviderBaidu, ProviderCustom} {
		cfg := Preset(p)
		cfg.Key = "test-key"
		valid, err := Validate(cfg)
		if err != nil {
			t.Fatalf("%s 预设校验失败: %v", p, err)
		}
		if !strings.Contains(valid.URLTemplate, "{ip}") {
			t.Fatalf("%s 模板缺少 {ip}: %s", p, valid.URLTemplate)
		}
	}

	if _, err := Validate(&Config{Provider: ProviderCustom}); err == nil {
		t.Fatal("自定义来源缺少模板应报错")
	}
	if _, err := Validate(&Config{Provider: ProviderCustom, URLTemplate: "http://x?ip=1"}); err == nil {
		t.Fatal("缺少 {ip} 应报错")
	}
	if _, err := Validate(&Config{Provider: "nope"}); err == nil {
		t.Fatal("未知来源应报错")
	}

	valid, err := Validate(DefaultConfig())
	if err != nil || valid.Provider != ProviderOffline {
		t.Fatalf("默认配置异常: %+v %v", valid, err)
	}
}

func TestMaskedKey(t *testing.T) {
	cfg := &Config{Key: "abcdef"}
	if got := cfg.MaskedKey(); got != "ab****ef" {
		t.Fatalf("掩码异常: %s", got)
	}
	if got := (&Config{Key: "abc"}).MaskedKey(); got != "****" {
		t.Fatalf("短密钥应全部掩码: %s", got)
	}
	public := cfg.ToPublic()
	if public.Key == cfg.Key {
		t.Fatal("下发配置不应包含明文密钥")
	}
}

func TestOfflineLookup(t *testing.T) {
	s := Default()
	if err := s.Configure(DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		ip      string
		wantAny string
	}{
		{"220.181.38.148", ""},
		{"8.8.8.8", ""},
		{"1.2.3.4", ""},
		{"127.0.0.1", "内网"},
	}
	for _, c := range cases {
		res := s.Resolve(c.ip)
		if c.wantAny != "" {
			if !strings.Contains(res.Address, c.wantAny) {
				t.Fatalf("%s 结果异常: %+v", c.ip, res)
			}
			continue
		}
		if res.Address == "" {
			t.Fatalf("%s 没有解析出属地: %+v", c.ip, res)
		}
		if res.Provider != ProviderOffline || res.Source != ProviderOffline {
			t.Fatalf("%s 来源异常: %+v", c.ip, res)
		}
		t.Logf("%s -> %s (level=%s conf=%d v=%s)", c.ip, res.Address, res.Level, res.Confidence, res.Version)
	}

	version, _ := OfflineVersion()
	if !strings.HasPrefix(version, "2026") {
		t.Fatalf("内置库版本应标注 2026 年数据: %q", version)
	}
	if meta := Meta(); meta.Size <= 0 || meta.Version == "" {
		t.Fatalf("内置库 meta 异常: %+v", meta)
	}
}

func TestOfflineInvalidIP(t *testing.T) {
	s := Default()
	res := s.Resolve("not-an-ip")
	if res.Address != "" || res.Message == "" {
		t.Fatalf("非法输入应给出原因: %+v", res)
	}
}

func TestHTTPProviderAndExtraction(t *testing.T) {
	var gotIP string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIP = r.URL.Query().Get("ip")
		if r.Header.Get("X-Token") != "tk" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{
				"country":  "中国",
				"province": "四川省",
				"city":     "成都市",
				"isp":      "电信",
			},
		})
	}))
	defer srv.Close()

	URLValidator = func(raw string) error { return nil }
	cfg := &Config{
		Provider:     ProviderCustom,
		URLTemplate:  srv.URL + "/ip?ip={ip}&token={key}",
		Method:       "GET",
		KeyField:     "key",
		Key:          "tk",
		Headers:      map[string]string{"X-Token": "tk"},
		ProvincePath: "data.province",
		CityPath:     "data.city",
		ISPPath:      "data.isp",
		CountryPath:  "data.country",
		TimeoutMs:    3000,
	}
	s := Default()
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Configure(DefaultConfig()) }()

	res := s.Resolve("8.8.8.8")
	if res.Address == "" {
		t.Fatalf("HTTP 结果为空: %+v", res)
	}
	if !strings.Contains(res.Address, "四川省") || !strings.Contains(res.Address, "成都市") {
		t.Fatalf("拼接结果异常: %s", res.Address)
	}
	if gotIP != "8.8.8.8" {
		t.Fatalf("模板未替换 IP: %q", gotIP)
	}
	if res.Source != ProviderCustom || res.Provider != ProviderCustom {
		t.Fatalf("来源异常: %+v", res)
	}
}

func TestHTTPProviderFullAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":{"address":"四川省成都市 电信"}}`))
	}))
	defer srv.Close()

	URLValidator = func(raw string) error { return nil }
	cfg := &Config{
		Provider:    ProviderBaidu,
		URLTemplate: srv.URL + "/?ip={ip}&ak={ak}",
		Method:      "GET",
		KeyField:    "ak",
		Key:         "k",
		AddressPath: "content.address",
	}
	s := Default()
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Configure(DefaultConfig()) }()

	res := s.Resolve("1.2.3.4")
	if res.Address != "四川省成都市 电信" {
		t.Fatalf("完整地址提取异常: %q", res.Address)
	}
	if res.Level != "province" {
		t.Fatalf("level 异常: %s", res.Level)
	}
}

func TestHTTPFallbackToOffline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	URLValidator = func(raw string) error { return nil }
	cfg := &Config{
		Provider:     ProviderCustom,
		URLTemplate:  srv.URL + "/?ip={ip}",
		Method:       "GET",
		ProvincePath: "data.province",
	}
	s := Default()
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Configure(DefaultConfig()) }()

	res := s.Resolve("8.8.8.8")
	if res.Address == "" {
		t.Fatalf("HTTP 失败应回退离线库: %+v", res)
	}
	if res.Source != "offline-fallback" {
		t.Fatalf("回退来源标记异常: %+v", res)
	}
	if !strings.Contains(res.Message, "回退") {
		t.Fatalf("回退原因缺失: %+v", res)
	}
}

func TestHTTPPlainTextResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("四川省成都市 电信\n"))
	}))
	defer srv.Close()

	URLValidator = func(raw string) error { return nil }
	cfg := &Config{
		Provider:     ProviderCustom,
		URLTemplate:  srv.URL + "/?ip={ip}",
		Method:       "GET",
		ProvincePath: "arg", // 有配置路径但响应是纯文本，应按纯文本处理
	}
	s := Default()
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Configure(DefaultConfig()) }()

	res := s.Resolve("1.2.3.4")
	if res.Address != "四川省成都市 电信" {
		t.Fatalf("纯文本响应处理异常: %q", res.Address)
	}
}

func TestJSONPath(t *testing.T) {
	var root any
	if err := json.Unmarshal([]byte(`{"result":{"ad_info":{"province":"四川省","city":"成都市"},"list":[{"x":1},{"x":2}]},"0":"zero"}`), &root); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"result.ad_info.province": "四川省",
		"$.result.ad_info.city":   "成都市",
		"result.list[1].x":        "2",
		"['0']":                   "zero",
		"result.missing":          "",
	}
	for path, want := range cases {
		got := ""
		if v, ok := jsonPath(root, path); ok {
			got = jsonText(v)
		}
		if got != want {
			t.Fatalf("jsonPath(%q)=%q want %q", path, got, want)
		}
	}
}

func TestStatusText(t *testing.T) {
	s := Default()
	if err := s.Configure(DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.Status(), "离线") {
		t.Fatalf("默认状态应说明离线库: %s", s.Status())
	}
	if !strings.Contains(s.Status(), "2026") {
		t.Fatalf("状态应包含数据版本: %s", s.Status())
	}
}

func TestCache(t *testing.T) {
	s := Default()
	if err := s.Configure(DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	first := s.Resolve("8.8.8.8")
	second := s.Resolve("8.8.8.8")
	if !second.CacheHit {
		t.Fatalf("第二次查询应命中缓存: %+v", second)
	}
	if first.Address != second.Address {
		t.Fatalf("缓存结果不一致: %q %q", first.Address, second.Address)
	}
}
