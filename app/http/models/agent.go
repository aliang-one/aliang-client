package models

type AgentStatusResponse struct {
	Status string `json:"status"`
	// DeviceEnabled 是 raw enabled 标志。Enabled 复合了 Registered/Device
	// （isEnabledLocked），注册态丢失时恒为 false——本机环回巡检（watchdog）
	// 需要它区分"用户开着的设备掉注册"与"显式禁用/登出"。仅存在于响应模型，
	// 不参与 agent_state.json 持久化。
	DeviceEnabled   bool               `json:"device_enabled"`
	Enabled         bool               `json:"enabled"`
	Bound           bool               `json:"bound"`
	Registered      bool               `json:"registered"`
	RemoteConnected bool               `json:"remote_connected"`
	BindingRequired bool               `json:"binding_required"`
	Platform        string             `json:"platform"`
	ProtocolVersion string             `json:"protocol_version,omitempty"`
	AgentServer     string             `json:"agent_server,omitempty"`
	Runtime         *AgentRuntime      `json:"runtime,omitempty"`
	Device          *AgentDevice       `json:"device,omitempty"`
	Capabilities    []string           `json:"capabilities,omitempty"`
	Tools           []AgentTool        `json:"tools"`
	History         []AgentHistoryRoot `json:"history"`
	LastSyncAt      string             `json:"last_sync_at,omitempty"`
	SyncStatus      string             `json:"sync_status,omitempty"`
	SyncMessage     string             `json:"sync_message,omitempty"`
	// RegisteredUser 是本机已绑定的账号 key(NET-01 ⑤:换账号登录时前端要显示
	// 「本机绑定 X,刚登录的是 Y」,两者都要能从状态里读到)。
	RegisteredUser string `json:"registered_user,omitempty"`
	// PendingRebindUser 非空表示换绑待属主确认——前端据此显示确认/拒绝入口。
	PendingRebindUser string `json:"pending_rebind_user,omitempty"`
	// LastBoundUser 是最后一次成功绑定的账号,登出后仍保留。前端提示区用它
	// 显示「本机绑定 X」(登出后 RegisteredUser 为空,只能靠它)。
	LastBoundUser string `json:"last_bound_user,omitempty"`
	// PendingRebindApproved 表示属主已放行 PendingRebindUser 这次换绑;切换在
	// pending 账号下次 sync 时生效(两阶段批准,见 services.rebindGateLocked)。
	PendingRebindApproved bool   `json:"pending_rebind_approved,omitempty"`
	Message               string `json:"message,omitempty"`
	// Degraded 标记本次响应来自「锁忙降级」路径(2026-11-22 死锁善后):内部
	// sync/register 长持锁期间以最近一次已知快照返回,非实时采集。正常路径
	// 恒为 false(zero,JSON omitempty 不落字段)。
	Degraded bool `json:"degraded,omitempty"`

	// Registration/connection health (derived, authoritative). These answer the
	// two questions users actually care about: "is this device correctly
	// registered with the server?" (registration_state) and "what is the live
	// link state?" (connection_state). The legacy booleans above are optimistic
	// (Registered is true even when the server has rejected the token) and kept
	// only for backward compatibility — prefer these.
	RegistrationState   string `json:"registration_state,omitempty"`
	RegistrationMessage string `json:"registration_message,omitempty"`
	ConnectionState     string `json:"connection_state,omitempty"`
	ConnectionMessage   string `json:"connection_message,omitempty"`
	ConnectedAt         string `json:"connected_at,omitempty"`
}

type AgentDisableRequest struct {
	Reason string `json:"reason,omitempty"`
}

type AgentRuntime struct {
	Online bool   `json:"online"`
	Kind   string `json:"kind"`
	URL    string `json:"url,omitempty"`
	PID    int    `json:"pid,omitempty"`
}

type AgentDevice struct {
	ID                    string             `json:"id"`
	DeviceID              string             `json:"device_id,omitempty"`
	UserID                string             `json:"user_id,omitempty"`
	User                  *AgentUserIdentity `json:"user,omitempty"`
	Name                  string             `json:"name"`
	Platform              string             `json:"platform"`
	AgentVersion          string             `json:"agent_version,omitempty"`
	Status                string             `json:"status,omitempty"`
	Capabilities          []string           `json:"capabilities,omitempty"`
	LastSeenAt            string             `json:"last_seen_at,omitempty"`
	RemoteTerminalEnabled bool               `json:"remote_terminal_enabled"`
	AIControlEnabled      bool               `json:"ai_control_enabled"`
	CreatedAt             string             `json:"created_at,omitempty"`
	PairedAt              string             `json:"paired_at,omitempty"`
	BoundAt               string             `json:"bound_at"`
}

