package services

import (
	"bytes"

	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/logger"
)

// agentTerminalSlowWriteLogThreshold gates the content-free slow-path logs
// (PTY input write, live output writeJSON wait): above it we log wait_ms and
// byte count only — never the data itself.
const agentTerminalSlowWriteLogThreshold = 20 * time.Millisecond

// agentTerminalInputWriteTimeout bounds the PTY stdin write: past it the child
// is assumed wedged (not consuming stdin) and the session is killed to unblock
// the remote-WS read loop (audit major #5: unbounded io.WriteString could pin
// the whole downlink frame processing indefinitely).
var agentTerminalInputWriteTimeout = 5 * time.Second

// errPTYUnsupported is returned by startAgentPTY when the current platform cannot
// allocate a real pseudo-terminal. The caller falls back to plain stdin/stdout
// pipes so terminals still work, albeit without PTY semantics (no TUI, no
// resize, no signal handling via the controlling terminal).
var errPTYUnsupported = errors.New("pty not supported on this platform; falling back to pipes")

type agentTerminalWriter func(interface{}) error

// agentTerminalHistoryCap bounds the tombstone history of exited sessions;
// beyond the cap the oldest tombstone (by exitedAt) is evicted on insert.
const agentTerminalHistoryCap = 8

// agentTerminalRingDefaultBytes is the scrollback capacity allocated per live
// terminal session (overridable via ALIANG_TERMINAL_RING_BYTES, floor 64KiB).
const agentTerminalRingDefaultBytes = 2 * 1024 * 1024

const (
	agentTerminalScrollbackDefaultBytes = 64 * 1024
	agentTerminalScrollbackMaxBytes     = 512 * 1024
)

// Terminal lifecycle knobs. Both durations resolve once at process start; an
// unset/blank/unparseable/non-positive env value falls back to the default
// (see resolveEnvDuration, which is unit-tested).
//
//	ALIANG_TERMINAL_DETACHED_IDLE  (time.ParseDuration form, e.g. "30m").
//	                               How long a DETACHED session (its client
//	                               disconnected, PTY deliberately kept alive)
//	                               may sit without ACTIVITY (neither input
//	                               nor output) before it is reaped. Output
//	                               keeps a detached session alive — a
//	                               transient agent↔server disconnect must
//	                               never murder a long build that is still
//	                               streaming (2026-10-22 incident: sessions
//	                               died ~30min after their last keystroke
//	                               because the old rule timed from the last
//	                               input alone). Default 30m.
//
//	ALIANG_TERMINAL_ATTACHED_IDLE  (time.ParseDuration form, e.g. "24h").
//	                               How long an ATTACHED session may sit
//	                               without any activity before it is
//	                               reaped. Default 24h — the phone closing
//	                               the terminal view never detaches the
//	                               session agent-side, so a short all-quiet
//	                               kill murders a shell the user may still
//	                               be looking at; 24h also aligns this
//	                               local bound with the server-side TTL
//	                               window (which kills the PTY itself on
//	                               expiry).
//
//	ALIANG_TERMINAL_HISTORY_TTL    (time.ParseDuration form, e.g. "24h").
//	                               How long an exited session's tombstone
//	                               (metadata + output ring, up to ~2 MiB per
//	                               ring) stays replayable before the sweeper
//	                               drops it. Default 24h.
var (
	agentTerminalDetachedIdle = newDurationAtom(resolveEnvDuration("ALIANG_TERMINAL_DETACHED_IDLE", 30*time.Minute))
	agentTerminalAttachedIdle = newDurationAtom(resolveEnvDuration("ALIANG_TERMINAL_ATTACHED_IDLE", 24*time.Hour))
	agentTerminalHistoryTTL   = resolveEnvDuration("ALIANG_TERMINAL_HISTORY_TTL", 24*time.Hour)

	// agentTerminalIdleWatchInterval is how often each session's idle watcher
	// re-evaluates the reap rules. Package var so tests can shrink it. Stored as
	// an atomicDuration: tests rewrite it while live watchers still read it.
	agentTerminalIdleWatchInterval = newDurationAtom(time.Minute)
)

// agentTerminalHistorySweepInterval is how often the manager-level sweeper
// drops tombstones past agentTerminalHistoryTTL.
const agentTerminalHistorySweepInterval = time.Minute

// agentTerminalHistory is a tombstone of an exited terminal session: enough
// metadata to describe the dead session and the output ring so a reconnecting
// client can still be served a final replay without spawning a new shell.
type agentTerminalHistory struct {
	shell     string
	cwd       string
	rows      int
	cols      int
	startedAt time.Time
	exitedAt  time.Time
	exitCode  int
	ring      *terminalRingBuffer
}

// agentTerminalProcessStarter starts the shell process for a terminal session
// and returns the session wiring plus its output readers. It is a manager field
// (defaulting to startAgentTerminalProcess) so tests can fake shell startup.
type agentTerminalProcessStarter func(sessionID string, shell string, cwd string, rows int, cols int) (*agentTerminalSession, []io.Reader, error)

type agentTerminalManager struct {
	mu       sync.Mutex
	sessions map[string]*agentTerminalSession
	history  map[string]*agentTerminalHistory

	// creating tracks in-flight terminal.create attempts so a terminal.input
	// that races a create waits instead of erroring: the phone registers a
	// placeholder and its keyboard is live BEFORE terminal.created comes back,
	// and once create left the read loop its completion no longer serializes
	// against the inline input handler. Keyed by session id; the channel closes
	// when the attempt finishes (see beginCreate / waitForCreate).
	creating map[string]chan struct{}

	// orphanTimers 跟踪网页腿的延迟孤儿回收定时器(sessionID→timer)。网页终端
	// 每窗一条 WS 且恢复壳(刷新后)=全新随机 session id,不会 attach 旧 ID——
	// 所以网页连接断开后,该连接创建的会话是纯孤儿:PTY 空闲时无输出、写失败
	// 探测永不触发,只剩 30m idle 回收一条路,期间持续占用
	// agentMaxTerminalSessions(全局 4 坑,手机共享)。2026-11-22 真机复盘:
	// 刷新恢复壳并发 create 与旧死 WS 会话撞坑→limit reached 静默失败→用户
	// 输入打死 ID→"terminal session not found" 风暴。手机腿不走此处——它的
	// 断线走 markAllDetached,掉线重连 attach 续屏是特性。
	orphanTimers map[string]*time.Timer

	// teardownGen 是 teardown 代际围栏(审计 T1:closeAll 与在途 create 竞态
	// ——create 在 teardown 之后照常注册进 m.sessions,PTY 逃逸收场占坑至
	// 24h)。closeAll 每次自增(m.mu 域);createWithSink 入口捕获、注册段临界
	// 区内复核,不符即自杀。注册段「复核+插入」与 closeAll「自增+清空」同锁
	// 单临界区,仅两种全序,微窗为零。
	teardownGen uint64

	startProcess agentTerminalProcessStarter
}

type agentTerminalSession struct {
	id    string
	shell string
	cwd   string

	input   io.WriteCloser
	isPTY   bool
	resizer func(rows, cols int) error
	waiter  func() (int, error) // returns process exit code (and a non-exit error, if any)
	killer  func() error
	closer  func() error

	meter        *outputMeter
	token        *struct{}
	startedAt    time.Time
	lastActiveAt time.Time
	lastInputAt  time.Time

	// killClaimed dedups kill frames across concurrent output-path kills
	// (guarded by the manager mutex): a terminal.quota.resolved denied verdict
	// can land between the copy loop's meter record and the kill it then
	// performs, and exactly one of the racing paths may frame and kill. It is
	// never reset — once a session is on its way out, later kills stay silent.
	killClaimed bool

	rows int
	cols int

	// ring keeps the raw output scrollback for reconnect replay. outputGate
	// must cover both ring pushes and live terminal.output writes so a replay
	// never interleaves with fresh output frames. detachedAt != zero marks the
	// moment the session lost its attached client (zero = attached).
	ring       *terminalRingBuffer
	outputGate sync.Mutex
	detachedAt time.Time

	// liveWriter 是当前附着连接的输出道,writerMu 护航(2026-11-23 会话保活
	// 主断链修复)。create 孵化的 copy/wait 循环持有 writeViaLive 间接闭包而
	// 不是创建时那条连接的 writeJSON——attachLive 换道后,回放之后的活输出
	// 自然汇到新连接。没有这一层,刷新续屏只能看到历史,新输出仍流向已死的
	// 旧 WS(手机腿的等价物是 agent_remote_ws 的 currentRemoteWriter 间接层,
	// 注释原话「so a reconnect reattaches」)。nil=无附着,写即静默失败(与
	// 死连接写失败同路径)。
	writerMu   sync.Mutex
	liveWriter agentTerminalWriter
	// liveSink 是可比较的连接身份(*webTerminalConnSink 指针,func 不可比较
	// 故分立存储):孤儿回收回调凭 liveSink==from 判定「arm 这条请求的连接
	// 是否仍是当前附着连接」,旧连接迟到的清理据此免杀重附着会话。nil=无身份
	// (手机腿 create 不传)或已被孤儿定时器认领(回调 kill 前置 nil,后续迟到
	// 盖戳/重复定时器不再染指)。锁域=m.mu(T2 迁移):写点仅三处——attachLive
	// 提交段、createWithSink 注册段、回调认领;读点仅盖戳身份闸与回调判定。
	// 与 liveWriter(writerMu 域,每帧读的性能路径)分立存储、零嵌套。
	liveSink any
}

// swapConn 换道:只换输出道(liveWriter,writerMu 域)。连接身份(liveSink)
// 的发布已迁入 attachLive/createWithSink 的 m.mu 提交临界区(T2:身份与
// 「清戳/回臂时钟」同锁同段提交,关掉「解锁→swapConn」微窗;回调与盖戳闸
// 的读侧同在 m.mu 域,跨锁竞争根除)。
func (s *agentTerminalSession) swapConn(w agentTerminalWriter) {
	if s == nil {
		return
	}
	s.writerMu.Lock()
	s.liveWriter = w
	s.writerMu.Unlock()
}

