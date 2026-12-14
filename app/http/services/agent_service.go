package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/app/tunnel"
	"aliang.one/nursorgate/common/cache"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/common/version"
	"aliang.one/nursorgate/internal/runtimepath"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
	"aliang.one/nursorgate/processor/egress"
	"github.com/google/shlex"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/sync/singleflight"
)

const (
	agentStatusDisabled = "disabled"
	agentStatusEnabled  = "enabled"

	agentStateFilename     = "agent_state.json"
	agentIdentityFilename  = "device_identity.json"
	agentDefaultLaunchMode = "external_terminal"
	agentHTTPTimeout       = 8 * time.Second
	agentAuthSyncTimeout   = 20 * time.Second
	agentLogoutTimeout     = 2 * time.Second
	agentStatusSyncPath    = "/api/agent/status"
	AgentRuntimeEnv        = "ALIANG_USER_AGENT_RUNTIME"
	// CoreProcessEnv 由 cmd core 入口（runCoreWithContext）显式置 1 标记
	// 「本进程是 core 守护形态（SCM 服务 / macOS root daemon）」。核心用途
	// 是把 ensureAgentAfterAuth 的「core 永不 spawn user agent」守卫从
	// os.Geteuid()==0（Windows 恒 -1，守卫失效，LocalSystem core 会在登录
	// 事件后 spawn root 身份 agent 与用户 agent 抢 56433/flock 互杀，
	// 2026-11-27 客户案定案）迁到跨平台可靠的进程角色判据。spawn agent
	// 时该标记被 userAgentEnv 剥离（blocked 名单），不会漏进子进程。
	CoreProcessEnv = "ALIANG_CORE_PROCESS"
	// SessionOwnerAddrEnv 由 owner 进程在 spawn agent 子进程时注入
	// （见 agentruntime.userAgentEnv），指向 owner dashboard 的基地址；
	// agent 凭据被远端拒绝时沿此地址通知 owner 触发恢复链。
	SessionOwnerAddrEnv = "ALIANG_SESSION_OWNER_ADDR"

	AgentForwardedAuthorizationHeader = "X-Aliang-User-Authorization"
	AgentForwardedUserKeyHeader       = "X-Aliang-User-Key"
	AgentUserKeyHeader                = "X-Aliang-User-Key"
)

const (
	agentAuthSyncRetryWindow = 45 * time.Second
	agentAuthSyncRetryMin    = 500 * time.Millisecond
	agentAuthSyncRetryMax    = 2 * time.Second
)

var (
	agentAuthSyncGroup   singleflight.Group
	agentAuthSyncStateMu sync.Mutex
	lastAgentSyncedAuth  string
	agentAuthSyncAttempt = RequestUserAgentSyncAfterAuth
	agentAuthSyncSleep   = time.Sleep
	// ensureFreshRegisterAuthHeaderForPush 是推送前的 token 新鲜度守卫（见
	// auth.EnsureFreshAccessTokenForPush）：owner 手里的 access token 已过期
	// 或临近过期时先刷新再推，杜绝把死 token 推给 agent → 注册 401 → sticky
	// 禁用的整条故障链。刷新失败必须中止推送（返回空 header + error），由
	// 既有重试循环稍后再试。变量形式便于测试注入。
	ensureFreshRegisterAuthHeaderForPush = auth.EnsureFreshAccessTokenForPush
	agentAuthRejectedHandler             = func() {
		auth.RecoverOrExpireLocalSession("user agent rejected forwarded authorization")
	}
)

var (
	sharedAgentServiceMu sync.Mutex
	sharedAgentService   *AgentService

	// localUserAgentBaseURL 是本进程所有 user-agent 出站请求的基地址。
	// 惰性求值：测试二进制要等包 init 之后才注册 testing 标志，init 期间判定
	// 会漏掉，必须在调用时判断（见 resolveLocalUserAgentBaseURL）。
	localUserAgentBaseURL = func() string { return resolveLocalUserAgentBaseURL(runningUnderGoTest()) }

	// sessionOwnerAddrOverride 显式覆盖的 owner dashboard 基地址。管理面板
	// 端口回退（默认端口被占用改听随机端口）时由 http server 回灌真实监听
	// 地址（见 http/server.go，手法同 SetAgentAIApprovalHookBaseURL）；
	// agentruntime.ownerBaseURL 以其为最高优先级，保证注入 agent 子进程的
	// ALIANG_SESSION_OWNER_ADDR 指向实际可通知的地址。
	sessionOwnerAddrOverrideMu sync.RWMutex
	sessionOwnerAddrOverride   string
)

// SetSessionOwnerAddrOverride 设置（传空串即清除）owner dashboard 基地址的
// 显式覆盖值。接受完整 URL 形式（http://host:port），仅做空白与尾部斜杠
// 规整，不重组合 scheme。
func SetSessionOwnerAddrOverride(raw string) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	sessionOwnerAddrOverrideMu.Lock()
	sessionOwnerAddrOverride = raw
	sessionOwnerAddrOverrideMu.Unlock()
}

// SessionOwnerAddrOverride 返回显式覆盖的 owner dashboard 基地址；空串表示
// 未设置，调用方（agentruntime.ownerBaseURL）应继续回退到部署级 env 与
// 默认监听地址。
func SessionOwnerAddrOverride() string {
	sessionOwnerAddrOverrideMu.RLock()
	defer sessionOwnerAddrOverrideMu.RUnlock()
	return sessionOwnerAddrOverride
}

// DefaultSessionOwnerAddr 返回 session owner dashboard 的默认基地址（跟随
// --host 配置的管理监听地址，默认 127.0.0.1:56431）。owner 进程注入
// （agentruntime.ownerBaseURL 的默认分支）与 agent 进程自身兜底
// （cmd.ensureUserAgentEnvironment，为无 manager spawn 的手动 `aliang agent`
// 形态补 ALIANG_SESSION_OWNER_ADDR）共用本函数，保证两端对"默认情况下
// owner 在哪"的答案一致。
func DefaultSessionOwnerAddr() string {
	return "http://" + config.ManagementListenAddr()
}

type agentState struct {
	Enabled         bool                `json:"enabled"`
	Device          *models.AgentDevice `json:"device,omitempty"`
	DeviceID        string              `json:"device_id,omitempty"`
	RegisteredUser  string              `json:"registered_user,omitempty"`
	Registered      bool                `json:"registered"`
	RemoteConnected bool                `json:"remote_connected"`
	LastSyncAt      string              `json:"last_sync_at,omitempty"`
	LastSyncStatus  string              `json:"last_sync_status,omitempty"`
	LastSyncMessage string              `json:"last_sync_message,omitempty"`

	// PendingRebindUser 非空表示:检测到登录身份与本机已绑定账号不一致,但换绑
	// 被搁置等属主确认(NET-01 验收②:非本机属主的账号在仪表盘登录后不能把
	// 设备换绑走)。值是「想换绑到的账号」的 user key。
	PendingRebindUser string `json:"pending_rebind_user,omitempty"`
	// PendingRebindApproved 非零表示属主已在 /api/agent/confirm-rebind 放行了
	// PendingRebindUser 这次换绑。两阶段批准:批准只落标记、不改绑定——属主
	// 没有 pending 账号的 JWT,不能代为注册;切换在 pending 账号本人下次 sync
	// 时由 rebindGateLocked 消费批准完成(清标记→清注册→重注册)。
	PendingRebindApproved bool `json:"pending_rebind_approved,omitempty"`

	// LastBoundUser 是本机最后一次成功绑定的账号 key,登出时**不清空**
	// (RegisteredUser 会被清)。登出会向服务端发 devices/release 解绑,属主
	// 主动放弃了绑定,所以登出后登录另一账号按新绑定放行——闸不以它为参照。
	// 它只服务展示(Status().LastBoundUser,「本机上次绑定 X」)和排障。
	LastBoundUser string `json:"last_bound_user,omitempty"`

	// ScanDirectories 限制上传到云端的扫描范围：开启后只有这些目录下的
	// 项目和会话才会被扫描并上传。空或 ScanDirectoriesEnabled=false 表示不过滤。
	ScanDirectories        []string `json:"scan_directories,omitempty"`
	ScanDirectoriesEnabled bool     `json:"scan_directories_enabled,omitempty"`

	// RemoteAssistEnabled 远程协助总开关(spec 2026-11-26-remote-assist-design §7.1)。
	// 零值纪律(§14 坑 6):键缺席=false,装机即无此功能——不进任何缺省 true
	// 分支。挂 agentState 顶层而非 models.AgentDevice:Device 会被注册/同步
	// 的服务端回显整体替换(webTerminal 同坑,见 agent_web_terminal.go 头注),
	// 平台侧未识别该键前 Device 内放置会被每次 sync 冲回 false。
	RemoteAssistEnabled bool `json:"remote_assist_enabled"`
}

type AgentService struct {
	// mu 锁纪律(2026-11-22 生产死锁定案,2026-11-20 同族二次):非重入锁,
	// 持锁区内禁止调用任何会取 s.mu 的函数——包括表面无害的取值助手。
	// 安全取锁助手( TryLock+快照,锁忙退化读):currentAgentDeviceIDForChannel
	// Notify / currentAgentDeviceIDForNotify / Status(锁忙降级返回 statusSnapshot)。
	// 401 通知链 NotifyOwnerAuthRejectedForChannel 禁止在持锁区触发(见
	// callAgentServerWithAuthorization 与「MUST run without s.mu held」注释);
	// 新增强制回填 statusSnapshot 的写点:Status() 成功路径 + enable/disable
	// 锁内出迫。新增持锁区调用前先核对本清单——当天事故即「register 持锁→
	// 401 分支→通知链→二次加锁」一条隐藏调用链焊死整把锁。
	mu                    sync.Mutex
	state                 agentState
	identity              *agentDeviceIdentity
	policyByPath          map[string]*ApprovalPolicy
	policyLastCheckAtPath map[string]time.Time
	client                *http.Client
	terminal              *agentTerminalManager
	webTerminal           *webTerminalVault
	assist                *remoteAssistManager
	ai                    *agentAIManager
	progress              agentProgressTransport
	operations            agentOperationMirror
	tunnel                *tunnel.Manager
	// Forwarded user credentials are process-local only. The session owner sends
	// them through /api/agent/sync after login/restore/refresh; the agent never
	// reads or rotates the persisted refresh token.
	forwardedUserAuthorization atomic.Value // 存 string;owner 推送写、通道 401 重试读——两侧分别持不同锁,字符串快照用原子值避免跨锁读(2026-11-20 死锁定案:register 路径持 s.mu 走 callAgentServer,401 分支若再取 s.mu 即自锁死)
	forwardedUserKey           string
	// deviceIDSnapshot 是 state.DeviceID 的原子快照:currentAgentDeviceIDFor
	// ChannelNotify 在锁被占用时退化读它(2026-11-22 死锁定案:401 通知链会在
	// 持锁区调用设备号读取,TryLock 失败必须以快照保真,绝不二次加锁)。
	deviceIDSnapshot atomic.Value // 存 string
	// statusSnapshot 是最近一次完整 Status() 结果:锁忙降级路径退回它,仪表盘
	// 轮询在 sync/register 长持锁窗口内不再无限排队(2026-11-22 死锁善后)。
	statusSnapshot atomic.Value // 存 models.AgentStatusResponse

	// releaseMu guards lastReleasedAuthHash — the fire-once guard for the
	// logout device-release POST (logout reaches disableWithReasonMessage
	// twice per logout: once via the forwarded session event, once via the
	// explicit /api/agent/disable?reason=logout retry).
	releaseMu            sync.Mutex
	lastReleasedAuthHash string

	wsMu         sync.Mutex
	wsConnected  bool
	wsConnecting bool
	wsConn       *websocket.Conn

	// sessionRefreshSig is signalled (non-blocking) after a successful token
	// refresh; the remote-agent session loop drains it and pushes the current
	// access_token to PhoneServer as agent.session.refresh so the server's
	// recorded userTokenExp stays current. All WS writes stay within the loop.
	sessionRefreshSig chan struct{}

	// bootSessionEventSeen records whether the session owner has forwarded any
	// authority transition since this process started. The boot reconnect
	// fallback (ScheduleBootReconnectFallback) stands down once it is set —
	// the owner is driving the connection lifecycle.
	bootSessionEventSeen atomic.Bool

	// remoteHello gates change-driven full hellos (see agent_vibe_hello_gate.go):
	// 2026-10-29 生产实锤 digest 风暴(3367 hello/天,2496 次因 vibe_digest_change)
	// 把 server 端 ai_messages 写路径拖入死锁。变更推送改为 ≥30s 合批;状态挂
	// 服务级以跨重连存活,sendAgentHello 单一咽喉刷新基线。
	remoteHello agentRemoteHelloGate

	// helloDelta 驱动 hello 增量协议(sync_mode full/delta/heartbeat,见
	// agent_hello_delta.go):段指纹+会话哈希基线+自愈计数,跨重连存活;
	// connect/server_requested 锚点在 plan() 内强制全量并经 commit 重建基线。
	helloDelta agentHelloDeltaState

	// remoteWriter holds the live remote-connection writer. AI (and terminal)
	// events are emitted through currentRemoteWriter() rather than a closure
	// captured at message-arrival time, so a reconnect reattaches in-flight AI
	// runs to the new socket instead of streaming into a dead one.
	remoteWriter atomic.Pointer[agentTerminalWriter]

	// registrationGate aligns "the writer is publishable" with "the server has
	// registered this connection". runRemoteAgentSession arms the gate (closes
	// it) before publishing the writer and opens it when the server ACKs via
	// agent.registered. Until it opens, the published writer blocks (bounded by
	// agentRemoteRegistrationWait) so business messages — critically
	// ai.approval.request from an in-flight AI turn — can never reach a
	// not-yet-registered socket. That race was the root cause of vibecoding
	// getting stuck on "thinking": the approval was flushed right after the
	// writer was published but before agent.hello was processed, silently
	// rejected with agent_not_registered, and the waiter then blocked for up to
	// ALIANG_AI_APPROVAL_TIMEOUT (24h) while heartbeats kept the session
	// looking alive.
	registrationGate chan struct{}
	regMu            sync.Mutex
}

// agentUserAuthRejectedError signals that the agent server rejected the user's
// JWT. Every remote Agent API uses this same authorization contract.
type agentUserAuthRejectedError struct {
	status int
	body   string
}

func (e agentUserAuthRejectedError) Error() string {
	return fmt.Sprintf("agent server returned %d: %s", e.status, e.body)
}

// agentServerStatusError 是 agent server 返回非 2xx（且非带凭据的 401）时的
// 类型化错误。Error() 文本必须与历史 fmt.Errorf 逐字节一致——
// isDeviceIDAlreadyBoundError 与 isRetryableAgentAuthSyncError 依赖该文本做
// 嗅探，不得改动。携带状态码供 classifyRegisterFailure 区分瞬态与致命。
type agentServerStatusError struct {
	status int
	body   string
}

func (e agentServerStatusError) Error() string {
	return fmt.Sprintf("agent server returned %d: %s", e.status, e.body)
}

func GetSharedAgentService() *AgentService {
	sharedAgentServiceMu.Lock()
	defer sharedAgentServiceMu.Unlock()
	if sharedAgentService == nil {
		sharedAgentService = NewAgentService()
	}
	return sharedAgentService
}

// Shutdown 在 agent 进程退出前收口本进程托管的一切:AI 会话(含其派生的
// CLI 子进程)与终端 PTY。
//
// RUN-03:agent 退出后不得留下仍会修改文件的旧回合进程。此前 StopLocalServer
// 只做 HTTP shutdown + 停 usage/keepalive,从不调 closeAll——run 的 ctx 不被
// cancel,newBackgroundCommandContext 的进程组组杀就不会触发,claude/codex
// 子进程成为孤儿继续跑、继续写工作区。
//
// 终端 closeAll 刻意不等价于「断线」:transient WS 断线必须保留终端
// (见 remoteLoopExitCleanup),但进程退出是真关停。
//
// 幂等:重复调用时两个 map 已空,直接返回。
func (s *AgentService) Shutdown() {
	if s == nil {
		return
	}
	// 远程协助终局(T4,审计 major:进程退出链不落终态/零上行/不收观看扇出
	// ——5s HTTP 排空窗内客户端/观看页仍渲染「协助进行中」)。排序在 ai 收口
	// 之前:EndAndSignal 上行经 currentRemoteWriter,此刻远端 WS 尚未拆除
	// (Shutdown 不触 forceDisconnectRemote),帧有真实送达机会;上行最长挂
	// agentRemoteRegistrationWait(5s,有界)。EndAndSignal→runPendingHooks→
	// assistOnEnded 自动联动:终态+PTY 关+观看端 assist.end(Task 7 契约);
	// 随后的 terminal.closeAll 幂等覆盖残漏。
	s.assistEndForProcessExit()
	if s.assist != nil {
		s.assist.DrainViewsForShutdown()
	}
	if s.ai != nil {
		s.ai.closeAllWithReason("agent_shutdown")
	}
	// 后台 shell 登记处收口（2026-11-28 后台 shell 批）：跨 run 存活的进程
	// 在进程退出时真关停（RUN-03 同语义：agent 退出不留仍在改工作区的进程；
	// run 的 closeAll 刻意不杀它们，见 agentcore/tools.go BackgroundShells 注释）。
	if s.ai != nil {
		s.ai.backgroundShellsCloseAll("agent_shutdown")
	}
	if s.terminal != nil {
		s.terminal.closeAll()
	}
}

func NewAgentService() *AgentService {
	// 多通道竞速(2026-11-21):进程级单飞;候选<2 空转(存量设备零变化)。
	config.StartAgentServerRacerOnce()
	s := &AgentService{
		// NET-02 优化 D:agent→服务端的 REST(register/roster/inventory/...)与
		// 平台自身流量同走出口委托门。此前是裸 http.Client,断公网时连 DNS 都
		// 解析不了(2026-12-04 真机:WS 经 B 连上了,roster 却 lookup 失败)。
		// 门关时 platformDialContext 等价 direct,零变化。
		client:            egress.PlatformClient(agentHTTPTimeout),
		terminal:          newAgentTerminalManager(),
		webTerminal:       newWebTerminalVault(),
		assist:            newRemoteAssistManager(time.Now),
		ai:                newAgentAIManager(),
		sessionRefreshSig: make(chan struct{}, 1),
	}
	s.tunnel = tunnel.NewManager(s.emitTunnelStatus)
	s.ai.service = s
	// 订阅快照构建离读循环(快赢 #5):生产连接上读 journal 不再卡住 WS 读循环。
	s.ai.enableSnapshotBuildOffLoop()
	// 网页终端保险箱(Task 5 接线):onLock 在构造期一次性注入(早于任何
	// 流量,评审指令),Lock/Reset/闲置回收联动 closeAll 活终端;回收循环
	// 恰在此启动一次(构造期不启,测试零 goroutine)。core 侧副本不刷新
	// (构造期陈旧镜像),状态读一律在 proxy 之后(runtime 角色)。
	s.webTerminal.onLock = func() { s.terminal.closeAll() }
	s.webTerminal.startSweep()
	// 远程协助 P1(Task 5):协助终端腿接线(approved 激活建 PTY/终态关
	// PTY+观看扇出收摊),构造期一次性注入——照 webTerminal.onLock 先例,早
	// 于任何流量;钩子是覆盖式设置无需幂等防。
	s.wireAssistTerminalLeg()
	s.ai.loadPendingTerminals()
	// 审批请求投递 journal 回灌(L1,2026-11-01):上次进程未确认送达的审批
	// 请求,注册成功后重放(服务端 intake 幂等)。
	s.ai.loadPendingApprovalRequests()
	s.ai.loadIdentityState()
	if err := s.loadState(); err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] state_load failed error=%v", err))
	} else {
		logger.Info(fmt.Sprintf("[AGENT-BOOT] state_load complete enabled=%t registered=%t has_device=%t agent_server=%s runtime=user_agent:%t",
			s.state.Enabled,
			s.state.Registered,
			s.state.Device != nil,
			currentAgentServerURL(),
			IsUserAgentRuntime(),
		))
	}
	if IsUserAgentRuntime() {
		// The persisted RemoteConnected=true from a previous process is NOT
		// live truth — this process has no connection yet. Report honestly
		// until a real connection (owner push or boot fallback) exists, and
		// arm the fallback so a quiet session owner cannot leave the device
		// offline forever.
		s.setRemoteConnectionState(false, "starting", "awaiting session owner sync")
		// DEBT-13:先对齐身份再 arm fallback——fallback 走 register,register
		// 用 state.DeviceID,顺序反了就会用错身份注册。
		_ = s.adoptCoreDeviceIDFromOwner()
		s.ScheduleBootReconnectFallback()
	}
	return s
}

