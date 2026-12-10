package icp

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"website-monitor/master/entity"
)

const (
	icpTypeBeian   = "ICP备案"
	icpTypeLicense = "ICP许可证"
	icpTypePolice  = "公安备案"
)

// 省份简称字符集（需求给定），并补充 ICP 备案号里常见的古称/别名。
// 例：四川常用“川”，但不少站点写“蜀”；贵州写“黔”、云南写“滇”、陕西写“秦”、甘肃写“陇”。
// 只补充“前缀字符”，不影响号码本身的解析。
const provinceChars = "京津冀沪渝冀豫云辽黑湘皖鲁苏浙赣鄂桂甘晋陕吉闽贵粤川青藏琼宁新蒙港澳台" +
	"蜀黔滇秦陇"

var (
	// 省份前缀可选：写成“蜀ICP备…”或直接“ICP备…”都能命中，
	// 避免因为不认识的省份别名而整条漏掉。
	// 京ICP备12345678号(-1)
	reICPBeian = regexp.MustCompile(`(?:[` + provinceChars + `]\s*)?I\s*C\s*P\s*备\s*\d{8,10}\s*号(?:\s*-\s*\d+)?`)
	// 沪ICP证15000001号
	reICPLicense = regexp.MustCompile(`(?:[` + provinceChars + `]\s*)?I\s*C\s*P\s*证\s*\d{5,}\s*号`)
	// 京公网安备11010802030001号
	reICPPolice = regexp.MustCompile(`(?:[` + provinceChars + `]\s*)?公\s*网\s*安\s*备\s*\d{14}\s*号`)
	// 兜底：8-10 位数字 + 可选 -N（缺少 ICP 前缀时用上下文补全）
	reICPFallback = regexp.MustCompile(`\b\d{8,10}(?:-\d+)?\b`)

	// 联系方式/公司信息
	reEmail    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reMobile   = regexp.MustCompile(`\b(?:1[3-9]\d{9})\b`)
	reTollFree = regexp.MustCompile(`\b(?:400|800)[- ]?\d{3,5}[- ]?\d{3,6}\b`)
	reLandline = regexp.MustCompile(`\b0\d{2,3}[- ]\d{5,8}(?:[- ]\d{1,3})?\b`)
	reCompany  = regexp.MustCompile(`[\p{Han}A-Za-z0-9（）()·]{2,40}(?:有限责任公司|股份有限公司|有限公司|集团|研究院|设计院|事务所|工作室|中心|协会|学会)`)
	// 地址：省市前缀可选（“深圳市南山区…”这类不带“省”的写法很常见），但必须含街道/园区等关键词，
	// 避免把普通句子误判为地址；末尾容错 号/栋/楼/层/室。
	reAddress = regexp.MustCompile(`(?:[\p{Han}]{2,6}(?:省|自治区|特别行政区))?[\p{Han}]{2,8}(?:市|州|盟)[\p{Han}]{0,8}(?:区|县|旗)?[\p{Han}]{0,10}(?:路|街道|街|大道|巷|胡同|园区|科技园|工业园|生态园|大厦|广场|中心|花园|工业区|园)[\p{Han}0-9A-Za-z]{0,20}(?:号|栋|楼|层|室)?`)
	reContact = regexp.MustCompile(`(?:联系人|负责人|Contact\s*(?:Person)?)[:：\s]*([\p{Han}]{2,4}|[A-Za-z]{2,8})`)
	// 用于判断公司名是否紧邻备案号/版权声明（提升提取准确率）
	reICPNear = regexp.MustCompile(`I\s*C\s*P\s*备|公\s*网\s*安\s*备|I\s*C\s*P\s*证`)
)

