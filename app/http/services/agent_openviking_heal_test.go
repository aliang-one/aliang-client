package services

// OpenViking 自愈循环与唤醒(批次 1 spec §5.1、§8「自愈循环」)。测试只跑循环本体
// openVikingHealLoop、用 ctx 取消结束,不调用 Start*(后台循环不得与测试里的家目录
// 替换并发)。时钟与定时器全是假的:时间只在 advance 时前进,每轮处理完有同步点,
// 逐步确定性驱动,不靠 sleep 猜。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// openVikingFakeClock 假时钟:after 登记定时器,advance 推进并触发到点的定时器。
type openVikingFakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []*openVikingFakeTimer
}

type openVikingFakeTimer struct {
	clock *openVikingFakeClock
	at    time.Time
	ch    chan time.Time
}

func newOpenVikingFakeClock() *openVikingFakeClock {
	return &openVikingFakeClock{t: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}
}

func (c *openVikingFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *openVikingFakeClock) newTimer(d time.Duration) openVikingHealTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &openVikingFakeTimer{clock: c, at: c.t.Add(d), ch: make(chan time.Time, 1)}
	c.timers = append(c.timers, tm)
	return tm
}

func (tm *openVikingFakeTimer) C() <-chan time.Time { return tm.ch }

// Stop 从假时钟摘除:被循环丢弃的定时器不再出现在 pending() 里。
func (tm *openVikingFakeTimer) Stop() bool {
	c := tm.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.timers[:0]
	for _, x := range c.timers {
		if x != tm {
			kept = append(kept, x)
		}
	}
	c.timers = kept
	return true
}

// advance 推进时钟,触发所有到点的定时器,返回触发数。
func (c *openVikingFakeClock) advance(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
	fired := 0
	var keep []*openVikingFakeTimer
	for _, tm := range c.timers {
		if !tm.at.After(c.t) {
			tm.ch <- tm.at
			fired++
		} else {
			keep = append(keep, tm)
		}
	}
	c.timers = keep
	return fired
}

// pending 未触发定时器的触发时刻(升序)。
func (c *openVikingFakeClock) pending() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Time, 0, len(c.timers))
	for _, tm := range c.timers {
		out = append(out, tm.at)
	}
	sortTimes(out)
	return out
}

func sortTimes(ts []time.Time) {
	for i := 1; i < len(ts); i++ {
		for j := i; j > 0 && ts[j].Before(ts[j-1]); j-- {
			ts[j], ts[j-1] = ts[j-1], ts[j]
		}
	}
}

// openVikingHealStep 脚本的一步:本次尝试的结论 + 尝试后接线状态(日志判定用)。
type openVikingHealStep struct {
	attempt    openVikingHealAttempt
	stateAfter string
	panicIt    bool
}

// openVikingHealHarness 循环测试夹具:脚本化的尝试函数、假时钟、自建唤醒槽、
// 每轮同步点、日志捕获。
type openVikingHealHarness struct {
	deps   openVikingHealDeps
	clock  *openVikingFakeClock
	slot   *openVikingWakeSlot
	rounds chan struct{}
	mu     sync.Mutex
	calls  int
	times  []time.Time
	script []openVikingHealStep
	rec    openVikingHealAttempt
	state  string
	infos  []string
	warns  []string
	errs   []string
}

