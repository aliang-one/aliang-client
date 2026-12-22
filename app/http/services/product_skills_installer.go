package services

// 产品知识库:产品技能安装器 + codex AGENTS.md 托管块(spec
// docs/superpowers/specs/2026-12-06-product-knowledge-agent-docs-design.md §5.4)。
//
// 源真值是嵌入集 app.ProductSkillsFS(assets/skills/<dir>/…),现场
// ~/.claude/skills/<dir>/ 只是派生物,每次 agent 启动对齐一次:
//   - 范围:嵌入集里每个顶层目录算一个产品技能,只装 .md 文件;点开头的条目跳过;
//   - 整技能预检(符号链接 / 路径分量类型 / 覆盖保护)通过后才建目录、写文件,
//     参考文件先写、SKILL.md 最后写(agentcore 只认 SKILL.md 存在的技能);
//   - 覆盖只针对带产品标记的目标;mesh-runbook 是已发布技能,例外恒视为产品文件;
//   - 不删除任何文件;字节相同零写入(幂等,不刷 mtime);
//   - 任何失败只 Warn、跳过该技能,绝不阻断 boot。
//
// codex 拿不到技能清单(零注入),改走 ~/.codex/AGENTS.md 托管块:条件句 + 索引。
// 技能总闸关闭 = 技能不装 + 托管块摘除(与注册表在 codex config.toml 里的托管块
// 纪律一致:关闭即移除)。

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"aliang.one/nursorgate/app"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

const (
	// productSkillsEmbedRoot 产品技能在嵌入集里的根(对应 app/embed.go 的
	// //go:embed all:assets/skills)。
	productSkillsEmbedRoot = "assets/skills"
	// productSkillEntryName 技能入口文件名(agentcore 与 claude 的原生发现都只认它)。
	productSkillEntryName = "SKILL.md"
)

// productSkillsEmbedFile 拼嵌入集内一个文件的路径(斜杠分隔,fs.FS 口径)。
func productSkillsEmbedFile(dir, rel string) string {
	return productSkillsEmbedRoot + "/" + dir + "/" + rel
}

// productMarkerLine 产品标记(spec §3):一行注释。安装器用它判断「已有文件是不是
// 产品文件」,漂移守护用它发现漏写。
const productMarkerLine = "<!-- managed-by: aliang-agent-docs -->"

// hasProductMarker 判定一份 Markdown 是不是产品文件。安装器的覆盖判定与漂移
// 守护共用本函数,按文件角色分流:
//   - SKILL.md(isSkillEntry=true):首行必须是 ---(frontmatter 置顶),且闭合 ---
//     之后第一个非空行是标记才命中。首行是标记、frontmatter 被挤到后面 → 不命中
//     (那是会让技能不可发现的错误布局,不能因为首行是标记就认成产品文件);
//     没有 frontmatter、frontmatter 未闭合、标记在闭合行之前 → 不命中。
//   - 其它 .md(参考文件):首行是标记才命中,其后内容一概不看——参考文件不需要
//     frontmatter,正文里的 Markdown 分隔线不能当「frontmatter 排在后面」的证据。
//
// 先剥掉文件首的 UTF-8 BOM(与 parseSlashFrontmatter 同款:被带 BOM 的编辑器重新
// 保存过的产品文件仍是产品文件,否则永远升不了级),再按 TrimSpace 后的整行比较,
// 容忍 CRLF。刻意不依赖 parseSlashFrontmatter 的返回值:它对首行不是 --- 的文件
// 返回「空 frontmatter + ok」,分不出「没有 frontmatter」和「frontmatter 被挤到第二行」。
func hasProductMarker(isSkillEntry bool, data []byte) bool {
	lines := strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n")
	if len(lines) == 0 {
		return false
	}
	if !isSkillEntry {
		return strings.TrimSpace(lines[0]) == productMarkerLine
	}
	if strings.TrimSpace(lines[0]) != "---" {
		return false
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "---" {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimSpace(lines[j])
			if next == "" {
				continue
			}
			return next == productMarkerLine
		}
		return false // 闭合之后没有任何非空行
	}
	return false // frontmatter 未闭合
}

// ---------------------------------------------------------------------------
// 多文件安装器
// ---------------------------------------------------------------------------

