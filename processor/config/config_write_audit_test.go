package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDiffMeshConfigDetectsFallbackFlip fallback.enable 翻转必须被审计
// 捕获(2026-12-04 0.196 真机:无操作时段被改成 false,搭桥出口静默失效)。
func TestDiffMeshConfigDetectsFallbackFlip(t *testing.T) {
	prev := &Config{Customer: &CustomerConfig{Mesh: &MeshConfig{
		Enable:   boolPtr(true),
		Fallback: &MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"},
	}}}
	flipped := &Config{Customer: &CustomerConfig{Mesh: &MeshConfig{
		Enable:   boolPtr(true),
		Fallback: &MeshFallbackConfig{Enable: boolPtr(false), NextHop: "dev-b"},
	}}}
	got := diffMeshConfig(prev, flipped)
	if len(got) != 1 || got[0] != "mesh.fallback.enable: true -> false" {
		t.Fatalf("diffMeshConfig() = %v, want [mesh.fallback.enable: true -> false]", got)
	}
}

// TestDiffMeshConfigNoChangeOnSame 无变化必须零输出(正常保存不能刷屏)。
func TestDiffMeshConfigNoChangeOnSame(t *testing.T) {
	cfg := func() *Config {
		return &Config{Customer: &CustomerConfig{Mesh: &MeshConfig{
			Enable:   boolPtr(true),
			Fallback: &MeshFallbackConfig{Enable: boolPtr(true), NextHop: "dev-b"},
		}}}
	}
	if got := diffMeshConfig(cfg(), cfg()); len(got) != 0 {
		t.Fatalf("diffMeshConfig(same) = %v, want empty", got)
	}
}

// TestLogMeshConfigChangesDoesNotPanic 旧文件缺失/损坏时审计静默跳过,
// 不能影响正常保存路径。
func TestLogMeshConfigChangesDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	// 文件不存在
	logMeshConfigChanges(filepath.Join(dir, "missing.json"), &Config{})
	// 文件损坏
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	logMeshConfigChanges(corrupt, &Config{})
	// 有变化:不 panic 即可(日志输出不在此断言)
	valid := filepath.Join(dir, "valid.json")
	old := `{"customer":{"mesh":{"enable":true,"fallback":{"enable":true,"next_hop":"dev-b"}}}}`
	if err := os.WriteFile(valid, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	logMeshConfigChanges(valid, &Config{Customer: &CustomerConfig{Mesh: &MeshConfig{
		Enable:   boolPtr(true),
		Fallback: &MeshFallbackConfig{Enable: boolPtr(false), NextHop: "dev-b"},
	}}})
}