func newOpenVikingHealHarness(steps ...openVikingHealStep) *openVikingHealHarness {
	h := &openVikingHealHarness{
		clock:  newOpenVikingFakeClock(),
		slot:   newOpenVikingWakeSlot(),
		rounds: make(chan struct{}, 64),
		script: steps,
		state:  "idle",
	}
	h.deps = openVikingHealDeps{
		attempt: func() openVikingHealAttempt {
			h.mu.Lock()
			h.calls++
			n := h.calls
			h.times = append(h.times, h.clock.now())
			step := openVikingHealStep{}
			if len(h.script) > 0 {
				if n-1 >= len(h.script) {
					n = len(h.script) // 脚本耗尽后重复最后一步
				}
				step = h.script[n-1]
			}
			h.rec = step.attempt
			if step.stateAfter != "" {
				h.state = step.stateAfter
			}
			h.mu.Unlock()
			if step.panicIt {
				panic("attempt exploded")
			}
			return step.attempt
		},
		probe:    func() {},
		stateFn:  func() string { h.mu.Lock(); defer h.mu.Unlock(); return h.state },
		recFn:    func() openVikingHealAttempt { h.mu.Lock(); defer h.mu.Unlock(); return h.rec },
		slot:     h.slot,
		backoffs: openVikingHealBackoffs,
		minGap:   openVikingHealMinGap,
		newTimer: h.clock.newTimer,
		now:      h.clock.now,
		onRound: func() {
			select {
			case h.rounds <- struct{}{}:
			default:
			}
		},
		info:     func(msg string) { h.mu.Lock(); h.infos = append(h.infos, msg); h.mu.Unlock() },
		warn:     func(msg string) { h.mu.Lock(); h.warns = append(h.warns, msg); h.mu.Unlock() },
		errorLog: func(msg string) { h.mu.Lock(); h.errs = append(h.errs, msg); h.mu.Unlock() },
	}
	return h
}

func (h *openVikingHealHarness) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

// startOpenVikingHealLoop 起循环;测试结束取消 ctx 并等它退出。
func startOpenVikingHealLoop(t *testing.T, h *openVikingHealHarness) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		openVikingHealLoop(ctx, h.deps)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("自愈循环没有随 ctx 取消退出")
		}
	})
}

// waitRound 等循环处理完一轮(每轮末尾的同步点)。
func (h *openVikingHealHarness) waitRound(t *testing.T) {
	t.Helper()
	select {
	case <-h.rounds:
	case <-time.After(5 * time.Second):
		t.Fatal("循环没有处理事件(5s)")
	}
}

// wakeAndStep 放一个唤醒并等循环处理完。
func (h *openVikingHealHarness) wakeAndStep(t *testing.T, kind openVikingWakeKind) {
	t.Helper()
	h.slot.put(openVikingWake{kind: kind})
	h.waitRound(t)
}

// advanceAndStep 推进假时钟;有定时器到点就等循环处理完,返回到点数。
func (h *openVikingHealHarness) advanceAndStep(t *testing.T, d time.Duration) int {
	t.Helper()
	fired := h.clock.advance(d)
	for i := 0; i < fired; i++ {
		h.waitRound(t)
	}
	return fired
}

func failedStep(err string) openVikingHealStep {
	return openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultFailed, err: err}, stateAfter: openVikingWiringFailed}
}

// 首试即成不再重试:ok 之后没有定时器、不再尝试。
func TestOpenVikingHealLoopFirstSuccessWaits(t *testing.T) {
	h := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	if h.callCount() != 1 {
		t.Fatalf("首试应恰好一次: %d", h.callCount())
	}
	if len(h.clock.pending()) != 0 {
		t.Fatalf("ok 之后不得有退避定时器: %v", h.clock.pending())
	}
	if h.advanceAndStep(t, openVikingHealBackoffs[len(openVikingHealBackoffs)-1]) != 0 {
		t.Fatal("ok 之后不得再有轮次")
	}
	if h.callCount() != 1 {
		t.Fatalf("ok 之后不得重试: %d", h.callCount())
	}
	// 状态翻转一条 Info
	if len(h.infos) != 1 || !strings.Contains(h.infos[0], "接线状态 idle → ok") {
		t.Fatalf("状态翻转应打一条 Info: %v", h.infos)
	}
}

// failed 与 partial 逐档退避;到顶后恒为最后一档。
func TestOpenVikingHealLoopBackoffLadder(t *testing.T) {
	h := newOpenVikingHealHarness(
		failedStep("a"),
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultPartial, err: "a"}, stateAfter: openVikingWiringPartial},
		failedStep("a"),
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultPartial, err: "a"}, stateAfter: openVikingWiringPartial},
		failedStep("a"), failedStep("a"), failedStep("a"),
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	want := []time.Duration{30 * time.Second, 90 * time.Second, 210 * time.Second, 510 * time.Second, 1110 * time.Second, 1710 * time.Second}
	prev := time.Duration(0)
	for i, at := range want {
		if fired := h.advanceAndStep(t, at-prev-time.Second); fired != 0 {
			t.Fatalf("第 %d 档未到点不得触发: %d", i+1, fired)
		}
		if fired := h.advanceAndStep(t, time.Second); fired != 1 {
			t.Fatalf("第 %d 档到点应恰好触发一次: %d", i+1, fired)
		}
		prev = at
		if h.callCount() != i+2 {
			t.Fatalf("第 %d 次重试应已发生: calls=%d", i+1, h.callCount())
		}
		if !h.times[i+1].Equal(t0.Add(at)) {
			t.Fatalf("第 %d 次重试时刻不符: got %v want %v", i+1, h.times[i+1], t0.Add(at))
		}
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(1710*time.Second+10*time.Minute)) {
		t.Fatalf("到顶后应恒为 10 分钟档: %v", pend)
	}
}

