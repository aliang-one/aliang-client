package services

// 远程协助审计 T1:closeAll × 在途 create 竞态的 teardown 代际围栏回归。
// 围栏契约:createWithSink 注册段「复核+插入」与 closeAll「自增+清空」同锁
// 单临界区——teardown 之后才落地的 create 必须自杀(未注册/PTY 被杀),不再
// 逃逸收场占坑 24h;teardown 之前已落地的走既有 closeAll 快照路径。

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

// TestCloseAllFencesCreateParkedInStartProcess 门内 teardown:beginCreate 后
// create 卡在 startProcess 门闩内,closeAll 清场,放行后 create 必须围栏自杀
// ——不注册、PTY 被杀、creating 条目清空、无碑(从未注册不落碑)。
func TestCloseAllFencesCreateParkedInStartProcess(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	sid, err := h.svc.assist.RequestAndSignal("")
	if err != nil {
		t.Fatal(err)
	}
	h.spawner.armStart(sid)
	if _, err := h.svc.assist.OnRemoteFrame(map[string]interface{}{
		"type": models.AgentEventAssistApproved, "session_id": sid,
	}); err != nil {
		t.Fatal(err)
	}
	// 等 create 真正卡进门内(参数就绪+safeGo 已起跑)。
	if !assistWaitUntil(5*time.Second, func() bool {
		h.svc.terminal.mu.Lock()
		_, inCreating := h.svc.terminal.creating[sid]
		h.svc.terminal.mu.Unlock()
		return inCreating
	}) {
		t.Fatal("create must reach beginCreate")
	}

	h.svc.terminal.mu.Lock()
	g0 := h.svc.terminal.teardownGen
	h.svc.terminal.mu.Unlock()
	h.svc.terminal.closeAll() // teardown:gen++ + 清表
	h.svc.terminal.mu.Lock()
	g1 := h.svc.terminal.teardownGen
	h.svc.terminal.mu.Unlock()
	t.Logf("DEBUG gen before=%d after=%d", g0, g1)

	h.spawner.releaseStart(sid)
	// teardown 早于 create goroutine 的 gen 捕获(beginCreate 同步捕获)时,
	// advisory 复核快速失败:PTY 不起(spawned==0)、错误帧上抛、creating 由
	// release 自清。teardown 晚于捕获(卡门内)时,注册段围栏自杀(spawned==1)。
	// 两种全序的共同终态:无活会话、creating 清空、无碑(从未注册不落碑)。
	if !assistWaitUntil(5*time.Second, func() bool {
		return h.svc.terminal.get(sid) == nil && h.spawner.spawnedCount() <= 1
	}) {
		t.Fatal("fenced create must abort (advisory fast-fail or registration suicide)")
	}
	if s := h.svc.terminal.get(sid); s != nil {
		t.Fatal("fenced create must not register into sessions")
	}
	if !assistWaitUntil(5*time.Second, func() bool {
		h.svc.terminal.mu.Lock()
		_, inCreating := h.svc.terminal.creating[sid]
		h.svc.terminal.mu.Unlock()
		return !inCreating
	}) {
		t.Fatal("release must clear the creating entry")
	}
	// 未注册不落碑:history 无该 sid 的 live→tomb 记录(closeAll 只碑已注册者)。
	h.svc.terminal.mu.Lock()
	_, tomb := h.svc.terminal.history[sid]
	h.svc.terminal.mu.Unlock()
	if tomb {
		t.Fatal("fenced (never-registered) create must not be tombstoned")
	}
	// S6:围栏自杀的未落地 create 同样收敛状态机(此前只错误帧上抛,会话挂
	// active 无 PTY)——terminal_limit 上行落缝后再收尾。release 是 create
	// 闭包的最后一步,creating 清空=闭包(含 S6 的 EndAndSignal 帧写)完结,
	// 先收尾会撞 Cleanup 摘缝(回落共享服务构造,-race 噪声)。
	if !assistWaitUntil(5*time.Second, func() bool {
		ups := h.upOfTypes(models.AgentEventAssistEnd)
		return len(ups) > 0 && ups[len(ups)-1]["session_id"] == sid && ups[len(ups)-1]["reason"] == string(AssistEndTerminalLimit)
	}) {
		t.Fatalf("fenced (never-landed) create must converge the session terminal_limit, got %v", h.upSnapshot())
	}
	if !assistWaitUntil(5*time.Second, func() bool { return !h.svc.assistCreateInFlight(sid) }) {
		t.Fatal("fenced create closure must fully drain (release clears creating)")
	}
}