// publishConnIdentity 在 m.mu 域发布连接身份(唯一合法入口):attachLive 提交
// 段与 createWithSink 注册段调用。nil sink(手机/assist 腿)照常发布——nil!
// 任何非 nil from,盖戳闸与回调判定天然 skip。
func (s *agentTerminalSession) publishConnIdentity(sink any) {
	if s == nil {
		return
	}
	// 调用方须持 m.mu;字段读写全在 m.mu 域(见 liveSink 字段注释)。
	s.liveSink = sink
}

// writeViaLive 是 copy/wait 循环持有的间接写入口:每帧取当前附着连接。
func (s *agentTerminalSession) writeViaLive(payload interface{}) error {
	if s == nil {
		return errors.New("terminal session nil")
	}
	s.writerMu.Lock()
	w := s.liveWriter
	s.writerMu.Unlock()
	if w == nil {
		return errors.New("terminal session has no attached writer")
	}
	return w(payload)
}

// agentTerminalHandle is the platform-supplied wiring for a started shell. The
// Unix backend fills it from creack/pty, the Windows backend from ConPTY, and
// the shared pipe fallback fills it from os/exec pipes.
type agentTerminalHandle struct {
	input   io.WriteCloser
	readers []io.Reader
	resizer func(rows, cols int) error // nil when resize is unsupported (pipe fallback)
	wait    func() (int, error)
	kill    func() error
	close   func() error
}

func newAgentTerminalManager() *agentTerminalManager {
	m := &agentTerminalManager{
		sessions:     make(map[string]*agentTerminalSession),
		history:      make(map[string]*agentTerminalHistory),
		creating:     make(map[string]chan struct{}),
		orphanTimers: make(map[string]*time.Timer),
		startProcess: startAgentTerminalProcess,
	}
	// Tombstone TTL sweeper: runs for the life of the process (there is no
	// shutdown signal because the manager dies with it), freeing each expired
	// tombstone's output ring (~2 MiB a piece).
	go m.sweepHistoryLoop()
	return m
}

// agentTerminalCreateWaitTimeout bounds how long terminal.input waits for an
// in-flight create. A var (not const) so tests can shorten it.
var agentTerminalCreateWaitTimeout = 2 * time.Second

// beginCreate marks sessionID as creating. The ws read loop calls this
// SYNCHRONOUSLY before handing create to a goroutine — registering inside the
// goroutine would leave a scheduling window where an immediately-following
// terminal.input finds nothing to wait for. Returns the release func the
// caller MUST invoke when the create attempt finishes. Idempotent: a duplicate
// create shares the in-flight marker and its release is a no-op.
// beginCreate 登记 in-flight create 并返回 (release, teardownGen)。gen 在
// 本同步段(m.mu 域)捕获——beginCreate 与 closeAll 必有先后(同锁),捕获
// 先于 closeAll 才可能落地;safeGo 异步段晚于 closeAll 起跑时 gen 已变,
// advisory/注册段围栏据此拦截(T1:修「入口捕获晚于 teardown 看不见」的窗)。
// 空会话 id / 重复登记的退化路径返回 (no-op, 当前 gen)。
func (m *agentTerminalManager) beginCreate(sessionID string) (func(), uint64) {
	if sessionID == "" {
		gen := m.currentTeardownGen()
		return func() {}, gen
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	gen := m.teardownGen
	if ch, ok := m.creating[sessionID]; ok {
		_ = ch
		return func() {}, gen
	}
	ch := make(chan struct{})
	m.creating[sessionID] = ch
	var closeOnce sync.Once
	release := func() {
		m.mu.Lock()
		if m.creating[sessionID] == ch {
			delete(m.creating, sessionID)
		}
		m.mu.Unlock()
		closeOnce.Do(func() { close(ch) })
	}
	return release, gen
}

// waitForCreate reports whether an in-flight create for sessionID settled
// within the timeout. Bounded by design: the caller runs on the read loop.
func (m *agentTerminalManager) waitForCreate(sessionID string, timeout time.Duration) bool {
	m.mu.Lock()
	ch, ok := m.creating[sessionID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case <-ch:
		return true
	case <-time.After(timeout):
		return false
	}
}

// currentTeardownGen 读当前 teardown 代际(锁内快照)。
func (m *agentTerminalManager) currentTeardownGen() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.teardownGen
}

// create 是 createWithSink 的两参壳(nil sink):既有 57 处测试调用点的兼容
// 面。genAtEntry 当下捕获——此壳不与 beginCreate 配对(无 creating 登记),
// 围栏语义退化为「捕获后 teardown 则拒绝」,安全保守。生产路径
// (DispatchTerminalFrame)经 beginCreate 捕获(与 closeAll 同锁域有序)。
func (m *agentTerminalManager) create(msg map[string]interface{}, writeJSON agentTerminalWriter) {
	m.createWithSink(msg, writeJSON, nil, m.currentTeardownGen())
}

func (m *agentTerminalManager) createWithSink(msg map[string]interface{}, writeJSON agentTerminalWriter, connSink any, genAtEntry uint64) {
	if writeJSON == nil {
		return
	}
	sessionID := remoteString(msg, "session_id")
	if sessionID == "" {
		_ = writeJSON(agentTerminalErrorPayload("", errors.New("terminal.create missing session_id")))
		return
	}

	rows := normalizeTerminalDimension(remoteInt(msg, "rows", 24), 24)
	cols := normalizeTerminalDimension(remoteInt(msg, "cols", 80), 80)
	// attach_token(server 生成,server 原样回显消费):agent 不解释,只在
	// 该次 attach 的每个 terminal.replay 帧上透传。空值 = 旧 server/REST
	// 路径,帧保持字节级不变。
	attachToken := remoteString(msg, "attach_token")

	// attach:true prefers re-attaching to existing state (a live session, then
	// a tombstone) over spawning a fresh shell. When neither exists the request
	// falls through to the regular fresh-create path below, and a create
	// without attach keeps the exact pre-attach behavior (already-exists error).
	if remoteBool(msg, "attach", false) {
		if m.attachLive(sessionID, rows, cols, attachToken, writeJSON, connSink) {
			return
		}
		if m.attachHistory(sessionID, attachToken, writeJSON) {
			return
		}
	}

	shell, err := resolveAgentShell(remoteString(msg, "shell"))
	if err != nil {
		_ = writeJSON(agentTerminalErrorPayload(sessionID, err))
		return
	}
	cwd, err := resolveAgentTerminalCWD(remoteString(msg, "cwd"))
	if err != nil {
		_ = writeJSON(agentTerminalErrorPayload(sessionID, err))
		return
	}

	// 上限闸:满时先同步回收网页孤儿腾坑再复查一轮(最多两轮,天然终止——
	// 回收后 orphanTimers 已清空,第二轮 reap 必返 0)。2026-11-23 缝隙收口:
	// 10s 孤儿宽容窗 > 前端重建窗(1.5s+4s),快速重输 PIN 后立即开窗的
	// create 会撞坑且重建触顶;孤儿永不被 attach,让位无损。
	for {
		m.mu.Lock()
		if existing := m.sessions[sessionID]; existing != nil {
			m.mu.Unlock()
			_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal session already exists: %s", sessionID)))
			return
		}
		if len(m.sessions) < agentMaxTerminalSessions {
			m.mu.Unlock()
			break // 有坑,落到 startProcess
		}
		m.mu.Unlock()
		if m.reapWebOrphansNow() == 0 {
			_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal session limit reached: %d", agentMaxTerminalSessions)))
			return
		}
	}

	// advisory 复核(T1):teardown 已发生在捕获之后时,不起注定失败的 PTY。
	m.mu.Lock()
	if m.teardownGen != genAtEntry {
		m.mu.Unlock()
		_ = writeJSON(agentTerminalErrorPayload(sessionID, errors.New("terminal create aborted: device teardown")))
		return
	}
	m.mu.Unlock()

	session, readers, err := m.startProcess(sessionID, shell, cwd, rows, cols)
	if err != nil {
		_ = writeJSON(agentTerminalErrorPayload(sessionID, err))
		return
	}

	m.mu.Lock()
	// 围栏复核(T1,必须最先):与 closeAll 的「自增+清空」同锁单临界区,只有
	// 两种全序——本段先跑:会话入表,随后 closeAll 快照必含它(既有正确路径);
	// closeAll 先跑:代际不符→自杀。copy/wait/idle 三 goroutine 在注册成功
	// 之后才启动,围栏失败路径不经过,零 goroutine 泄漏。
	if m.teardownGen != genAtEntry {
		m.mu.Unlock()
		session.kill()
		_ = writeJSON(agentTerminalErrorPayload(sessionID, errors.New("terminal create aborted: device teardown")))
		return
	}
	if existing := m.sessions[sessionID]; existing != nil {
		m.mu.Unlock()
		session.kill()
		_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal session already exists: %s", sessionID)))
		return
	}
	if len(m.sessions) >= agentMaxTerminalSessions {
		m.mu.Unlock()
		session.kill()
		_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal session limit reached: %d", agentMaxTerminalSessions)))
		return
	}
	m.sessions[sessionID] = session
	// 同 ID 新建落地即清残留孤儿定时器(前一会话被回收后 timer 条目理论上已
	// 随回调自删;但回调「删条目→get」与新建「注册会话」可交错——timer 回调
	// 若在注册后 get 到新会话会误杀。这里同锁内清条目斩断该竞态)。
	if t := m.orphanTimers[sessionID]; t != nil {
		t.Stop()
		delete(m.orphanTimers, sessionID)
	}
	// 首任连接身份发布(T2):与注册同锁同段提交,回调/盖戳闸读侧(m.mu)所见
	// 身份从不落后于注册事实。
	session.publishConnIdentity(connSink)
	m.mu.Unlock()

	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventTerminalCreated,
		"session_id": sessionID,
		"shell":      shell,
		"cwd":        cwd,
		"pty":        session.isPTY,
		"rows":       rows,
		"cols":       cols,
		"resumed":    false,
	})

	// 输出道换层(会话保活主断链修复):copy/wait 循环持有 writeViaLive 间接
	// 闭包而非本连接 writeJSON——此后任何 attachLive 都能把活输出换道到新连接;
	// watchTerminalIdle 的杀会话帧同样走间接层(exit 事件必须到达当前附着连接)
	session.swapConn(writeJSON)
	for _, reader := range readers {
		go m.copyTerminalOutput(sessionID, reader, session.writeViaLive)
	}
	go m.waitTerminal(sessionID, session.token, session.writeViaLive)
	go m.watchTerminalIdle(sessionID, session.token, session.writeViaLive)
}

