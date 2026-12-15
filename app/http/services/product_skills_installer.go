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
	"strings"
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
