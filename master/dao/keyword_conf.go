package dao

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

// 全局正文关键词配置：存在 MasterConfTable 里，键用 constname.KeywordConfKeyName。
// 进程内缓存一份，供探针拉取站点配置时合并词表（每次拉取都查库会放大 IO）。
var (
	keywordConfMu    sync.RWMutex
	keywordConfCache *entity.KeywordConf
)

// KeywordConf 返回当前全局关键词配置；未配置时返回默认值。
func KeywordConf() *entity.KeywordConf {
	keywordConfMu.RLock()
	if keywordConfCache != nil {
		cp := *keywordConfCache
		cp.EnabledGroups = append([]string(nil), cp.EnabledGroups...)
		cp.ExtraWords = append([]string(nil), cp.ExtraWords...)
		keywordConfMu.RUnlock()
		return &cp
	}
	keywordConfMu.RUnlock()

	raw := ""
	if err := DB.Get(MasterConfTable, constname.KeywordConfKeyName, &raw); err != nil && !errors.Is(err, ISNULL) {
		return entity.DefaultKeywordConf()
	}
	if strings.TrimSpace(raw) == "" {
		return entity.DefaultKeywordConf()
	}

	cfg := entity.DefaultKeywordConf()
	if err := json.Unmarshal([]byte(raw), cfg); err != nil {
		return entity.DefaultKeywordConf()
	}
	normalizeKeywordConf(cfg)

	keywordConfMu.Lock()
	keywordConfCache = cfg
	keywordConfMu.Unlock()
	return cfg
}

// SaveKeywordConf 校验并保存全局关键词配置，立即生效。
func SaveKeywordConf(cfg *entity.KeywordConf) (*entity.KeywordConf, error) {
	if cfg == nil {
		return nil, errors.New("配置为空")
	}

	valid := &entity.KeywordConf{
		EnabledGroups:    []string{},
		ExtraWords:       []string{},
		DefaultOnNewSite: cfg.DefaultOnNewSite,
	}
	groups := entity.KeywordGroups()
	byID := make(map[string]bool, len(groups))
	for _, g := range groups {
		byID[g.ID] = true
	}
	seenGroup := map[string]bool{}
	for _, id := range cfg.EnabledGroups {
		id = strings.TrimSpace(strings.ToLower(id))
		if id == "" || !byID[id] || seenGroup[id] {
			continue
		}
		seenGroup[id] = true
		valid.EnabledGroups = append(valid.EnabledGroups, id)
	}
	valid.ExtraWords = NormalizeKeywordWords(cfg.ExtraWords)

	raw, err := json.Marshal(valid)
	if err != nil {
		return nil, err
	}
	if err := DB.Set(MasterConfTable, constname.KeywordConfKeyName, string(raw)); err != nil {
		return nil, err
	}

	keywordConfMu.Lock()
	keywordConfCache = valid
	keywordConfMu.Unlock()
	return valid, nil
}

// normalizeKeywordConf 兜底：分组 ID 去重、词表清洗。
func normalizeKeywordConf(cfg *entity.KeywordConf) {
	groups := entity.KeywordGroups()
	byID := make(map[string]bool, len(groups))
	for _, g := range groups {
		byID[g.ID] = true
	}

	out := make([]string, 0, len(cfg.EnabledGroups))
	seen := map[string]bool{}
	for _, id := range cfg.EnabledGroups {
		id = strings.TrimSpace(strings.ToLower(id))
		if id == "" || !byID[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	cfg.EnabledGroups = out
	cfg.ExtraWords = NormalizeKeywordWords(cfg.ExtraWords)
}

// NormalizeKeywordWords 清洗词表：去空白、去重、限制长度与数量。
func NormalizeKeywordWords(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, w := range list {
		w = strings.TrimSpace(w)
		if w == "" || len([]rune(w)) > 60 {
			continue
		}
		if seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= constname.KeywordMaxWords {
			break
		}
	}
	return out
}

// MergeKeywordWords 把内置生效词 + 站点自定义词合并成最终下发给探针的词表。
func MergeKeywordWords(builtin, custom []string) []string {
	out := make([]string, 0, len(builtin)+len(custom))
	seen := make(map[string]bool, len(builtin)+len(custom))
	for _, w := range append(append([]string{}, builtin...), custom...) {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= constname.KeywordMaxWords {
			break
		}
	}
	return out
}

// ResetKeywordConfCache 清空进程内缓存（删除站点/清空配置后调用，保证下次读库）。
func ResetKeywordConfCache() {
	keywordConfMu.Lock()
	keywordConfCache = nil
	keywordConfMu.Unlock()
}
