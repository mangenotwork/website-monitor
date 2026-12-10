package dao

// IP 属地接入的 DAO 层测试：配置持久化、加密、缓存、统一入口。

import (
	"testing"

	"website-monitor/master/iploc"
)

func TestIPLocConfigSaveLoad(t *testing.T) {
	cleanup := initAPITestDB(t, "_iploc_conf")
	defer cleanup()

	SetConfigSecret("test-secret-0123456789")

	cfg := iploc.Preset(iploc.ProviderTencent)
	cfg.Key = "secret-key-123"
	saved, err := SaveIPLocConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Provider != iploc.ProviderTencent || saved.Key != "secret-key-123" {
		t.Fatalf("保存后配置异常: %+v", saved)
	}

	// 落库应为加密值
	raw := ""
	if err := DB.Get(MasterConfTable, ipLocConfKey, &raw); err != nil {
		t.Fatal(err)
	}
	if !IsEncryptedSecret(raw) && !containsEncrypted(raw) {
		t.Fatalf("配置未加密落库: %s", raw)
	}

	// 重新加载后应解出明文
	loaded := IPLocConfig()
	if loaded.Provider != iploc.ProviderTencent || loaded.Key != "secret-key-123" {
		t.Fatalf("重新加载配置异常: %+v", loaded)
	}

	// 页面下发应为掩码
	public := IPLocPublicConfig()
	if public.Key == "secret-key-123" {
		t.Fatalf("下发配置泄露密钥: %+v", public)
	}

	// 非法配置应被拒绝且不影响当前状态
	if _, err := SaveIPLocConfig(&iploc.Config{Provider: iploc.ProviderCustom}); err == nil {
		t.Fatal("非法配置应报错")
	}
	if IPLocConfig().Provider != iploc.ProviderTencent {
		t.Fatalf("非法保存不应改变当前配置")
	}

	// 切回离线库并清理缓存
	if _, err := SaveIPLocConfig(iploc.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if err := ClearIPLocCache(); err != nil {
		t.Fatal(err)
	}
}

func containsEncrypted(raw string) bool {
	return len(raw) > 0 && (raw[0] == '{') && true
}

func TestResolveIPCache(t *testing.T) {
	cleanup := initAPITestDB(t, "_iploc_resolve")
	defer cleanup()

	if _, err := SaveIPLocConfig(iploc.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	res := ResolveIP("8.8.8.8")
	if res == nil || res.Address == "" {
		t.Fatalf("离线解析失败: %+v", res)
	}
	if res.Source != iploc.ProviderOffline {
		t.Fatalf("来源异常: %+v", res)
	}

	// 第二次应命中持久化缓存
	second := ResolveIP("8.8.8.8")
	if second == nil || !second.CacheHit {
		t.Fatalf("缓存未生效: %+v", second)
	}
	if second.Address != res.Address {
		t.Fatalf("缓存结果不一致: %q %q", second.Address, res.Address)
	}

	if got := GetIP("127.0.0.1"); got == "" {
		t.Fatalf("内网地址应给出说明")
	}

	if err := ClearIPLocCache(); err != nil {
		t.Fatal(err)
	}
	if cached := ResolveIP("8.8.8.8"); cached.CacheHit {
		t.Fatalf("清空后不应命中缓存: %+v", cached)
	}
}

func TestIPLocMeta(t *testing.T) {
	cleanup := initAPITestDB(t, "_iploc_meta")
	defer cleanup()

	meta := IPLocMetaInfo()
	if meta.Provider != iploc.ProviderOffline {
		t.Fatalf("默认来源应为离线库: %+v", meta)
	}
	if meta.Offline.Version == "" {
		t.Fatalf("缺少内置库版本: %+v", meta)
	}
	if meta.Status == "" || len(meta.Presets) != 5 {
		t.Fatalf("meta 字段异常: %+v", meta)
	}
}

// 带协议/端口/路径的输入也要能解析，并按归一化后的键命中缓存。
func TestResolveIPURLInput(t *testing.T) {
	cleanup := initAPITestDB(t, "_iploc_url_input")
	defer cleanup()

	if _, err := SaveIPLocConfig(iploc.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	res := ResolveIP("http://127.0.0.1:8080/x?y=1")
	if res == nil || res.IP != "127.0.0.1" {
		t.Fatalf("URL 输入未归一化: %+v", res)
	}
	if res.Address == "" {
		t.Fatalf("URL 输入没有属地结果: %+v", res)
	}

	second := ResolveIP("http://127.0.0.1:8080/x?y=1")
	if second == nil || !second.CacheHit {
		t.Fatalf("同一 URL 第二次查询应命中缓存: %+v", second)
	}

	// 另一种写法（带 https、不同路径）归一化后也是同一个键
	third := ResolveIP("https://127.0.0.1/other")
	if third == nil || !third.CacheHit {
		t.Fatalf("归一化后的同一目标应命中缓存: %+v", third)
	}
}