// attachLive re-attaches to a live session: resize first (so a TUI redraws via
// SIGWINCH), then replay the scrollback, then confirm with
// terminal.created{resumed:true}. It reports whether the attach happened.
func (m *agentTerminalManager) attachLive(sessionID string, rows, cols int, attachToken string, writeJSON agentTerminalWriter, connSink any) bool {
	m.mu.Lock()
	session := m.sessions[sessionID]
	if session != nil {
		// Re-attached: clear the detach stamp so the detached-input reaper no
		// longer applies, and re-arm both idle clocks — the attach itself
		// proves a live user. A session that sat detached and fully silent
		// carries stale lastActiveAt/lastInputAt; without the refresh the very
		// next watchTerminalIdle tick (≤1min) would kill the shell the user
		// just attached to, defeating the reconnect-attach promise.
		now := time.Now()
		session.detachedAt = time.Time{}
		session.lastActiveAt = now
		session.lastInputAt = now
		// 网页腿孤儿回收定时器随重连取消(同锁内直操作,不可调 cancel 包装——嵌套死锁)。
		// attach 成功即证明活人回来了,延迟回收窗口让位给续屏。
		if t := m.orphanTimers[sessionID]; t != nil {
			t.Stop()
			delete(m.orphanTimers, sessionID)
		}
		// 连接身份发布(T2):与「清戳/回臂时钟」同锁同段提交——回调在提交前
		// 抢到 m.mu 读到旧身份=会话确实是旧连接的孤儿(杀之正确);提交后读到
		// 新身份=skip。「解锁→swapConn」微窗由此关死。
		session.publishConnIdentity(connSink)
	}
	m.mu.Unlock()
	if session == nil {
		return false
	}
	// 输出道换道(会话保活主断链修复):replay 之后活输出必须汇到本连接——
	// copy/wait 循环持有 writeViaLive 间接层,这里换道即生效。必须在 sendReplay
	// 之前换,replay 与首批活输出才不会分叉到两条连接。
	session.swapConn(writeJSON)
	if session == nil {
		return false
	}
	if session.resizer != nil {
		// re-attach 的几何以本次 attach 为准:成功后写回记录几何,后续同值
		// resize 才能被去重(2026-10-13 P0-B)。
		if err := session.resizer(rows, cols); err == nil {
			m.mu.Lock()
			session.rows = rows
			session.cols = cols
			m.mu.Unlock()
		}
	}
	m.sendReplay(sessionID, session.ring, terminalReplayStatusLive, &session.outputGate, attachToken, writeJSON)
	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventTerminalCreated,
		"session_id": sessionID,
		"shell":      session.shell,
		"cwd":        session.cwd,
		"pty":        session.isPTY,
		"rows":       rows,
		"cols":       cols,
		"resumed":    true,
	})
	// attach 几何对账回执(2026-11-24 几何失偶修复):本次 attach 把 PTY 拽到
	// 的真实几何,server 必须知道——否则「attach 拽回落地晚于网页首次 fit
	// resize」的竞态会让 server 记录(A)与 PTY 实际(B)两端失偶,而合并闸
	// 的同值去重又恰好把网页此后重发同值 A 的修复 resize 永久吞掉(网页上
	// 点「使用本浏览器分辨率」无效的根因)。回执值读 session 记录(与 PTY
	// ioctl 同锁写回),与 resize 路径的 ack() 同源;pipe fallback(无
	// resizer)时几何本来就未变,但同样回执——server 只信任 resized 帧,
	// 无回执才会被迫用 attach 载荷盲信几何。
	m.mu.Lock()
	ackRows, ackCols := session.rows, session.cols
	m.mu.Unlock()
	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventTerminalResized,
		"session_id": sessionID,
		"rows":       ackRows,
		"cols":       ackCols,
		"pty":        session.isPTY,
	})
	return true
}

// attachHistory serves a tombstone of an exited session: replay its ring with
// status "exited" and confirm with terminal.created{resumed:false, exited:true}
// built from the tombstone metadata — without spawning a new shell. It reports
// whether a tombstone was served.
func (m *agentTerminalManager) attachHistory(sessionID string, attachToken string, writeJSON agentTerminalWriter) bool {
	m.mu.Lock()
	tomb := m.history[sessionID]
	m.mu.Unlock()
	if tomb == nil {
		return false
	}
	// A tombstone ring has no live writers, so no output gate is needed.
	m.sendReplay(sessionID, tomb.ring, terminalReplayStatusExited, nil, attachToken, writeJSON)
	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventTerminalCreated,
		"session_id": sessionID,
		"shell":      tomb.shell,
		"cwd":        tomb.cwd,
		"rows":       tomb.rows,
		"cols":       tomb.cols,
		"started_at": tomb.startedAt.UTC().Format(time.RFC3339),
		"resumed":    false,
		"exited":     true,
	})
	return true
}

// normalizeAgentTerminalScrollbackLimit clamps a client-provided byte limit:
// non-positive falls back to the default; anything above the cap is clamped.
func normalizeAgentTerminalScrollbackLimit(limit int) int {
	if limit <= 0 {
		return agentTerminalScrollbackDefaultBytes
	}
	if limit > agentTerminalScrollbackMaxBytes {
		return agentTerminalScrollbackMaxBytes
	}
	return limit
}

// scrollbackSnapshot returns the recent output (scrollback) of a terminal
// session: the live ring for a running session, or the tombstone ring for an
// exited one. ok is false when neither exists (unknown or reaped session).
// Lock order follows the documented one-way rule: m.mu is released BEFORE
// outputGate is taken for a live session. A tombstone ring has no
// gate-serialized writers — the tombstone reuses the live ring object, so the
// copy loop's final push can still race this read; the ring's own mutex keeps
// it memory-safe and the worst case is a snapshot missing the last frame, the
// same assumption attachHistory already makes.
func (m *agentTerminalManager) scrollbackSnapshot(sessionID string, maxBytes int) (models.AgentTerminalScrollback, bool) {
	if m == nil {
		return models.AgentTerminalScrollback{}, false
	}
	capturedAt := time.Now().UTC().Format(time.RFC3339)
	maxBytes = normalizeAgentTerminalScrollbackLimit(maxBytes)

	m.mu.Lock()
	if session := m.sessions[sessionID]; session != nil {
		m.mu.Unlock()
		if session.ring == nil {
			// Ring-less session; sendReplay skips nil rings the same way.
			// The lookup still succeeds with an empty scrollback.
			return newAgentTerminalScrollback(sessionID, nil, terminalReplayStatusLive, maxBytes, capturedAt), true
		}
		session.outputGate.Lock()
		data := session.ring.snapshot()
		session.outputGate.Unlock()
		return newAgentTerminalScrollback(sessionID, data, terminalReplayStatusLive, maxBytes, capturedAt), true
	}
	tomb := m.history[sessionID]
	if tomb != nil {
		var data []byte
		if tomb.ring != nil {
			data = tomb.ring.snapshot()
		}
		m.mu.Unlock()
		return newAgentTerminalScrollback(sessionID, data, terminalReplayStatusExited, maxBytes, capturedAt), true
	}
	m.mu.Unlock()
	return models.AgentTerminalScrollback{}, false
}

// newAgentTerminalScrollback keeps the last maxBytes bytes of data, marking
// truncated when the head was dropped. The head is advanced past any partial
// multi-byte rune so the payload stays valid UTF-8 (interior chunk ends are
// already rune-aligned by the ring feed).
// stripAgentTerminalANSI 清除终端输出里的 ANSI 转义序列（CSI/OSC/字符集
// 与单字符转义），并把 CRLF 归一为 LF、丢弃残余裸 CR（重绘型进度条在纯
// 文本视图里没有重绘语义）。不成形的残序列（ring 裁头留下的半截）与其后
// 字节原样保留——激进的正则清洗可能误吃正文里的「[0m」式字面量。
func stripAgentTerminalANSI(data []byte) []byte {
	if !bytes.Contains(data, []byte{0x1B}) && !bytes.Contains(data, []byte{'\r'}) {
		return data
	}
	noEsc := data
	if bytes.Contains(data, []byte{0x1B}) {
		out := make([]byte, 0, len(data))
		for i := 0; i < len(noEsc); {
			if noEsc[i] != 0x1B {
				out = append(out, noEsc[i])
				i++
				continue
			}
			consumed := agentEscapeSequenceLen(noEsc[i:])
			if consumed == 0 {
				i++ // 孤立 ESC：丢控制符本身，其余字节照走
				continue
			}
			i += consumed
		}
		noEsc = out
	}
	return normalizeAgentTerminalLineBreaks(noEsc)
}

