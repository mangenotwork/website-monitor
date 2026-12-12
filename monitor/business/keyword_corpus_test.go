package business

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 用仓库里真实的 HTML 模板做误报样本：正常页面不应命中任何内置词。
// 这些模板是「正常业务页面」的典型代表（表单、表格、说明文字、SVG、内联脚本）。
func TestDefaultCorpusNoFalsePositiveOnRealPages(t *testing.T) {
	root := filepath.Join("..", "..", "master", "views")
	files := make([]string, 0, 64)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".html") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Skipf("跳过：无法读取模板目录 (%v)", err)
	}
	if len(files) == 0 {
		t.Skip("跳过：没有找到模板文件")
	}

	// 用与内置词库等价的一组词（这里直接取词库全文的代表项 + 常见高危项）
	words := defaultCorpusForTest()
	rule := &KeywordRule{Enabled: true, Words: words, MinHits: 1}

	hits := make([]string, 0, 4)
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if hit := matchKeyword("text/html", raw, rule); hit != nil {
			hits = append(hits, filepath.Base(path)+" → "+hit.Word)
		}
	}

	// 已知白名单：这两类页面在正文里**列举**了词库的词：
	//   1. set_alert_modal.html  —— 「正文关键词」功能自己的设置说明
	//   2. instructions.html     —— 使用说明页里的功能说明
	// 真实站点上的同类页面（帮助中心/错误码文档/关于页）正是要靠「例外词」排除的场景，
	// 下面的第二段断言验证了例外词确实能压住它们。
	allow := map[string]bool{
		"set_alert_modal.html": true,
		"instructions.html":    true,
	}
	for _, h := range hits {
		name, _, _ := strings.Cut(h, " → ")
		if allow[name] {
			t.Logf("已知说明文案（应有例外词覆盖）: %s", h)
			continue
		}
		t.Errorf("正常页面误命中: %s", h)
	}

	// 例外词 + 同一页面：不应命中。
	// 说明页通常可以用「功能名 / 章节名」当例外词（这两个页面都含「正文关键词」字样）。
	rule.Excepts = []string{"正文关键词"}
	for _, path := range files {
		raw, _ := os.ReadFile(path)
		if hit := matchKeyword("text/html", raw, rule); hit != nil {
			if base := filepath.Base(path); allow[base] {
				t.Errorf("配置例外词后仍命中: %s → %q", base, hit.Word)
			}
		}
	}
	t.Logf("样本 %d 个模板，命中 %d 个", len(files), len(hits))
}

// defaultCorpusForTest 复刻内置词库中默认启用的两组（database + app）。
func defaultCorpusForTest() []string {
	return []string{
		// database
		"数据库错误", "数据库连接失败", "数据库连接异常", "数据库连接超时",
		"SQL 语法错误", "SQL Syntax", "SQLSTATE", "ORA-0", "ORA-1",
		"too many connections", "Deadlock found", "表不存在", "Unknown database",
		"Redis 连接失败", "MongoDB 连接失败", "connection refused",
		// app
		"系统异常", "系统错误", "内部错误", "服务器内部错误",
		"Fatal error", "Parse error", "Uncaught", "StackTrace", "Stack trace",
		"Traceback (most recent call last)", "Undefined index", "Call to undefined",
		"Exception thrown", "java.lang.NullPointerException",
		"Whitelabel Error Page", "An application error occurred",
	}
}
