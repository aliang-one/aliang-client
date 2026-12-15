package services

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"aliang.one/nursorgate/app"
)

// ---------------------------------------------------------------------------
// 第 1 项:形态
// ---------------------------------------------------------------------------

// 形态守护(spec §5.5 第 1 项):跳过点文件后嵌入集只含 .md、源文件无 BOM、
// 每个产品 .md 被判定函数认出产品标记、不超过 500 行、路径深度不超过两层;
// aliang-* 技能的 SKILL.md 存在且 frontmatter 合规(name 等于目录名、description
// 单行且 20–300 个 rune、不含 ASCII 冒号加空格)。
func TestProductSkillsShapeDrift(t *testing.T) {
	tempDir := t.TempDir()
	all := productDriftFiles(t, "")
	for _, f := range all {
		for _, p := range productDriftMarkdownProblems(f.rel, f.data) {
			t.Errorf("%s/%s: %s", f.skill, f.rel, p)
		}
	}
	files := productDriftFiles(t, "aliang-")
	if len(files) == 0 {
		t.Log("嵌入集里尚无 aliang-* 技能(内容任务未开始);必备集合由 TestProductSkillsRequiredSetPresent 把关")
		return
	}
	bySkill := map[string][]productDriftFile{}
	for _, f := range files {
		bySkill[f.skill] = append(bySkill[f.skill], f)
	}
	for skill, skillFiles := range bySkill {
		found := false
		for _, f := range skillFiles {
			if f.rel != productSkillEntryName {
				continue
			}
			found = true
			for _, p := range productDriftEntryProblems(skill, f.data, tempDir) {
				t.Errorf("%s/SKILL.md: %s", skill, p)
			}
		}
		if !found {
			t.Errorf("技能 %s 缺 SKILL.md", skill)
		}
	}
}

// 形态规则的反例(spec §8:每项都要有失败一面的用例)。规则函数对坏输入必须
// 报出对应问题,否则上面的真扫描等于没扫。
func TestProductSkillsShapeRulesRejectBadInput(t *testing.T) {
	tempDir := t.TempDir()
	longDesc := "一段足够长的用于测试的描述文本,超过二十个字符。"
	goodEntry := "---\nname: aliang-x\ndescription: " + longDesc + "\n---\n" + productMarkerLine + "\n正文\n"
	if got := productDriftMarkdownProblems(productSkillEntryName, []byte(goodEntry)); len(got) != 0 {
		t.Fatalf("合规的 SKILL.md 不应报问题: %v", got)
	}
	if got := productDriftEntryProblems("aliang-x", []byte(goodEntry), tempDir); len(got) != 0 {
		t.Fatalf("合规的 frontmatter 不应报问题: %v", got)
	}

	cases := []struct {
		name    string
		rel     string
		content string
		wantSub string
	}{
		{"description 是块标量", productSkillEntryName, "---\nname: aliang-x\ndescription: >\n  被写成块标量的一段很长的描述文本\n---\n" + productMarkerLine + "\n", "description"},
		{"description 过短", productSkillEntryName, "---\nname: aliang-x\ndescription: 太短\n---\n" + productMarkerLine + "\n", "description"},
		{"description 超过 300 rune", productSkillEntryName, "---\nname: aliang-x\ndescription: " + strings.Repeat("描", 301) + "\n---\n" + productMarkerLine + "\n", "description"},
		{"description 含冒号加空格", productSkillEntryName, "---\nname: aliang-x\ndescription: 带: 冒号的一段足够长的描述文本。\n---\n" + productMarkerLine + "\n", "冒号加空格"},
		{"name 与目录名不符", productSkillEntryName, "---\nname: other\ndescription: " + longDesc + "\n---\n" + productMarkerLine + "\n", "name="},
		{"产品标记缺失", productSkillEntryName, "---\nname: aliang-x\ndescription: " + longDesc + "\n---\n正文\n", "产品标记"},
		{"产品标记位置错误(在 frontmatter 之前)", productSkillEntryName, productMarkerLine + "\n---\nname: aliang-x\ndescription: " + longDesc + "\n---\n", "产品标记"},
		{"参考文件首行不是标记", "reference/x.md", "# 标题\n" + productMarkerLine + "\n", "产品标记"},
		{"源文件带 BOM", "reference/x.md", "\uFEFF" + productMarkerLine + "\n", "BOM"},
		{"嵌入集含非 .md", "reference/x.txt", productMarkerLine + "\n", ".md"},
		{"路径过深", "reference/deep/x.md", productMarkerLine + "\n", "过深"},
		{"超过 500 行", "reference/x.md", productMarkerLine + "\n" + strings.Repeat("行\n", 501), "500"},
	}
	for _, c := range cases {
		problems := productDriftMarkdownProblems(c.rel, []byte(c.content))
		if c.rel == productSkillEntryName {
			problems = append(problems, productDriftEntryProblems("aliang-x", []byte(c.content), tempDir)...)
		}
		if !productDriftAnyContains(problems, c.wantSub) {
			t.Errorf("%s: 期望报出含 %q 的问题, got %v", c.name, c.wantSub, problems)
		}
	}
}