// ok / byo / off 都进入等待(无退避定时器)。
func TestOpenVikingHealLoopWaitingStates(t *testing.T) {
	cases := map[string]openVikingHealStep{
		"ok":  {attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		"byo": {attempt: openVikingHealAttempt{result: openVikingResultBYO, byoSurface: openVikingBYORegistry}, stateAfter: openVikingWiringBYO},
		"off": {attempt: openVikingHealAttempt{result: openVikingResultOff}, stateAfter: openVikingWiringOff},
	}
	for name, step := range cases {
		t.Run(name, func(t *testing.T) {
			h := newOpenVikingHealHarness(step)
			startOpenVikingHealLoop(t, h)
			h.waitRound(t)
			if len(h.clock.pending()) != 0 {
				t.Fatalf("%s 应进入等待,不得有退避定时器: %v", name, h.clock.pending())
			}
			if h.advanceAndStep(t, time.Hour) != 0 {
				t.Fatalf("%s 之后不得再有轮次", name)
			}
		})
	}
}

// BYO 命中不算失败:无退避、无 Warn,一条说明哪一处的 Info;off 的日志是「已按
// 配置移除托管条目」。
func TestOpenVikingHealLoopBYOAndOffLogs(t *testing.T) {
	h := newOpenVikingHealHarness(openVikingHealStep{
		attempt: openVikingHealAttempt{result: openVikingResultBYO, byoSurface: openVikingBYOClaude}, stateAfter: openVikingWiringBYO,
	})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	if len(h.warns) != 0 || len(h.clock.pending()) != 0 {
		t.Fatalf("BYO 命中不算失败: warns=%v pending=%v", h.warns, h.clock.pending())
	}
	if len(h.infos) != 1 || !strings.Contains(h.infos[0], "→ byo(claude 条目为自带配置,平台未接管)") {
		t.Fatalf("进入 BYO 态应打一条说明是哪一处的 Info: %v", h.infos)
	}

	h2 := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOff}, stateAfter: openVikingWiringOff})
	startOpenVikingHealLoop(t, h2)
	h2.waitRound(t)
	if len(h2.infos) != 1 || !strings.Contains(h2.infos[0], "已按配置移除托管条目") {
		t.Fatalf("off 的日志应是「已按配置移除托管条目」: %v", h2.infos)
	}
}

// 等待中被唤醒立即尝试(距上一次尝试不足最短间隔则延后到满间隔执行,不丢弃)。
func TestOpenVikingHealLoopWakeWhileWaiting(t *testing.T) {
	h := newOpenVikingHealHarness(
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	// 刚尝试完就来唤醒:延后到满最短间隔
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 1 {
		t.Fatalf("最短间隔内的唤醒应延后,不得立即尝试: calls=%d", h.callCount())
	}
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap)) {
		t.Fatalf("延后执行的定时器应在满最短间隔时到点: %v", pend)
	}
	h.advanceAndStep(t, openVikingHealMinGap)
	if h.callCount() != 2 {
		t.Fatalf("延后的唤醒到点应执行: calls=%d", h.callCount())
	}
	// 已过最短间隔的唤醒:立即尝试
	h.advanceAndStep(t, openVikingHealMinGap)
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 3 {
		t.Fatalf("过了最短间隔的唤醒应立即尝试: calls=%d", h.callCount())
	}
}

