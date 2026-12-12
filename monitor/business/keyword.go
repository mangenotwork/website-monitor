package business

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// 关键词匹配的采样上限：只读响应体前 N KB。
// 页面正文通常在前部，大文件/大 JS 不会有价值，截断能显著降低开销。
const keywordSampleBytes = 256 << 10

// KeywordRule 一个站点生效的正文关键词规则（由 master 下发）。
type KeywordRule struct {
	Enabled bool
	Words   []string
	Excepts []string
	MinHits int
}

// enabled 规则是否真正需要匹配；关闭时完全不采样本体，避免无谓开销。
func (r *KeywordRule) enabled() bool {
	return r != nil && r.Enabled && len(r.Words) > 0
}

// KeywordHit 一次命中结果。
type KeywordHit struct {
	Word    string `json:"word"`
	Snippet string `json:"snippet,omitempty"`
	Count   int    `json:"count,omitempty"`
	Source  string `json:"source,omitempty"`
}

// matchKeyword 在响应体里查找敏感词。
// 关键点（防误判）：只匹配「可见文本」——先剥离 script/style/注释/标签，
// 这样 JS 压缩包里的 Exception/504、资源哈希、URL 参数都不会命中。
func matchKeyword(contentType string, body []byte, rule *KeywordRule) *KeywordHit {
	if !rule.enabled() || len(body) == 0 {
		return nil
	}

	text, source, ok := visibleText(contentType, body)
	if !ok || text == "" {
		return nil
	}

	// 例外词：页面同时包含这些词就不报警（文档站、错误码说明页等）
	for _, w := range rule.Excepts {
		if w != "" && containsKeyword(text, w) {
			return nil
		}
	}

	minHits := rule.MinHits
	if minHits < 1 {
		minHits = 1
	}

	for _, word := range rule.Words {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		count, idx := countKeyword(text, word)
		if count <= 0 || count < minHits {
			continue
		}
		return &KeywordHit{
			Word:    word,
			Snippet: snippetAt(text, idx, word),
			Count:   count,
			Source:  source,
		}
	}
	return nil
}

// visibleText 按内容类型抽取可匹配文本，返回文本与来源标识。
func visibleText(contentType string, body []byte) (string, string, bool) {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml"):
		return stripHTML(string(body)), "html", true
	case strings.Contains(ct, "application/json"):
		// 只取 JSON 的字符串值，不取 key：JSON 里 "error" 这类 key 几乎总存在
		return jsonVisibleText(body), "json", true
	case strings.Contains(ct, "text/plain"):
		return string(body), "plain", true
	}
	return "", "", false
}

// jsonVisibleText 递归收集 JSON 里的字符串值。
func jsonVisibleText(body []byte) string {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return ""
	}
	var b strings.Builder
	collectJSONStrings(&b, v, 0)
	return b.String()
}

func collectJSONStrings(b *strings.Builder, v any, depth int) {
	if depth > 12 {
		return
	}
	switch t := v.(type) {
	case string:
		b.WriteString(t)
		b.WriteByte('\n')
	case []any:
		for _, item := range t {
			collectJSONStrings(b, item, depth+1)
		}
	case map[string]any:
		for _, item := range t {
			collectJSONStrings(b, item, depth+1)
		}
	}
}

// stripHTML 剥离标签/注释/脚本样式，做实体解码，只留可见文本。
// 单趟状态机实现：正则回溯在 256KB 页面上会有明显 CPU 开销。
func stripHTML(html string) string {
	const (
		stText = iota
		stTag
		stSkip // 处于 script/style/noscript/template 内部
	)

	var b strings.Builder
	b.Grow(len(html) / 2)

	state := stText
	skipName := ""
	nameDone := false // 标签名是否已结束（进入属性区）
	tagName := strings.Builder{}

	lower := strings.ToLower(html)
	n := len(html)

	for i := 0; i < n; i++ {
		c := html[i]

		switch state {
		case stText:
			if c == '<' {
				// 注释直接吃掉
				if strings.HasPrefix(lower[i:], "<!--") {
					if end := strings.Index(lower[i:], "-->"); end >= 0 {
						i += end + 2
						continue
					}
					return b.String()
				}
				state = stTag
				tagName.Reset()
				continue
			}
			b.WriteByte(c)

		case stTag:
			switch {
			case c == '>':
				rawName := strings.TrimSpace(tagName.String())
				closing := strings.HasPrefix(rawName, "/")
				name := strings.ToLower(strings.TrimPrefix(rawName, "/"))
				if !closing && isSkipTag(name) {
					state = stSkip
					skipName = name
					// 自闭合（如 <script ... />）极少见，忽略
				} else {
					state = stText
					b.WriteByte(' ')
				}
				tagName.Reset()
				nameDone = false
			case isTagNameByte(c) && !nameDone:
				if tagName.Len() < 12 {
					tagName.WriteByte(c)
				}
			default:
				// 进入属性区：名字到此为止，继续等 '>'。
				// 这样 <script type="..."> 也能正确识别为 script。
				nameDone = true
			}

		case stSkip:
			closeTag := "</" + skipName
			if c == '<' && strings.HasPrefix(lower[i:], closeTag) {
				if end := strings.IndexByte(lower[i:], '>'); end >= 0 {
					i += end
					state = stText
					b.WriteByte(' ')
					continue
				}
				return b.String()
			}
		}
	}

	return decodeHTMLEntities(b.String())
}

func isTagNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/' || c == '-' || c == '_' || c == '!' || c == '?'
}

func isSkipTag(name string) bool {
	switch name {
	case "script", "style", "noscript", "template", "svg":
		return true
	}
	return false
}

// decodeHTMLEntities 解码常见 HTML 实体；未识别的原样保留。
func decodeHTMLEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '&' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end := strings.IndexByte(s[i:], ';')
		if end <= 0 || end > 12 {
			b.WriteByte(s[i])
			i++
			continue
		}
		entity := s[i+1 : i+end]
		if decoded, ok := htmlEntity(entity); ok {
			b.WriteString(decoded)
			i += end + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func htmlEntity(name string) (string, bool) {
	switch name {
	case "amp":
		return "&", true
	case "lt":
		return "<", true
	case "gt":
		return ">", true
	case "quot":
		return "\"", true
	case "apos":
		return "'", true
	case "nbsp", "ensp", "emsp", "thinsp":
		return " ", true
	}
	if strings.HasPrefix(name, "#x") || strings.HasPrefix(name, "#X") {
		return "", false // 少见，交给原样保留，避免误解析
	}
	if strings.HasPrefix(name, "#") {
		var code int
		if _, err := fmt.Sscan(name[1:], &code); err == nil && code > 0 && code < 0x10FFFF {
			return string(rune(code)), true
		}
	}
	return "", false
}

// containsKeyword 判断是否包含某个词（不做命中次数统计）。
func containsKeyword(text, word string) bool {
	_, ok := indexKeyword(text, word, 0)
	return ok
}

// countKeyword 返回命中次数与首次命中位置。
func countKeyword(text, word string) (int, int) {
	count, first := 0, -1
	from := 0
	for {
		idx, ok := indexKeyword(text, word, from)
		if !ok {
			break
		}
		if first < 0 {
			first = idx
		}
		count++
		next := idx + len(word)
		if next <= from {
			next = from + 1
		}
		from = next
	}
	return count, first
}

// indexKeyword 大小写不敏感匹配；ASCII 词要求词边界。
// 词边界是为了避免 "error" 命中 "errors"、"504" 命中 "5040" 这类子串误报；
// 中文没有词边界概念，按原样子串匹配。
func indexKeyword(text, word string, from int) (int, bool) {
	if word == "" || from > len(text) {
		return 0, false
	}

	needBoundary := isASCIIWord(word)
	haystack := text
	needle := word
	if needBoundary {
		haystack = strings.ToLower(text)
		needle = strings.ToLower(word)
	}

	offset := 0
	if from > 0 && from <= len(haystack) {
		offset = from
	}

	for offset <= len(haystack) {
		// 每轮都按 offset 重新切片：offset 会随「边界不满足」右移，
		// 复用同一段 rest 会让算出的 idx 累加越界。
		rel := strings.Index(haystack[offset:], needle)
		if rel < 0 {
			return 0, false
		}
		idx := offset + rel
		if !needBoundary || boundaryOK(text, idx, len(word)) {
			return idx, true
		}
		offset = idx + 1
	}
	return 0, false
}

// isASCIIWord 判断是否为纯 ASCII 词（需要词边界）。
func isASCIIWord(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] > 0x7F {
			return false
		}
	}
	return true
}

func boundaryOK(text string, idx, n int) bool {
	if idx > 0 {
		c := text[idx-1]
		if isWordChar(c) {
			return false
		}
	}
	end := idx + n
	if end < len(text) {
		c := text[end]
		if isWordChar(c) {
			return false
		}
	}
	return true
}

func isWordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// snippetAt 取命中位置前后各 N 字的片段，压掉多余空白。
func snippetAt(text string, idx int, word string) string {
	const around = 40
	if idx < 0 {
		return ""
	}

	start := idx - around*3
	if start < 0 {
		start = 0
	}
	if start > 0 {
		// 避免从半个 UTF-8 字符开始
		for start < len(text) && !utf8.RuneStart(text[start]) {
			start++
		}
	}

	end := idx + len(word) + around*3
	if end > len(text) {
		end = len(text)
	}
	snippet := text[start:end]
	snippet = strings.Join(strings.Fields(snippet), " ")

	runes := []rune(snippet)
	if len(runes) > around*2+len([]rune(word)) {
		runes = runes[:around*2+len([]rune(word))]
	}
	return string(runes)
}
