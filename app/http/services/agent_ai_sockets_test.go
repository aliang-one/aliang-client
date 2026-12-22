package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

func newTestAISocketsManager(t *testing.T) *agentAIManager {
	t.Helper()
	return newAgentAIManager()
}

func TestAISocketRegisterUnsubscribeLifecycle(t *testing.T) {
	m := newTestAISocketsManager(t)
	var mu sync.Mutex
	written := 0
	sock := m.registerAISocket("local", func(interface{}) error {
		mu.Lock()
		written++
		mu.Unlock()
		return nil
	})
	if sock == nil || sock.id == "" {
		t.Fatal("socket 未注册")
	}
	m.subscribeAISocket(sock.id, "s1")
	sock.enqueue(map[string]interface{}{"type": "probe"})
	waitUntilFor(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return written == 1
	})
	m.unregisterAISocket(sock.id)
	if got := len(m.aiSockets); got != 0 {
		t.Fatalf("注销后残留 socket: %d", got)
	}
}

func TestAISocketDefersRemoteUnsubscribeUntilRunEnds(t *testing.T) {
	m := newTestAISocketsManager(t)
	remote := m.registerAISocket("remote", func(interface{}) error { return nil })
	local := m.registerAISocket("local", func(interface{}) error { return nil })
	defer m.unregisterAISocket(remote.id)
	defer m.unregisterAISocket(local.id)
	m.sessions["s1"] = &agentAISession{id: "s1", activeRunID: "run-1", runSeq: 1}

	m.subscribeAISocket(remote.id, "s1")
	m.subscribeAISocket(local.id, "s1")
	m.unsubscribeAISocket(remote.id, "s1")
	m.unsubscribeAISocket(local.id, "s1")
	if !remote.subscribed("s1") || local.subscribed("s1") {
		t.Fatal("remote subscription should survive the run while local unsubscribe applies immediately")
	}

	m.subscribeAISocket(remote.id, "s1")
	m.clearRunning("s1", 1, nil)
	if !remote.subscribed("s1") {
		t.Fatal("renewal should keep the subscription after the run ends")
	}

	m.sessions["s1"].activeRunID = "run-2"
	m.sessions["s1"].runSeq = 2
	m.unsubscribeAISocket(remote.id, "s1")
	m.clearRunning("s1", 2, nil)
	if remote.subscribed("s1") {
		t.Fatal("deferred unsubscribe should apply when the run ends")
	}
}

func TestAISocketSlowConsumerDropped(t *testing.T) {
	m := newTestAISocketsManager(t)
	block := make(chan struct{})
	entered := make(chan struct{})
	var enteredOnce sync.Once
	sock := m.registerAISocket("local", func(interface{}) error {
		// pump goroutine 内：只同步，不做断言（禁止 t.Fatal）。once 防御：
		// 测试收尾 close(block) 后 pump 可能再排空缓冲残留（select 对
		// closed/out 两就绪分支随机取舍），write 会被再次进入。
		enteredOnce.Do(func() { close(entered) })
		<-block // 故意不消费
		return nil
	})
	defer close(block)
	// 先投 1 条让 pump 取走并卡死在 write 里：此后 pump 不可能再消费任何
	// 事件，再灌 cap+1 条必然恰好溢出 1 条。（若直接灌 cap+1，pump 可能
	// 抢走其中 1 条使全部投递成功，closed 永不关闭——race 下必现。）
	sock.enqueue(map[string]interface{}{"type": "probe"})
	<-entered
	// 灌满队列 +1 溢出
	for i := 0; i < agentAISocketQueueCap+1; i++ {
		sock.enqueue(map[string]interface{}{"type": "flood", "i": i})
	}
	waitUntilFor(t, time.Second, func() bool {
		select {
		case <-sock.closed:
			return true
		default:
			return false
		}
	})
	m.mu.Lock()
	_, alive := m.aiSockets[sock.id]
	m.mu.Unlock()
	if alive {
		t.Fatal("溢出 socket 应从注册表摘除")
	}
}

func TestAISocketSubscribeUnknownSessionOK(t *testing.T) {
	m := newTestAISocketsManager(t)
	sock := m.registerAISocket("local", func(interface{}) error { return nil })
	m.subscribeAISocket(sock.id, "no-such-session") // 不存在会话允许订阅（列表刷新场景）
	m.unsubscribeAISocket(sock.id, "no-such-session")
	m.unregisterAISocket(sock.id)
}

// TestAISocketSubscribeCapClearsOldestSet 订阅数上限（评审 M5）：第 cap+1 个
// 订阅生效，之前的整组被清（与 completedApprovals 封顶同风格）；无错误、无
// panic——「socket 突然收不到事件」的排查入口是 subscribeAISocket 的 Warn。
func TestAISocketSubscribeCapClearsOldestSet(t *testing.T) {
	m := newTestAISocketsManager(t)
	sock := m.registerAISocket("local", func(interface{}) error { return nil })
	defer m.unregisterAISocket(sock.id)
	for i := 0; i < agentAISocketSubCap+1; i++ {
		m.subscribeAISocket(sock.id, fmt.Sprintf("s-%d", i))
	}
	if sock.subscribed("s-0") {
		t.Fatal("超限全清后首个订阅应消失")
	}
	if !sock.subscribed(fmt.Sprintf("s-%d", agentAISocketSubCap)) {
		t.Fatal("第 cap+1 个订阅应生效")
	}
}

