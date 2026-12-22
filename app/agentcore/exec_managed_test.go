//go:build darwin || linux

package agentcore

import (
	"os/exec"
	"testing"
)

// TestPrepareManagedCommandSetsProcessGroup PrepareManagedCommand 必须给
// cmd 配 Setpgid(子进程成为组长),收尾才能 kill(-pid) 组杀整树。
func TestPrepareManagedCommandSetsProcessGroup(t *testing.T) {
	cmd := exec.Command("echo", "hi")
	tree := PrepareManagedCommand(cmd)
	if tree == nil {
		t.Fatal("tree = nil, want non-nil")
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatal("Setpgid 未设置,组杀会失效")
	}
}

// TestKillManagedCommandNilSafe nil cmd / 未启动的 cmd 不得 panic。
func TestKillManagedCommandNilSafe(t *testing.T) {
	KillManagedCommand(nil, nil)
	KillManagedCommand(exec.Command("echo", "hi"), nil) // Process == nil
}
