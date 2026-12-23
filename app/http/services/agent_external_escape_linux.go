//go:build linux

package services

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// injectExternalTUIEscape 往 TUI 进程的终端注入一次真正的 Esc 键。
//
// 为什么不是 SIGINT（2026-12-14 真机对照，Claude Code 2.1.286）：对 TUI 进程
// `kill -INT`——无论回合正在跑命令、还在思考、还是 idle——TUI 都**直接退出**，
// 等于杀掉用户开着的终端会话；而往终端送一个 Esc 键只中断当前回合，TUI 留在
// 提示符。停止契约是「一次 Esc，TUI 保持打开」。
//
// 为什么不是 TIOCSTI（同日真机）：内核要求调用进程的控制终端就是目标 tty，
// 否则 EPERM（agent 是 systemd 用户服务，没有控制终端）。
//
// 守护进程能往另一个进程的终端送按键的，只有它的终端复用器：TUI 跑在 tmux
// pane 里时，pane 的 pty master 在 tmux 服务器手里，`tmux send-keys Escape`
// 等价于用户按键。/proc/<pid>/fd/0 给出 TUI 的 tty，再在本用户的 tmux socket
// 里按 pane_tty 反查 pane。不在 tmux 里（裸 ssh pty / 本地终端窗口）→ 如实返回
// 不支持，调用方向用户说明「请到终端按 Esc」；绝不回落 SIGINT。
var (
	// tmuxPaneLookup 由 tty 找 (socket, paneID)；测试可替换。
	tmuxPaneLookup = tmuxPaneForTty
	// tmuxSendEscape 往指定 pane 送 Esc；测试可替换。
	tmuxSendEscape = tmuxSendEscapeKey

	tmuxCommandTimeout = 3 * time.Second
	tmuxPaneIDRe       = regexp.MustCompile(`^%[0-9]+$`)
	tmuxSocketNameRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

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
	return injectEscapeIntoTty(tty)
}

// injectEscapeIntoTty 是可测内核：由 tty 反查 tmux pane、校验目标、送 Esc。
// 测试用桩替换 tmuxPaneLookup / tmuxSendEscape，不依赖真实 tmux 与 /proc。
func injectEscapeIntoTty(tty string) error {
	socket, paneID, err := tmuxPaneLookup(tty)
	if err != nil {
		return err
	}
	if !validTmuxSocketPath(socket) || !tmuxPaneIDRe.MatchString(paneID) {
		return fmt.Errorf("refusing tmux target socket=%q pane=%q", socket, paneID)
	}
	return tmuxSendEscape(socket, paneID)
}

// tmuxSocketDirs 是本用户 tmux socket 可能所在的目录：默认 /tmp/tmux-<uid>，
// 设了 TMUX_TMPDIR 则在 $TMUX_TMPDIR/tmux-<uid>。
func tmuxSocketDirs() []string {
	base := strings.TrimSpace(os.Getenv("TMUX_TMPDIR"))
	if base == "" {
		base = "/tmp"
	}
	return []string{filepath.Join(base, fmt.Sprintf("tmux-%d", os.Getuid()))}
}

// validTmuxSocketPath 只认「本用户的 tmux socket 目录 + 合法 socket 名」——
// socket 路径会作为 argv 交给 tmux -S，不能吃任意路径。
func validTmuxSocketPath(socket string) bool {
	for _, dir := range tmuxSocketDirs() {
		if strings.HasPrefix(socket, dir+string(os.PathSeparator)) &&
			tmuxSocketNameRe.MatchString(strings.TrimPrefix(socket, dir+string(os.PathSeparator))) {
			return true
		}
	}
	return false
}

// tmuxPaneForTty 在本用户的 tmux socket 里找 pane_tty == tty 的 pane。
// 单个 socket 列不动（没起 / 权限）就跳过，全都没有才算找不到。
func tmuxPaneForTty(tty string) (string, string, error) {
	for _, dir := range tmuxSocketDirs() {
		sockets, _ := filepath.Glob(filepath.Join(dir, "*"))
		for _, socket := range sockets {
			ctx, cancel := context.WithTimeout(context.Background(), tmuxCommandTimeout)
			out, err := exec.CommandContext(ctx, "tmux", "-S", socket, "list-panes", "-a",
				"-F", "#{pane_tty}\t#{pane_id}").Output()
			cancel()
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(out), "\n") {
				parts := strings.Split(strings.TrimSpace(line), "\t")
				if len(parts) == 2 && strings.TrimSpace(parts[0]) == tty {
					return socket, strings.TrimSpace(parts[1]), nil
				}
			}
		}
	}
	return "", "", fmt.Errorf("no tmux pane owns tty %s", tty)
}

func tmuxSendEscapeKey(socket, paneID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), tmuxCommandTimeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "tmux", "-S", socket, "send-keys",
		"-t", paneID, "Escape").CombinedOutput(); err != nil {
		return fmt.Errorf("tmux send-keys: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