// 判定函数按文件角色各测正反两例(防新写的夹具把标记位置写错却测不出)。
func TestProductSkillsMarkerFixturesHold(t *testing.T) {
	var entryPos, entryNeg, refPos, refNeg int
	for _, c := range productMarkerFixtures {
		switch {
		case c.isSkillEntry && c.want:
			entryPos++
		case c.isSkillEntry && !c.want:
			entryNeg++
		case !c.isSkillEntry && c.want:
			refPos++
		default:
			refNeg++
		}
	}
	if entryPos == 0 || entryNeg == 0 || refPos == 0 || refNeg == 0 {
		t.Fatalf("判定函数夹具必须每个角色都有正反两例: entry=%d/%d ref=%d/%d", entryPos, entryNeg, refPos, refNeg)
	}
}

// ---------------------------------------------------------------------------
// 第 2 项:路由
// ---------------------------------------------------------------------------

func TestProductDriftNormalizePath(t *testing.T) {
	cases := map[string]string{
		"/api/agent/mcp/servers/<name>":       "/api/agent/mcp/servers/*",
		"/api/agent/mcp/servers/{name}":       "/api/agent/mcp/servers/*",
		"/api/agent/session?id=<id>&limit=50": "/api/agent/session",
		"/api/logs?limit=500#frag":            "/api/logs",
		"/assist/service/...":                 "/assist/service",
		"/assist/service/…":                   "/assist/service",
		"/api/logs/":                          "/api/logs",
	}
	for in, want := range cases {
		if got := productDriftNormalizePath(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProductDriftPatternMatches(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/api/agent/mcp/servers/{name}", "/api/agent/mcp/servers/*", true},
		{"/api/agent/mcp/servers/{name}", "/api/agent/mcp/servers", false},
		{"/api/agent/mcp/servers/{name}", "/api/agent/mcp/servers/*/extra", false},
		{"/api/agent/memory/{id}", "/api/agent/memory/projects", true},
		{"/api/agent/memory", "/api/agent/memory", true},
		{"/api/logs", "/api/logs/level", false},
		{"/assist/service/", "/assist/service", true},
		{"/assist/service/", "/assist/service/x/y", true},
		{"/assist/service/", "/assist/other", false},
		{"/mcp/aliang/", "/mcp/aliang", true},
	}
	for _, c := range cases {
		if got := productDriftPatternMatches(c.pattern, c.path); got != c.want {
			t.Errorf("match(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

// 路由表抽取的防呆:正则抓空、漏掉方法前缀都会让真扫描静默变绿,这里钉锚点。
func TestProductDriftRouteTablesExtracted(t *testing.T) {
	core := productDriftCoreRoutes(t)
	runtime := productDriftRuntimeRoutes(t)
	if len(core) < 100 || len(runtime) < 50 {
		t.Fatalf("路由表抽取疑似失效: core=%d runtime=%d", len(core), len(runtime))
	}
	for name, table := range map[string][]productDriftRoute{"core": core, "runtime": runtime} {
		if !productDriftTableHas(table, "/api/agent/mcp/servers/{name}", "PUT") || !productDriftTableHas(table, "/api/listeners/{id}", "PATCH") {
			t.Errorf("%s 表缺带方法前缀的锚点路由(方法前缀剥离或方法枚举失效)", name)
		}
	}
	// core 的 register 调用都带方法列表:方法可以全量核对。
	for _, r := range core {
		if len(r.methods) == 0 {
			t.Errorf("core 路由 %s 没抽到方法列表(正则失效,或新增了无方法的注册)", r.pattern)
		}
	}
	// runtime 两种写法并存:带方法前缀的核对方法,不带的(method 在 handler 内判断)不核对。
	prefixed, bare := 0, 0
	for _, r := range runtime {
		if len(r.methods) > 0 {
			prefixed++
		} else {
			bare++
		}
	}
	if prefixed == 0 || bare == 0 {
		t.Fatalf("runtime 表应同时有带方法前缀与不带前缀的路由: prefixed=%d bare=%d", prefixed, bare)
	}
}

// 从原始反引号 Markdown 字符串走一遍 productDriftNotations 正则抽取(而不只是手构 struct),
// 钉住 §5.6 写法、localhost/查询串/片段、省略号、无端口写法,以及裸 URL 与外部主机不被误收。
func TestProductDriftNotationsExtraction(t *testing.T) {
	doc := strings.Join([]string{
		"注册用 `PUT http://127.0.0.1:56433/api/agent/mcp/servers/<name>`。",
		"查日志 `GET http://localhost:56431/api/logs?limit=500#top`。",
		"媒体面 `POST http://127.0.0.1:56433/assist/service/...`。",
		"透传写法 `GET /api/agent/sessions`。",
		"裸 URL 不计: curl http://127.0.0.1:56433/api/agent/mcp",
		"外部主机不计: `GET https://example.com/api/agent/mcp`",
	}, "\n")
	got := productDriftNotations(doc)
	want := []productDriftRouteRef{
		{method: "PUT", port: "56433", path: "/api/agent/mcp/servers/*"},
		{method: "GET", port: "56431", path: "/api/logs"},
		{method: "POST", port: "56433", path: "/assist/service"},
		{method: "GET", port: "", path: "/api/agent/sessions"},
	}
	if len(got) != len(want) {
		t.Fatalf("抽取数量 = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 条 = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// 判定的正反两面(spec §8):端口声明与路由表不匹配、方法不匹配、子树 pattern
// 与省略号写法、两表的方法前缀、不带前缀两表取其一。
func TestProductDriftCheckRefVerdicts(t *testing.T) {
	core := []productDriftRoute{
		{pattern: "/api/agent/mcp", methods: []string{"GET"}},
		{pattern: "/api/agent/mcp/servers/{name}", methods: []string{"PUT", "DELETE"}},
		{pattern: "/assist/service/", methods: []string{"GET", "POST"}},
	}
	runtime := []productDriftRoute{
		{pattern: "/api/agent/mcp"},
		{pattern: "/api/agent/mcp/servers/{name}", methods: []string{"PUT", "DELETE"}},
		{pattern: "/assist/service/"},
	}
	cases := []struct {
		name string
		ref  productDriftRouteRef
		want bool
	}{
		{"§5.6 的写法被识别", productDriftRouteRef{"PUT", "56433", "/api/agent/mcp/servers/*"}, true},
		{"端口声明与路由表不匹配(runtime 无该路由)", productDriftRouteRef{"GET", "56433", "/api/logs"}, false},
		{"端口声明与路由表不匹配(core 无该路由)", productDriftRouteRef{"PUT", "56431", "/api/nope"}, false},
		{"方法不匹配", productDriftRouteRef{"POST", "56431", "/api/agent/mcp"}, false},
		{"方法匹配", productDriftRouteRef{"GET", "56431", "/api/agent/mcp"}, true},
		{"runtime 不带方法前缀的路由不核对方法", productDriftRouteRef{"PATCH", "56433", "/api/agent/mcp"}, true},
		{"runtime 带方法前缀的路由核对方法", productDriftRouteRef{"PATCH", "56433", "/api/agent/mcp/servers/*"}, false},
		{"子树 pattern 加省略号写法", productDriftRouteRef{"POST", "56433", "/assist/service"}, true},
		{"不带前缀两表取其一", productDriftRouteRef{"GET", "", "/api/agent/mcp"}, true},
		{"不带前缀两表都没有", productDriftRouteRef{"GET", "", "/api/nope"}, false},
		{"声明其它端口", productDriftRouteRef{"GET", "9999", "/api/agent/mcp"}, false},
	}
	for _, c := range cases {
		if err := productDriftResolveRef(c.ref, core, runtime); (err == nil) != c.want {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.want)
		}
	}
}

// 真扫描:aliang-* 技能全部 .md 里的规范记法都要能在路由表里落位;引用了本机接口
// (出现 56431 / 56433)的文件至少要有一处规范记法(spec §5.1 写作规范)。其它主机
// 的 URL 与围栏代码块里的裸 URL 不在守护范围内。
func TestProductSkillsRouteNotationsResolve(t *testing.T) {
	files := productDriftFiles(t, "aliang-")
	if len(files) == 0 {
		t.Log("嵌入集里尚无 aliang-* 技能(内容任务未开始);必备集合由 TestProductSkillsRequiredSetPresent 把关")
		return
	}
	core, runtime := productDriftCoreRoutes(t), productDriftRuntimeRoutes(t)
	notations := 0
	for _, f := range files {
		text := string(f.data)
		refs := productDriftNotations(text)
		if len(refs) == 0 && (strings.Contains(text, "56431") || strings.Contains(text, "56433")) {
			t.Errorf("%s/%s: 引用了本机接口却没有一处规范记法(反引号内的 METHOD URL)", f.skill, f.rel)
			continue
		}
		for _, ref := range refs {
			notations++
			if err := productDriftResolveRef(ref, core, runtime); err != nil {
				t.Errorf("%s/%s: %s %s%s -> %v", f.skill, f.rel, ref.method, ref.port, ref.path, err)
			}
		}
	}
	if notations == 0 {
		t.Fatal("aliang-* 技能里一条规范记法都没提取到")
	}
}

// ---------------------------------------------------------------------------
// 第 3 项:索引与体积
// ---------------------------------------------------------------------------

// 用嵌入内容实际产出的托管块不超过 3 KiB,索引含全部产品技能;身份块不超过
// 1200 个 rune。体积断言用固定的 home 路径(Windows 的现实长度),不依赖本机。
func TestProductSkillsIndexAndSizeBudget(t *testing.T) {
	skills, warnings, err := loadProductSkills(app.ProductSkillsFS)
	if err != nil {
		t.Fatalf("loadProductSkills: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("嵌入集形态告警: %v", warnings)
	}
	if len(skills) == 0 {
		t.Fatal("嵌入集里没有任何产品技能")
	}
	for _, p := range productDriftIndexAndSizeProblems(productCodexDocsFixedHome, skills, productKnowledgeIdentityPrompt()) {
		t.Error(p)
	}
}

// 第 3 项(索引完整性与体积预算)的失败态断言(spec §8:三项均须有通过与失败两面)。
func TestProductSkillsIndexAndSizeRulesRejectBadInput(t *testing.T) {
	goodSkills := []productSkill{{dir: "aliang-mcp", description: "在本 agent 上安装与管理 MCP 服务器。"}}
	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, goodSkills, productKnowledgeIdentityPrompt()); len(got) != 0 {
		t.Fatalf("合规输入不应报问题: %v", got)
	}

	many := make([]productSkill, 40)
	for i := range many {
		many[i] = productSkill{dir: fmt.Sprintf("aliang-extra-%02d", i), description: strings.Repeat("描", 40)}
	}
	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, many, productKnowledgeIdentityPrompt()); !productDriftAnyContains(got, "超过上限") {
		t.Errorf("托管块超 3 KiB 应报超限, got %v", got)
	}

	missingName := []productSkill{{dir: "", description: "被跳过的空名技能"}}
	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, missingName, productKnowledgeIdentityPrompt()); !productDriftAnyContains(got, "索引缺") {
		t.Errorf("索引缺技能条目应报错, got %v", got)
	}

	oversizedIdentity := strings.Repeat("a", productKnowledgeIdentityPromptMaxRunes+1)
	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, goodSkills, oversizedIdentity); !productDriftAnyContains(got, "身份块") {
		t.Errorf("身份块超 %d rune 应报超限, got %v", productKnowledgeIdentityPromptMaxRunes, got)
	}
}

// ---------------------------------------------------------------------------
// 共用:遍历嵌入集里的产品 .md
// ---------------------------------------------------------------------------

type productDriftFile struct {
	skill string // 顶层目录名
	rel   string // 相对技能目录
	data  []byte
}

// productDriftFiles 遍历嵌入集(与安装器同一个跳点文件的规则);prefix 非空时
// 只取目录名带该前缀的技能。
func productDriftFiles(t *testing.T, prefix string) []productDriftFile {
	t.Helper()
	var out []productDriftFile
	err := fs.WalkDir(app.ProductSkillsFS, productSkillsEmbedRoot, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel := strings.TrimPrefix(p, productSkillsEmbedRoot+"/")
		if p != productSkillsEmbedRoot && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		skill := strings.SplitN(rel, "/", 2)[0]
		if prefix != "" && !strings.HasPrefix(skill, prefix) {
			return nil
		}
		data, rerr := fs.ReadFile(app.ProductSkillsFS, p)
		if rerr != nil {
			return rerr
		}
		out = append(out, productDriftFile{skill: skill, rel: strings.TrimPrefix(rel, skill+"/"), data: data})
		return nil
	})
	if err != nil {
		t.Fatalf("walk embedded skills: %v", err)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].skill+"/"+out[i].rel < out[j].skill+"/"+out[j].rel
	})
	return out
}

// ---------------------------------------------------------------------------
// 第 1 项的规则
// ---------------------------------------------------------------------------

func productDriftHasBOM(data []byte) bool {
	return len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF
}

// productDriftLineCount 换行数计行,末行无换行时补一。
func productDriftLineCount(data []byte) int {
	n := strings.Count(string(data), "\n")
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// productDriftMarkdownProblems 对一个产品 .md 做形态检查(不含 frontmatter)。
// BOM 宽容只用于已落盘文件的覆盖判定(hasProductMarker 会先剥 BOM);源文件带
// BOM 会被原样装到用户机器,claude 的原生发现是否容忍 BOM 未知,所以这里单独拦。
func productDriftMarkdownProblems(rel string, data []byte) []string {
	var problems []string
	if !strings.EqualFold(filepath.Ext(rel), ".md") {
		problems = append(problems, fmt.Sprintf("不是 .md 文件(%s)", rel))
	}
	if productDriftHasBOM(data) {
		problems = append(problems, "源文件带 UTF-8 BOM(会被原样装到用户机器)")
	}
	if !hasProductMarker(rel == productSkillEntryName, data) {
		problems = append(problems, "产品标记缺失或位置错误(SKILL.md 须在 frontmatter 闭合之后,参考文件须在首行)")
	}
	if n := productDriftLineCount(data); n > 500 {
		problems = append(problems, fmt.Sprintf("超过 500 行(%d)", n))
	}
	if strings.Count(rel, "/") > 1 {
		problems = append(problems, "路径过深(合法形态为 <skill>/<file>.md 或 <skill>/<dir>/<file>.md)")
	}
	return problems
}

// productDriftRawDescription 从 frontmatter 原文取 description 的值与行数。
func productDriftRawDescription(data []byte) (value string, count int) {
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n")[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "description") {
			if idx := strings.Index(trimmed, ":"); idx >= 0 {
				value = strings.TrimSpace(trimmed[idx+1:])
				count++
			}
		}
	}
	return value, count
}

// productDriftEntryProblems 对 SKILL.md 做 frontmatter 检查,用注入侧同一个解析器
// (parseSlashFrontmatter)。
func productDriftEntryProblems(dir string, data []byte, tempDir string) []string {
	var problems []string
	lines := strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		problems = append(problems, "frontmatter 没有置顶(首行不是 ---)")
	}
	path := filepath.Join(tempDir, "entry.md")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return append(problems, fmt.Sprintf("写临时文件失败: %v", err))
	}
	fm, ok := parseSlashFrontmatter(path)
	if !ok {
		return append(problems, "解析器读不到 SKILL.md")
	}
	if got := strings.TrimSpace(fm.name); got != dir {
		problems = append(problems, fmt.Sprintf("name=%q, want %q", got, dir))
	}
	desc := strings.TrimSpace(fm.description)
	// 下限拦住 `description: >` 这类块标量写法(解析器会把它读成一个 >);
	// 上限防技能清单膨胀。
	if n := utf8.RuneCountInString(desc); n < 20 || n > 300 {
		problems = append(problems, fmt.Sprintf("description 长度 %d rune,须在 [20,300]", n))
	}
	if strings.Contains(desc, ": ") {
		problems = append(problems, "description 含 ASCII 冒号加空格(YAML 解析歧义)")
	}
	raw, count := productDriftRawDescription(data)
	if count != 1 {
		problems = append(problems, fmt.Sprintf("description 行数 %d,须恰好一行", count))
	} else if strings.TrimSpace(raw) != desc {
		problems = append(problems, "description 不是单行 key: value")
	}
	if !fm.isModelInvocable() {
		problems = append(problems, "产品技能必须 model-invocable(渐进披露依赖模型按需读取)")
	}
	return problems
}