// TestRemoteSocketReRegistration 远端重注册契约：同键换新、旧 socket 关闭、
// 注册表恒只有一条 remote（回归 2026-10-28 AB-BA 死锁：驱逐曾持 m.mu 进
// closeOnce.Do，与慢消费者摘除路径互锁）。
func TestRemoteSocketReRegistration(t *testing.T) {
	m := newTestAISocketsManager(t)
	block := make(chan struct{})
	defer close(block)
	write := func(interface{}) error {
		<-block
		return nil
	}
	sock1 := m.registerAISocket("remote", write)
	if sock1 == nil || sock1.id != agentAIRemoteSocketID {
		t.Fatalf("首次注册远端 id = %v, 期望 %q", sock1, agentAIRemoteSocketID)
	}
	sock2 := m.registerAISocket("remote", write)
	if sock2 == nil || sock2.id != agentAIRemoteSocketID {
		t.Fatalf("重注册远端 id = %v, 期望 %q", sock2, agentAIRemoteSocketID)
	}
	if sock2 == sock1 {
		t.Fatal("重注册应产生新 socket 对象")
	}
	defer m.unregisterAISocket(agentAIRemoteSocketID) // 收尾：让新 pump 退出
	// 旧 socket 的 closed 必须触发（解锁后驱逐关闭）。
	waitUntilFor(t, time.Second, func() bool {
		select {
		case <-sock1.closed:
			return true
		default:
			return false
		}
	})
	// 新 socket 活跃且独占注册表唯一 remote 条目。
	m.mu.Lock()
	live := m.aiSockets[agentAIRemoteSocketID]
	remoteCount := 0
	for _, s := range m.aiSockets {
		if s.role == "remote" {
			remoteCount++
		}
	}
	m.mu.Unlock()
	if live != sock2 {
		t.Fatal("注册表 remote 键应指向新 socket")
	}
	if !sock2.alive() {
		t.Fatal("新 socket 应活跃")
	}
	if remoteCount != 1 {
		t.Fatalf("注册表 remote 条目数 = %d, 期望 1", remoteCount)
	}
}

// TestRunEventFanOutToSubscriber run 事件扇出：origin 内联写出 + 订阅者收到
// 副本；未订阅 socket 不收 run 流事件。originWrite 与 origin socket 的写函数
// 是同一闭包（生产等价：HandleAIStream 注册与 origin 内联走同一 writeJSON）。
func TestRunEventFanOutToSubscriber(t *testing.T) {
	m := newTestAISocketsManager(t)
	originWritten := make(chan struct{}, 8)
	subWritten := make(chan map[string]interface{}, 8)
	bystanderWritten := make(chan map[string]interface{}, 8)
	originWrite := func(interface{}) error {
		originWritten <- struct{}{}
		return nil
	}
	origin := m.registerAISocket("local", originWrite)
	sub := m.registerAISocket("local", func(p interface{}) error {
		subWritten <- p.(map[string]interface{})
		return nil
	})
	m.registerAISocket("local", func(p interface{}) error {
		bystanderWritten <- p.(map[string]interface{})
		return nil
	})
	m.subscribeAISocket(sub.id, "s1")

	write := m.fanOutWrite(origin.id, "s1", originWrite)
	_ = write(map[string]interface{}{"type": "ai.delta", "delta": "x"})

	<-originWritten // origin 已内联写出
	select {
	case got := <-subWritten:
		if got["type"] != "ai.delta" {
			t.Fatalf("订阅者收到错误事件: %v", got["type"])
		}
	case <-time.After(time.Second):
		t.Fatal("订阅者未收到 run 事件")
	}
	// 未订阅 socket 不收 run 流事件（非审批族只按订阅扇出）。
	time.Sleep(50 * time.Millisecond)
	select {
	case got := <-bystanderWritten:
		t.Fatalf("未订阅 socket 不应收到 run 事件,收到 %v", got["type"])
	default:
	}
}

// TestApprovalBroadcastReachesNonSubscriber 审批族事件广播到全部活跃 socket
// （不看订阅，spec §4.1 双端审核语义）；origin（此处=未注册的常驻 remote id）
// 被跳过不影响他人收到。
func TestApprovalBroadcastReachesNonSubscriber(t *testing.T) {
	m := newTestAISocketsManager(t)
	got := make(chan map[string]interface{}, 8)
	m.registerAISocket("local", func(p interface{}) error {
		got <- p.(map[string]interface{})
		return nil
	})
	write := m.fanOutWrite(agentAIRemoteSocketID, "s1", func(interface{}) error { return nil })
	_ = write(map[string]interface{}{"type": models.AgentEventAIApprovalRequest, "session_id": "s1"})
	select {
	case p := <-got:
		if p["type"] != models.AgentEventAIApprovalRequest {
			t.Fatalf("期望审批广播,收到 %v", p["type"])
		}
	case <-time.After(time.Second):
		t.Fatal("未订阅 socket 未收到审批广播")
	}
}

