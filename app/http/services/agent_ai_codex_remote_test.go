package services

// observeRemoteTurn 的单元测试(spec §5 第二组):假 probe(直接构造 consumed)、
// 真 tail 读器(读 t.TempDir() 里现写的 jsonl,经注入点只校验 path/offset)、
// 假 delete,周期缩到 10ms,断言 writeJSON 收到的帧序列。不依赖网络、不依赖
// 真 codex 二进制、不碰 ~/.codex。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

// ---- rollout 行构造(与真实 rollout 文件同形;无 ordinal 字段 = 0.164 老格式形态,
// 生产 tail 对无 ordinal 行按行序回放、不去重——对本组用例正合适) ----

func mustJSON(v interface{}) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func rolloutEvent(payload map[string]interface{}) string {
	return mustJSON(map[string]interface{}{"timestamp": "2026-12-20T10:00:00.000Z", "type": "event_msg", "payload": payload})
}

func rolloutItem(payload map[string]interface{}) string {
	return mustJSON(map[string]interface{}{"timestamp": "2026-12-20T10:00:00.000Z", "type": "response_item", "payload": payload})
}

func lineTaskStarted(turnID string) string {
	return rolloutEvent(map[string]interface{}{"type": "task_started", "turn_id": turnID})
}

func lineTaskComplete(turnID, errMsg string) string {
	payload := map[string]interface{}{"type": "task_complete", "turn_id": turnID, "last_agent_message": nil}
	if errMsg != "" {
		payload["error"] = map[string]interface{}{"message": errMsg}
	}
	return rolloutEvent(payload)
}

func lineTurnAborted(turnID string) string {
	return rolloutEvent(map[string]interface{}{"type": "turn_aborted", "turn_id": turnID, "reason": "interrupted"})
}

func lineAssistantMessage(text string) string {
	return rolloutItem(map[string]interface{}{
		"type":    "message",
		"role":    "assistant",
		"content": []map[string]interface{}{{"type": "output_text", "text": text}},
	})
}

// lineAgentMessageCompleted 是同一条 assistant 消息在 event_msg 侧的双写。
func lineAgentMessageCompleted(text string) string {
	return rolloutEvent(map[string]interface{}{"type": "item_completed", "item": map[string]interface{}{"type": "AgentMessage", "text": text}})
}

