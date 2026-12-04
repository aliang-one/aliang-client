package models

const (
	AgentProtocolVersion = "2026-08-02"

	AgentHTTPRegisterEndpoint   = "/api/devices/register"
	AgentHTTPStatusSyncEndpoint = "/api/agent/status"
	AgentWSEndpoint             = "/ws/agent"

	AgentEventHello                   = "agent.hello"
	AgentEventHeartbeat               = "agent.heartbeat"
	AgentEventRegistered              = "agent.registered"
	AgentEventHeartbeatAck            = "agent.heartbeat.ack"
	AgentEventSessionRefresh          = "agent.session.refresh"
	AgentEventSessionRefreshAck       = "agent.session.refresh.ack"
	AgentEventError                   = "agent.error"
	AgentEventDeviceUnbound           = "device.unbound"
	AgentEventDeviceSettings          = "device.settings.updated"
	AgentEventProjectSettings         = "project.settings.updated"
	AgentEventInventoryRefresh        = "agent.inventory.refresh"
	AgentEventTunnelConfigure         = "tunnel.configure"
	AgentEventTunnelConfigured        = "tunnel.configured"
	AgentEventTunnelStatus            = "tunnel.status"
	AgentEventTunnelError             = "tunnel.error"
	AgentEventTerminalCreate          = "terminal.create"
	AgentEventTerminalCreated         = "terminal.created"
	AgentEventTerminalInput           = "terminal.input"
	AgentEventTerminalOutput          = "terminal.output"
	AgentEventTerminalResize          = "terminal.resize"
	AgentEventTerminalResized         = "terminal.resized"
	AgentEventTerminalClose           = "terminal.close"
	AgentEventTerminalExit            = "terminal.exit"
	AgentEventTerminalError           = "terminal.error"
	AgentEventTerminalReplay          = "terminal.replay"
	AgentEventTerminalSessions        = "terminal.sessions" // agent→server: full set of LIVE sessions, broadcast after registration ack so the server can converge its stale records
	AgentEventAISessionCreate         = "ai.session.create"
	AgentEventAISessionCreated        = "ai.session.created"
	AgentEventAISessionClose          = "ai.session.close"
	AgentEventAISessionClosed         = "ai.session.closed"
	AgentEventAIMessage               = "ai.message"
	AgentEventAIRunStart              = "ai.run.start"
	AgentEventAISessionBound          = "ai.session.bound"
	AgentEventAIMessageReceived       = "ai.message.received" // agent→cloud receipt ack; drives the admin per-turn pipeline's "Agent 已收到" confirmed node
	AgentEventAISteer                 = "ai.steer"            // cloud→agent: append user input to the active Codex app-server turn
	AgentEventAISteerAck              = "ai.steer.ack"        // agent→cloud: non-terminal steer delivery/result ack
	AgentEventAIRunStarted            = "ai.run.started"
	AgentEventAIDelta                 = "ai.delta"
	AgentEventAIDone                  = "ai.done"
	AgentEventAIRunProgress           = "ai.run.progress" // server→mobile: live per-run files_touched_count + git_changed_count
	AgentEventAIRunEventAck           = "ai.run.event.ack"
	AgentEventGoalRunEventAck         = "goal.run.event.ack"
	AgentEventAIRename                = "ai.session.rename"     // server→agent: user renamed a conversation on the phone; the agent persists it into its durable rename cache
	AgentEventAIRenameAck             = "ai.session.rename.ack" // agent→server: rename accepted/rejected; carries the agent-clock title_updated_at PhoneServer's latestOf guard compares against
	AgentEventAISessionTitleUpdated   = "ai.session.title.updated"
	AgentEventAIStop                  = "ai.stop"
	AgentEventAITuiSync               = "ai.tui.sync" // server→agent: best-effort "phone turn landed" digest for an imported session; agent gates + injects into the live TUI's messaging UDS, no reply by design
	AgentEventAIStatus                = "ai.status"
	AgentEventAIError                 = "ai.error"
	AgentEventChannelAlert            = "agent.channel.alert" // agent→cloud: 设备级通道告警(平台凭据过期等),30min 限频;与 ai.* 无关,手机不得据此判设备离线
	AgentEventAIApprovalRequest       = "ai.approval.request"
	AgentEventAIApprovalResponse      = "ai.approval.response"
	AgentEventAIApprovalRequestAck    = "ai.approval.request.ack" // server→client: request received/stored
	AgentEventAIApprovalAck           = "ai.approval.ack"         // client→server: receipt+result of a decision (observed delivery)
	AgentEventAIApprovalSync          = "ai.approval.sync"        // client→server: list still-pending approvals (reconcile + liveness)
	AgentEventAIApprovalCancelled     = "ai.approval.cancelled"   // bidirectional: dialogue went inactive, approvals dropped
	AgentEventAIApprovalState         = "ai.approval.state"       // server→client: server-side status of an approval (e.g. still pending)
	AgentEventAIOptionRequest         = "ai.option.request"       // agent→server: 请求用户在多个方案中选择
	AgentEventAIOptionResponse        = "ai.option.response"      // server→agent: 用户的选择结果
	AgentEventAIOptionCancelled       = "ai.option.cancelled"     // 双向: 选择对话失活，作废待选
	AgentEventAITranscriptWatch       = "ai.session.transcript.watch"
	AgentEventAITranscriptChanged     = "ai.session.transcript.changed"
	AgentEventAISessionSubscribe      = "ai.session.subscribe"    // server→agent: 订阅一个会话的实时事件（本机聊天 WS 与阶段3云端代订阅共用帧型）
	AgentEventAISessionUnsubscribe    = "ai.session.unsubscribe"  // server→agent: 退订
	AgentEventAISessionSnapshot       = "ai.session.snapshot"     // client→server: 订阅握手回包（转录+待审批+状态）
	AgentEventAIRunNotice             = "ai.run.notice"           // client→server: 非致命运行期提示（resume_missing 等）
	AgentEventToolAskRequest          = "tool_ask.request"        // agent→server: 自有 MCP 交互工具调用,等手机作答(阻塞 CC 的 tool_use→tool_result 间隙)
	AgentEventToolAskResponse         = "tool_ask.response"       // server→agent: 手机作答/过期,按 interaction_id(=CC tool_use_id)幂等回填
	AgentEventToolAskCancel           = "tool_ask.cancel"         // agent→server: 超时/run 终结/CC 报错,主动翻卡终态
	AgentEventAICommand               = "ai.command"              // agent→cloud: structured command execution (Bash / codex commandExecution) for activity-feed rendering
	AgentEventAIFileChange            = "ai.file_change"          // agent→cloud: structured file edit (Write/Edit/MultiEdit / codex fileChange) with ±lines + diff
	AgentEventAIThinking              = "ai.thinking"             // agent→cloud: streamed model reasoning (claude thinking_delta / codex reasoning) kept off the prose channel
	AgentEventAIUsage                 = "ai.usage"                // agent→cloud: per-turn token usage surfaced from the provider
	AgentEventUsageReport             = "usage.report"            // agent→cloud: Claude Code 本地会话小时级用量聚合（后台材料，勿与逐轮 ai.usage 混淆）
	AgentEventAITask                  = "ai.task"                 // agent→cloud: task/todo list snapshot (claude TodoWrite)
	AgentEventAISubagent              = "ai.subagent"             // agent→cloud: 子 agent(Task/Agent 工具)生命周期,phase=queued|started|progress|completed|failed|interrupted(queued=并发闸排队态,2026-11-10 ③;仅 agentcore 桥产出,claude Task 无此值),task_id 为事件键
	AgentEventAISubagentControl       = "ai.subagent.control"     // cloud→agent: 子 agent 控制(list/stop/steer),按 session_id+task_id 定位一个在跑子 run
	AgentEventAISubagentControlAck    = "ai.subagent.control.ack" // agent→cloud: 控制结果(result=ok|stopping|queued|not_found|not_running|unsupported|error)
	AgentEventFileList                = "file.list"
	AgentEventFileListResult          = "file.list.result"
	AgentEventFileRead                = "file.read"
	AgentEventFileReadResult          = "file.read.result"
	AgentEventFileError               = "file.error"
	AgentEventFileUpload              = "file.upload"
	AgentEventFileUploadProgress      = "file.upload.progress"
	AgentEventFileUploadResult        = "file.upload.result"
	AgentEventFileUploadCancel        = "file.upload.cancel"
	AgentEventFileWrite               = "file.write"        // server→agent: 手机端原生远程编辑(内联 content,原子写)
	AgentEventFileWriteResult         = "file.write.result" // agent→server: file.write 终态(ok/size_bytes/sha256)
	AgentEventTransferUpload          = "transfer.upload"   // server→agent: 源设备按分块计划打包直传 COS（同账号设备互传）
	AgentEventTransferProgress        = "transfer.progress" // agent→server: 收/发双向进度（direction 区分），节流 5%/1s
	AgentEventTransferResult          = "transfer.result"   // agent→server: 单次传输的终态帧；业务键是 transfer_id，request_id 缺失/陈旧也必须被应用
	AgentEventTransferReceive         = "transfer.receive"  // server→agent: 目标设备拉 COS 落盘（Range 续传 + sha256 校验）
	AgentEventTransferCancel          = "transfer.cancel"   // server→agent: 中止在飞任务（豁免 enabled-device 门禁，照 file.upload.cancel 先例）
	AgentEventGitStatus               = "git.status"
	AgentEventGitStatusResult         = "git.status.result"
	AgentEventGitStatusError          = "git.status.error"
	AgentEventGitLog                  = "git.log"
	AgentEventGitLogResult            = "git.log.result"
	AgentEventGitLogError             = "git.log.error"
	AgentEventEnvInfo                 = "env.info"
	AgentEventEnvInfoResult           = "env.info.result"
	AgentEventEnvInfoError            = "env.info.error"
	AgentEventProjectDetail           = "project.detail"
	AgentEventProjectDetailResult     = "project.detail.result"
	AgentEventAISessionDetail         = "ai.session.detail"
	AgentEventAISessionDetailResult   = "ai.session.detail.result"
	AgentEventSlashCommandsList       = "slash.commands.list"
	AgentEventSlashCommandsListResult = "slash.commands.list.result"
	AgentEventSlashCommandsListError  = "slash.commands.list.error"
	AgentEventToolsList               = "tools.list"
	AgentEventToolsListResult         = "tools.list.result"
	AgentEventGoalPlan                = "goal.plan"
	AgentEventGoalPlanAIRequest       = "goal.plan.ai.request"
	AgentEventGoalPlanAIResponse      = "goal.plan.ai.response"
	AgentEventGoalPlanAIError         = "goal.plan.ai.error"
	AgentEventGoalPlanResult          = "goal.plan.result"
	AgentEventGoalPlanError           = "goal.plan.error"
	AgentEventGoalVerify              = "goal.verify"
	AgentEventGoalVerifyResult        = "goal.verify.result"
	AgentEventGoalVerifyError         = "goal.verify.error"
	// 事件监听器(specs/005-event-listener §2/FR-4/FR-5):server 注册表下行
	// 推镜像 + agent 事件上行面。upsert/remove 走 handleRemoteAgentMessage
	// 显式 case(稳定处理,不走工具注册表 default 臂);event(.reject) 由
	// file_tail watcher 批消费,常量先行登记 wire 契约。
	AgentEventListenerUpsert      = "listener.upsert"       // server→agent: 注册表行变更推镜像(updated_at LWW 仲裁在 agent 侧镜像存储)
	AgentEventListenerRemove      = "listener.remove"       // server→agent: 注册表行删除(载荷可只带 id+updated_at,容忍完整行)
	AgentEventListenerEvent       = "listener.event"        // agent→server: 事件命中上行(§1.5 ListenerEvent 契约原样,无信封包装)
	AgentEventListenerEventReject = "listener.event.reject" // server→agent: 拒绝回执{reason, permanent}——agent 侧按 FR-6 计数/终态
	AgentEventListenerTriggered   = "listener.triggered"    // server→agent: 云端触发引擎命中帧{listener_id, title, summary}——agent 原样账号级广播给仪表盘 AI-chat socket(Task 14,best-effort 展示数据,无回执)
	// 设备互访阶段 1（spec 2026-10-29-device-peer-link-and-profile-design §5.2）：
	// 一次性命令执行帧族。与 LLM 工具事件（peer.exec/peer.fetch_file/
	// peer.device_info/peer.device_note，走注册表 default 臂）是两套名空间——
	// 工具层经服务端 REST 编排下发本帧族，工具事件本身不产生 request 帧。
	AgentEventPeerExecRequest  = "peer.exec.request"  // server→B: A 设备发起的命令执行请求
	AgentEventPeerExecResult   = "peer.exec.result"   // B→server→A: 执行回显（真实 exit_code 或 -1+fail_reason）
	AgentEventPeerExecRejected = "peer.exec.rejected" // server→A: 服务端裁决拒绝（ACL/离线/限流/busy）——服务端实现路由,客户端登记契约+静默消费

	// 设备互访阶段 2 增量 2（spec §6）：LAN 直连文件数据面的信令帧。COS 对象
	// 仍是真值源——协商成功仅是把「一次性临时 TLS listener」候选附进
	// transfer.receive 的 direct_candidates，任何失败 A 静默落回 COS。
	AgentEventPeerLanListen       = "peer.lan.listen"        // server→B(源设备): 拉起一次性临时文件 listener
	AgentEventPeerLanListenResult = "peer.lan.listen.result" // B→server: 绑定结果(addr+fingerprint)或失败原因
	// 上传腿 LAN 直连(角色互换):A(目标设备)拉起一次性收件 listener,B(源设备)
	// 直推文件——省掉 B→COS 的全量上行广域网段。凭据模型与 peer.lan.listen
	// 完全同构(token 单用途短时 + 现签证书指纹钉扎)。
	AgentEventPeerLanPushListen       = "peer.lan.push.listen"        // server→A(目标设备): 拉起一次性收件 listener
	AgentEventPeerLanPushListenResult = "peer.lan.push.listen.result" // A→server: 绑定结果(addr+fingerprint)或失败原因
)