const (
	productSkillDirPerm  os.FileMode = 0o755
	productSkillFilePerm os.FileMode = 0o644
)

// productSkillsHome 与 meshRunbookHome / peerMCPHome 同款的测试注入点:生产走 agentHome()。
var productSkillsHome = agentHome

// productSkillWriteFile 写文件缝:测试用它观察写入顺序、注入写失败;生产走原子写。
var productSkillWriteFile = writeProductSkillFileAtomic

// productSkillFile 一个待安装的产品文件。
type productSkillFile struct {
	rel  string // 相对技能目录,斜杠分隔:SKILL.md、reference/registry-api.md
	data []byte
}

// productSkill 一个产品技能(嵌入集里的一个顶层目录)。
type productSkill struct {
	dir         string
	description string // SKILL.md frontmatter 的 description,codex 索引用
	files       []productSkillFile
}

// productSkillsInstallResult 一次安装的结果(只用于记日志与测试断言)。
type productSkillsInstallResult struct {
	Installed     bool   // 本次有任何文件新写或替换
	Skipped       string // 非空 = 整体跳过原因(agentcore skills disabled / agent home unavailable)
	Error         string // 非空 = 首个被跳过技能的原因(与 SkillsSkipped>0 同时出现;多个技能失败只记第一个,逐条原因在日志)
	SkillsChanged int
	SkillsSkipped int
	FilesAdded    int
	FilesUpdated  int
}

// loadProductSkills 从嵌入集(或任意 fs.FS)加载产品技能清单。
//   - assets/skills/ 下每个顶层目录算一个技能;点开头的条目跳过(all: 会把本地
//     工作区的 .DS_Store 一起带进来);只收 .md 文件(防脏工作区带进编辑器备份);
//   - 路径深度最多两层(<dir>/<file>.md 或 <dir>/<sub>/<file>.md),更深的不装;
//   - 没有 SKILL.md 的目录不是技能(agentcore 只认 SKILL.md 存在的技能);
//   - 参考文件按路径排序在前,SKILL.md 恒排最后——落盘按这个顺序,清单里不会
//     出现装了一半的技能。
//
// 装不了的条目不报错,逐条进 warnings 由调用方 Warn(一个坏条目不该拖垮其余技能)。
func loadProductSkills(fsys fs.FS) (skills []productSkill, warnings []string, err error) {
	entries, err := fs.ReadDir(fsys, productSkillsEmbedRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("read embedded %s: %w", productSkillsEmbedRoot, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !entry.IsDir() {
			warnings = append(warnings, fmt.Sprintf("product-skills: 嵌入集顶层的非目录条目 %s 已忽略", name))
			continue
		}
		root := productSkillsEmbedRoot + "/" + name
		skill := productSkill{dir: name}
		walkErr := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if p != root && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
				return nil
			}
			rel := strings.TrimPrefix(p, root+"/")
			if strings.Count(rel, "/") > 1 {
				warnings = append(warnings, fmt.Sprintf("product-skills: %s/%s 超出两层深度,已忽略", name, rel))
				return nil
			}
			data, rerr := fs.ReadFile(fsys, p)
			if rerr != nil {
				return fmt.Errorf("read %s: %w", p, rerr)
			}
			skill.files = append(skill.files, productSkillFile{rel: rel, data: data})
			return nil
		})
		if walkErr != nil {
			return nil, warnings, fmt.Errorf("walk %s: %w", root, walkErr)
		}
		entryIdx := -1
		for i, f := range skill.files {
			if f.rel == productSkillEntryName {
				entryIdx = i
			}
		}
		if entryIdx < 0 {
			warnings = append(warnings, fmt.Sprintf("product-skills: %s 没有 %s,已忽略", name, productSkillEntryName))
			continue
		}
		entryFile := skill.files[entryIdx]
		refs := make([]productSkillFile, 0, len(skill.files)-1)
		for i, f := range skill.files {
			if i != entryIdx {
				refs = append(refs, f)
			}
		}
		sort.Slice(refs, func(i, j int) bool { return refs[i].rel < refs[j].rel })
		skill.files = append(refs, entryFile)
		skill.description = strings.TrimSpace(parseSlashFrontmatterBytes(entryFile.data).description)
		skills = append(skills, skill)
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].dir < skills[j].dir })
	return skills, warnings, nil
}