func appendRollout(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

// writeRolloutPrefix 在观察开始前往 rollout 写「撞锁前已存在」的行,返回文件字节
// size——这就是撞锁分支记进 run.remoteRolloutOffset 的值,tail 从这里之后起读。
func writeRolloutPrefix(t *testing.T, path string, lines ...string) int64 {
	t.Helper()
	if len(lines) == 0 {
		return 0
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// ---- 假 probe / 夹具 ----

// probeFn 把闭包适配成 codexQueueConsumedProbe。Close 为 no-op:假 probe 不持有
// *sql.DB,没有引用计数要释放——生产句柄的 Close 语义由
// TestObserveRemoteTurnReleasesQueueProbe 走真 sqlite 钉住。
type probeFn func(queuedID string) (bool, error)

func (f probeFn) consumed(queuedID string) (bool, error) { return f(queuedID) }
func (f probeFn) Close() error                           { return nil }

// countingQueueProbe 把真 *codexQueueProbe 装饰成带调用计数的接口实现:consumed 计数,
// Close 透传(引用计数照常归零、缓存项照常摘除)。
type countingQueueProbe struct {
	inner codexQueueConsumedProbe
	calls *atomic.Int32
}

func (p *countingQueueProbe) consumed(queuedID string) (bool, error) {
	p.calls.Add(1)
	return p.inner.consumed(queuedID)
}

func (p *countingQueueProbe) Close() error { return p.inner.Close() }

type remoteObserveFixture struct {
	t             *testing.T
	m             *agentAIManager
	w             *capturedWriter
	rolloutPath   string
	rolloutOffset int64 // 撞锁前已有的字节数,run.remoteRolloutOffset / tail startOffset
	pollEvery     time.Duration
	projectDir    string
	consumed      atomic.Bool // 假 probe 的答案
	deleted       atomic.Bool // 假 thread/queue/delete 的 deleted
	probeCalls    atomic.Int32
	consumedAfter atomic.Int32 // >0:第 N 次 probe 起答已消费(钉调用序,不靠 Store 时机)
	deleteCalls   atomic.Int32
}

func newRemoteObserveFixture(t *testing.T, prefixLines ...string) *remoteObserveFixture {
	t.Helper()
	dir := t.TempDir()
	fx := &remoteObserveFixture{t: t, m: newAgentAIManager(), w: newCapturedWriter(), projectDir: dir}
	t.Cleanup(fx.m.closeAll)
	fx.rolloutPath = filepath.Join(dir, "rollout-2026-12-20T10-00-00-thread-ro.jsonl")
	fx.rolloutOffset = writeRolloutPrefix(t, fx.rolloutPath, prefixLines...)
	fx.deleted.Store(true)

	// 周期缩短 + 注入点替换;Cleanup 全部复原(包内 var,本包测试不并行)。
	prevPoll, prevHeartbeat := codexRemotePollInterval, codexRemoteHeartbeatInterval
	prevProbe, prevTail := openCodexQueueProbeFn, newCodexRolloutTailFn
	prevDelete := deleteRemoteQueuedSubmissionFn
	codexRemotePollInterval, codexRemoteHeartbeatInterval = 10*time.Millisecond, 10*time.Second
	fx.pollEvery = codexRemotePollInterval
	openCodexQueueProbeFn = func() (codexQueueConsumedProbe, error) {
		return probeFn(func(queuedID string) (bool, error) {
			if queuedID != "q-ro-1" {
				t.Errorf("probe queried queued id %q, want q-ro-1", queuedID)
			}
			n := fx.probeCalls.Add(1)
			// consumedAfter>0:第 N 次 probe 起才答「已消费」——把「队行何时消失」钉在
			// observer 自己的 probe 调用序上,测试线程不再靠 Store(true) 的时机与
			// observer 的 tick 赛跑(used by ForeignTurnBeforeConsumption)。
			if after := fx.consumedAfter.Load(); after > 0 {
				return n >= after, nil
			}
			return fx.consumed.Load(), nil
		}), nil
	}
	// tail 用生产读器读真 jsonl:注入点只校验观察器传的 path / startOffset 对不对。
	newCodexRolloutTailFn = func(path string, startOffset int64) (*codexRolloutTail, error) {
		if path != fx.rolloutPath {
			t.Errorf("tail opened %q, want %q", path, fx.rolloutPath)
		}
		if startOffset != fx.rolloutOffset {
			t.Errorf("tail startOffset=%d, want %d", startOffset, fx.rolloutOffset)
		}
		return newCodexRolloutTail(path, startOffset), nil
	}
	deleteRemoteQueuedSubmissionFn = func(ctx context.Context, projectPath, threadID, queuedID string) (bool, error) {
		fx.deleteCalls.Add(1)
		if projectPath != fx.projectDir {
			t.Errorf("delete spawned with projectPath %q, want the run's project dir %q (cmd.Dir 与 runCodexAppServer 同源)", projectPath, fx.projectDir)
		}
		if threadID != "thread-ro" || queuedID != "q-ro-1" {
			t.Errorf("delete addressed thread=%q queued=%q", threadID, queuedID)
		}
		if ctx.Err() != nil {
			t.Errorf("delete ctx must be live even when the run ctx is cancelled: %v", ctx.Err())
		}
		return fx.deleted.Load(), nil
	}
	t.Cleanup(func() {
		codexRemotePollInterval, codexRemoteHeartbeatInterval = prevPoll, prevHeartbeat
		openCodexQueueProbeFn, newCodexRolloutTailFn = prevProbe, prevTail
		deleteRemoteQueuedSubmissionFn = prevDelete
	})
	return fx
}

func setDurationVar(t *testing.T, dst *time.Duration, v time.Duration) {
	t.Helper()
	old := *dst
	*dst = v
	t.Cleanup(func() { *dst = old })
}

func (fx *remoteObserveFixture) newRun(behindTurn bool) *agentAIRun {
	return &agentAIRun{
		sessionID:           "sess-ro",
		runID:               "run-ro-1",
		messageID:           "msg-ro-1",
		runSeq:              1,
		provider:            "codex",
		mode:                "code",
		projectPath:         fx.projectDir,
		resumeSessionID:     "thread-ro",
		remoteQueuedID:      "q-ro-1",
		remoteRolloutPath:   fx.rolloutPath,
		remoteRolloutOffset: fx.rolloutOffset,
		remoteBehindTurn:    behindTurn,
		activity:            newAgentAIActivity(),
	}
}

// start 在后台 goroutine 跑 observeRemoteTurn;Cleanup 取消并等它返回。
func (fx *remoteObserveFixture) start(run *agentAIRun) (context.CancelFunc, <-chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.m.observeRemoteTurn(ctx, run, fx.w.write)
	}()
	fx.t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			fx.t.Error("observeRemoteTurn did not return after cancel")
		}
	})
	return cancel, done
}

// settle 让观察器空转 n 个轮询周期:真 tail 没有事件计数钩子,「某批行已被处理
// 且没有产生帧」这类否定断言只能靠给足周期后查帧序为空来钉。
func (fx *remoteObserveFixture) settle(polls int) {
	fx.t.Helper()
	time.Sleep(time.Duration(polls) * fx.pollEvery)
}