// ---------------------------------------------------------------------------
// 第 2 项的规则
// ---------------------------------------------------------------------------

// productDriftRouteRef 一条规范记法。
type productDriftRouteRef struct {
	method string
	port   string // "" = 未声明端口
	path   string // 归一后的路径
}

// productDriftRoute 路由表里的一行;methods 为空表示方法在 handler 内判断、不核对。
type productDriftRoute struct {
	pattern string
	methods []string
}

var (
	// 规范记法(spec §5.5):反引号内的 `METHOD URL`,URL 是可选的
	// http://127.0.0.1:<端口> 或 http://localhost:<端口> 前缀,加 /api/ 或 /assist/
	// 开头的路径。
	productDriftNotationRe = regexp.MustCompile("`(GET|POST|PUT|DELETE|PATCH) (?:http://(?:127\\.0\\.0\\.1|localhost):([0-9]{1,5}))?((?:/api/|/assist/)[^`\\s]*)`")
	// core 侧:register("pattern", handler, http.MethodXxx...);第二个分组是 handler
	// 与方法列表(现有调用都没有嵌套括号)。
	productDriftCoreRegisterRe = regexp.MustCompile(`register\("([^"]+)"\s*,([^)]*)\)`)
	// runtime 侧:mux.HandleFunc("pattern" 与 mux.Handle("pattern" 两种写法。
	productDriftRuntimeHandleRe = regexp.MustCompile(`mux\.Handle(?:Func)?\("([^"]+)"`)
	productDriftMethodRe        = regexp.MustCompile(`http\.Method(Get|Post|Put|Delete|Patch|Head|Options)`)
	// Go 1.22 ServeMux 的方法前缀写法(两张表都有,一律剥离并并入方法集)。
	productDriftHTTPMethodPrefixes = []string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"}
)