// TestOriginSocketNotDuplicated origin 去重：包装内层的 originWrite 恰好执行
// 1 次（内联）；fan-out 跳过 origin socket，sock 自己的写函数不再被调——总数
// 必须是 1，出现 2 即去重失效。socket 必须订阅该会话（评审 I1）：非审批族
// 事件只按订阅扇出，不订阅时 fan-out 本来就无目标，origin 传空也照样绿
// （守卫形同虚设）。
func TestOriginSocketNotDuplicated(t *testing.T) {
	m := newTestAISocketsManager(t)
	count := make(chan struct{}, 32)
	sock := m.registerAISocket("local", func(interface{}) error { count <- struct{}{}; return nil })
	m.subscribeAISocket(sock.id, "s1")
	write := m.fanOutWrite(sock.id, "s1", func(interface{}) error { count <- struct{}{}; return nil })
	_ = write(map[string]interface{}{"type": "ai.delta"})
	waitUntilFor(t, time.Second, func() bool { return len(count) == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := len(count); n != 1 {
		t.Fatalf("origin 事件应恰好写一次,实际 %d", n)
	}
}

// TestOriginSocketStampedOnSessionViaCreate create 路径落标：入站帧盖
// __origin_socket 后，DispatchLocalAI 走 create()，session.originSocket 应等于
// 发起 socket 的注册表 id（Task 5 标记链的第一环）。
//
// provider 用 "auto" 而非 "agentcore"（评审 M3）：create() 在注册前就校验
// provider，非法值直接报错返回、会话根本不落标——非法 provider 在这里只会
// 造出空转用例；create() 今日不 spawn，选 auto 是纵深防御：即使未来 create
// 引入 spawn，auto 也不会显式命中 agentcore（agentAIUseAgentCore 只认显式值，
// auto 唯一的 agentcore 通路是 CLI 全缺席时的 fallback 改写）。不可拨本机
// 56432 是硬约束。
func TestOriginSocketStampedOnSessionViaCreate(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	sock := m.registerAISocket("local", func(interface{}) error { return nil })
	defer m.unregisterAISocket(sock.id)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":                   models.AgentEventAISessionCreate,
		"session_id":             "origin-stamp-c1",
		"provider":               "auto",
		"mode":                   "vibe",
		"project_path":           t.TempDir(),
		agentAIOriginSocketField: sock.id,
	}, func(interface{}) error { return nil })
	m.mu.Lock()
	s := m.sessions["origin-stamp-c1"]
	var got string
	if s != nil {
		got = s.originSocket
	}
	m.mu.Unlock()
	if s == nil {
		t.Fatal("create 未注册会话")
	}
	if got != sock.id {
		t.Fatalf("session.originSocket = %q, 期望 %q", got, sock.id)
	}
}

// TestOriginSocketStampedOnSessionViaMessage message 路径落标：会话已存在时，
// 第二临界区（lastActiveAt 同点）应把入站标记落到 session.originSocket。
// provider 用非法值让回合在落标点之后立刻以 ai.error 收场——不真正 spawn
// 任何 provider（agentcore 会拨本机 56432，测试环境绝不能碰）。
func TestOriginSocketStampedOnSessionViaMessage(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	sock := m.registerAISocket("local", func(interface{}) error { return nil })
	defer m.unregisterAISocket(sock.id)
	written := make(chan map[string]interface{}, 8)
	dispense := func(p interface{}) error {
		if row, ok := p.(map[string]interface{}); ok {
			written <- row
		}
		return nil
	}
	svc.DispatchLocalAI(map[string]interface{}{
		"type":       models.AgentEventAISessionCreate,
		"session_id": "origin-stamp-m1",
		// "auto" 而非 "agentcore"：同 TestOriginSocketStampedOnSessionViaCreate
		// 的理由（M3），create 铺底也不给未来 spawn 留 56432 通路。
		"provider":               "auto",
		"mode":                   "vibe",
		"project_path":           t.TempDir(),
		agentAIOriginSocketField: sock.id,
	}, dispense)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":                   models.AgentEventAIMessage,
		"session_id":             "origin-stamp-m1",
		"message_id":             "m1",
		"content":                "hi",
		"provider":               "no-such-provider",
		agentAIOriginSocketField: sock.id,
	}, dispense)
	m.mu.Lock()
	s := m.sessions["origin-stamp-m1"]
	var got string
	if s != nil {
		got = s.originSocket
	}
	m.mu.Unlock()
	if got != sock.id {
		t.Fatalf("session.originSocket = %q, 期望 %q", got, sock.id)
	}
	// 回合应被非法 provider 拦下（ai.error），证明失败发生在落标之后、spawn 之前。
	// 注意排空写法：len(chan) 随接收收缩，`i < len(ch)` 的计数循环只会读一半。
	sawError := false
drain:
	for {
		select {
		case row := <-written:
			if row["type"] == models.AgentEventAIError {
				sawError = true
				break drain
			}
		default:
			break drain
		}
	}
	if !sawError {
		t.Fatal("message 未以 ai.error 收场（非法 provider 应在落标后被拒）")
	}
}