// 外部唤醒归零退避:退避中被外部唤醒命中 → 立即重试,再失败后从第一档重新起算。
func TestOpenVikingHealLoopExternalWakeResetsBackoff(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"), failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap) // 过最短间隔(未到 30s 档)
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 2 || !h.times[1].Equal(t0.Add(openVikingHealMinGap)) {
		t.Fatalf("外部唤醒应立即重试: calls=%d times=%v", h.callCount(), h.times)
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("外部唤醒应把退避归零(回到第一档): %v", pend)
	}
}

// 外部唤醒后的那次尝试被取代(配置在准备与落盘之间变了):循环不得停在「非等待、
// 无退避」——那种状态下 ticker 唤醒全被丢弃,只能干等下一次外部唤醒。应按第一档
// 重新武装,由退避重试补回。
func TestOpenVikingHealLoopSupersededAfterExternalWakeRearms(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"), openVikingHealStep{attempt: openVikingHealAttempt{}}, failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap)
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 2 {
		t.Fatalf("外部唤醒应立即重试: calls=%d", h.callCount())
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("被取代后循环应自行进入第一档退避,不得停在非等待、无退避: %v", pend)
	}
	h.advanceAndStep(t, openVikingHealBackoffs[0])
	if h.callCount() != 3 {
		t.Fatalf("退避到点应照常重试: calls=%d", h.callCount())
	}
	// 再失败后升到第二档(重新起算后的正常推进)
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0]+openVikingHealBackoffs[1])) {
		t.Fatalf("被取代不改变档位起算,重试失败后应升到第二档: %v", pend)
	}
}

// 退避定时器到点触发的这次尝试被取代:原定时刻已过,必须按第一档从现在重新起算。
// 按过去时刻武装会在 1 毫秒后再触发,连续被取代时退化成毫秒级重试环。
func TestOpenVikingHealLoopSupersededAfterBackoffFiredRestartsLadder(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"), openVikingHealStep{attempt: openVikingHealAttempt{}}, failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealBackoffs[0]) // 第一档到点 → 这次尝试被取代
	if h.callCount() != 2 {
		t.Fatalf("退避到点应已重试一次: calls=%d", h.callCount())
	}
	now := t0.Add(openVikingHealBackoffs[0])
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(now.Add(openVikingHealBackoffs[0])) {
		t.Fatalf("被取代后应按第一档从现在重新起算(不得按已过去的原定时刻武装): %v", pend)
	}
	h.advanceAndStep(t, openVikingHealBackoffs[0])
	if h.callCount() != 3 {
		t.Fatalf("重新起算的退避到点应照常重试: calls=%d", h.callCount())
	}
}

// 退避中收到周期 ticker 的唤醒:不重试,档位与下次尝试时刻不变。
func TestOpenVikingHealLoopTickerWakeIgnoredInBackoff(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"), failedStep("a"), failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap)
	for i := 0; i < 3; i++ {
		h.wakeAndStep(t, openVikingWakeTicker)
	}
	if h.callCount() != 1 {
		t.Fatalf("退避中的 ticker 唤醒不得触发尝试: calls=%d", h.callCount())
	}
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0])) {
		t.Fatalf("ticker 唤醒不得改变下次尝试时刻: %v", pend)
	}
	h.advanceAndStep(t, openVikingHealBackoffs[0]-openVikingHealMinGap)
	if h.callCount() != 2 {
		t.Fatalf("退避到点应照常重试: calls=%d", h.callCount())
	}
	// 再失败后升到第二档(没有被归零)
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0]+openVikingHealBackoffs[1])) {
		t.Fatalf("档位应照常推进: %v", pend)
	}
	h.wakeAndStep(t, openVikingWakeTicker)
	if h.callCount() != 2 {
		t.Fatalf("仍在退避中,ticker 唤醒继续忽略: calls=%d", h.callCount())
	}
}

// 持续失败 30 分钟内的尝试次数不超过纯退避阶梯的次数(防 ticker 归零回归):
// 每分钟来一次 ticker 唤醒,次数必须与没有唤醒时完全相同。
func TestOpenVikingHealLoopTickerDoesNotResetBackoffOver30Min(t *testing.T) {
	h := newOpenVikingHealHarness(failedStep("a"))
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	// 先过最短间隔,之后的 ticker 唤醒都走「立即判定」路径
	h.advanceAndStep(t, openVikingHealMinGap)
	for min := 1; min <= 30; min++ {
		h.wakeAndStep(t, openVikingWakeTicker)
		h.advanceAndStep(t, time.Minute)
	}
	// 纯阶梯(首试在 0):30s、1m30s、3m30s、8m30s、18m30s、28m30s → 共 7 次
	if h.callCount() != 7 {
		t.Fatalf("30 分钟内尝试次数应为纯退避阶梯的 7 次, got %d(times=%v)", h.callCount(), h.times)
	}
}

