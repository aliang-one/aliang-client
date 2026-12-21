package services

// codex 远程遥控撞锁直投（spec 2026-12-20 §4.2/§4.3）的单元测试：queue/add 的
// params 形状与 queuedSubmission.id 提取、各类失败一律 ok=false 回落、await 对
// 非目标行的跳过与超时、以及 steer 通道 close+clear 后 steer() 诚实 ack
// unsupported。端到端（fake app-server 夹具 → sqlite 消费 → rollout tail）在
// agent_ai_codex_remote_test.go。

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

// overrideCodexRolloutTurnProbe 固定 rollout 探针结果，hermetic 不碰 ~/.codex。
func overrideCodexRolloutTurnProbe(t *testing.T, path string, offset int64, running bool) {
	t.Helper()
	orig := codexRolloutTurnProbe
	codexRolloutTurnProbe = func(threadID string) (string, int64, bool) { return path, offset, running }
	t.Cleanup(func() { codexRolloutTurnProbe = orig })
}

// fakeAwait 回放一行预置的 app-server 响应（与 scan 循环一样经 json.Unmarshal
// 解成 map，id 落成 float64，与生产路径同形）。
func fakeAwait(line string) func(int) (map[string]interface{}, bool) {
	return func(int) (map[string]interface{}, bool) {
		var msg map[string]interface{}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			panic(err)
		}
		return msg, true
	}
}

func TestCodexQueueToExternalThread(t *testing.T) {
	const rolloutPath = "/home/u/.codex/sessions/2026/12/20/rollout-x-thr-1.jsonl"
	const rolloutOffset = int64(4242)
	run := agentAIRun{
		sessionID: "sess-q",
		runID:     "run-q-1",
		messageID: "msg-q-1",
		runSeq:    3,
		prompt:    "继续",
		attachments: []agentAIAttachment{
			{Type: "image", URL: "https://example.com/a.png"},
			{Type: "image", Path: "/tmp/b.png"},
		},
	}
	tests := []struct {
		name       string
		threadID   string
		running    bool
		await      func(wantID int) (map[string]interface{}, bool)
		wantOK     bool
		wantQueued string
		wantBehind bool
	}{
		{
			name:       "idle thread queues and captures receipt",
			threadID:   "thr-1",
			await:      fakeAwait(`{"id":6,"result":{"queuedSubmission":{"id":"qs_abc"}}}`),
			wantOK:     true,
			wantQueued: "qs_abc",
		},
		{
			name:       "running thread queues behind the external turn",
			threadID:   "thr-1",
			running:    true,
			await:      fakeAwait(`{"id":6,"result":{"queuedSubmission":{"id":"qs_def"}}}`),
			wantOK:     true,
			wantQueued: "qs_def",
			wantBehind: true,
		},
		{
			name:     "blank thread id refuses",
			threadID: "   ",
			await:    fakeAwait(`{"id":6,"result":{"queuedSubmission":{"id":"qs_x"}}}`),
		},
		{
			name:     "jsonrpc error falls back",
			threadID: "thr-1",
			await:    fakeAwait(`{"id":6,"error":{"code":-32600,"message":"thread not loaded"}}`),
		},
		{
			name:     "response without queuedSubmission.id falls back",
			threadID: "thr-1",
			await:    fakeAwait(`{"id":6,"result":{}}`),
		},
		{
			name:     "await reports not ok (timeout or EOF) falls back",
			threadID: "thr-1",
			await:    func(int) (map[string]interface{}, bool) { return nil, false },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			overrideCodexRolloutTurnProbe(t, rolloutPath, rolloutOffset, tt.running)
			var sent []map[string]interface{}
			send := func(payload map[string]interface{}) error {
				sent = append(sent, payload)
				return nil
			}
			got, ok := codexQueueToExternalThread(run, tt.threadID, send, tt.await)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v (receipt %+v)", ok, tt.wantOK, got)
			}
			if !tt.wantOK {
				if got != (codexQueuedRemote{}) {
					t.Fatalf("failure must return a zero receipt, got %+v", got)
				}
				if strings.TrimSpace(tt.threadID) == "" && len(sent) != 0 {
					t.Fatalf("blank thread id must refuse before sending, sent %d payload(s)", len(sent))
				}
				return
			}
			if got.queuedSubmissionID != tt.wantQueued || got.behindTurn != tt.wantBehind {
				t.Fatalf("receipt = %+v, want queued=%q behind=%v", got, tt.wantQueued, tt.wantBehind)
			}
			if got.rolloutPath != rolloutPath || got.rolloutOffset != rolloutOffset {
				t.Fatalf("rollout receipt = %q/%d, want probe values %q/%d", got.rolloutPath, got.rolloutOffset, rolloutPath, rolloutOffset)
			}
			// params 形状：method/id/threadId/clientUserMessageId/input；队列消息用
			// 线程自身 model/effort，故不带二者（spec §2 关键推论）。
			if len(sent) != 1 {
				t.Fatalf("sent %d payloads, want exactly 1", len(sent))
			}
			payload := sent[0]
			if payload["method"] != "thread/queue/add" || payload["id"] != codexQueueAddRequestID {
				t.Fatalf("payload = %v/%v, want thread/queue/add id=%d", payload["method"], payload["id"], codexQueueAddRequestID)
			}
			params := mapIf(payload["params"])
			if params["threadId"] != tt.threadID || params["clientUserMessageId"] != "msg-q-1" {
				t.Fatalf("params addressing = %v/%v, want %s/msg-q-1", params["threadId"], params["clientUserMessageId"], tt.threadID)
			}
			for _, banned := range []string{"model", "effort", "approvalPolicy", "approvalsReviewer"} {
				if _, has := params[banned]; has {
					t.Fatalf("queue/add must not carry %q: %v", banned, params)
				}
			}
			wantInput, _ := json.Marshal(codexTurnInput(run))
			gotInput, _ := json.Marshal(params["input"])
			if string(gotInput) != string(wantInput) {
				t.Fatalf("input = %s, want %s", gotInput, wantInput)
			}
			if !strings.Contains(string(gotInput), `"url":"https://example.com/a.png"`) || !strings.Contains(string(gotInput), `"path":"/tmp/b.png"`) {
				t.Fatalf("input lost image blocks: %s", gotInput)
			}
		})
	}
}