func productDriftReadSource(t *testing.T, relPath string) string {
	t.Helper()
	raw, err := os.ReadFile(relPath)
	if err != nil {
		t.Fatalf("read %s: %v", relPath, err)
	}
	return string(raw)
}

func productDriftHasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// productDriftStripMethodPrefix 剥掉 pattern 的方法前缀并并入方法集。
func productDriftStripMethodPrefix(pattern string, methods []string) (string, []string) {
	for _, m := range productDriftHTTPMethodPrefixes {
		if strings.HasPrefix(pattern, m+" ") {
			return strings.TrimSpace(strings.TrimPrefix(pattern, m+" ")), append([]string{m}, methods...)
		}
	}
	return pattern, methods
}

// productDriftMergeRoutes 同一 pattern 的多行注册合并(方法集取并集、去重):
// `GET /x` 与 `POST /x` 在源码里是两行,剥掉前缀后是同一个 pattern。
func productDriftMergeRoutes(table []productDriftRoute) []productDriftRoute {
	index := map[string]int{}
	var out []productDriftRoute
	for _, r := range table {
		if idx, ok := index[r.pattern]; ok {
			for _, m := range r.methods {
				if !productDriftHasString(out[idx].methods, m) {
					out[idx].methods = append(out[idx].methods, m)
				}
			}
			continue
		}
		methods := []string(nil)
		for _, m := range r.methods {
			if !productDriftHasString(methods, m) {
				methods = append(methods, m)
			}
		}
		index[r.pattern] = len(out)
		out = append(out, productDriftRoute{pattern: r.pattern, methods: methods})
	}
	return out
}

