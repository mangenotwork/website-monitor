package dao

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"github.com/boltdb/bolt"
	"website-monitor/master/entity"
)

// GetAllWebsitePoints 一次读取全部站点的监测点（hostID -> URL 列表）。
// /data/all/website 下发配置时要把监测点一起带给探针，避免探针再逐站点请求。
func GetAllWebsitePoints() (map[string][]string, error) {
	out := make(map[string][]string)

	err := DB.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(WebSiteUrlPointTable))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			point := &entity.WebSitePoint{}
			if err := json.Unmarshal(v, point); err != nil {
				return nil
			}
			out[string(k)] = normalizeStringList(point.URL)
			return nil
		})
	})
	return out, err
}

// WebsiteConfigCanonical 是探针站点配置的规范化视图：只包含影响探针监测行为的字段。
//
// 版本号用于 master/探针配置对账：
//   - master 在下发配置时带上它，探针只保存不重算；
//   - 探针在 /data/reconcile 上报时回传 hostID -> version；
//   - master 重新按同一函数计算期望版本，缺失/多余/版本不一致即判定漂移。
//
// 注意：站点备注、Webhook、创建时间等不影响探针行为的字段不参与，避免无关改动触发对账。
type WebsiteConfigCanonical struct {
	HostID                  string   `json:"hostID"`
	Host                    string   `json:"host"`
	MonitorRate             int64    `json:"monitorRate"`
	ContrastURL             string   `json:"contrastUrl"`
	ContrastTime            int64    `json:"contrastTime"`
	Ping                    string   `json:"ping"`
	PingTime                int64    `json:"pingTime"`
	WebsiteSlowResponseTime int64    `json:"websiteSlowResponseTime"`
	KeywordAlert            bool     `json:"keywordAlert"`
	Keywords                []string `json:"keywords"`
	KeywordExcepts          []string `json:"keywordExcepts"`
	KeywordMinHits          int64    `json:"keywordMinHits"`
	Points                  []string `json:"points"`
}

// WebsiteConfigVersion 计算站点下发给探针的配置版本（sha256 十六进制）。
// 探针本身不重算，只把 master 下发的值原样保存并在对账时回传。
func WebsiteConfigVersion(site *entity.Website, rule *entity.WebsiteAlarmRule, points []string) string {
	if site == nil {
		return ""
	}

	canonical := WebsiteConfigCanonical{
		HostID:                  site.HostID,
		Host:                    site.Host,
		MonitorRate:             site.MonitorRate,
		ContrastURL:             site.ContrastUrl,
		ContrastTime:            site.ContrastTime,
		Ping:                    site.Ping,
		PingTime:                site.PingTime,
		WebsiteSlowResponseTime: 3000,
		KeywordMinHits:          1,
		Keywords:                []string{},
		KeywordExcepts:          []string{},
		Points:                  normalizeStringList(points),
	}

	if rule != nil {
		canonical.WebsiteSlowResponseTime = rule.WebsiteSlowResponseTime
		canonical.KeywordAlert = rule.KeywordAlert
		canonical.KeywordExcepts = normalizeStringList(rule.KeywordExcepts)
		if rule.KeywordMinHits > 0 {
			canonical.KeywordMinHits = rule.KeywordMinHits
		}
		if rule.KeywordAlert {
			builtin := KeywordConf().EffectiveWords()
			canonical.Keywords = normalizeStringList(MergeKeywordWords(builtin, rule.Keywords))
		}
	}

	body, err := json.Marshal(canonical)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// normalizeStringList 去空白、去重、排序，保证同一份配置得到稳定的版本号。
func normalizeStringList(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]struct{}, len(list))
	for _, item := range list {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