// TestRunEmitterCarriesRunOriginSocket runEmitter 把 run.originSocketID 接进
// fan-out 去重：Task 4 阶段恒空（无去重），Task 5 填充后 origin socket 不得
// 再收到副本。socket 必须订阅该会话（评审 I1）：ai.delta 非审批族、只按订阅
// 扇出——不订阅时丢失 origin 的退化路径（originSocketID=""）同样全绿，断言
// 抓不到回归；订阅后丢 origin 必然 count==2 而失败。
func TestRunEmitterCarriesRunOriginSocket(t *testing.T) {
	m := newTestAISocketsManager(t)
	count := make(chan struct{}, 16)
	sock := m.registerAISocket("local", func(interface{}) error { count <- struct{}{}; return nil })
	defer m.unregisterAISocket(sock.id)
	m.subscribeAISocket(sock.id, "s1")
	emitter := m.runEmitter(agentAIRun{sessionID: "s1", originSocketID: sock.id},
		func(interface{}) error { count <- struct{}{}; return nil })
	_ = emitter.emit(map[string]interface{}{"type": "ai.delta", "delta": "x"})
	waitUntilFor(t, time.Second, func() bool { return len(count) == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := len(count); n != 1 {
		t.Fatalf("origin 事件应恰好写一次(内联),实际 %d", n)
	}
}

// TestDispatchLocalAISubscribeRepliesSnapshot 订阅握手（spec §4.1）：本机聊天
// 连接经 DispatchLocalAI 订阅任意会话，必须在同连接回一个 ai.session.snapshot
// ——未知会话也回（status=idle，列表刷新场景友好）。socket 透传是裸泵，此
// 端点只存在于 agent 进程，订阅落地全靠 DispatchLocalAI 这条 case。
func TestDispatchLocalAISubscribeRepliesSnapshot(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	// 2026-11-09 序仲裁改造：已盖章注册的 socket 走队列下发（与 delta 同通道
	// FIFO），快照经 socket 自身写闭包到达本连接——不再是 DispatchLocalAI 的
	// writeJSON 直写。断言通道随之迁到 socket 写闭包。
	replies := make(chan map[string]interface{}, 8)
	sock := m.registerAISocket("local", func(p interface{}) error {
		replies <- p.(map[string]interface{})
		return nil
	})
	defer m.unregisterAISocket(sock.id)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":                   models.AgentEventAISessionSubscribe,
		"session_id":             "any-session",
		agentAIOriginSocketField: sock.id,
	}, func(p interface{}) error {
		replies <- p.(map[string]interface{})
		return nil
	})
	select {
	case p := <-replies:
		if p["type"] != models.AgentEventAISessionSnapshot {
			t.Fatalf("期望快照回包,收到 %v", p["type"])
		}
	case <-time.After(time.Second):
		t.Fatal("订阅未回快照")
	}
}

// TestDispatchLocalAISubscribeCarriesTranscriptAndPending 快照内容：转录来自
// journal 读侧解析（manager 自己的 coreJournal.dir，不读真机 ~/.aliang）、
// 待审批来自会话订阅表、状态按 cancel 非空=running。订阅帧不带 origin 标记
// 也要能回快照（订阅≠发起，socketID 为空合法）。
func TestDispatchLocalAISubscribeCarriesTranscriptAndPending(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	// 准备一个有 journal 历史与会话的会话。
	dir := t.TempDir()
	m.coreJournal = newAgentCoreJournal(dir)
	m.coreJournal.ensureSessionHeader("s-snap", "/proj", "glm-5.3", "", time.Now().UTC().Format(time.RFC3339), "phone", nil, nil, "")
	m.coreJournal.appendUser("s-snap", "m1", "第一问", time.Now().UTC().Format(time.RFC3339))
	m.coreJournal.appendAssistant("s-snap", "a1", "第一答", time.Now().UTC().Format(time.RFC3339))
	m.mu.Lock()
	m.sessions["s-snap"] = &agentAISession{id: "s-snap", cancel: func() {}} // cancel 非空=running
	m.approvals[agentAIApprovalMapKey("s-snap", "ap-1")] = &agentAIApprovalWaiter{
		sessionID: "s-snap",
		runSeq:    1,
		request:   agentAIApprovalRequest{ID: "ap-1", Kind: "tool", Provider: "agentcore"},
	}
	m.mu.Unlock()

	replies := make(chan map[string]interface{}, 8)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":       models.AgentEventAISessionSubscribe,
		"session_id": "s-snap",
	}, func(p interface{}) error { replies <- p.(map[string]interface{}); return nil })
	select {
	case p := <-replies:
		if p["status"] != "running" {
			t.Fatalf("快照状态应 running,实际 %v", p["status"])
		}
		tr, _ := p["transcript"].([]map[string]interface{})
		if len(tr) != 2 {
			t.Fatalf("快照转录应 2 条,实际 %d: %v", len(tr), p["transcript"])
		}
		pend, _ := p["pending_approvals"].([]map[string]interface{})
		if len(pend) != 1 || pend[0]["approval_id"] != "ap-1" {
			t.Fatalf("快照待审批应 1 项 ap-1,实际 %v", p["pending_approvals"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到快照")
	}
}

// TestDispatchLocalAISnapshotTranscriptBounded 快照转录传输层限幅（评审 I1）：
// 单条文本按清单口径截断（agentVibeTranscriptMaxContentRunes，与
// agent_inventory_agentcore.go 同一 helper），总条数只保最近
// agentAISnapshotTranscriptCap 条。解析器 readAgentCoreJournalHistoryFrom
// 必须仍返回全文——Task 11 内存续聊恢复靠它，截断只发生在快照传输层。
func TestDispatchLocalAISnapshotTranscriptBounded(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	dir := t.TempDir()
	m.coreJournal = newAgentCoreJournal(dir)
	ts := time.Now().UTC().Format(time.RFC3339)
	m.coreJournal.ensureSessionHeader("s-bound", "/proj", "glm-5.3", "", ts, "phone", nil, nil, "")
	for i := 0; i < 210; i++ {
		m.coreJournal.appendUser("s-bound", fmt.Sprintf("m-%d", i), fmt.Sprintf("问%d", i), ts)
	}
	// 末条超长（5000 rune）：验证单条截断到恰好 agentVibeTranscriptMaxContentRunes。
	big := strings.Repeat("长", 5000)
	m.coreJournal.appendUser("s-bound", "m-big", big, ts)

	replies := make(chan map[string]interface{}, 8)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":       models.AgentEventAISessionSubscribe,
		"session_id": "s-bound",
	}, func(p interface{}) error { replies <- p.(map[string]interface{}); return nil })
	var p map[string]interface{}
	select {
	case p = <-replies:
	case <-time.After(2 * time.Second):
		t.Fatal("未收到快照")
	}
	tr, _ := p["transcript"].([]map[string]interface{})
	if len(tr) != agentAISnapshotTranscriptCap {
		t.Fatalf("快照转录应限 %d 条,实际 %d", agentAISnapshotTranscriptCap, len(tr))
	}
	// 共 211 条，丢最旧 11 条 → 首条应是问11（保最近 200 条）。
	if got, _ := tr[0]["text"].(string); got != "问11" {
		t.Fatalf("应丢弃最旧、保留最近 %d 条: 首条=%v", agentAISnapshotTranscriptCap, tr[0]["text"])
	}
	last, _ := tr[len(tr)-1]["text"].(string)
	if n := len([]rune(last)); n != agentVibeTranscriptMaxContentRunes {
		t.Fatalf("末条超长文本应截断到 %d rune,实际 %d", agentVibeTranscriptMaxContentRunes, n)
	}
	// 解析器本身仍返回全文（Task 11 内存恢复依赖，I1 只许动传输层）。
	hist, _, err := readAgentCoreJournalHistoryFrom(dir, "s-bound")
	if err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	if len(hist) != 211 {
		t.Fatalf("解析器应返回全部 211 条,实际 %d", len(hist))
	}
	if hist[len(hist)-1].Content != big {
		t.Fatal("解析器必须保留全文（截断只在快照传输层）")
	}
}