func IsUserAgentRuntime() bool {
	return strings.TrimSpace(os.Getenv(AgentRuntimeEnv)) == "1"
}

// IsCoreProcess 报告本进程是否 core 守护形态（cmd core 入口置的进程内
// 标记；见 CoreProcessEnv 注释）。与 IsUserAgentRuntime 对称：一个标记
// runtime 子进程，一个标记 core 守护进程，用于 spawn/代理等角色分派。
func IsCoreProcess() bool {
	return strings.TrimSpace(os.Getenv(CoreProcessEnv)) == "1"
}

func UserAgentBaseURL() string {
	return "http://" + config.DefaultUserAgentAddr
}

func UserAgentOfflineStatus(err error) models.AgentStatusResponse {
	message := "User agent process is not running."
	if err != nil {
		message = message + " " + err.Error()
	}
	return models.AgentStatusResponse{
		Status:          "offline",
		Enabled:         false,
		Bound:           false,
		Registered:      false,
		RemoteConnected: false,
		BindingRequired: false,
		Platform:        runtime.GOOS,
		ProtocolVersion: models.AgentProtocolVersion,
		AgentServer:     currentAgentServerURL(),
		Runtime: &models.AgentRuntime{
			Online: false,
			Kind:   "user_agent",
			URL:    UserAgentBaseURL(),
		},
		Capabilities: agentCapabilities(),
		Tools:        []models.AgentTool{},
		History:      []models.AgentHistoryRoot{},
		Message:      message,
	}
}

func (s *AgentService) Status() models.AgentStatusResponse {
	if s.mu.TryLock() {
		resp := s.computeStatusLocked()
		// 快照回填(2026-11-22 死锁善后):锁忙降级路径的「最近一次已知状态」
		// 来源。resp 内指针字段(Runtime/Device/Tools/History)以只读共享——
		// 按值副本只做 JSON 序列化,无人改写。
		s.statusSnapshot.Store(resp)
		s.mu.Unlock()
		return resp
	}
	// 锁忙降级:sync/register 路径持锁最坏可达 ~50s,期间仪表盘 ~5s 节奏的
	// 轮询不再无限排队(2026-11-22 生产事故:「agent 状态拉不起来」形态),
	// 立即退回最近一次已知状态。
	if v, ok := s.statusSnapshot.Load().(models.AgentStatusResponse); ok {
		resp := v
		resp.Degraded = true
		resp.Message = "Agent 服务忙,返回最近一次已知状态(内部同步进行中)"
		return resp
	}
	return models.AgentStatusResponse{
		Degraded: true,
		Message:  "Agent 服务忙,暂无已知状态(启动后尚无成功状态采集)",
	}
}

// computeStatusLocked 组装完整状态响应(身份钉扎+状态+文案);调用方必须已持 s.mu。
func (s *AgentService) computeStatusLocked() models.AgentStatusResponse {
	s.ensureDeviceIdentityLocked()
	resp := s.statusLocked()

	status := resp.Status
	message := "Agent mode is disabled."
	if status == agentStatusEnabled {
		message = "Agent mode is enabled for this user device."
	} else if s.effectiveUserAuthorizationLocked("") == "" {
		message = "Log in before enabling Agent mode for this device."
	} else {
		message = "Agent mode can be enabled directly for this logged-in user."
	}
	resp.Message = message
	return resp
}

// VibeSessions returns the local AI coding sessions (Claude/Codex) as
// lightweight summaries, newest first. Transcript is stripped.
func (s *AgentService) VibeSessions() []models.AgentVibeSession {
	snapshot := agentSyncSnapshot{VibeSessions: summarizeAgentVibeSessions(collectAgentVibeSessions(nil))}
	if s == nil || s.ai == nil {
		return snapshot.VibeSessions
	}
	return overlayActiveAgentVibeSessions(snapshot, s.ai.vibeSessionsSnapshot(true), nil).VibeSessions
}

// RuntimeSessions returns process-local sessions that are actively executing.
// It intentionally excludes resident but idle AI conversations and terminal history.
func (s *AgentService) RuntimeSessions() models.AgentRuntimeSnapshot {
	snapshot := models.AgentRuntimeSnapshot{
		AIConversations: []models.AgentVibeSession{},
		Terminals:       []models.AgentTerminalRuntime{},
		CollectedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	if s == nil {
		return snapshot
	}
	if s.ai != nil {
		snapshot.AIConversations = s.ai.activeVibeSessionsSnapshot()
	}
	if s.terminal != nil {
		snapshot.Terminals = s.terminal.activeSessionsSnapshot()
	}
	return snapshot
}

// TerminalScrollback returns a snapshot of a terminal session's recent output
// for the dashboard read-only view. ok is false when no live session or
// history tombstone matches sessionID.
func (s *AgentService) TerminalScrollback(sessionID string, maxBytes int) (models.AgentTerminalScrollback, bool) {
	if s == nil || s.terminal == nil {
		return models.AgentTerminalScrollback{}, false
	}
	return s.terminal.scrollbackSnapshot(sessionID, maxBytes)
}

// VibeSessionDetail returns a single session's transcript page for the
// read-only activity view. Assistant messages are capped to a one-line summary;
// system/tool messages are filtered. Cursor pagination via beforeMessageID.
func (s *AgentService) VibeSessionDetail(sessionID string, limit int, beforeMessageID string) (models.AgentVibeSession, error) {
	session := findAgentVibeSessionDetail(sessionID, "", "", agentVibeSessionReadOptions{
		Limit:           normalizeAgentVibeDetailLimit(limit),
		BeforeMessageID: beforeMessageID,
		IncludePageMeta: true,
	})
	if session.ID == "" {
		return models.AgentVibeSession{}, errors.New("vibe session not found")
	}
	session.Transcript = summarizeVibeTranscriptForDisplay(session.Transcript, agentVibeAssistantSummaryRunes)
	// RUN-01/RUN-09:上一回合因 agent 重启中断时,在最新页末尾补一条系统消息说明
	// 原因——仪表盘重开只装 journal,且重启窗口里错过了终态帧(2026-12-06 真机:
	// 没有这条,用户只看到「!」)。翻旧页(before 非空)不注入;同一说明已在尾部
	// 时不重复。新回合起跑时标记清除(见 addInflightRun)。
	// RUN-04/09:顶层带「中断说明是否激活 + 链计数」——网页的中断对账据此判定本次
	// 中断的说明已到位(说明行持久化后,只看转录会被旧说明满足,243 真机)。
	if marker, ok := InterruptedMarkerFor(sessionID); ok {
		session.InterruptedActive = true
		session.InterruptedCount = marker.Count
		if beforeMessageID == "" {
			last := models.AgentVibeMessage{}
			if n := len(session.Transcript); n > 0 {
				last = session.Transcript[n-1]
			}
			if !(strings.EqualFold(last.Role, "system") && last.Content == marker.Reason) {
				session.Transcript = append(session.Transcript, models.AgentVibeMessage{
					ID:             "interrupted-" + strconv.FormatInt(marker.At.UnixNano(), 36),
					Role:           "system",
					Content:        marker.Reason,
					Timestamp:      marker.At.UTC().Format(time.RFC3339),
					InterruptCount: marker.Count,
				})
			}
		}
	} else if c := InterruptedChainCount(sessionID); c > 0 {
		session.InterruptedCount = c
	}
	return session, nil
}

// ScanDirectoriesConfig returns the current scan-directory filter setting.
func (s *AgentService) ScanDirectoriesConfig() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dirs := make([]string, len(s.state.ScanDirectories))
	copy(dirs, s.state.ScanDirectories)
	return dirs, s.state.ScanDirectoriesEnabled
}

// SetScanDirectoriesConfig updates the scan-directory filter and persists it.
// Directories are trimmed, de-duplicated, and empties dropped.
func (s *AgentService) SetScanDirectoriesConfig(dirs []string, enabled bool) ([]string, bool, error) {
	cleaned := make([]string, 0, len(dirs))
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		cleaned = append(cleaned, d)
	}
	s.mu.Lock()
	s.state.ScanDirectories = cleaned
	s.state.ScanDirectoriesEnabled = enabled
	err := s.saveStateLocked()
	s.mu.Unlock()
	return cleaned, enabled, err
}

// errRebindPending 是 rebindGateLocked 的哨兵错误:跨账号登录已被搁置等属主
// 确认,本次 sync/enable 不得继续发起 register。调用方(enableWithUserContext /
// SyncNowWithUserContext)把它列入「不覆盖 LastSyncStatus」名单——闸内已经把
// 状态置为 rebind_pending,再被 enable_failed/server_unavailable 冲掉就是
// 把「等你确认」改写成「启用失败」,前端横幅随之消失(NET-01 ⑤ 同一根因)。
var errRebindPending = errors.New("agent rebind to a different account is pending owner confirmation")

// isRebindPendingError 报告 err 是否为换绑搁置哨兵(含 wrap)。
func isRebindPendingError(err error) bool {
	return errors.Is(err, errRebindPending)
}

// ConfirmRebind 让本机属主显式放行「换绑到另一个账号」(两阶段批准)。
//
// NET-01 验收②:非本机属主的账号在这台仪表盘登录后不能把设备换绑走。跨账号
// 登录时 rebindGateLocked 只记 PendingRebindUser 并断开远端,等这个方法放行。
//
// 两阶段(评审坐实:旧实现 confirm 即清注册重绑——属主没有 pending 账号的 JWT
// 根本代为注册不了;更糟的是「pending 账号本人 confirm」能自批):
//   - 阶段一(本方法):只置 PendingRebindApproved=true 并落盘,不动绑定;
//   - 阶段二(rebindGateLocked):pending 账号本人下次 sync 消费批准完成切换。
//
// local=true 表示「本机回环且无仪表盘中转」——视为属主亲操作,无条件放行。
// local=false 时必须转发身份==RegisteredUser(属主会话),否则拒绝:
// pending 账号本人或任何第三会话都不得自批。
//
// 调用方(agent handler)负责传输层鉴权(回环或有效仪表盘会话)。
func (s *AgentService) ConfirmRebind(local bool) (models.AgentStatusResponse, error) {
	s.mu.Lock()
	authHeader, userKey, _ := s.resolveForwardedUserContextLocked("", "")
	pending := strings.TrimSpace(s.state.PendingRebindUser)
	if pending == "" {
		// 没有待换绑:幂等,按当前身份正常启用。
		s.mu.Unlock()
		if authHeader == "" {
			return models.AgentStatusResponse{}, errors.New("log in before confirming a rebind")
		}
		return s.enableWithUserContext(authHeader, userKey)
	}
	if !local {
		// 非本机:只有已绑定属主的会话才能批准。转发身份为空(未登录)同样拒绝。
		currentUserKey := agentRegistrationUserKey(userKey, authHeader)
		if currentUserKey == "" || currentUserKey != strings.TrimSpace(s.state.RegisteredUser) {
			s.mu.Unlock()
			return models.AgentStatusResponse{}, fmt.Errorf("rebind to %q can only be confirmed by the device owner on this device", pending)
		}
	}
	if s.state.PendingRebindApproved {
		// 已批准:幂等返回当前状态。
		status := s.statusLocked()
		s.mu.Unlock()
		return status, nil
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] identity_changed rebind_approved registered_user=%s pending_user=%s device_id=%s",
		s.state.RegisteredUser, pending, s.state.DeviceID))
	s.state.PendingRebindApproved = true
	s.state.LastSyncStatus = "rebind_approved"
	s.state.LastSyncMessage = "Owner approved the rebind. It takes effect the next time the pending account syncs on this device."
	s.saveStateLockedWarned("ConfirmRebind.approved")
	status := s.statusLocked()
	s.mu.Unlock()
	return status, nil
}

// RejectRebind 让属主拒绝换绑:清掉待换绑标记,保持原绑定。
func (s *AgentService) RejectRebind() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.PendingRebindUser == "" {
		return
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] identity_changed rebind_rejected keeping registered_user=%s",
		s.state.RegisteredUser))
	s.state.PendingRebindUser = ""
	s.state.PendingRebindApproved = false
	s.state.LastSyncStatus = "rebind_rejected"
	s.state.LastSyncMessage = "Rebind to a different account was rejected on this device."
	s.saveStateLockedWarned("RejectRebind.rejected")
}

// SeedRebindPendingForTest 把服务置为「已绑定属主 registeredUser、待换绑到
// pendingUser」的状态,供 handlers 包的 HTTP 层测试使用(services 内部字段不
// 可跨包写)。仅测试使用:生产代码不得调用。
func (s *AgentService) SeedRebindPendingForTest(registeredUser string, pendingUser string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Enabled = false
	s.state.Registered = true
	s.state.RegisteredUser = registeredUser
	s.state.Device = &models.AgentDevice{ID: "dev-rebind-test", DeviceID: "dev-rebind-test", Name: "owner-device"}
	s.state.DeviceID = "dev-rebind-test"
	s.state.PendingRebindUser = pendingUser
	s.state.PendingRebindApproved = false
	s.state.LastSyncStatus = "rebind_pending"
	s.saveStateLockedWarned("SeedRebindPendingForTest.seed")
}

func (s *AgentService) Enable() (models.AgentStatusResponse, error) {
	return s.EnableWithAuthorization("")
}

func (s *AgentService) EnableWithAuthorization(authHeader string) (models.AgentStatusResponse, error) {
	return s.enableWithUserContext(authHeader, "")
}

func (s *AgentService) EnableWithUserContext(authHeader string, userKey string) (models.AgentStatusResponse, error) {
	return s.enableWithUserContext(authHeader, userKey)
}

func (s *AgentService) enableWithUserContext(authHeader string, userKey string) (models.AgentStatusResponse, error) {
	s.mu.Lock()
	authHeader, userKey, _ = s.resolveForwardedUserContextLocked(authHeader, userKey)
	s.ensureDeviceIdentityLocked()
	if effectiveAgentRegisterAuthHeader(authHeader) == "" {
		err := errors.New("log in before enabling Agent mode for this device")
		s.state.Enabled = false
		s.state.Registered = false
		s.state.RemoteConnected = false
		s.state.LastSyncStatus = "login_required"
		s.state.LastSyncMessage = err.Error()
		s.saveStateLockedWarned("enableWithUserContext.login_required")
		status := s.statusLocked()
		s.mu.Unlock()
		return status, err
	}
	if err := s.registerAndSyncLockedWithUserContext(authHeader, userKey); err != nil {
		var authRejectedErr agentUserAuthRejectedError
		isAuthRejectedErr := errors.As(err, &authRejectedErr)
		// 本地 401 退避：请求没发出去，没有任何新证据。这里同样不覆盖
		// LastSyncStatus——把上一次真实的 auth_expired 改写成 enable_failed
		// 同样是误导（用户看到的是"启用失败"，真相是"凭据过期、这次没重试"）。
		// 本次 enable 确实没成功：错误照常返回给调用方，用户看得到。
		isChannelBackoff := isAgentChannelBackoffError(err)
		// device_id_conflict 的专用标记不得被 enable_failed 覆盖（同 SyncNow）。
		// rebind_pending 同理(NET-01 ②):闸内已置状态,被 enable_failed 冲掉
		// 前端横幅就消失;错误照常返回,用户看得到。
		if !isDeviceIDAlreadyBoundError(err) && !isChannelBackoff && !isRebindPendingError(err) {
			s.state.LastSyncStatus = "enable_failed"
			s.state.LastSyncMessage = err.Error()
			s.saveStateLockedWarned("enableWithUserContext.enable_failed")
		}
		if isChannelBackoff {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] enable skipped reason=channel_backoff message=退避窗口内未发请求，保留上次同步状态 state=%s device_id=%s",
				s.state.LastSyncStatus, s.state.DeviceID))
		}
		status := s.statusLocked()
		// 锁内顺手回填快照(2026-11-22 评审 nit):锁忙降级读拿到的是本次
		// 真实结果而非上一个状态迁移前的旧值。
		s.statusSnapshot.Store(status)
		s.mu.Unlock()
		// Register-path 401 during an explicit enable: still try a recovery
		// refresh before letting the session die (the JWT may be stale). Run
		// outside s.mu — see recoverOrExpireAfterRegisterAuthRejection.
		if isAuthRejectedErr {
			s.recoverOrExpireAfterRegisterAuthRejection(err)
		}
		return status, err
	}
	registered := s.state.Registered
	status := s.statusLocked()
	s.statusSnapshot.Store(status)
	s.mu.Unlock()
	if registered {
		go func() {
			if err := s.EnsureRemoteConnection(); err != nil {
				logger.Warn(fmt.Sprintf("[AGENT-BOOT] enable remote_connection_start_failed error=%v", err))
			}
		}()
	}
	return status, nil
}

func (s *AgentService) Disable() models.AgentStatusResponse {
	return s.DisableWithReason("manual")
}

func (s *AgentService) DisableWithReason(reason string) models.AgentStatusResponse {
	return s.disableWithReasonMessage(reason, "")
}

// disableWithReasonMessage is the implementation behind DisableWithReason. A
// non-empty message overrides the generic per-reason LastSyncMessage so callers
// can persist the server's actual rejection detail (e.g. the 401 payload),
// which surfaces as an informative registration_message. message empty falls
// back to agentDisableMessage(reason).
func (s *AgentService) disableWithReasonMessage(reason string, message string) models.AgentStatusResponse {
	reason = normalizeAgentDisableReason(reason)
	s.mu.Lock()
	s.ensureDeviceIdentityLocked()
	// Capture the credential + device identity for the logout release BEFORE
	// the clears below wipe the forwarded JWT (capture is lock-held, the POST
	// itself fires outside the lock).
	var releaseAuthHeader, releaseDeviceID string
	if reason == "logout" {
		releaseAuthHeader = s.effectiveUserAuthorizationLocked("")
		releaseDeviceID = s.state.DeviceID
	}
	s.state.Enabled = false
	s.state.Device = nil
	// 登出/禁用保留上次绑定归属供展示:RegisteredUser 清空后,前端仍可显示
	// 「本机上次绑定 X」。登出本身是属主主动放弃(下方 dispatchDeviceRelease
	// 向服务端解绑),所以闸不以它为参照——登出后登录另一账号按新绑定放行。
	if bound := strings.TrimSpace(s.state.RegisteredUser); bound != "" {
		s.state.LastBoundUser = bound
	}
	s.state.RegisteredUser = ""
	// 登出/禁用清掉待换绑标记(债1):pending 是「等属主对一个具体账号表态」,
	// 会话都没了,这个表态就失去了对象。留着会让下次登录撞上陈旧的 pending。
	if s.state.PendingRebindUser != "" || s.state.PendingRebindApproved {
		s.state.PendingRebindUser = ""
		s.state.PendingRebindApproved = false
	}
	s.operations.mu.Lock()
	s.operations.scopeLocked("")
	s.operations.mu.Unlock()
	s.progress.mu.Lock()
	s.progress.terminal = nil
	s.progress.mu.Unlock()
	s.state.Registered = false
	s.state.RemoteConnected = false
	s.state.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	s.state.LastSyncStatus = reason
	if isSessionInvalidDisableReason(reason) {
		s.storeForwardedCredential("")
		s.forwardedUserKey = ""
	}
	if strings.TrimSpace(message) != "" {
		s.state.LastSyncMessage = message
	} else {
		s.state.LastSyncMessage = agentDisableMessage(reason)
	}
	s.saveStateLockedWarned("disableWithReasonMessage.disabled")
	status := s.statusLocked()
	// 锁内顺手回填快照(2026-11-22 评审 nit):logout/粘性禁用立即可被锁忙
	// 降级读看到,不必等下一轮 ~5s 轮询自愈。
	s.statusSnapshot.Store(status)
	s.mu.Unlock()

	if releaseAuthHeader != "" && releaseDeviceID != "" {
		s.dispatchDeviceRelease(releaseAuthHeader, releaseDeviceID)
	}
	// 远程协助 P1(Task 4):用户侧禁用/登出按 client_end 收口(计划语义),
	// 且先于连接拆除执行——writer 尚活,assist.cancel 有机会送达云端。后续
	// forceDisconnectRemote 的 assistEndForConnectionDown 落在已终态上,
	// ErrAssistNothingToEnd 幂等吞掉。
	s.assistEndForDisable()
	s.forceDisconnectRemote(reason)
	return status
}

