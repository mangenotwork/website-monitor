package dao

// 本文件负责把 iploc（IP 属地解析）接入数据层：
//   - 配置持久化到 BoltDB（HTTP 接口密钥加密落库）；
//   - 查询结果缓存到 IPLocTable，避免每次都打离线库/在线接口；
//   - 提供 GetIP / ResolveIP 供工具页、站点采集、探针属地等统一调用。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	"website-monitor/master/iploc"

	"github.com/mangenotwork/common/log"
)

// ipLocConfKey IP 属地配置在 MasterConfTable 中的 key。
const ipLocConfKey = "iploc_conf"

var (
	ipLocInitOnce sync.Once
	ipLocInitErr  error
)

// InitIPLoc 初始化 IP 属地服务：注入 SSRF 校验器并加载已保存的配置。
// 在 main 里调用一次；即使调用失败，也会退化为内置离线库。
func InitIPLoc() error {
	ipLocInitOnce.Do(func() {
		iploc.URLValidator = CheckURLAllowed
		// 后台预热离线库（14MB 资源首次建立索引需要 2-3 秒）
		go func() {
			if err := iploc.Warmup(); err != nil {
				log.Warn("预热内置 IP 库失败: ", err)
			}
		}()
		if err := loadIPLocConfig(); err != nil {
			log.Warn("加载 IP 属地配置失败，使用内置离线库: ", err)
			ipLocInitErr = iploc.Default().Configure(iploc.DefaultConfig())
			return
		}
	})
	return ipLocInitErr
}

// ensureIPLoc 保证服务已初始化（便于测试或未显式调用的场景）。
func ensureIPLoc() {
	ipLocInitOnce.Do(func() {
		iploc.URLValidator = CheckURLAllowed
		if err := loadIPLocConfig(); err != nil {
			log.Warn("加载 IP 属地配置失败，使用内置离线库: ", err)
		}
	})
}

// loadIPLocConfig 从数据表读取配置；没有配置时使用默认（内置离线库）。
func loadIPLocConfig() error {
	raw := ""
	if err := DB.Get(MasterConfTable, ipLocConfKey, &raw); err != nil && !errors.Is(err, ISNULL) {
		return err
	}
	if strings.TrimSpace(raw) == "" {
		return iploc.Default().Configure(iploc.DefaultConfig())
	}

	cfg := iploc.DefaultConfig()
	if err := json.Unmarshal([]byte(raw), cfg); err != nil {
		return fmt.Errorf("解析 IP 属地配置失败: %w", err)
	}
	if cfg.Key != "" {
		if plain, err := DecryptSecret(cfg.Key); err == nil {
			cfg.Key = plain
		}
	}
	return iploc.Default().Configure(cfg)
}

// SaveIPLocConfig 保存 IP 属地配置（HTTP 密钥加密）并立即生效。
func SaveIPLocConfig(cfg *iploc.Config) (*iploc.Config, error) {
	valid, err := iploc.Validate(cfg)
	if err != nil {
		return nil, err
	}

	toStore := *valid
	if toStore.Key != "" && !IsEncryptedSecret(toStore.Key) {
		enc, err := EncryptSecret(toStore.Key)
		if err != nil {
			return nil, fmt.Errorf("加密接口密钥失败: %w", err)
		}
		toStore.Key = enc
	}

	raw, err := json.Marshal(&toStore)
	if err != nil {
		return nil, err
	}
	if err := DB.Set(MasterConfTable, ipLocConfKey, string(raw)); err != nil {
		return nil, err
	}
	if err := iploc.Default().Configure(valid); err != nil {
		return nil, err
	}
	return valid, nil
}

// IPLocConfig 返回当前配置（密钥明文，供保存时回填判断）。
func IPLocConfig() *iploc.Config {
	ensureIPLoc()
	return iploc.Default().Config()
}

// IPLocPublicConfig 返回可下发页面的配置（密钥掩码）。
func IPLocPublicConfig() *iploc.Config {
	ensureIPLoc()
	return iploc.Default().PublicConfig()
}

// IPLocMeta 返回当前来源与内置库信息。
type IPLocMeta struct {
	Provider        string            `json:"provider"`
	ProviderLabel   string            `json:"providerLabel"`
	Status          string            `json:"status"`
	Offline         iploc.OfflineMeta `json:"offline"`
	Presets         []string          `json:"presets"`
	PresetProviders map[string]string `json:"presetProviders"`
}

// IPLocMetaInfo 汇总配置与内置库信息。
func IPLocMetaInfo() *IPLocMeta {
	ensureIPLoc()
	cfg := iploc.Default().Config()
	return &IPLocMeta{
		Provider:      cfg.Provider,
		ProviderLabel: iploc.ProviderLabel(cfg.Provider),
		Status:        iploc.Default().Status(),
		Offline:       iploc.Meta(),
		Presets:       []string{iploc.ProviderOffline, iploc.ProviderAliyun, iploc.ProviderTencent, iploc.ProviderBaidu, iploc.ProviderCustom},
		PresetProviders: map[string]string{
			iploc.ProviderOffline: iploc.ProviderLabel(iploc.ProviderOffline),
			iploc.ProviderAliyun:  iploc.ProviderLabel(iploc.ProviderAliyun),
			iploc.ProviderTencent: iploc.ProviderLabel(iploc.ProviderTencent),
			iploc.ProviderBaidu:   iploc.ProviderLabel(iploc.ProviderBaidu),
			iploc.ProviderCustom:  iploc.ProviderLabel(iploc.ProviderCustom),
		},
	}
}