// TestBuildSessionSnapshotAppendsInterruptedNote RUN-01/RUN-09(2026-12-06 真机):
// 上一回合因 agent 重启中断时,订阅快照尾部与详情接口同口径补一条系统说明行。
// 缺它时前端「本地草稿对账」按 journal 无失败行把断线标红的气泡洗白成 done,
// 原因永远补不上。无标记不追加;重建不重复(说明行不写 journal,每次恰一条)。
// 标记文件走生产路径解析,隔离 HOME / ALIANG_DATA_DIR。
func TestBuildSessionSnapshotAppendsInterruptedNote(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ALIANG_DATA_DIR", home)
	m := newTestAISocketsManager(t)
	dir := t.TempDir()
	m.coreJournal = newAgentCoreJournal(dir)
	ts := time.Now().UTC().Format(time.RFC3339)
	m.coreJournal.ensureSessionHeader("s-int", "/proj", "glm-5.3", "", ts, "phone", nil, nil, "")
	m.coreJournal.appendUser("s-int", "m-u1", "问", ts)

	p := m.buildSessionSnapshotPayload("s-int")
	tr, _ := p["transcript"].([]map[string]interface{})
	if len(tr) != 1 {
		t.Fatalf("无中断标记时快照应只有 journal 行,实际 %d", len(tr))
	}

	at := time.Now().UTC().Truncate(time.Second)
	rememberInterrupted("s-int", inflightInterruptedReason, at)
	for i := 0; i < 2; i++ {
		p = m.buildSessionSnapshotPayload("s-int")
		tr, _ = p["transcript"].([]map[string]interface{})
		if len(tr) != 2 {
			t.Fatalf("第 %d 次:快照应为 journal 行 + 说明行 = 2,实际 %d", i+1, len(tr))
		}
		last := tr[1]
		if last["role"] != "system" || last["text"] != inflightInterruptedReason {
			t.Fatalf("尾行应为中断说明 system 行,实际 %v", last)
		}
		if mid, _ := last["message_id"].(string); !strings.HasPrefix(mid, "interrupted-") {
			t.Fatalf("说明行 id 应带 interrupted- 前缀,实际 %q", mid)
		}
		if got, _ := last["ts"].(string); got != at.Format(time.RFC3339) {
			t.Fatalf("说明行 ts 应为标记时刻 %s,实际 %q", at.Format(time.RFC3339), got)
		}
		// RUN-04:说明行带链计数(首次 = 1)。
		if got, _ := last["interrupt_count"].(int); got != 1 {
			t.Fatalf("说明行 interrupt_count = %v, want 1", last["interrupt_count"])
		}
	}
}

// TestDispatchLocalAIOptionResponseRouted option.response 本机作答入口：从
// default unsupported 分支捞出来，路由进 manager 既有 optionResponse（不改它）。
// 用缺字段的帧触发 optionResponse 自身守卫错误——合法帧遇未知会话在
// optionResponse 内静默 no-op（无回包可断言），缺字段错误则是可断言的路由
// 证据：若仍走 default 会回 "unsupported local AI event type: ai.option.response"。
func TestDispatchLocalAIOptionResponseRouted(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	replies := make(chan map[string]interface{}, 8)
	svc.DispatchLocalAI(map[string]interface{}{
		"type": models.AgentEventAIOptionResponse,
	}, func(p interface{}) error { replies <- p.(map[string]interface{}); return nil })
	waitUntilFor(t, time.Second, func() bool { return len(replies) > 0 })
	p := <-replies
	if p["type"] == models.AgentEventAIError && strings.Contains(fmt.Sprint(p["error"]), "unsupported") {
		t.Fatalf("option.response 仍走 unsupported 分支: %v", p)
	}
	if !strings.Contains(fmt.Sprint(p["error"]), "missing session_id or option_id") {
		t.Fatalf("应回 optionResponse 自身守卫错误,实际 %v", p)
	}
}