// TestCloseAllFencesCreateBeforeStart teardown 先于 create 起跑:advisory
// 复核快速失败,连 PTY 都不起(spawned==0)。
func TestCloseAllFencesCreateBeforeStart(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	sid, err := h.svc.assist.RequestAndSignal("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.assist.OnRemoteFrame(map[string]interface{}{
		"type": models.AgentEventAssistApproved, "session_id": sid,
	}); err != nil {
		t.Fatal(err)
	}
	// approved 后立刻 closeAll(与 create 的 safeGo 竞速);无论谁先,
	// 终态断言一致:要么围栏快速失败(spawned==0),要么正常落地后被
	// closeAll 快照杀——两种都不留活会话。
	h.svc.terminal.closeAll()
	if !assistWaitUntil(5*time.Second, func() bool {
		return h.svc.terminal.get(sid) == nil
	}) {
		t.Fatal("no live session may survive closeAll")
	}
	// 收尾屏障(S6 帧写):未落地臂的 S6 收敛在 create 闭包上行
	// terminal_limit;release 是闭包最后一步,creating 清空=闭包(含帧写)
	// 完结,先收尾会撞 Cleanup 摘缝(回落共享服务构造,-race 噪声)。
	if !assistWaitUntil(5*time.Second, func() bool { return !h.svc.assistCreateInFlight(sid) }) {
		t.Fatal("create closure must fully drain (release clears creating)")
	}
}

// TestCloseAllFenceDoesNotBlockNormalCreate 回归护栏:teardown 未发生时,
// 正常 create 照常落地(closeAll→快照杀→tombstone),围栏不误伤。
func TestCloseAllFenceDoesNotBlockNormalCreate(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	sid, err := h.svc.assist.RequestAndSignal("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.assist.OnRemoteFrame(map[string]interface{}{
		"type": models.AgentEventAssistApproved, "session_id": sid,
	}); err != nil {
		t.Fatal(err)
	}
	if !assistWaitUntil(5*time.Second, func() bool { return h.fakeTerminalAlive(sid) }) {
		t.Fatal("approved must spawn the assist PTY")
	}
	h.svc.terminal.closeAll()
	if !assistWaitUntil(5*time.Second, func() bool { return !h.fakeTerminalAlive(sid) }) {
		t.Fatal("closeAll must kill the registered PTY (existing path)")
	}
	h.svc.terminal.mu.Lock()
	_, tomb := h.svc.terminal.history[sid]
	h.svc.terminal.mu.Unlock()
	if !tomb {
		t.Fatal("registered session must be tombstoned by closeAll")
	}
}