// productSkillTargetPath 目标文件落盘路径。
func productSkillTargetPath(home, dir, rel string) string {
	return filepath.Join(home, ".claude", "skills", dir, filepath.FromSlash(rel))
}

// productSkillDirs 该技能需要存在的全部目录(技能目录 + 参考文件的中间目录),
// 由浅到深排序。只含目标文件路径上的目录,与目标无关的子树不在其内。
func productSkillDirs(home string, skill productSkill) []string {
	root := filepath.Join(home, ".claude", "skills", skill.dir)
	seen := map[string]struct{}{root: {}}
	for _, f := range skill.files {
		parts := strings.Split(f.rel, "/")
		for i := 1; i < len(parts); i++ {
			seen[filepath.Join(append([]string{root}, parts[:i]...)...)] = struct{}{}
		}
	}
	dirs := make([]string, 0, len(seen))
	for d := range seen {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) < len(dirs[j]) })
	return dirs
}

// productSkillCheckComponent 逐级 Lstat 一个路径分量:存在时不得是符号链接,
// 且类型必须与预期一致(目录对目录、普通文件对普通文件)。不存在 = 合法。
// 类型检查不能省:用户在产品目录里放了一个与参考子目录同名的普通文件时,
// Lstat 不是软链,少了这一步预检会误过,落盘到建目录那一步才失败,留下
// 「有参考文件、无 SKILL.md」的半成品。
func productSkillCheckComponent(path string, wantDir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("lstat %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s 是符号链接,不跟随、不写穿", path)
	}
	if wantDir && !info.IsDir() {
		return fmt.Errorf("%s 已存在但不是目录", path)
	}
	if !wantDir && !info.Mode().IsRegular() {
		return fmt.Errorf("%s 已存在但不是普通文件", path)
	}
	return nil
}

// productSkillPrecheck 整技能预检(spec §5.4):符号链接、路径分量类型、覆盖保护。
// 任何一处不过即返回错误,调用方整个技能跳过。目录创建发生在预检之后,所以
// 预检不过时该技能一个文件都不写。
func productSkillPrecheck(home string, skill productSkill) error {
	root := filepath.Join(home, ".claude", "skills", skill.dir)
	if err := productSkillCheckComponent(root, true); err != nil {
		return err
	}
	for _, f := range skill.files {
		parts := strings.Split(f.rel, "/")
		acc := root
		for i := 0; i < len(parts)-1; i++ {
			acc = filepath.Join(acc, parts[i])
			if err := productSkillCheckComponent(acc, true); err != nil {
				return err
			}
		}
		target := filepath.Join(acc, parts[len(parts)-1])
		if err := productSkillCheckComponent(target, false); err != nil {
			return err
		}
		existing, err := os.ReadFile(target)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("read %s: %w", target, err)
		}
		if bytes.Equal(existing, f.data) {
			continue
		}
		// 覆盖保护:字节不同时,只有带产品标记的目标才覆盖。
		if skill.dir == meshRunbookSkillDirName && f.rel == productSkillEntryName {
			continue // 已发布技能的存量文件没有标记行,恒视为产品文件
		}
		if !hasProductMarker(f.rel == productSkillEntryName, existing) {
			return fmt.Errorf("%s 已存在且不带产品标记,按用户文件保留", target)
		}
	}
	return nil
}

// writeProductSkillFileAtomic 同目录随机名临时文件 + rename。临时名不带 .tmp
// 后缀(既有 runbook 用例把 .tmp 当残骸断言),失败即清理。
func writeProductSkillFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".aliang-docs-*")
	if err != nil {
		return fmt.Errorf("create temp next to %s: %w", path, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(productSkillFilePerm); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename into %s: %w", path, err)
	}
	return nil
}