// mesh UDP 打洞（plan 2026-11-12-mesh-udp-punch）：punch 信令帧族，走平台 WS
// 的 peer 帧家族（peer.exec.*/peer.lan.* 先例）。session 由 A 经服务端编排下
// 发，result 回绑定结果，candidates 经服务端按 session_id 转发对端。独立成块
// 以免长常量名迫使上方块整体重排空白（照 TerminalQuota 块先例）。
const (
	AgentEventPeerPunchSession       = "peer.punch.session"        // server→B(A 发起): 请求起一次性 punch listener
	AgentEventPeerPunchSessionResult = "peer.punch.session.result" // B→server→A: 绑定结果(port+fingerprint)或失败原因
	AgentEventPeerPunchCandidates    = "peer.punch.candidates"     // 双向经 server 按 session_id 转发对端: STUN 公网候选交换
)

// Terminal output quota challenge protocol (spec §5.2). There is NO
// pause/resume gate: after a challenge is emitted output keeps streaming; a
// granted challenge only clears the pending state, and an unanswered one kills
// the session at the next checkpoint (kill_at_bytes); max_bytes is the
// absolute cap that kills regardless of pending state. Kept in its own block
// so the long constant names do not force a whitespace realignment of the
// block above.
const (
	AgentEventTerminalQuotaChallengeRequired = "terminal.quota.challenge_required" // agent → server: cumulative output crossed a quota checkpoint; challenge now pending, output keeps streaming
	AgentEventTerminalQuotaResolved          = "terminal.quota.resolved"           // server → agent: challenge granted; clears the pending challenge (an unanswered one kills the session at the next checkpoint)
)