// 去重:apply 的唤醒被消费后(只归零退避),其后一次 capture 401 的唤醒仍触发尝试。
func TestOpenVikingHealLoopDedupeConsumesOnce(t *testing.T) {
	openVikingIsolated(t)
	h := newOpenVikingHealHarness(
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	h.advanceAndStep(t, openVikingHealMinGap)
	// 模拟 apply:它自己做过一次尝试并记录(全局序号前进),然后发出唤醒
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 1 {
		t.Fatalf("apply 的唤醒应只归零退避,不重复尝试: calls=%d", h.callCount())
	}
	// capture 401 的唤醒:照常触发尝试
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 2 {
		t.Fatalf("其后的唤醒仍应触发尝试: calls=%d", h.callCount())
	}
}

// 去重后重新读状态决定等待还是继续退避:apply 的尝试失败 → 循环按记录转入退避
// (第一档),不重复尝试。
func TestOpenVikingHealLoopDedupeRereadsState(t *testing.T) {
	openVikingIsolated(t)
	h := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.advanceAndStep(t, openVikingHealMinGap)
	openVikingRecordAttempt(openVikingResultFailed, "", "apply failed", time.Now())
	h.mu.Lock()
	h.rec = openVikingHealAttempt{result: openVikingResultFailed, err: "apply failed"}
	h.mu.Unlock()
	h.wakeAndStep(t, openVikingWakeExternal)
	if h.callCount() != 1 {
		t.Fatalf("去重跳过不得重复尝试: calls=%d", h.callCount())
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("读到失败结果后应进入退避(第一档): %v", pend)
	}
}

// 最短间隔内的唤醒延后执行;执行前再做一次去重与类别判断:延后期间别的尝试已
// 失败(进入退避态)的 ticker 唤醒被丢弃,不执行。
func TestOpenVikingHealLoopDelayedTickerRejudged(t *testing.T) {
	openVikingIsolated(t)
	h := newOpenVikingHealHarness(openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK})
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	t0 := h.clock.now()
	h.wakeAndStep(t, openVikingWakeTicker) // 最短间隔内 → 延后
	if h.callCount() != 1 {
		t.Fatalf("延后的唤醒不得立即执行: calls=%d", h.callCount())
	}
	// 延后期间:别的尝试失败并记录(全局序号前进)
	openVikingRecordAttempt(openVikingResultFailed, "", "apply failed", time.Now())
	h.mu.Lock()
	h.rec = openVikingHealAttempt{result: openVikingResultFailed, err: "apply failed"}
	h.mu.Unlock()
	h.advanceAndStep(t, openVikingHealMinGap)
	if h.callCount() != 1 {
		t.Fatalf("延后期间已进入退避态的 ticker 唤醒应被丢弃: calls=%d", h.callCount())
	}
	pend := h.clock.pending()
	if len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealMinGap+openVikingHealBackoffs[0])) {
		t.Fatalf("丢弃后循环应处于退避(第一档): %v", pend)
	}
}

// 唤醒槽的合并:外部唤醒顶替已排队的 ticker 唤醒;ticker 唤醒不顶替外部唤醒(丢弃)。
func TestOpenVikingWakeSlotMerge(t *testing.T) {
	s := newOpenVikingWakeSlot()
	s.put(openVikingWake{kind: openVikingWakeTicker})
	s.put(openVikingWake{kind: openVikingWakeExternal})
	if w, ok := s.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatalf("外部唤醒应顶替已排队的 ticker 唤醒: ok=%v kind=%v", ok, w.kind)
	}
	if _, ok := s.take(); ok {
		t.Fatal("槽取空后不得再有唤醒")
	}
	s.put(openVikingWake{kind: openVikingWakeExternal})
	s.put(openVikingWake{kind: openVikingWakeTicker})
	if w, ok := s.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatalf("ticker 唤醒不得顶替外部唤醒: ok=%v kind=%v", ok, w.kind)
	}
	if _, ok := s.take(); ok {
		t.Fatal("被丢弃的 ticker 唤醒不得残留")
	}
	s.put(openVikingWake{kind: openVikingWakeExternal})
	s.put(openVikingWake{kind: openVikingWakeExternal}) // 非阻塞:连放两次不卡
	if w, ok := s.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatalf("连放两次外部唤醒应合并为一个: ok=%v kind=%v", ok, w.kind)
	}
	if _, ok := s.take(); ok {
		t.Fatal("合并后只剩一个")
	}
}