type AgentUserIdentity struct {
	ID    string `json:"id"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	Role  string `json:"role,omitempty"`
}

// AgentMCPServer 是设备上某 CLI 配置的一个 MCP 服务器摘要(脱敏后,设备级
// 能力清单)。env 值永不进入本结构;长 token/URL query 由采集层打码。
type AgentMCPServer struct {
	Name string `json:"name"`
	// Transport 是传输形态:stdio | http | sse(codex url 条目统一归 http)。
	Transport string `json:"transport"`
	// Command 是 stdio 形态的 argv join 命令行;http/sse 形态省略。
	Command string `json:"command,omitempty"`
	// URL 是 http/sse 形态的端点(可疑 query 值已打码);stdio 形态省略。
	URL string `json:"url,omitempty"`
	// Source 标记来源:claude 为 user|plugin|aliang(统一注册表),codex 为 config。
	Source string `json:"source,omitempty"`
}

type AgentTool struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Command     string `json:"command"`
	Path        string `json:"path,omitempty"`
	Available   bool   `json:"available"`
	Description string `json:"description,omitempty"`
	// Version 是该 CLI 的 x.y.z 版本(探测自 `--version`),空=探不到。
	Version string `json:"version,omitempty"`
	// Efforts 是该 CLI 支持的 effort 档清单(claude 运行时探针,codex/opencode
	// 静态表),nil=未知——消费方对未知不设限制。
	Efforts []string `json:"efforts,omitempty"`
	// MCPServers 是该 CLI 配置的 MCP 服务器清单(设备级,脱敏后)。nil=未
	// 采集、无配置或不适用(opencode/pi/gemini 不采集);消费方对 nil 不设限。
	MCPServers []AgentMCPServer `json:"mcp_servers,omitempty"`
}

// AgentSubagent 是设备上用户域(~/.claude/agents)的一个自定义 subagent 定义
// 摘要(name/description 截断后随 hello `subagents` 上报)。description 为
// frontmatter 首行截断,free text 不可信——消费方按展示文本对待。
type AgentSubagent struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`
}

