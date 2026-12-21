package services

// Task 5b：撞锁分支 scan 循环接线的调用级测试（spec 2026-12-20 §4.2/§4.3）。
// 纯函数面（codexQueueToExternalThread/codexAwaitResponse）已由 queue_add_test 覆盖；
// 这里用 shell 假 codex 把 runCodexAppServer 整条链跑通：initialize(experimentalApi)
// → thread/resume 撞单写者锁 → steer clear+close → thread/queue/add → 4 字段回填
// → done: 返回 agentAIRunQueuedRemote。杀掉「experimentalApi 改 nil」变异与分支接线断链。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFakeCodexWriterConflictForTest(t *testing.T, binDir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake codex app-server shell is POSIX-only")
	}
	// 每行 stdin 先落日志再回响应：Go 侧拿到响应时日志必已含该行。
	script := `#!/bin/sh
if [ "$1" != "app-server" ]; then
  echo "expected codex app-server, got: $*" >&2
  exit 2
fi
log="${ALIANG_FAKE_CODEX_STDIN_LOG:?}"
thread="${ALIANG_FAKE_CODEX_THREAD:?}"
queue_mode="${ALIANG_FAKE_CODEX_QUEUE_MODE:-ok}"
while IFS= read -r line; do
  printf '%s\n' "$line" >>"$log"
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":0,"result":{"userAgent":"fake-codex","codexHome":"/tmp","platformFamily":"unix","platformOs":"macos"}}\n'
      ;;
    *'"method":"thread/resume"'*|*'"method":"thread/fork"'*)
      printf '{"id":1,"error":{"code":-32600,"message":"thread-store conflict: thread %s already has an active writer"}}\n' "$thread"
      ;;
    *'"method":"thread/queue/add"'*)
      case "$queue_mode" in
        reject) printf '{"id":6,"error":{"code":-32600,"message":"thread not loaded"}}\n' ;;
        *)      printf '{"id":6,"result":{"queuedSubmission":{"id":"qs_x","clientUserMessageId":"m1","input":[]}}}\n' ;;
      esac
      ;;
  esac
done
`
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(script), 0o700); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
}