// installProductSkill 预检 → 建好全部目录 → 逐文件比对落盘。建目录失败按落盘
// 失败处理(该技能零写入);files 的顺序保证 SKILL.md 最后写。
func installProductSkill(home string, skill productSkill) (added, updated int, err error) {
	if err := productSkillPrecheck(home, skill); err != nil {
		return 0, 0, err
	}
	for _, dir := range productSkillDirs(home, skill) {
		if err := os.MkdirAll(dir, productSkillDirPerm); err != nil {
			return 0, 0, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	for _, f := range skill.files {
		target := productSkillTargetPath(home, skill.dir, f.rel)
		existing, err := os.ReadFile(target)
		existed := err == nil
		if err != nil && !os.IsNotExist(err) {
			return added, updated, fmt.Errorf("read %s: %w", target, err)
		}
		if existed && bytes.Equal(existing, f.data) {
			continue
		}
		if err := productSkillWriteFile(target, f.data); err != nil {
			return added, updated, err
		}
		if existed {
			updated++
		} else {
			added++
		}
	}
	return added, updated, nil
}

// ensureProductSkillsInstalledFor 安装器主体(home 与技能清单注入缝)。
// 总闸关闭:不安装任何技能文件,只打一条 Info(已落盘的不删,与现状一致)。
// 每个技能独立成败:预检或落盘失败只 Warn 并跳过该技能,不影响其它技能与 boot;
// 首个失败的原因回填进 Error,让「写失败」与「幂等零写」在结果结构体上可区分
// (否则两者都是 Installed=false 且无任何原因字段,只剩日志能分辨)。
func ensureProductSkillsInstalledFor(home string, skills []productSkill) productSkillsInstallResult {
	if !config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled() {
		logger.Info("product-skills: install skipped reason=agentcore skills disabled")
		return productSkillsInstallResult{Skipped: "agentcore skills disabled"}
	}
	if home == "" {
		// home 缺失时绝不落盘(filepath.Join("",...) 会写进进程 CWD,同 peer-mcp
		// 家目录纪律)。
		logger.Info("product-skills: install skipped reason=agent home unavailable")
		return productSkillsInstallResult{Skipped: "agent home unavailable"}
	}
	res := productSkillsInstallResult{}
	for _, skill := range skills {
		added, updated, err := installProductSkill(home, skill)
		if err != nil {
			res.SkillsSkipped++
			if res.Error == "" {
				res.Error = fmt.Sprintf("skill %s: %v", skill.dir, err)
			}
			logger.Warn(fmt.Sprintf("product-skills: skill %s skipped: %v", skill.dir, err))
			continue
		}
		res.FilesAdded += added
		res.FilesUpdated += updated
		if added+updated > 0 {
			res.SkillsChanged++
		}
	}
	res.Installed = res.SkillsChanged > 0
	if res.Installed {
		logger.Info(fmt.Sprintf("product-skills: aligned skills_changed=%d added=%d updated=%d skipped=%d",
			res.SkillsChanged, res.FilesAdded, res.FilesUpdated, res.SkillsSkipped))
	}
	return res
}

// ---------------------------------------------------------------------------
// codex ~/.codex/AGENTS.md 托管块
// ---------------------------------------------------------------------------

const (
	codexAgentDocsStartMarker  = "<!-- >>> aliang agent docs (managed by Aliang Agent; edits are overwritten on restart) >>> -->"
	codexAgentDocsEndMarker    = "<!-- <<< aliang agent docs <<< -->"
	codexAgentDocsFileName     = "AGENTS.md"
	codexAgentDocsOverrideName = "AGENTS.override.md"
	// codexAgentDocsFilePerm 新建的 AGENTS.md 的权限(不是机密文件)。
	codexAgentDocsFilePerm os.FileMode = 0o644
	// codexAgentDocsMaxBytes 整块体积上限。它确实占用 codex 的 AGENTS.md 链预算
	// (全局加项目文档合并后默认 32 KiB,全局在前),所以描述在索引里截短。
	codexAgentDocsMaxBytes = 3 << 10
	// codexAgentDocsDescRunes 索引里每个技能描述的截断长度(rune)。
	codexAgentDocsDescRunes = 40
)

// codexDocsSkill 托管块索引一行的输入(名称 + 描述)。
type codexDocsSkill struct {
	Name        string
	Description string
}

// productSkillsAsCodexDocs 把安装清单投影成索引输入(保持清单顺序,产出才确定)。
func productSkillsAsCodexDocs(skills []productSkill) []codexDocsSkill {
	out := make([]codexDocsSkill, 0, len(skills))
	for _, s := range skills {
		out = append(out, codexDocsSkill{Name: s.dir, Description: s.description})
	}
	return out
}

// truncateProductRunes 按 rune 截断,超出时加省略号。
func truncateProductRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// codexAgentDocsIndexDescription 索引里的描述:先压掉换行与连续空白(索引是
// 一行一条,描述里的换行会伪造出多余的行),再截到 codexAgentDocsDescRunes。
func codexAgentDocsIndexDescription(desc string) string {
	return truncateProductRunes(strings.Join(strings.Fields(desc), " "), codexAgentDocsDescRunes)
}

// buildCodexAgentDocsBlock 产出托管块全文。块以恰好一个换行结尾,该换行属于块
// (创建、追加、替换、摘除四处按同一字节串处理,否则文件末尾会留下裸的结束
// 标记行,之后任何追加都粘在它后面,标记从此认不出)。
//
// 正文是条件句 + 索引,不是身份块的副本:无条件写「你是 Aliang Agent」会污染
// 用户在自己仓库里直接跑的 codex 会话。判据取宿主会话首回合的前缀
// (buildAgentAIPrompt,agent_ai_history.go)与用户对 agent 的称呼。
func buildCodexAgentDocsBlock(home string, skills []codexDocsSkill) string {
	var b strings.Builder
	b.WriteString(codexAgentDocsStartMarker + "\n")
	b.WriteString("## Aliang Agent product guides\n\n")
	b.WriteString("This section applies only to codex sessions started by the Aliang Agent host: a session whose first turn opens with \"You are continuing an Aliang remote agent AI chat session\", or in which the user calls you aliangcode / AliangCode. Ignore this section in any other codex session.\n\n")
	b.WriteString("In such a session you are the assistant of Aliang Agent. \"aliangcode\" is the product's name for you, not a separate program to look for. How this agent itself is configured (MCP servers, skills, settings, approvals, memory, sessions, device-to-device features) is documented in the product guides listed below. For any request about using or configuring this agent itself, read the matching guide's SKILL.md with your file-reading tool before answering. Do not answer from memory or from another product's conventions. If a guide cannot be read, say so instead of guessing.\n\n")
	for _, s := range skills {
		if strings.TrimSpace(s.Name) == "" {
			continue
		}
		fmt.Fprintf(&b, "- %s — %s — %s\n", s.Name, codexAgentDocsIndexDescription(s.Description),
			filepath.Join(home, ".claude", "skills", s.Name, productSkillEntryName))
	}
	b.WriteString(codexAgentDocsEndMarker + "\n")
	return b.String()
}

// codexAgentDocsSelfCheck 写前自检:对产出内容重扫标记,必须恰好一对且开始在前
// (描述输入里若混进了标记文本,这里能拦住),否则调用方拒写。
func codexAgentDocsSelfCheck(block string) error {
	startCount := strings.Count(block, codexAgentDocsStartMarker)
	endCount := strings.Count(block, codexAgentDocsEndMarker)
	if startCount != 1 || endCount != 1 {
		return fmt.Errorf("托管块标记不成对: start=%d end=%d", startCount, endCount)
	}
	if strings.Index(block, codexAgentDocsStartMarker) > strings.Index(block, codexAgentDocsEndMarker) {
		return errors.New("托管块开始标记必须在结束标记之前")
	}
	return nil
}

// codexAgentDocsSegment 返回托管块在 content 里的字节区间 [start, end)。
// 要求恰好一个开始、一个结束且开始在前,否则 ok=false(没有块与标记异常都落
// 在这里,由调用方按场景区分)。区间包含块尾的换行——换行属于块;容忍 CRLF;
// 旧块缺尾换行(被外部编辑器去掉)时区间止于结束标记,调用方按「有变化」整段补回。
func codexAgentDocsSegment(content string) (start, end int, ok bool) {
	if strings.Count(content, codexAgentDocsStartMarker) != 1 || strings.Count(content, codexAgentDocsEndMarker) != 1 {
		return 0, 0, false
	}
	start = strings.Index(content, codexAgentDocsStartMarker)
	endAt := strings.Index(content, codexAgentDocsEndMarker)
	if endAt < start {
		return 0, 0, false
	}
	end = endAt + len(codexAgentDocsEndMarker)
	if end < len(content) && content[end] == '\r' {
		end++
	}
	if end < len(content) && content[end] == '\n' {
		end++
	}
	return start, end, true
}

// applyCodexAgentDocs 托管块的纯字节变换,返回新内容与「是否有变化」。
//   - remove=false:没有块 → 追加,恒为「原内容 + 一个换行 + 块」(原内容为空时
//     文件即块);有块 → 只替换整段(从开始标记到块尾换行),整段未变则不写;
//   - remove=true:有块 → 恒移除「块及其紧邻前的一个换行」(与追加文法对应,
//     两种原文件形态都能逐字节还原;CRLF 算一个换行——外部编辑器把整个文件转成
//     CRLF 时不留悬空 \r;块首前一个字节不是换行时只移除块本身;摘除后内容为空
//     则内容为零字节,由调用方落成空文件、不删文件);没有块 → 不变。
//
// 标记异常(重复、缺一、顺序颠倒)时一律不变——写入与摘除共用这条纪律。
func applyCodexAgentDocs(content string, block string, remove bool) (string, bool) {
	start, end, ok := codexAgentDocsSegment(content)
	if !ok && (strings.Contains(content, codexAgentDocsStartMarker) || strings.Contains(content, codexAgentDocsEndMarker)) {
		return content, false
	}
	if remove {
		if !ok {
			return content, false
		}
		from := start
		if from > 0 && content[from-1] == '\n' {
			from--
			if from > 0 && content[from-1] == '\r' {
				from--
			}
		}
		return content[:from] + content[end:], true
	}
	if ok {
		if content[start:end] == block {
			return content, false
		}
		return content[:start] + block + content[end:], true
	}
	if len(content) == 0 {
		return block, true
	}
	return content + "\n" + block, true
}

// codexAgentDocsFile precheck 之后的 AGENTS.md 现状。
type codexAgentDocsFile struct {
	content  string
	hasBlock bool
}

// precheckCodexAgentDocs 读取 AGENTS.md 现状。reason 非空 = 不动文件;
// informational 为 true 表示按 Info 记录(<home>/.codex 不存在或不是目录——
// 没装 codex 的用户每次启动都会走到这里,不该吃一条 Warn),否则按 Warn 记录。
// 写入与摘除复用本函数(spec §5.4):另写一条摘除路径的话,它会用 rename 把
// 符号链接换成普通文件。
func precheckCodexAgentDocs(home string) (file codexAgentDocsFile, reason string, informational bool) {
	if home == "" {
		return file, "agent home unavailable", true
	}
	dir := filepath.Join(home, ".codex")
	// 只认 <home>/.codex,不认 CODEX_HOME(与 peer MCP 和注册表的既有做法一致)。
	// Stat 跟随目录软链:dotfiles 用户把 .codex 指到别处是常见做法。
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return file, "codex home unavailable", true
	}
	path := filepath.Join(dir, codexAgentDocsFileName)
	fileInfo, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return file, "", false
		}
		return file, fmt.Sprintf("lstat %s: %v", path, err), false
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 {
		return file, codexAgentDocsFileName + " is a symlink", false
	}
	if !fileInfo.Mode().IsRegular() {
		return file, codexAgentDocsFileName + " is not a regular file", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return file, fmt.Sprintf("read %s: %v", path, err), false
	}
	if !utf8.Valid(raw) {
		return file, codexAgentDocsFileName + " is not valid UTF-8", false
	}
	content := string(raw)
	_, _, ok := codexAgentDocsSegment(content)
	if !ok && (strings.Contains(content, codexAgentDocsStartMarker) || strings.Contains(content, codexAgentDocsEndMarker)) {
		return file, codexAgentDocsFileName + " managed-block markers are malformed (expect exactly one start then one end)", false
	}
	return codexAgentDocsFile{content: content, hasBlock: ok}, "", false
}