// TestGateFlipBeforeLandingConvergesAssistSession S4 围栏家族变体:beginCreate
// 与落地之间翻闸(总闸 RemoteAssistEnabled;Device.RemoteTerminalEnabled 同
// 面)——无 closeAll 时 teardown 围栏不触发,create 照常落地,落地后确认
// (confirmAssistCreateAlive)见闸假 → 杀刚落地的 PTY+会话收敛 client_end。
// 修「闸翻关留 active 无主 PTY 的僵尸,唯一收敛原=2h cap、云端不知情」。
//
// 不缩短 agentTerminalCreateWaitTimeout(照旧例本想缩到毫秒级):确认链的
// End 钩子在 create goroutine 内跑,assistCloseTerminal 首窗会等 creating
// 条目(release 在确认之后才跑)——S6/S4 收敛臂让「放弃转后台」的关闭
// goroutine 常态化,它们在循环里裸读该全局旋钮,测试改写即构成跨 goroutine
// 竞态(-race 实证)。本测试不改全局,钩子等待以默认窗(2s)自限。
func TestGateFlipBeforeLandingConvergesAssistSession(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	sid, err := h.svc.assist.RequestAndSignal("")
	if err != nil {
		t.Fatal(err)
	}
	h.spawner.armStart(sid)
	if _, err := h.svc.assist.OnRemoteFrame(map[string]interface{}{
		"type": models.AgentEventAssistApproved, "session_id": sid,
	}); err != nil {
		t.Fatal(err)
	}
	// 等 create 真正卡进门内(beginCreate 同步登记,落地尚远)。
	if !assistWaitUntil(5*time.Second, func() bool {
		h.svc.terminal.mu.Lock()
		_, inCreating := h.svc.terminal.creating[sid]
		h.svc.terminal.mu.Unlock()
		return inCreating
	}) {
		t.Fatal("create must reach beginCreate")
	}

	// beginCreate 与落地之间翻闸(settings 推送落地的同字段;锁外写,照
	// 夹具直写 s.state 的既有惯例)。
	h.svc.mu.Lock()
	h.svc.state.RemoteAssistEnabled = false
	h.svc.mu.Unlock()

	// 放行:create 正常落地(无 closeAll,teardown gen 不变)→ S6 检查
	// get!=nil skip → 落地后确认见闸假 → 杀+client_end 终态。先等落地
	// (未注册时 fakeTerminalAlive 恒 false,先于落地断言会假绿)。
	h.spawner.releaseStart(sid)
	if !assistWaitUntil(5*time.Second, func() bool { return h.svc.terminal.get(sid) != nil }) {
		t.Fatal("delayed create must land after the spawner unblocks")
	}
	if !assistWaitUntil(5*time.Second, func() bool { return !h.fakeTerminalAlive(sid) }) {
		t.Fatal("gate flip between beginCreate and landing must kill the landed PTY")
	}
	snap := h.svc.assist.Snapshot()
	if snap.State != assistStateEnded || snap.EndReason != AssistEndClient {
		t.Fatalf("gate flip must converge the assist session client_end, got %+v", snap)
	}
	// 上行 cancel 帧落缝后再收尾:EndAndSignal 的帧写在钩子 drain 之后,确认
	// goroutine(safeGo)可能仍持着这最后一写——裸返回会先摘上行缝(Cleanup
	// LIFO),写帧回落 currentRemoteWriterFunc 触发共享服务构造(-race 噪声);
	// 顺带钉住关闸族恒 cancel 帧型的上行契约。
	if !assistWaitUntil(5*time.Second, func() bool {
		return len(h.upOfTypes(models.AgentEventAssistCancel)) > 0
	}) {
		t.Fatal("gate flip must uplink assist.cancel{session_id}")
	}
	if c := h.upOfTypes(models.AgentEventAssistCancel); c[len(c)-1]["session_id"] != sid {
		t.Fatalf("gate flip uplink = %v, want assist.cancel{%s}", c, sid)
	}
	// waiter 放行让 exit 帧可达(quiesce 清场依赖)。
	h.spawner.releaseExit()
}

// TestCloseAllFenceRaceSoak -race 浸泡:并发 create(交错门闩)× 循环
// closeAll,终态无活会话、无 panic(围栏与快照两路皆收敛)。
func TestCloseAllFenceRaceSoak(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				h.svc.terminal.closeAll()
				time.Sleep(time.Millisecond)
			}
		}
	}()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sid, err := h.svc.assist.RequestAndSignal("")
			if err != nil {
				return
			}
			_, _ = h.svc.assist.OnRemoteFrame(map[string]interface{}{
				"type": models.AgentEventAssistApproved, "session_id": sid,
			})
		}()
	}
	time.Sleep(300 * time.Millisecond)
	close(stop)
	wg.Wait()
	if !assistWaitUntil(5*time.Second, func() bool {
		h.svc.terminal.mu.Lock()
		n := len(h.svc.terminal.sessions)
		h.svc.terminal.mu.Unlock()
		return n == 0
	}) {
		t.Fatal("soak must converge to zero live sessions")
	}
	// 收尾屏障(S6 帧写):围栏自杀臂的未落地收敛在 create 闭包上行
	// terminal_limit;release 是闭包最后一步,creating 清空=全部闭包(含帧
	// 写)完结,先收尾会撞 Cleanup 摘缝(回落共享服务构造,-race 噪声)。
	if !assistWaitUntil(5*time.Second, func() bool {
		h.svc.terminal.mu.Lock()
		n := len(h.svc.terminal.creating)
		h.svc.terminal.mu.Unlock()
		return n == 0
	}) {
		t.Fatal("soak must drain all in-flight create closures before teardown")
	}
}

