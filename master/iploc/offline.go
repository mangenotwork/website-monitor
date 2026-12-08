package iploc

import (
	_ "embed"
	"fmt"
	"net/netip"
	"strings"
	"sync"

	ipgeo "github.com/ipgeo/ipgeo-sdk"
)

// 离线库随 master 二进制一起分发，部署时不需要额外文件。
//
//go:embed data/ipgeo.ipdb
var ipdbData []byte

// 国家/地区 ISO 代码到中文名的映射（常用项；未收录的保留代码）。
var countryNames = map[string]string{
	"CN": "中国", "HK": "中国香港", "MO": "中国澳门", "TW": "中国台湾",
	"US": "美国", "JP": "日本", "KR": "韩国", "SG": "新加坡", "MY": "马来西亚",
	"TH": "泰国", "VN": "越南", "PH": "菲律宾", "ID": "印度尼西亚", "IN": "印度",
	"AU": "澳大利亚", "NZ": "新西兰", "GB": "英国", "DE": "德国", "FR": "法国",
	"IT": "意大利", "ES": "西班牙", "NL": "荷兰", "SE": "瑞典", "CH": "瑞士",
	"RU": "俄罗斯", "CA": "加拿大", "BR": "巴西", "MX": "墨西哥", "AR": "阿根廷",
	"AE": "阿联酋", "SA": "沙特阿拉伯", "TR": "土耳其", "IL": "以色列", "EG": "埃及",
	"ZA": "南非", "NG": "尼日利亚", "KE": "肯尼亚",
}

var (
	offlineOnce sync.Once
	offlineDB   *ipgeo.DB
	offlineErr  error
)

// offline 打开内置离线库（进程内只打开一次）。
func offline() (*ipgeo.DB, error) {
	offlineOnce.Do(func() {
		offlineDB, offlineErr = ipgeo.OpenBytes(ipdbData)
	})
	return offlineDB, offlineErr
}

// Warmup 预热离线库：14MB 资源首次解析需要建立索引，放在服务启动时做，
// 避免第一个查询请求额外等待 2-3 秒。
func Warmup() error {
	_, err := offline()
	return err
}

// OfflineVersion 返回内置库的版本与构建时间。
func OfflineVersion() (version, builtAt string) {
	db, err := offline()
	if err != nil || db == nil {
		return OfflineDataVersion, ""
	}
	meta := db.Meta()
	return meta.Version, meta.BuiltAt
}

// offlineSize 返回离线库内存占用（用于页面展示与排错）。
func offlineSize() int {
	db, err := offline()
	if err != nil || db == nil {
		return 0
	}
	return db.Size()
}

// resolveOffline 用内置库解析 IP。
func resolveOffline(rawIP string) *Result {
	out := &Result{IP: rawIP, Provider: ProviderOffline, Source: ProviderOffline}
	version, _ := OfflineVersion()
	out.Version = version

	db, err := offline()
	if err != nil || db == nil {
		out.Message = "内置 IP 库不可用: " + errString(err)
		out.Level = "unknown"
		return out
	}

	ip := normalizeIP(rawIP)
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		out.Message = "不是合法的 IP 地址"
		out.Level = "unknown"
		return out
	}

	// 内网/保留地址直接给出说明，避免显示“未知”让人困惑
	r := db.Lookup(addr)
	out.Flags = flagNames(r)
	out.Confidence = int(r.Confidence)
	out.Level = r.Level.String()
	switch {
	case r.Flags.Has(ipgeo.FlagPrivate):
		out.Address = "内网/保留地址"
	case r.Flags.Has(ipgeo.FlagCGNAT):
		out.Address = "运营商级 NAT 地址"
	}
	if out.Address != "" {
		return out
	}
	if r.Level == ipgeo.LevelUnknown || r.Country == "" {
		out.Level = "unknown"
		out.Message = "内置库未收录该地址"
		return out
	}

	out.Country = countryName(r.Country)
	// 港澳台/境外的 Province 字段可能为空，保留原始值
	out.Province = r.Province
	out.City = r.City
	out.ISP = r.ISP
	out.Address = composeAddress(out)
	if out.Address == "" {
		out.Address = r.Country
	}
	return out
}

// composeAddress 拼接展示文本。
func composeAddress(r *Result) string {
	parts := make([]string, 0, 3)
	country := strings.TrimSpace(r.Country)
	province := strings.TrimSpace(r.Province)
	city := strings.TrimSpace(r.City)

	switch {
	case country == "":
	case country == "中国":
		// 中国：不重复“中国 + 省”，统一成“中国 北京 电信”这种读法
		if province != "" {
			parts = append(parts, "中国")
		}
	default:
		parts = append(parts, country)
	}
	if province != "" && province != city {
		parts = append(parts, province)
	}
	if city != "" {
		parts = append(parts, city)
	}
	if r.ISP != "" {
		parts = append(parts, r.ISP)
	}
	return strings.Join(parts, " ")
}

func countryName(code string) string {
	if name, ok := countryNames[strings.ToUpper(code)]; ok {
		return name
	}
	return strings.ToUpper(code)
}

func flagNames(r ipgeo.Result) []string {
	if !r.Flags.Has(ipgeo.FlagPrivate) && !r.Flags.Has(ipgeo.FlagCGNAT) &&
		!r.Flags.Has(ipgeo.FlagReserved) && !r.Flags.Has(ipgeo.FlagConflict) {
		return nil
	}
	out := make([]string, 0, 4)
	for _, item := range []struct {
		flag ipgeo.Flags
		name string
	}{
		{ipgeo.FlagPrivate, "private"},
		{ipgeo.FlagCGNAT, "cgnat"},
		{ipgeo.FlagReserved, "reserved"},
		{ipgeo.FlagConflict, "conflict"},
	} {
		if r.Flags.Has(item.flag) {
			out = append(out, item.name)
		}
	}
	return out
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// OfflineMeta 供页面展示内置库信息。
type OfflineMeta struct {
	Version string `json:"version"`
	BuiltAt string `json:"builtAt"`
	Size    int    `json:"size"`
	Note    string `json:"note"`
}

// Meta 返回内置库信息。
func Meta() OfflineMeta {
	version, builtAt := OfflineVersion()
	return OfflineMeta{
		Version: version,
		BuiltAt: builtAt,
		Size:    offlineSize(),
		Note:    OfflineDataNote,
	}
}

// String 便于日志输出。
func (r *Result) String() string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%s %s (%s)", r.IP, r.Address, r.Source)
}
