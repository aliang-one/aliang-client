//go:build !windows

package agentcore

import (
	"os"
	"strconv"
	"strings"
)

// HostedTreeOwnerEnv 托管子进程树的环境标记(RUN-03):值 = 启动它的 agent 进程
// pid,子孙进程继承。agent 启动时据此找出「owner 已死」的孤儿树整组杀掉
// (services.ReapOrphanedHostedTrees)——agent 被 SIGKILL / OOM 杀死时没人替它
// kill 进程组,工具 shell / 内核 CLI 会变孤儿继续跑(还会继续改文件)。
// 不经 systemd 的 POSIX 环境(macOS / 手动 `aliang agent`)没有 cgroup 兜底,靠
// 这道标记;systemd 托管的部署由 KillMode=control-group 先一步收走。无标记的
// 独立进程与系统服务不受影响。
const HostedTreeOwnerEnv = "ALIANG_HOSTED_TREE_OWNER"

// MarkHostedEnv 给子进程环境写入 owner 标记。env 为 nil 时取当前进程环境
// (与 exec 的 nil=继承语义等价),保证继承路径也带标记。已有同键条目(本进程
// 自己是从别的 agent 继承来的陈旧标记)先剔除,恒只留一条、值 = 本进程 pid。
func MarkHostedEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	prefix := HostedTreeOwnerEnv + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+strconv.Itoa(os.Getpid()))
}