// agentReleaseTimeout bounds the logout device-release POST. Logout must never
// block on it (dedicated short client, mirroring agentOwnerNotifyClient).
const agentReleaseTimeout = 3 * time.Second

var agentReleaseClient = &http.Client{Timeout: agentReleaseTimeout}

// dispatchDeviceRelease tells the agent server to drop this device's binding
// (POST /api/v1/agent/devices/release) when the user logs out. Best-effort by
// design: every failure is logged and swallowed — never routed through
// callAgentServer, whose 401 handling would trigger the auth-recovery chain
// mid-teardown. A straggler binding (server down, token already expired) is
// healed server-side by ownership transfer on the next register.
func (s *AgentService) dispatchDeviceRelease(authHeader string, deviceID string) {
	sum := sha256.Sum256([]byte(authHeader))
	hash := fmt.Sprintf("%x", sum[:8])
	s.releaseMu.Lock()
	if s.lastReleasedAuthHash == hash {
		// Same credential already dispatched for this logout (double delivery
		// via session-event forward + disable retry) — fire once.
		s.releaseMu.Unlock()
		return
	}
	s.lastReleasedAuthHash = hash
	s.releaseMu.Unlock()

	cfg := config.GetGlobalConfig()
	if cfg == nil {
		return
	}
	endpoint := cfg.GetAgentDeviceReleaseURL()
	body, err := json.Marshal(map[string]string{"reason": "logout"})
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("X-Aliang-Device-ID", deviceID)
	go func() {
		resp, err := agentReleaseClient.Do(req)
		if err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] device_release_failed endpoint=%s error=%v (server-side rebind covers stragglers)", sanitizeAgentEndpoint(endpoint), err))
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		if resp.StatusCode >= 400 {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] device_release_rejected endpoint=%s status=%d (best-effort; server-side rebind covers stragglers)", sanitizeAgentEndpoint(endpoint), resp.StatusCode))
			return
		}
		logger.Info(fmt.Sprintf("[AGENT-BOOT] device_released endpoint=%s", sanitizeAgentEndpoint(endpoint)))
	}()
}

func isSessionInvalidDisableReason(reason string) bool {
	switch normalizeAgentDisableReason(reason) {
	case "logout", "auth_expired", "refresh_invalid", "soft_expiry_timeout", "revoked":
		return true
	default:
		return false
	}
}

// RecoverIfAuthExpired re-enables the agent if and only if it is currently
// disabled because of an auth_expired session. A successful token refresh
// (the caller of this method) means we hold a fresh, valid JWT again, so the
// reason for the terminal disable is gone: re-enabling re-registers the device
// with the fresh JWT (via Enable → registerAndSync) and reconnects the remote
// WS. This turns a one-hit "permanent offline until manual re-login" into a
// self-healing blip.
//
// It is a deliberate no-op for every other disable reason: a refresh must not
// undo logout, explicit disable, or a server-side unbind.
func (s *AgentService) RecoverIfAuthExpired() (models.AgentStatusResponse, error) {
	s.mu.Lock()
	reason := normalizeAgentDisableReason(s.state.LastSyncStatus)
	enabled := s.state.Enabled
	status := s.statusLocked()
	s.mu.Unlock()
	if enabled || reason != "auth_expired" {
		return status, nil
	}
	logger.Info("[AGENT-BOOT] auth_recover re-enabling agent reason=auth_expired (refresh succeeded)")
	return s.Enable()
}

func normalizeAgentDisableReason(reason string) string {
	reason = strings.TrimSpace(strings.ToLower(reason))
	switch reason {
	case "", "manual":
		return "disabled"
	case "logout":
		return "logout"
	case "auth_expired":
		return "auth_expired"
	case "device_unbound":
		return "device_unbound"
	default:
		return reason
	}
}

func agentDisableMessage(reason string) string {
	switch normalizeAgentDisableReason(reason) {
	case "logout":
		return "Agent mode was disabled after logout."
	case "auth_expired", "refresh_invalid", "soft_expiry_timeout", "revoked":
		return "Agent mode was disabled because the session expired."
	case "device_unbound":
		return "Agent mode was disabled because the device was unbound."
	default:
		return "Agent mode is disabled."
	}
}

func (s *AgentService) SyncNow() error {
	return s.SyncNowWithAuthorization("")
}

func (s *AgentService) SyncNowWithAuthorization(authHeader string) error {
	return s.SyncNowWithUserContext(authHeader, "")
}

// shouldBlockBackgroundSyncLocked reports whether a background sync (one with no
// forwarded JWT) must be skipped because the agent is in a deliberate or
// server-asserted sticky-disabled state. Caller holds s.mu.
//
// This is intentionally a NARROWER check than shouldPreserveDisabledStatus:
// that one (used by the remote-connection loop) treats a fresh/empty state as
// "disabled" via normalizeAgentDisableReason, which is harmless there because
// both loop branches exit anyway. Here it would be wrong — a fresh agent
// (LastSyncStatus="") must be allowed to perform its first register. So we test
// the already-normalized stored reason directly: only explicit
// disable/logout/rejection states block; empty (never synced) does not.
func (s *AgentService) shouldBlockBackgroundSyncLocked() bool {
	switch strings.TrimSpace(strings.ToLower(s.state.LastSyncStatus)) {
	case "disabled", "logout", "auth_expired", "refresh_invalid", "soft_expiry_timeout", "revoked", "device_unbound":
		return true
	default:
		return false
	}
}

func (s *AgentService) SyncNowWithUserContext(authHeader string, userKey string) error {
	s.mu.Lock()
	hasExplicitAuth := strings.TrimSpace(authHeader) != ""
	authHeader, userKey, authChanged := s.resolveForwardedUserContextLocked(authHeader, userKey)
	s.ensureDeviceIdentityLocked()
	logger.Info(fmt.Sprintf("[AGENT-BOOT] sync_now begin device_id=%s enabled=%t registered=%t agent_server=%s runtime=user_agent:%t",
		s.state.DeviceID,
		s.state.Enabled,
		s.state.Registered,
		currentAgentServerURL(),
		IsUserAgentRuntime(),
	))
	// A background sync must not undo a deliberate disable (logout, hard-invalid,
	// device-token rejection, or unbind). Those states remain sticky until cleared
	// by an explicit action. The one exception is a sync
	// that carries an explicitly forwarded JWT (authHeader != ""): that means
	// the dashboard just authenticated the user (login / restore / refresh) and
	// is the legitimate re-enable signal. A sync with no forwarded JWT falls
	// back to the agent's OWN cached aliang.data token, which after a logout is
	// stale — letting it re-register is exactly the "agent reconnects after
	// logout" self-resurrection. Explicit Enable() bypasses this guard.
	if !hasExplicitAuth && s.shouldBlockBackgroundSyncLocked() {
		stickyState := normalizeAgentDisableReason(s.state.LastSyncStatus)
		s.mu.Unlock()
		logger.Info(fmt.Sprintf("[AGENT-BOOT] sync_now skipped reason=sticky_disabled_no_forwarded_auth state=%s", stickyState))
		return nil
	}
	if err := s.registerAndSyncLockedWithUserContext(authHeader, userKey); err != nil {
		var authRejectedErr agentUserAuthRejectedError
		isAuthRejectedErr := errors.As(err, &authRejectedErr)
		// A user-auth rejection has its own recovery path; do not flatten it into
		// a generic server availability problem. device_id_conflict likewise:
		// the register call already recorded the conflict status and remedy —
		// keepalive/recoverable exclusion keys off that marker, so the generic
		// server_unavailable must not clobber it.
		//
		// 本地 401 退避同样不覆盖：退避意味着这次请求根本没发出去，我们手上
		// 没有任何新证据。把上一次真实的 auth_expired 改写成 server_unavailable
		// 是在编造「服务器不可达」，正是这轮要消灭的那类误导。
		isChannelBackoff := isAgentChannelBackoffError(err)
		// rebind_pending 同理(NET-01 ②):闸内已置状态,不得被 server_unavailable 冲掉。
		if !isAuthRejectedErr && !isDeviceIDAlreadyBoundError(err) && !isChannelBackoff && !isRebindPendingError(err) {
			s.state.LastSyncStatus = "server_unavailable"
			s.state.LastSyncMessage = err.Error()
			s.saveStateLockedWarned("SyncNow.server_unavailable")
		}
		if isChannelBackoff {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] sync_now skipped reason=channel_backoff message=退避窗口内未发请求，保留上次同步状态 state=%s device_id=%s",
				s.state.LastSyncStatus, s.state.DeviceID))
		}
		s.mu.Unlock()
		// Register-path 401: try a recovery refresh before letting the session
		// die. Done outside s.mu — RefreshSession's auth-success hook re-takes
		// it (handleAuthRefreshed → SyncNow → registerAndSyncLockedWithUserContext
		// → rebindGateLocked).
		if isAuthRejectedErr {
			s.recoverOrExpireAfterRegisterAuthRejection(err)
		}
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] sync_now failed error=%v", err))
		return err
	}
	enabled := s.state.Enabled
	registered := s.state.Registered
	deviceID := s.state.DeviceID
	s.mu.Unlock()
	if authChanged {
		s.PushSessionRefresh()
		// OpenViking 托管接线补跑(2026-11-26 默认开翻转):boot 挂点
		// (agentruntime/server.go)早于 owner 推送凭据,user-agent 首个登录
		// 周期内 boot ensure 必然空手而归;凭据落地后补一次,「出厂即接线」
		// 才对从未手动保存过卡片的设备成立。只 Warn 不阻断 sync;幂等
		// (ensure 注册表对齐,managed 铸 key lazy-mint 铸一次存一次)。
		go EnsureOpenVikingMatchesConfig()
	}
	if !registered || !enabled {
		logger.Info(fmt.Sprintf("[AGENT-BOOT] sync_now complete remote_connection=skipped reason=not_registered_or_disabled device_id=%s registered=%t enabled=%t", deviceID, registered, enabled))
		return nil
	}
	if err := s.EnsureRemoteConnection(); err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] sync_now remote_connection_start_failed device_id=%s error=%v", deviceID, err))
		return err
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] sync_now complete remote_connection=start_requested device_id=%s registered=%t enabled=%t", deviceID, registered, enabled))
	return nil
}

func RequestUserAgentSyncAfterAuth(reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "auth"
	}
	authHeader := effectiveAgentRegisterAuthHeader("")
	if authHeader == "" {
		err := errors.New("user authorization is not available for agent device registration")
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_sync skipped reason=%s error=%v", reason, err))
		return err
	}

	logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_sync begin reason=%s runtime=user_agent:%t", reason, IsUserAgentRuntime()))
	var err error
	userKey := CurrentAgentRegisterUserKey()
	if IsUserAgentRuntime() {
		err = GetSharedAgentService().SyncNowWithUserContext(authHeader, userKey)
	} else {
		err = requestLocalUserAgentSyncAfterAuth(reason, authHeader, userKey)
	}
	if err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_sync failed reason=%s error=%v", reason, err))
		return err
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_sync success reason=%s", reason))
	return nil
}

// SyncUserAgentAfterAuthWithRetry is the session-owner side of the agent
// bootstrap handshake. Login can be handled by the root core before the
// login-user watchdog has started the user-agent process, so a single POST to
// 56433 is not sufficient. Concurrent login/restore/refresh triggers collapse
// into one flight, and transient local/remote failures are retried until the
// user-agent has had enough time to become ready.
func SyncUserAgentAfterAuthWithRetry(reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "auth"
	}

	_, err, _ := agentAuthSyncGroup.Do("session-owner-agent-sync", func() (interface{}, error) {
		// 推送前守卫：临近过期的 token 先刷新；刷新失败则本次推送直接中止
		// （返回 error，重试循环稍后再试），绝不把已死 token 推给 agent。
		authHeader, err := ensureFreshRegisterAuthHeaderForPush()
		if err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_sync aborted reason=pre_push_refresh_failed error=%v", err))
			return nil, err
		}
		if authHeader == "" {
			return nil, errors.New("user authorization is not available for agent device registration")
		}

		force := shouldForceAgentAuthSync(reason)
		agentAuthSyncStateMu.Lock()
		alreadySynced := !force && lastAgentSyncedAuth == authHeader
		agentAuthSyncStateMu.Unlock()
		if alreadySynced {
			logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_sync coalesced reason=%s", reason))
			return nil, nil
		}

		deadline := time.Now().Add(agentAuthSyncRetryWindow)
		delay := agentAuthSyncRetryMin
		attempt := 0
		for {
			attempt++
			err := agentAuthSyncAttempt(reason)
			if err == nil {
				agentAuthSyncStateMu.Lock()
				lastAgentSyncedAuth = effectiveAgentRegisterAuthHeader("")
				agentAuthSyncStateMu.Unlock()
				logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_sync converged reason=%s attempts=%d", reason, attempt))
				return nil, nil
			}

			if isForwardedUserAuthorizationRejected(err) && auth.IsSessionOwnerProcess() {
				logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_sync owner_recovery_requested reason=%s error=%v", reason, err))
				agentAuthRejectedHandler()
				return nil, err
			}
			if !isRetryableAgentAuthSyncError(err) || time.Now().Add(delay).After(deadline) {
				return nil, err
			}

			logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_sync retrying reason=%s attempt=%d delay=%s error=%v", reason, attempt, delay, err))
			agentAuthSyncSleep(delay)
			delay *= 2
			if delay > agentAuthSyncRetryMax {
				delay = agentAuthSyncRetryMax
			}
		}
	})
	return err
}

func shouldForceAgentAuthSync(reason string) bool {
	reason = strings.ToLower(strings.TrimSpace(reason))
	return strings.Contains(reason, "agent_started") ||
		strings.Contains(reason, "agent_restarted") ||
		strings.Contains(reason, "watchdog")
}

func isRetryableAgentAuthSyncError(err error) bool {
	if err == nil {
		return false
	}
	var responseErr *localUserAgentResponseError
	if errors.As(err, &responseErr) {
		return responseErr.StatusCode >= http.StatusInternalServerError
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{
		"connection refused",
		"connection reset",
		"broken pipe",
		"unexpected eof",
		"deadline exceeded",
		"timeout",
		"no such host",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func isForwardedUserAuthorizationRejected(err error) bool {
	var responseErr *localUserAgentResponseError
	if !errors.As(err, &responseErr) || responseErr.StatusCode != http.StatusUnauthorized {
		return false
	}
	text := strings.ToLower(responseErr.Body)
	return strings.Contains(text, "authentication_required") ||
		strings.Contains(text, "missing_bearer_token") ||
		strings.Contains(text, "user authorization")
}

func RequestUserAgentStartupSync(reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "startup"
	}
	authHeader := effectiveAgentRegisterAuthHeader("")
	userKey := CurrentAgentRegisterUserKey()
	if authHeader == "" {
		userKey = agentRegistrationUserKey(userKey, authHeader)
	}

	logger.Info(fmt.Sprintf("[AGENT-BOOT] startup_sync_request begin reason=%s runtime=user_agent:%t has_auth=%t",
		reason,
		IsUserAgentRuntime(),
		authHeader != "",
	))
	var err error
	if IsUserAgentRuntime() {
		err = GetSharedAgentService().SyncNowWithUserContext(authHeader, userKey)
	} else {
		err = requestLocalUserAgentSyncAfterAuth(reason, authHeader, userKey)
	}
	if err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] startup_sync_request failed reason=%s error=%v", reason, err))
		return err
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] startup_sync_request success reason=%s", reason))
	return nil
}

func RequestUserAgentDisableForSessionEnd(reason string) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "logout"
	}
	go func() {
		if IsUserAgentRuntime() {
			_ = GetSharedAgentService().DisableWithReason(reason)
		} else if err := requestLocalUserAgentDisableAfterLogout(reason); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_disable local_user_agent_failed reason=%s error=%v", reason, err))
			return
		}
		logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_disable applied reason=%s runtime=user_agent:%t", reason, IsUserAgentRuntime()))
	}()
}

// RequestUserAgentRecoverAfterAuthExpired is the self-heal counterpart to
// RequestUserAgentDisableForSessionEnd. It is invoked from the auth-success hook
// (handleAuthRefreshed) after a token refresh succeeds: if the agent was left
// in the terminal auth_expired state by a prior refresh failure, a fresh valid
// JWT means that state is stale — re-enable and reconnect. Cross-process safe,
// mirroring the disable dispatcher (in-process under the user-agent runtime,
// otherwise an HTTP POST to the local user-agent server).
func RequestUserAgentRecoverAfterAuthExpired() {
	go func() {
		if IsUserAgentRuntime() {
			if _, err := GetSharedAgentService().RecoverIfAuthExpired(); err != nil {
				logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_recover failed error=%v", err))
				return
			}
			logger.Info(fmt.Sprintf("[AGENT-BOOT] auth_recover applied runtime=user_agent:%t", IsUserAgentRuntime()))
		} else if err := requestLocalUserAgentRecoverAfterAuthExpired(); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] auth_recover local_user_agent_failed error=%v", err))
		}
	}()
}

// RequestUserAgentEnsureConnection (re)establishes the remote agent link after
// the user session is restored (token refresh / login). Idempotent: a no-op when
// the WS is already connected or connecting, or when registration/auth is absent /
// the agent is disabled. Cross-process safe — mirrors the disable/sync
// dispatchers (in-process under the user-agent runtime, otherwise an HTTP POST
// to the local user-agent server's /api/agent/reconnect).
func RequestUserAgentEnsureConnection() {
	go func() {
		if IsUserAgentRuntime() {
			if err := GetSharedAgentService().EnsureRemoteConnection(); err != nil {
				logger.Warn(fmt.Sprintf("[AGENT-BOOT] ensure_connection failed error=%v", err))
				return
			}
			logger.Info("[AGENT-BOOT] ensure_connection applied runtime=user_agent:true")
			return
		}
		if err := requestLocalUserAgentEnsureConnection(); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] ensure_connection local_user_agent_failed error=%v", err))
		}
	}()
}

func (s *AgentService) Tools() []models.AgentTool {
	return detectAgentTools()
}

func (s *AgentService) Launch(req models.AgentLaunchRequest) (*models.AgentLaunchResponse, error) {
	s.mu.Lock()
	enabled := s.isEnabledLocked()
	terminalEnabled := s.state.Device == nil || s.state.Device.RemoteTerminalEnabled
	s.mu.Unlock()
	if !enabled {
		return nil, errors.New("agent mode is not enabled for this device")
	}
	if !terminalEnabled {
		return nil, errors.New("remote terminal is disabled for this device")
	}

	spec, err := resolveAgentLaunchSpec(req)
	if err != nil {
		return nil, err
	}

	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = agentDefaultLaunchMode
	}
	if mode != agentDefaultLaunchMode {
		return nil, fmt.Errorf("unsupported launch mode: %s", mode)
	}

	cwd := strings.TrimSpace(req.CWD)
	if cwd != "" {
		if expanded, err := cache.ExpandHomePath(cwd); err == nil {
			cwd = expanded
		}
		if stat, err := os.Stat(cwd); err != nil || !stat.IsDir() {
			return nil, fmt.Errorf("working directory is not available: %s", cwd)
		}
	}

	sessionID := "agent-" + uuid.NewString()
	if err := launchInExternalTerminal(spec.Path, spec.Args, cwd); err != nil {
		return nil, err
	}

	return &models.AgentLaunchResponse{
		SessionID: sessionID,
		Tool:      spec.ToolID,
		Command:   commandDisplay(spec.Path, spec.Args),
		CWD:       cwd,
		Mode:      mode,
		Status:    "launched",
		Message:   "Command launched in a user terminal.",
	}, nil
}

