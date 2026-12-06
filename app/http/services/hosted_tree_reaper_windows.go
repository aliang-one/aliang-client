//go:build windows

package services

// ReapOrphanedHostedTrees Windows 为 no-op:托管树由 Job Object
// (KILL_ON_JOB_CLOSE)在 agent 退出时由内核整树回收,不需要启动期清理。
func ReapOrphanedHostedTrees() int { return 0 }