// productDriftCoreRoutes core 表(routes.go 的 register 调用):pattern 与同一调用的
// http.MethodXxx 列表都取出来,所以方法可以全量核对。
func productDriftCoreRoutes(t *testing.T) []productDriftRoute {
	t.Helper()
	var table []productDriftRoute
	for _, m := range productDriftCoreRegisterRe.FindAllStringSubmatch(productDriftReadSource(t, "../routes/routes.go"), -1) {
		var methods []string
		for _, mm := range productDriftMethodRe.FindAllStringSubmatch(m[2], -1) {
			methods = append(methods, strings.ToUpper(mm[1]))
		}
		pattern, methods := productDriftStripMethodPrefix(m[1], methods)
		table = append(table, productDriftRoute{pattern: pattern, methods: methods})
	}
	return productDriftMergeRoutes(table)
}

// productDriftRuntimeRoutes runtime 表(server.go 的 mux.Handle / mux.HandleFunc):
// 方法只能从 pattern 的前缀推导,不带前缀的方法在 handler 内判断、不核对。
func productDriftRuntimeRoutes(t *testing.T) []productDriftRoute {
	t.Helper()
	var table []productDriftRoute
	for _, m := range productDriftRuntimeHandleRe.FindAllStringSubmatch(productDriftReadSource(t, "../../agentruntime/server.go"), -1) {
		pattern, methods := productDriftStripMethodPrefix(m[1], nil)
		table = append(table, productDriftRoute{pattern: pattern, methods: methods})
	}
	return productDriftMergeRoutes(table)
}

