package services

// SUB-08 工作区隔离测试：真实 git 仓上验证 worktree 生命周期与隔离语义
// （并行写同名文件互不可见、主工作区干净、收尾清理、回退告知文案）。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupWorktreeRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q")
	run("config", "user.email", "test@aliang.one")
	run("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "init")
	return dir
}

func TestWorktreeCreateAndIsolation(t *testing.T) {
	repo := setupWorktreeRepo(t)
	wt, ok := worktreeCreate(repo, "task-1")
	if !ok {
		t.Fatal("worktreeCreate failed")
	}
	if wt == "" || !strings.Contains(wt, ".aliang-wt") {
		t.Fatalf("unexpected wt path %q", wt)
	}
	// 隔离语义：在 worktree 改同名文件，主工作区不可见。
	if err := os.WriteFile(filepath.Join(wt, "shared.txt"), []byte("changed in worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	main, err := os.ReadFile(filepath.Join(repo, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(main) != "base\n" {
		t.Fatalf("main workspace polluted: %q", main)
	}
	wtFile, err := os.ReadFile(filepath.Join(wt, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(wtFile) != "changed in worktree\n" {
		t.Fatalf("worktree change missing: %q", wtFile)
	}
	// diff 摘要能看到变更。
	if diff := worktreeDiff(repo, wt); !strings.Contains(diff, "shared.txt") {
		t.Fatalf("diff stat missing shared.txt: %q", diff)
	}
	// 清理后主工作区仍干净、worktree 目录消失。
	worktreeRemove(repo, wt)
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree dir still exists after remove")
	}
	main, err = os.ReadFile(filepath.Join(repo, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(main) != "base\n" {
		t.Fatalf("main workspace polluted after remove: %q", main)
	}
}

func TestWorktreeCreateFailureFallsBack(t *testing.T) {
	// 非 git 目录 → 创建失败，调用方回退共享目录（不 fail-closed）。
	dir := t.TempDir()
	if wt, ok := worktreeCreate(dir, "task-x"); ok {
		t.Fatalf("expected failure on non-git dir, got wt=%q", wt)
	}
	if strings.TrimSpace(worktreeFallbackNote()) == "" {
		t.Fatal("fallback note must not be empty")
	}
	// 空 projectPath 同样失败。
	if _, ok := worktreeCreate("", "task-y"); ok {
		t.Fatal("expected failure on empty projectPath")
	}
}

func TestWorktreeReportBlock(t *testing.T) {
	with := worktreeReportBlock("/x/.aliang-wt/t1", " shared.txt | 2 +-")
	if !strings.Contains(with, "主工作区未受影响") || !strings.Contains(with, "shared.txt") {
		t.Fatalf("report block missing parts: %q", with)
	}
	empty := worktreeReportBlock("/x/.aliang-wt/t2", "")
	if !strings.Contains(empty, "无文件变更") {
		t.Fatalf("empty diff note missing: %q", empty)
	}
	share := worktreeReportBlock("", "")
	if share != "" {
		t.Fatalf("shared-dir run must not carry isolation note: %q", share)
	}
}

func TestWorktreeSanitizeTaskID(t *testing.T) {
	if got := worktreeSanitizeTaskID("agentcore-1/2\\3 x"); strings.ContainsAny(got, "/\\ ") {
		t.Fatalf("unsafe chars survived: %q", got)
	}
	if worktreeSanitizeTaskID("///") == "" {
		t.Fatal("empty id must fall back to timestamp")
	}
}

func TestAgentCoreSubagentFrontmatterWorktree(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("iso.md", "---\nname: iso\ndescription: 隔离写任务\nworktree: true\n---\n做点事")
	def, _ := agentCoreSubagentFrontmatter(filepath.Join(dir, "iso.md"), "---\nname: iso\ndescription: 隔离写任务\nworktree: true\n---\n做点事")
	if !def.Worktree {
		t.Fatalf("worktree flag not parsed: %+v", def)
	}
	def2, _ := agentCoreSubagentFrontmatter(filepath.Join(dir, "plain.md"), "---\nname: plain\n---\n共享")
	if def2.Worktree {
		t.Fatalf("default must be shared-dir: %+v", def2)
	}
}