type AgentHistoryRoot struct {
	Tool      string `json:"tool"`
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	FileCount int    `json:"file_count"`
	TotalSize int64  `json:"total_size"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type AgentProject struct {
	ID              string   `json:"id,omitempty"`
	Name            string   `json:"name"`
	Path            string   `json:"path"`
	Branch          string   `json:"branch,omitempty"`
	Language        string   `json:"language,omitempty"`
	Description     string   `json:"description,omitempty"`
	Status          string   `json:"status,omitempty"`
	PackageManager  string   `json:"package_manager,omitempty"`
	IsGitRepo       bool     `json:"is_git_repo,omitempty"`
	DetectedPorts   []int    `json:"detected_ports,omitempty"`
	Files           []string `json:"files,omitempty"`
	FileCount       int      `json:"file_count,omitempty"`
	GitChangedCount int      `json:"git_changed_count,omitempty"`
	TotalSize       int64    `json:"total_size,omitempty"`
	Readme          string   `json:"readme,omitempty"`
	LastActiveAt    string   `json:"last_active_at,omitempty"`
	SourceTools     []string `json:"source_tools,omitempty"`
	DetailUpdatedAt string   `json:"detail_updated_at,omitempty"`
	// DirMissing：目录存在性标记（幽灵项目）。指针三态：nil=未探测（受
	// 保护/网络盘等不可安全 stat 的路径），true=已确认消失，false=已确认
	// 存在。指针+omitempty 只省略 nil——false 必须显式下发，服务端才能区分
	// 「已探测且正常」与「未探测」（否则三态塌缩成两态，复活语义失真）。
	// 仅标记不剔除——手机侧把幽灵卡片当缓存展示，剔除由服务端/UI 决定。
	DirMissing *bool `json:"dir_missing,omitempty"`
}

type AgentVibeSession struct {
	ID                    string `json:"id"`
	Provider              string `json:"provider"`
	Tool                  string `json:"tool,omitempty"`
	SourceSessionID       string `json:"source_session_id,omitempty"`
	Origin                string `json:"origin,omitempty"`
	ManagedConversationID string `json:"managed_conversation_id,omitempty"`
	BindingState          string `json:"binding_state,omitempty"`
	BindingVersion        int    `json:"binding_version,omitempty"`
	ProjectPath           string `json:"project_path,omitempty"`
	Title                 string `json:"title,omitempty"`
	// TitleUpdatedAt is the agent-clock timestamp of the winning user rename
	// (pid record or durable rename cache). Empty when the title is merely
	// derived (summary/firstPrompt/index fallback). PhoneServer compares this
	// against its own titleUpdatedAt to implement latest-of-writer semantics
	// instead of freezing the first phone rename forever.
	TitleUpdatedAt string `json:"title_updated_at,omitempty"`
	// TitleSource carries Claude Code's pid-record nameSource for the title
	// above: user|peer|hook (an explicit rename) or derived|auto|collision
	// (Claude Code generated it). PhoneServer uses it as defence in depth: a
	// generated name must never be stamped into title_updated_at. Empty on
	// older agents/CC builds, which PhoneServer treats as user intent.
	TitleSource  string `json:"title_source,omitempty"`
	Summary      string `json:"summary,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Status       string `json:"status,omitempty"`
	MessageCount int    `json:"message_count,omitempty"`
	// DisplayMessageCount is the number of messages a client can actually
	// render. MessageCount remains the STABLE-ID index allocator (command and
	// artifact rows consume index slots even though they are excluded from the
	// transcript), so it is not a display count. Nil means "this path does not
	// compute it" (e.g. the index-only channel) and the server falls back to
	// MessageCount; a non-nil 0 is a KNOWN zero (command/artifact husk).
	DisplayMessageCount *int   `json:"display_message_count,omitempty"`
	Branch              string `json:"branch,omitempty"`
	Model               string `json:"model,omitempty"`
	// Effort 是该会话最近一次运行使用的推理强度档位（low/medium/high/xhigh/max）。
	// 空串表示「未设置/未下发」。前端会话设置条据此回填真实档位，而不是永远
	// 显示「默认」——设备会话续聊时若看不到真实档位，用户无法判断该不该重设。
	Effort string `json:"effort,omitempty"`
	// approval_mode 恒下发（不带 omitempty，2026-11-09 评审修正）：挡位的
	// 「缺键=保存量」上游契约里，显式空串（切回默认推荐）必须能跨端传播——
	// omitempty 会把 '' 折叠成缺键，PhoneServer/手机端据契约保存旧值，桌面端
	// 的重置会被手机下一回合洗回旧挡位。老 PhoneServer 对未知键剥离，无副作用。
	ApprovalMode string `json:"approval_mode"`
	// InterruptedActive RUN-04/09:该会话「上一回合中断」说明当前是否激活(上报
	// 成功后 true,新回合起跑停用)。网页的中断对账据此判定「本次中断的说明已
	// 到位」——说明行持久化后,只看转录里有没有 interrupted- 行会被旧说明满足。
	// InterruptedCount 为激活时的链计数。字段缺席(旧 agent)由网页退回转录判定。
	InterruptedActive bool                     `json:"interrupted_active"`
	InterruptedCount  int                      `json:"interrupted_count,omitempty"`
	Transcript        []AgentVibeMessage       `json:"transcript,omitempty"`
	TranscriptPage    *AgentVibeTranscriptPage `json:"transcript_page,omitempty"`
	CreatedAt         string                   `json:"created_at,omitempty"`
	UpdatedAt         string                   `json:"updated_at,omitempty"`
	// Diagnostics 是该会话最后一次 run 的终态诊断（journal end 行落盘，详情
	// 接口透传）。nil 表示没有带诊断块的 end 行——旧数据或非 agentcore 通道，
	// 手机端面板据此降级为「无诊断数据」而不是渲染空卡。
	Diagnostics *AgentVibeDiagnostics `json:"diagnostics,omitempty"`
	// Subagents 是该会话 journal 里 kind=subagent 行组装出的子agent轨迹
	// （spec subagent-panel §二，详情 API 专供）。列表/同步出口必须剥离
	// （summarizeAgentVibeSessions 置 nil）——每条 result 可达 64KB，混进
	// 清单会无声放大带宽，且 PhoneServer zod 到手即剥、纯浪费。详情契约
	// ≠ 清单契约。旧 journal 无该行 → nil（omitempty 不下发）。
	Subagents []AgentVibeSubagent `json:"subagents,omitempty"`
}