// productDriftNormalizePath 归一记法路径:去掉 ? 起的查询串与 # 起的片段;
// {x} 与 <x> 两种占位符都归一为通配段;以省略号(… 或 ...)结尾的段丢弃。
func productDriftNormalizePath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var out []string
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg == "" {
			continue
		}
		if strings.HasSuffix(seg, "…") || strings.HasSuffix(seg, "...") {
			break
		}
		if (strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}")) || (strings.HasPrefix(seg, "<") && strings.HasSuffix(seg, ">")) {
			seg = "*"
		}
		out = append(out, seg)
	}
	return "/" + strings.Join(out, "/")
}

func productDriftNotations(text string) []productDriftRouteRef {
	var out []productDriftRouteRef
	for _, m := range productDriftNotationRe.FindAllStringSubmatch(text, -1) {
		out = append(out, productDriftRouteRef{method: m[1], port: m[2], path: productDriftNormalizePath(m[3])})
	}
	return out
}

func productDriftSplitPath(p string) []string {
	var out []string
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// productDriftPatternMatches 记法路径是否命中一条 pattern:{name} 段匹配任意段;
// 以 / 结尾的子树 pattern 按前缀匹配——P + "/" 以 S 为前缀(省略号段丢弃后的
// /assist/service 也能命中 /assist/service/)。
func productDriftPatternMatches(pattern, path string) bool {
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(path+"/", pattern)
	}
	ps, ns := productDriftSplitPath(pattern), productDriftSplitPath(path)
	if len(ps) != len(ns) {
		return false
	}
	for i := range ps {
		if ps[i] == ns[i] {
			continue
		}
		if strings.HasPrefix(ps[i], "{") && strings.HasSuffix(ps[i], "}") {
			continue
		}
		return false
	}
	return true
}

