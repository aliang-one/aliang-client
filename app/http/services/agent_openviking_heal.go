package services

// OpenViking 自愈循环与唤醒(批次 1 spec §5.1)。
//
// 为什么要有循环:此前 ensure 只在 boot、登录补跑、重存卡片三处触发,失败只 Warn、
// 成功零日志;长驻进程失败一次即长期空转(站长机 47 次 credential 404、0 次写入)。
//
// 循环规则(全部在 openVikingHealLoop 内,可注入依赖、ctx 驱动、测试只跑循环本体):
//   - 立即尝试一次;之后每次尝试结束拨测一次(只更新状态,不发唤醒);
//   - 结果 ok / byo / off → 等待唤醒;failed / partial → 按阶梯退避重试;
//   - 外部唤醒(boot/登录/apply/purge/capture 401·403)归零退避、立即重试;周期
//     ticker 的唤醒只在等待态触发尝试,退避中忽略——否则持续失败的设备每个周期都
//     被归零,阶梯永远走不到 10 分钟档;
//   - 尝试后的拨测与 apply 后的异步拨测不发任何唤醒——否则「失败 → 拨测发现未
//     对齐 → 唤醒 → 重试」成环;
//   - 唤醒非阻塞,待处理槽容量 1 且带类别;距上一次尝试不足最短间隔的唤醒延后
//     执行,执行前再按类别与循环状态重判;
//   - 去重:被唤醒时若期间有别的尝试完成过(apply 自己刚做过),只归零退避,不重复
//     尝试;
//   - 日志只在状态翻转 / 首次失败 / 原因变化 / 退避首次到顶时产生(纯函数判定);
//   - 循环体每一轮整体包 recover:panic 记 Error 后继续下一轮,不让 runtime 崩溃。

import (
	"context"
	"fmt"
	"sync"
	"time"

	"aliang.one/nursorgate/common/logger"
)

// 退避阶梯(之后恒为最后一档)与两次尝试之间的最短间隔、低频凭据复核周期。
var (
	openVikingHealBackoffs = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
	openVikingHealMinGap   = 5 * time.Second
	openVikingHealRecheck  = 24 * time.Hour
)

// openVikingWakeKind 唤醒类别:外部唤醒归零退避;周期 ticker 的唤醒只在等待态生效。
type openVikingWakeKind int

const (
	openVikingWakeExternal openVikingWakeKind = iota + 1
	openVikingWakeTicker
)

type openVikingWake struct {
	kind openVikingWakeKind
}

// openVikingHealTimer 循环用的定时器抽象:生产=time.Timer,测试=假时钟定时器。
// 需要可 Stop:丢弃一个不再需要的定时器时真停掉,而不是让它到点后落进没人听的
// 通道(测试要据此断言「下次尝试时刻不变」)。
type openVikingHealTimer interface {
	C() <-chan time.Time
	Stop() bool
}

// openVikingRealTimer time.Timer 的接口包装。
type openVikingRealTimer struct{ t *time.Timer }

func (r openVikingRealTimer) C() <-chan time.Time { return r.t.C }
func (r openVikingRealTimer) Stop() bool          { return r.t.Stop() }

// openVikingWakeSlot 待处理唤醒槽:非阻塞,容量 1。合并规则——外部唤醒可以顶替
// 槽里已排队的 ticker 唤醒;ticker 唤醒不顶替外部唤醒(丢弃)。
type openVikingWakeSlot struct {
	mu      sync.Mutex
	pending *openVikingWake
	notify  chan struct{}
}

func newOpenVikingWakeSlot() *openVikingWakeSlot {
	return &openVikingWakeSlot{notify: make(chan struct{}, 1)}
}

func (s *openVikingWakeSlot) put(w openVikingWake) {
	s.mu.Lock()
	if s.pending != nil && s.pending.kind == openVikingWakeExternal && w.kind == openVikingWakeTicker {
		s.mu.Unlock()
		return
	}
	s.pending = &w
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// take 取空槽(循环被唤醒时先取空,再判类别与循环状态)。
func (s *openVikingWakeSlot) take() (openVikingWake, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return openVikingWake{}, false
	}
	w := *s.pending
	s.pending = nil
	return w, true
}

func (s *openVikingWakeSlot) notifyCh() <-chan struct{} { return s.notify }

