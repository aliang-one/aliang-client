package services

// vibe_sessions_window_dropped 日志去重(2026-12-03):每次收集周期(约 20s)
// 相同的 dropped 数重复刷 Info 是日志噪音——窗口出清是一次性事实,计数不变
// 就不该重复说。观测目标(「会话去哪了」生产可答)保住:计数变化时必报。

import "testing"

func TestAgentVibeWindowDropLogDedupesUnchangedCount(t *testing.T) {
	resetAgentVibeWindowDropLogForTest()

	if !agentVibeWindowDropLogShouldEmit(437) {
		t.Fatal("first emission must log")
	}
	if agentVibeWindowDropLogShouldEmit(437) {
		t.Fatal("same dropped count must NOT log again (noise)")
	}
	// 计数变化(有会话落窗/回窗)必须重新报——观测目标不丢。
	if !agentVibeWindowDropLogShouldEmit(438) {
		t.Fatal("changed dropped count must log")
	}
	if agentVibeWindowDropLogShouldEmit(438) {
		t.Fatal("same dropped count must NOT log again after change")
	}
}

func TestAgentVibeWindowDropLogFallsBackToZero(t *testing.T) {
	resetAgentVibeWindowDropLogForTest()
	// 出清归零后再次增长:437→0→437,第二次 437 必须重新报。
	if !agentVibeWindowDropLogShouldEmit(437) {
		t.Fatal("first emission must log")
	}
	if !agentVibeWindowDropLogShouldEmit(0) {
		t.Fatal("zero must log (window fully drained)")
	}
	if !agentVibeWindowDropLogShouldEmit(437) {
		t.Fatal("re-growth after zero must log again")
	}
}