// parseHTML 用 x/net/html 解析页面：返回整页文本、标题、footer 区域文本、备案链接容器文本与链接。
func parseHTML(body []byte) (text, title string, footers, linkTexts []string, link string) {
	reader, err := charset.NewReader(bytes.NewReader(body), "")
	if err != nil {
		reader = bytes.NewReader(body)
	}
	doc, err := html.Parse(reader)
	if err != nil {
		// 解析失败时退化为正则去标签，至少还能提取备案号
		raw := stripTags(string(body))
		return raw, "", nil, nil, ""
	}

	var titleNode *html.Node

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "noscript", "svg", "iframe":
				return
			case "title":
				titleNode = n
			}

			if isFooterLike(n) {
				footers = append(footers, textOf(n))
			}
			if isBeianAnchor(n) {
				if link == "" {
					link = hrefOf(n)
				}
				// 备案链接的父容器（通常是 footer 里的一行）比 <a> 本身信息更全（含公司名）
				scope := n
				for i := 0; i < 2 && scope.Parent != nil && scope.Parent.Type == html.ElementNode; i++ {
					parent := scope.Parent
					if strings.ToLower(parent.Data) == "footer" || isFooterLike(parent) {
						scope = parent
					}
					break
				}
				linkTexts = append(linkTexts, textOf(scope))
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	text = textOf(doc)
	if titleNode != nil {
		title = strings.TrimSpace(textOf(titleNode))
	}
	return text, title, footers, linkTexts, link
}

// isFooterLike 判断元素是否属于页脚/底部区域。
func isFooterLike(n *html.Node) bool {
	tag := strings.ToLower(n.Data)
	if tag == "footer" {
		return true
	}
	for _, attr := range n.Attr {
		key := strings.ToLower(attr.Key)
		if key != "class" && key != "id" {
			continue
		}
		v := strings.ToLower(attr.Val)
		for _, word := range []string{"footer", "bottom", "copyright", "icp", "beian", "record", "site-info", "siteinfo"} {
			if strings.Contains(v, word) {
				return true
			}
		}
	}
	return false
}

// isBeianAnchor 判断是否备案链接。
func isBeianAnchor(n *html.Node) bool {
	if strings.ToLower(n.Data) != "a" {
		return false
	}
	href := strings.ToLower(hrefOf(n))
	return strings.Contains(href, "beian.miit.gov.cn") || strings.Contains(href, "miit.gov.cn")
}

func hrefOf(n *html.Node) string {
	for _, attr := range n.Attr {
		if strings.EqualFold(attr.Key, "href") {
			return strings.TrimSpace(attr.Val)
		}
	}
	return ""
}

// textOf 递归取元素的可见文本（跳过 script/style 等）。
func textOf(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			sb.WriteString(node.Data)
			sb.WriteString(" ")
			return
		}
		if node.Type == html.ElementNode {
			switch strings.ToLower(node.Data) {
			case "script", "style", "noscript", "svg", "iframe":
				return
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return collapseSpace(sb.String())
}

// stripTags 去掉标签，用于 HTML 解析失败时兜底。
func stripTags(s string) string {
	var sb strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				sb.WriteRune(r)
			}
		}
	}
	return collapseSpace(sb.String())
}

// collapseSpace 合并空白字符。
func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// tailChars 取文本末尾 n 个字符（按 rune 计）。
func tailChars(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// findICP 在一个文本片段里找备案号，返回规范化后的命中。
func findICP(text string) []*entity.ICPMatch {
	normalized := normalizeText(text)
	out := make([]*entity.ICPMatch, 0)

	appendMatches := func(re *regexp.Regexp, typ string) {
		for _, raw := range re.FindAllString(normalized, -1) {
			number := normalizeICPNumber(raw)
			if number == "" {
				continue
			}
			out = append(out, &entity.ICPMatch{
				Number:  number,
				Type:    typ,
				Context: contextAround(normalized, raw, 40),
			})
		}
	}

	appendMatches(reICPBeian, icpTypeBeian)
	appendMatches(reICPLicense, icpTypeLicense)
	appendMatches(reICPPolice, icpTypePolice)

	// 兜底：只有数字+-N 时，尝试用附近省份字符补全
	if len(out) == 0 {
		for _, raw := range reICPFallback.FindAllString(normalized, -1) {
			if strings.Contains(raw, "-") {
				province := provinceNear(normalized, raw, 60)
				number := normalizeICPNumber(province + "ICP备" + raw)
				if number == "" {
					continue
				}
				out = append(out, &entity.ICPMatch{
					Number:  number,
					Type:    icpTypeBeian,
					Context: contextAround(normalized, raw, 40),
				})
			}
		}
	}
	// 附近找不到省份字符时，保留无前缀形式（仍可作为线索展示）
	return out
}

// normalizeText 全角转半角、去零宽/控制字符、压缩空白。
func normalizeText(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff':
			continue
		case r == '\u3000' || r == '\u00a0':
			sb.WriteRune(' ')
		case r >= '！' && r <= '～':
			// 全角 ASCII（U+FF01..U+FF5E）映射到半角
			sb.WriteRune(r - 0xFEE0)
		default:
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				continue
			}
			sb.WriteRune(r)
		}
	}
	return collapseSpace(sb.String())
}