// openVikingHealWakeSink 唤醒落点:生产=进程级槽;测试换成自建槽(「用真实拨测
// 函数跑一轮」的用例要能断言真实拨测不产生唤醒)。
var openVikingHealWakeSink = newOpenVikingWakeSlot()

// wakeOpenVikingHeal 唤醒自愈循环(非阻塞)。外部唤醒五处:boot、登录、apply、
// purge 成功、capture 收到 401 或 403;周期 ticker 用 openVikingWakeTicker。
func wakeOpenVikingHeal(kind openVikingWakeKind) {
	openVikingHealWakeSink.put(openVikingWake{kind: kind})
}

// openVikingHealAttempt 循环眼里的一次尝试结论。result 为空 = 未产生结果(被
// 取代),循环状态保持不变。
type openVikingHealAttempt struct {
	result     openVikingAttemptResult
	byoSurface string
	err        string
}

func (a openVikingHealAttempt) waiting() bool {
	return a.result == openVikingResultOK || a.result == openVikingResultBYO || a.result == openVikingResultOff
}

// openVikingHealDeps 循环的可注入依赖(spec §5.1 第 9 条)。
type openVikingHealDeps struct {
	// attempt 执行一次接线尝试并返回其结论。
	attempt func() openVikingHealAttempt
	// probe 尝试后的拨测(只更新状态;生产=openvikingProbeTick,不含唤醒)。
	probe func()
	// stateFn 当前 wiring_state(日志判定「状态翻转」用)。
	stateFn func() string
	// recFn 重读共享记录(去重跳过后据此决定等待还是继续退避)。
	recFn func() openVikingHealAttempt
	// slot 唤醒槽。
	slot *openVikingWakeSlot
	// backoffs 退避阶梯;minGap 两次尝试之间的最短间隔。
	backoffs []time.Duration
	minGap   time.Duration
	// newTimer 定时器(生产=time.NewTimer);now 时钟。
	newTimer func(d time.Duration) openVikingHealTimer
	now      func() time.Time
	// onRound 每轮处理完毕的回调(测试同步点;生产为 nil)。
	onRound  func()
	info     func(msg string)
	warn     func(msg string)
	errorLog func(msg string)
}

// openVikingHealDepsForProduction 生产依赖。
func openVikingHealDepsForProduction() openVikingHealDeps {
	rec := func() openVikingHealAttempt {
		r := openVikingRecordLoad()
		return openVikingHealAttempt{result: r.result, byoSurface: r.byoSurface, err: r.lastError}
	}
	return openVikingHealDeps{
		attempt: func() openVikingHealAttempt {
			if out := openVikingAttemptOnce(false); out.Superseded {
				return openVikingHealAttempt{} // 被取代:未产生结果
			}
			return rec()
		},
		probe:    openvikingProbeTick,
		stateFn:  func() string { return deriveOpenVikingWiringState(openVikingLoadWiringSnapshot(mcpRegistryHome())) },
		recFn:    rec,
		slot:     openVikingHealWakeSink,
		backoffs: openVikingHealBackoffs,
		minGap:   openVikingHealMinGap,
		newTimer: func(d time.Duration) openVikingHealTimer { return openVikingRealTimer{t: time.NewTimer(d)} },
		now:      time.Now,
		info:     func(msg string) { logger.Info(msg) },
		warn:     func(msg string) { logger.Warn(msg) },
		errorLog: func(msg string) { logger.Error(msg) },
	}
}

var openVikingHealStart sync.Once

// StartOpenVikingHeal 启动自愈循环(进程级一次;boot 挂点 agentruntime/server.go,
// 替换此前对单次接线的直接调用)。Start* 只负责拉起,循环本体是 ctx 驱动的
// openVikingHealLoop——测试只跑循环本体并用 ctx 取消结束,不调用本函数(后台
// 循环不得与测试里的家目录替换并发)。
func StartOpenVikingHeal() {
	openVikingHealStart.Do(func() {
		go openVikingHealLoop(context.Background(), openVikingHealDepsForProduction())
	})
}