// 低频凭据复核(等待态):距 last_ok_at 超过 24 小时的 ticker 唤醒触发一次尝试;
// 判定纯函数:last_ok_at 为空不触发。
func TestOpenVikingHealLoopLowFrequencyRecheck(t *testing.T) {
	h := newOpenVikingHealHarness(
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
	)
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	h.advanceAndStep(t, openVikingHealMinGap)
	h.wakeAndStep(t, openVikingWakeTicker) // 等待态:ticker 唤醒触发尝试
	if h.callCount() != 2 {
		t.Fatalf("等待态下 ticker 唤醒应触发尝试: calls=%d", h.callCount())
	}

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	aligned := openVikingWiringSnapshot{enabled: true, regAligned: true, lastOKAt: now.Add(-25 * time.Hour).Format(time.RFC3339)}
	if !openVikingTickerWakeDue(aligned, now) {
		t.Fatal("距 last_ok_at 超过 24 小时应触发复核")
	}
	aligned.lastOKAt = now.Add(-23 * time.Hour).Format(time.RFC3339)
	if openVikingTickerWakeDue(aligned, now) {
		t.Fatal("未到 24 小时不得触发复核")
	}
	aligned.lastOKAt = ""
	if openVikingTickerWakeDue(aligned, now) {
		t.Fatal("last_ok_at 为空不得触发复核")
	}
	if openVikingTickerWakeDue(openVikingWiringSnapshot{enabled: true, regAligned: false}, now) != true {
		t.Fatal("已启用但未对齐应触发")
	}
	if openVikingTickerWakeDue(openVikingWiringSnapshot{enabled: false, regAligned: false}, now) {
		t.Fatal("未启用不得触发")
	}
}

// 用真实拨测函数跑一轮「尝试失败 → 尝试后拨测」:不产生唤醒,退避照常推进
// (防自激回归);对照组:周期 ticker 在同一状态下会发出未对齐唤醒。
func TestOpenVikingHealLoopRealProbeDoesNotWake(t *testing.T) {
	openVikingIsolated(t)
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })
	home := t.TempDir()
	useOpenVikingHome(t, home)
	setOpenVikingManaged(t) // 已启用、注册表无条目 = 未对齐

	h := newOpenVikingHealHarness(failedStep("managed 铸 key 未就绪:boom"))
	h.deps.probe = openvikingProbeTick // 真实拨测函数
	startOpenVikingHealLoop(t, h)
	h.waitRound(t)
	if h.callCount() != 1 {
		t.Fatalf("首试应恰好一次: %d", h.callCount())
	}
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("尝试后的真实拨测不得发任何唤醒(会与重试成环)")
	}
	t0 := h.clock.now()
	if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0])) {
		t.Fatalf("退避应照常推进(第一档): %v", pend)
	}
	// 对照:周期 ticker 在同一状态下发未对齐唤醒——证明探测本身能发现唤醒
	openvikingPeriodicTick()
	if w, ok := openVikingHealWakeSink.take(); !ok || w.kind != openVikingWakeTicker {
		t.Fatal("周期 ticker 在未对齐时应发出 ticker 唤醒(对照组)")
	}
}