// TestDispatchLocalAIToolAskResponseRouted tool_ask.response 本机作答入口：
// 与远端同语义（run 阻塞在 ask_user 上时必须能答，不受本地开关门）。路由
// 证据=toolAskResponse 懒初始化 tool ask 桥（default 分支不会建桥；作答投递
// 进桥不写 writeJSON，无回包可断言）。
func TestDispatchLocalAIToolAskResponseRouted(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	svc.DispatchLocalAI(map[string]interface{}{
		"type":           models.AgentEventToolAskResponse,
		"interaction_id": "ta-route-1",
		"status":         "answered",
	}, func(p interface{}) error { return nil })
	m.mu.Lock()
	hasBridge := m.toolAsk != nil
	m.mu.Unlock()
	if !hasBridge {
		t.Fatal("tool_ask.response 未路由进 toolAskResponse（桥未初始化）")
	}
}

// waitUntilFor 轮询等待（注意：包内 agent_tui_turn_test.go 已有两个参数的
// waitFor(t, cond)，本 helper 用不同名字避免重名冲突）。
func waitUntilFor(t *testing.T, d time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("waitUntilFor 超时")
}

// 阶段 3：服务端为打开会话详情的手机代发订阅——远端 WS 路由（与本地
// DispatchLocalAI 同语义：订阅挂 remote 常驻 socket、回快照；不受
// aiControlEnabled 门）。测试钉：订阅注册 + 快照回包 + 未知会话 idle 不报错
// + 退订生效。
func TestRemoteSubscribeRepliesSnapshotAndRegisters(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	// 生产中 remote 常驻 socket 由 runRemoteAgentSession 的 ensureRemoteAISocket
	// 注册（连接建立先于任何帧），其写闭包是 currentRemoteWriter() 间接层——
	// 与帧内 writeJSON 同一 sink。测试同序注册并用同一 sink 收包：2026-11-09
	// 序仲裁改造后快照走 socket 队列（与 delta 同通道 FIFO），不再经帧内
	// writeJSON 直写，故断言通道必须挂在 socket 写闭包上。
	replies := make(chan map[string]interface{}, 8)
	write := func(p interface{}) error { replies <- p.(map[string]interface{}); return nil }
	sock := m.registerAISocket("remote", write)
	defer m.unregisterAISocket(sock.id)

	svc.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type": models.AgentEventAISessionSubscribe, "session_id": "s-remote-1",
	}, write)
	select {
	case p := <-replies:
		if p["type"] != models.AgentEventAISessionSnapshot {
			t.Fatalf("远端订阅应回快照,收到 %v", p["type"])
		}
		if p["status"] != "idle" {
			t.Fatalf("未知会话快照应 idle,实际 %v", p["status"])
		}
	case <-time.After(time.Second):
		t.Fatal("远端订阅未回快照")
	}
	m.mu.Lock()
	registered := m.aiSockets[agentAIRemoteSocketID]
	subscribed := registered != nil && registered.subscribed("s-remote-1")
	m.mu.Unlock()
	if !subscribed {
		t.Fatal("订阅未挂到 remote 常驻 socket")
	}

	// aiControlEnabled=false 的设备也允许订阅（只读观察语义）——门在业务帧上
	svc.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type": models.AgentEventAISessionUnsubscribe, "session_id": "s-remote-1",
	}, write)
	m.mu.Lock()
	subscribed = registered != nil && registered.subscribed("s-remote-1")
	m.mu.Unlock()
	if subscribed {
		t.Fatal("退订未生效")
	}
}

// TestDispatchLocalAISnapshotQueuedAfterPendingDeltas（2026-11-09 审计吞流
// 根因）：订阅前已在 pump 队列里的在途 delta，快照必须排在它之后——旧实现
// 快照在读 goroutine 上内联直写、可抢在已入队 delta 之前到达，客户端先收
// 全 done 快照再收迟到 delta，delta 被 ensureAssistantBubble 的 done 屏障
// 吞掉（表现为答案消失）。快照改经队列下发后，FIFO 保证序。
func TestDispatchLocalAISnapshotQueuedAfterPendingDeltas(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	dir := t.TempDir()
	m.coreJournal = newAgentCoreJournal(dir)
	ts := time.Now().UTC().Format(time.RFC3339)
	m.coreJournal.ensureSessionHeader("s-q", "/proj", "glm-5.3", "", ts, "phone", nil, nil, "")
	m.coreJournal.appendUser("s-q", "m1", "第一问", ts)
	m.coreJournal.appendAssistant("s-q", "a1", "第一答", ts)

	seq := make(chan string, 8)
	sock := m.registerAISocket("local", func(p interface{}) error {
		row := p.(map[string]interface{})
		seq <- fmt.Sprint(row["type"])
		return nil
	})
	defer m.unregisterAISocket(sock.id)

	// 订阅前入队一枚在途 delta（模拟 pump 队列里已排着的流式帧）。
	sock.enqueue(map[string]interface{}{"type": "ai.delta", "session_id": "s-q", "delta": "…"})

	svc.DispatchLocalAI(map[string]interface{}{
		"type":                   models.AgentEventAISessionSubscribe,
		"session_id":             "s-q",
		agentAIOriginSocketField: sock.id,
	}, func(p interface{}) error { return nil })

	first := <-seq
	second := <-seq
	if first != "ai.delta" || second != models.AgentEventAISessionSnapshot {
		t.Fatalf("期望 [ai.delta, snapshot],实际 [%s, %s]", first, second)
	}
}