// openVikingHealRun 循环的可变状态。
type openVikingHealRun struct {
	d openVikingHealDeps
	// started:首试是否已做(首试不等唤醒)。
	started bool
	// waiting:最近结果为 ok / byo / off,处于等待态。
	waiting bool
	// backoffIdx 当前退避档(-1 = 未在退避中);backoffTimer/backoffAt 退避定时器
	// 与应触发时刻。
	backoffIdx   int
	backoffTimer openVikingHealTimer
	backoffAt    time.Time
	// delayed/delayTimer:距上一次尝试不足最短间隔而延后执行的唤醒。
	delayed       *openVikingWake
	delayTimer    openVikingHealTimer
	lastAttemptAt time.Time
	// processed 已处理到的尝试序号 P(去重参照)。
	processed uint64
	// 日志记忆:上一轮的结果 / 原因 / 接线状态,以及本退避周期是否已打到顶日志。
	prevResult openVikingAttemptResult
	prevErr    string
	prevState  string
	capLogged  bool
}

// openVikingHealLoop 循环本体。ctx 取消即退出。
func openVikingHealLoop(ctx context.Context, d openVikingHealDeps) {
	r := &openVikingHealRun{d: d, backoffIdx: -1, processed: openVikingAttemptSeq.Load()}
	r.prevState = r.safeState()
	for {
		keepGoing := true
		func() {
			// 整轮包 recover:panic 记 Error 后继续下一轮,不能让 runtime 进程崩溃。
			defer func() {
				if rec := recover(); rec != nil {
					d.errorLog(fmt.Sprintf("openviking: heal loop panic recovered(继续下一轮): %v", rec))
					r.panicBackoff()
				}
				r.settled() // 每轮结束的同步点(panic 轮也算一轮)
			}()
			keepGoing = r.round(ctx)
		}()
		if !keepGoing {
			return
		}
	}
}

// safeState 读接线状态。循环初始化在 round 之外、没有整轮 recover 兜底,判定用
// 的辅助读点自己兜一层,不容许 panic 拖垮 goroutine。
func (r *openVikingHealRun) safeState() (s string) {
	defer func() {
		if rec := recover(); rec != nil {
			r.d.errorLog(fmt.Sprintf("openviking: heal state read panic recovered: %v", rec))
			s = ""
		}
	}()
	return r.d.stateFn()
}

// round 一轮:首试 / 处理一次唤醒或定时器。返回 false = ctx 已取消。
func (r *openVikingHealRun) round(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if !r.started {
		r.started = true
		r.doAttempt()
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-r.d.slot.notifyCh():
		if w, ok := r.d.slot.take(); ok {
			r.onWake(w)
		}
	case <-chOf(r.backoffTimer):
		r.backoffTimer = nil
		r.doAttempt()
	case <-chOf(r.delayTimer):
		r.delayTimer = nil
		w := *r.delayed
		r.delayed = nil
		r.executeWake(w)
	}
	return true
}

// chOf 定时器通道(nil 安全:select 里 nil 通道永久阻塞,等于没有这个定时器)。
func chOf(t openVikingHealTimer) <-chan time.Time {
	if t == nil {
		return nil
	}
	return t.C()
}

// stopTimer 停掉并丢弃一个定时器。
func stopTimer(t openVikingHealTimer) {
	if t != nil {
		t.Stop()
	}
}

func (r *openVikingHealRun) settled() {
	if r.d.onRound != nil {
		r.d.onRound()
	}
}

// doAttempt 执行一次尝试:P 置为当前全局序号 S;尝试后的拨测只更新状态,不发
// 唤醒;再按结果决定等待还是退避。
func (r *openVikingHealRun) doAttempt() {
	// 开尝试前丢弃槽里排队的 ticker 唤醒:它们描述的是尝试前的注册表现状,
	// 本次尝试结束后周期 ticker 自然会再评估。外部唤醒不是过期信息,放回去。
	for {
		w, ok := r.d.slot.take()
		if !ok {
			break
		}
		if w.kind == openVikingWakeExternal {
			r.d.slot.put(w)
			break
		}
	}
	a := openVikingHealAttempt{}
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				r.d.errorLog(fmt.Sprintf("openviking: heal attempt panic recovered: %v", rec))
				a = openVikingHealAttempt{result: openVikingResultFailed, err: fmt.Sprintf("panic: %v", rec)}
			}
		}()
		a = r.d.attempt()
	}()
	r.processed = openVikingAttemptSeq.Load()
	r.lastAttemptAt = r.d.now()
	r.d.probe()
	r.applyResult(a)
}