// 远程协助帧族(remote-assist P1)。终端面复用既有 terminal.* 帧族
// (session_id 带 assist- 前缀即路由 assist 门控),本族只承载会话信令。
// 独立成块照 punch/TerminalQuota 块先例(避免上方主块整体重排空白)。
const (
	AgentEventAssistRequestUp = "assist.request"  // 设备→云端:申请协助(带留言)
	AgentEventAssistCancel    = "assist.cancel"   // 设备→云端:撤销申请/结束会话
	AgentEventAssistApproved  = "assist.approved" // 云端→设备:admin 已批准(带 session_id)
	AgentEventAssistRejected  = "assist.rejected" // 云端→设备:admin 已拒绝
	AgentEventAssistEnd       = "assist.end"      // 双向:任一侧结束(带 reason,见 assistEndReason)
	AgentEventAssistState     = "assist.state"    // 云端→设备:房间状态镜像(预留,P1 仅记录日志)

	// rrweb 页面镜像帧族(remote-assist P2):方向恒为 云端→设备→观看端
	// 纯中继——admin 观看页采集侧注入的 rrweb 事件/全量快照与导航兜底,
	// 设备不改写载荷、不进状态机、无回帧,原样扇给观看端注册表。
	AgentEventAssistRrEvent    = "assist.rr.event"    // 云端→设备→观看端:rrweb 事件增量(纯中继)
	AgentEventAssistRrSnapshot = "assist.rr.snapshot" // 云端→设备→观看端:rrweb 全量快照(纯中继)
	AgentEventAssistNav        = "assist.nav"         // 云端→设备→观看端:整页跳转兜底 {url}(纯中继)
)

type AgentProtocolContract struct {
	Version   string                   `json:"version"`
	HTTP      []AgentProtocolHTTPRoute `json:"http"`
	WebSocket AgentProtocolWebSocket   `json:"websocket"`
	Streams   []AgentProtocolStream    `json:"streams"`
}

type AgentProtocolHTTPRoute struct {
	Name           string   `json:"name"`
	Method         string   `json:"method"`
	Path           string   `json:"path"`
	Auth           string   `json:"auth"`
	RequestFields  []string `json:"request_fields"`
	ResponseFields []string `json:"response_fields"`
	Notes          string   `json:"notes,omitempty"`
}

type AgentProtocolWebSocket struct {
	Path        string               `json:"path"`
	Auth        string               `json:"auth"`
	ClientSends []AgentProtocolEvent `json:"client_sends"`
	ServerSends []AgentProtocolEvent `json:"server_sends"`
	ClosePolicy string               `json:"close_policy"`
	HeartbeatMs int                  `json:"heartbeat_ms"`
}

type AgentProtocolEvent struct {
	Type     string   `json:"type"`
	Required []string `json:"required,omitempty"`
	Optional []string `json:"optional,omitempty"`
	Emits    []string `json:"emits,omitempty"`
}

type AgentProtocolStream struct {
	Name        string   `json:"name"`
	Event       string   `json:"event"`
	Required    []string `json:"required"`
	Optional    []string `json:"optional,omitempty"`
	Description string   `json:"description"`
}