// TestDispatchLocalAISnapshotAlwaysCarriesPendingApprovals 快照权威清卡契约
// (2026-11-09 桌面卡滞留家族③):旧实现 pending 为空时整字段缺席,前端
// running 态无从区分「无在挂」与「旧版 agent」,只能只 upsert 不清卡——别端
// 已作答的卡在桌面永 pending。新契约:pending_approvals 恒在场(空集=权威
// 「无在挂」),前端据字段在场与否决定是否权威清卡(缺席=旧 agent 不越权)。
func TestDispatchLocalAISnapshotAlwaysCarriesPendingApprovals(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	dir := t.TempDir()
	m.coreJournal = newAgentCoreJournal(dir)
	m.coreJournal.ensureSessionHeader("s-nopending", "/proj", "glm-5.3", "", time.Now().UTC().Format(time.RFC3339), "phone", nil, nil, "")
	m.mu.Lock()
	m.sessions["s-nopending"] = &agentAISession{id: "s-nopending", cancel: func() {}} // running 且无在挂审批
	m.mu.Unlock()

	replies := make(chan map[string]interface{}, 8)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":       models.AgentEventAISessionSubscribe,
		"session_id": "s-nopending",
	}, func(p interface{}) error { replies <- p.(map[string]interface{}); return nil })
	select {
	case p := <-replies:
		if _, ok := p["pending_approvals"]; !ok {
			t.Fatalf("快照必须显式携带 pending_approvals(空集=权威无在挂),实际缺席: %v", p)
		}
		if pend, _ := p["pending_approvals"].([]map[string]interface{}); len(pend) != 0 {
			t.Fatalf("无在挂审批时空集应为 0 项,实际 %v", pend)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到快照")
	}
}

// TestSubscribeAISocketCapEvictsOldestKeepsActiveRun：订阅超限逐最旧而非全清
// （审计 2026-11-17 P1——全清会连坐在飞 run 与详情页订阅，started/delta 无重
// 放通道）。活跃 run 的订阅必须存活。
func TestSubscribeAISocketCapEvictsOldestKeepsActiveRun(t *testing.T) {
	m := newTestAISocketsManager(t)
	sock := m.registerAISocket("remote", func(interface{}) error { return nil })
	if sock == nil {
		t.Fatal("socket 未注册")
	}
	m.mu.Lock()
	m.sessions["sess-active"] = &agentAISession{activeRunID: "run-a"}
	m.mu.Unlock()
	for i := 0; i < agentAISocketSubCap; i++ {
		m.subscribeAISocket(sock.id, fmt.Sprintf("sess-%02d", i))
	}
	m.subscribeAISocket(sock.id, "sess-active") // 第 65 个：触发逐出

	sock.mu.Lock()
	defer sock.mu.Unlock()
	if _, ok := sock.subs["sess-active"]; !ok {
		t.Fatal("cap 逐出后新订阅必须成功")
	}
	if _, ok := sock.subs["sess-00"]; ok {
		t.Fatal("最旧非活跃订阅应被逐出（旧全清策略会连坐清光）")
	}
	if _, ok := sock.subs["sess-01"]; !ok {
		t.Fatal("次旧订阅应保留")
	}
	if len(sock.subs) != agentAISocketSubCap {
		t.Fatalf("订阅数 = %d, want %d", len(sock.subs), agentAISocketSubCap)
	}
}

// TestSubscribeAISocketCapAllActiveFallbackTerminates：满表全是活跃 run 的极端
// 场景（cap=64 不现实，纯防御）：轮转一圈后兜底逐最旧，必须可终止不死循环。
func TestSubscribeAISocketCapAllActiveFallbackTerminates(t *testing.T) {
	m := newTestAISocketsManager(t)
	sock := m.registerAISocket("remote", func(interface{}) error { return nil })
	if sock == nil {
		t.Fatal("socket 未注册")
	}
	for i := 0; i < agentAISocketSubCap; i++ {
		id := fmt.Sprintf("sess-a%02d", i)
		m.mu.Lock()
		m.sessions[id] = &agentAISession{activeRunID: "run-" + id}
		m.mu.Unlock()
		m.subscribeAISocket(sock.id, id)
	}
	m.subscribeAISocket(sock.id, "sess-tail")

	sock.mu.Lock()
	defer sock.mu.Unlock()
	if _, ok := sock.subs["sess-a00"]; ok {
		t.Fatal("全活跃兜底应逐出最旧")
	}
	if _, ok := sock.subs["sess-a01"]; !ok {
		t.Fatal("次旧订阅应保留")
	}
	if _, ok := sock.subs["sess-tail"]; !ok {
		t.Fatal("新订阅应成功")
	}
}

// TestPumpDeathSalvagesQueuedSubagentTerminals：pump 临终打捞（审计 2026-11-17
// P2——「入队成功但 pump 随后死亡」窗口里终态帧静默丢、绕过断线暂存）。三条死
// 亡路径之一（写失败）：手上的帧+队列残留一并交回，子 agent 终态帧进暂存，其余
// 帧按旧行为丢弃。
func TestPumpDeathSalvagesQueuedSubagentTerminals(t *testing.T) {
	m := newTestAISocketsManager(t)
	release := make(chan struct{})
	sock := m.registerAISocket("local", func(interface{}) error {
		<-release // 卡住 pump：保证三条帧全部入队后再统一死亡
		return errors.New("dead wire")
	})
	if sock == nil {
		t.Fatal("socket 未注册")
	}
	term := func(task string) map[string]interface{} {
		return map[string]interface{}{
			"type": models.AgentEventAISubagent, "session_id": "sess-x", "task_id": task, "phase": "completed",
		}
	}
	sock.enqueue(term("task-1"))
	sock.enqueue(map[string]interface{}{"type": models.AgentEventAIDelta, "session_id": "sess-x"})
	sock.enqueue(term("task-2"))
	close(release) // 放行：write 失败 → pump 死亡 → deliverUnsent 打捞

	waitUntilFor(t, 3*time.Second, func() bool {
		return m.pendingSubagentTerminalCount() == 2
	})
	m.mu.Lock()
	_, ok1 := m.pendingSubagentTerminals["sess-x|task-1"]
	_, ok2 := m.pendingSubagentTerminals["sess-x|task-2"]
	m.mu.Unlock()
	if !ok1 || !ok2 {
		t.Fatal("pump 死亡时应暂存两帧子 agent 终态")
	}
}