// ResolveIP 解析 IP 属地（带持久化缓存）。
// 传入域名时先解析成 IP 再查询。
func ResolveIP(rawIP string) *iploc.Result {
	ensureIPLoc()
	ip := strings.TrimSpace(rawIP)
	if ip == "" {
		return &iploc.Result{Level: "unknown", Message: "IP 为空"}
	}

	// 输入可能带协议/端口/路径（https://a.com/x），先归一化再做缓存键，
	// 这样同一个域名/URL 重复查询不会每次都重新解析 DNS。
	key := iploc.NormalizeTarget(ip)
	if key == "" {
		key = ip
	}

	if cached := readIPLocCache(key); cached != nil {
		cached.CacheHit = true
		return cached
	}

	res := iploc.Default().Resolve(ip)
	if res != nil && res.Address != "" && res.IP != "" {
		writeIPLocCache(res)
		if key != res.IP {
			// 额外按用户输入（域名/URL）存一份，便于下次直接命中
			writeIPLocCacheAs(key, res)
		}
	}
	return res
}

// GetIP 返回 IP 属地文本（兼容旧调用，失败时返回原因文本避免空白）。
func GetIP(ip string) string {
	res := ResolveIP(ip)
	if res == nil {
		return ""
	}
	return res.Text()
}

// readIPLocCache 读取持久化缓存；旧数据（只存文本）也能兼容。
func readIPLocCache(ip string) *iploc.Result {
	raw := ""
	if err := DB.Get(IPLocTable, ip, &raw); err != nil || raw == "" {
		// 升级前缓存的是纯文本地址，直接转成结果
		legacy := ""
		if err := DB.Get(IPTable, ip, &legacy); err == nil && legacy != "" {
			return &iploc.Result{IP: ip, Address: legacy, Level: "province", Source: "cache", Provider: "offline"}
		}
		return nil
	}
	res := &iploc.Result{}
	if err := json.Unmarshal([]byte(raw), res); err != nil {
		return nil
	}
	return res
}

// writeIPLocCache 写入持久化缓存；只缓存成功结果。
func writeIPLocCache(res *iploc.Result) {
	writeIPLocCacheAs(res.IP, res)
}

// writeIPLocCacheAs 以指定 key 写入缓存（key 可以是解析后的 IP，也可以是用户输入的域名/URL）。
func writeIPLocCacheAs(key string, res *iploc.Result) {
	if res == nil || res.Address == "" || key == "" {
		return
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return
	}
	if err := DB.Set(IPLocTable, key, string(raw)); err != nil {
		log.Debug("写入 IP 属地缓存失败: ", err)
	}
}

// ClearIPLocCache 清空 IP 属地缓存（内存 + 数据表），切换来源后调用避免旧来源结果残留。
func ClearIPLocCache() error {
	iploc.Default().ClearCache()
	return DB.ClearTable(IPLocTable)
}

// publicIPEndpoint 用于发现本机公网 IP 的接口（只需要 IP，不需要属地）。
// 属地一律由本地 iploc 解析，避免依赖第三方返回的地址字段。
type publicIPEndpoint struct {
	URL  string
	Path string
}

var publicIPEndpoints = []publicIPEndpoint{
	// 返回 {"ip":"x.x.x.x"}
	{URL: "https://ipinfo.io/json", Path: "ip"},
	// 返回 {"status":"success","query":"x.x.x.x"}
	{URL: "http://ip-api.com/json/?fields=status,query", Path: "query"},
	// 兼容旧接口（若恢复可用，返回 /ip 字段）
	{URL: "https://www.ip.cn/api/index?ip=&type=0", Path: "ip"},
	{URL: "https://api.ipify.org?format=json", Path: "ip"},
}

// discoverPublicIP 依次尝试多个接口获取本机公网 IP。
func discoverPublicIP() string {
	for _, ep := range publicIPEndpoints {
		res, err := SafeGet(ep.URL)
		if err != nil || res == nil || res.Code != http.StatusOK {
			log.Debug("获取公网 IP 失败: ", ep.URL, " ", err)
			continue
		}
		if ip := extractIPFromJSON(res.Body, ep.Path); ip != "" && net.ParseIP(ip) != nil {
			return ip
		}
	}
	return ""
}

// extractIPFromJSON 从简单 JSON 响应里取一个字符串字段（避免为一个字段引入完整解析逻辑）。
func extractIPFromJSON(body []byte, path string) string {
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return ""
	}
	cur := root
	for _, key := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur, ok = m[key]
		if !ok {
			return ""
		}
	}
	s, _ := cur.(string)
	return strings.TrimSpace(s)
}
