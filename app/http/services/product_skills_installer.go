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
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
	Error         string // 非空 = 嵌入资源读取失败等整体性错误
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
// 每个技能独立成败:预检或落盘失败只 Warn 并跳过该技能,不影响其它技能与 boot。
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