// TestSubscribeAndEnqueueSnapshotBehavior：订阅+快照入队合一临界区的行为面
// （2026-11-17 审计 P2 序修复）——socket 在册时快照走 pump 不走直写且订阅生效；
// socket 缺席（半订阅极端）回落直写，只读握手语义不变。
func TestSubscribeAndEnqueueSnapshotBehavior(t *testing.T) {
	m := newTestAISocketsManager(t)
	var mu sync.Mutex
	var got []interface{}
	sock := m.registerAISocket("remote", func(v interface{}) error {
		mu.Lock()
		got = append(got, v)
		mu.Unlock()
		return nil
	})
	if sock == nil {
		t.Fatal("socket 未注册")
	}
	payload := map[string]interface{}{"type": "ai.session.snapshot", "session_id": "sess-snap"}
	m.subscribeAndEnqueueSnapshot(sock.id, "sess-snap", payload, func(interface{}) error {
		t.Error("socket 在册时快照不应回落直写")
		return nil
	})
	waitUntilFor(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1
	})
	if !sock.subscribed("sess-snap") {
		t.Fatal("合一方法应完成订阅")
	}

	// socket 缺席：回落直写。
	direct := 0
	m.subscribeAndEnqueueSnapshot("nonexistent-sock", "sess-2", payload, func(interface{}) error {
		mu.Lock()
		direct++
		mu.Unlock()
		return nil
	})
	mu.Lock()
	defer mu.Unlock()
	if direct != 1 {
		t.Fatalf("缺席 socket 应回落直写一次, got %d", direct)
	}
}

// 审批族广播白名单（2026-11-26 症状2同批）：tool_ask.cancel 此前缺席——
// 非订阅/非发起端（仪表盘/另一台设备）对 run 终结时发出的作废帧永收不到，
// 卡滞留 pending。前端路由链（isApprovalFamily）与重连预算词表均已含
// tool_ask.cancel，后端单侧缺席即单点失明。
func TestAgentAIEventIsApprovalFamilyToolAskCancel(t *testing.T) {
	cases := []struct {
		typ  string
		want bool
	}{
		{models.AgentEventToolAskCancel, true},
		{models.AgentEventToolAskRequest, true},
		{models.AgentEventAIOptionCancelled, true},
		{models.AgentEventAIApprovalCancelled, true},
		{models.AgentEventAIDelta, false},
		{models.AgentEventAIRunProgress, false},
	}
	for _, tc := range cases {
		payload := map[string]interface{}{"type": tc.typ}
		if got := agentAIEventIsApprovalFamily(payload); got != tc.want {
			t.Fatalf("type=%s got=%v want=%v", tc.typ, got, tc.want)
		}
	}
}

// TestDispatchLocalAISnapshotTranscriptPreservesOptionFence 快照传输限幅的
// 围栏保活（2026-11-25 local-mwl6wqyvv5ysrg 手机端选项卡消失事故）：单条
// 文本超 4000 rune 且 aliang-options 围栏骑跨截断点时，快照文本必须携带
// 完整围栏——接收端静态选项卡解析（正则要闭合 ```、裸 JSON 兜底要配平 {}）
// 对半截围栏双双失效。
func TestDispatchLocalAISnapshotTranscriptPreservesOptionFence(t *testing.T) {
	m := newTestAISocketsManager(t)
	svc := &AgentService{ai: m}
	dir := t.TempDir()
	m.coreJournal = newAgentCoreJournal(dir)
	ts := time.Now().UTC().Format(time.RFC3339)
	m.coreJournal.ensureSessionHeader("s-fence", "/proj", "glm-5.3", "", ts, "phone", nil, nil, "")
	optionJSON := `{"v":2,"title":"构建策略","options":[{"id":"nodeps-triton","label":"最小绕过"},{"id":"wait-upstream","label":"等上游"}]}`
	text := strings.Repeat("析", 3900) + "```aliang-options\n" + optionJSON + "\n```"
	if n := len([]rune(text)); n <= agentVibeTranscriptMaxContentRunes {
		t.Fatalf("测试向量必须超限: %d runes", n)
	}
	m.coreJournal.appendUser("s-fence", "m-fence", text, ts)

	replies := make(chan map[string]interface{}, 8)
	svc.DispatchLocalAI(map[string]interface{}{
		"type":       models.AgentEventAISessionSubscribe,
		"session_id": "s-fence",
	}, func(p interface{}) error { replies <- p.(map[string]interface{}); return nil })
	select {
	case p := <-replies:
		tr, _ := p["transcript"].([]map[string]interface{})
		if len(tr) != 1 {
			t.Fatalf("快照转录应 1 条,实际 %d: %v", len(tr), p["transcript"])
		}
		got, _ := tr[0]["text"].(string)
		if got != text {
			t.Fatalf("快照文本应保活完整围栏: got %d runes, tail %q",
				len([]rune(got)), tailRunesForTest(got, 60))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未收到快照")
	}
}