// waitTerminal 等到第一帧终态(ai.done / ai.error / ai.status interrupted)。
func (fx *remoteObserveFixture) waitTerminal() map[string]interface{} {
	fx.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, f := range fx.w.frames() {
			switch f["type"] {
			case models.AgentEventAIDone, models.AgentEventAIError:
				return f
			case models.AgentEventAIStatus:
				if f["status"] == "interrupted" {
					return f
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	fx.t.Fatalf("no terminal frame within 5s; frames=%+v", fx.w.frames())
	return nil
}

// waitNotice 等到指定 code 的 notice 帧(最多 5s)。
func (fx *remoteObserveFixture) waitNotice(code string) {
	fx.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, c := range noticeCodes(fx.w.frames()) {
			if c == code {
				return
			}
		}
		if time.Now().After(deadline) {
			fx.t.Fatalf("notice %s not emitted within 5s; codes=%v", code, noticeCodes(fx.w.frames()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func framesOfType(frames []map[string]interface{}, typeName string) []map[string]interface{} {
	var out []map[string]interface{}
	for _, f := range frames {
		if f["type"] == typeName {
			out = append(out, f)
		}
	}
	return out
}

func noticeCodes(frames []map[string]interface{}) []string {
	var out []string
	for _, f := range frames {
		if f["type"] == models.AgentEventAIRunNotice {
			out = append(out, remoteString(f, "code"))
		}
	}
	return out
}

func frameIndex(frames []map[string]interface{}, typeName string) int {
	for i, f := range frames {
		if f["type"] == typeName {
			return i
		}
	}
	return -1
}

// ---- 用例 ----

// 成功全链路:队行消失 → 我们的 task_started → reasoning / assistant(含 event_msg
// 双写)/ 工具 → task_complete。ai.delta 恰一条;ai.done 带 source_session_id +
// codex_thread_id = 原线程,无 forked_from;全程不撤回。
func TestObserveRemoteTurnSuccessFullChain(t *testing.T) {
	fx := newRemoteObserveFixture(t)
	run := fx.newRun(false)
	_, done := fx.start(run)

	frames := fx.w.waitForFrames(2, 5*time.Second)
	if len(frames) < 2 || frames[0]["type"] != models.AgentEventAIRunStarted || frames[1]["type"] != models.AgentEventAIRunNotice {
		t.Fatalf("first two frames must be ai.run.started + ai.run.notice, got %+v", frames)
	}
	started := frames[0]
	if started["provider"] != "codex" || started["state"] != "running" || started["message_id"] != "assistant_msg-ro-1" || started["project_path"] != fx.projectDir {
		t.Fatalf("ai.run.started payload wrong: %+v", started)
	}
	if !run.activity.remoteObserving.Load() {
		t.Fatalf("remoteObserving must be set while observing (watchdog exemption)")
	}
	if codes := noticeCodes(frames); len(codes) != 1 || codes[0] != codexNoticeQueuedRemote {
		t.Fatalf("notice codes = %v, want exactly [codex_queued_remote]", codes)
	}

	// 队行先在、后被取走:等观察器至少探过一次队行(未消费阶段确实走过),再翻
	// consumed,然后才追加我们的回合。同一 tick 里 consume 检查在 tail poll 之前,
	// 归属路径还会再探一次,所以「先置 consumed 再 append」总是先被观察到——不依赖
	// 定时器先后(原 25ms/30ms 两个 Sleep 在 -race 负载下只差 5ms,晚一步就把我们的
	// task_started 误判成对方回合)。
	deadline := time.Now().Add(5 * time.Second)
	for fx.probeCalls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("observer never probed the queue; frames=%+v", fx.w.frames())
		}
		time.Sleep(5 * time.Millisecond)
	}
	fx.consumed.Store(true)
	appendRollout(t, fx.rolloutPath,
		lineTaskStarted("turn-ours"),
		rolloutItem(map[string]interface{}{"type": "reasoning", "summary": []map[string]interface{}{{"type": "summary_text", "text": "想一想"}}}),
		lineAssistantMessage("远程回答"),
		lineAgentMessageCompleted("远程回答"),
		rolloutEvent(map[string]interface{}{"type": "item_completed", "item": map[string]interface{}{"type": "CommandExecution", "command": "ls"}}),
		lineTaskComplete("turn-ours", ""),
	)
	terminal := fx.waitTerminal()
	// 终态帧在 finish 里发出,defer(清 remoteObserving / 停心跳)在其后——等函数
	// 真正返回再断言出口状态。
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("observeRemoteTurn did not return after ai.done")
	}
	frames = fx.w.frames()

	deltas := framesOfType(frames, models.AgentEventAIDelta)
	if len(deltas) != 1 {
		t.Fatalf("ai.delta count = %d, want exactly 1 (event_msg double write must not emit): %+v", len(deltas), deltas)
	}
	if deltas[0]["channel"] != "assistant" || deltas[0]["delta"] != "远程回答" || deltas[0]["message_id"] != "assistant_msg-ro-1" {
		t.Fatalf("ai.delta payload wrong: %+v", deltas[0])
	}
	thinking := framesOfType(frames, models.AgentEventAIThinking)
	if len(thinking) != 1 || thinking[0]["delta"] != "想一想" {
		t.Fatalf("ai.thinking frames = %+v, want one with the reasoning summary", thinking)
	}
	progress := framesOfType(frames, models.AgentEventAIRunProgress)
	if len(progress) < 1 {
		t.Fatalf("tool item must emit an ai.run.progress heartbeat frame")
	}
	if _, ok := progress[0]["git_changed_count"]; !ok {
		t.Fatalf("progress frame must carry git_changed_count like the 10s heartbeat: %+v", progress[0])
	}
	if terminal["type"] != models.AgentEventAIDone {
		t.Fatalf("terminal = %+v, want ai.done", terminal)
	}
	if terminal["source_session_id"] != "thread-ro" || terminal["codex_thread_id"] != "thread-ro" || terminal["message_id"] != "assistant_msg-ro-1" {
		t.Fatalf("ai.done must bind source_session_id/codex_thread_id to the original thread: %+v", terminal)
	}
	if _, has := terminal["forked_from"]; has {
		t.Fatalf("ai.done must not carry forked_from (thread did not change): %+v", terminal)
	}
	if len(framesOfType(frames, models.AgentEventAIError)) != 0 || len(framesOfType(frames, models.AgentEventAIStatus)) != 0 {
		t.Fatalf("success path must not emit ai.error/ai.status: %+v", frames)
	}
	if frameIndex(frames, models.AgentEventAIDelta) > frameIndex(frames, models.AgentEventAIDone) {
		t.Fatalf("ai.delta must precede ai.done")
	}
	if fx.deleteCalls.Load() != 0 {
		t.Fatalf("success path must never call thread/queue/delete, got %d", fx.deleteCalls.Load())
	}
	if run.activity.remoteObserving.Load() {
		t.Fatalf("remoteObserving must be cleared after return")
	}
}

// TestObserveRemoteTurnReleasesQueueProbe 钉住观察器收口必须 Close 队列探测句柄
// (终审 Fix B, MAJOR):*codexQueueProbe 底层的 *sql.DB 按 DSN 引用计数共享,最后一个
// Close 才关库并摘掉 codexQueueOpens 缓存项——不 Close 就把缓存项连同句柄钉住进程终生,
// codex 重建库文件后旧句柄盯着已 unlink 的 inode,新队行永远查不到 → consumed() 对第一次
// 探测就假阳性,45s 未消费回落与外来回合归属同时失效。
//
// 走真 sqlite(WAL)+ 生产 openCodexQueueProbe(只把 home 指向夹具目录):夹具默认注入的
// 假 probeFn 不碰 codexQueueOpens,证明不了引用计数。流程与 SuccessFullChain 同序。
func TestObserveRemoteTurnReleasesQueueProbe(t *testing.T) {
	db, home := newCodexQueueFixture(t, "WAL")
	insertCodexQueueRow(t, db, "q-ro-1")
	fx := newRemoteObserveFixture(t)

	// 真 probe + 计数装饰。Cleanup 由夹具统一复原到生产默认(夹具的 prevProbe 在它自己
	// 覆盖之前捕获,复原时连带把这里也换回去)。
	var probeCalls atomic.Int32
	openCodexQueueProbeFn = func() (codexQueueConsumedProbe, error) {
		probe, err := openCodexQueueProbe(home)
		if err != nil || probe == nil {
			return nil, err
		}
		return &countingQueueProbe{inner: probe, calls: &probeCalls}, nil
	}
	dsn := codexQueueDSN(filepath.Join(home, ".codex", codexQueueDBName))

	run := fx.newRun(false)
	_, done := fx.start(run)

	// 队行先在(观察器至少探过一次「未消费」),再删行模拟持有方取走,然后追加我们的回合。
	deadline := time.Now().Add(5 * time.Second)
	for probeCalls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("observer never probed the queue; frames=%+v", fx.w.frames())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := db.Exec(`DELETE FROM queued_items WHERE id = ?`, "q-ro-1"); err != nil {
		t.Fatalf("delete queued row: %v", err)
	}
	appendRollout(t, fx.rolloutPath, lineTaskStarted("turn-ours"), lineTaskComplete("turn-ours", ""))
	if terminal := fx.waitTerminal(); terminal["type"] != models.AgentEventAIDone {
		t.Fatalf("terminal = %+v, want ai.done", terminal)
	}
	// Close 在 defer 里:必须等函数真正返回再查缓存项。
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("observeRemoteTurn did not return after ai.done")
	}

	codexQueueOpens.mu.Lock()
	_, pinned := codexQueueOpens.opens[dsn]
	codexQueueOpens.mu.Unlock()
	if pinned {
		t.Fatalf("observeRemoteTurn returned without closing the queue probe: codexQueueOpens still pins %s (refcount never reached 0)", dsn)
	}
	if probeCalls.Load() == 0 {
		t.Fatal("precondition: observer must have gone through the real probe at least once")
	}
}

// 终态映射:task_complete 带 error → ai.error{codex_remote_turn_failed};
// turn_aborted(我们的)→ ai.status{interrupted}。两者都不得发 ai.done。
func TestObserveRemoteTurnTerminalMapping(t *testing.T) {
	cases := []struct {
		name       string
		lines      []string
		wantType   string
		wantCode   string
		wantStatus string
		wantErr    string
	}{
		{
			name:     "task_complete with error emits ai.error",
			lines:    []string{lineTaskStarted("turn-ours"), lineTaskComplete("turn-ours", "stream disconnected before completion")},
			wantType: models.AgentEventAIError, wantCode: codexErrRemoteTurnFailed, wantErr: "stream disconnected before completion",
		},
		{
			name:     "turn_aborted emits ai.status interrupted",
			lines:    []string{lineTaskStarted("turn-ours"), lineTurnAborted("turn-ours")},
			wantType: models.AgentEventAIStatus, wantStatus: "interrupted",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newRemoteObserveFixture(t)
			fx.consumed.Store(true) // 队行已消失:第一个 task_started 就是我们的
			fx.start(fx.newRun(false))
			appendRollout(t, fx.rolloutPath, tc.lines...)
			terminal := fx.waitTerminal()
			frames := fx.w.frames()
			if terminal["type"] != tc.wantType {
				t.Fatalf("terminal = %+v, want %s", terminal, tc.wantType)
			}
			if tc.wantCode != "" {
				if terminal["error_code"] != tc.wantCode || terminal["error"] != tc.wantErr || terminal["message_id"] != "assistant_msg-ro-1" {
					t.Fatalf("ai.error payload wrong: %+v", terminal)
				}
			}
			if tc.wantStatus != "" {
				if terminal["status"] != tc.wantStatus {
					t.Fatalf("ai.status = %+v, want %s", terminal, tc.wantStatus)
				}
				// 观察器的 ai.status interrupted 形状钉死（Fix 1 守卫）：恰三键、不带
				// message_id——与 emitInterrupted / 直连 cancel 收口同形；帧由
				// remoteObserveTerminalPayload 统一构造，这里钉住的就是那个形状。
				if len(terminal) != 3 || terminal["type"] != models.AgentEventAIStatus || terminal["session_id"] != "sess-ro" {
					t.Fatalf("ai.status interrupted must be exactly {type, session_id, status}: %+v", terminal)
				}
				if _, has := terminal["message_id"]; has {
					t.Fatalf("ai.status interrupted must not carry message_id: %+v", terminal)
				}
			}
			if len(framesOfType(frames, models.AgentEventAIDone)) != 0 {
				t.Fatalf("must not emit ai.done on failure/abort: %+v", frames)
			}
			if len(framesOfType(frames, models.AgentEventAIDelta)) != 0 {
				t.Fatalf("no assistant text was produced, ai.delta must be absent: %+v", frames)
			}
		})
	}
}

// 消费超时(态 B/E,45s;这里用 env 覆盖 / 包内 var 缩短):
//   - deleted:true → notice codex_queued_unconsumed → 进入 fork 询问
//     (ctx 取消跳过实际作答,只断言 notice 与撤回);
//   - deleted:false → 已被消费,不弹卡,继续观察到 ai.done。
func TestObserveRemoteTurnConsumeTimeout(t *testing.T) {
	t.Run("deleted true falls back to fork ask", func(t *testing.T) {
		t.Setenv(codexRemoteConsumeTimeoutEnv, "40ms") // 走 env 覆盖路径
		fx := newRemoteObserveFixture(t)
		fx.deleted.Store(true)
		run := fx.newRun(false)
		cancel, done := fx.start(run)
		// 等 notice 出现、询问卡发出后取消 ctx:询问卡阻塞在等作答,取消让它返回。
		fx.waitNotice(codexNoticeQueuedUnconsumed)
		// I1:询问卡一出现,交接前的 Store(false) 必然已执行——豁免若还留着,fork 二趟
		// 的本地回合就没有 idle/no_progress/hard_ceiling 与 L3 stalled 判死。
		deadline := time.Now().Add(5 * time.Second)
		for len(framesOfType(fx.w.frames(), models.AgentEventToolAskRequest)) == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("fork ask card not sent; frames=%+v", fx.w.frames())
			}
			time.Sleep(5 * time.Millisecond)
		}
		if run.activity.remoteObserving.Load() {
			t.Fatalf("remoteObserving must be false once the fork ask is in flight (Task 4 review I1)")
		}
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("observeRemoteTurn did not return after cancel")
		}
		frames := fx.w.frames()
		if codes := noticeCodes(frames); strings.Count(strings.Join(codes, ","), codexNoticeQueuedUnconsumed) != 1 {
			t.Fatalf("notice codes = %v, want exactly one codex_queued_unconsumed", codes)
		}
		if fx.deleteCalls.Load() != 1 {
			t.Fatalf("consume timeout must call thread/queue/delete exactly once, got %d", fx.deleteCalls.Load())
		}
		if len(framesOfType(frames, models.AgentEventAIDone)) != 0 || len(framesOfType(frames, models.AgentEventAIError)) != 0 {
			t.Fatalf("fallback must hand over to the fork ask, not emit ai.done/ai.error here: %+v", frames)
		}
		// 询问卡确实发出过(tool_ask.request),取消后翻卡(run_ended)并补 ai.status。
		if len(framesOfType(frames, models.AgentEventToolAskRequest)) == 0 {
			t.Fatalf("fallback must send the fork tool_ask.request: %+v", frames)
		}
		cancelled := false
		for _, f := range frames {
			if f["type"] == models.AgentEventToolAskCancel && f["reason"] == models.AgentToolAskReasonRunEnded {
				cancelled = true
			}
		}
		if !cancelled {
			t.Fatalf("cancelling during the ask must flip the card (tool_ask.cancel run_ended): %+v", frames)
		}
		if status := framesOfType(frames, models.AgentEventAIStatus); len(status) != 1 || status[0]["status"] != "interrupted" {
			t.Fatalf("cancel during ask must still end with ai.status interrupted: %+v", status)
		}
	})

	t.Run("deleted false continues observing", func(t *testing.T) {
		setDurationVar(t, &codexRemoteConsumeTimeout, 40*time.Millisecond) // 走包内 var 路径
		fx := newRemoteObserveFixture(t)
		fx.deleted.Store(false) // 删行时发现已被取走(评审指出的删行竞态)
		fx.start(fx.newRun(false))
		deadline := time.Now().Add(5 * time.Second)
		for fx.deleteCalls.Load() == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("consume timeout did not call thread/queue/delete")
			}
			time.Sleep(5 * time.Millisecond)
		}
		appendRollout(t, fx.rolloutPath, lineTaskStarted("turn-ours"), lineAssistantMessage("晚到的回答"), lineTaskComplete("turn-ours", ""))
		terminal := fx.waitTerminal()
		frames := fx.w.frames()
		if terminal["type"] != models.AgentEventAIDone {
			t.Fatalf("terminal = %+v, want ai.done after continuing observation", terminal)
		}
		if codes := noticeCodes(frames); len(codes) != 1 || codes[0] != codexNoticeQueuedRemote {
			t.Fatalf("deleted:false must not raise the unconsumed card; notice codes = %v", codes)
		}
		if deltas := framesOfType(frames, models.AgentEventAIDelta); len(deltas) != 1 || deltas[0]["delta"] != "晚到的回答" {
			t.Fatalf("ai.delta frames = %+v", deltas)
		}
	})
}

