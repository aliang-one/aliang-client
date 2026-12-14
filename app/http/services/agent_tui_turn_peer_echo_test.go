package services

// CC 2.1.286 把 peer 注入的 user 行标成 isMeta + turnOrigin=peer（2026-12-14 真机
// transcript 实测）。它就是本回合的回显：分类器若按 isMeta 一律忽略，held 观测的
// 提前放行与起跑确认都认不出自己的回合——注入后固定等满 3s 窗口才放行（SYNC-12
// 点名的缺陷），回显帧也发不出。本地命令回显（isMeta、非 peer）仍必须忽略。

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 真机 transcript 原行形态（裁剪）：isMeta=true、turnOrigin=peer、content 是带
// 说明前缀的 peer 消息，我们注入的原文夹在中间。
const peerEchoRow = `{"type":"user","isMeta":true,"isSidechain":false,"promptSource":"system","turnOrigin":"peer","origin":{"kind":"peer","msg_id":"49fe4f6f-01fc-45b9-a5dc-1ccc276968bc"},"message":{"role":"user","content":"Another Claude session sent a message:\n只回复两个字：收到\n\nThis came from another Claude session — not typed by your user, but very likely working on their behalf."},"uuid":"c8cf3cc3-1cb4-460d-a69d-1e14a254a454"}`

const localCommandMetaRow = `{"type":"user","isMeta":true,"isSidechain":false,"message":{"role":"user","content":"<local-command-stdout>clear</local-command-stdout>"},"uuid":"d1"}`

func TestClassifyTranscriptLinePeerEchoIsUserEcho(t *testing.T) {
	if got := classifyTranscriptLine([]byte(peerEchoRow)); got != transcriptUserEcho {
		t.Fatalf("peer 注入行应按用户回显分类, got %v", got)
	}
	if !ownEchoMatcher("只回复两个字：收到")([]byte(peerEchoRow)) {
		t.Fatal("peer 注入行应被本回合回显匹配器认出")
	}
	// 本地命令回显（isMeta、非 peer）照旧忽略——放出来会把 TUI 的本地命令当成
	// 对话回显到手机。
	if got := classifyTranscriptLine([]byte(localCommandMetaRow)); got != transcriptIgnore {
		t.Fatalf("本地命令 isMeta 行应忽略, got %v", got)
	}
}

// held 观测读到本回合回显即放行：健康回合不得等满固定窗口（SYNC-12 真机：
// 起跑后 3.0s 才放行 = 注入到首个可见输出 3.3s 的全部来源）。
func TestTUITurnHeldWatchReleasesOnPeerEcho(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(path, []byte(peerEchoRow+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	held := tuiTurnHeldWatch(context.Background(), path, 0, 3*time.Second, ownEchoMatcher("只回复两个字：收到"))
	if held {
		t.Fatal("读到本回合回显不应判扣留")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("读到本回合回显应立即放行, 实际等了 %v", elapsed)
	}
}
