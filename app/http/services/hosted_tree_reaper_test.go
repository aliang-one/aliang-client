//go:build !windows

package services

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"aliang.one/nursorgate/app/agentcore"
)

// RUN-03:启动期清理上一进程遗留的托管树——owner 已死的标记进程整组杀掉;
// 本进程的树 / 无标记的独立进程 / owner 仍活的树都不碰(验收:「独立启动的
// 同名进程和系统服务继续运行」)。
func TestReapOrphanedHostedTrees(t *testing.T) {
	// 一个确定已死的 owner pid。
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatalf("spawn dead owner: %v", err)
	}
	deadPID := dead.Process.Pid

	start := func(env []string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command("bash", "-c", "sleep 30")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Env = env
		if err := cmd.Start(); err != nil {
			t.Fatalf("start: %v", err)
		}
		t.Cleanup(func() {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		return cmd
	}
	withOwner := func(owner int) []string {
		return append(os.Environ(), agentcore.HostedTreeOwnerEnv+"="+strconv.Itoa(owner))
	}
	orphan := start(withOwner(deadPID))
	plain := start(os.Environ())          // 独立进程:无标记
	mine := start(withOwner(os.Getpid())) // 本进程的树
	time.Sleep(300 * time.Millisecond)    // 让 sleep 真正跑起来

	if n := ReapOrphanedHostedTrees(); n != 1 {
		t.Fatalf("应只清掉 1 个孤儿组, got %d", n)
	}
	// 孤儿进程在 5s 内被杀并回收(验收窗口)。组长是本测试的子进程:被杀后先成
	// 僵尸,Wait 回收前 kill(-pgid,0) 仍返回成功——所以以 Wait 返回为「已死」判据,
	// 再查组内是否还有残留成员。
	done := make(chan error, 1)
	go func() { done <- orphan.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("孤儿进程 %d(pgid %d) 在 5s 内未被清掉", orphan.Process.Pid, orphan.Process.Pid)
	}
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(-orphan.Process.Pid, 0) != syscall.ESRCH && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if syscall.Kill(-orphan.Process.Pid, 0) != syscall.ESRCH {
		t.Fatalf("孤儿组 %d 仍有残留成员", orphan.Process.Pid)
	}
	// 控制组必须还活着。
	for name, c := range map[string]*exec.Cmd{"无标记独立进程": plain, "本进程的树": mine} {
		if err := syscall.Kill(-c.Process.Pid, 0); err != nil {
			t.Fatalf("%s (pgid %d) 不应被清掉: %v", name, c.Process.Pid, err)
		}
	}
}

func TestHostedTreeOwnerIn(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"PATH=/bin\x00ALIANG_HOSTED_TREE_OWNER=123\x00HOME=/x", 123, true},
		{"  456 sleep 30 ALIANG_HOSTED_TREE_OWNER=456 ", 456, true}, // ps 输出形态
		{"PATH=/bin", 0, false},
		{"ALIANG_HOSTED_TREE_OWNER=abc", 0, false},
		{"ALIANG_HOSTED_TREE_OWNER=", 0, false},
	}
	for _, tc := range cases {
		got, ok := hostedTreeOwnerIn(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("hostedTreeOwnerIn(%q) = (%d,%v), want (%d,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
