package dao

import (
	"testing"

	"website-monitor/master/constname"
	"website-monitor/master/entity"
)

func TestKeywordConfDefaults(t *testing.T) {
	withTempDB(t, "./_kw_conf_default.db")

	cfg := KeywordConf()
	if cfg == nil {
		t.Fatal("应返回默认配置")
	}
	if !cfg.DefaultOnNewSite {
		t.Fatal("新站点默认应开启")
	}
	// 默认只启用误报风险最低的两组
	if len(cfg.EnabledGroups) != 2 {
		t.Fatalf("默认启用分组数=%d want 2: %+v", len(cfg.EnabledGroups), cfg.EnabledGroups)
	}
	for _, id := range cfg.EnabledGroups {
		if id != entity.KeywordGroupDatabase && id != entity.KeywordGroupApp {
			t.Fatalf("默认启用了不该启用的分组: %s", id)
		}
	}

	words := cfg.EffectiveWords()
	if len(words) == 0 {
		t.Fatal("生效词表不应为空")
	}
	// 内置词库不能包含裸状态码（误报源）
	for _, w := range words {
		if w == "504" || w == "500" || w == "502" || w == "503" {
			t.Fatalf("内置词库不应收录裸状态码: %s", w)
		}
	}
}

func TestKeywordConfSaveAndRead(t *testing.T) {
	withTempDB(t, "./_kw_conf_save.db")
	ResetKeywordConfCache()
	t.Cleanup(ResetKeywordConfCache)

	saved, err := SaveKeywordConf(&entity.KeywordConf{
		EnabledGroups:    []string{"database", "gateway", "unknown-group", "database"},
		ExtraWords:       []string{"  系统繁忙  ", "", "系统繁忙", "数据库错误"},
		DefaultOnNewSite: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.EnabledGroups) != 2 {
		t.Fatalf("未知分组与重复项应被清洗: %+v", saved.EnabledGroups)
	}
	if len(saved.ExtraWords) != 2 {
		t.Fatalf("词表应去空去重: %+v", saved.ExtraWords)
	}
	if saved.DefaultOnNewSite {
		t.Fatal("DefaultOnNewSite 未保存")
	}

	// 读回
	got, err := NewWebsite().GetAlarmRule("nope")
	_ = got
	_ = err
	cfg := KeywordConf()
	if len(cfg.EnabledGroups) != 2 || !containsString(cfg.EnabledGroups, "gateway") {
		t.Fatalf("读回分组异常: %+v", cfg.EnabledGroups)
	}

	// 生效词表 = 启用分组的词 + 追加词
	words := cfg.EffectiveWords()
	if !containsString(words, "系统繁忙") {
		t.Fatalf("追加词应生效: %+v", words)
	}

	// 持久化后再读（清缓存）
	ResetKeywordConfCache()
	cfg2 := KeywordConf()
	if !containsString(cfg2.EnabledGroups, "database") {
		t.Fatalf("持久化后读回异常: %+v", cfg2.EnabledGroups)
	}
}

func TestMergeKeywordWords(t *testing.T) {
	builtin := []string{"系统异常", "数据库错误"}
	custom := []string{"系统异常", "库存不足", "  "}
	out := MergeKeywordWords(builtin, custom)
	if len(out) != 3 {
		t.Fatalf("合并结果=%v（应去重）", out)
	}
	if !containsString(out, "库存不足") || !containsString(out, "系统异常") {
		t.Fatalf("合并内容异常: %v", out)
	}

	// 上限保护
	many := make([]string, 0, 300)
	for i := 0; i < 300; i++ {
		many = append(many, "词"+string(rune('A'+i%26)))
	}
	if got := MergeKeywordWords(many, nil); len(got) > int(constname.KeywordMaxWords) {
		t.Fatalf("超过上限未截断: %d", len(got))
	}
}

func TestKeywordAlertTypeOfLegacyMsg(t *testing.T) {
	// 老数据 alertType 为空时，靠消息内容识别关键词报警
	v := &entity.AlertData{Msg: "页面正文命中敏感词「数据库错误」，片段：..."}
	if got := alertTypeOf(v); got != constname.AlertTypeKeyword {
		t.Fatalf("应识别为 keyword，实际 %q", got)
	}
	if !matchAlertSeg(v, "keyword") {
		t.Fatal("keyword 分段应能过滤到该报警")
	}
	if matchAlertSeg(v, "code") {
		t.Fatal("不应被 code 分段命中")
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
