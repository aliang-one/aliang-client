//go:build !windows

package services

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"aliang.one/nursorgate/app/agentcore"
	"aliang.one/nursorgate/common/logger"
)

// ReapOrphanedHostedTrees RUN-03:agent 启动时清理上一进程遗留的托管进程树。
//
// 上一进程被 SIGKILL / OOM 杀死时没人替它 kill 进程组,它的工具 shell / 内核
// CLI(及其子孙)变孤儿继续跑——还会继续改文件。每个托管命令启动时都带
// ALIANG_HOSTED_TREE_OWNER=<agent pid> 环境标记(agentcore.MarkHostedEnv,子孙
// 继承);这里找出「owner 已死且不是本进程」的进程,按进程组整组 SIGKILL。
//
// 不受影响的:无标记的独立进程与系统服务(用户另起的同名 claude/sleep 等);
// owner 仍活着的树(另一个 agent 实例在跑——多实例时各自只清自己的);
// 本进程自己的树(下回合照常起)。
//
// systemd 托管的 Linux 部署由 KillMode=control-group 在主进程死亡时先一步
// 收走整 cgroup,这里通常扫不到东西;macOS / 手动 `aliang agent` 没有 cgroup
// 兜底,靠这里。返回清掉的进程组数。
func ReapOrphanedHostedTrees() int {
	self := os.Getpid()
	selfPgid, _ := syscall.Getpgid(self)
	owners := hostedTreeOwners()
	groups := map[int]bool{}
	for pid, owner := range owners {
		if owner <= 0 || owner == self {
			continue
		}
		// owner 还活着(含 EPERM:别的用户起的同名实例)→ 不是孤儿,不碰。
		if err := syscall.Kill(owner, 0); err == nil || err == syscall.EPERM {
			continue
		}
		pgid, err := syscall.Getpgid(pid)
		if err != nil {
			continue // 已退出
		}
		logger.Info(fmt.Sprintf("hosted-tree-reaper: orphan pid=%d owner=%d(dead) pgid=%d", pid, owner, pgid))
		// 防御:绝不杀自己所在的组(agent 自己的 pgid;Systemd 下 == self)。
		if pgid == selfPgid || pgid == self || pgid == 0 {
			continue
		}
		groups[pgid] = true
	}
	for pgid := range groups {
		if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil {
			logger.Warn(fmt.Sprintf("hosted-tree-reaper: kill(-%d) failed: %v", pgid, err))
		}
	}
	return len(groups)
}

// hostedTreeOwners 扫描当前用户可见进程的环境,返回 pid → owner pid。
// Linux 读 /proc/<pid>/environ;macOS 用 `ps -E`(BSD ps 的 e 旗标输出环境)。
// 读不到(权限/短命进程)静默跳过——尽力而为,不阻塞启动。
func hostedTreeOwners() map[int]int {
	out := map[int]int{}
	switch runtime.GOOS {
	case "linux":
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return out
		}
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			raw, err := os.ReadFile("/proc/" + e.Name() + "/environ")
			if err != nil {
				continue
			}
			if owner, ok := hostedTreeOwnerIn(string(raw)); ok {
				out[pid] = owner
			}
		}
	case "darwin":
		cmd := exec.Command("ps", "-axwwE", "-o", "pid=,command=")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return out
		}
		if err := cmd.Start(); err != nil {
			return out
		}
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			pid, err := strconv.Atoi(fields[0])
			if err != nil {
				continue
			}
			if owner, ok := hostedTreeOwnerIn(line); ok {
				out[pid] = owner
			}
		}
		_ = cmd.Wait()
	}
	return out
}

// hostedTreeOwnerIn 从一段环境文本(\0 分隔或 ps 输出)里取 owner pid。
func hostedTreeOwnerIn(envText string) (int, bool) {
	key := agentcore.HostedTreeOwnerEnv + "="
	idx := strings.Index(envText, key)
	if idx < 0 {
		return 0, false
	}
	rest := envText[idx+len(key):]
	// 数字截止:非数字字符(NUL / 空格 / 行尾)即止。
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	owner, err := strconv.Atoi(rest[:end])
	if err != nil {
		return 0, false
	}
	return owner, true
}