// normalizeICPNumber 统一格式：省份+ICP备+数字+号+后缀；去掉空格，字母大写，补“号”。
func normalizeICPNumber(raw string) string {
	s := strings.ToUpper(normalizeText(raw))
	s = strings.ReplaceAll(s, " ", "")
	if s == "" {
		return ""
	}
	// 去掉常见的粘连字符
	s = strings.Trim(s, "：:，,。.;；()（）[]【】")

	switch {
	case strings.Contains(s, "公网安备"):
		idx := strings.Index(s, "公网安备")
		prefix := ""
		if idx > 0 {
			runes := []rune(s[:idx])
			if len(runes) > 0 && strings.ContainsRune(provinceChars, runes[0]) {
				prefix = string(runes[0])
			}
		}
		rest := s[idx:]
		if !strings.HasSuffix(rest, "号") {
			rest += "号"
		}
		return prefix + rest
	case strings.Contains(s, "ICP证"):
		idx := strings.Index(s, "ICP证")
		prefix := provincePrefixBefore(s[:idx])
		rest := s[idx:]
		if !strings.HasSuffix(rest, "号") {
			rest += "号"
		}
		return prefix + rest
	default:
		idx := strings.Index(s, "ICP备")
		var prefix string
		if idx >= 0 {
			prefix = provincePrefixBefore(s[:idx])
		}
		rest := s
		if idx >= 0 {
			rest = s[idx:]
		}
		if !strings.HasPrefix(rest, "ICP备") && startsWithDigits(rest) {
			rest = "ICP备" + rest
		}

		// 统一成“...号-1”的形式：后缀必须在“号”之后
		if dash := strings.Index(rest, "-"); dash > 0 {
			head, suffix := rest[:dash], rest[dash:]
			if !strings.HasSuffix(head, "号") {
				head += "号"
			}
			return prefix + head + suffix
		}
		if !strings.HasSuffix(rest, "号") {
			rest += "号"
		}
		return prefix + rest
	}
}

// provincePrefixBefore 从文本尾部提取省份简称（取最后一个合法字符）。
func provincePrefixBefore(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	for i := len(runes) - 1; i >= 0; i-- {
		if strings.ContainsRune(provinceChars, runes[i]) {
			return string(runes[i])
		}
		if !unicode.IsSpace(runes[i]) && !strings.ContainsRune("（）()[]【】:：,，", runes[i]) {
			break
		}
	}
	return ""
}

// provinceNear 在命中数字附近查找省份字符（向前搜索，跳过 ICP备 等前缀字符）。
func provinceNear(text, needle string, radius int) string {
	idx := strings.Index(text, needle)
	if idx < 0 {
		return ""
	}
	start := idx - radius
	if start < 0 {
		start = 0
	}
	runes := []rune(text[start:idx])
	for i := len(runes) - 1; i >= 0; i-- {
		if strings.ContainsRune(provinceChars, runes[i]) {
			return string(runes[i])
		}
	}
	return ""
}

func startsWithDigits(s string) bool {
	if s == "" {
		return false
	}
	return s[0] >= '0' && s[0] <= '9'
}

// contextAround 截取命中位置前后文本作为证据。
func contextAround(text, needle string, radius int) string {
	idx := strings.Index(text, needle)
	if idx < 0 {
		return ""
	}
	start := idx - radius
	if start < 0 {
		start = 0
	}
	end := idx + len(needle) + radius
	if end > len(text) {
		end = len(text)
	}
	return strings.TrimSpace(text[start:end])
}