func fakeCodexStdinLines(t *testing.T, logPath string) (lines []string) {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read stdin log: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestRunCodexAppServerWriterConflictQueuesRemote(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t) // 顺带把 HOME 钉到临时目录
	binDir := t.TempDir()
	writeFakeCodexWriterConflictForTest(t, binDir)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ALIANG_FAKE_CODEX_THREAD", codexRolloutTestThreadID)

	tests := []struct {
		name         string
		forkFrom     string // 非空 → thread/fork 路径，必须不投递
		queueMode    string
		wantOutcome  agentAIRunOutcome
		wantMethods  string // 逗号分隔的 stdin method 序列
		wantQueuedID string
	}{
		{
			name: "resume conflict queues remote and backfills the receipt", queueMode: "ok",
			wantOutcome: agentAIRunQueuedRemote,
			wantMethods: "initialize,initialized,thread/resume,thread/queue/add", wantQueuedID: "qs_x",
		},
		{
			name: "queue/add rejected falls back to thread busy", queueMode: "reject",
			wantOutcome: agentAIRunThreadBusy,
			wantMethods: "initialize,initialized,thread/resume,thread/queue/add",
		},
		{
			name: "fork conflict never queues (fresh fallback owns that path)", forkFrom: codexRolloutTestThreadID, queueMode: "ok",
			wantOutcome: agentAIRunThreadBusy,
			wantMethods: "initialize,initialized,thread/fork",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "stdin.log")
			t.Setenv("ALIANG_FAKE_CODEX_STDIN_LOG", logPath)
			t.Setenv("ALIANG_FAKE_CODEX_QUEUE_MODE", tt.queueMode)

			// 探针注入点：返回一个真实临时文件的字节 size，断言回填的就是它。
			rolloutPath := filepath.Join(t.TempDir(), "rollout-2026-12-20T09-59-14-"+codexRolloutTestThreadID+".jsonl")
			if err := os.WriteFile(rolloutPath, []byte("{\"type\":\"session_meta\",\"payload\":{}}\n"), 0o600); err != nil {
				t.Fatalf("write rollout: %v", err)
			}
			info, err := os.Stat(rolloutPath)
			if err != nil {
				t.Fatalf("stat rollout: %v", err)
			}
			overrideCodexRolloutTurnProbe(t, rolloutPath, info.Size(), false)

			m := newAgentAIManager()
			defer m.closeAll()
			mu, events, writer := captureAIWriter(t)

			run := agentAIRun{
				sessionID: "sess-wc", runID: "run-wc-1", messageID: "msg-wc-1", runSeq: 7,
				provider: "codex", mode: "agent", projectPath: projectPath, prompt: "继续",
				resumeSessionID: codexRolloutTestThreadID, forkFromSessionID: strings.TrimSpace(tt.forkFrom),
			}
			// 会话在册且 runSeq 匹配，setCodexSteerControl 才会挂 control——否则
			// 「codexSteer == nil」平凡成立，断言不到 clear。
			m.mu.Lock()
			m.sessions[run.sessionID] = &agentAISession{id: run.sessionID, runSeq: run.runSeq, projectPath: projectPath}
			m.mu.Unlock()

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			outcome := m.runCodexAppServer(ctx, &run, writer)
			if outcome != tt.wantOutcome {
				t.Fatalf("outcome = %d, want %d (ai.error frames: %+v)", outcome, tt.wantOutcome, findAIEvents(mu, events, "ai.error"))
			}

			lines := fakeCodexStdinLines(t, logPath)
			var methods []string
			for _, line := range lines {
				var head struct {
					Method string `json:"method"`
				}
				if err := json.Unmarshal([]byte(line), &head); err != nil {
					t.Fatalf("stdin line not JSON: %q", line)
				}
				methods = append(methods, head.Method)
			}
			if got := strings.Join(methods, ","); got != tt.wantMethods {
				t.Fatalf("stdin methods = %q, want %q", got, tt.wantMethods)
			}

			// §2 E9：initialize 必须声明 experimentalApi（kills the nil mutation）。
			var init struct {
				Params struct {
					Capabilities map[string]bool `json:"capabilities"`
				} `json:"params"`
			}
			if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
				t.Fatalf("initialize line: %v", err)
			}
			if !init.Params.Capabilities["experimentalApi"] {
				t.Fatalf("initialize must declare capabilities.experimentalApi=true, got %q", lines[0])
			}

			// §4.3(b)：撞锁后 steer 通道必须已摘（clearRunning 太晚）。
			m.mu.Lock()
			steer := m.sessions[run.sessionID].codexSteer
			m.mu.Unlock()
			if steer != nil {
				t.Fatal("session.codexSteer must be nil after writer conflict")
			}
			// pass 内不发终态帧。
			for _, typ := range []string{"ai.error", "ai.done", "ai.status"} {
				if got := findAIEvents(mu, events, typ); len(got) != 0 {
					t.Fatalf("conflict path must not emit %s: %+v", typ, got)
				}
			}

			if tt.wantOutcome != agentAIRunQueuedRemote {
				if run.remoteQueuedID != "" || run.remoteRolloutPath != "" || run.remoteRolloutOffset != 0 || run.remoteBehindTurn {
					t.Fatalf("non-queued outcome must leave remote fields zero, got %+v", run)
				}
				return
			}
			if run.remoteQueuedID != tt.wantQueuedID || run.remoteBehindTurn {
				t.Fatalf("remote receipt = queued %q behind %v, want %q/false", run.remoteQueuedID, run.remoteBehindTurn, tt.wantQueuedID)
			}
			if run.remoteRolloutPath != rolloutPath || run.remoteRolloutOffset != info.Size() {
				t.Fatalf("rollout receipt = %q/%d, want %q/%d", run.remoteRolloutPath, run.remoteRolloutOffset, rolloutPath, info.Size())
			}
			var add struct {
				ID     int `json:"id"`
				Params struct {
					ThreadID            string `json:"threadId"`
					ClientUserMessageID string `json:"clientUserMessageId"`
				} `json:"params"`
			}
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &add); err != nil {
				t.Fatalf("queue/add line: %v", err)
			}
			if add.ID != codexQueueAddRequestID || add.Params.ThreadID != codexRolloutTestThreadID || add.Params.ClientUserMessageID != "msg-wc-1" {
				t.Fatalf("queue/add = id %d thread %q msg %q", add.ID, add.Params.ThreadID, add.Params.ClientUserMessageID)
			}
		})
	}
}