func TestCodexQueueToExternalThreadSendFailureSkipsAwait(t *testing.T) {
	overrideCodexRolloutTurnProbe(t, "", 0, false)
	run := agentAIRun{sessionID: "sess-q", messageID: "msg-q-1", runSeq: 3, prompt: "继续"}
	awaited := false
	await := func(int) (map[string]interface{}, bool) {
		awaited = true
		return nil, false
	}
	_, ok := codexQueueToExternalThread(run, "thr-1", func(map[string]interface{}) error {
		return errors.New("stdin closed")
	}, await)
	if ok || awaited {
		t.Fatalf("send failure must return ok=false without awaiting (ok=%v awaited=%v)", ok, awaited)
	}
}

func TestCodexAwaitResponse(t *testing.T) {
	t.Run("skips notifications and unrelated ids until the wanted response", func(t *testing.T) {
		lines := strings.Join([]string{
			`{"method":"thread/tokenUsage/updated","params":{}}`,
			`{"id":"aliang_steer_101","result":{}}`,
			`not json at all`,
			`{"id":6,"result":{"queuedSubmission":{"id":"qs_1"}}}`,
			`{"id":7,"result":{"later":true}}`,
		}, "\n") + "\n"
		scanner := bufio.NewScanner(strings.NewReader(lines))
		msg, ok := codexAwaitResponse(scanner, 6, time.Second)
		if !ok {
			t.Fatal("wanted response present but await reported not ok")
		}
		if got := remoteString(mapIf(mapIf(msg["result"])["queuedSubmission"]), "id"); got != "qs_1" {
			t.Fatalf("queuedSubmission.id = %q, want qs_1", got)
		}
		// 读 goroutine 在命中行即停：后续行留在 scanner 里（生产路径 goto done 不再
		// 读，这里只钉契约）。
		if !scanner.Scan() || !strings.Contains(scanner.Text(), `"id":7`) {
			t.Fatalf("line after the wanted response must remain unread, got %q", scanner.Text())
		}
	})

	t.Run("eof before the wanted response reports not ok", func(t *testing.T) {
		scanner := bufio.NewScanner(strings.NewReader(`{"method":"thread/status/changed"}`))
		if _, ok := codexAwaitResponse(scanner, 6, time.Second); ok {
			t.Fatal("EOF without the wanted response must report not ok")
		}
	})

	t.Run("timeout reports not ok", func(t *testing.T) {
		r, w := io.Pipe()
		defer w.Close()                     // 解除读 goroutine 的阻塞，让它退出
		t.Cleanup(func() { _ = r.Close() }) // io.Pipe 两端都要关，否则读端泄漏
		scanner := bufio.NewScanner(r)
		start := time.Now()
		if _, ok := codexAwaitResponse(scanner, 6, 30*time.Millisecond); ok {
			t.Fatal("silent app-server must time out to not ok")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("timeout not honored, took %s", elapsed)
		}
	})
}