// agentEscapeSequenceLen 返回 buf 从头开始的完整 ANSI 转义序列字节长度；
// 序列不完整（被截断）返回 0。
func agentEscapeSequenceLen(buf []byte) int {
	if len(buf) < 2 || buf[0] != 0x1B {
		return 0
	}
	switch buf[1] {
	case '[': // CSI：参数 0x30-0x3F、中间字节 0x20-0x2F、终字节 0x40-0x7E（ECMA-48）
		i := 2
		for i < len(buf) && buf[i] >= 0x30 && buf[i] <= 0x3F {
			i++
		}
		for i < len(buf) && buf[i] >= 0x20 && buf[i] <= 0x2F {
			i++
		}
		if i < len(buf) && buf[i] >= 0x40 && buf[i] <= 0x7E {
			return i + 1
		}
		return 0
	case ']': // OSC：终止于 BEL 或 ST(ESC \)
		for i := 2; i < len(buf); i++ {
			if buf[i] == 0x07 {
				return i + 1
			}
			if buf[i] == 0x1B && i+1 < len(buf) && buf[i+1] == '\\' {
				return i + 2
			}
		}
		return 0
	case '(', ')', '#': // 字符集/行距声明：三字节转义
		if len(buf) >= 3 {
			return 3
		}
		return 0
	default: // 单字符转义（ESC 7/8/=/>/M…）
		return 2
	}
}

// normalizeAgentTerminalLineBreaks 把 CRLF 归一为 LF 并丢弃残余裸 CR。
func normalizeAgentTerminalLineBreaks(data []byte) []byte {
	if !bytes.Contains(data, []byte{'\r'}) {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		if data[i] == '\r' {
			continue // CRLF 留下后续 \n；裸 CR 无重绘语义，丢弃
		}
		out = append(out, data[i])
	}
	return out
}

func newAgentTerminalScrollback(sessionID string, data []byte, status string, maxBytes int, capturedAt string) models.AgentTerminalScrollback {
	// 仪表盘 scrollback 是只读纯文本视图（encoding:"text"），不是终端仿真器：
	// ANSI 颜色/光标控制码不滤的话会以「[0m」等字面量糊满输出（2026-10-22
	// 用户实测）。手机端重连 replay 不走这里——它有仿真器，原样字节流保色。
	// 先滤后截断：避免把转义序列从中间裁断，留下半截「[1;3」碎片。
	data = stripAgentTerminalANSI(data)
	truncated := false
	if len(data) > maxBytes {
		data = data[len(data)-maxBytes:]
		truncated = true
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
		}
	}
	return models.AgentTerminalScrollback{
		SessionID:  sessionID,
		Encoding:   "text",
		Status:     status,
		Data:       string(data),
		Truncated:  truncated,
		CapturedAt: capturedAt,
	}
}

// recordTerminalHistoryLocked stores a tombstone and evicts the oldest entries
// (by exitedAt) beyond agentTerminalHistoryCap. Callers must hold m.mu.
func (m *agentTerminalManager) recordTerminalHistoryLocked(sessionID string, tomb *agentTerminalHistory) {
	if tomb == nil {
		return
	}
	if m.history == nil {
		m.history = make(map[string]*agentTerminalHistory)
	}
	m.history[sessionID] = tomb
	for len(m.history) > agentTerminalHistoryCap {
		oldestID := ""
		var oldestAt time.Time
		for id, h := range m.history {
			if oldestID == "" || h.exitedAt.Before(oldestAt) {
				oldestID, oldestAt = id, h.exitedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(m.history, oldestID)
	}
}

// tombstoneSessionLocked converts an exiting session into a history tombstone.
// Callers must hold m.mu and have removed (or be removing) the session from
// m.sessions; exitCode is the process exit code, or -1 when unknown (killed).
func (m *agentTerminalManager) tombstoneSessionLocked(sessionID string, session *agentTerminalSession, exitCode int) {
	if session == nil {
		return
	}
	m.recordTerminalHistoryLocked(sessionID, &agentTerminalHistory{
		shell:     session.shell,
		cwd:       session.cwd,
		rows:      session.rows,
		cols:      session.cols,
		startedAt: session.startedAt,
		exitedAt:  time.Now(),
		exitCode:  exitCode,
		ring:      session.ring,
	})
}

func (m *agentTerminalManager) write(msg map[string]interface{}, writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	sessionID := remoteString(msg, "session_id")
	data := remoteString(msg, "data")
	if sessionID == "" {
		_ = writeJSON(agentTerminalErrorPayload("", errors.New("terminal.input missing session_id")))
		return
	}
	if len(data) > agentTerminalInputLimitBytes {
		_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal.input exceeds %d bytes", agentTerminalInputLimitBytes)))
		return
	}

	session := m.get(sessionID)
	if session == nil {
		// Fresh-spawn race: the phone can type before terminal.created comes
		// back (placeholder registered, keyboard live). With create now off
		// the read loop, wait briefly for the in-flight attempt to settle;
		// past the timeout fall through to the legacy not-found error so a
		// genuinely dead session id never wedges the read loop.
		if m.waitForCreate(sessionID, agentTerminalCreateWaitTimeout) {
			session = m.get(sessionID)
		}
		if session == nil {
			_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal session not found: %s", sessionID)))
			return
		}
	}
	m.touchInput(sessionID)
	writeStart := time.Now()
	// 写入异步化+期限(审计 major #5):PTY master 缓冲写满(子进程不消费,
	// 如 `sleep 600` 前台粘贴大段文本)时 io.WriteString 可无限期阻塞——本
	// 函数内联跑在远端 WS 读循环上,背压会焊死整个下行帧处理(设备变「活着
	// 的聋子」:心跳独立 goroutine 照发,assist.end/信令/AI 控制全停)。写
	// 放后台 goroutine,读循环只等有界窗(仓内 select+After 惯用法,同
	// waitForCreate);超时判背压病态,kill 会话自保——kill 语义下后台写与
	// 后续帧不交错(管道随进程死亡关闭),admin 收 terminal.exit。正常完成
	// 或写错误都快速返回,慢写日志阈值语义不变(只记日志不兜底)。
	writeDone := make(chan error, 1)
	go func() {
		_, err := io.WriteString(session.input, data)
		writeDone <- err
	}()
	var werr error
	select {
	case werr = <-writeDone:
	case <-time.After(agentTerminalInputWriteTimeout):
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] terminal_input write timeout kill session_id=%s wait_ms=%d", sessionID, agentTerminalInputWriteTimeout.Milliseconds()))
		session.kill()
		return
	}
	if werr != nil {
		_ = writeJSON(agentTerminalErrorPayload(sessionID, werr))
		return
	}
	// Content-free timing (bytes count only, never the data itself): a slow
	// PTY write is exactly the kind of tail this instrumentation exists for.
	if d := time.Since(writeStart); d > agentTerminalSlowWriteLogThreshold {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] terminal_input slow_write wait_ms=%d bytes=%d", d.Milliseconds(), len(data)))
	}
}

func (m *agentTerminalManager) resize(msg map[string]interface{}, writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	sessionID := remoteString(msg, "session_id")
	if sessionID == "" {
		_ = writeJSON(agentTerminalErrorPayload("", errors.New("terminal.resize missing session_id")))
		return
	}
	session := m.get(sessionID)
	if session == nil {
		_ = writeJSON(agentTerminalErrorPayload(sessionID, fmt.Errorf("terminal session not found: %s", sessionID)))
		return
	}
	m.touch(sessionID)

	cols := normalizeTerminalDimension(remoteInt(msg, "cols", 80), 80)
	rows := normalizeTerminalDimension(remoteInt(msg, "rows", 24), 24)
	// 同值去重(2026-10-13 卡顿定位 P0-B):server 侧 resize 合并闸之后仍可能
	// 送来与当前几何一致的 resize(竞态/旧帧);再打 PTY ioctl 就是白送的
	// SIGWINCH→TUI 全屏重绘放大器。同值只回执,不碰 PTY。
	m.mu.Lock()
	unchanged := session.cols == cols && session.rows == rows
	m.mu.Unlock()
	ack := func() {
		_ = writeJSON(map[string]interface{}{
			"type":       models.AgentEventTerminalResized,
			"session_id": sessionID,
			"rows":       rows,
			"cols":       cols,
			"pty":        session.isPTY,
		})
	}
	if unchanged {
		ack()
		return
	}
	if session.resizer != nil {
		if err := session.resizer(rows, cols); err != nil {
			_ = writeJSON(agentTerminalErrorPayload(sessionID, err))
			return
		}
	}
	m.mu.Lock()
	session.rows = rows
	session.cols = cols
	m.mu.Unlock()
	ack()
}

func (m *agentTerminalManager) close(msg map[string]interface{}, writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	sessionID := remoteString(msg, "session_id")
	if sessionID == "" {
		_ = writeJSON(agentTerminalErrorPayload("", errors.New("terminal.close missing session_id")))
		return
	}

	session := m.get(sessionID)
	if session == nil {
		_ = writeJSON(map[string]interface{}{
			"type":       models.AgentEventTerminalExit,
			"session_id": sessionID,
			"exit_code":  0,
		})
		return
	}
	session.kill()
}

// quotaResolved applies a terminal.quota.resolved verdict (spec §5.2 rule 5,
// §6.2): the human's answer is the only redemption for a pending challenge.
// granted clears pending silently (a challenge never blocked the stream, so
// there is nothing to resume); denied kills with the quota_denied reason. A
// seq that does not match the pending challenge is ignored, and a session that
// is already gone swallows the verdict silently — its challenge is moot. A
// verdict that is neither granted nor denied is a protocol error: rejected
// with an error frame, the pending challenge untouched.
// Lock discipline: get-then-act — fetch the session under m.mu, touch the
// meter with m.mu released; no path may hold meter.mu while taking m.mu.
func (m *agentTerminalManager) quotaResolved(msg map[string]interface{}, writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	sessionID := remoteString(msg, "session_id")
	if sessionID == "" {
		_ = writeJSON(agentTerminalErrorPayload("", errors.New("terminal.quota.resolved missing session_id")))
		return
	}
	session := m.get(sessionID)
	if session == nil || session.meter == nil {
		return
	}
	// A verdict is only ever "granted" or "denied" (spec §6.2). Anything else
	// is a protocol deviation from a version-skewed server, not a human
	// rejection: mapping an unknown verdict to denied would accelerate the
	// kill — the opposite of what this liveness mechanism exists for (keeping
	// a human-attended session alive). Reject the frame and leave the pending
	// challenge untouched.
	verdict := remoteString(msg, "verdict")
	if verdict != "granted" && verdict != "denied" {
		_ = writeJSON(agentTerminalErrorPayload(sessionID,
			fmt.Errorf("terminal.quota.resolved unknown verdict %q", verdict)))
		return
	}
	if action := session.meter.resolveQuota(uint64(remoteInt(msg, "seq", 0)), verdict == "granted"); action.kind == quotaActionKillDenied {
		m.killTerminalSession(sessionID, errTerminalQuotaDenied, writeJSON)
	}
}