// Derived registration/connection health enums. These are the authoritative
// answers to "is this device correctly registered with the server?" and "what
// is the live link state?". The legacy booleans (Registered/RemoteConnected) are
// optimistic and kept only for backward compatibility.
const (
	registrationNotConfigured = "not_configured" // agent server URL is empty
	registrationLoginRequired = "login_required" // no user JWT (or session expired)
	registrationRejected      = "rejected"       // server explicitly refused the device binding
	registrationRegistered    = "registered"     // server accepted the JWT-owned device binding
	registrationUnregistered  = "unregistered"   // device has not been registered

	connectionConnected    = "connected"    // websocket link is up
	connectionConnecting   = "connecting"   // dialing / handshaking
	connectionError        = "error"        // link failed or dropped with an error
	connectionDisconnected = "disconnected" // idle / not connected
)

// deriveRegistrationStateLocked maps the raw agent state to registration health.
// Registration is explicit state established by a successful JWT-authenticated
// register call; no secondary device credential participates.
func (s *AgentService) deriveRegistrationStateLocked() (string, string) {
	syncStatus := strings.TrimSpace(s.state.LastSyncStatus)
	syncMessage := s.state.LastSyncMessage

	if strings.TrimSpace(currentAgentServerURL()) == "" {
		return registrationNotConfigured, "Agent server is not configured."
	}

	switch syncStatus {
	case "device_unbound", "device_id_conflict":
		return registrationRejected, agentHealthMessage(syncMessage, "The agent server rejected this device's registration.")
	case "login_required", "auth_expired", "refresh_invalid", "soft_expiry_timeout", "revoked":
		return registrationLoginRequired, agentHealthMessage(syncMessage, "Log in before registering this device with the agent server.")
	case "enable_failed":
		// enable_failed is set whenever a register/sync call errored; only treat
		// it as a refusal when the cause looks like an auth rejection, otherwise
		// it is a transient/network failure and the device is simply not yet
		// registered (connection_state will flag the reachability problem).
		if agentMessageIndicatesAuthError(syncMessage) {
			return registrationRejected, syncMessage
		}
	}
	if s.state.Registered {
		return registrationRegistered, ""
	}
	if agentMessageIndicatesAuthError(syncMessage) {
		return registrationRejected, syncMessage
	}
	return registrationUnregistered, agentHealthMessage(syncMessage, "This device is not registered with the agent server.")
}

// deriveConnectionStateLocked maps the raw agent state to the live-link health
// enum. Derived from the live RemoteConnected flag (set by the remote-WS loop)
// plus the LastSyncStatus the loop writes (online/connecting/connect_failed/
// disconnected). A user-session expiry (auth_expired / login_required) reads as
// `disconnected` — "waiting for sign-in, reconnects automatically" — NOT `error`:
// the link itself is fine, it is just idle until the user re-authenticates.
// Race-free under s.mu and survives restarts.
func (s *AgentService) deriveConnectionStateLocked() (string, string) {
	if s.state.RemoteConnected {
		return connectionConnected, ""
	}
	switch strings.TrimSpace(s.state.LastSyncStatus) {
	case "connecting":
		return connectionConnecting, ""
	case "auth_expired", "refresh_invalid", "soft_expiry_timeout", "revoked", "login_required":
		return connectionDisconnected, agentHealthMessage(s.state.LastSyncMessage, "Waiting for sign-in; the link reconnects automatically after login.")
	case "connect_failed", "disconnected", "server_unavailable":
		return connectionError, agentHealthMessage(s.state.LastSyncMessage, "Connection to the agent server failed; retrying.")
	}
	return connectionDisconnected, ""
}

// agentHealthMessage returns msg if non-empty, otherwise def.
func agentHealthMessage(msg, def string) string {
	if strings.TrimSpace(msg) != "" {
		return msg
	}
	return def
}

// agentMessageIndicatesAuthError reports whether a sync message looks like a
// server-side authentication refusal (covers the 401/authentication_required
// cases that may not always flow through a named disable reason).
func agentMessageIndicatesAuthError(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "authentication_required") || strings.Contains(m, "returned 401") || strings.Contains(m, "unauthorized")
}

// copyAgentDeviceForStatus 对状态响应携带的 *AgentDevice 做值拷贝(2026-11-22
// 对抗评审 must_fix)。锁下多处原地改写同一指针(syncRuntimeDeviceStatusLocked/
// applyRemoteDeviceSettings/pinPermanentDeviceIDLocked/ensureDeviceIdentityLocked),
// 而 Status() 的锁忙降级路径与 handler 序列化都在锁外读响应——共享指针即
// 数据竞争(并发 string 撕裂读,-race 必报)。Capabilities 仅被整体重赋值
// (:applyRemoteDeviceSettings)、User 指针本文件从不写入,浅拷贝即全隔离。
func copyAgentDeviceForStatus(src *models.AgentDevice) *models.AgentDevice {
	if src == nil {
		return nil
	}
	d := *src
	return &d
}

func (s *AgentService) statusLocked() models.AgentStatusResponse {
	s.syncRuntimeDeviceStatusLocked()
	status := agentStatusDisabled
	if s.isEnabledLocked() {
		status = agentStatusEnabled
	}

	regState, regMsg := s.deriveRegistrationStateLocked()
	connState, connMsg := s.deriveConnectionStateLocked()
	connectedAt := ""
	if connState == connectionConnected {
		connectedAt = s.state.LastSyncAt
	}

	return models.AgentStatusResponse{
		Status:                status,
		DeviceEnabled:         s.state.Enabled,
		Enabled:               s.isEnabledLocked(),
		Bound:                 s.isBoundLocked(),
		Registered:            s.isRegisteredLocked(),
		RemoteConnected:       s.state.RemoteConnected,
		BindingRequired:       false,
		Platform:              runtime.GOOS,
		ProtocolVersion:       models.AgentProtocolVersion,
		AgentServer:           currentAgentServerURL(),
		Runtime:               currentAgentRuntimeStatus(),
		Device:                copyAgentDeviceForStatus(s.state.Device),
		Capabilities:          agentCapabilities(),
		Tools:                 detectAgentTools(),
		History:               collectAgentHistoryRoots(),
		LastSyncAt:            s.state.LastSyncAt,
		SyncStatus:            s.state.LastSyncStatus,
		SyncMessage:           s.state.LastSyncMessage,
		RegisteredUser:        s.state.RegisteredUser,
		LastBoundUser:         s.state.LastBoundUser,
		PendingRebindUser:     s.state.PendingRebindUser,
		PendingRebindApproved: s.state.PendingRebindApproved,

		RegistrationState:   regState,
		RegistrationMessage: regMsg,
		ConnectionState:     connState,
		ConnectionMessage:   connMsg,
		ConnectedAt:         connectedAt,
	}
}

func (s *AgentService) isRegisteredLocked() bool {
	return s.state.Registered
}

func (s *AgentService) isBoundLocked() bool {
	return s.state.Registered && s.state.Device != nil
}

func (s *AgentService) isEnabledLocked() bool {
	return s.state.Enabled && s.isBoundLocked()
}

// agentEnabled 线程安全读取 enable 态（供用量采集判定）。
func (s *AgentService) agentEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Enabled
}

func (s *AgentService) syncRuntimeDeviceStatusLocked() {
	if s.state.Device == nil && s.state.Registered {
		s.state.Device = &models.AgentDevice{
			ID:                    s.state.DeviceID,
			DeviceID:              s.state.DeviceID,
			Name:                  defaultAgentDeviceName(),
			Platform:              agentPlatform(),
			Status:                "offline",
			RemoteTerminalEnabled: true,
			AIControlEnabled:      true,
			BoundAt:               s.state.LastSyncAt,
		}
	}
	if s.state.Device == nil {
		return
	}
	if strings.TrimSpace(s.state.Device.ID) == "" {
		s.state.Device.ID = s.state.DeviceID
	}
	if strings.TrimSpace(s.state.Device.DeviceID) == "" {
		s.state.Device.DeviceID = s.state.Device.ID
	}
	if strings.TrimSpace(s.state.Device.Platform) == "" {
		s.state.Device.Platform = agentPlatform()
	}
	if s.state.RemoteConnected {
		s.state.Device.Status = "online"
		if strings.TrimSpace(s.state.Device.LastSeenAt) == "" {
			s.state.Device.LastSeenAt = time.Now().UTC().Format(time.RFC3339)
		}
	} else if strings.TrimSpace(s.state.Device.Status) == "" {
		s.state.Device.Status = "offline"
	}
}

func (s *AgentService) resolveDeviceIDLocked() string {
	s.ensureDeviceIdentityLocked()
	return s.state.DeviceID
}

func (s *AgentService) ensureDeviceIdentityLocked() {
	beforeID := s.state.DeviceID
	// The device identity is permanent and client-owned: resolve it from the
	// dedicated identity file (creating it once if needed) and pin it into
	// state, never generating or adopting a server-provided id here.
	s.pinPermanentDeviceIDLocked()
	// 快照预热(2026-11-22 死锁定案):本函数是 DeviceID 的权威写入点,在此
	// 同步刷 deviceIDSnapshot,保证「首次设备号读取发生在持锁区」时
	// currentAgentDeviceIDForChannelNotify 的 TryLock 退化路径也有值可回。
	if s.state.DeviceID != "" {
		s.deviceIDSnapshot.Store(s.state.DeviceID)
	}
	changed := s.state.DeviceID != beforeID
	if s.state.Device != nil {
		if strings.TrimSpace(s.state.Device.ID) == "" {
			s.state.Device.ID = s.state.DeviceID
			changed = true
		}
		if strings.TrimSpace(s.state.Device.DeviceID) == "" {
			s.state.Device.DeviceID = s.state.Device.ID
			changed = true
		}
	}
	if changed {
		if err := s.saveStateLocked(); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] persist_device_identity failed error=%v", err))
		}
	}
}

func (s *AgentService) loadState() error {
	path, err := agentStatePath()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var state agentState
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	applyAgentDeviceFeatureDefaults(raw, &state)
	// Migrate legacy Agent credentials out of runtime state. The only durable
	// installation identity is device_id; authorization always comes from the
	// current user session.
	s.state = state
	return nil
}

func applyAgentDeviceFeatureDefaults(raw []byte, state *agentState) {
	if state == nil || state.Device == nil {
		return
	}
	var persisted struct {
		Device map[string]json.RawMessage `json:"device"`
	}
	if err := json.Unmarshal(raw, &persisted); err != nil || persisted.Device == nil {
		return
	}
	if _, ok := persisted.Device["remote_terminal_enabled"]; !ok {
		state.Device.RemoteTerminalEnabled = true
	}
	if _, ok := persisted.Device["ai_control_enabled"]; !ok {
		state.Device.AIControlEnabled = true
	}
}

func (s *AgentService) saveStateLocked() error {
	path, err := agentStatePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	// 原子写（tmp+rename，同 saveAgentDeviceIdentity）：崩溃/掉电不再留下半截
	// agent_state.json。所有调用方持 s.mu，tmp 文件名无并发冲突。
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// saveStateLockedWarned 是 saveStateLocked 的「终态转换落盘」变体(债2):
// 调用方已完成一次不可逆的状态转换(approved/rejected/logout/conflict/
// auth_expired 等),内存态已是新值。落盘失败不能中断主流程(不引入重试、
// 退避——那些属于调度策略,这里不动),但必须留痕:否则重启后状态回退,
// 日志里却找不到任何线索。where 用点号分隔的调用点标签,便于 grep。
func (s *AgentService) saveStateLockedWarned(where string) {
	if err := s.saveStateLocked(); err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-STATE] persist_failed where=%s error=%v (in-memory state is authoritative until next successful save)", where, err))
	}
}

// agentDeviceIdentity is the installation-permanent device_id. It is generated
// once and never replaced by server responses or user-session changes.
type agentDeviceIdentity struct {
	DeviceID  string `json:"device_id"`
	CreatedAt string `json:"created_at,omitempty"`
}

func agentIdentityPath() (string, error) {
	statePath, err := agentStatePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(statePath), agentIdentityFilename), nil
}

func loadAgentDeviceIdentity() agentDeviceIdentity {
	path, err := agentIdentityPath()
	if err != nil {
		return agentDeviceIdentity{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return agentDeviceIdentity{}
	}
	var id agentDeviceIdentity
	if err := json.Unmarshal(raw, &id); err != nil {
		return agentDeviceIdentity{}
	}
	return id
}

// saveAgentDeviceIdentity writes the identity atomically (temp file + rename)
// so a torn write can never corrupt the permanent identity.
func saveAgentDeviceIdentity(id agentDeviceIdentity) error {
	path, err := agentIdentityPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// permanentDeviceIdentityLocked resolves the installation's device identity
// from its dedicated file, generating it once if absent. On first encounter
// after an upgrade (file missing) it ADOPTS any device_id already present in
// session state so the server-registered id is preserved rather than
// regenerated. The result is cached for the process lifetime. Callers must
// hold s.mu.
func (s *AgentService) permanentDeviceIdentityLocked() agentDeviceIdentity {
	if s.identity != nil {
		return *s.identity
	}
	id := loadAgentDeviceIdentity()
	if strings.TrimSpace(id.DeviceID) == "" {
		if existing := strings.TrimSpace(s.state.DeviceID); existing != "" {
			// Migration: promote the existing session device_id to the permanent
			// identity instead of minting a new one.
			id.DeviceID = existing
		} else {
			id.DeviceID = "dev-" + uuid.NewString()
		}
		if strings.TrimSpace(id.CreatedAt) == "" {
			id.CreatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		if err := saveAgentDeviceIdentity(id); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] persist_device_identity failed error=%v", err))
		}
	}
	s.identity = &id
	return id
}

// AgentForwardedDeviceIDHeader 是 core → user-agent auth sync 时携带的
// installation 级 device_id(DEBT-13 Windows 身份分裂修复)。user-agent 收到
// 后经 AdoptCoreDeviceID 采用:已注册绑定属主的用户态拒绝换 id(换机语义,
// 会把注册态撕成两半);未注册则跟随 core,自身 identity 文件同步改写。
const AgentForwardedDeviceIDHeader = "X-Aliang-Core-Device-ID"

var agentDeviceIDPattern = regexp.MustCompile(`^dev-[A-Za-z0-9-]{1,128}$`)

// AdoptCoreDeviceID 让 user-agent 采用 core 推来的 installation 级 device_id。
//
// 背景(2026-11-29 真机定谳):Windows 上 core 以 SYSTEM 跑、状态在
// ProgramData;user-agent 在用户会话跑、状态在 ~/.aliang。两份 identity 各自
// 生成,device_id 不同——注册发生在用户态那份,mesh/roster/bridge 在 core
// 那份,roster 404、搭桥自动批准永远不触发。
//
// 规则:
//   - 空串:no-op(core 没推 / 旧版 core)
//   - 形态不合法(dev- 前缀/长度/字符):拒,不写盘
//   - 已注册并绑定属主(Registered && RegisteredUser!=""):拒——静默换 id
//     等于把已注册的设备撕成两个,宁可保持现状由人工处理
//   - 其余:采用,改写 state + identity 文件 + 内存缓存
//
// 调用方持 s.mu 外部调用即可(函数内自锁)。
func (s *AgentService) AdoptCoreDeviceID(deviceID string) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return nil
	}
	if !agentDeviceIDPattern.MatchString(deviceID) {
		return fmt.Errorf("adopt core device_id: malformed %q", deviceID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	own := strings.TrimSpace(s.state.DeviceID)
	if own == deviceID {
		return nil // 幂等
	}
	if s.state.Registered && strings.TrimSpace(s.state.RegisteredUser) != "" {
		return fmt.Errorf("adopt core device_id: device already registered as %q (own=%q core=%q); refusing to split registration state",
			s.state.RegisteredUser, own, deviceID)
	}
	id := agentDeviceIdentity{DeviceID: deviceID}
	if prev := loadAgentDeviceIdentity(); strings.TrimSpace(prev.CreatedAt) != "" {
		id.CreatedAt = prev.CreatedAt // 保留首建时间,身份只换 id 不换生日
	} else {
		id.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := saveAgentDeviceIdentity(id); err != nil {
		return fmt.Errorf("adopt core device_id: persist: %w", err)
	}
	s.identity = &id
	s.pinPermanentDeviceIDLocked()
	if err := s.saveStateLocked(); err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] adopt_core_device_id save_state_failed device_id=%s error=%v", deviceID, err))
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] adopt_core_device_id device_id=%s (previous=%s)", deviceID, own))
	return nil
}

