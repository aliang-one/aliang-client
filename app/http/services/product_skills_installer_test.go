package services

import (
	"io/fs"
	"testing"

	"aliang.one/nursorgate/app"
)

// 目录嵌入是安装器的源真值:mesh-runbook 必须仍是 ProductSkillsFS 里的一个
// 顶层目录(SKILL.md 可读),否则 Task 3 起的安装器与既有 8 个 runbook 测试全断。
func TestProductSkillsFSCarriesMeshRunbook(t *testing.T) {
	entry, err := fs.ReadFile(app.ProductSkillsFS, "assets/skills/mesh-runbook/SKILL.md")
	if err != nil {
		t.Fatalf("嵌入集缺 mesh-runbook/SKILL.md: %v", err)
	}
	got, err := MeshRunbookSkillContent()
	if err != nil || string(got) != string(entry) {
		t.Fatalf("MeshRunbookSkillContent 应从 ProductSkillsFS 读到同一份字节 err=%v", err)
	}
}