// 周期 ticker 的低频凭据复核:已对齐且 last_ok_at 超过 24 小时 → 唤醒;未超或
// last_ok_at 为空 → 不发。
func TestOpenVikingPeriodicTickRecheck(t *testing.T) {
	openVikingIsolated(t)
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer healthy.Close()
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })
	home := t.TempDir()
	useOpenVikingHome(t, home)
	setOpenVikingCard(t, healthy.URL, "k") // 卡片端点=健康端点 → 条目对齐
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: healthy.URL, ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}

	// last_ok_at 为空:不发
	openvikingPeriodicTick()
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("last_ok_at 为空不得发复核唤醒")
	}
	// 刚成功过:不发
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	openvikingPeriodicTick()
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("刚成功过不得发复核唤醒")
	}
	// 超过 24 小时:发 ticker 唤醒
	openVikingResetWiringStateForTest()
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now().Add(-25*time.Hour))
	openVikingRecordEndpoint(healthy.URL)
	openvikingPeriodicTick()
	w, ok := openVikingHealWakeSink.take()
	if !ok || w.kind != openVikingWakeTicker {
		t.Fatal("距 last_ok_at 超过 24 小时应发 ticker 唤醒")
	}
}

// 日志判定纯函数:状态翻转才打、原因变化才打、到顶打一次。
func TestDecideOpenVikingHealLogs(t *testing.T) {
	cases := []struct {
		name       string
		prev, new  openVikingAttemptResult
		prevState  string
		newState   string
		prevErr    string
		newErr     string
		justCapped bool
		wantState  bool
		wantWarn   bool
		wantCap    bool
	}{
		{"首次失败", "", openVikingResultFailed, "idle", "failed", "", "a", false, true, true, false},
		{"同原因重试静默", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "a", false, false, false, false},
		{"原因变化", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "b", false, false, true, false},
		{"退避首次到顶", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "a", true, false, true, true},
		{"已到顶后同原因静默", openVikingResultFailed, openVikingResultFailed, "failed", "failed", "a", "a", false, false, false, false},
		{"partial 也算失败", openVikingResultOK, openVikingResultPartial, "ok", "partial", "", "p", false, true, true, false},
		{"已对齐×最近失败:状态不变但首次失败要打", openVikingResultOK, openVikingResultFailed, "ok", "ok", "", "x", false, false, true, false},
		{"成功只打状态翻转", openVikingResultFailed, openVikingResultOK, "failed", "ok", "a", "", false, true, false, false},
		{"成功且状态不变:全静默", openVikingResultOK, openVikingResultOK, "ok", "ok", "", "", false, false, false, false},
		{"off 打状态翻转", openVikingResultFailed, openVikingResultOff, "failed", "off", "a", "", false, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := decideOpenVikingHealLogs(tc.prev, tc.new, tc.prevState, tc.newState, tc.prevErr, tc.newErr, tc.justCapped)
			if got.stateChanged != tc.wantState || got.warnFailure != tc.wantWarn || got.capReached != tc.wantCap {
				t.Fatalf("判定不符: got %+v want state=%v warn=%v cap=%v", got, tc.wantState, tc.wantWarn, tc.wantCap)
			}
		})
	}
}

// 循环日志:首次失败 Warn、同原因静默、到顶 Warn 一次、原因变化 Warn;状态翻转 Info。
func TestOpenVikingHealLoopLogCadence(t *testing.T) {
	h := newOpenVikingHealHarness(
		failedStep("a"), failedStep("a"), failedStep("a"), failedStep("a"),
		failedStep("b"), failedStep("b"),
	)
	h.deps.backoffs = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}
	startOpenVikingHealLoop(t, h)
	h.waitRound(t) // ① 首次失败:Warn + Info(idle → failed)
	if len(h.warns) != 1 || !strings.Contains(h.warns[0], "将在 30s 后重试") {
		t.Fatalf("首次失败应 Warn 并带重试间隔: %v", h.warns)
	}
	if len(h.infos) != 1 || !strings.Contains(h.infos[0], "接线状态 idle → failed") {
		t.Fatalf("状态翻转应 Info: %v", h.infos)
	}
	h.advanceAndStep(t, 30*time.Second) // ② 同原因:静默
	if len(h.warns) != 1 {
		t.Fatalf("同原因重试应静默: %v", h.warns)
	}
	h.advanceAndStep(t, time.Minute) // ③ 到顶:Warn 一次
	if len(h.warns) != 2 || !strings.Contains(h.warns[1], "退避已到顶") {
		t.Fatalf("退避首次到顶应 Warn 一次: %v", h.warns)
	}
	h.advanceAndStep(t, 2*time.Minute) // ④ 到顶后同原因:静默
	if len(h.warns) != 2 {
		t.Fatalf("到顶后同原因重试应静默: %v", h.warns)
	}
	h.advanceAndStep(t, 2*time.Minute) // ⑤ 原因变化:Warn
	if len(h.warns) != 3 || !strings.Contains(h.warns[2], "b") {
		t.Fatalf("原因变化应 Warn: %v", h.warns)
	}
	if len(h.infos) != 1 {
		t.Fatalf("状态未翻转不得再打 Info: %v", h.infos)
	}
}

