package routers

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// tool.js 里每个块（computed / methods）的文本范围。
type jsBlock struct{ name, body string }

// splitVueBlocks 粗切 Vue 选项对象里的 computed / methods 两个块。
// 只要够用来判断「某个名字定义在哪个块」，不追求完整解析 JS。
func splitVueBlocks(src string) (computed string, methods string) {
	idxComputed := strings.Index(src, "computed: {")
	idxMethods := strings.Index(src, "methods: {")
	if idxComputed < 0 || idxMethods < 0 || idxMethods < idxComputed {
		return "", ""
	}
	// computed 到 methods 之间就是 computed 块；methods 取到文件末尾（methods 是最后一个选项块）
	return src[idxComputed:idxMethods], src[idxMethods:]
}

// 模板里「按计算属性裸用」的写法：{{ name }}、v-if="name"、v-for="x in name"。
var (
	reInterp  = regexp.MustCompile(`\{\{\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\}\}`)
	reVIf     = regexp.MustCompile(`v-(?:if|else-if)="([a-zA-Z_][a-zA-Z0-9_]*)"`)
	reVForIn  = regexp.MustCompile(`v-for="[^"]*\bin\s+([a-zA-Z_][a-zA-Z0-9_]*)"`)
	reDefined = regexp.MustCompile(`(?m)^\s{8}([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*function`)
	// computed 里的两种写法：`name: function () {` 与 `name() {`
	reComputedFn  = regexp.MustCompile(`(?m)^\s{8}([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*function`)
	reComputedFn2 = regexp.MustCompile(`(?m)^\s{8}([a-zA-Z_][a-zA-Z0-9_]*)\s*\([^)]*\)\s*\{`)
	// 模板里带括号调用的名字（当方法用）
	reInvoked = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)\s*\(`)
)

// 模板把名字当计算属性用（不带括号），JS 里就必须定义在 computed，
// 否则 Vue 拿到的是函数对象：`{{ name }}` 会渲染成 "function () { [native code] }"，
// checkComputedUsage 检查「模板当计算属性裸用」的名字有没有被定义到 methods。
// 抽成纯函数，方便用合成数据验证守卫本身有效。
func checkComputedUsage(htmlSrc, jsSrc string) []string {
	computedBlock, methodsBlock := splitVueBlocks(jsSrc)
	if computedBlock == "" || methodsBlock == "" {
		return []string{"没能切出 computed / methods 块"}
	}

	names := map[string]bool{}
	collect := func(re *regexp.Regexp) {
		for _, m := range re.FindAllStringSubmatch(htmlSrc, -1) {
			if len(m) > 1 && m[1] != "" {
				names[m[1]] = true
			}
		}
	}
	collect(reInterp)
	collect(reVIf)
	collect(reVForIn)

	methodNames := map[string]bool{}
	for _, m := range reDefined.FindAllStringSubmatch(methodsBlock, -1) {
		if len(m) > 1 && m[1] != "" {
			methodNames[m[1]] = true
		}
	}

	computedNames := map[string]bool{}
	for _, re := range []*regexp.Regexp{reComputedFn, reComputedFn2} {
		for _, m := range re.FindAllStringSubmatch(computedBlock, -1) {
			if len(m) > 1 && m[1] != "" {
				computedNames[m[1]] = true
			}
		}
	}

	builtin := map[string]bool{
		"true": true, "false": true, "null": true, "undefined": true,
	}

	problems := make([]string, 0, 8)
	// 方向一：模板裸用（当计算属性），却定义在 methods → 渲染成函数体、.length=0、表格不显示
	for name := range names {
		if builtin[name] {
			continue
		}
		if methodNames[name] && !computedNames[name] {
			problems = append(problems, name+"（模板当计算属性用，但定义在 methods）")
		}
	}

	// 方向二：模板带括号调用（当方法），却定义在 computed → 运行时报
	// "xxx is not a function"，整页白屏。这正是改动时最容易踩的反向错误。
	for _, m := range reInvoked.FindAllStringSubmatch(htmlSrc, -1) {
		name := m[1]
		if builtin[name] {
			continue
		}
		if computedNames[name] {
			problems = append(problems, name+"（模板带括号调用，但定义在 computed，会报 not a function）")
		}
	}
	return problems
}

// `.length` 恒等于形参个数（0），v-if/v-for 直接失效——表格永远不显示。
func TestToolTemplateComputedNamesAreComputed(t *testing.T) {
	htmlBody, err := os.ReadFile("../views/page/tool.html")
	if err != nil {
		t.Fatalf("读取 tool.html 失败: %v", err)
	}
	jsBody, err := os.ReadFile("../static/js/tool.js")
	if err != nil {
		t.Fatalf("读取 tool.js 失败: %v", err)
	}

	if problems := checkComputedUsage(string(htmlBody), string(jsBody)); len(problems) > 0 {
		t.Errorf("模板把这些名字当计算属性用（不带括号），但它们定义在 methods 里："+
			"会渲染成函数体、.length 为 0、v-if/v-for 失效，请移到 computed：%v", problems)
	}

	// 反向保护：结果列表相关的名字必须在 computed 里
	computedBlock, methodsBlock := splitVueBlocks(string(jsBody))
	if computedBlock == "" || methodsBlock == "" {
		t.Fatal("没能切出 computed / methods 块，检查 tool.js 结构是否变化")
	}
	for _, name := range []string{"icmpHosts", "icmpSummary", "icmpAllFailedReason", "wwwServices", "wwwSummary"} {
		// 两种写法：`name: function () {` 与 `name() {`
		hasFnStyle := regexp.MustCompile(`(?m)^\s{8}` + name + `\s*:\s*function`).MatchString(computedBlock)
		hasShortStyle := regexp.MustCompile(`(?m)^\s{8}` + name + `\s*\(`).MatchString(computedBlock)
		if !hasFnStyle && !hasShortStyle {
			t.Errorf("%q 必须在 computed 里（模板按计算属性使用）", name)
		}
		if regexp.MustCompile(`(?m)^\s{8}` + name + `\s*:\s*function`).MatchString(methodsBlock) {
			t.Errorf("%q 不应同时定义在 methods 里", name)
		}
	}
}

// 用合成数据验证守卫本身有效：把模板裸用的名字放回 methods，必须被查出来。
func TestComputedGuardDetectsMethodsMisuse(t *testing.T) {
	html := `
<div>
  <span>{{ summary }}</span>
  <span>{{ hosts.length }}</span>
  <div v-if="hosts.length">
    <span v-for="h in hosts" :key="h">{{ h }}</span>
  </div>
</div>`
	// 故意把 hosts / summary 写在 methods 里
	bad := `
const app = {
    computed: {
        current() {
            return {};
        },
    },
    methods: {
        hosts: function () {
            return [];
        },
        summary: function () {
            return "";
        },
    },
};
`
	if problems := checkComputedUsage(html, bad); len(problems) != 2 {
		t.Fatalf("守卫应查出 hosts 与 summary 两个问题，实际: %v", problems)
	}

	// 正确写法（放在 computed）不应报问题
	good := `
const app = {
    computed: {
        hosts() {
            return [];
        },
        summary: function () {
            return "";
        },
    },
    methods: {},
};
`
	if problems := checkComputedUsage(html, good); len(problems) != 0 {
		t.Fatalf("正确写法不应报问题，实际: %v", problems)
	}

	// 方向二的合成用例：模板带括号调用，名字却定义在 computed →
	// 运行时 "xxx is not a function" 导致整页白屏。
	htmlCall := `
<div>
  <div v-if="reason">x</div>
  <span>{{ reason() }}</span>
  <span>{{ ok() }}</span>
</div>`
	js := `
const app = {
    computed: {
        reason: function () {
            return "";
        },
    },
    methods: {
        ok: function () {
            return 1;
        },
    },
};
`
	problems := checkComputedUsage(htmlCall, js)
	if len(problems) != 1 {
		t.Fatalf("应只查出 reason 一个反向问题，实际: %v", problems)
	}
	if !strings.Contains(problems[0], "not a function") {
		t.Fatalf("问题描述应点明会报 not a function: %v", problems[0])
	}
}

// 页面模板与 JS 文件的对应关系（在线工具页之外，其它页面同样可能出现
// 「计算属性当方法调 / 方法当计算属性用」这类错误）。
var pageJSMap = map[string]string{
	"home.html":             "home.js",
	"sites.html":            "sites.js",
	"alert.html":            "alert.js",
	"monitor.html":          "monitor.js",
	"requester.html":        "requester.js",
	"test_api.html":         "testAPI.js",
	"test_stress.html":      "testStress.js",
	"test_penetration.html": "testPenetration.js",
	"test_cc.html":          "testCC.js",
	"tool.html":             "tool.js",
	"subdomain.html":        "subdomain.js",
	"nmap.html":             "nmap.js",
	"instructions.html":     "instructions.js",
	"operation.html":        "operation.js",
}

// 所有页面都检查一遍：模板用裸名字就必须在 computed，带括号调用就必须在 methods。
func TestAllPageTemplatesUseComputedCorrectly(t *testing.T) {
	for page, jsFile := range pageJSMap {
		htmlBody, err := os.ReadFile("../views/page/" + page)
		if err != nil {
			t.Errorf("读取 %s 失败: %v", page, err)
			continue
		}
		jsBody, err := os.ReadFile("../static/js/" + jsFile)
		if err != nil {
			t.Errorf("读取 %s 失败: %v", jsFile, err)
			continue
		}

		// 只有同时存在 computed / methods 的组件才能做这项检查
		if _, m := splitVueBlocks(string(jsBody)); m == "" {
			continue
		}

		if problems := checkComputedUsage(string(htmlBody), string(jsBody)); len(problems) > 0 {
			t.Errorf("%s ↔ %s 存在计算属性/方法误用：%v", page, jsFile, problems)
		}
	}
}