// applyResult 按结果进入等待或退避,并产出日志。
func (r *openVikingHealRun) applyResult(a openVikingHealAttempt) {
	now := r.d.now()
	stopTimer(r.backoffTimer)
	r.backoffTimer = nil
	switch {
	case a.result == "":
		// 未产生结果(被取代):状态保持。退避定时器尚未到点的按原定时刻重新武装;
		// 定时器已触发过(原定时刻已过)或外部唤醒把退避归零后(无档位),按第一档
		// 从现在重新起算——按过去时刻武装会在 1 毫秒后再触发,连续被取代时退化成
		// 毫秒级重试环;不武装则循环停在「非等待、无退避」,此后 ticker 唤醒全被
		// 丢弃,只能干等下一次外部唤醒。
		if r.waiting {
			return
		}
		if r.backoffIdx >= 0 && r.backoffAt.After(r.d.now()) {
			r.armBackoffUntil(r.backoffAt)
		} else {
			r.scheduleFirstBackoff()
		}
		return
	case a.waiting():
		r.waiting = true
		r.backoffIdx = -1
		r.capLogged = false
	default:
		r.waiting = false
		if r.backoffIdx < len(r.d.backoffs)-1 {
			r.backoffIdx++
		}
		r.armBackoffUntil(now.Add(r.d.backoffs[r.backoffIdx]))
	}
	r.emitLogs(a)
	r.prevResult, r.prevErr = a.result, a.err
}

func (r *openVikingHealRun) armBackoffUntil(t time.Time) {
	stopTimer(r.backoffTimer)
	d := t.Sub(r.d.now())
	if d < time.Millisecond {
		d = time.Millisecond
	}
	r.backoffAt = t
	r.backoffTimer = r.d.newTimer(d)
}

// clearBackoff 退避归零(档位、定时器、到顶日志记忆)。之后若再失败,从第一档
// 重新起算——外部唤醒「归零退避、立即重试」靠它。
func (r *openVikingHealRun) clearBackoff() {
	stopTimer(r.backoffTimer)
	r.backoffTimer = nil
	r.capLogged = false
	r.backoffIdx = -1
}

// scheduleFirstBackoff 归零后仍处退避态(去重跳过、读到的是别人的失败结果):
// 从第一档起算,由退避重试补回。
func (r *openVikingHealRun) scheduleFirstBackoff() {
	r.backoffIdx = 0
	r.armBackoffUntil(r.d.now().Add(r.d.backoffs[0]))
}

// panicBackoff 兜底:一轮 panic 后按最长档退避,防 panic 成热循环。
func (r *openVikingHealRun) panicBackoff() {
	r.started = true
	if r.backoffTimer == nil {
		r.backoffTimer = r.d.newTimer(r.d.backoffs[len(r.d.backoffs)-1])
	}
}

// onWake 收到唤醒:距上一次尝试不足最短间隔则延后到满间隔执行(不丢弃,外部
// 唤醒不被 ticker 顶替);否则立即处理。
func (r *openVikingHealRun) onWake(w openVikingWake) {
	gap := r.lastAttemptAt.Add(r.d.minGap).Sub(r.d.now())
	if gap <= 0 {
		r.executeWake(w)
		return
	}
	if r.delayed != nil && r.delayed.kind == openVikingWakeExternal && w.kind == openVikingWakeTicker {
		return
	}
	stopTimer(r.delayTimer)
	r.delayed = &w
	r.delayTimer = r.d.newTimer(gap)
}

// executeWake 真正执行一次唤醒前后的判定。
func (r *openVikingHealRun) executeWake(w openVikingWake) {
	// 按类别与当时的循环状态重判:ticker 唤醒此刻仍处退避态则丢弃,档位与下次
	// 尝试时刻都不动。
	if w.kind == openVikingWakeTicker && !r.waiting {
		return
	}
	// 去重:期间有别的尝试完成过(例如 apply 自己刚做过)→ P 置为 S,只归零退避,
	// 不重复尝试——这次唤醒到此为止;按记录的最新结果重新读状态,决定等待还是
	// 继续退避。
	if s := openVikingAttemptSeq.Load(); s > r.processed {
		r.processed = s
		if a := r.d.recFn(); a.result != "" {
			r.waiting = a.waiting()
		}
		r.clearBackoff()
		if !r.waiting {
			r.scheduleFirstBackoff()
		}
		return
	}
	r.clearBackoff()
	r.doAttempt()
}