// 态 D:撞锁时对方回合在跑。对方的 task_complete 不得触发 ai.done;其后新的
// task_started 才是我们的回合,我们的 task_complete 才收口;不设消费超时(不撤回)。
func TestObserveRemoteTurnBehindTurnIgnoresOtherTurnCompletion(t *testing.T) {
	// 撞锁前 rollout 里已有对方的 task_started:它在 offset 之前,tail 不会回放它,
	// 「等对方回合终结」的基线完全由 run.remoteBehindTurn 给出。
	fx := newRemoteObserveFixture(t, lineTaskStarted("turn-other"))
	cancel, _ := fx.start(fx.newRun(true))
	fx.waitNotice(codexNoticeQueuedBehindTurn)
	if fx.probeCalls.Load() == 0 {
		t.Fatalf("probe must be polled in behind-turn mode too")
	}

	// 对方回合终结,同时 codex 在 idle 时派发我们的队行(队行消失)。
	fx.consumed.Store(true)
	appendRollout(t, fx.rolloutPath,
		lineAssistantMessage("对方回合的回答"),
		lineTaskComplete("turn-other", ""),
	)
	fx.settle(30)
	if frames := fx.w.frames(); len(framesOfType(frames, models.AgentEventAIDone)) != 0 || len(framesOfType(frames, models.AgentEventAIDelta)) != 0 {
		t.Fatalf("the other turn's completion/text must not be attributed to our run: %+v", frames)
	}

	// 我们的回合开跑并结束。
	appendRollout(t, fx.rolloutPath, lineTaskStarted("turn-ours"), lineAssistantMessage("我们的回答"), lineTaskComplete("turn-ours", ""))
	terminal := fx.waitTerminal()
	frames := fx.w.frames()
	if terminal["type"] != models.AgentEventAIDone || terminal["source_session_id"] != "thread-ro" {
		t.Fatalf("terminal = %+v, want ai.done bound to the original thread", terminal)
	}
	if len(framesOfType(frames, models.AgentEventAIDone)) != 1 {
		t.Fatalf("exactly one ai.done expected (ours only), got %+v", framesOfType(frames, models.AgentEventAIDone))
	}
	if deltas := framesOfType(frames, models.AgentEventAIDelta); len(deltas) != 1 || deltas[0]["delta"] != "我们的回答" {
		t.Fatalf("exactly one ai.delta expected (ours only), got %+v", deltas)
	}
	if fx.deleteCalls.Load() != 0 {
		t.Fatalf("behind-turn mode has no consume timeout; delete calls = %d", fx.deleteCalls.Load())
	}
	cancel()
}