// productDriftCheckRef 在一张表里核对一条记法。多条 pattern 同时命中时只要有一条
// 允许该方法即通过——与 ServeMux「方法与路径都匹配的 pattern 里取最具体者」的
// 语义一致(GET /api/agent/memory/projects 与 PUT /api/agent/memory/{id} 是两条注册)。
func productDriftCheckRef(ref productDriftRouteRef, table []productDriftRoute) error {
	matched := 0
	for _, r := range table {
		if !productDriftPatternMatches(r.pattern, ref.path) {
			continue
		}
		matched++
		if len(r.methods) == 0 || productDriftHasString(r.methods, ref.method) {
			return nil
		}
	}
	if matched == 0 {
		return errors.New("路径在路由表里没有匹配")
	}
	return fmt.Errorf("方法 %s 不在匹配 pattern 允许的方法集里", ref.method)
}

// productDriftResolveRef 按端口声明分派:56431 → core;56433 → runtime;不带前缀
// → 两表至少一个;其它端口 → 失败。不设白名单:core 单边的路由(设置、日志、
// 教程)只要记法不声明 56433 就合法。
func productDriftResolveRef(ref productDriftRouteRef, core, runtime []productDriftRoute) error {
	switch ref.port {
	case "56431":
		return productDriftCheckRef(ref, core)
	case "56433":
		return productDriftCheckRef(ref, runtime)
	case "":
		if productDriftCheckRef(ref, core) == nil || productDriftCheckRef(ref, runtime) == nil {
			return nil
		}
		return errors.New("core 与 runtime 两张路由表都没有匹配")
	default:
		return fmt.Errorf("声明了未知端口 %s", ref.port)
	}
}