// AgentVibeSubagent 是一次子 run（Task 工具）的读侧汇总。同 task_id 的
// journal 行合并为同一实例（start 建 entry，finish 补终态，tool 行归入
// Tools）；不同 task_id 永不合并（task_id 含回合 messageID，写侧保证唯一，
// 同名子agent跨回合各占一条）。缺 finish 行的 entry Status 保持 started
// （中断/断电场景的面板降级语义）。
type AgentVibeSubagent struct {
	TaskID      string `json:"task_id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// MessageID SUB-05:派发这个子 run 的父回合 assistant message id。与实时帧
	// 的 message_id 同源,详情重拉后网页 / 手机仍能定位「同一次派发属于哪个父
	// 回合」;旧 journal 行没有该键时省略(不靠拆 task_id 猜)。
	MessageID string `json:"message_id,omitempty"`
	// Status ∈ started|completed|failed（finish 行的 status 键透传）。
	Status      string                  `json:"status"`
	Summary     string                  `json:"summary,omitempty"`
	Result      string                  `json:"result,omitempty"`
	TotalTokens int64                   `json:"total_tokens,omitempty"`
	DurationMs  int64                   `json:"duration_ms,omitempty"`
	StartedAt   string                  `json:"started_at,omitempty"`
	EndedAt     string                  `json:"ended_at,omitempty"`
	Tools       []AgentVibeSubagentTool `json:"tools,omitempty"`
	// Turns SUB-19:子 run 的逐回合输出(journal kind=subagent_turn 行,按回合序)。
	// 只读查看用——每回合 text 封顶、回合数封顶(读侧常量),不进清单/同步出口。
	Turns []AgentVibeSubagentTurn `json:"turns,omitempty"`
}

// AgentVibeSubagentTurn 子 run 的一个回合输出(assistant 正文 + 可选思考 + 用量)。
type AgentVibeSubagentTurn struct {
	Turn     int    `json:"turn"`
	Text     string `json:"text"`
	Thinking string `json:"thinking,omitempty"`
	Tokens   int    `json:"tokens,omitempty"`
	Ts       string `json:"ts,omitempty"`
}

// AgentVibeSubagentTool 是子 run 的一条工具轨迹（journal kind=tool 行带
// subagent_task_id 关联字段）。按文件序（时间序）追加。
type AgentVibeSubagentTool struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary,omitempty"`
	IsError bool   `json:"is_error,omitempty"`
	Ts      string `json:"ts,omitempty"`
}

// AgentVibeDiagnostics 是 agentcore 会话一次 run 的终态诊断快照。JSON 键与
// 实时通道（ai.run.progress 携带的 diagnostics 字段）一致，手机端两路
// （实时心跳 / 详情回放）按同一套字段消费。
type AgentVibeDiagnostics struct {
	// Turns 是最后一次 run 实际执行的回合数。
	Turns int `json:"turns"`
	// ContextTokens 是该 run 最后一次上游报告的本轮输入 token 数（含缓存），
	// 自动压缩后为压缩后的估算值。
	ContextTokens int `json:"context_tokens"`
	// ContextWindow 是该 run 的有效上下文窗口。
	ContextWindow int `json:"context_window"`
	// DupStreak / ErrStreak / TruncStreak 是三个无进展守卫终止时的连击计数。
	DupStreak   int `json:"dup_streak"`
	ErrStreak   int `json:"err_streak"`
	TruncStreak int `json:"trunc_streak"`
	// StopReason 是最近一个回合的上游停止原因。
	StopReason string `json:"stop_reason,omitempty"`
	// ElapsedMs 是该 run 的总耗时（毫秒）。
	ElapsedMs int64 `json:"elapsed_ms"`
	// Terminal 恒为 true（终态快照），保留键是为了与实时通道的字段形状对齐。
	Terminal bool `json:"terminal,omitempty"`
	// Reason 是内核给出的结构化终止真因。
	Reason string `json:"reason,omitempty"`
	// Status 是 end 行的 status ∈ success|stopped|error。
	Status string `json:"status,omitempty"`
	// Error 是宿主落进 end 行的最终错误文案（Reason 为空时的回退显示值）。
	Error string `json:"error,omitempty"`
}

