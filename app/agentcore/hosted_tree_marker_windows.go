//go:build windows

package agentcore

// HostedTreeOwnerEnv 与 POSIX 同名常量(仅编译占位):Windows 上托管树靠
// Job Object(KILL_ON_JOB_CLOSE)在 agent 退出时由内核整树回收,不需要环境
// 标记,也不做启动期清理。
const HostedTreeOwnerEnv = "ALIANG_HOSTED_TREE_OWNER"

// MarkHostedEnv Windows 为 no-op:环境原样返回。
func MarkHostedEnv(env []string) []string { return env }