// 消费前的对方回合(handleEvent 的「队行仍在却有回合开跑」分支):撞锁时对方没在跑
// (态 B),但我们的队行尚未被取走时,对方客户端自己又发了一条消息排在我们前面。
// 那个 task_started 再探一次队行仍在 → 判为对方回合(awaitingOtherTurn),它的正文
// 与终结都不得记到我们头上;它终结、我们的队行被取走后,下一个 task_started 才是
// 我们的回合。
func TestObserveRemoteTurnForeignTurnBeforeConsumption(t *testing.T) {
	fx := newRemoteObserveFixture(t)
	cancel, _ := fx.start(fx.newRun(false))
	fx.waitNotice(codexNoticeQueuedRemote)

	// 队行何时消失钉在 probe 的调用序上(consumedAfter=4),不靠测试线程 Store(true)
	// 的时机与 observer 的 tick 赛跑。probe 的调用序是确定的:
	//   #1 启动检查(remote.go:306,未消费);
	//   #2 tick1 开头(:480,未消费) → tail 读 foreign 三行 → started 再探
	//   #3(:332,仍未消费 → attributed=other) → complete 解除等待;
	//   #4 tick2 开头(:480)→ 从此答「已消费」;tail 此时还没我们的行;
	//   #5 tick3 开头 → tail 读我们的三行 → started 直接认领(已 consumed,不再探)。
	// 等到 probe#4 落地再 append 我们的回合,foreign 的分类必然已完成。
	fx.consumedAfter.Store(4)
	appendRollout(t, fx.rolloutPath,
		lineTaskStarted("turn-other"),
		lineAssistantMessage("对方"),
		lineTaskComplete("turn-other", ""),
	)
	for fx.probeCalls.Load() < 4 {
		time.Sleep(5 * time.Millisecond)
	}
	if frames := fx.w.frames(); len(framesOfType(frames, models.AgentEventAIDone)) != 0 || len(framesOfType(frames, models.AgentEventAIDelta)) != 0 {
		t.Fatalf("a foreign turn started before our queue row was consumed must not be attributed to our run: %+v", frames)
	}

	// 我们的队行已被取走(probe#4 起答已消费),我们的回合开跑并结束。
	appendRollout(t, fx.rolloutPath,
		lineTaskStarted("turn-ours"),
		lineAssistantMessage("我们的回答"),
		lineTaskComplete("turn-ours", ""),
	)
	terminal := fx.waitTerminal()
	frames := fx.w.frames()
	if terminal["type"] != models.AgentEventAIDone || terminal["source_session_id"] != "thread-ro" {
		t.Fatalf("terminal = %+v, want ai.done bound to the original thread", terminal)
	}
	if dones := framesOfType(frames, models.AgentEventAIDone); len(dones) != 1 {
		t.Fatalf("exactly one ai.done expected (ours only), got %+v", dones)
	}
	if deltas := framesOfType(frames, models.AgentEventAIDelta); len(deltas) != 1 || deltas[0]["delta"] != "我们的回答" {
		t.Fatalf("exactly one ai.delta carrying our answer expected, got %+v", deltas)
	}
	if fx.deleteCalls.Load() != 0 {
		t.Fatalf("no consume timeout expected within the test; delete calls = %d", fx.deleteCalls.Load())
	}
	cancel()
}