// TestOrphanTimerFiresAfterReattachCommitSkips T2 微窗关闭的确定性回归:重附
// 提交(身份发布进 m.mu 提交段)完成后,旧连接的孤儿定时器处置必须 skip
// ——「解锁→swapConn」微窗已随身份迁移消失。
func TestOrphanTimerFiresAfterReattachCommitSkips(t *testing.T) {
	m := newAgentTerminalManager()
	live := newAttachTestSession("t-orphan-micro", newTerminalRingBuffer(4096))
	kills := killRecorder(live)
	var frames []map[string]interface{}
	m.mu.Lock()
	m.sessions["t-orphan-micro"] = live
	m.mu.Unlock()
	adoptConnForTest(live, frameSink(&frames), "conn-old")
	m.ScheduleWebOrphanClose("t-orphan-micro", "conn-old") // arm(from=旧 sink)

	// 真重附(attachLive 走完整提交段:清戳+身份发布)。
	var newFrames []map[string]interface{}
	if !m.attachLive("t-orphan-micro", 24, 80, "", frameSink(&newFrames), "conn-new") {
		t.Fatal("attachLive must hit")
	}

	// 直呼定时器处置(确定性,不等 30m):旧身份判定失配→skip。
	m.fireWebOrphanCloseTimer("t-orphan-micro", "conn-old")
	if atomic.LoadInt32(kills) != 0 {
		t.Fatal("re-attached session must survive stale timer fire")
	}
	m.mu.Lock()
	stampZero := live.detachedAt.IsZero()
	identity := live.liveSink
	m.mu.Unlock()
	if !stampZero {
		t.Fatal("detach stamp must stay cleared after re-attach")
	}
	if identity != any("conn-new") {
		t.Fatalf("live identity must be the new conn, got %v", identity)
	}
}

// TestOrphanTimerClaimBlocksLateStamp T2 认领语义:kill 前置 nil 后,迟到的
// ScheduleWebOrphanClose(同旧身份)不得重盖戳(重置 30m 回收钟)。
func TestOrphanTimerClaimBlocksLateStamp(t *testing.T) {
	m := newAgentTerminalManager()
	live := newAttachTestSession("t-orphan-claim", newTerminalRingBuffer(4096))
	kills := killRecorder(live)
	var frames []map[string]interface{}
	m.mu.Lock()
	m.sessions["t-orphan-claim"] = live
	m.mu.Unlock()
	adoptConnForTest(live, frameSink(&frames), "conn-x")
	m.ScheduleWebOrphanClose("t-orphan-claim", "conn-x")

	// 直呼处置:身份匹配→认领+kill(锁外)。首次 Schedule 已按既有语义盖了
	// 「首次 drop」戳(当时 liveSink==from,盖戳闸放行);认领后迟到清理不得
	// 把戳**重盖**(重置 30m 回收钟)——身份已退位(nil),盖戳闸失配。
	m.fireWebOrphanCloseTimer("t-orphan-claim", "conn-x")
	if atomic.LoadInt32(kills) != 1 {
		t.Fatalf("owned session must be killed once, kills=%d", atomic.LoadInt32(kills))
	}
	m.mu.Lock()
	stampAfterFire := live.detachedAt
	m.mu.Unlock()
	m.ScheduleWebOrphanClose("t-orphan-claim", "conn-x")
	m.mu.Lock()
	stampAfterLate := live.detachedAt
	m.mu.Unlock()
	if !stampAfterLate.Equal(stampAfterFire) {
		t.Fatal("claimed session must not be re-stamped by the late cleanup (clock reset)")
	}
}
