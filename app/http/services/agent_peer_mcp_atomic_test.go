package services

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 带权限的原子写入口(spec §6、§8):perm 只作用于新建文件;目标已存在时权限不变;
// 旧入口(权限 0600 的薄包装)行为与改动前逐字节一致。
// Windows 上 chmod 只影响只读位,权限断言不成立,整条跳过。
func TestWritePeerMCPFileAtomicModePermAppliesToNewFileOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的文件权限语义不同")
	}
	dir := t.TempDir()

	fresh := filepath.Join(dir, "AGENTS.md")
	if err := writePeerMCPFileAtomicMode(fresh, []byte("a"), 0o644); err != nil {
		t.Fatalf("write fresh: %v", err)
	}
	assertAtomicWritePerm(t, fresh, 0o644)
	if got, _ := os.ReadFile(fresh); string(got) != "a" {
		t.Fatalf("内容不符: %q", got)
	}

	legacy := filepath.Join(dir, "legacy.json")
	if err := writePeerMCPFileAtomic(legacy, []byte("{}")); err != nil {
		t.Fatalf("legacy write: %v", err)
	}
	assertAtomicWritePerm(t, legacy, 0o600)

	// 已存在文件的权限用 Chmod 显式设定:os.WriteFile 的 mode 会吃 umask(022 下
	// 0664 会落成 0644),那样用例测的就不是「保留原权限」了。
	kept := filepath.Join(dir, "kept.md")
	if err := os.WriteFile(kept, []byte("old"), 0o640); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Chmod(kept, 0o640); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if err := writePeerMCPFileAtomicMode(kept, []byte("new"), 0o644); err != nil {
		t.Fatalf("rewrite kept: %v", err)
	}
	assertAtomicWritePerm(t, kept, 0o640)
	if got, _ := os.ReadFile(kept); string(got) != "new" {
		t.Fatalf("已存在文件的内容应被替换: %q", got)
	}

	strict := filepath.Join(dir, "strict.md")
	if err := os.WriteFile(strict, []byte("old"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := writePeerMCPFileAtomicMode(strict, []byte("new"), 0o644); err != nil {
		t.Fatalf("rewrite strict: %v", err)
	}
	assertAtomicWritePerm(t, strict, 0o600) // 不放宽用户设成 0600 的文件

	legacyKept := filepath.Join(dir, "legacy-kept.json")
	if err := os.WriteFile(legacyKept, []byte("old"), 0o664); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Chmod(legacyKept, 0o664); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if err := writePeerMCPFileAtomic(legacyKept, []byte("new")); err != nil {
		t.Fatalf("legacy rewrite: %v", err)
	}
	assertAtomicWritePerm(t, legacyKept, 0o664)
}

// 两个入口都不建父目录(与改动前一致)。
func TestWritePeerMCPFileAtomicModeDoesNotCreateParentDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no", "such", "dir", "x.json")
	if err := writePeerMCPFileAtomicMode(missing, []byte("{}"), 0o644); err == nil {
		t.Fatal("目录不存在应报错,而不是悄悄建目录")
	}
	if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
		t.Fatalf("不得建父目录, stat err=%v", err)
	}
}

func assertAtomicWritePerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s 权限 = %o, want %o", path, got, want)
	}
}