// 循环体 panic 被兜住并继续下一轮,不让进程崩溃:尝试函数 panic 按失败处理(记
// Error、走退避);尝试之外的 panic(如拨测)由整轮的 recover 兜住,按最长档退避
// (防热循环),之后照常。
func TestOpenVikingHealLoopRecoversPanic(t *testing.T) {
	t.Run("尝试函数 panic", func(t *testing.T) {
		h := newOpenVikingHealHarness(
			openVikingHealStep{panicIt: true},
			openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		)
		startOpenVikingHealLoop(t, h)
		h.waitRound(t)
		if len(h.errs) == 0 || !strings.Contains(h.errs[0], "panic recovered") {
			t.Fatalf("panic 应记 Error: %v", h.errs)
		}
		if len(h.warns) != 1 || !strings.Contains(h.warns[0], "attempt exploded") {
			t.Fatalf("尝试 panic 应按失败记一次 Warn: %v", h.warns)
		}
		t0 := h.clock.now()
		if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[0])) {
			t.Fatalf("尝试 panic 后应按失败走第一档退避: %v", pend)
		}
		h.advanceAndStep(t, openVikingHealBackoffs[0])
		if h.callCount() != 2 {
			t.Fatalf("panic 后应继续下一轮: calls=%d", h.callCount())
		}
		if len(h.clock.pending()) != 0 {
			t.Fatalf("恢复 ok 后应进入等待: %v", h.clock.pending())
		}
	})
	t.Run("尝试之外的 panic", func(t *testing.T) {
		h := newOpenVikingHealHarness(
			openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
			openVikingHealStep{attempt: openVikingHealAttempt{result: openVikingResultOK}, stateAfter: openVikingWiringOK},
		)
		probes := 0
		h.deps.probe = func() {
			probes++
			if probes == 1 {
				panic("probe exploded")
			}
		}
		startOpenVikingHealLoop(t, h)
		h.waitRound(t)
		if len(h.errs) == 0 || !strings.Contains(h.errs[len(h.errs)-1], "heal loop panic recovered") {
			t.Fatalf("整轮 recover 应记 Error: %v", h.errs)
		}
		t0 := h.clock.now()
		if pend := h.clock.pending(); len(pend) != 1 || !pend[0].Equal(t0.Add(openVikingHealBackoffs[len(openVikingHealBackoffs)-1])) {
			t.Fatalf("整轮 panic 后应按最长档退避(防热循环): %v", pend)
		}
		h.advanceAndStep(t, openVikingHealBackoffs[len(openVikingHealBackoffs)-1])
		if h.callCount() != 2 {
			t.Fatalf("整轮 panic 后应继续下一轮: calls=%d", h.callCount())
		}
	})
}

// purge 成功后唤醒自愈循环;失败不唤醒。
func TestOpenVikingPurgeSuccessWakesHeal(t *testing.T) {
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = newOpenVikingWakeSlot()
	t.Cleanup(func() { openVikingHealWakeSink = oldSink })
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "managed"})
	old := openvikingPurgeRemoteImpl
	t.Cleanup(func() { openvikingPurgeRemoteImpl = old })

	openvikingPurgeRemoteImpl = func() error { return nil }
	if err := GetSharedAgentService().OpenVikingPurge(); err != nil {
		t.Fatal(err)
	}
	if w, ok := openVikingHealWakeSink.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatal("purge 成功后应发外部唤醒")
	}

	openvikingPurgeRemoteImpl = func() error { return errors.New("cloud down") }
	if err := GetSharedAgentService().OpenVikingPurge(); err == nil {
		t.Fatal("前置:purge 失败应返回错误")
	}
	if _, ok := openVikingHealWakeSink.take(); ok {
		t.Fatal("purge 失败不得唤醒")
	}
}
