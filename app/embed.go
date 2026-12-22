package app

import (
	"embed"
)

// ⚠️ 必须用 all: 前缀(2026-11-28 托盘面板白屏定谳):go:embed 目录形态
// 默认【排除 _/. 开头的文件】,而 Vite 的 Vue 共享分包恰好命名为
// _plugin-vue_export-helper-*.js——被静默剔除出嵌入 FS,页面 JS 首行
// import 404 → Vue 挂不上 → 仪表盘/面板双双白屏,服务端无任何报错
// (HTML/入口 JS 都是干净的 200,只有深链资产 404)。all: 连 underscore
// 文件一起嵌入,封死这一类回归;app/embed_assets_test.go 兜底扫描。
//
//go:embed all:website/dist
var WebsiteFS embed.FS

// ProductSkillsFS 产品技能源真值(产品知识库批次 2,spec
// docs/superpowers/specs/2026-12-06-product-knowledge-agent-docs-design.md §5.4):
// assets/skills/ 下每个顶层目录是一个产品技能(mesh-runbook 与 aliang-*),
// 二进制自带;现场的 ~/.claude/skills/<dir>/ 只是派生物,由安装器
// services.EnsureProductSkillsInstalled 在 agent 启动位对齐。
//
// 必须用 all:(理由同上:参考文件若以下划线或点开头,不带 all: 的目录形态会把
// 它们静默剔除出嵌入 FS——装机缺文件且零报错)。all: 读的是构建时的工作区,
// 本地出包可能把 .DS_Store 一起带进来,所以安装器遍历嵌入集时跳过点开头的条目。
//
//go:embed all:assets/skills
var ProductSkillsFS embed.FS