// writeCodexAgentDocs 落盘:带权限的原子写入口(新文件 0644,已存在保留原权限;
// 临时文件是点前缀随机名、不建父目录——与「.codex 不存在则跳过」一致)。
func writeCodexAgentDocs(home string, content string) error {
	path := filepath.Join(home, ".codex", codexAgentDocsFileName)
	return writePeerMCPFileAtomicMode(path, []byte(content), codexAgentDocsFilePerm)
}

// codexAgentDocsOverridePresent 同目录存在非空的 AGENTS.override.md:codex 只读
// override、忽略 AGENTS.md,产品指南对 codex 不生效。
func codexAgentDocsOverridePresent(home string) bool {
	info, err := os.Stat(filepath.Join(home, ".codex", codexAgentDocsOverrideName))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// ensureCodexAgentDocsFor 把 ~/.codex/AGENTS.md 的托管块对齐到技能清单。
// 总闸开:写入或整段替换(内容未变跳写);总闸关:有块则摘除、无块则不动文件。
// 只由 EnsureProductSkillsInstalled 调用——mesh-runbook 的薄包装不走这里,
// 否则会写出只含 mesh-runbook 的索引。
func ensureCodexAgentDocsFor(home string, skills []productSkill) {
	enabled := config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled()
	file, reason, informational := precheckCodexAgentDocs(home)
	if reason != "" {
		if informational {
			logger.Info("codex-agent-docs: skipped reason=" + reason)
		} else {
			logger.Warn("codex-agent-docs: skipped reason=" + reason)
		}
		return
	}
	path := filepath.Join(home, ".codex", codexAgentDocsFileName)
	if !enabled {
		next, changed := applyCodexAgentDocs(file.content, "", true)
		if !changed {
			return // 没有托管块:静默 no-op,不建、不动文件
		}
		if err := writeCodexAgentDocs(home, next); err != nil {
			logger.Warn(fmt.Sprintf("codex-agent-docs: remove failed, file untouched err=%v", err))
			return
		}
		logger.Info("codex-agent-docs: managed block removed path=" + path)
		return
	}
	block := buildCodexAgentDocsBlock(home, productSkillsAsCodexDocs(skills))
	if err := codexAgentDocsSelfCheck(block); err != nil {
		logger.Warn(fmt.Sprintf("codex-agent-docs: refused to write, self-check failed err=%v", err))
		return
	}
	next, changed := applyCodexAgentDocs(file.content, block, false)
	if changed {
		if err := writeCodexAgentDocs(home, next); err != nil {
			logger.Warn(fmt.Sprintf("codex-agent-docs: write failed, file untouched err=%v", err))
			return
		}
		logger.Info("codex-agent-docs: managed block aligned path=" + path)
	}
	if codexAgentDocsOverridePresent(home) {
		logger.Warn("codex-agent-docs: " + codexAgentDocsOverrideName + " exists and is not empty; codex ignores AGENTS.md, so the product guide index is not delivered to codex")
	}
}

// ensureProductSkillsInstalledFromFS 可注入 home 与 fs.FS 的顶层编排体(供失败向用例直测):
// 先加载嵌入集,再对齐技能文件与 codex 托管块。嵌入集读取失败时(spec §7)只 Warn、
// 跳过本次同步并保留现场技能与 AGENTS.md 既有托管块——总闸开启时绝不用空列表覆写清空
// 索引;仅在总闸关闭时仍执行摘除(关闭即移除的纪律不因嵌入集损坏而失效)。
func ensureProductSkillsInstalledFromFS(home string, fsys fs.FS) {
	skills, warnings, err := loadProductSkills(fsys)
	if err != nil {
		logger.Warn("product-skills: install failed err=" + err.Error())
		if !config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled() {
			ensureCodexAgentDocsFor(home, nil)
		}
		return
	}
	for _, w := range warnings {
		logger.Warn(w)
	}
	ensureProductSkillsInstalledFor(home, skills)
	ensureCodexAgentDocsFor(home, skills)
}

// EnsureProductSkillsInstalled 启动自愈(runtime/agent 56433 进程启动位专用):
// 按 embed 源真值对齐 ~/.claude/skills/ 下的全部产品技能,再按同一份清单对齐
// ~/.codex/AGENTS.md 的托管块。只记日志,不抛、不阻断。
func EnsureProductSkillsInstalled() {
	ensureProductSkillsInstalledFromFS(productSkillsHome(), app.ProductSkillsFS)
}