// 停止语义(§4.6):未消费 → 撤回 + ai.status interrupted;已消费 → 不撤回,
// notice codex_remote_turn_irreversible + ai.status interrupted。
func TestObserveRemoteTurnCancel(t *testing.T) {
	t.Run("unconsumed withdraws the queued message", func(t *testing.T) {
		fx := newRemoteObserveFixture(t)
		fx.deleted.Store(true)
		cancel, done := fx.start(fx.newRun(false))
		fx.waitNotice(codexNoticeQueuedRemote)
		cancel()
		<-done
		frames := fx.w.frames()
		if fx.deleteCalls.Load() != 1 {
			t.Fatalf("stop before consumption must withdraw the queued message, delete calls = %d", fx.deleteCalls.Load())
		}
		status := framesOfType(frames, models.AgentEventAIStatus)
		if len(status) != 1 || status[0]["status"] != "interrupted" {
			t.Fatalf("want exactly one ai.status interrupted, got %+v", status)
		}
		if codes := noticeCodes(frames); len(codes) != 1 {
			t.Fatalf("withdrawn message is reversible: no irreversible notice expected, codes = %v", codes)
		}
	})
	t.Run("consumed is irreversible", func(t *testing.T) {
		fx := newRemoteObserveFixture(t)
		fx.consumed.Store(true)
		cancel, done := fx.start(fx.newRun(false))
		appendRollout(t, fx.rolloutPath, lineTaskStarted("turn-ours"))
		fx.settle(10)
		cancel()
		<-done
		frames := fx.w.frames()
		if fx.deleteCalls.Load() != 0 {
			t.Fatalf("stop after consumption must not call thread/queue/delete, got %d", fx.deleteCalls.Load())
		}
		fx.waitNotice(codexNoticeRemoteTurnIrreversible)
		status := framesOfType(frames, models.AgentEventAIStatus)
		if len(status) != 1 || status[0]["status"] != "interrupted" {
			t.Fatalf("want exactly one ai.status interrupted, got %+v", status)
		}
	})
}