func TestClearCodexSteerControl(t *testing.T) {
	m := newAgentAIManager()
	defer m.closeAll()
	w := newCapturedWriter()
	run := agentAIRun{sessionID: "sess-steer", runID: "run-steer-1", messageID: "msg-steer-1", runSeq: 2}
	control := newAgentAICodexSteerControl(run, nil, w.write)
	m.sessions[run.sessionID] = &agentAISession{id: run.sessionID, runSeq: 2, cancel: func() {}}
	m.setCodexSteerControl(run.sessionID, run.runSeq, control)
	if m.sessions[run.sessionID].codexSteer != control {
		t.Fatal("precondition: control must be attached")
	}

	t.Run("unknown session does not panic", func(t *testing.T) {
		// 零会话 manager：m.sessions[sessionID] 取到 nil，必须静默返回而不是空指针。
		fresh := newAgentAIManager()
		defer fresh.closeAll()
		fresh.clearCodexSteerControl("nope", 1)
	})

	t.Run("stale runSeq does not clear", func(t *testing.T) {
		m.clearCodexSteerControl(run.sessionID, 1)
		if m.sessions[run.sessionID].codexSteer != control {
			t.Fatal("stale runSeq must leave the current run's control alone")
		}
	})

	t.Run("clear then close acks queued steer and makes later steer unsupported", func(t *testing.T) {
		// 撞锁前已到达、尚未发出的插话：markReady 从未调用，threadID 为空 → 留在 queue。
		// 顺序与生产一致（proto.go 撞锁分支）：先 clear 再 close——两步之间到达的
		// steer 看到 nil 走 unsupported，而不是撞上已 close 的 control 得 send_failed。
		if result, err := control.enqueue(agentAISteerMessage{MessageID: "msg-ins-1", Content: "插话", CreatedAt: time.Now()}); err != nil || result != "queued" {
			t.Fatalf("precondition: steer must queue, got %q/%v", result, err)
		}
		m.clearCodexSteerControl(run.sessionID, run.runSeq)
		control.close("unsupported", "codex thread is held by an external client; steer unavailable", "unsupported_provider")
		if m.sessions[run.sessionID].codexSteer != nil {
			t.Fatal("clear must detach the control from the session")
		}
		// 已排队插话被 ack unsupported/unsupported_provider（spec §4.3 b：RN 据此标失败并恢复
		// 输入，用户气泡不丢）。终审 Fix C：绝不能是 not_running——PhoneServer 对 not_running
		// 跑 steer-recovery（interrupt + markIdle + run 置 cancelled + 改发新 ai.message），
		// 会把撞锁窗口里活着、马上要被远程观察的 run 取消掉；unsupported 只落「Steer failed」。
		var ack map[string]interface{}
		for _, f := range w.frames() {
			if f["type"] == models.AgentEventAISteerAck && remoteString(f, "message_id") == "msg-ins-1" {
				ack = f
			}
		}
		if ack == nil {
			t.Fatal("queued steer must be acked on close")
		}
		if ack["result"] != "unsupported" || ack["code"] != "unsupported_provider" {
			t.Fatalf("ack = %v/%v, want unsupported/unsupported_provider", ack["result"], ack["code"])
		}
		if !strings.Contains(remoteString(ack, "error"), "external client") {
			t.Fatalf("ack error = %q, want external-client wording", remoteString(ack, "error"))
		}
		// 之后到达的 steer 走 steer() 的 unsupported 分支（三个 control 全 nil），不再滞留。
		before := len(w.frames())
		m.steer(map[string]interface{}{
			"type":       models.AgentEventAISteer,
			"session_id": run.sessionID,
			"message_id": "msg-ins-2",
			"content":    "再来一条",
		}, w.write)
		frames := w.frames()
		if len(frames) != before+1 {
			t.Fatalf("steer after clear must emit exactly one frame, got %d", len(frames)-before)
		}
		late := frames[before]
		if late["type"] != models.AgentEventAISteerAck || late["result"] != "unsupported" || late["code"] != "unsupported_provider" {
			t.Fatalf("late steer ack = %v/%v/%v, want ai.steer.ack/unsupported/unsupported_provider", late["type"], late["result"], late["code"])
		}
	})
}