// adoptCoreDeviceIDFromOwner 是 DEBT-13 的主落点(user-agent 侧主动拉)。
//
// 为什么不是「core 推」:core 形态的 auth sync 走 IPC handleSyncAgentAuth,
// 但没有任何调用方——222.1 日志实证 user-agent 每次 boot 都是
// boot_reconnect_fallback(「no session-owner sync received」)。推路径触发不了,
// 拉路径不依赖 core 配合。
//
// 流程:user-agent 启动时 GET {ALIANG_SESSION_OWNER_ADDR}/api/agent/status,
// 取 data.device_id(=core 的 installation 级身份),交给 AdoptCoreDeviceID
// (已注册拒换/未注册采用,规则见该函数)。owner 地址未配 / 不可达 / 响应
// 畸形 / 已注册被拒 → 一律静默降级(只记日志),绝不阻塞 boot——身份对齐是
// 增益,不是启动前置。
//
// 超时 2s:owner 在回环,正常毫秒级;不给慢 owner 拖 boot 的机会。
func (s *AgentService) adoptCoreDeviceIDFromOwner() error {
	// owner 地址:env 优先(core spawn 链注入);Windows 计划任务直接起
	// `aliang agent` 时 env 为空,回落默认管理面地址(回环 56431,user-agent 与
	// core 同机)。
	ownerBase := strings.TrimRight(strings.TrimSpace(os.Getenv(SessionOwnerAddrEnv)), "/")
	if ownerBase == "" {
		ownerBase = DefaultSessionOwnerAddr()
	}
	client := &http.Client{Timeout: 2 * time.Second}
	// 必须打 core-identity(不 proxy):/api/agent/status 在 core 管理面恒
	// proxyIfNeeded 到 user-agent,从这里拉会拿回自己的 status。
	resp, err := client.Get(ownerBase + "/api/agent/core-identity")
	if err != nil {
		logger.Info(fmt.Sprintf("[AGENT-BOOT] adopt_from_owner skipped reason=unreachable error=%v", err))
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logger.Info(fmt.Sprintf("[AGENT-BOOT] adopt_from_owner skipped reason=status_%d", resp.StatusCode))
		return nil
	}
	var envelope struct {
		Data struct {
			DeviceID string `json:"device_id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&envelope); err != nil {
		logger.Info(fmt.Sprintf("[AGENT-BOOT] adopt_from_owner skipped reason=malformed error=%v", err))
		return nil
	}
	coreID := strings.TrimSpace(envelope.Data.DeviceID)
	if coreID == "" {
		return nil // core 尚未解析出 device_id(未注册首启):no-op
	}
	if err := s.AdoptCoreDeviceID(coreID); err != nil {
		// 已注册被拒是预期态( Warn 级留痕,不升级为错误):两份注册态都有效
		// 时由人工决定归哪边。
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] adopt_from_owner rejected error=%v", err))
	}
	return nil
}

// pinPermanentDeviceIDLocked re-asserts the permanent device identity over the
// in-memory session state and (if present) the device record, discarding any
// device_id a remote exchange may have written. The device_id is owned by the
// client and must never be overridden by the server. Callers must hold s.mu.
func (s *AgentService) pinPermanentDeviceIDLocked() {
	id := s.permanentDeviceIdentityLocked()
	s.state.DeviceID = id.DeviceID
	if s.state.Device != nil {
		s.state.Device.ID = id.DeviceID
		s.state.Device.DeviceID = id.DeviceID
	}
}

type agentLaunchSpec struct {
	ToolID string
	Path   string
	Args   []string
}

func resolveAgentLaunchSpec(req models.AgentLaunchRequest) (*agentLaunchSpec, error) {
	toolID := strings.ToLower(strings.TrimSpace(req.Tool))
	if toolID == "" && strings.TrimSpace(req.CommandLine) != "" {
		toolID = "command"
	}

	switch toolID {
	case "codex", "claude", "claudecode", "opencode":
		tool, ok := findAgentTool(toolID)
		if !ok || !tool.Available {
			return nil, fmt.Errorf("%s is not available in PATH", toolID)
		}
		return &agentLaunchSpec{
			ToolID: tool.ID,
			Path:   tool.Path,
			Args:   normalizeArgs(req.Args),
		}, nil
	case "command":
		parts, err := shlex.Split(strings.TrimSpace(req.CommandLine))
		if err != nil {
			return nil, fmt.Errorf("invalid command line: %w", err)
		}
		if len(parts) == 0 {
			return nil, errors.New("command line is required")
		}
		path, err := exec.LookPath(parts[0])
		if err != nil {
			return nil, fmt.Errorf("command not found in PATH: %s", parts[0])
		}
		return &agentLaunchSpec{
			ToolID: "command",
			Path:   path,
			Args:   parts[1:],
		}, nil
	default:
		return nil, fmt.Errorf("unsupported tool: %s", req.Tool)
	}
}

func detectAgentTools() []models.AgentTool {
	return detectAgentToolsWith(lookPathCLI)
}

// detectAgentToolsWith 是 detectAgentTools 的可注入变体(测试用 lookPath 替身)。
// 对每个已安装的 CLI 追加探测 Version 与 Efforts——探测按二进制内容缓存,
// 稳态零开销;失败留空,视为「未知,不设限」。
func detectAgentToolsWith(lookPath func(string) (string, error)) []models.AgentTool {
	defs := []models.AgentTool{
		{ID: "codex", Name: "Codex", Command: "codex", Description: "OpenAI Codex CLI"},
		{ID: "claude", Name: "Claude Code", Command: "claude", Description: "Claude Code CLI"},
		{ID: "claudecode", Name: "Claude Code", Command: "claudecode", Description: "Claude Code CLI alias"},
		{ID: "opencode", Name: "OpenCode", Command: "opencode", Description: "OpenCode CLI"},
		// pi/gemini 目前仅检测+上报(尚无远程执行通道),供能力清单先行的设备画像。
		{ID: "pi", Name: "Pi", Command: "pi", Description: "Pi coding CLI（仅检测上报，远程执行尚未支持）"},
		{ID: "gemini", Name: "Gemini CLI", Command: "gemini", Description: "Gemini CLI（仅检测上报，远程执行尚未支持）"},
	}
	for i := range defs {
		if path, err := lookPath(defs[i].Command); err == nil {
			defs[i].Path = path
			defs[i].Available = true
		}
	}
	for i := range defs {
		if defs[i].ID == "codex" && defs[i].Available && !codexAppServerAvailable() {
			defs[i].Description = "OpenAI Codex CLI（app-server 不可用，将使用兼容模式）"
		}
	}
	for i := range defs {
		if defs[i].ID != "claudecode" || defs[i].Available {
			continue
		}
		if path, err := lookPath("claude"); err == nil {
			defs[i].Command = "claude"
			defs[i].Path = path
			defs[i].Available = true
			defs[i].Description = "Claude Code CLI via claude"
		}
	}
	for i := range defs {
		if !defs[i].Available {
			continue
		}
		defs[i].Version = probeCLIVersion(defs[i].Path)
		defs[i].Efforts = agentToolEffortLevels(defs[i].ID, defs[i].Path)
	}
	// MCP 能力清单:仅在 CLI 可用时采集(配置挂在不存在的 CLI 上没有意义);
	// claudecode 别名与 claude 同源同清单;opencode/pi/gemini 不采集。
	for i := range defs {
		if !defs[i].Available {
			continue
		}
		if mcp := mcpInventoryFor(defs[i].ID); len(mcp) > 0 {
			defs[i].MCPServers = mcp
		}
	}
	// 内置内核：跑在本进程里，不依赖任何外部 CLI，所以恒可用。必须放在
	// lookPath 循环之后——放进去会因找不到二进制而 Available=false；也不能进
	// 版本/effort 探测循环，probeCLIVersion("") 会白跑一次。
	//
	// Efforts 必须上报：内核从 2026-10-26 起经请求体 output_config.effort 传达
	// 档位（low/medium/high/xhigh/max，ultracode 归一为 max）。留空的话手机端
	// clampEffortToSupported 会把用户选的档静默降成默认，选择器又变成装饰。
	defs = append(defs, models.AgentTool{
		ID:          "agentcore",
		Name:        "Aliang Agent",
		Description: "内置 AI Agent（无需安装外部 CLI）",
		Available:   true,
		Efforts:     agentToolEffortLevels("agentcore", ""),
	})
	return defs
}

func findAgentTool(id string) (models.AgentTool, bool) {
	normalized := strings.ToLower(strings.TrimSpace(id))
	for _, tool := range detectAgentTools() {
		if tool.ID == normalized {
			return tool, true
		}
	}
	return models.AgentTool{}, false
}

func defaultAgentDeviceName() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return runtime.GOOS + " device"
	}
	return host
}

type agentRegisterPayload struct {
	DeviceID string `json:"device_id"`
}

type agentRegisterResponse struct {
	DeviceID   string                    `json:"device_id"`
	DeviceName string                    `json:"device_name"`
	Name       string                    `json:"name"`
	Platform   string                    `json:"platform"`
	Status     string                    `json:"status"`
	Device     *models.AgentDevice       `json:"device"`
	UserID     string                    `json:"user_id"`
	User       *models.AgentUserIdentity `json:"user"`
	CreatedAt  string                    `json:"created_at"`
	PairedAt   string                    `json:"paired_at"`
	BoundAt    string                    `json:"bound_at"`
	LastSeenAt string                    `json:"last_seen_at"`
}

type agentStatusSyncPayload struct {
	DeviceID              string                    `json:"device_id"`
	Status                string                    `json:"status"`
	DeviceName            string                    `json:"device_name"`
	Platform              string                    `json:"platform"`
	AgentVersion          string                    `json:"agent_version,omitempty"`
	Host                  string                    `json:"host,omitempty"`
	Capabilities          []string                  `json:"capabilities"`
	Tools                 []models.AgentTool        `json:"tools"`
	History               []models.AgentHistoryRoot `json:"history"`
	Projects              []models.AgentProject     `json:"projects"`
	VibeSessions          []models.AgentVibeSession `json:"vibe_sessions"`
	AuthorizedDirectories []string                  `json:"authorized_directories,omitempty"`
	StartedAt             string                    `json:"started_at"`
	CollectedAt           string                    `json:"collected_at,omitempty"`
}

type agentStatusSyncResponse struct {
	Status           string              `json:"status"`
	Device           *models.AgentDevice `json:"device"`
	ProjectCount     int                 `json:"project_count"`
	VibeSessionCount int                 `json:"vibe_session_count"`
}

func (s *AgentService) registerAndSyncLocked() error {
	return s.registerAndSyncLockedWithAuthorization("")
}

func (s *AgentService) registerAndSyncLockedWithAuthorization(authHeader string) error {
	return s.registerAndSyncLockedWithUserContext(authHeader, "")
}

func (s *AgentService) registerAndSyncLockedWithUserContext(authHeader string, userKey string) error {
	s.ensureDeviceIdentityLocked()

	cfg := config.GetGlobalConfig()
	if cfg == nil || strings.TrimSpace(cfg.AgentBaseURL()) == "" {
		s.state.Registered = false
		s.state.RemoteConnected = false
		s.state.LastSyncStatus = "agent_server_not_configured"
		s.state.LastSyncMessage = "Agent server is not configured."
		return s.saveStateLocked()
	}

	authHeader = s.effectiveUserAuthorizationLocked(authHeader)
	// Registration requires a valid aliang JWT — it is the sole identity source
	// for binding a device to an owner. No JWT → login_required. NEVER fall back
	// to an admin-console / platform identity (that is what bound devices to
	// platform_admin when the agent started before the JWT was loaded). The
	// agent retries on the next sync once the JWT is available; identity
	// mismatch against an existing binding is gated by rebindGateLocked.
	if authHeader == "" {
		s.state.Enabled = false
		s.state.Registered = false
		s.state.RemoteConnected = false
		s.state.LastSyncStatus = "login_required"
		s.state.LastSyncMessage = "Log in before registering this device with the agent server."
		logger.Info(fmt.Sprintf("[AGENT-BOOT] register_sync skipped reason=login_required device_id=%s agent_server=%s register_url=%s",
			s.state.DeviceID,
			currentAgentServerURL(),
			agentRegisterURLForLog(),
		))
		return s.saveStateLocked()
	}
	currentUserKey := agentRegistrationUserKey(userKey, authHeader)
	// 换绑闸(NET-01 验收②,真实链路唯一入口):跨账号登录必须经属主两阶段
	// 批准,闸返回哨兵即中止——不发 register。详见 rebindGateLocked。
	if err := s.rebindGateLocked(currentUserKey); err != nil {
		s.saveStateLockedWarned("registerAndSync.rebind_gate")
		return err
	}

	endpoint := cfg.GetAgentDeviceRegisterURL()
	payload := buildAgentRegisterPayload(s.state.DeviceID)
	logger.Info(fmt.Sprintf("[AGENT-BOOT] register_sync begin endpoint=%s device_id=%s",
		sanitizeAgentEndpoint(endpoint),
		s.state.DeviceID,
	))
	raw, err := s.callAgentServer(http.MethodPost, endpoint, payload, authHeader)
	if err != nil {
		if isDeviceIDAlreadyBoundError(err) {
			// The device_id is permanent and client-owned: never rotate it. The
			// server already holds a binding for this id; surface a conflict so
			// the operator can resolve it (unbind / re-login) instead of
			// fragmenting device history with a fresh id.
			s.pinPermanentDeviceIDLocked()
			s.state.Registered = false
			s.state.RemoteConnected = false
			s.state.LastSyncStatus = "device_id_conflict"
			s.state.LastSyncMessage = "Device is bound to a different account. Updated servers transfer ownership automatically on the next register; on older servers, unbind this device from the original account (phone → device → delete) first."
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] register_sync device_id_conflict keeping_device_id device_id=%s", s.state.DeviceID))
			s.saveStateLockedWarned("registerAndSync.device_id_conflict")
			return err
		}
	}
	if err != nil {
		if classifyRegisterFailure(err) {
			// 瞬时链路故障（5xx/408/429/超时/DNS/连接拒绝）：不推翻内存注册态。
			// Registered/Enabled/RemoteConnected 保持原值——合理的 Registered=false
			// 写点只有"服务端明确拒绝"（401/409 等）与"凭据缺失"，网络抖动不是。
			// 状态与消息由调用方落盘（enable 路径 enable_failed / sync 路径
			// server_unavailable），此处不重复 save，避免双写竞写。
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] register_sync transient_failure keeping_registration device_id=%s registered=%t error=%v",
				s.state.DeviceID, s.state.Registered, err))
			return err
		}
		s.state.Registered = false
		s.state.RemoteConnected = false
		return err
	}

	var resp agentRegisterResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	device := normalizeRegisteredAgentDevice(resp, s.state.DeviceID)
	// device_id is client-owned and permanent: ignore a mismatched response id.
	s.pinPermanentDeviceIDLocked()
	device.ID = s.state.DeviceID
	device.DeviceID = s.state.DeviceID
	s.state.RegisteredUser = currentUserKey
	// 绑定归属两份同步:RegisteredUser 是闸的参照,LastBoundUser 是登出后仍
	// 保留的展示值。注册成功即视为一次完整绑定,两者同源。
	s.state.LastBoundUser = currentUserKey
	s.state.Device = device
	s.state.Enabled = true
	s.state.Registered = true
	s.state.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	s.state.LastSyncStatus = "connecting"
	s.state.LastSyncMessage = ""
	// 注册成功是 ok 转换沿：复位 owner 拒绝通知沿，使下一次凭据拒绝能再次上报。
	resetOwnerAuthRejectedNotify()
	logger.Info(fmt.Sprintf("[AGENT-BOOT] register_sync registered device_id=%s agent_server=%s register_url=%s auth=user_jwt",
		s.state.DeviceID,
		currentAgentServerURL(),
		agentRegisterURLForLog(),
	))
	if err := s.saveStateLocked(); err != nil {
		return err
	}
	if err := s.syncAgentInventoryLocked("register"); err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] inventory_sync failed reason=register device_id=%s error=%v", s.state.DeviceID, err))
		var authRejected agentUserAuthRejectedError
		if errors.As(err, &authRejected) {
			return err
		}
	}
	return nil
}

// rebindGateLocked 是换绑闸(NET-01 验收②):registerAndSyncLockedWithUserContext
// 在发起 register 前的唯一身份校验点。语义(按序):
//   - 同账号(RegisteredUser==currentUserKey):若 pending/approved 残留则清掉
//     (属主回到自己账号/同账号身份修正),return nil 继续正常 register;
//   - 首次注册(currentUserKey=="" / RegisteredUser==""):无换绑语义,return nil。
//     登出后 RegisteredUser 为空——登出已向服务端 release,属主主动放弃绑定,
//     此时登录另一账号按新绑定放行(不回退到 LastBoundUser);
//   - 跨账号且 pending==currentUserKey 且 approved:属主已批准→消费批准
//     (清 pending/approved,按旧语义清 Device/Registered/RemoteConnected),
//     return nil,继续 register 完成切换;
//   - 其余跨账号:若 pending!=currentUserKey(首置或被第三账号改写)→置
//     pending=currentUserKey、approved=false、LastSyncStatus="rebind_pending",
//     Enabled=false、RemoteConnected=false,异步断远端(只在首置/改写转变沿
//     spawn,重复触发不重复 spawn);
//   - 返回哨兵 errRebindPending,调用方直接 return,不发 register。
//
// Caller holds s.mu. forceDisconnectRemote 只取 wsMu,与 s.mu 无交集,go 异步安全。
func (s *AgentService) rebindGateLocked(currentUserKey string) error {
	currentUserKey = strings.TrimSpace(currentUserKey)
	registeredUser := strings.TrimSpace(s.state.RegisteredUser)
	if currentUserKey == "" || registeredUser == "" {
		// 从未绑定 / 已登出(服务端已 release):没有换绑语义,首次注册放行。
		return nil
	}
	if registeredUser == currentUserKey {
		// 同账号:清掉可能残留的 pending/approved(属主回登录自己账号)。
		if s.state.PendingRebindUser != "" || s.state.PendingRebindApproved {
			logger.Info(fmt.Sprintf("[AGENT-BOOT] identity_changed rebind_cleared_same_account registered_user=%s device_id=%s",
				registeredUser, s.state.DeviceID))
			s.state.PendingRebindUser = ""
			s.state.PendingRebindApproved = false
			if err := s.saveStateLocked(); err != nil {
				logger.Warn(fmt.Sprintf("[AGENT-BOOT] identity_changed rebind_cleared_same_account save_failed error=%v", err))
			}
		}
		return nil
	}
	if strings.TrimSpace(s.state.PendingRebindUser) == currentUserKey && s.state.PendingRebindApproved {
		// 属主已批准该账号换绑:消费批准,清注册态,让随后的 register 完成切换。
		s.state.PendingRebindUser = ""
		s.state.PendingRebindApproved = false
		s.state.Device = nil
		s.state.Registered = false
		s.state.RemoteConnected = false
		s.state.RegisteredUser = ""
		// 换绑被批准并消费:新账号即刻成为绑定归属。后续若再登录第三个账号,
		// 闸以它为参照判定为跨账号。
		s.state.LastBoundUser = currentUserKey
		if err := s.saveStateLocked(); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] register_sync rebind_approved_consumed save_failed error=%v", err))
		}
		logger.Info(fmt.Sprintf("[AGENT-BOOT] register_sync rebind_approved_consumed device_id=%s new_user=%s",
			s.state.DeviceID, currentUserKey))
		return nil
	}
	if strings.TrimSpace(s.state.PendingRebindUser) != currentUserKey {
		// 首置或被第三账号改写:搁置,等属主确认。只在转变沿 spawn 断连。
		logger.Info(fmt.Sprintf("[AGENT-BOOT] register_sync rebind_pending registered_user=%s current_user=%s device_id=%s",
			registeredUser, currentUserKey, s.state.DeviceID))
		s.state.PendingRebindUser = currentUserKey
		s.state.PendingRebindApproved = false
		s.state.LastSyncStatus = "rebind_pending"
		s.state.LastSyncMessage = "Login identity differs from the account this device is bound to. Confirm the rebind on this device to continue."
		s.state.Enabled = false
		s.state.RemoteConnected = false
		if err := s.saveStateLocked(); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] register_sync rebind_pending save_failed error=%v", err))
		}
		go s.forceDisconnectRemote("rebind_pending")
	}
	return errRebindPending
}

func isDeviceIDAlreadyBoundError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "device_id_already_bound") {
		return true
	}
	return strings.Contains(text, "returned 409") &&
		strings.Contains(text, "device") &&
		strings.Contains(text, "already") &&
		strings.Contains(text, "bound")
}

// Windows 的 winsock 真实错误码。Go 的 windows syscall 包没把 WSA* 别名为
// ECONN* 占位常量（那些是 APPLICATION_ERROR 派生值，与真实错误码永不相等，
// errors.Is 恒 false），只能按数值比对。
const (
	wsaEConnRefused syscall.Errno = 10061
	wsaEConnReset   syscall.Errno = 10054
	wsaEConnAborted syscall.Errno = 10053
	wsaETimedOut    syscall.Errno = 10060
)

// isWindowsConnRefusedLike 报告 errno 是否为 Windows 的连接类瞬态错误。
func isWindowsConnRefusedLike(errno syscall.Errno) bool {
	switch errno {
	case wsaEConnRefused, wsaEConnReset, wsaEConnAborted, wsaETimedOut:
		return true
	}
	return false
}

// classifyRegisterFailure 判定注册失败是否为瞬时类（不应推翻内存注册态）：
//   - 5xx / 408 / 429：服务端故障或过载，与 NotifyOwnerAuthRejected 的
//     "≥500 保留沿重试 / 408+429 保留" 语义一致；
//   - 传输层错误（超时/DNS/连接拒绝/reset 等）：复用 isRetryableAgentAuthSyncError
//     的标记集；
//   - 本地 401 退避（agentChannelBackoffError）：请求没发出去，等价瞬时；
//   - 类型化 401、其余 4xx（400/403/409…）、device_id 冲突：非瞬时，保持既有
//     Registered=false 语义。
//
// 2026-10-08 生产事故：47 秒链路故障窗内 502/超时把内存 Registered 翻成
// false，已成功的注册被后续超时回滚，WS 循环将 unregistered 当终态退出并
// 落盘，造成 16 小时静默离线。网络抖动不是注销理由。
func classifyRegisterFailure(err error) bool {
	if err == nil {
		return false
	}
	var rejected agentUserAuthRejectedError
	if errors.As(err, &rejected) {
		return false
	}
	// 本地 401 退避 = 这次调用根本没发出去（allow() 在发请求前就拦下了），
	// 等价于瞬时链路故障，不构成注销理由。排在 typed 401 判定之后是防御性
	// 排序：当前两类错误互不包裹（401 只产自响应分支、backoff 只产自本地
	// 闸门），但一旦未来同一条 wrap 链同时含两者，必须 401 优先——真凭据
	// 拒绝不得被降格成瞬时。
	if isAgentChannelBackoffError(err) {
		return true
	}
	var statusErr agentServerStatusError
	if errors.As(err, &statusErr) {
		return statusErr.status >= http.StatusInternalServerError ||
			statusErr.status == http.StatusRequestTimeout ||
			statusErr.status == http.StatusTooManyRequests
	}
	// 连接类瞬态错误走结构化判定：Windows 错误文本不带 Unix 标记字样
	// （拒绝="actively refused it"、重置="forcibly closed by the remote
	// host"），字符串嗅探跨平台漏判；且 Windows 的 syscall.ECONNREFUSED 等
	// 是 APPLICATION_ERROR 派生占位常量，errors.Is 恒 false——必须解出
	// Errno 按数值比对 WSA 码；Unix 侧 errors.Is 直配各自平台的 ECONNREFUSED。
	var errno syscall.Errno
	if errors.As(err, &errno) &&
		(errno == syscall.ECONNREFUSED || isWindowsConnRefusedLike(errno)) {
		return true
	}
	return isRetryableAgentAuthSyncError(err)
}

func (s *AgentService) callAgentServer(method string, endpoint string, payload interface{}, authHeader string) ([]byte, error) {
	return s.callAgentServerWithAuthorization(method, endpoint, payload, effectiveAgentRegisterAuthHeader(authHeader))
}

func (s *AgentService) callAgentServerWithAuthorization(method string, endpoint string, payload interface{}, authHeader string) ([]byte, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, errors.New("agent server endpoint is empty")
	}
	if !agentChannelHealthInstance.allow(endpoint, authHeader) {
		// 退避窗口内直接返回，不发请求。
		//
		// 边界（别"修"成自愈）：进入退避之前，下面的 401 分支已经做过一次
		// refresh-once，所以这个错误**不是**新的凭据过期证据。任何自愈链
		// （recoverOrExpireAfterRegisterAuthRejection）都不能拿它再触发一次
		// 刷新——那会把每次退避命中都变成一次刷新风暴。它只按瞬时故障处理：
		// 不推翻注册态、不覆盖上一次的同步状态、只留一条可查的日志。
		return nil, agentChannelBackoffError{endpoint: sanitizeAgentEndpoint(endpoint)}
	}

	raw, err := s.doCallAgentServer(method, endpoint, payload, authHeader)
	if err == nil {
		agentChannelHealthInstance.recordSuccess(endpoint)
		return raw, nil
	}
	var rejected agentUserAuthRejectedError
	if !errors.As(err, &rejected) {
		return nil, err
	}

	// 401：本地续期一次再重试一次（spec §3.4.1）。
	// 刻意不用 RequestUserAgentSyncAfterAuth：那条路自己会走 callAgentServer 的
	// 注册路径，同步调用会在这里递归。本地刷新 token 不经过 server 调用，安全。
	rejectedAuth := authHeader
	// 转发凭据优先重试(2026-11-20 0.196 inbox 24h 循环终案):通道鉴权头来自
	// 进程 auth store(boot 发放,24h TTL),到期后下方续期按「临近过期」记账
	// 拒转已失效 token;而 owner 经 /api/agent/sync 推送的转发凭据恒为当前有
	// 效会话——同分钟内 status 同步(转发凭据)200 / inbox(进程 store)401
	// 双实证。与被拒头不同 → 先用转发凭据重试一次;它也被拒才落入本地续期。
	if forwarded := s.forwardedCredentialIfDifferent(rejectedAuth); forwarded != "" {
		rawF, errF := s.doCallAgentServer(method, endpoint, payload, forwarded)
		if errF == nil {
			agentChannelHealthInstance.recordSuccess(endpoint)
			logger.Info(fmt.Sprintf("[AGENT-CHANNEL] 401 recovered with forwarded credential endpoint=%s", sanitizeAgentEndpoint(endpoint)))
			return rawF, nil
		}
		var rejectedF agentUserAuthRejectedError
		if errors.As(errF, &rejectedF) {
			// 转发凭据同样被远端拒绝:指纹记账以最后一次真实被拒头为准。
			rejectedAuth = forwarded
		}
		// 非凭据类失败(网络/5xx)不清账,继续走下方本地续期重试。
	}
	fresh, refreshErr := agentChannelRefreshHeader()
	if refreshErr == nil && strings.TrimSpace(fresh) != "" && strings.TrimSpace(fresh) != strings.TrimSpace(authHeader) {
		raw2, err2 := s.doCallAgentServer(method, endpoint, payload, fresh)
		if err2 == nil {
			agentChannelHealthInstance.recordSuccess(endpoint)
			logger.Info(fmt.Sprintf("[AGENT-CHANNEL] 401 recovered after refresh endpoint=%s", sanitizeAgentEndpoint(endpoint)))
			return raw2, nil
		}
		var rejected2 agentUserAuthRejectedError
		if !errors.As(err2, &rejected2) {
			// 第二次失败不是凭据问题（网络/服务端异常），不能记成 401：
			// 否则会把网络抖动算进凭据退避，还会触发误导性的「凭据过期」告警。
			return nil, err2
		}
		rejectedAuth = fresh
	} else if refreshErr != nil {
		logger.Warn(fmt.Sprintf("[AGENT-CHANNEL] 401 本地续期失败，不重试 endpoint=%s: %v",
			sanitizeAgentEndpoint(endpoint), refreshErr))
		// 本地刷新通道自身失败 = agent 侧永远无法自救,同样请求 owner 恢复链
		// (带指纹去重,与未轮转分支共用一枚闸)。
		s.NotifyOwnerAuthRejectedForChannel(agentChannelAuthFingerprint(rejectedAuth))
	} else {
		logger.Warn(fmt.Sprintf("[AGENT-CHANNEL] 401 续期未轮转凭据（token 未临近过期，或被服务端吊销但未过期），不重试 endpoint=%s",
			sanitizeAgentEndpoint(endpoint)))
		// 2026-10-31 生产事故(transfer 401 持续):「吊销但未过期」时本地续期
		// 永远返回同头,这条分支曾是通道 401 的死胡同——用户重登、core 两次
		// auth_sync success 都救不了它。通知 owner 走恢复链(真刷新+经
		// /api/agent/sync 重推),指纹去重保证退避循环不会变成恢复链风暴:
		// 同一凭据指纹只触发一次;owner 重推后指纹变化,若仍 401 会再次武装。
		s.NotifyOwnerAuthRejectedForChannel(agentChannelAuthFingerprint(rejectedAuth))
	}
	agentChannelHealthInstance.record401(endpoint, rejectedAuth)
	return nil, err
}

// doCallAgentServer 实际出站逻辑;设备身份头恒附(DeviceID 非空即设)——
// 设备侧对 PhoneServer 的一切请求必须自报设备身份,任何「按路径省设备头」
// 的选项形态都被禁止(2026-11-29 Phase 0 拆除 101327e4 的 omitDeviceIDHeader:
// 它把形状围栏旁路成了零闸任意 B→C 写通道)。
func (s *AgentService) doCallAgentServer(method string, endpoint string, payload interface{}, authHeader string) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	authHeader = strings.TrimSpace(authHeader)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if deviceID := strings.TrimSpace(s.state.DeviceID); deviceID != "" {
		req.Header.Set("X-Aliang-Device-ID", deviceID)
	}
	// Identity is carried solely by the standard `Authorization: <aliang JWT>`
	// header above. The PhoneServer decodes it (shared HS256 secret) → canonical
	// user_id, so the device binds to the real account and stays in sync with the
	// phone. The legacy X-Aliang-User-* headers were intentionally dropped: they
	// produced synthetic `agent_user_<sha1(key)>` accounts that drifted from the
	// logged-in user whenever the key changed, hiding devices from the phone.
	logger.Info(fmt.Sprintf("[AGENT-BOOT] agent_server_call begin method=%s endpoint=%s has_auth=%t device_id=%s",
		method,
		sanitizeAgentEndpoint(endpoint),
		strings.TrimSpace(req.Header.Get("Authorization")) != "",
		req.Header.Get("X-Aliang-Device-ID"),
	))
	resp, err := s.client.Do(req)
	if err != nil {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] agent_server_call failed method=%s endpoint=%s error=%v", method, sanitizeAgentEndpoint(endpoint), err))
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] agent_server_call non_2xx method=%s endpoint=%s status=%d", method, sanitizeAgentEndpoint(endpoint), resp.StatusCode))
		if resp.StatusCode == http.StatusUnauthorized {
			// 2026-12-03 transfer inbox 死循环终案:空 auth 头(store 空、转发
			// 凭据在)的 401 曾落成 agentServerStatusError——整条恢复链(转发
			// 凭据重试→本地续期→owner 通知)被短路,inbox 每 20-40s 刷 401
			// 永不恢复。服务端的 401 就是凭据拒绝,与请求方带没带头无关:
			// 恒判 authRejected,进恢复链。register 路径语义不变(两类错误
			// 经 classifyRegisterFailure 同判 false=Registered=false)。
			return nil, agentUserAuthRejectedError{status: resp.StatusCode, body: string(raw)}
		}
		return nil, agentServerStatusError{status: resp.StatusCode, body: string(raw)}
	}
	logger.Info(fmt.Sprintf("[AGENT-BOOT] agent_server_call success method=%s endpoint=%s status=%d", method, sanitizeAgentEndpoint(endpoint), resp.StatusCode))
	return unwrapAgentServerData(raw)
}

// registerAuthRecoveryInFlight prevents a register-auth-rejection recovery from
// recursing into itself. A successful RefreshSession fires the auth-success hook
// (handleAuthRefreshed → SyncNow → registerAndSyncLockedWithUserContext); if that
// re-register 401s again we must NOT start another recovery — that loops
// refresh→re-register→401→recover→refresh. The try-lock fails for the re-entrant
// call on the same goroutine stack, so the inner 401 becomes a plain failure
// resolved by the outer (in-flight) recovery.
var registerAuthRecoveryInFlight sync.Mutex

// recoverOrExpireAfterRegisterAuthRejection handles a register-path 401 by
// attempting a recovery refresh before wiping the session. No-op for any error
// that is not an agentUserAuthRejectedError. MUST run without s.mu held: a
// successful RefreshSession fires the auth-success hook whose handler
// re-acquires s.mu (SyncNowWithUserContext → registerAndSyncLockedWithUserContext).
func (s *AgentService) recoverOrExpireAfterRegisterAuthRejection(err error) {
	var rejected agentUserAuthRejectedError
	if !errors.As(err, &rejected) {
		return
	}
	if !registerAuthRecoveryInFlight.TryLock() {
		logger.Info("[AGENT-BOOT] register_auth_rejection recovery skipped reason=reentrancy_guarded")
		return
	}
	defer registerAuthRecoveryInFlight.Unlock()
	logger.Info(fmt.Sprintf("[AGENT-BOOT] register_auth_rejection recovery_begin status=%d", rejected.status))
	if IsUserAgentRuntime() {
		logger.Warn("[AGENT-BOOT] register_auth_rejection delegated_to_session_owner")
		NotifyOwnerAuthRejected(agentAuthRejectedReasonRegister)
		return
	}
	auth.RecoverOrExpireLocalSession("agent server rejected user authorization")
}

// agentOwnerNotifyTimeout bounds the credential-rejected notification POST to
// the session owner. The notify path is an add-on to a call site that has
// already decided to disable the agent — it must never block it for long.
const agentOwnerNotifyTimeout = 2 * time.Second

// 拒绝原因常量：register 路径与 WS 握手路径各一个，owner 侧仅用于日志区分。
const (
	agentAuthRejectedReasonRegister = "agent_register_rejected"
	agentAuthRejectedReasonWS       = "agent_ws_rejected"
	// 通道(transfer/REST)401 且本地续期未轮转(吊销但未过期)时使用——
	// 2026-10-31 生产事故(transfer 401 持续)新增,见
	// NotifyOwnerAuthRejectedForChannel。
	agentAuthRejectedReasonChannel = "agent_channel_rejected"
)

var (
	ownerAuthRejectedNotifyMu    sync.Mutex
	ownerAuthRejectedNotifyFired bool
)

// agentOwnerNotifyClient 使用独立的 2s 超时，不复用 agentHTTPTimeout（8s）的
// 常规 client，避免 owner 短暂无响应时拖慢拒绝路径。
var agentOwnerNotifyClient = &http.Client{Timeout: agentOwnerNotifyTimeout}

// sessionOwnerAuthRejectedNotify 是 owner 侧 /api/auth/agent-auth-rejected
// 端点的请求契约（见 auth_handler.go 的 agentAuthRejectedRequest）。
type sessionOwnerAuthRejectedNotify struct {
	Reason     string `json:"reason"`
	DeviceID   string `json:"device_id"`
	ObservedAt int64  `json:"observed_at"` // unix seconds
	Generation int64  `json:"generation"`  // 0 = agent could not read a generation
}

// ownerAuthRejectedNotifyResponse 是 owner 端应答的解析契约。owner 端真实
// 应答是 common.Success 包裹的 envelope（data.applied/data.ignored）；顶层
// applied/ignored 字段兼容无 envelope 的裸形应答 `{"applied":bool,...}`。
type ownerAuthRejectedNotifyResponse struct {
	Code int `json:"code"`
	Data struct {
		Applied bool   `json:"applied"`
		Ignored string `json:"ignored"`
	} `json:"data"`
	Applied bool   `json:"applied"`
	Ignored string `json:"ignored"`
}

// applied 返回通知是否被 owner 应用（envelope 优先，裸形回退）。
func (r *ownerAuthRejectedNotifyResponse) applied() bool {
	return r.Data.Applied || r.Applied
}

// ignored 返回未应用原因（envelope 优先，裸形回退）。
func (r *ownerAuthRejectedNotifyResponse) ignored() string {
	if r.Data.Ignored != "" {
		return r.Data.Ignored
	}
	return r.Ignored
}

// NotifyOwnerAuthRejected 把"凭据被远端拒绝"沿转换沿通知 session owner，
// owner 走 SoftExpired 恢复链（POST {owner}/api/auth/agent-auth-rejected）。
// 转换沿幂等，消耗语义以 applied 为准：只有 owner 确认应用（2xx 且应答
// data.applied=true）、或 4xx 永久性契约错误（400/404 等，重试无意义）才
// 置位消耗；2xx 但 applied=false（stale_notification/rate_limited 等——
// 通知已送达但 owner 未应用）、传输错误、5xx、408/429、body 序列化失败、
// 应答不可解析一律保留沿，留待下一次 401 重试通知——owner 短暂不可达或
// 暂不应用不得造成永久静默，也不得丢掉 60s 去重窗口内的新真问题（生产
// 实证 2026-09-22 12:44：agent 把任何 2xx 都当成功消耗沿，而 owner 恒回
// applied=false，通知链 dead-on-arrival）。重试节奏有上界：受 register/WS
// 拒绝路径的重试周期与 owner 侧 60s 去重窗口约束。发送前的置位检查属尽力
// 去重：检查与消耗之间存在窗口，最坏并发双发由 owner 60s 去重与恢复链幂等
// 吸收；发送后按结果处置；注册成功后复位（见
// registerAndSyncLockedWithUserContext）；owner 地址为空或非 agent 运行时
// 静默跳过（降级为既有行为：agent 自禁，等 owner 侧自身判定）。错误只记
// 日志不外抛——通知是附加动作，绝不改变被拒路径原有的自禁/return 行为。
func NotifyOwnerAuthRejected(reason string) {
	if !IsUserAgentRuntime() {
		return
	}
	ownerBase := strings.TrimRight(strings.TrimSpace(os.Getenv(SessionOwnerAddrEnv)), "/")
	if ownerBase == "" {
		return
	}
	ownerAuthRejectedNotifyMu.Lock()
	if ownerAuthRejectedNotifyFired {
		ownerAuthRejectedNotifyMu.Unlock()
		return
	}
	ownerAuthRejectedNotifyMu.Unlock()

	postOwnerAuthRejectedNotify(ownerBase, sessionOwnerAuthRejectedNotify{
		Reason:     reason,
		DeviceID:   currentAgentDeviceIDForNotify(),
		ObservedAt: time.Now().Unix(),
		Generation: currentSessionGenerationForNotify(),
	}, reason, consumeOwnerAuthRejectedNotifyEdge)
}

// postOwnerAuthRejectedNotify 把「凭据被远端拒绝」通知 POST 给 session owner,
// 并按应答处置调用方的沿:applied=true 或永久 4xx → consumeEdge()(消耗);
// 传输错 / 5xx / 408/429 / applied=false / 应答不可解析 → 不调 consumeEdge
// (沿保留)。payload 由调用方构造——sender 不得静态引用 currentAgentDeviceID
// ForNotify 之类会牵出 GetSharedAgentService 的取值路径,否则从包级 var
// agentTransferFetchInbox 出发的初始化依赖链会成环(2026-10-31 实测)。
// register/WS 与通道两条通知路径共用本 sender,各自持有独立的沿。
func postOwnerAuthRejectedNotify(ownerBase string, payload sessionOwnerAuthRejectedNotify, reason string, consumeEdge func()) {
	raw, err := json.Marshal(payload)
	if err != nil {
		// 序列化失败不消耗沿：下次 401 重试通知会重新构建并重试。
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected marshal_failed reason=%s edge=retained will_retry=true error=%v", reason, err))
		return
	}
	resp, err := agentOwnerNotifyClient.Post(ownerBase+"/api/auth/agent-auth-rejected", "application/json", bytes.NewReader(raw))
	if err != nil {
		// 传输错误（owner 不可达/超时）不消耗沿：短暂不可达不应造成永久静默。
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected failed reason=%s owner=%s edge=retained will_retry=true error=%v", reason, ownerBase, err))
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		// 2xx 只说明通知送达；是否消耗沿以 applied 为准。
		var parsed ownerAuthRejectedNotifyResponse
		if err := json.Unmarshal(body, &parsed); err != nil || parsed.Code != 0 {
			// 应答不可解析：无法确认 owner 已应用，保守保留沿（重复上报由
			// owner 侧 60s 去重与恢复链幂等吸收）。
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected unreadable_response reason=%s owner=%s status=%d edge=retained will_retry=true response=%s",
				reason, ownerBase, resp.StatusCode, strings.TrimSpace(string(body))))
		} else if parsed.applied() {
			consumeEdge()
			logger.Info(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected sent reason=%s status=%d applied=true edge=consumed response=%s",
				reason, resp.StatusCode, strings.TrimSpace(string(body))))
		} else {
			// applied=false（stale_notification/rate_limited 等）：通知已送达
			// 但未被应用——保留沿，下一个 401 重试再上报。
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected not_applied reason=%s owner=%s status=%d applied=false ignored=%s edge=retained will_retry=true",
				reason, ownerBase, resp.StatusCode, parsed.ignored()))
		}
	case resp.StatusCode >= 500:
		// owner 端临时故障：保留沿，下次 401 重试通知再试。
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected server_error reason=%s owner=%s status=%d edge=retained will_retry=true",
			reason, ownerBase, resp.StatusCode))
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests:
		// 408/429 是可重试的临时拒绝（owner 过载/限流）：保留沿，下次 401
		// 重试通知再试。本端点承诺不引入 4xx 鉴权闸门；若未来引入，
		// 401/403 必须加入保留分支。
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected retryable_rejection reason=%s owner=%s status=%d edge=retained will_retry=true",
			reason, ownerBase, resp.StatusCode))
	default:
		// 其余非 2xx/5xx（400/404 等）：请求已送达但被按契约永久拒绝，
		// 重试无意义——消耗沿。
		consumeEdge()
		logger.Warn(fmt.Sprintf("[AGENT-BOOT] owner_notify_auth_rejected permanent_rejection reason=%s owner=%s status=%d edge=consumed response=%s",
			reason, ownerBase, resp.StatusCode, strings.TrimSpace(string(body))))
	}
}

// consumeOwnerAuthRejectedNotifyEdge 置位转换沿（消耗）：仅在 owner 确认
// 应用（2xx 且 data.applied=true）或已判定为 4xx 永久性契约错误时调用。
// 置位动作放在 POST 之后而非之前——首次尝试失败（owner 不可达/5xx/
// applied=false）时沿保留，下一次 401 拒绝路径仍会重试通知。
func consumeOwnerAuthRejectedNotifyEdge() {
	ownerAuthRejectedNotifyMu.Lock()
	defer ownerAuthRejectedNotifyMu.Unlock()
	ownerAuthRejectedNotifyFired = true
}

// —— 通道(transfer/REST)专用通知 ——————————————————————————————————————
// 2026-10-31 生产事故(transfer 401 持续):用户重登后 core 两次 auth_sync
// success,但 transfer 客户端的本地续期被「未临近过期/被吊销但未过期」闸门
// 短路(ensureFreshRegisterAuthHeaderForPush 只看 ExpiresIn),同一头原样返回,
// owner 的恢复链(真刷新+经 /api/agent/sync 重推)从未被触发,通道 401 无限
// 退避。NotifyOwnerAuthRejectedForChannel 是通道 401 触达恢复链的入口,带
// 指纹去重:同一凭据指纹只触发一次(退避循环不得变成恢复链风暴);凭据被
// 替换(指纹变化)重新武装——owner 重推的新凭证若仍被拒,允许再次请求恢复。
// 沿语义与 NotifyOwnerAuthRejected 相同(applied/永久 4xx 消耗;传输错/5xx/
// 408/429/applied=false/不可解析保留),但与 register/WS 的转换沿互相独立,
// 互不抢占。非 agent 运行时或 owner 地址为空静默跳过(降级为既有行为)。
var (
	ownerChannelNotifyMu          sync.Mutex
	ownerChannelNotifyFingerprint string
	ownerChannelNotifyConsumed    bool
)

func (s *AgentService) NotifyOwnerAuthRejectedForChannel(fingerprint string) {
	if !IsUserAgentRuntime() {
		return
	}
	ownerBase := strings.TrimRight(strings.TrimSpace(os.Getenv(SessionOwnerAddrEnv)), "/")
	if ownerBase == "" {
		return
	}
	ownerChannelNotifyMu.Lock()
	if fingerprint != ownerChannelNotifyFingerprint {
		ownerChannelNotifyFingerprint = fingerprint
		ownerChannelNotifyConsumed = false
	}
	if ownerChannelNotifyConsumed {
		ownerChannelNotifyMu.Unlock()
		return
	}
	ownerChannelNotifyMu.Unlock()
	// 设备号取进程本地 state(不碰 GetSharedAgentService——见
	// postOwnerAuthRejectedNotify 的成环注释);未注册时为空串,owner 对
	// 空 device_id 的通知按 generation+时间窗校验,可正常应用。
	payload := sessionOwnerAuthRejectedNotify{
		Reason:     agentAuthRejectedReasonChannel,
		DeviceID:   s.currentAgentDeviceIDForChannelNotify(),
		ObservedAt: time.Now().Unix(),
		Generation: currentSessionGenerationForNotify(),
	}
	postOwnerAuthRejectedNotify(ownerBase, payload, agentAuthRejectedReasonChannel, func() {
		ownerChannelNotifyMu.Lock()
		defer ownerChannelNotifyMu.Unlock()
		// 指纹未变才消耗:沿与指纹绑定,指纹变化即重新武装。
		if fingerprint == ownerChannelNotifyFingerprint {
			ownerChannelNotifyConsumed = true
		}
	})
}

// currentAgentDeviceIDForChannelNotify 通道通知专用的设备号读取:与
// currentAgentDeviceIDForNotify 语义一致,但只读本进程 state,不走
// GetSharedAgentService(保持通知路径在包级 var 初始化依赖图之外)。
//
// 锁纪律(2026-11-22 生产死锁定案):本函数会被 401 闸门 callAgentServerWith
// Authorization 在「SyncNowWithUserContext 持 s.mu 的 register 路径」内调用
// ——非重入锁二次加锁即同 goroutine 永久 park、整把锁焊死(当日 /api/agent/
// status|sync|disable 全部无限挂死、goroutine 以 +12/min 线性泄漏)。改
// TryLock:空闲场景真读并顺手刷新快照;持锁场景退化读快照(保真不丢
// device_id),绝不阻塞。2026-11-20 同族先例见 forwardedUserAuthorization。
func (s *AgentService) currentAgentDeviceIDForChannelNotify() string {
	if s.mu.TryLock() {
		id := s.state.DeviceID
		s.deviceIDSnapshot.Store(id)
		s.mu.Unlock()
		return id
	}
	if v, ok := s.deviceIDSnapshot.Load().(string); ok {
		return v
	}
	return ""
}

// forwardedCredentialIfDifferent 返回 owner 推送的转发凭据;与被拒头相同或
// 为空时返回空串(=无可用替代,调用方维持既有续期路径)。无锁读:register
// 路径持 s.mu 走到本分支(2026-11-20 死锁教训),字段本身是原子快照。
func (s *AgentService) forwardedCredentialIfDifferent(rejected string) string {
	forwarded := strings.TrimSpace(s.loadForwardedCredential())
	if forwarded == "" || forwarded == strings.TrimSpace(rejected) {
		return ""
	}
	return forwarded
}

// loadForwardedCredential 读转发凭据快照(atomic.Value,零值安全)。
func (s *AgentService) loadForwardedCredential() string {
	if s == nil {
		return ""
	}
	if v := s.forwardedUserAuthorization.Load(); v != nil {
		if str, ok := v.(string); ok {
			return str
		}
	}
	return ""
}

// storeForwardedCredential 写转发凭据快照(仅字符串,atomic.Value 类型一致)。
func (s *AgentService) storeForwardedCredential(v string) {
	if s == nil {
		return
	}
	s.forwardedUserAuthorization.Store(v)
}

// resetOwnerChannelNotifyForTest 复位通道通知的指纹与沿(仅测试使用)。
func resetOwnerChannelNotifyForTest() {
	ownerChannelNotifyMu.Lock()
	defer ownerChannelNotifyMu.Unlock()
	ownerChannelNotifyFingerprint = ""
	ownerChannelNotifyConsumed = false
}

// resetOwnerAuthRejectedNotify 复位转换沿：注册成功（ok 边沿）后由
// registerAndSyncLockedWithUserContext 调用，使下一次凭据拒绝能再次上报。
func resetOwnerAuthRejectedNotify() {
	ownerAuthRejectedNotifyMu.Lock()
	defer ownerAuthRejectedNotifyMu.Unlock()
	ownerAuthRejectedNotifyFired = false
}

// currentAgentDeviceIDForNotify 尽力读取 agent 的 device_id 用于通知负载；
// 读不到就传空串（owner 侧不依赖 device_id 做校验，仅用于日志）。只读、
// 无副作用：此时 agent 已决定自禁，不再做 identity 补建等持久化动作。
func currentAgentDeviceIDForNotify() string {
	s := GetSharedAgentService()
	// 同款锁纪律(2026-11-22 死锁定案):本函数现有调用方均在锁外,但它是与
	// currentAgentDeviceIDForChannelNotify 同一形状的地雷——任何未来的持锁
	// 调用方都会复现自死锁。TryLock+快照,持锁场景绝不阻塞。
	if s.mu.TryLock() {
		id := s.state.DeviceID
		s.deviceIDSnapshot.Store(id)
		s.mu.Unlock()
		return id
	}
	if v, ok := s.deviceIDSnapshot.Load().(string); ok {
		return v
	}
	return ""
}

// currentSessionGenerationForNotify 带保护地读取本地会话代：agent 子进程
// 的 session authority 可能尚未初始化，panic-safe 地退化为 0（owner 侧对
// generation==0 的通知退化为状态+时间窗校验）。
func currentSessionGenerationForNotify() (generation int64) {
	defer func() {
		if r := recover(); r != nil {
			generation = 0
		}
	}()
	return int64(auth.GetSessionAuthority().Snapshot().Generation)
}

func (s *AgentService) syncAgentInventoryLocked(reason string) error {
	cfg := config.GetGlobalConfig()
	if cfg == nil || strings.TrimSpace(cfg.AgentBaseURL()) == "" {
		return errors.New("agent server is not configured")
	}
	authHeader := s.effectiveUserAuthorizationLocked("")
	if authHeader == "" {
		return errors.New("user authorization is not available")
	}
	payload := s.buildAgentStatusSyncPayloadLocked("online")
	endpoint := currentAgentStatusSyncURL()
	logger.Info(fmt.Sprintf("[AGENT-BOOT] inventory_sync begin reason=%s endpoint=%s device_id=%s projects=%d vibe_sessions=%d dirs=%d",
		strings.TrimSpace(reason),
		sanitizeAgentEndpoint(endpoint),
		payload.DeviceID,
		len(payload.Projects),
		len(payload.VibeSessions),
		len(payload.AuthorizedDirectories),
	))
	raw, err := s.callAgentServer(http.MethodPost, endpoint, payload, authHeader)
	if err != nil {
		var authRejected agentUserAuthRejectedError
		if errors.As(err, &authRejected) {
			// A JWT 401 is an authentication state transition, not a transient
			// inventory failure. Mark the Agent unavailable before the caller starts
			// refresh/hard-invalid recovery so status cannot remain "registered".
			s.state.Enabled = false
			s.state.Registered = false
			s.state.RemoteConnected = false
			s.state.LastSyncStatus = "auth_expired"
			s.state.LastSyncMessage = err.Error()
			s.saveStateLockedWarned("syncAgentInventory.auth_expired")
			// 拆僵尸 socket(rebind_pending 同款先例:forceDisconnectRemote 只取
			// wsMu 与 s.mu 无交集,go 异步安全):401 落盘后旧 WS 若不拆,其独立
			// goroutine 的 heartbeat.ack 仍会把 (true,"online",Registered=true)
			// 翻回内存并按 dirty-check 落盘,auth_expired 在一个心跳间隔内被
			// 僵尸帧覆写复活(审计补扫 major:dirty-check 无纪元闸)。
			go s.forceDisconnectRemote("auth_expired")
		}
		return err
	}
	var resp agentStatusSyncResponse
	if err := json.Unmarshal(raw, &resp); err == nil && resp.Device != nil {
		device := *resp.Device
		fillAgentDeviceDefaults(&device, time.Now().UTC().Format(time.RFC3339))
		s.state.Device = &device
		// device_id is permanent and client-owned: never adopt the server's id.
		s.pinPermanentDeviceIDLocked()
	}
	s.state.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	logger.Info(fmt.Sprintf("[AGENT-BOOT] inventory_sync success reason=%s device_id=%s projects=%d vibe_sessions=%d server_projects=%d server_vibe_sessions=%d",
		strings.TrimSpace(reason),
		payload.DeviceID,
		len(payload.Projects),
		len(payload.VibeSessions),
		resp.ProjectCount,
		resp.VibeSessionCount,
	))
	return s.saveStateLocked()
}

func unwrapAgentServerData(raw []byte) ([]byte, error) {
	var envelope struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.Data) > 0 {
		if envelope.Code != 0 {
			return nil, fmt.Errorf("agent server error: %s", envelope.Msg)
		}
		return envelope.Data, nil
	}
	return raw, nil
}

func CurrentAgentRegisterAuthorizationHeader() string {
	return effectiveAgentRegisterAuthHeader("")
}

func CurrentAgentRegisterUserKey() string {
	return agentRegistrationUserKey("", "")
}

func effectiveAgentRegisterAuthHeader(authHeader string) string {
	if trimmed := strings.TrimSpace(authHeader); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(auth.GetCurrentAuthorizationHeader())
}

// resolveForwardedUserContextLocked installs an explicitly forwarded identity
// and returns the best process-local identity for subsequent background work.
// Caller holds s.mu.
func (s *AgentService) resolveForwardedUserContextLocked(authHeader string, userKey string) (string, string, bool) {
	authHeader = strings.TrimSpace(authHeader)
	userKey = strings.TrimSpace(userKey)
	if !IsUserAgentRuntime() {
		if authHeader == "" {
			authHeader = strings.TrimSpace(auth.GetCurrentAuthorizationHeader())
		}
		return authHeader, userKey, false
	}

	authChanged := false
	if authHeader != "" {
		authChanged = authHeader != s.loadForwardedCredential()
		s.storeForwardedCredential(authHeader)
	}
	if userKey != "" {
		s.forwardedUserKey = userKey
	}
	if authHeader == "" {
		authHeader = s.loadForwardedCredential()
	}
	if userKey == "" {
		userKey = s.forwardedUserKey
	}
	return authHeader, userKey, authChanged
}

// effectiveUserAuthorizationLocked returns the cached forwarded credential in
// the user-agent process. Only a session-owner process may fall back to the
// persisted auth store. Caller holds s.mu.
func (s *AgentService) effectiveUserAuthorizationLocked(authHeader string) string {
	authHeader, _, _ = s.resolveForwardedUserContextLocked(authHeader, "")
	return authHeader
}

// currentAccessToken returns the logged-in user's raw access_token (the HS256
// JWT PhoneServer decodes for identity + exp), without the "Bearer " prefix.
// Empty when no session is loaded.
func (s *AgentService) currentAccessToken() string {
	s.mu.Lock()
	authHeader := s.effectiveUserAuthorizationLocked("")
	s.mu.Unlock()
	authHeader = strings.TrimSpace(authHeader)
	if authHeader == "" {
		return ""
	}
	parts := strings.Fields(authHeader)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	return authHeader
}

// UserAccessToken exposes the platform access token of the currently logged-in
// user (the raw HS256 JWT) for outbound calls to cloud endpoints authenticated
// by agent identity (OpenViking credential endpoint family, Phase2 spec §7.1).
// Empty when no session is loaded. Must never be logged.
func (s *AgentService) UserAccessToken() string {
	return s.currentAccessToken()
}

// PushSessionRefresh signals the remote-agent session loop to push the current
// access_token to PhoneServer (agent.session.refresh). Non-blocking and bounded:
// at most one update is queued until the loop drains it. Invoked after the
// session owner forwards a changed access token.
func (s *AgentService) PushSessionRefresh() {
	select {
	case s.sessionRefreshSig <- struct{}{}:
	default:
	}
}

func CanUseAdminConsoleAgentRegistration() bool {
	return false
}

func agentRegistrationUserKey(userKey string, authHeader string) string {
	if key := currentAgentUserKey(userKey, authHeader); key != "" {
		return key
	}
	return ""
}

func currentAgentUserKey(userKey string, authHeader string) string {
	if userKey = strings.TrimSpace(userKey); userKey != "" {
		return userKey
	}
	if current := auth.GetCurrentUserInfoOrLoad(); current != nil {
		switch {
		case current.ID != 0:
			return fmt.Sprintf("id:%d", current.ID)
		case strings.TrimSpace(current.Email) != "":
			return "email:" + strings.ToLower(strings.TrimSpace(current.Email))
		case strings.TrimSpace(current.Username) != "":
			return "username:" + strings.ToLower(strings.TrimSpace(current.Username))
		}
	}
	authHeader = strings.TrimSpace(authHeader)
	if authHeader != "" {
		sum := sha256.Sum256([]byte(authHeader))
		return fmt.Sprintf("auth:%x", sum[:8])
	}
	return ""
}

func requestLocalUserAgentSyncAfterAuth(reason string, authHeader string, userKey string) error {
	values := url.Values{}
	if reason = strings.TrimSpace(reason); reason != "" {
		values.Set("reason", reason)
	}
	endpoint := strings.TrimRight(localUserAgentBaseURL(), "/") + "/api/agent/sync"
	if encoded := values.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	return requestLocalUserAgentPostWithTimeout(endpoint, authHeader, userKey, agentAuthSyncTimeout)
}

func requestLocalUserAgentDisableAfterLogout(reason string) error {
	values := url.Values{}
	if reason = strings.TrimSpace(reason); reason != "" {
		values.Set("reason", reason)
	}
	endpoint := strings.TrimRight(localUserAgentBaseURL(), "/") + "/api/agent/disable"
	if encoded := values.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	return requestLocalUserAgentPostWithTimeout(endpoint, "", "", agentLogoutTimeout)
}

func requestLocalUserAgentRecoverAfterAuthExpired() error {
	// /api/agent/auth-recover is self-gating (RecoverIfAuthExpired is a no-op
	// unless the agent is currently disabled with reason auth_expired), so this
	// is a safe idempotent nudge from the main process after a refresh.
	endpoint := strings.TrimRight(localUserAgentBaseURL(), "/") + "/api/agent/auth-recover"
	return requestLocalUserAgentPost(endpoint, "", "")
}

func requestLocalUserAgentEnsureConnection() error {
	// /api/agent/reconnect is idempotent (EnsureRemoteConnection is a no-op when
	// already connected/connecting, disabled, or unauthenticated), so this is
	// a safe nudge from the main process after every successful token refresh.
	endpoint := strings.TrimRight(localUserAgentBaseURL(), "/") + "/api/agent/reconnect"
	return requestLocalUserAgentPost(endpoint, "", "")
}

func requestLocalUserAgentPost(endpoint string, authHeader string, userKey string) error {
	return requestLocalUserAgentPostWithTimeout(endpoint, authHeader, userKey, agentHTTPTimeout)
}

type localUserAgentResponseError struct {
	StatusCode int
	Body       string
}

func (e *localUserAgentResponseError) Error() string {
	return fmt.Sprintf("local user agent returned %d: %s", e.StatusCode, e.Body)
}

func requestLocalUserAgentPostWithTimeout(endpoint string, authHeader string, userKey string, timeout time.Duration) error {
	req, err := http.NewRequest(http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Aliang-Agent-Proxy", "auth")
	if authHeader = effectiveAgentRegisterAuthHeader(authHeader); authHeader != "" {
		req.Header.Set(AgentForwardedAuthorizationHeader, authHeader)
	}
	if userKey = currentAgentUserKey(userKey, authHeader); userKey != "" {
		req.Header.Set(AgentForwardedUserKeyHeader, userKey)
	}
	// DEBT-13:把 installation 级 device_id 一并推给 user-agent,让它采用
	// (已注册绑定的拒换,见 AdoptCoreDeviceID)。core 未注册/未解析出 id 时为空
	// →user-agent 侧 no-op。
	if coreID := strings.TrimSpace(GetSharedAgentService().CurrentDeviceID()); coreID != "" {
		req.Header.Set(AgentForwardedDeviceIDHeader, coreID)
	}

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &localUserAgentResponseError{StatusCode: resp.StatusCode, Body: string(raw)}
	}
	return nil
}

func (s *AgentService) applyRemoteDeviceSettings(msg map[string]interface{}) {
	rawDevice, ok := msg["device"].(map[string]interface{})
	if !ok {
		return
	}
	s.mu.Lock()
	s.ensureDeviceIdentityLocked()
	if s.state.Device == nil {
		s.syncRuntimeDeviceStatusLocked()
	}
	if s.state.Device == nil {
		s.mu.Unlock()
		return
	}
	terminalDisabled := false
	aiDisabled := false
	assistDisabled := false
	if name := remoteString(rawDevice, "name"); name != "" {
		s.state.Device.Name = name
	}
	// device_id is permanent and client-owned: never adopt the server's id.
	// (ensureDeviceIdentityLocked at the top of this handler already pinned it.)
	if platform := remoteString(rawDevice, "platform"); platform != "" {
		s.state.Device.Platform = platform
	}
	if status := remoteString(rawDevice, "status"); status != "" {
		s.state.Device.Status = status
	}
	if agentVersion := remoteString(rawDevice, "agent_version"); agentVersion != "" {
		s.state.Device.AgentVersion = agentVersion
	}
	if lastSeenAt := remoteString(rawDevice, "last_seen_at"); lastSeenAt != "" {
		s.state.Device.LastSeenAt = lastSeenAt
	}
	if pairedAt := remoteString(rawDevice, "paired_at"); pairedAt != "" {
		s.state.Device.PairedAt = pairedAt
	}
	if boundAt := remoteString(rawDevice, "bound_at"); boundAt != "" {
		s.state.Device.BoundAt = boundAt
	}
	if capabilities := remoteStringSlice(rawDevice, "capabilities"); capabilities != nil {
		s.state.Device.Capabilities = capabilities
	}
	if value, ok := rawDevice["remote_terminal_enabled"].(bool); ok {
		s.state.Device.RemoteTerminalEnabled = value
		terminalDisabled = !value
	}
	if value, ok := rawDevice["ai_control_enabled"].(bool); ok {
		s.state.Device.AIControlEnabled = value
		aiDisabled = !value
	}
	// remote_assist_enabled:设备 settings 推送同样可落地(键缺席=零值纪律
	// false,不翻 true——remote_terminal 缺省 true 分支刻意不复刻)。
	if value, ok := rawDevice["remote_assist_enabled"].(bool); ok {
		s.state.RemoteAssistEnabled = value
		assistDisabled = !value
	}
	s.state.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	s.state.LastSyncStatus = "settings_updated"
	s.state.LastSyncMessage = ""
	s.saveStateLockedWarned("applyRemoteDeviceSettings.settings_updated")
	s.mu.Unlock()

	if terminalDisabled {
		s.terminal.closeAll()
		// S2:remote_terminal 关闸同步收敛协助腿——closeAll 只杀含 assist 前缀
		// 的 PTY,不动 assist 状态机/观看桶,观看 WS 被 assistViewPingLoop 持续
		// 保活、永收不到 assist.end。与总闸关闸(assistEndForDisable)同构,
		// 终态+关 PTY+观看收摊+上行全链一次到位。
		s.assistEndForRemoteTerminalGate()
	}
	if aiDisabled {
		s.ai.closeAllWithReason("ai_control_disabled")
	}
	if assistDisabled {
		s.assistEndForDisable()
	}
}

// ——— 远程协助 P1:总开关读写面(Task 3) ———

// RemoteAssistEnabled 读侧:gates 端点 GET / 状态面用。纯配置读,不做
// enable/registered 复核(那是远端腿门的事;开关本身如实回显)。
func (s *AgentService) RemoteAssistEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.RemoteAssistEnabled
}

// SetRemoteAssistEnabled 写侧:落盘经 saveStateLocked(同 remote_terminal
// 家族持久化路径)。翻 false 时活跃会话按 client_end 收口——照
// webTerminal.onLock→closeAll 联动语义,但联动体在锁外执行(s.mu 与
// assist.mu 无嵌套,锁纪律:持锁区禁调会取 s.mu 的函数)。Task 5 接线
// 协助终端关闭,Task 4 接线云端终态广播——挂点即 assistEndForDisable。
func (s *AgentService) SetRemoteAssistEnabled(enabled bool) {
	s.mu.Lock()
	s.state.RemoteAssistEnabled = enabled
	if err := s.saveStateLocked(); err != nil {
		logger.Warn(fmt.Sprintf("[ASSIST] persist remote_assist_enabled=%t failed error=%v", enabled, err))
	}
	s.mu.Unlock()
	// 审计(plan Task 11:每次生效的 enabled 设置留痕(含同值重写);锁外
	// 执行——持锁区禁调会取 s.mu 的函数,本审计虽不取 s.mu,纪律上仍随
	// 联动体一并出锁)。仅 handler 调用面(门禁 PUT),无启动期调用,不产生
	// 引导期审计噪声。
	s.RemoteAssistAudit("gates", fmt.Sprintf("enabled=%t", enabled))
	if !enabled {
		s.assistEndForDisable()
	}
}

// assistEndForDisable 关闸联动:总开关翻 false → 活跃/待审批会话统一按
// AssistEndClient 终态收口(Task 4:终态后经 EndAndSignal 上行 assist.cancel,
// 云端收口房间)。End 在 idle 态返回 ErrAssistNothingToEnd,属正常幂等路径,
// 忽略。Task 5:会话 active 时同步关协助终端。
func (s *AgentService) assistEndForDisable() {
	if s.assist == nil {
		return
	}
	// 信令失败不回滚终态(云侧 device_offline 语义自愈),错误仅记日志——
	// 关闸是本地权威决策,不该被网络状态否决。
	if _, err := s.assist.EndAndSignal(AssistEndClient); err != nil && !errors.Is(err, ErrAssistNothingToEnd) {
		logger.Warn(fmt.Sprintf("[ASSIST] end for disable failed error=%v", err))
	}
}

// assistEndForRemoteTerminalGate remote_terminal 关闸联动(S2,与
// assistEndForDisable 同构):设备 settings 推送把 remote_terminal_enabled 翻
// false 时,活跃/待审批协助会话统一按 AssistEndClient 终态收口(附录 A #4
// 关闸恒 cancel 帧型)。closeAll 已杀含 assist 前缀的 PTY,但状态机/观看桶/
// 上行三件只有终态迁移能收——本联动体在 closeAll 之后调(调用点序见
// applyRemoteDeviceSettings 的 terminalDisabled 分支)。idle 态幂等吞。
func (s *AgentService) assistEndForRemoteTerminalGate() {
	if s.assist == nil {
		return
	}
	// 信令失败不回滚终态(云侧 device_offline 语义自愈),错误仅记日志——
	// 关闸是本地权威决策,不该被网络状态否决(assistEndForDisable 同款)。
	if _, err := s.assist.EndAndSignal(AssistEndClient); err != nil && !errors.Is(err, ErrAssistNothingToEnd) {
		logger.Warn(fmt.Sprintf("[ASSIST] end for remote_terminal gate failed error=%v", err))
	}
}

// assistEndForProcessExit 进程退出终局(T4):active/requested 会话按
// device_restart 收口并上行。刻意不复用 assistEndForConnectionDown——那条
// 注释承诺「上行预期失败,目标仅本地收敛」;本路径跑在 Shutdown 里,此刻
// 远端 WS 尚未拆除,帧有真实送达机会(与连接级路径语义相反,注释须各自
// 保真)。idle 时 EndAndSignal 返 ErrAssistNothingToEnd,幂等吞。
func (s *AgentService) assistEndForProcessExit() {
	if s.assist == nil {
		return
	}
	if _, err := s.assist.EndAndSignal(AssistEndDeviceRestart); err != nil && !errors.Is(err, ErrAssistNothingToEnd) {
		logger.Warn(fmt.Sprintf("[ASSIST] end for process exit failed error=%v", err))
	}
}

// assistEndForConnectionDown 连接级终态联动(forceDisconnectRemote/
// remoteLoopExitCleanup 不可恢复分支,Task 4):活跃协助会话按
// AssistEndDeviceRestart 收口——spec §5 状态机的「核心进程重启」终因,
// §14 坑 3 明文设备重连后勿复活。上行 assist.end 预期失败(writer 已随
// 连接拆除,非本调用目标),目标仅本地状态收敛;云端由 device_offline/
// admin_timeout 自愈。信号失败仅记日志,不影响收口。
func (s *AgentService) assistEndForConnectionDown() {
	if s.assist == nil {
		return
	}
	if _, err := s.assist.EndAndSignal(AssistEndDeviceRestart); err != nil && !errors.Is(err, ErrAssistNothingToEnd) {
		logger.Warn(fmt.Sprintf("[ASSIST] end for connection down failed error=%v", err))
	}
}

// ——— 远程协助 P1:客户端会话面(Task 6)———

// errAssistUnavailable 半构造服务(assist 管理器缺失)的防御哨兵:handler 侧
// 映射 CodeServiceUnavailable 信封。生产构造恒非 nil(NewAgentService 构造期
// 建 manager),此臂只是 nil-safe 纪律(同 ScheduleWebOrphanTerminalClose)。
var errAssistUnavailable = errors.New("assist: manager unavailable")

// AssistRequest 申请协助(POST /api/agent/assist/request 的 service 壳,plan
// Task 6)。信令失败(离线/断连)原样上抛——申请必须可见地失败让用户看到
// (spec Task 4;新建会话由 manager rollbackCreated 回滚到纯净 idle,不设
// 冷却锚),HTTP 侧映射 CodeServiceUnavailable 信封。requested 态重复申请
// = 同态更新留言,session_id 不变。
func (s *AgentService) AssistRequest(message string) (string, error) {
	if s.assist == nil {
		return "", errAssistUnavailable
	}
	return s.assist.RequestAndSignal(message)
}

// AssistSnapshot 当前会话态快照(GET /api/agent/assist/session 的 service 壳)。
// 读路径懒扫一次(pending 过期/时长上限在读取时即收敛);终态粘性字段让
// ended 态在槽位释放后仍可读(id/end_reason/ended_at)。idle 返回零值快照:
// state 为空串(空串=idle 前端契约,handler 注记)。
func (s *AgentService) AssistSnapshot() RemoteAssistSnapshot {
	if s.assist == nil {
		return RemoteAssistSnapshot{}
	}
	return s.assist.Snapshot()
}

// AssistCancel 撤销申请(POST /api/agent/assist/cancel 的 service 壳):
// 仅 requested 态合法(其余态 ErrAssistNotPending → HTTP 409);成功即上行
// assist.cancel(附录 A #4 客户端发起收口恒 cancel 帧型)。信令失败不回滚
// 终态,错误上抛由 handler 决定呈现。
func (s *AgentService) AssistCancel() error {
	if s.assist == nil {
		return errAssistUnavailable
	}
	return s.assist.CancelAndSignal()
}

// AssistEnd 客户端结束会话(POST /api/agent/assist/end 的 service 壳):上行
// 帧型按附录 A #4 恒 assist.cancel(EndAndSignal 按 AssistEndClient 分流)。
// plan Task 6 明文「idle 时 409」——空串 idle 与粘性 ended 两态都算「无会话
// 可结束」,前置快照判返 ErrAssistNothingToEnd。行为中性澄清(评审 Fix 2
// 勘误):manager 的 endLocked 本就对 sticky-ended 落 ErrAssistNothingToEnd
// (finishLocked 后 session==nil → idle,任何帧构造之前即返回),有无本
// 前置判结果一致——前置判不改变可观测行为,价值是不依赖 manager 内部
// 顺序的防御性清晰(将来 endLocked 语义演化时本壳的 409 契约自持)。快照
// 判与迁移间的 TOCTOU 窗同样无害:active→ended 的并发终态撞进窗口,拿到
// 409-while-actually-ending——end 本就幂等,前端重试/收下一帧即收敛。
func (s *AgentService) AssistEnd() (string, error) {
	if s.assist == nil {
		return "", errAssistUnavailable
	}
	if snap := s.assist.Snapshot(); snap.State != assistStateRequested && snap.State != assistStateActive {
		return "", ErrAssistNothingToEnd
	}
	return s.assist.EndAndSignal(AssistEndClient)
}

// remoteAssistJournalSession 是远程协助审计行的 journal 会话名
// (webTerminalJournalSession 同款幽灵防御约定):文件 remote-assist.jsonl
// 只含 kind=tool 行、无 kind=session 头行——读侧扫描 parsedAny=false 整文件
// 跳过,审计留痕进磁盘但不会在仪表盘 AI 会话列表里冒出假会话卡。与
// web-terminal.jsonl 分文件:assist 面审计(spec §审计清单)独立成档,取证
// 时不用混在终端审计里翻。
const remoteAssistJournalSession = "remote-assist"

// RemoteAssistAudit 落 assist.* 审计行(handler 层 request/cancel/end,
// service 层 terminal.create/terminal.close/gates;同 WebTerminalAuditFS
// 家族理由:真源 origin 只有 HTTP 层可见;session 轮询刻意不审——plan
// Task 6「不审 session 轮询」)。摘要不落留言内容(隐私
// +噪声,spec §审计「不落键击与 rrweb 内容」同纪律),只落长度。
// nil-safe(ai/coreJournal 为空时静默跳过,同 webTerminalJournalAudit)。
func (s *AgentService) RemoteAssistAudit(action, summary string) {
	if s.ai == nil {
		return
	}
	s.ai.coreJournal.appendTool(remoteAssistJournalSession, "assist."+action, summary, false, "")
}

// applyRemoteProjectSettings handles a project.settings.updated push: the server
// signals a project's approval_policy.hash changed. When it differs from the
// locally-effective policy for that path, reset that path's sync throttle so the
// next ensurePolicyBeforeRun pulls immediately (this push is the primary update
// path; the pre-run hash check is just a backstop). No-op when path/hash absent.
func (s *AgentService) applyRemoteProjectSettings(msg map[string]interface{}) {
	path := normalizePolicyPath(remoteString(msg, "path"))
	remoteHash := remoteApprovalPolicyHash(msg, nil)
	if path == "" || remoteHash == "" {
		return
	}
	if current := s.effectiveApprovalPolicyForPath(path); current.Hash == remoteHash {
		return
	}
	s.mu.Lock()
	s.resetPolicySyncThrottleLocked(path)
	s.mu.Unlock()
	logger.Info(fmt.Sprintf("approval-policy: project.settings.updated push path=%q hash=%q -> refetch", path, remoteHash))
	go s.ensurePolicyBeforeRun(context.Background(), path)
}

func remoteStringSlice(msg map[string]interface{}, key string) []string {
	raw, ok := msg[key]
	if !ok || raw == nil {
		return nil
	}
	values, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		text := strings.TrimSpace(fmt.Sprint(value))
		if text != "" {
			out = append(out, text)
		}
	}
	return out
}

func buildAgentRegisterPayload(deviceID string) agentRegisterPayload {
	return agentRegisterPayload{
		DeviceID: deviceID,
	}
}

func (s *AgentService) buildAgentStatusSyncPayloadLocked(status string) agentStatusSyncPayload {
	s.ensureDeviceIdentityLocked()
	status = strings.TrimSpace(status)
	if status == "" {
		status = "online"
	}
	scanDirs := activeScanDirs(s.state.ScanDirectories, s.state.ScanDirectoriesEnabled)
	snapshot := s.collectAgentSyncSnapshotWithActiveRuns(scanDirs)
	return agentStatusSyncPayload{
		DeviceID:              s.state.DeviceID,
		Status:                status,
		DeviceName:            snapshot.DeviceName,
		Platform:              snapshot.Platform,
		AgentVersion:          snapshot.AgentVersion,
		Host:                  snapshot.Host,
		Capabilities:          snapshot.Capabilities,
		Tools:                 snapshot.Tools,
		History:               snapshot.History,
		Projects:              snapshot.Projects,
		VibeSessions:          snapshot.VibeSessions,
		AuthorizedDirectories: snapshot.AuthorizedDirectories,
		StartedAt:             time.Now().UTC().Format(time.RFC3339),
		CollectedAt:           snapshot.CollectedAt,
	}
}

func (s *AgentService) collectAgentSyncSnapshotWithActiveRuns(scanDirs []string) agentSyncSnapshot {
	if s != nil && s.ai != nil {
		// 先治愈存量错位(ai_import 拆分 journal 并回 canonical),再收集快照
		// ——治愈后的文件自然退出清单面(2026-11-07)。
		s.ai.healSplitAgentCoreJournals()
	}
	snapshot := collectAgentSyncSnapshot(scanDirs)
	if s == nil || s.ai == nil {
		return snapshot
	}
	snapshot.VibeSessions = s.ai.annotateManagedVibeSessions(snapshot.VibeSessions)
	return overlayActiveAgentVibeSessions(snapshot, s.ai.vibeSessionsSnapshot(true), scanDirs)
}

func normalizeRegisteredAgentDevice(resp agentRegisterResponse, fallbackDeviceID string) *models.AgentDevice {
	now := time.Now().UTC().Format(time.RFC3339)
	if resp.Device != nil {
		device := *resp.Device
		if strings.TrimSpace(device.ID) == "" {
			device.ID = firstNonEmpty(resp.DeviceID, fallbackDeviceID)
		}
		if strings.TrimSpace(device.DeviceID) == "" {
			device.DeviceID = firstNonEmpty(resp.DeviceID, device.ID, fallbackDeviceID)
		}
		if strings.TrimSpace(device.UserID) == "" {
			device.UserID = firstNonEmpty(resp.UserID, userIDFromIdentity(resp.User))
		}
		if device.User == nil {
			device.User = resp.User
		}
		fillAgentDeviceDefaults(&device, now)
		return &device
	}

	deviceID := firstNonEmpty(resp.DeviceID, fallbackDeviceID)
	device := &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		UserID:                firstNonEmpty(resp.UserID, userIDFromIdentity(resp.User)),
		User:                  resp.User,
		Name:                  firstNonEmpty(resp.DeviceName, resp.Name, defaultAgentDeviceName()),
		Platform:              firstNonEmpty(resp.Platform, agentPlatform()),
		AgentVersion:          agentVersion(),
		Status:                firstNonEmpty(resp.Status, "offline"),
		Capabilities:          agentCapabilities(),
		RemoteTerminalEnabled: true,
		AIControlEnabled:      true,
		CreatedAt:             resp.CreatedAt,
		PairedAt:              resp.PairedAt,
		BoundAt:               firstNonEmpty(resp.BoundAt, now),
		LastSeenAt:            resp.LastSeenAt,
	}
	fillAgentDeviceDefaults(device, now)
	return device
}

func fillAgentDeviceDefaults(device *models.AgentDevice, now string) {
	if device == nil {
		return
	}
	if strings.TrimSpace(device.ID) == "" {
		device.ID = device.DeviceID
	}
	if strings.TrimSpace(device.DeviceID) == "" {
		device.DeviceID = device.ID
	}
	if strings.TrimSpace(device.UserID) == "" && device.User != nil {
		device.UserID = strings.TrimSpace(device.User.ID)
	}
	if strings.TrimSpace(device.Name) == "" {
		device.Name = defaultAgentDeviceName()
	}
	if strings.TrimSpace(device.Platform) == "" {
		device.Platform = agentPlatform()
	}
	if strings.TrimSpace(device.AgentVersion) == "" {
		device.AgentVersion = agentVersion()
	}
	if strings.TrimSpace(device.Status) == "" {
		device.Status = "offline"
	}
	if device.Capabilities == nil {
		device.Capabilities = agentCapabilities()
	}
	if !device.RemoteTerminalEnabled && !device.AIControlEnabled {
		device.RemoteTerminalEnabled = true
		device.AIControlEnabled = true
	}
	if strings.TrimSpace(device.BoundAt) == "" {
		device.BoundAt = now
	}
}

func userIDFromIdentity(user *models.AgentUserIdentity) string {
	if user == nil {
		return ""
	}
	return strings.TrimSpace(user.ID)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func agentVersion() string {
	if value := strings.TrimSpace(version.String()); value != "" {
		return value
	}
	return version.BuildString()
}

// collectAgentHistoryRoots 有意不含 ~/.aliang/ai-sessions（agentcore
// journal，100 文件上限的独立存储）——纯诊断显示面，加不加不影响功能。
func collectAgentHistoryRoots() []models.AgentHistoryRoot {
	roots := []struct {
		tool string
		path string
	}{
		{tool: "codex", path: "~/.codex"},
		{tool: "codex", path: "~/.codex/sessions"},
		{tool: "claude", path: "~/.claude"},
		{tool: "claude", path: "~/.claude/projects"},
		{tool: "opencode", path: "~/.config/opencode"},
		{tool: "opencode", path: "~/.local/share/opencode"},
		{tool: "opencode", path: "~/.opencode"},
	}
	result := make([]models.AgentHistoryRoot, 0, len(roots))
	for _, root := range roots {
		result = append(result, summarizeAgentHistoryRoot(root.tool, root.path))
	}
	return result
}

func summarizeAgentHistoryRoot(tool string, rawPath string) models.AgentHistoryRoot {
	expanded := rawPath
	if home := agentHome(); home != "" && strings.HasPrefix(rawPath, "~") {
		expanded = filepath.Join(home, rawPath[1:])
	}
	summary := models.AgentHistoryRoot{Tool: tool, Path: expanded}
	stat, err := os.Stat(expanded)
	if err != nil {
		return summary
	}
	summary.Exists = true
	if !stat.IsDir() {
		summary.FileCount = 1
		summary.TotalSize = stat.Size()
		summary.UpdatedAt = stat.ModTime().UTC().Format(time.RFC3339)
		return summary
	}
	latest := stat.ModTime()
	_ = filepath.WalkDir(expanded, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if summary.FileCount >= 2000 {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		summary.FileCount++
		summary.TotalSize += info.Size()
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	summary.UpdatedAt = latest.UTC().Format(time.RFC3339)
	return summary
}

func newAgentUniqueDeviceCode() string {
	return "adc-" + uuid.NewString()
}

func currentAgentServerURL() string {
	cfg := config.GetGlobalConfig()
	if cfg == nil {
		return ""
	}
	return cfg.AgentBaseURL()
}

func agentRegisterURLForLog() string {
	cfg := config.GetGlobalConfig()
	if cfg == nil {
		return ""
	}
	return sanitizeAgentEndpoint(cfg.GetAgentDeviceRegisterURL())
}

func currentAgentStatusSyncURL() string {
	cfg := config.GetGlobalConfig()
	if cfg == nil {
		return ""
	}
	return strings.TrimRight(cfg.AgentBaseURL(), "/") + agentStatusSyncPath
}

func sanitizeAgentEndpoint(endpoint string) string {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return strings.TrimSpace(endpoint)
	}
	values := parsed.Query()
	sensitiveKeys := map[string]struct{}{
		"token": {}, "agent_secret": {}, "agent_token": {}, "device_token": {},
		"user_token": {}, "access_token": {}, "authorization": {}, "api_key": {}, "apikey": {},
	}
	for key := range values {
		normalizedKey := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
		if _, sensitive := sensitiveKeys[normalizedKey]; sensitive {
			values.Set(key, "<redacted>")
		}
	}
	parsed.RawQuery = values.Encode()
	return parsed.String()
}

func currentAgentRuntimeStatus() *models.AgentRuntime {
	kind := "embedded"
	if IsUserAgentRuntime() {
		kind = "user_agent"
	}
	return &models.AgentRuntime{
		Online: true,
		Kind:   kind,
		URL:    UserAgentBaseURL(),
		PID:    os.Getpid(),
	}
}

func agentStatePath() (string, error) {
	if IsUserAgentRuntime() {
		stateDir, err := runtimepath.UserStateDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(stateDir, "agent", agentStateFilename), nil
	}
	dir, err := cache.GetCacheSubdir("agent")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, agentStateFilename), nil
}

func normalizeArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, arg := range args {
		out = append(out, strings.TrimSpace(arg))
	}
	return out
}

func commandDisplay(path string, args []string) string {
	parts := append([]string{path}, args...)
	return strings.Join(parts, " ")
}