// 观察上限(30min,这里缩短):到期删队行,按 deleted 分叉——未消费 → 文案「消息
// 已撤回」;已消费(回合仍在跑)→ 文案说明仍在上限外运行。error_code 都是
// codex_queued_timeout。
func TestObserveRemoteTurnTurnMax(t *testing.T) {
	cases := []struct {
		name       string
		consumed   bool
		deleted    bool
		wantSubstr string
	}{
		{name: "unconsumed withdraws", consumed: false, deleted: true, wantSubstr: "已撤回"},
		{name: "consumed still running", consumed: true, deleted: false, wantSubstr: "原 Codex 客户端"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setDurationVar(t, &codexRemoteTurnMax, 120*time.Millisecond)
			fx := newRemoteObserveFixture(t)
			fx.deleted.Store(tc.deleted)
			fx.consumed.Store(tc.consumed)
			fx.start(fx.newRun(false))
			if tc.consumed {
				appendRollout(t, fx.rolloutPath, lineTaskStarted("turn-ours")) // 回合开跑后一直不结束
				fx.settle(5)
			}
			terminal := fx.waitTerminal()
			if terminal["type"] != models.AgentEventAIError || terminal["error_code"] != codexErrQueuedTimeout {
				t.Fatalf("terminal = %+v, want ai.error codex_queued_timeout", terminal)
			}
			if msg, _ := terminal["error"].(string); !strings.Contains(msg, tc.wantSubstr) {
				t.Fatalf("error text = %q, want it to contain %q", msg, tc.wantSubstr)
			}
			if fx.deleteCalls.Load() != 1 {
				t.Fatalf("turn max must call thread/queue/delete exactly once, got %d", fx.deleteCalls.Load())
			}
		})
	}
}

// 10s 心跳(这里缩短):rollout 长时间无写入也要持续有 ai.run.progress,否则
// PhoneServer 10min stale sweeper 会把外部回合判死。
func TestObserveRemoteTurnHeartbeatKeepsRunAlive(t *testing.T) {
	fx := newRemoteObserveFixture(t)
	setDurationVar(t, &codexRemoteHeartbeatInterval, 15*time.Millisecond)
	cancel, done := fx.start(fx.newRun(false))
	deadline := time.Now().Add(5 * time.Second)
	var progress []map[string]interface{}
	for time.Now().Before(deadline) {
		if progress = framesOfType(fx.w.frames(), models.AgentEventAIRunProgress); len(progress) >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if len(progress) < 3 {
		t.Fatalf("want >= 3 ai.run.progress heartbeats while rollout is silent, got %d", len(progress))
	}
	for _, f := range progress {
		if f["message_id"] != "assistant_msg-ro-1" {
			t.Fatalf("heartbeat payload wrong: %+v", f)
		}
		if _, ok := f["git_changed_count"]; !ok {
			t.Fatalf("heartbeat must carry git_changed_count like proto.go:866-872: %+v", f)
		}
	}
}