// AgentVibeAttachment 是消息携带的图片引用（spec 2026-11-05-chat-image-
// pipeline §3.3）。Ref=相对持久附件缓存根——网页经
// /api/agent/ai/attachment?ref= 取图，绝不携带 COS/预签名 URL。先上梅
// （agentcore journal msg 行携带；server zod 剥未知字段、手机契约未消费，
// 同 Thinking 先例——网页 Phase 1 即点亮）。
type AgentVibeAttachment struct {
	Name  string `json:"name"`
	Mime  string `json:"mime,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
	Ref   string `json:"ref"`
}

type AgentVibeMessage struct {
	ID        string `json:"id,omitempty"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp,omitempty"`
	Index     int    `json:"index,omitempty"`
	// Seq 是 journal 写侧分配的会话级单调序号（2026-11-10 聊天记录身份化），
	// 与 Index 的区别：Index 是「本轮扫描内第几条转录行」，分页/截断一变就
	// 漂移；Seq 是「这条记录在会话内第几个落盘」，跨进程重启、跨端合并、
	// 跨页翻历史都恒等。跨端排序与幂等合并一律以 Seq 为准。
	// 0 = 旧 agent/旧文件无该字段（前端按 Index/数组序回落）。
	Seq int64 `json:"seq,omitempty"`
	// Thinking 是回合级思考文本(journal kind=turn 行携带)。2026-10-31 起
	// 随 turn 行回放下发;server zod 剥未知字段、手机契约未消费——先上梅,
	// Phase 1/2(思考历史渲染+门控)再点亮,避免届时再动传输结构。
	Thinking string `json:"thinking,omitempty"`
	// InterruptCount RUN-04:中断说明行携带的会话回合链连续中断次数(仅 agent
	// 注入的 interrupted- 系统行有值;首次中断为 1)。网页据此在 ≥3 时收起一键续跑。
	InterruptCount int `json:"interrupt_count,omitempty"`
	// Attachments 是用户消息携带的图片引用（journal kind=msg 行的
	// attachments 字段，2026-11-05 聊天图片链路新增）。纯图消息 Content
	// 为空、仅靠本字段渲染缩略图。
	Attachments []AgentVibeAttachment `json:"attachments,omitempty"`
}

type AgentVibeTranscriptPage struct {
	Limit               int    `json:"limit"`
	Count               int    `json:"count"`
	TotalCount          int    `json:"total_count,omitempty"`
	HasMore             bool   `json:"has_more"`
	NextBeforeMessageID string `json:"next_before_message_id,omitempty"`
	Order               string `json:"order,omitempty"`
}

type AgentRuntimeSnapshot struct {
	AIConversations []AgentVibeSession     `json:"ai_conversations"`
	Terminals       []AgentTerminalRuntime `json:"terminals"`
	CollectedAt     string                 `json:"collected_at"`
}

type AgentTerminalRuntime struct {
	ID           string `json:"id"`
	Shell        string `json:"shell"`
	CWD          string `json:"cwd"`
	PTY          bool   `json:"pty"`
	StartedAt    string `json:"started_at"`
	LastActiveAt string `json:"last_active_at"`
}

type AgentTerminalScrollback struct {
	SessionID  string `json:"session_id"`
	Encoding   string `json:"encoding"`
	Status     string `json:"status"` // "live" | "exited"
	Data       string `json:"data"`
	Truncated  bool   `json:"truncated"`
	CapturedAt string `json:"captured_at"`
}

type AgentLaunchRequest struct {
	Tool        string   `json:"tool"`
	CommandLine string   `json:"command_line"`
	Args        []string `json:"args"`
	CWD         string   `json:"cwd"`
	Mode        string   `json:"mode"`
}

type AgentLaunchResponse struct {
	SessionID string `json:"session_id"`
	Tool      string `json:"tool"`
	Command   string `json:"command"`
	CWD       string `json:"cwd,omitempty"`
	Mode      string `json:"mode"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}
