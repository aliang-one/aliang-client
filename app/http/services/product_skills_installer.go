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