func productDriftTableHas(table []productDriftRoute, pattern, method string) bool {
	for _, r := range table {
		if r.pattern == pattern {
			return productDriftHasString(r.methods, method)
		}
	}
	return false
}

func productDriftAnyContains(problems []string, want string) bool {
	for _, p := range problems {
		if strings.Contains(p, want) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// 第 3 项的规则
// ---------------------------------------------------------------------------

// productDriftIndexAndSizeProblems 用给定的 home 与技能清单实际产出托管块,断言:
// 整块不超过 codexAgentDocsMaxBytes;索引含输入里的每一个技能;身份块不超过
// productKnowledgeIdentityPromptMaxRunes。真扫描与失败态用例共用本函数。
func productDriftIndexAndSizeProblems(home string, skills []productSkill, identity string) []string {
	var problems []string
	block := buildCodexAgentDocsBlock(home, productSkillsAsCodexDocs(skills))
	if len(block) > codexAgentDocsMaxBytes {
		problems = append(problems, fmt.Sprintf("托管块 %d 字节,超过上限 %d(把 description 写短,或减少技能)", len(block), codexAgentDocsMaxBytes))
	}
	for _, s := range skills {
		if !strings.Contains(block, "- "+s.dir+" — ") {
			problems = append(problems, fmt.Sprintf("托管块索引缺产品技能 %q", s.dir))
		}
	}
	if n := utf8.RuneCountInString(identity); n > productKnowledgeIdentityPromptMaxRunes {
		problems = append(problems, fmt.Sprintf("身份块 %d rune,超过上限 %d", n, productKnowledgeIdentityPromptMaxRunes))
	}
	return problems
}

// ---------------------------------------------------------------------------
// 必备技能集合
// ---------------------------------------------------------------------------

// productSkillsRequiredSkills 必备技能集合(spec §5.1):每个内容任务往里追加一个
// 目录名。形态/路由守护对「不存在的技能」无话可说,这里把缺技能钉成硬失败。
var productSkillsRequiredSkills = []string{
	"mesh-runbook",
	"aliang-mcp",
	"aliang-settings",
	"aliang-sessions",
	"aliang-connectivity",
	"aliang-troubleshooting",
}

func TestProductSkillsRequiredSetPresent(t *testing.T) {
	skills, _, err := loadProductSkills(app.ProductSkillsFS)
	if err != nil {
		t.Fatalf("loadProductSkills: %v", err)
	}
	have := map[string]bool{}
	for _, s := range skills {
		have[s.dir] = true
	}
	for _, want := range productSkillsRequiredSkills {
		if !have[want] {
			t.Errorf("嵌入集缺产品技能 %s", want)
		}
	}
}