// openVikingHealLogDecision 一次尝试结束后该打哪些日志(纯函数判定)。
type openVikingHealLogDecision struct {
	// stateChanged 接线状态翻转 → 一条 Info。
	stateChanged bool
	// warnFailure 失败要打 Warn:首次失败 / 失败原因变化 / 退避首次到顶。
	warnFailure bool
	// capReached 本次把退避打到了顶档(且本周期还没为此打过日志)。
	capReached bool
}

// decideOpenVikingHealLogs 日志判定纯函数(spec §5.1 第 7 条):
//   - 接线状态变化 → Info;
//   - 失败(failed / partial)仅在首次失败、原因变化、退避首次到顶时 Warn,其余
//     重试静默、只更新时间。
//
// 「首次失败」看的是上一轮的尝试结果而不是接线状态:注册表已对齐时重刷 key
// 连续失败,接线状态一直是 ok,若按状态判就会每次都算「首次」。
func decideOpenVikingHealLogs(prevResult, newResult openVikingAttemptResult, prevState, newState, prevErr, newErr string, justCapped bool) openVikingHealLogDecision {
	d := openVikingHealLogDecision{stateChanged: prevState != newState}
	failing := newResult == openVikingResultFailed || newResult == openVikingResultPartial
	wasFailing := prevResult == openVikingResultFailed || prevResult == openVikingResultPartial
	d.capReached = failing && justCapped
	d.warnFailure = failing && (!wasFailing || prevErr != newErr || d.capReached)
	return d
}

// emitLogs 由纯函数判定后输出;off 的日志是「已按配置移除托管条目」,进入 BYO 态
// 说明是哪一处、为什么没动。
func (r *openVikingHealRun) emitLogs(a openVikingHealAttempt) {
	newState := r.safeState()
	justCapped := !a.waiting() && a.result != "" && r.backoffIdx == len(r.d.backoffs)-1 && !r.capLogged
	dec := decideOpenVikingHealLogs(r.prevResult, a.result, r.prevState, newState, r.prevErr, a.err, justCapped)
	if dec.capReached {
		r.capLogged = true
	}
	if dec.stateChanged {
		switch newState {
		case openVikingWiringOff:
			r.d.info(fmt.Sprintf("openviking: 接线状态 %s → off(已按配置移除托管条目)", r.prevState))
		case openVikingWiringBYO:
			r.d.info(fmt.Sprintf("openviking: 接线状态 %s → byo(%s 条目为自带配置,平台未接管)", r.prevState, a.byoSurface))
		default:
			r.d.info(fmt.Sprintf("openviking: 接线状态 %s → %s", r.prevState, newState))
		}
	}
	if dec.warnFailure {
		if dec.capReached {
			r.d.warn(fmt.Sprintf("openviking: 接线持续失败且退避已到顶,之后每 %s 重试一次: %s", r.d.backoffs[len(r.d.backoffs)-1], a.err))
		} else {
			r.d.warn(fmt.Sprintf("openviking: 接线未完成(%s): %s;将在 %s 后重试", a.result, a.err, r.d.backoffs[r.backoffIdx]))
		}
	}
	r.prevState = newState
}

// openVikingTickerWakeDue 周期 ticker 的两个唤醒条件(spec §5.1 第 4 条),纯函数:
//   - ① 已启用但注册表未对齐(条目被从 MCP 页删除、停用或改动);
//   - ② 已启用、注册表已对齐、last_ok_at 非空且已超过复核周期(低频凭据复核,
//     让被吊销的 key 在没有对话的设备上一天内自愈)。
func openVikingTickerWakeDue(snap openVikingWiringSnapshot, now time.Time) bool {
	if !snap.enabled {
		return false
	}
	if !snap.regAligned {
		return true
	}
	if snap.lastOKAt == "" {
		return false
	}
	lastOK, err := time.Parse(time.RFC3339, snap.lastOKAt)
	return err == nil && now.Sub(lastOK) > openVikingHealRecheck
}

// openvikingPeriodicTick 周期 ticker 的一轮(含 boot 首探):先拨测(只更新状态),
// 再按两个条件发 ticker 唤醒。「未对齐唤醒」只从这里发出——尝试后的拨测与
// apply 后的异步拨测走 openvikingProbeTick,不带唤醒,防自激。
func openvikingPeriodicTick() {
	openvikingProbeTick()
	if openVikingTickerWakeDue(openVikingLoadWiringSnapshot(mcpRegistryHome()), time.Now()) {
		wakeOpenVikingHeal(openVikingWakeTicker)
	}
}