func (m *agentTerminalManager) closeAll() {
	m.mu.Lock()
	// teardown 代际自增(T1):让「teardown 之后才落地」的在途 create 在注册
	// 段围栏处自杀,不再逃逸收场。
	m.teardownGen++
	sessions := make([]*agentTerminalSession, 0, len(m.sessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.sessions = make(map[string]*agentTerminalSession)
	// Killed sessions never reach waitTerminal's active branch (the map is
	// cleared under the same lock), so tombstone them here; the exit code of a
	// killed process is unknown at this point (-1).
	for _, session := range sessions {
		m.tombstoneSessionLocked(session.id, session, -1)
	}
	m.mu.Unlock()

	for _, session := range sessions {
		session.kill()
	}
}

// agentWebOrphanCloseDelay bounds how long a web-leg orphaned session may keep
// squatting on a manager slot after its WS dropped. 30m aligns with the
// detached-idle threshold: the web window id is now the stable session id, so
// a page refresh + re-unlock re-attaches the SAME id and replays the live
// session — the orphan window IS the survive-a-refresh window. Slot pressure
// is resolved by create's reap-on-limit (reapWebOrphansNow), not by this timer,
// so a long TTL here never blocks a waiting create. A var so tests shorten it.
var agentWebOrphanCloseDelay = 30 * time.Minute

// ScheduleWebOrphanClose arms the delayed reap for one web-leg session whose
// WS is about to go away (or already did). Fired after the delay: session gone
// (explicit close / PTY exit / already reaped) → timer entry cleanup only;
// session alive AND still owned by this connection (liveWriter == from) →
// kill; session re-attached meanwhile (liveWriter swapped to the newer
// connection by attachLive) → skip — identity, not the detached stamp, is the
// ownership verdict: a stale older leg's cleanup racing behind a page refresh
// would otherwise re-mark and reap a session the user is actively using.
// Re-scheduling the same id re-arms (Stop + new timer).
func (m *agentTerminalManager) ScheduleWebOrphanClose(sessionID string, from any) {
	if sessionID == "" || from == nil {
		return
	}
	m.mu.Lock()
	session := m.sessions[sessionID]
	// 盖戳须凭身份(与回调 :946 mine 判据同源):旧连接迟到的清理跑在新连接
	// attachLive 清戳之后时,同步段若只看 detachedAt.IsZero() 会把刚清的戳
	// 重新盖上(本函数旧注释「must NOT undo」的语义只在回调侧执行过)——
	// liveSink 已换道 = 身份让位,不得盖。手机腿/assist 腿 from=nil 由入口
	// 守卫拦,不进本段。
	if session != nil && session.detachedAt.IsZero() && session.liveSink == from {
		// WS dropped = lost its attached client (normal first drop — stamp it;
		// re-attached sessions carry a cleared stamp which this must NOT undo).
		session.detachedAt = time.Now()
	}
	if old := m.orphanTimers[sessionID]; old != nil {
		old.Stop()
	}
	m.orphanTimers[sessionID] = time.AfterFunc(agentWebOrphanCloseDelay, func() {
		m.fireWebOrphanCloseTimer(sessionID, from)
	})
	m.mu.Unlock()
}

// fireWebOrphanCloseTimer 孤儿定时器到期处置(T2 重构出闭包体,测试可直呼):
// 判定与认领合一——同一 m.mu 临界区内判定归属并置 nil(认领),kill 锁外。
// 认领保证:kill 执行前迟到的 ScheduleWebOrphanClose 盖戳(身份不符)与重复
// 定时器不再染指垂死会话。判定后→kill 前的调度残窗(重附恰在此刻提交)与
// watchTerminalIdle 既有接受残窗同族同待遇(30m 定时器 vs 人类操作,纳秒级)。
func (m *agentTerminalManager) fireWebOrphanCloseTimer(sessionID string, from any) {
	// Drop our entry first: a fresh create reusing this id between now and
	// the kill must not be mistaken for the orphan (create also clears the
	// entry under the lock, so whoever wins the race, the entry is gone).
	m.mu.Lock()
	delete(m.orphanTimers, sessionID)
	s := m.sessions[sessionID]
	mine := s != nil && s.liveSink == from
	if mine {
		s.liveSink = nil // 认领:身份退位,迟到盖戳/重复定时器从此失配
	}
	m.mu.Unlock()
	if mine {
		s.kill()
	}
}

// reapWebOrphansNow synchronously reaps every armed web-orphan timer (kill +
// unregister + tombstone, closeAll discipline). Called from create when the
// session limit is hit: the 30m leniency window yields to a waiting create.
// Only sessions still orphaned (detached stamp set — no live connection owns
// them) are taken; a re-attached session (stamp cleared by attachLive) whose
// stale timer is still armed is left alone. Semantically safe — phone-leg
// sessions never enter this table (their path is markAllDetached). Returns the
// number of sessions reaped.
func (m *agentTerminalManager) reapWebOrphansNow() int {
	m.mu.Lock()
	if len(m.orphanTimers) == 0 {
		m.mu.Unlock()
		return 0
	}
	victims := make([]*agentTerminalSession, 0, len(m.orphanTimers))
	for id, t := range m.orphanTimers {
		t.Stop()
		if s := m.sessions[id]; s != nil && !s.detachedAt.IsZero() {
			victims = append(victims, s)
			delete(m.sessions, id)
			m.tombstoneSessionLocked(id, s, -1)
		}
	}
	m.orphanTimers = make(map[string]*time.Timer)
	m.mu.Unlock()
	for _, s := range victims {
		s.kill()
	}
	return len(victims)
}

// cancelWebOrphanClose disarms the delayed reap (explicit terminal.close while
// the connection is still up). attachLive and create clear the entry inline
// under the manager lock instead — they already hold m.mu.
func (m *agentTerminalManager) cancelWebOrphanClose(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.orphanTimers[sessionID]; t != nil {
		t.Stop()
		delete(m.orphanTimers, sessionID)
	}
}

// hasHeadroom 只读余量探测:协助腿批准激活前查池(spec §14 坑 1:全局
// agentMaxTerminalSessions 会话池与手机腿共享,池满时协助终端让路收口
// terminal_limit,不挤掉手机在用会话)。快照语义:返回后余量仍可能被并发
// create 抢占,真落池由 createWithSink 自带上限闸兜底(失败仅错误帧上抛,
// 不伤既有会话)。
func (m *agentTerminalManager) hasHeadroom() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions) < agentMaxTerminalSessions
}

// markAllDetached stamps every live session as detached (zero = attached) at
// the moment the WebSocket dropped, WITHOUT touching the PTY processes. A
// transient agent↔server disconnect must not kill shells or AI-adjacent state:
// the sessions survive detached and are replayed from their output ring on the
// next attach. True shutdown paths (remoteConnectionLoop exit,
// forceDisconnectRemote, the remote-terminal setting being disabled) still call
// closeAll, which kills and tombstones everything — except that a loop exit
// caused by a recoverable registration loss skips the teardown (see
// remoteLoopExitCleanup): keepalive re-registers and sessions must survive.
func (m *agentTerminalManager) markAllDetached() {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, session := range m.sessions {
		if session == nil {
			continue
		}
		// assist 前缀会话终身免戳:assist 腿无 attach 语义(输出道是会话专属
		// composite writer,帧级经 assistFrameWriter 重解析,无连接可换道),
		// 戳对它只有害——盖上后 detached-idle 30m 分支会在 admin 静默观看/
		// 敲键等待时杀掉会话,而 attachLive(唯一清戳点)永不属于 assist 腿
		// (审计 major #3:一次 remote-WS 眨眼即落入 30m 回收类)。agent_restart
		// 等真收场场景走 closeAll 全杀,不依赖戳。
		if strings.HasPrefix(session.id, assistIDPrefix) {
			continue
		}
		session.detachedAt = now
	}
}

// announceSessions broadcasts the current set of LIVE terminal sessions to the
// server as one {type:"terminal.sessions", sessions:[...]} frame, right after
// the registration ack (and again on any re-hello — the server reconciles
// idempotently against this list, using it to converge its stale records).
// Only m.sessions is announced: tombstoned (exited) sessions stay private so a
// server-side reconciliation can never resurrect a dead session. An empty set
// still emits the frame with an empty array — the convergence signal for
// "agent has no terminals". Treated as advisory (errors swallowed) like every
// other best-effort write on this connection.
func (m *agentTerminalManager) announceSessions(writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	m.mu.Lock()
	sessions := make([]map[string]interface{}, 0, len(m.sessions))
	for _, session := range m.sessions {
		if session == nil {
			continue
		}
		sessions = append(sessions, map[string]interface{}{
			"session_id":     session.id,
			"shell":          session.shell,
			"cwd":            session.cwd,
			"rows":           session.rows,
			"cols":           session.cols,
			"started_at":     session.startedAt.UTC().Format(time.RFC3339),
			"last_active_at": session.lastActiveAt.UTC().Format(time.RFC3339),
		})
	}
	m.mu.Unlock()
	_ = writeJSON(map[string]interface{}{
		"type":     models.AgentEventTerminalSessions,
		"sessions": sessions,
	})
}