// pickBestICP 选出最完整的一条：ICP备案优先，其次许可证，最后公安备案；
// 同类型里带 -N 后缀（更完整）优先，再看命中位置置信度与号码长度。
func pickBestICP(list []*entity.ICPMatch) *entity.ICPMatch {
	var best *entity.ICPMatch
	rank := func(m *entity.ICPMatch) int {
		score := 0
		switch m.Type {
		case icpTypeBeian:
			score += 60
		case icpTypeLicense:
			score += 40
		case icpTypePolice:
			score += 10
		}
		if strings.Contains(m.Number, "号-") {
			score += 30
		}
		score += m.Confidence / 5
		// 号码长度只做很小的加权，避免“公安备案号更长”反而胜出
		lenRunes := len([]rune(m.Number))
		if lenRunes > 10 {
			lenRunes = 10
		}
		score += lenRunes
		return score
	}
	for _, m := range list {
		if m == nil || m.Number == "" {
			continue
		}
		if best == nil || rank(m) > rank(best) {
			best = m
		}
	}
	return best
}

// findMatch 按类型+号码（忽略后缀差异）查找已有命中。
// 页面里可能同时出现「京ICP备12345678号」与「京ICP备12345678号-1」，视为同一个备案号。
func findMatch(list []*entity.ICPMatch, typ, number string) *entity.ICPMatch {
	base := stripSuffix(number)
	for _, m := range list {
		if m.Type != typ {
			continue
		}
		if m.Number == number || stripSuffix(m.Number) == base {
			return m
		}
	}
	return nil
}

// stripSuffix 去掉 -N 后缀，用于判断是否同一备案主号。
func stripSuffix(number string) string {
	if idx := strings.Index(number, "号-"); idx >= 0 {
		return number[:idx+len("号")]
	}
	return number
}

// companyNear 从命中上下文里提取公司名。
func companyNear(list []*entity.ICPMatch, m *entity.ICPMatch) string {
	if m == nil {
		return ""
	}
	if c := extractCompany(m.Context); c != "" {
		return c
	}
	for _, item := range list {
		if item.Context == "" {
			continue
		}
		if c := extractCompany(item.Context); c != "" {
			return c
		}
	}
	return ""
}

// extractContact 从文本里提取联系方式与地址。
func extractContact(text string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(text) == "" {
		return out
	}

	if v := firstMatch(reEmail, text); v != "" && !strings.HasPrefix(strings.ToLower(v), "http") {
		out["email"] = v
	}
	phone := firstMatch(reTollFree, text)
	if phone == "" {
		phone = firstMatch(reLandline, text)
	}
	if phone == "" {
		phone = firstMatch(reMobile, text)
	}
	if phone != "" {
		out["phone"] = collapseSpace(phone)
	}
	if v := findAddress(text); v != "" {
		out["address"] = v
	}
	if v := findContactPerson(text); v != "" {
		out["contact"] = v
	}
	if v := extractCompany(text); v != "" {
		out["company"] = v
	}
	return out
}

// mergeContact 合并联系方式；已有值不覆盖（footer 先于整页）。
func mergeContact(info *entity.ICPInfo, values map[string]string) {
	if info == nil || len(values) == 0 {
		return
	}
	if info.Phone == "" {
		info.Phone = values["phone"]
	}
	if info.Email == "" {
		info.Email = values["email"]
	}
	if info.Address == "" {
		info.Address = values["address"]
	}
	if info.Contact == "" {
		info.Contact = values["contact"]
	}
	if info.Company == "" {
		info.Company = values["company"]
	}
}

// extractCompany 提取最适合作为“主办单位”的公司名。
// 页面里经常同时出现客户 logo 墙（绿联、京东方…）、分支“深圳运营中心”等干扰项，
// 因此按「后缀权重 + 是否紧邻版权声明/备案号 + 名称长度」综合打分，取最高分。
func extractCompany(text string) string {
	locs := reCompany.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return ""
	}

	best, bestScore := "", -1<<30
	for _, loc := range locs {
		name := cleanCompanyName(text[loc[0]:loc[1]])
		if name == "" {
			continue
		}
		score := companyScore(name, text, loc[0], loc[1])
		if score > bestScore {
			best, bestScore = name, score
		}
	}
	return best
}

