package services

import (
	"fmt"
	"io/fs"
	"testing/fstest"

	"aliang.one/nursorgate/app"
	"aliang.one/nursorgate/common/logger"
)

// mesh runbook 自愈安装(D-9):内嵌 SKILL.md → ~/.claude/skills/mesh-runbook/。
//
// 产品知识库批次 2(spec 2026-12-06 §5.4)之后,本文件只是多文件安装器的薄包装:
//   - MeshRunbookSkillContent 从产品技能目录嵌入集读 mesh-runbook/SKILL.md;
//   - ensureMeshRunbookInstalledFor 用注入的内容造一份内存 FS,走安装器主体
//     (总闸、家目录、幂等、原子写全部同源),且只走技能安装、不触发 codex 托管块;
//   - EnsureMeshRunbookInstalled 与 meshRunbookHome 换挂点后没有生产调用方,
//     保留为 test-only(boot 挂点改调 EnsureProductSkillsInstalled)。
//
// 归属用户技能域,非 mesh 装配族(boot 接线审计 bootFiles 只含 start.go/core.go,
// 本文件不在其 scanning 范围,刻意不扩表)。
const meshRunbookSkillDirName = "mesh-runbook"

// meshRunbookHome 与 peerMCPHome 同款的测试注入点:生产走 agentHome()。
var meshRunbookHome = agentHome

// MeshRunbookInstallResult 安装结果(诚实回显,启动位只按此记日志)。
type MeshRunbookInstallResult struct {
	// Installed true=本次新写或替换落盘;false=幂等跳过(内容未变)或写失败(见 Error)。
	Installed bool
	// Skipped 非空 = 本次跳过原因("agentcore skills disabled"/"agent home unavailable")。
	Skipped string
	// Error 非空 = 失败原因(嵌入内容读取失败,或安装器主体回填的整技能跳过原因——
	// 预检不过/建目录或写文件失败;只 Warn 不阻断)。
	Error string
}

// MeshRunbookSkillContent 取 runbook SKILL.md 源真值字节(embed,二进制自带)。
// mesh-runbook 自此只是产品技能目录嵌入集里的一个顶层目录,不再有单文件 embed。
func MeshRunbookSkillContent() ([]byte, error) {
	return fs.ReadFile(app.ProductSkillsFS, productSkillsEmbedFile(meshRunbookSkillDirName, productSkillEntryName))
}

// EnsureMeshRunbookInstalled mesh-runbook 单技能安装入口(产品知识库批次 2 之后为
// test-only,boot 挂点改调 EnsureProductSkillsInstalled):
// 按 embed 源真值对齐 ~/.claude/skills/mesh-runbook/SKILL.md。结果只由调用方
// 记日志,本函数自身不抛、不阻断。
func EnsureMeshRunbookInstalled() MeshRunbookInstallResult {
	content, err := MeshRunbookSkillContent()
	if err != nil {
		res := MeshRunbookInstallResult{Error: fmt.Sprintf("read embedded SKILL.md: %v", err)}
		logger.Warn("mesh-runbook: install failed err=" + res.Error)
		return res
	}
	return ensureMeshRunbookInstalledFor(meshRunbookHome(), content)
}

// ensureMeshRunbookInstalledFor 安装入口(home/content 注入缝,测试直测)。
// 薄包装:用注入的内容构造一个只含 mesh-runbook/SKILL.md 的内存 FS,走多文件
// 安装器主体。不触发 codex AGENTS.md 托管块——那会写出只含 mesh-runbook 的索引。
func ensureMeshRunbookInstalledFor(home string, content []byte) MeshRunbookInstallResult {
	skills, _, err := loadProductSkills(fstest.MapFS{
		productSkillsEmbedFile(meshRunbookSkillDirName, productSkillEntryName): &fstest.MapFile{Data: content},
	})
	if err != nil {
		res := MeshRunbookInstallResult{Error: fmt.Sprintf("build in-memory skills: %v", err)}
		logger.Warn("mesh-runbook: install failed err=" + res.Error)
		return res
	}
	res := ensureProductSkillsInstalledFor(home, skills)
	return MeshRunbookInstallResult{Installed: res.Installed, Skipped: res.Skipped, Error: res.Error}
}