// reapExpiredHistory drops tombstones whose exitedAt is older than
// agentTerminalHistoryTTL, freeing their output rings, and reports how many
// were dropped.
func (m *agentTerminalManager) reapExpiredHistory(now time.Time) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	dropped := 0
	for id, tomb := range m.history {
		if now.Sub(tomb.exitedAt) >= agentTerminalHistoryTTL {
			delete(m.history, id)
			dropped++
		}
	}
	return dropped
}

// sweepHistoryLoop runs the tombstone TTL sweep once a minute for the life of
// the process.
func (m *agentTerminalManager) sweepHistoryLoop() {
	ticker := time.NewTicker(agentTerminalHistorySweepInterval)
	defer ticker.Stop()
	for range ticker.C {
		m.reapExpiredHistory(time.Now())
	}
}

// terminalIdleReapReason returns a non-empty human-readable reason when the
// session should be reaped by its idle watcher, or "" while it may live.
// BOTH rules are activity clocks refreshed by input AND output (touchInput /
// recordTerminalOutput). The detached rule formerly timed from the last user
// input alone — output did not extend a detached session's life — which let a
// transient agent↔server disconnect murder a session that was still streaming
// output (2026-10-22 incident: builds died ~30min after the last keystroke,
// with the death masked server-side as agent_restart). Detached now reaps on
// total silence only; the attached timeout defaults to 24h (see the env doc
// above for why the old 30m attached default was wrong too).
//
// lastInputAt is still maintained by touchInput but no longer gates any reap
// rule — it stays as a per-session diagnostic clock.
func terminalIdleReapReason(session *agentTerminalSession) string {
	if session == nil {
		return ""
	}
	if !session.detachedAt.IsZero() {
		idle := agentTerminalDetachedIdle.Load()
		if time.Since(session.lastActiveAt) >= idle {
			return fmt.Sprintf("detached terminal session reaped after %s without activity", idle)
		}
		return ""
	}
	idle := agentTerminalAttachedIdle.Load()
	if time.Since(session.lastActiveAt) >= idle {
		return fmt.Sprintf("terminal session idle timeout after %s", idle)
	}
	return ""
}

func (m *agentTerminalManager) activeSessionsSnapshot() []models.AgentTerminalRuntime {
	if m == nil {
		return []models.AgentTerminalRuntime{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sessions := make([]models.AgentTerminalRuntime, 0, len(m.sessions))
	for _, session := range m.sessions {
		if session == nil {
			continue
		}
		sessions = append(sessions, models.AgentTerminalRuntime{
			ID:           session.id,
			Shell:        session.shell,
			CWD:          session.cwd,
			PTY:          session.isPTY,
			StartedAt:    session.startedAt.UTC().Format(time.RFC3339),
			LastActiveAt: session.lastActiveAt.UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].LastActiveAt > sessions[j].LastActiveAt
	})
	return sessions
}

func (m *agentTerminalManager) get(sessionID string) *agentTerminalSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[sessionID]
}

func (m *agentTerminalManager) touch(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if session := m.sessions[sessionID]; session != nil {
		session.lastActiveAt = time.Now()
	}
}

// touchInput records real user input (terminal.input). It refreshes the
// attached activity timer like touch, and additionally the input clock that
// governs a detached session's life — output and resizes do not count there.
func (m *agentTerminalManager) touchInput(sessionID string) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if session := m.sessions[sessionID]; session != nil {
		session.lastActiveAt = now
		session.lastInputAt = now
	}
}

// recordTerminalOutput records n bytes of output for the session, refreshing
// its idle timer, and folds the rate window and the quota challenge state
// machine into the meter's single locked evaluation (record, spec §5.2). It
// reports the rate verdict first: a rate trip means the caller kills for the
// flood — unredeemable by any ack (spec §5.3) — and must NOT perform the
// returned action. Continuous, human-paced output such as `watch` never trips
// the rate gate; only runaway floods do. Lock nesting mirrors the old
// acceptTerminalOutput: m.mu outer, meter.mu inner — never the reverse (see
// the B4 wiring notes on record).
func (m *agentTerminalManager) recordTerminalOutput(sessionID string, n int) (bool, quotaAction) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[sessionID]
	if session == nil {
		return false, quotaAction{}
	}
	session.lastActiveAt = time.Now()
	if session.meter == nil {
		return false, quotaAction{}
	}
	return session.meter.record(n, time.Now())
}

// claimTerminalKill atomically reserves the right to emit a terminal kill frame
// for the session and execute the kill: the first caller wins, every racing
// loser stays silent (a terminal.quota.resolved denied verdict landing between
// the copy loop's meter record and its kill — or the reverse), so the user sees
// exactly one kill frame per session. A session missing from the live map
// (reaped by waitTerminal / close / closeAll) also loses. Mirrors the
// watchTerminalIdle pattern: decide under m.mu, act outside it.
func (m *agentTerminalManager) claimTerminalKill(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[sessionID]
	if session == nil || session.killClaimed {
		return false
	}
	session.killClaimed = true
	return true
}

// killTerminalSession is the shared shape of every output-path kill (flood,
// the three quota reasons, a denied verdict): claim the kill, emit the reason
// frame, then terminate the session. Losing the claim means a concurrent path
// already framed and killed — return without a word. Killing stays outside the
// lock, matching every other kill path in this file.
func (m *agentTerminalManager) killTerminalSession(sessionID string, err error, writeJSON agentTerminalWriter) {
	if !m.claimTerminalKill(sessionID) {
		return
	}
	_ = writeJSON(agentTerminalErrorPayload(sessionID, err))
	if session := m.get(sessionID); session != nil {
		session.kill()
	}
}