// cleanCompanyName 去掉粘连的前后缀字符。
func cleanCompanyName(raw string) string {
	c := strings.TrimSpace(raw)
	c = strings.Trim(c, "©®™|-_·,，。:：()（）[]【】/\\ ")
	for _, prefix := range []string{"版权所有", "版权", "公司名称"} {
		c = strings.TrimPrefix(c, prefix)
	}
	c = strings.Trim(c, "：: ")
	if len([]rune(c)) < 4 {
		return ""
	}
	// 过于泛化的词不作为公司名
	for _, bad := range []string{"网站", "服务", "我们的"} {
		if strings.HasPrefix(c, bad) {
			return ""
		}
	}
	return c
}

// companyScore 给候选公司名打分。
func companyScore(name, text string, start, end int) int {
	runes := []rune(name)
	score := 0

	switch {
	case strings.Contains(name, "有限责任公司"), strings.Contains(name, "股份有限公司"), strings.Contains(name, "有限公司"):
		score += 60
	case strings.Contains(name, "集团"):
		score += 35
	case strings.Contains(name, "研究院"), strings.Contains(name, "设计院"),
		strings.Contains(name, "事务所"), strings.Contains(name, "工作室"),
		strings.Contains(name, "协会"), strings.Contains(name, "学会"):
		score += 25
	default:
		// “XX中心”这类多半是分支/园区名，降权
		score -= 25
	}

	// 名称长度轻微加权（真实公司名一般 8-20 字）
	lenScore := len(runes)
	if lenScore > 20 {
		lenScore = 20
	}
	score += lenScore

	// 上下文：前面紧跟“版权所有/©”，或附近有备案号，最可能是主办单位
	before := windowBefore(text, start, 24)
	if strings.Contains(before, "版权") {
		score += 35
	}
	if strings.Contains(before, "©") {
		score += 15
	}
	around := sliceWindow(text, start, end, 120)
	if reICPNear.MatchString(around) {
		score += 45
	}
	return score
}

// windowBefore 返回 start 之前最多 n 字节的文本。
func windowBefore(text string, start, n int) string {
	if start <= 0 {
		return ""
	}
	s := start - n
	if s < 0 {
		s = 0
	}
	return text[s:start]
}

// sliceWindow 返回 [start-n, end+n] 的文本窗口。
func sliceWindow(text string, start, end, n int) string {
	s := start - n
	if s < 0 {
		s = 0
	}
	e := end + n
	if e > len(text) {
		e = len(text)
	}
	return text[s:e]
}

// findAddress 提取公司地址：优先“公司地址/地址：xxx”，并能带出多个分支地址（用“；”连接）。
func findAddress(text string) string {
	for _, label := range []string{"公司地址", "联系地址", "办公地址", "地址", "Address"} {
		idx := strings.Index(text, label)
		if idx < 0 {
			continue
		}
		rest := strings.TrimLeft(text[idx+len(label):], "：: ")
		// 先按结构化地址抽取多个分支，最多 3 个（页脚常重复整块内容，需要去重）
		if addrs := reAddress.FindAllString(rest, 8); len(addrs) > 0 {
			parts := make([]string, 0, 3)
			for _, a := range addrs {
				v := strings.TrimSpace(a)
				if v == "" || len([]rune(v)) < 8 || containsString(parts, v) {
					continue
				}
				parts = append(parts, v)
				if len(parts) == 3 {
					break
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "；")
			}
		}
		if v := cutAt(rest, 60); v != "" && len([]rune(v)) >= 6 {
			return v
		}
	}
	if v := reAddress.FindString(text); v != "" {
		return strings.TrimSpace(v)
	}
	return ""
}

// cutAt 截取到第一个句末标点或长度上限。
func cutAt(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	out := make([]rune, 0, max)
	for i, r := range runes {
		if i >= max {
			break
		}
		if strings.ContainsRune("。；;，,\n|", r) && i > 4 {
			break
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}

// containsString 判断切片里是否已有该字符串。
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// findContactPerson 提取联系人。
func findContactPerson(text string) string {
	if m := reContact.FindStringSubmatch(text); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// firstMatch 返回第一个子匹配。
func firstMatch(re *regexp.Regexp, text string) string {
	if m := re.FindString(text); m != "" {
		return m
	}
	return ""
}
