//go:build linux

package services

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// injectExternalTUIEscape 往 TUI 进程的终端注入一个真正的 Esc 键（TIOCSTI）。
//
// 为什么不是 SIGINT（2026-12-14 真机对照实验，Claude Code 2.1.286）：对正在跑
// 命令的 TUI `kill -INT`，TUI **直接退出**——连用户开着的终端会话一起没了；而
// 往终端送一个 Esc 键只中断当前回合，TUI 留在提示符。停止契约一直是「一次 Esc，
// TUI 保持打开」，SIGINT 只是当年的近似，新版本不成立。
//
// 路径：/proc/<pid>/fd/0 → 该进程的 controlling tty（pty slave）；重新打开它拿
// 一个 fd，对 fd 做 TIOCSTI 把 ESC 送进线路层——由前台进程组（TUI）读到，效果与
// 用户按键一致。只认 /dev/pts/* 与 /dev/tty*，别的（管道/文件）一律拒绝。
//
// 内核 ≥6.2 把 TIOCSTI 收紧到 CAP_SYS_ADMIN（EPERM），非 Linux 走另一个文件——
// 两种情况调用方都回落 SIGINT（旧行为，至少仍能停下回合）。
func injectExternalTUIEscape(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid pid %d", pid)
	}
	tty, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/0", pid))
	if err != nil {
		return fmt.Errorf("read stdin target of pid %d: %w", pid, err)
	}
	if !strings.HasPrefix(tty, "/dev/pts/") && !strings.HasPrefix(tty, "/dev/tty") {
		return fmt.Errorf("pid %d stdin is not a tty: %s", pid, tty)
	}
	f, err := os.OpenFile(tty, os.O_WRONLY|unix.O_NOCTTY, 0)
	if err != nil {
		return fmt.Errorf("open tty %s: %w", tty, err)
	}
	defer f.Close()
	ch := byte(0x1b)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), unix.TIOCSTI, uintptr(unsafe.Pointer(&ch))); errno != 0 {
		return fmt.Errorf("TIOCSTI on %s: %w", tty, errno)
	}
	return nil
}