func (m *agentTerminalManager) copyTerminalOutput(sessionID string, reader io.Reader, writeJSON agentTerminalWriter) {
	enc := newTerminalOutputEncoder()
	buf := make([]byte, 4096)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			// One locked evaluation covers the rate window AND the quota
			// challenge state machine. Rate wins (spec §5.3: a flood is not
			// redeemable by an ack), so on a rate trip the quota action is
			// dropped without being performed.
			rateTripped, action := m.recordTerminalOutput(sessionID, n)
			if rateTripped {
				// Rate-only reason: cumulative volume is no longer a blind
				// kill — it is governed by the quota challenge machine.
				m.killTerminalSession(sessionID, fmt.Errorf(
					"terminal output flood limit exceeded (max %d bytes per %s)",
					agentTerminalOutputRateBytes, agentTerminalOutputRateWindow), writeJSON)
				return
			}
			switch action.kind {
			case quotaActionIssue:
				// A challenge never blocks the stream (spec §5.2 rule 4):
				// best-effort control-plane frame — not ringed, not held by
				// the output gate — and the bytes below still flow to
				// ring+live. A failed send does not roll the state machine
				// back: output keeps accumulating and converges at the kill
				// point.
				_ = writeJSON(map[string]interface{}{
					"type":          models.AgentEventTerminalQuotaChallengeRequired,
					"session_id":    sessionID,
					"seq":           action.seq,
					"used_bytes":    action.usedBytes,
					"kill_at_bytes": action.killAtBytes,
					"max_bytes":     action.maxBytes,
				})
			case quotaActionKillUnanswered:
				m.killTerminalSession(sessionID, fmt.Errorf(
					"quota_unanswered: output quota exhausted (unanswered checkpoint %d bytes) — for long-running noisy commands use: <cmd> > log 2>&1",
					action.killAtBytes), writeJSON)
				return
			case quotaActionKillHardCap:
				m.killTerminalSession(sessionID, fmt.Errorf(
					"quota_hard_cap: output quota exhausted (hard cap %d bytes) — for long-running noisy commands use: <cmd> > log 2>&1",
					action.killAtBytes), writeJSON)
				return
			case quotaActionKillDenied:
				// record never reports denied (only resolveQuota does); kept
				// so a future meter change cannot silently fall through.
				m.killTerminalSession(sessionID, errTerminalQuotaDenied, writeJSON)
				return
			}
			if chunk := enc.push(buf[:n]); len(chunk) > 0 {
				frame := map[string]interface{}{
					"type":       models.AgentEventTerminalOutput,
					"session_id": sessionID,
					"encoding":   "text",
					"data":       string(chunk),
				}
				// Dual write: the ring is the authoritative copy of the output
				// stream, so a dead WebSocket no longer loses those bytes — the
				// next attach replays them from the ring. The gate must cover
				// push AND the live frame together (exactly what sendReplay
				// holds across snapshot+send): a chunk then lands either fully
				// in the replay snapshot or fully in the live stream, never in
				// both (seam duplication) and never in neither (seam gap).
				// Lock order: m.mu is taken and released inside m.get BEFORE
				// outputGate — never the reverse, never nested.
				if session := m.get(sessionID); session != nil && session.ring != nil {
					session.outputGate.Lock()
					session.ring.push(chunk)
					liveWriteStart := time.Now()
					_ = writeJSON(frame)
					// The shared connection writer (writeMu, 10s deadline) is
					// where AI streaming / heartbeats stall terminal echo —
					// this wait is the agent-side half of the story.
					if d := time.Since(liveWriteStart); d > agentTerminalSlowWriteLogThreshold {
						logger.Warn(fmt.Sprintf("[AGENT-BOOT] terminal_output slow_writer wait_ms=%d bytes=%d", d.Milliseconds(), len(chunk)))
					}
					session.outputGate.Unlock()
				} else {
					// Session already reaped (or ring-less): keep the legacy
					// best-effort live write.
					_ = writeJSON(frame)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (m *agentTerminalManager) watchTerminalIdle(sessionID string, token *struct{}, writeJSON agentTerminalWriter) {
	ticker := time.NewTicker(agentTerminalIdleWatchInterval.Load())
	defer ticker.Stop()
	for range ticker.C {
		m.mu.Lock()
		session := m.sessions[sessionID]
		if session == nil || session.token != token {
			m.mu.Unlock()
			return
		}
		reason := terminalIdleReapReason(session)
		m.mu.Unlock()
		if reason == "" {
			continue
		}
		_ = writeJSON(agentTerminalErrorPayload(sessionID, errors.New(reason)))
		// The reap was decided but not yet executed. Re-verify under the lock
		// immediately before killing: a concurrent attachLive re-arms the idle
		// clocks under m.mu too, and must be able to retract a committed kill
		// — never execute a stale reap against a shell the user just attached
		// to. (The error frame may already be out in that case; it is harmless
		// next to the fresh terminal.created it is racing, and the next tick
		// sees a re-armed session.) Killing stays outside the lock, matching
		// every other kill path in this file.
		m.mu.Lock()
		session = m.sessions[sessionID]
		retracted := session == nil || session.token != token || terminalIdleReapReason(session) == ""
		m.mu.Unlock()
		if retracted {
			continue
		}
		session.kill()
		return
	}
}

func (m *agentTerminalManager) waitTerminal(sessionID string, token *struct{}, writeJSON agentTerminalWriter) {
	session := m.get(sessionID)
	if session == nil || session.waiter == nil {
		return
	}
	exitCode, err := session.waiter()

	m.mu.Lock()
	current := m.sessions[sessionID]
	active := current != nil && current.token == token
	if active {
		delete(m.sessions, sessionID)
		// A naturally exited session becomes a tombstone so a later attach can
		// still replay its final scrollback.
		m.tombstoneSessionLocked(sessionID, session, exitCode)
	}
	m.mu.Unlock()
	if !active {
		return
	}
	if session.closer != nil {
		_ = session.closer()
	}

	if err == nil {
		_ = writeJSON(map[string]interface{}{
			"type":       models.AgentEventTerminalExit,
			"session_id": sessionID,
			"exit_code":  exitCode,
		})
		return
	}

	_ = writeJSON(agentTerminalErrorPayload(sessionID, err))
}

func (s *agentTerminalSession) kill() {
	if s == nil {
		return
	}
	if s.killer != nil {
		_ = s.killer()
	}
	if s.input != nil {
		_ = s.input.Close()
	}
}

// startAgentTerminalProcess starts a shell for a terminal session. It prefers a
// real PTY (platform-specific startAgentPTY) and falls back to plain pipes when
// the platform has no PTY support, so terminals work everywhere.
func startAgentTerminalProcess(sessionID string, shell string, cwd string, rows int, cols int) (*agentTerminalSession, []io.Reader, error) {
	if handle, err := startAgentPTY(shell, cwd, rows, cols); err == nil {
		return newAgentTerminalSession(sessionID, shell, cwd, handle, true, rows, cols), handle.readers, nil
	} else if !errors.Is(err, errPTYUnsupported) {
		return nil, nil, err
	}

	handle, err := startAgentTerminalPipes(shell, cwd)
	if err != nil {
		return nil, nil, err
	}
	return newAgentTerminalSession(sessionID, shell, cwd, handle, false, rows, cols), handle.readers, nil
}

func newAgentTerminalSession(id string, shell string, cwd string, handle *agentTerminalHandle, isPTY bool, rows int, cols int) *agentTerminalSession {
	now := time.Now()
	return &agentTerminalSession{
		id:           id,
		shell:        shell,
		cwd:          cwd,
		input:        handle.input,
		isPTY:        isPTY,
		resizer:      handle.resizer,
		waiter:       handle.wait,
		killer:       handle.kill,
		closer:       handle.close,
		meter:        newTerminalSessionMeter(),
		token:        new(struct{}),
		startedAt:    now,
		lastActiveAt: now,
		// A session is born attached with a full input-idle budget: a detached
		// session that never saw input is still reaped only after
		// agentTerminalDetachedIdle from creation.
		lastInputAt: now,
		rows:        rows,
		cols:        cols,
		ring:        newTerminalRingBuffer(agentTerminalRingDefaultBytes),
	}
}

// startAgentTerminalPipes is the shared, non-PTY fallback: it runs the shell
// with piped stdin/stdout/stderr. Resize is unsupported (resizer stays nil).
func startAgentTerminalPipes(shell string, cwd string) (*agentTerminalHandle, error) {
	cmd := newAgentShellCommand(shell, cwd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	return &agentTerminalHandle{
		input:   stdin,
		readers: []io.Reader{stdout, stderr},
		wait: func() (int, error) {
			if err := cmd.Wait(); err == nil {
				return 0, nil
			} else {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					return exitErr.ExitCode(), nil
				}
				return -1, err
			}
		},
		kill: func() error {
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return nil
		},
	}, nil
}

func newAgentShellCommand(shell string, cwd string) *exec.Cmd {
	cmd := exec.Command(shell)
	cmd.Dir = cwd
	cmd.Env = agentTerminalEnv(shell)
	return cmd
}

// outputMeter bounds streamed output volume with a sliding time window. It is
// shared by terminal sessions and AI runs so both apply the same flood policy:
// stop runaway bursts quickly (e.g. `yes`, `cat /dev/urandom`, or an AI dumping
// megabytes per second) while letting continuous-but-slow streams run
// indefinitely. Cumulative volume is handled differently per consumer: terminal
// meters attach a quota challenge state machine (quota field, spec §5.2) and
// add is a pure rate gate for them; quota-less meters (the AI output limiter)
// keep the direct capMax lifetime backstop in add.
type outputMeter struct {
	window  time.Duration
	rateMax int
	capMax  int64

	// quota is the terminal quota challenge state machine, attached at
	// construction (newTerminalOutputMeter). nil means no quota machine — add
	// then keeps the legacy lifetime-cap backstop above.
	quota *outputQuota

	mu      sync.Mutex
	samples []outputSample
	total   int64
}

type outputSample struct {
	at    time.Time
	bytes int
}

func newOutputMeter(window time.Duration, rateMax int, capMax int64) *outputMeter {
	return &outputMeter{
		window:  window,
		rateMax: rateMax,
		capMax:  capMax,
	}
}

// add records n bytes emitted at now and reports whether the session should be
// killed because the sustained rate over the window was exceeded (or, for
// quota-less meters only, the lifetime cap). Terminal output flows through
// record instead, which folds this evaluation and the quota state machine into
// one locked call.
func (m *outputMeter) add(n int, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addLocked(n, now)
}

// addLocked is add without locking. The caller must hold m.mu.
func (m *outputMeter) addLocked(n int, now time.Time) bool {
	cutoff := now.Add(-m.window)
	drop := 0
	for drop < len(m.samples) && m.samples[drop].at.Before(cutoff) {
		drop++
	}
	if drop > 0 {
		m.samples = m.samples[drop:]
	}
	m.samples = append(m.samples, outputSample{at: now, bytes: n})
	m.total += int64(n)

	// Rate is evaluated first and cannot be redeemed by an ack (spec §5.3): an
	// instantaneous flood kills the session no matter where the quota state
	// machine stands.
	if m.rateMax > 0 {
		recent := 0
		for _, s := range m.samples {
			recent += s.bytes
		}
		if recent > m.rateMax {
			return true
		}
	}
	// The lifetime cap backstop stays only for meters without a quota state
	// machine (the AI output limiter). Terminal meters delegate cumulative
	// volume to the quota machine (record), whose maxBytes hard cap replaces
	// this blind kill (spec §5.1/§5.2).
	if m.quota == nil && m.capMax > 0 && m.total > m.capMax {
		return true
	}
	return false
}

// quotaPolicy carries the tunables of the terminal output quota challenge
// state machine (spec §3; the agentTerminalQuota* package vars in
// agent_execution_guard.go). checkpointBytes and minInterval must be positive;
// maxBytes == 0 is the documented off switch that disables the whole
// mechanism. Production values come from envMiB / resolveEnvDuration, which
// guarantee those invariants; tests inject shrunk values through this
// constructor instead of rewriting the package vars.
type quotaPolicy struct {
	checkpointBytes int64
	maxBytes        int64
	minInterval     time.Duration
}

func newQuotaPolicy(checkpointBytes, maxBytes int64, minInterval time.Duration) quotaPolicy {
	return quotaPolicy{
		checkpointBytes: checkpointBytes,
		maxBytes:        maxBytes,
		minInterval:     minInterval,
	}
}

// outputQuota is the per-session runtime state of the quota challenge machine
// (spec §5.1). It lives inside the meter so both share one lock and one
// total. All transitions are evaluated on the byte-arrival path (record)
// — there is no timer.
type outputQuota struct {
	// policy
	checkpointBytes int64         // challenge issue interval, in bytes
	maxBytes        int64         // hard cap; 0 = whole mechanism disabled
	minInterval     time.Duration // min spacing between issues (dual gate)

	// runtime state
	nextChallengeBytes int64     // next byte total at which a challenge is due; advances by checkpointBytes at each issue
	lastChallengeAt    time.Time // last issue time; zero value = never issued (any now passes the interval gate)
	pending            bool      // a challenge is awaiting a verdict
	seq                uint64    // challenge sequence number, monotonic per session
}

// quotaAction kinds. The empty kind means "no action — output keeps
// streaming": a challenge never blocks the stream, only a kill point stops it.
const (
	quotaActionIssue          = "issue"           // emit terminal.quota.challenge_required
	quotaActionKillUnanswered = "kill_unanswered" // pending challenge, output reached kill_at_bytes
	quotaActionKillHardCap    = "kill_hard_cap"   // cumulative output reached max_bytes regardless of pending
	quotaActionKillDenied     = "kill_denied"     // human rejected the challenge
)

// errTerminalQuotaDenied is the kill reason for a human-rejected challenge
// (spec §5.2 rule 5). The reason prefixes — quota_unanswered / quota_denied /
// quota_hard_cap — are a cross-repo contract: the phone humanizes terminal
// errors by matching the "quota_" prefix, so they must stay verbatim.
var errTerminalQuotaDenied = errors.New("quota_denied: output quota challenge denied by user")

// quotaAction is the verdict of one quota evaluation. The caller (terminal
// output copy loop) performs the kill / emits the challenge; the meter only
// reports.
type quotaAction struct {
	kind        string
	seq         uint64
	usedBytes   int64
	killAtBytes int64 // for issue: where an unanswered kill will fire; for byte-triggered kills: the threshold that fired
	maxBytes    int64 // carried on issue for the challenge frame's max_bytes (spec §6.1); NOT a kill point — distinct from killAtBytes
}

// newTerminalOutputMeter builds the terminal flavor of the meter: a pure rate
// gate plus the quota challenge state machine. capMax does not apply here —
// cumulative volume is governed by the quota machine, whose maxBytes hard cap
// replaces the old blind lifetime kill (spec §5.1/§5.2).
func newTerminalOutputMeter(window time.Duration, rateMax int, policy quotaPolicy) *outputMeter {
	return &outputMeter{
		window:  window,
		rateMax: rateMax,
		quota: &outputQuota{
			checkpointBytes:    policy.checkpointBytes,
			maxBytes:           policy.maxBytes,
			minInterval:        policy.minInterval,
			nextChallengeBytes: policy.checkpointBytes,
		},
	}
}

// newTerminalSessionMeter wires the env-tunable quota knobs (package vars in
// agent_execution_guard.go) into a production terminal meter.
func newTerminalSessionMeter() *outputMeter {
	return newTerminalOutputMeter(agentTerminalOutputRateWindow, agentTerminalOutputRateBytes,
		newQuotaPolicy(agentTerminalQuotaCheckpointBytes, agentTerminalQuotaMaxBytes, agentTerminalQuotaMinInterval))
}

// record is the terminal output path: in one pass under the meter's own lock
// it accumulates the chunk, evaluates the rate window, and evaluates the quota
// challenge state machine (spec §5.2), returning (rateTripped, action). The
// copy loop (B4) kills for the rate trip first and only processes the action
// otherwise — that ordering contract is guaranteed by the single-call
// structure rather than by documentation, and no interleaving can slip between
// the two evaluations. The quota evaluation itself ignores the rate verdict:
// when both fire, the caller kills for the rate (unredeemable, spec §5.3) and
// drops the action; the state machine may have advanced, which is harmless on
// a session that is about to die. On a quota-less meter (none is wired that
// way today) the second result is always the zero action.
//
// B4 wiring notes:
//   - A denied verdict (terminal.quota.resolved → resolveQuota → kill_denied)
//     can land between this call and the kill the caller then performs; the
//     copy loop must not emit a duplicate kill frame for a session it is
//     already killing.
//   - The terminal.quota.resolved handler goes m.get()-then-act (fetch the
//     session, then act on it): never acquire the manager mutex while holding
//     meter.mu.
func (m *outputMeter) record(n int, now time.Time) (bool, quotaAction) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addLocked(n, now), m.consumeQuotaLocked(now)
}

// consumeQuotaLocked evaluates the quota challenge state machine against the
// accumulated total (spec §5.2). The caller must hold m.mu.
//
// Transitions, in evaluation order (spec §5.2):
//
//  1. maxBytes == 0 → the quota mechanism is disabled entirely: never
//     challenge, never kill (pure rate gate).
//  2. total >= maxBytes → kill_hard_cap, regardless of pending state.
//  3. pending && total >= nextChallengeBytes → kill_unanswered; the kill point
//     is the checkpoint beyond the challenge point (kill_at_bytes), NOT
//     maxBytes — the two are different thresholds.
//  4. !pending && total >= nextChallengeBytes && now-lastChallengeAt >=
//     minInterval → issue: seq++, nextChallengeBytes += checkpointBytes,
//     lastChallengeAt = now, pending = true. A challenge does NOT block
//     output — the stream keeps going; only a kill point stops it. The action
//     carries maxBytes so the caller can fill the challenge frame's max_bytes
//     (spec §6.1) from the same locked evaluation.
//  5. otherwise no action.
func (m *outputMeter) consumeQuotaLocked(now time.Time) quotaAction {
	q := m.quota
	if q == nil || q.maxBytes == 0 {
		return quotaAction{}
	}
	if m.total >= q.maxBytes {
		return quotaAction{kind: quotaActionKillHardCap, seq: q.seq, usedBytes: m.total, killAtBytes: q.maxBytes}
	}
	if q.pending && m.total >= q.nextChallengeBytes {
		return quotaAction{kind: quotaActionKillUnanswered, seq: q.seq, usedBytes: m.total, killAtBytes: q.nextChallengeBytes}
	}
	if !q.pending && m.total >= q.nextChallengeBytes && now.Sub(q.lastChallengeAt) >= q.minInterval {
		q.seq++
		q.nextChallengeBytes += q.checkpointBytes
		q.lastChallengeAt = now
		q.pending = true
		return quotaAction{kind: quotaActionIssue, seq: q.seq, usedBytes: m.total, killAtBytes: q.nextChallengeBytes, maxBytes: q.maxBytes}
	}
	return quotaAction{}
}

// resolveQuota applies a terminal.quota.resolved verdict (spec §5.2 rule 5).
// A seq that does not match the pending challenge (an expired challenge) is
// ignored — state unchanged — as is any resolution while nothing is pending.
// granted only clears pending: nextChallengeBytes advanced at issue time and
// grant does not move it. denied reports kill_denied; the caller performs the
// kill.
func (m *outputMeter) resolveQuota(seq uint64, granted bool) quotaAction {
	m.mu.Lock()
	defer m.mu.Unlock()

	q := m.quota
	if q == nil || !q.pending || seq != q.seq {
		return quotaAction{}
	}
	if !granted {
		return quotaAction{kind: quotaActionKillDenied, seq: seq, usedBytes: m.total}
	}
	q.pending = false
	return quotaAction{}
}

// terminalOutputEncoder buffers an incomplete trailing UTF-8 sequence so that
// multi-byte runes split across PTY reads are not split across WebSocket frames
// (json.Marshal would otherwise corrupt them into U+FFFD). Genuinely invalid
// bytes are emitted as-is.
type terminalOutputEncoder struct {
	carry []byte
}

func newTerminalOutputEncoder() *terminalOutputEncoder {
	return &terminalOutputEncoder{}
}

// push consumes incoming bytes and returns a chunk that ends on a complete UTF-8
// rune boundary. Any incomplete trailing sequence is held until the next push.
func (e *terminalOutputEncoder) push(in []byte) []byte {
	var merged []byte
	if len(e.carry) > 0 {
		merged = make([]byte, 0, len(e.carry)+len(in))
		merged = append(merged, e.carry...)
		merged = append(merged, in...)
		e.carry = nil
	} else {
		merged = in
	}

	safe := utf8SafePrefix(merged)
	if safe < len(merged) {
		tail := merged[safe:]
		e.carry = make([]byte, len(tail))
		copy(e.carry, tail)
	}
	if safe == 0 {
		return nil
	}
	return merged[:safe]
}

// utf8SafePrefix returns the length of the longest prefix of b that does not end
// inside an incomplete multi-byte UTF-8 sequence. Invalid bytes are kept (they
// will become U+FFFD on marshal) and only a genuinely truncated tail is excluded.
func utf8SafePrefix(b []byte) int {
	i := 0
	for i < len(b) {
		if !utf8.FullRune(b[i:]) {
			return i
		}
		if r, size := utf8.DecodeRune(b[i:]); r == utf8.RuneError {
			i++ // invalid start byte: keep it, advance one
		} else {
			i += size
		}
	}
	return i
}

func normalizeTerminalDimension(value int, fallback int) int {
	if value <= 0 {
		value = fallback
	}
	if value < 2 {
		return 2
	}
	if value > 500 {
		return 500
	}
	return value
}

func agentTerminalErrorPayload(sessionID string, err error) map[string]interface{} {
	message := "terminal error"
	if err != nil {
		message = err.Error()
	}
	return map[string]interface{}{
		"type":       models.AgentEventTerminalError,
		"session_id": sessionID,
		"error":      message,
	}
}

func resolveAgentTerminalCWD(raw string) (string, error) {
	return resolveAgentCWDFallbackHome(raw, "working directory")
}

func defaultAgentShell() string {
	if runtime.GOOS == "windows" {
		if shell := strings.TrimSpace(os.Getenv("ComSpec")); shell != "" {
			return shell
		}
		if path, err := exec.LookPath("powershell.exe"); err == nil {
			return path
		}
		return "cmd.exe"
	}

	if shell := strings.TrimSpace(os.Getenv("SHELL")); shell != "" {
		if strings.HasPrefix(shell, string(os.PathSeparator)) {
			if _, err := os.Stat(shell); err == nil {
				return shell
			}
		} else if path, err := exec.LookPath(shell); err == nil {
			return path
		}
	}
	for _, candidate := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "sh"
}

func agentNativePTYSupported() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd", "dragonfly", "netbsd", "openbsd", "solaris", "zos":
		return true
	default:
		return false
	}
}

func agentTerminalEnv(shell string) []string {
	env := os.Environ()
	env = append(env, "TERM=xterm-256color")
	if shell != "" {
		env = append(env, "SHELL="+shell)
	}
	if home := agentHome(); home != "" {
		env = append(env, "HOME="+home)
	}
	// Windows 上合并注册表最新用户 PATH(agent 快照滞后于后装的 CLI)，其余平台原样返回。
	return augmentEnvWithWindowsUserPath(env)
}

func remoteString(msg map[string]interface{}, key string) string {
	value, ok := msg[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return fmt.Sprint(v)
	}
}

func remoteInt(msg map[string]interface{}, key string, fallback int) int {
	value, ok := msg[key]
	if !ok || value == nil {
		return fallback
	}
	switch v := value.(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return parsed
		}
	}
	return fallback
}