func DefaultAgentProtocolContract() AgentProtocolContract {
	return AgentProtocolContract{
		Version: AgentProtocolVersion,
		HTTP: []AgentProtocolHTTPRoute{
			{
				Name:           "register_device",
				Method:         "POST",
				Path:           AgentHTTPRegisterEndpoint,
				Auth:           "Authorization: Bearer <user_access_token>",
				RequestFields:  []string{"device_id"},
				ResponseFields: []string{"device_id", "device"},
				Notes:          "Registration uses the logged-in user identity. Device details are sent later over sync_agent_status and agent.hello.",
			},
			{
				Name:           "sync_agent_status",
				Method:         "POST",
				Path:           AgentHTTPStatusSyncEndpoint,
				Auth:           "Authorization: Bearer <user_access_token>",
				RequestFields:  []string{"device_id", "status", "device_name", "platform", "agent_version", "capabilities", "tools", "history", "projects", "vibe_sessions", "authorized_directories", "started_at", "collected_at", "load"},
				ResponseFields: []string{"status", "device", "settings", "project_count", "vibe_session_count"},
				Notes:          "Sent after registration and on explicit sync. A 401 response means the user session must be recovered or hard-invalidated; a device_id owned by another user is rejected.",
			},
			{
				Name:           "disable_local_agent",
				Method:         "POST",
				Path:           "/api/agent/disable",
				Auth:           "local dashboard or local auth hook",
				RequestFields:  []string{"reason?"},
				ResponseFields: []string{"status", "enabled", "registered", "remote_connected", "sync_status", "sync_message"},
				Notes:          "Local-only control endpoint. Supported reasons include manual, logout, auth_expired, and device_unbound; disabling actively closes the remote websocket and local terminal/AI sessions.",
			},
		},
		WebSocket: AgentProtocolWebSocket{
			Path:        AgentWSEndpoint,
			Auth:        "Authorization: Bearer <user_access_token>; X-Aliang-Device-ID: <device_id>",
			ClosePolicy: "Transient websocket disconnects detach terminal PTYs (kept alive, ring-buffered, replayed on re-attach) and never kill AI sessions. Terminal sessions are killed only by explicit terminal.close, device disable/unbind, remote_terminal_enabled=false, or agent process shutdown.",
			HeartbeatMs: 10000,
			ClientSends: []AgentProtocolEvent{
				{Type: AgentEventHello, Required: []string{"type", "device_id", "protocol_version", "device_name", "platform", "agent_version", "capabilities", "tools", "history", "projects", "vibe_sessions", "started_at"}, Optional: []string{"host", "authorized_directories", "collected_at", "load", "agent_tools", "agent_tools_rev", "subagents"}},
				{Type: AgentEventHeartbeat, Required: []string{"type", "device_id", "ts"}, Optional: []string{"load"}},
				{Type: AgentEventSessionRefresh, Required: []string{"type", "access_token"}},
				{Type: AgentEventTerminalCreated, Required: []string{"type", "session_id", "shell", "cwd", "rows", "cols"}, Optional: []string{"pty", "resumed", "exited", "started_at"}},
				{Type: AgentEventTerminalOutput, Required: []string{"type", "session_id", "encoding", "data"}},
				{Type: AgentEventTerminalResized, Required: []string{"type", "session_id", "rows", "cols", "pty"}},
				{Type: AgentEventTerminalExit, Required: []string{"type", "session_id", "exit_code"}},
				{Type: AgentEventTerminalError, Required: []string{"type", "session_id", "error"}},
				{Type: AgentEventTerminalReplay, Required: []string{"type", "session_id", "encoding", "data", "seq", "final", "status"}, Optional: []string{"truncated"}},
				{Type: AgentEventTerminalSessions, Required: []string{"type", "sessions"}},
				// truncate_applied：撤回重发回显（create 带 truncate_before_message_id 时）。
				{Type: AgentEventAISessionCreated, Required: []string{"type", "session_id", "mode", "project_path", "provider", "state"}, Optional: []string{"state=idle", "truncate_applied"}},
				{Type: AgentEventAIMessageReceived, Required: []string{"type", "session_id", "message_id", "run_id", "event_seq"}, Optional: []string{"received_at"}},
				{Type: AgentEventAIRunStarted, Required: []string{"type", "session_id", "message_id", "provider", "mode", "project_path", "run_id", "event_seq"}, Optional: []string{"state=running", "agent_emitted_at_ms"}},
				{Type: AgentEventAISteerAck, Required: []string{"type", "session_id", "message_id", "result"}, Optional: []string{"error", "code", "acked_at"}},
				{Type: AgentEventAIDelta, Required: []string{"type", "session_id", "message_id", "channel", "delta", "run_id", "event_seq"}, Optional: []string{"agent_emitted_at_ms", "agent_started_to_first_text_ms"}},
				{Type: AgentEventAIDone, Required: []string{"type", "session_id", "message_id", "run_id", "event_seq"}},
				{Type: AgentEventAIRunProgress, Required: []string{"type", "session_id", "run_id", "event_seq"}, Optional: []string{"message_id", "files_touched_count", "git_changed_count", "retry_active", "retry_attempt", "retry_max", "retry_delay_ms", "error_status", "error_type"}},
				{Type: AgentEventAICommand, Required: []string{"type", "session_id", "message_id", "item_id", "status", "run_id", "event_seq"}, Optional: []string{"command", "cwd", "exit_code", "output"}},
				{Type: AgentEventAIFileChange, Required: []string{"type", "session_id", "message_id", "item_id", "run_id", "event_seq"}, Optional: []string{"path", "kind", "added", "removed", "diff", "changes"}},
				{Type: AgentEventAIThinking, Required: []string{"type", "session_id", "message_id", "delta", "run_id", "event_seq"}},
				{Type: AgentEventAIUsage, Required: []string{"type", "session_id", "run_id", "event_seq"}, Optional: []string{"message_id", "input_tokens", "output_tokens", "cache_read_tokens", "model"}},
				{Type: AgentEventUsageReport, Required: []string{"type", "records"}},
				{Type: AgentEventAITask, Required: []string{"type", "session_id", "message_id", "tasks", "run_id", "event_seq"}},
				// 子 agent 生命周期 + 控制回执（2026-11-17 审计补登：整族此前漏登，
				// 自述契约无任何出口）。task_id 为事件键，服务端按 (session,msg,task)
				// 幂等 upsert + 终态防回退；phase 全集
				// queued|started|progress|completed|failed|interrupted（queued=并发
				// 闸排队态，仅 agentcore 桥产出）。
				{Type: AgentEventAISubagent, Required: []string{"type", "session_id", "message_id", "task_id", "phase"}, Optional: []string{"tool_use_id", "description", "subagent_type", "spawn_depth", "task_type", "is_backgrounded", "current_step", "status_detail", "last_tool", "tool_uses", "total_tokens", "duration_ms", "summary", "output_file", "started_at", "ended_at", "run_id", "event_seq"}},
				{Type: AgentEventAISubagentControlAck, Required: []string{"type", "session_id", "task_id", "result"}, Optional: []string{"action", "error", "code", "detail", "run_id", "event_seq", "acked_at"}},
				{Type: AgentEventAIStatus, Required: []string{"type", "session_id", "status", "run_id", "event_seq"}},
				{Type: AgentEventAIError, Required: []string{"type", "session_id", "error", "run_id", "event_seq"}, Optional: []string{"message_id", "error_status", "error_type", "error_code", "retry_attempt", "retry_max", "detail", "status"}},
				{Type: AgentEventChannelAlert, Required: []string{"type", "code", "message", "since"}, Optional: []string{"consecutive_401"}},
				{Type: AgentEventAIApprovalRequest, Required: []string{"type", "session_id", "message_id", "approval_id", "provider", "kind", "status", "run_id", "event_seq"}, Optional: []string{"title", "reason", "command", "cwd", "tool_name", "tool_input", "file_changes", "available_decisions", "decision", "raw", "matched_rule_id", "policy_version", "expires_at"}},
				{Type: AgentEventAIApprovalAck, Required: []string{"type", "session_id", "approval_id", "result"}, Optional: []string{"delivery_id"}},
				{Type: AgentEventAIApprovalSync, Required: []string{"type"}, Optional: []string{"pending"}},
				{Type: AgentEventAIApprovalCancelled, Required: []string{"type", "session_id"}, Optional: []string{"approval_ids", "reason"}},
				// 跨端会话统一（spec 2026-10-28 §4.1）：agent 发——订阅握手回包 + 非致命运行期提示。
				{Type: AgentEventAITranscriptChanged, Required: []string{"type", "session_id"}},
				{Type: AgentEventAISessionSnapshot, Required: []string{"type", "session_id"}, Optional: []string{"transcript", "pending_approvals", "status"}},
				{Type: AgentEventAIRunNotice, Required: []string{"type", "session_id", "code"}, Optional: []string{"message_id", "detail"}},
				{Type: AgentEventAISessionClosed, Required: []string{"type", "session_id"}, Optional: []string{"run_id", "event_seq"}},
				{Type: AgentEventFileListResult, Required: []string{"type", "request_id", "path", "entries"}},
				{Type: AgentEventFileReadResult, Required: []string{"type", "request_id", "path", "encoding", "content"}, Optional: []string{"sha256"}},
				{Type: AgentEventFileUploadResult, Required: []string{"type", "request_id", "ok", "size_bytes", "http_status"}},
				// file.upload.progress / file.upload.cancel 此前在用但从未登记（漏登先例，本次补齐）。
				{Type: AgentEventFileUploadProgress, Required: []string{"type", "request_id", "uploaded_bytes", "total_bytes"}},
				{Type: AgentEventTransferProgress, Required: []string{"type", "transfer_id", "direction", "bytes_done", "total_bytes"}, Optional: []string{"request_id", "part_number"}},
				{Type: AgentEventTransferResult, Required: []string{"type", "transfer_id", "ok"}, Optional: []string{"request_id", "etags", "path", "size_bytes", "sha256", "error_code", "error", "via", "lan_fail_stage"}},
				{Type: AgentEventGitStatusResult, Required: []string{"type", "request_id", "is_repo"}, Optional: []string{"branch", "status", "generated_at"}},
				{Type: AgentEventEnvInfoResult, Required: []string{"type", "request_id", "os"}, Optional: []string{"arch", "shell", "user", "versions", "generated_at"}},
				{Type: AgentEventGitStatusError, Required: []string{"type", "request_id", "error"}},
				{Type: AgentEventEnvInfoError, Required: []string{"type", "request_id", "error"}},
				{Type: AgentEventProjectDetailResult, Required: []string{"type", "request_id", "project"}},
				{Type: AgentEventAISessionDetailResult, Required: []string{"type", "request_id", "session"}},
				{Type: AgentEventSlashCommandsListResult, Required: []string{"type", "request_id", "project_path", "commands"}, Optional: []string{"generated_at", "verified", "claude_version", "capability_generation"}},
				{Type: AgentEventToolsListResult, Required: []string{"type", "request_id"}, Optional: []string{"rev", "tools", "generated_at"}},
				{Type: AgentEventSlashCommandsListError, Required: []string{"type", "request_id", "error"}},
				{Type: AgentEventFileError, Required: []string{"type", "request_id", "error"}, Optional: []string{"error_code"}},
				{Type: AgentEventFileWriteResult, Required: []string{"type", "request_id", "ok"}, Optional: []string{"path", "size_bytes", "sha256"}},
				{Type: AgentEventError, Required: []string{"type", "error"}},
				{Type: AgentEventAIRenameAck, Required: []string{"type", "session_id", "accepted"}, Optional: []string{"title_updated_at", "error"}},
				{Type: AgentEventAISessionTitleUpdated, Required: []string{"type", "session_id", "title", "title_updated_at"}},
				{Type: AgentEventAIOptionRequest, Required: []string{"type", "session_id", "option_id", "options", "run_id", "event_seq"}, Optional: []string{"message_id", "title", "header", "summary", "v", "allow_custom", "multi", "provider", "status", "selected", "custom_text"}},
				{Type: AgentEventToolAskRequest, Required: []string{"type", "session_id", "interaction_id"}, Optional: []string{"tool_name", "tool_input", "expires_at", "status", "answer", "reason", "message_id", "title", "options", "allow_custom", "multi", "provider", "device_id"}},
				{Type: AgentEventGoalPlanAIRequest, Required: []string{"type", "request_id", "goal_id", "planning_attempt_id", "ai_session_id", "turn", "messages"}},
				{Type: AgentEventGoalPlanResult, Required: []string{"type", "request_id", "workspace_fingerprint_before", "workspace_fingerprint_after", "proposal"}, Optional: []string{"provider_run_id"}},
				{Type: AgentEventGoalPlanError, Required: []string{"type", "request_id", "error"}},
				{Type: AgentEventGoalVerifyResult, Required: []string{"type", "request_id", "batch_id", "workspace_fingerprint_before", "workspace_fingerprint_after", "results"}},
				{Type: AgentEventGoalVerifyError, Required: []string{"type", "request_id", "error"}},
				{Type: AgentEventTunnelConfigured, Required: []string{"type", "request_id", "device_id", "state", "changed"}},
				{Type: AgentEventTunnelStatus, Required: []string{"type", "device_id", "state"}, Optional: []string{"error"}},
				{Type: AgentEventTunnelError, Required: []string{"type", "error"}, Optional: []string{"request_id"}},
				// 设备互访阶段 1（spec §5.2）：B 端执行回显。exit_code 为 -1 表示
				// 未能正常结束（busy/start_failed/workdir_missing/timeout），真实
				// 终态写在 fail_reason；正常结束回 shell 真实退出码。stdout/stderr
				// 各 256KiB 封顶，超出置 truncated。
				{Type: AgentEventPeerExecResult, Required: []string{"type", "request_id", "target_device_id", "exit_code"}, Optional: []string{"stdout", "stderr", "truncated", "duration_ms", "fail_reason"}},
				// 远程协助信令(remote-assist P1,审计 P6 补登):帧族常量早已
				// 登记(AgentEventAssist* 块)但契约自述漏登整族——对外下发表
				// 缺族=按契约构建的生产端断链。载荷最小(session_id 恒带,设备
				// 身份由平台侧从连接取):request 带留言,cancel 是设备侧收口
				// (client_end/撤销);end 双向帧设备侧形态,reason 云侧必填
				// 缺失拒帧(云侧形态另登 ServerSends 尾块,两端各一条)。
				{Type: AgentEventAssistRequestUp, Required: []string{"type", "session_id"}, Optional: []string{"message"}},
				{Type: AgentEventAssistCancel, Required: []string{"type", "session_id"}},
				{Type: AgentEventAssistEnd, Required: []string{"type", "session_id", "reason"}},
			},
			ServerSends: []AgentProtocolEvent{
				{Type: AgentEventRegistered, Optional: []string{"device_id"}},
				{Type: AgentEventHeartbeatAck},
				{Type: AgentEventAIRunEventAck, Required: []string{"type", "run_id", "accepted_seq", "run_state_version"}, Optional: []string{"result"}},
				{Type: AgentEventGoalRunEventAck, Required: []string{"type", "goal_run_id"}, Optional: []string{"accepted_seq", "result", "reason"}},
				{Type: AgentEventSessionRefreshAck, Optional: []string{"ok", "auth_expires_at"}},
				{Type: AgentEventDeviceUnbound},
				{Type: AgentEventDeviceSettings, Required: []string{"device"}},
				{Type: AgentEventProjectSettings, Required: []string{"path"}, Optional: []string{"project_id", "approval_policy"}},
				{Type: AgentEventTerminalCreate, Required: []string{"type", "session_id"}, Optional: []string{"shell", "cwd", "rows", "cols", "attach"}, Emits: []string{AgentEventTerminalCreated, AgentEventTerminalReplay, AgentEventTerminalOutput, AgentEventTerminalExit, AgentEventTerminalError}},
				{Type: AgentEventTerminalInput, Required: []string{"type", "session_id", "data"}, Emits: []string{AgentEventTerminalOutput, AgentEventTerminalError}},
				{Type: AgentEventTerminalResize, Required: []string{"type", "session_id", "rows", "cols"}, Emits: []string{AgentEventTerminalResized, AgentEventTerminalError}},
				{Type: AgentEventTerminalClose, Required: []string{"type", "session_id"}, Emits: []string{AgentEventTerminalExit}},
				// truncate_before_message_id：撤回重发专用——截断 journal 到该 msg
				// 行之前，宿主从截断后 journal 全文重建 history（帧不携带
				// transcript）；仅 agentcore 生效。
				{Type: AgentEventAISessionCreate, Required: []string{"type", "session_id"}, Optional: []string{"project_path", "mode", "provider", "tool", "model", "effort", "approval_mode", "source_session_id", "resume_session_id", "initial_context", "transcript", "truncate_before_message_id", "claude_remote_policy"}, Emits: []string{AgentEventAISessionCreated, AgentEventAIError}},
				{Type: AgentEventAIMessage, Required: []string{"type", "session_id", "message_id", "content"}, Optional: []string{"attachments", "provider", "tool", "model", "project_path", "approval_mode", "source_session_id", "resume_session_id", "claude_remote_policy", "surface"}, Emits: []string{AgentEventAIMessageReceived, AgentEventAIRunStarted, AgentEventAIDelta, AgentEventAIThinking, AgentEventAICommand, AgentEventAIFileChange, AgentEventAIUsage, AgentEventAITask, AgentEventAIApprovalRequest, AgentEventAISubagent, AgentEventAIRunProgress, AgentEventAIDone, AgentEventAIError}},
				{Type: AgentEventAISteer, Required: []string{"type", "session_id", "message_id", "content"}, Optional: []string{"mode", "surface"}, Emits: []string{AgentEventAISteerAck}},
				{Type: AgentEventAIApprovalResponse, Required: []string{"type", "session_id", "approval_id", "decision"}, Optional: []string{"message_id", "scope", "raw", "delivery_id", "attempt"}, Emits: []string{AgentEventAIApprovalAck, AgentEventAIStatus, AgentEventAIError}},
				{Type: AgentEventAIApprovalState, Required: []string{"type", "approval_id", "status"}, Optional: []string{"session_id"}},
				// 跨端会话统一（spec 2026-10-28 §4.1）：agent 收——本机聊天 WS 与阶段3云端代订阅共用帧型。
				{Type: AgentEventAITranscriptWatch, Required: []string{"type", "session_id"}, Optional: []string{"source_session_id", "provider", "enabled"}, Emits: []string{AgentEventAITranscriptChanged}},
				{Type: AgentEventAISessionSubscribe, Required: []string{"type", "session_id"}},
				{Type: AgentEventAISessionUnsubscribe, Required: []string{"type", "session_id"}},
				{Type: AgentEventAIStop, Required: []string{"type", "session_id"}, Optional: []string{"run_id", "source_session_id"}, Emits: []string{AgentEventAIStatus}},
				// 子 agent 控制面（2026-11-17 审计补登）：cloud→agent 定向控制。
				// result 全集见 AgentEventAISubagentControlAck 常量注释。
				{Type: AgentEventAISubagentControl, Required: []string{"type", "session_id", "task_id", "action"}, Optional: []string{"content", "message_id"}, Emits: []string{AgentEventAISubagentControlAck}},
				{Type: AgentEventAITuiSync, Required: []string{"type", "session_id", "source_session_id", "digest"}, Optional: []string{"project_path"}, Emits: nil},
				{Type: AgentEventAIRename, Required: []string{"type", "session_id", "title"}, Optional: []string{"project_path", "provider", "tool", "source_session_id", "resume_session_id"}, Emits: []string{AgentEventAIRenameAck}},
				{Type: AgentEventAISessionClose, Required: []string{"type", "session_id"}, Emits: []string{AgentEventAISessionClosed}},
				{Type: AgentEventFileList, Required: []string{"type", "request_id", "project_path", "path"}, Optional: []string{"max_entries"}, Emits: []string{AgentEventFileListResult, AgentEventFileError}},
				{Type: AgentEventFileRead, Required: []string{"type", "request_id", "project_path", "path"}, Optional: []string{"max_bytes"}, Emits: []string{AgentEventFileReadResult, AgentEventFileError}},
				{Type: AgentEventFileUpload, Required: []string{"type", "request_id", "project_path", "path", "upload_url", "max_bytes"}, Emits: []string{AgentEventFileUploadProgress, AgentEventFileUploadResult, AgentEventFileError}},
				{Type: AgentEventFileUploadCancel, Required: []string{"type", "request_id"}},
				// 手机端原生远程编辑(spec 2026-11-02 §D3):内联 content 回写,
				// 512KiB 上限与 file.read 对称;expected_sha256 乐观锁防与 AI
				// 回合并发互踩;门禁照 file.read/upload 同列 enabled-device 清单。
				{Type: AgentEventFileWrite, Required: []string{"type", "request_id", "project_path", "path", "content"}, Optional: []string{"encoding", "expected_sha256"}, Emits: []string{AgentEventFileWriteResult, AgentEventFileError}},
				// 设备间互传（spec 2026-10-25-device-file-transfer-design）：upload/receive 走 enabled-device 门禁，
				// cancel 豁免（照 file.upload.cancel 先例——中途被禁用的设备仍须能收尾）。
				// size_bytes/sha256 登记时可为 0/空，设备在 transfer.result 里回填真实值（流式打包无法先验）。
				{Type: AgentEventTransferUpload, Required: []string{"type", "request_id", "transfer_id", "filename", "source_path", "upload"}, Optional: []string{"size_bytes", "sha256", "max_bytes", "is_directory_archive", "source", "direct_upload_candidates"}, Emits: []string{AgentEventTransferProgress, AgentEventTransferResult}},
				{Type: AgentEventTransferReceive, Required: []string{"type", "request_id", "transfer_id", "filename", "size_bytes", "sha256", "get_url"}, Optional: []string{"is_directory_archive", "target_dir", "object_etag", "max_bytes", "source", "direct_candidates"}, Emits: []string{AgentEventTransferProgress, AgentEventTransferResult}},
				{Type: AgentEventTransferCancel, Required: []string{"type", "transfer_id"}, Emits: []string{AgentEventTransferResult}},
				{Type: AgentEventGitStatus, Required: []string{"type", "request_id", "cwd"}, Emits: []string{AgentEventGitStatusResult, AgentEventGitStatusError}},
				{Type: AgentEventEnvInfo, Required: []string{"type", "request_id", "cwd"}, Emits: []string{AgentEventEnvInfoResult, AgentEventEnvInfoError}},
				{Type: AgentEventProjectDetail, Required: []string{"type", "request_id", "project_id", "project_path"}, Emits: []string{AgentEventProjectDetailResult, AgentEventFileError}},
				{Type: AgentEventAISessionDetail, Required: []string{"type", "request_id"}, Optional: []string{"session_id", "source_session_id", "project_path", "limit", "before_message_id", "before_timestamp"}, Emits: []string{AgentEventAISessionDetailResult, AgentEventFileError}},
				{Type: AgentEventSlashCommandsList, Required: []string{"type", "request_id", "project_path"}, Optional: []string{"session_id", "provider", "include_user_level", "include_plugins", "claude_remote_policy"}, Emits: []string{AgentEventSlashCommandsListResult, AgentEventSlashCommandsListError}},
				{Type: AgentEventToolsList, Required: []string{"type", "request_id"}, Emits: []string{AgentEventToolsListResult}},
				{Type: AgentEventAIOptionResponse, Required: []string{"type", "session_id", "option_id", "selected"}, Optional: []string{"message_id", "custom_text", "decision", "delivery_id"}, Emits: []string{AgentEventAIRunStarted, AgentEventAIDelta, AgentEventAIRunProgress, AgentEventAIDone, AgentEventAIError, AgentEventAIOptionRequest}},
				{Type: AgentEventGoalPlan, Required: []string{"type", "request_id", "protocol_version", "goal_id", "planning_attempt_id", "ai_session_id", "project_path", "objective", "plan_skill", "planner_timeout_ms"}, Optional: []string{"conversation_context"}, Emits: []string{AgentEventGoalPlanAIRequest, AgentEventGoalPlanResult, AgentEventGoalPlanError}},
				{Type: AgentEventGoalPlanAIResponse, Required: []string{"type", "request_id", "goal_id", "planning_attempt_id", "ai_session_id", "response"}, Emits: []string{AgentEventGoalPlanResult, AgentEventGoalPlanError}},
				{Type: AgentEventGoalPlanAIError, Required: []string{"type", "request_id", "error"}, Emits: []string{AgentEventGoalPlanError}},
				{Type: AgentEventGoalVerify, Required: []string{"type", "request_id", "goal_id", "verification_batch_id", "project_path", "checks"}, Emits: []string{AgentEventGoalVerifyResult, AgentEventGoalVerifyError}},
				{Type: AgentEventTunnelConfigure, Required: []string{"type", "request_id", "device_id", "piko_upstream_url", "tunnel_token", "route_public_key", "expires_at"}, Optional: []string{"allow_private_targets"}, Emits: []string{AgentEventTunnelConfigured, AgentEventTunnelStatus, AgentEventTunnelError}},
				{Type: AgentEventAIOptionCancelled, Required: []string{"type", "session_id"}, Optional: []string{"option_ids", "reason"}},
				// 设备互访阶段 1（spec §5.2）：A 设备经服务端编排下发的命令执行请求。
				// B 端串行（同设备同时 1 个，忙即回 busy）、env 最小集、输出 256KiB 封顶。
				{Type: AgentEventPeerExecRequest, Required: []string{"type", "request_id", "source_device_id", "command"}, Optional: []string{"timeout_ms", "workdir"}, Emits: []string{AgentEventPeerExecResult}},
				// peer.exec.rejected 是服务端对 A 设备的裁决回包（ACL/离线/限流/busy/
				// timeout/target_missing_capability）；reason 是裁决语义的载体，必填。
				// agent 不据此动作（A 侧工具走同步 REST 编排），登记契约 + 静默消费。
				{Type: AgentEventPeerExecRejected, Required: []string{"type", "request_id", "reason"}},
				// 设备互访阶段 2（spec §6）：LAN 直连协商。token 是服务端签发的
				// 单用途短时凭据（≤30s），advertise_ip 是两端同子网的重叠对提示。
				// B 绑定成功立即回 result（addr+fingerprint），服务过程异步单连接。
				{Type: AgentEventPeerLanListen, Required: []string{"type", "request_id", "transfer_id", "token", "source_path", "size_bytes"}, Optional: []string{"sha256", "advertise_ip", "ttl_seconds"}, Emits: []string{AgentEventPeerLanListenResult}},
				{Type: AgentEventPeerLanListenResult, Required: []string{"type", "request_id", "ok"}, Optional: []string{"addr", "fingerprint", "fail_reason"}},
				// 上传腿 LAN 直连(P1-4,角色互换):A(目标设备)拉一次性收件
				// listener,B 直推。filename/target_dir 供 A 落盘(收件围栏同款),
				// max_bytes 是 A 侧越限闸;绑定回包与 peer.lan.listen 同形。
				{Type: AgentEventPeerLanPushListen, Required: []string{"type", "request_id", "transfer_id", "token", "filename"}, Optional: []string{"target_dir", "max_bytes", "advertise_ip", "ttl_seconds"}, Emits: []string{AgentEventPeerLanPushListenResult}},
				{Type: AgentEventPeerLanPushListenResult, Required: []string{"type", "request_id", "ok"}, Optional: []string{"addr", "fingerprint", "fail_reason"}},
				// mesh UDP 打洞（plan 2026-11-12-mesh-udp-punch §帧契约）：punch
				// 信令三帧，照 peer.lan 先例整族就近登记。session 由 A 经服务端
				// 发起（ttl_seconds 必填——一次性 listener 的存活上限）；result 回
				// port+fingerprint；candidates 双向经 server 按 session_id 转发
				// 对端——STUN 公网候选交换，数组字段表内照惯例用裸名。
				// purpose 缺省=mesh（老版本帧兼容）；transfer 腿显式捎带 transfer_id。
				{Type: AgentEventPeerPunchSession, Required: []string{"type", "request_id", "session_id", "token", "ttl_seconds"}, Optional: []string{"advertise_ip", "purpose", "transfer_id"}, Emits: []string{AgentEventPeerPunchSessionResult}},
				// public=公网直连声明(punch-public-peer):B 判本机候选可直拨。
				{Type: AgentEventPeerPunchSessionResult, Required: []string{"type", "request_id", "ok"}, Optional: []string{"port", "fingerprint", "fail_reason", "public"}},
				{Type: AgentEventPeerPunchCandidates, Required: []string{"type", "session_id", "candidates"}},
				// 远程协助信令 + rrweb 中继(remote-assist P1/P2,审计 P6 补登):
				// 云端→设备裁决回包 + assist.end 双向帧云侧形态(reason 云侧
				// 必填缺失拒帧,与 ClientSends 尾块同一帧两端各登一条);state
				// 是房间状态镜像(P1 仅日志,帧值可能缺省)。rr 三帧对设备不
				// 透明纯扇出——enabled-device 门覆盖全族,设备不改写载荷、不
				// 进状态机、无回帧;载荷键真源在管理端采集侧,本仓只有
				// session_id 硬证据,Optional 键名按帧语义保守登记
				// (event/snapshot/url),不虚标 Required。
				{Type: AgentEventAssistApproved, Required: []string{"type", "session_id"}},
				{Type: AgentEventAssistRejected, Required: []string{"type", "session_id"}},
				{Type: AgentEventAssistEnd, Required: []string{"type", "session_id", "reason"}},
				{Type: AgentEventAssistState, Required: []string{"type", "session_id"}, Optional: []string{"state"}},
				{Type: AgentEventAssistRrEvent, Required: []string{"type", "session_id"}, Optional: []string{"event"}},
				{Type: AgentEventAssistRrSnapshot, Required: []string{"type", "session_id"}, Optional: []string{"snapshot"}},
				{Type: AgentEventAssistNav, Required: []string{"type", "session_id", "url"}},
			},
		},
		Streams: []AgentProtocolStream{
			{Name: "terminal", Event: AgentEventTerminalOutput, Required: []string{"session_id", "encoding", "data"}, Description: "PTY bytes are forwarded as text chunks in arrival order."},
			{Name: "ai_chat", Event: AgentEventAIDelta, Required: []string{"session_id", "message_id", "channel", "delta", "run_id", "event_seq"}, Optional: []string{"provider"}, Description: "Headless AI CLI stdout/stderr is streamed as soon as bytes arrive."},
			{Name: "ai_approval", Event: AgentEventAIApprovalRequest, Required: []string{"session_id", "message_id", "approval_id", "provider", "kind", "status", "run_id", "event_seq"}, Optional: []string{"title", "reason", "command", "cwd", "tool_name", "tool_input", "file_changes", "available_decisions", "decision", "matched_rule_id", "policy_version", "expires_at"}, Description: "Headless AI CLI permission requests are surfaced to the user and resumed only after an ai.approval.response decision. matched_rule_id/policy_version carry the approval-policy context that triggered the escalation (optional; absent for auto-approved tools, which never reach the cloud)."},
			{Name: "ai_run_notice", Event: AgentEventAIRunNotice, Required: []string{"session_id", "code"}, Optional: []string{"message_id", "detail"}, Description: "Non-fatal run notices (e.g. resume_missing: native session absent, continuing as a fresh conversation). Informational; runs always continue."},
			{Name: "assist_rr", Event: AgentEventAssistRrEvent, Required: []string{"session_id"}, Description: "rrweb page-mirror events are relayed verbatim to the viewer; the device never parses or rewrites the payload."},
		},
	}
}
