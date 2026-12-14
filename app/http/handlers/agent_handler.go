package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"aliang.one/nursorgate/app/http/common"
	"aliang.one/nursorgate/app/http/middleware"
	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"

	"github.com/gorilla/websocket"
)

// agentProxyDataTimeout 是仪表盘数据面代理（会话列表/转录/终端回放）的期限。
// 这些读取在 runtime 侧可能触发冷转录扫描（liang-dev 实测 30s+），走 12s
// 控制面 client 会被掐断并退化成「空列表 + 200」（2026-10-21 事故），所以
// 单独走无硬超时的 client，由这里的 context 期限兜底。
const agentProxyDataTimeout = 45 * time.Second

type AgentHandler struct {
	service *services.AgentService
	client  *http.Client
	// dataClient 不设 Timeout：期限由 agentProxyDataTimeout 的 context 控制。
	dataClient *http.Client
	// fsClient 零硬超时:FS download/upload 是大文件流(100MiB 慢链路轻松
	// 超 12s),client.Timeout 会罩住流式 body 中途掐断并误报 503「user
	// agent 未运行」(proxyDataIfNeeded 同族事故,2026-10-21);取消由浏览器
	// 请求 ctx 管(客户端断开即取消),期限不设上限。
	fsClient *http.Client
	// assistClient 页面镜像代理专用(审计 P3):零硬超时与 fsClient 同口径
	// (镜像大资产流不吃硬期限,ctx 取消兜底),但不跟随重定向
	// (ErrUseLastResponse=3xx 原样返回)——共享 fsClient 默认跟随 10 跳,
	// 镜像腿的点段 301 loopback 自拨链由此断掉;不就地改 fsClient(FS 上传
	// 下载/数据面代理共用,行为面外溢)。
	assistClient *http.Client
}

func NewAgentHandler(service *services.AgentService) *AgentHandler {
	if service == nil {
		service = services.GetSharedAgentService()
	}
	return &AgentHandler{
		service:      service,
		client:       &http.Client{Timeout: 12 * time.Second},
		dataClient:   &http.Client{},
		fsClient:     &http.Client{},
		assistClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// aiStreamUpgrader upgrades the in-app chat WebSocket. Same-origin policy
// (see aiStreamHostAllowed) so the bundled web UI can connect directly and
// drive the local Claude Code / Codex headless run.
var aiStreamUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     aiStreamHostAllowed,
}

// aiStreamHostAllowed 聊天 WS 的同源闸（2026-11-19 重写，生产实证 LAN 假断线）：
//   - 带 Origin（浏览器恒带）：真同源才放行——Origin 的 host:port 与 r.Host
//     一致。仪表盘页 aiSocketUrl() 取 window.location.host，与 r.Host 恒同源，
//     所以 LAN IP 打开仪表盘（172.16.222.1:56431）照常能聊；第三方页面开着
//     ws://设备IP 的跨站连接（Origin=攻击页 ≠ 本机）在此断掉——比旧实现更严，
//     旧实现只看 r.Host 是否 localhost，连 Origin 都不看。
//   - 无 Origin（curl/脚本直连）：仍要求 loopback，保持「聊天面对非浏览器
//     客户端只在本机暴露」的既有底线。
//
// 旧行为（只认 localhost Host）把 LAN 浏览的每条对话变成 403→前端重连失败→
// 「与设备的连接已中断」假断线（2026-11-19 liang-dev 实证）。Origin 解析失败
// 或为 "null"（file:// 页）一律拒绝。抽成函数供 Upgrader 与 core 透传路径
// （ai_stream_proxy.go）共用，防再漂移。
func aiStreamHostAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		host := strings.Split(r.Host, ":")[0]
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	// 仪表盘端口（56431/56432）非默认端口，浏览器 Origin 恒带端口，
	// 精确比较 host:port 即可，不做 host-only 宽松匹配。
	return strings.EqualFold(u.Host, r.Host)
}

// HandleAIStream is the local chat WebSocket endpoint (/api/agent/ai/stream).
// It bridges the web UI to the agent AI manager: each inbound JSON message is
// dispatched locally (ai.session.create / ai.message / ai.stop / ai.session.close)
// and every event the manager emits (ai.run.started, ai.delta, ai.done, ai.error)
// is written straight back over the same socket, giving the page a live,
// token-by-token stream plus the running -> done status transitions.
func (h *AgentHandler) HandleAIStream(w http.ResponseWriter, r *http.Request) {
	// 握手鉴权双闸（2026-11-21 审计拍板「握手要登录态」+评审 blocker 修订）：
	// 有效 dashboard session cookie ∥ loopback 来源。
	// ① cookie 闸堵原威胁：Origin 同源闸只能拦浏览器跨站 CSRF，LAN 非浏览器
	//    进程伪造 Origin+Host 但无有效 cookie → 401（审批面=命令执行，此前
	//    dashboard 登录态完全不参与此通道）。cookie（SameSite=Strict）随同站
	//    WS 握手自动携带。
	// ② loopback 豁免覆盖：core→agent 透传腿恒 127.0.0.1（两进程 session 存
	//    储分路径且内存隔离——runtimepath ResolveStateDir 按 daemon/user 分叉，
	//    cookie 单向转发到 agent 不可验），本机 TUI 等既有「聊天面对非浏览器
	//    客户端只在本机暴露」不变量。handshakeAgent 另行原样转发浏览器
	//    Cookie（同用户单二进制部署两进程共享 session 存储时可验）。
	if !middleware.ValidateDashboardSession(r) && !middleware.IsLoopbackRequest(r) {
		middleware.RequireDashboardSession(w, r)
		return
	}
	// 2026-10-28 统一：仪表盘聊天必须在 agent 进程跑（journal/统一清单与手机
	// 同源）。core 角色一律 TCP 透传到 56433，绝不本地兜底——本地跑的会话进不
	// 了任何记录（2026-10-27 liang-dev 事故）。
	if !services.IsUserAgentRuntime() {
		proxyAIStream(w, r)
		return
	}
	conn, err := aiStreamUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	var writeMu sync.Mutex
	writeJSON := func(payload interface{}) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		// 5s 写期限（自跨端 parity 线移植）：origin socket 的写是 emitter
		// fanOutWrite 的内联路径，客户端半死（不读不断）时 WriteJSON 无限期
		// 挂起会拖死整个 run 的事件发布。超时报错返回后，fanOutWrite 照常
		// 扇出副本给其他端，origin 的错误语义走调用方自己的终态屏障。
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteJSON(payload)
	}

	// 跨端同态（spec §4.1）：本地聊天连接注册进 socket 注册表，事件扇出与
	// 审批广播靠它；连接退出即注销（pump 所有权契约见 registerAISocket）。
	// defer 顺序：注销先于 conn.Close（LIFO）——先停 pump 再关连接。
	socketID := h.service.RegisterLocalAIChatSocket(writeJSON)
	defer h.service.UnregisterLocalAIChatSocket(socketID)
	if err := writeJSON(map[string]interface{}{"type": "presence.ready"}); err != nil {
		return
	}

	for {
		var msg map[string]interface{}
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		if msg == nil {
			// 字面量 null 帧解码为 nil map：直接盖标记会 panic，静默跳过。
			continue
		}
		if socketID != "" {
			// 内部标记（"__" 前缀，禁止转发到任何对端）：message()/create() 读它
			// 落 session.originSocket，runEmitter 据此做 origin 去重扇出。
			msg[services.AgentAIOriginSocketField] = socketID
		}
		h.service.DispatchLocalAI(msg, writeJSON)
	}
}

// HandleToolAskMCP 自有交互工具 MCP 端点(tool_ask bridge):协议层交官方
// SDK,鉴权/关联由 bridge 的 per-run token 把关(见 services.agentToolAskBridge)。
func (h *AgentHandler) HandleToolAskMCP(w http.ResponseWriter, r *http.Request) {
	h.service.HandleToolAskMCP(w, r)
}

// ---------------------------------------------------------------------------
// 设备互访本地面（peer-link / `aliang mcp` stdio 面的 HTTP 后端）。
//
// 鉴权=56433 loopbackOnly+零 token 既有红线（本机同用户才够得着），不新增
// 凭据面；出网凭据由本进程持有（services.*Local 门面注释的认证三层模型）。
// 核心进程（56431）与本 runtime（56433）两侧都要注册——双注册教训
//（缺任一侧=404 透传，2026-10-21 liang-dev 实测）。
// ---------------------------------------------------------------------------

func (h *AgentHandler) HandlePeerExec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	defer r.Body.Close()
	var payload struct {
		DeviceID  string `json:"device_id"`
		Command   string `json:"command"`
		TimeoutMs int    `json:"timeout_ms"`
		Workdir   string `json:"workdir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&payload); err != nil {
		common.Error(w, http.StatusBadRequest, "Invalid peer exec payload", nil)
		return
	}
	// 630s=工具层 ctx 上限（服务端 fence 600s 先行裁决），与注册表护栏一致。
	ctx, cancel := context.WithTimeout(r.Context(), 630*time.Second)
	defer cancel()
	text, err := h.service.PeerExecLocal(ctx, payload.DeviceID, payload.Command, payload.TimeoutMs, payload.Workdir)
	if err != nil {
		common.Error(w, http.StatusBadGateway, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"result": text})
}

// HandlePeerTransferFile 统一互传入口(Phase 3 互传语义统一,2026-11-29):
// POST /api/agent/peer/transfer-file {source_device_id?, target_device_id?,
// source_path}——「二选一、缺省侧=本机」,fetch/push 只是方向陈述。形状预检
// 在本地拦(不烧网络往返);授权(grants/总闸)/掩蔽/能力位校验全在服务端与
// 两端 agent,这里不重复。peer_fetch_file 旧端点原样保留(deprecated 别名)。
func (h *AgentHandler) HandlePeerTransferFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	defer r.Body.Close()
	var payload struct {
		SourceDeviceID string `json:"source_device_id"`
		TargetDeviceID string `json:"target_device_id"`
		SourcePath     string `json:"source_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&payload); err != nil {
		common.ErrorBadRequest(w, "Invalid peer transfer payload", nil)
		return
	}
	source := strings.TrimSpace(payload.SourceDeviceID)
	target := strings.TrimSpace(payload.TargetDeviceID)
	if (source == "") == (target == "") {
		common.ErrorBadRequest(w,
			"exactly one of source_device_id / target_device_id is required; the omitted side is this machine", nil)
		return
	}
	if strings.TrimSpace(payload.SourcePath) == "" {
		common.ErrorBadRequest(w, "source_path is required", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, err := h.service.PeerTransferFileLocal(ctx, source, target, payload.SourcePath)
	if err != nil {
		common.Error(w, http.StatusBadGateway, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"result": text})
}

func (h *AgentHandler) HandlePeerFetchFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	defer r.Body.Close()
	var payload struct {
		DeviceID   string `json:"device_id"`
		RemotePath string `json:"remote_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&payload); err != nil {
		common.Error(w, http.StatusBadRequest, "Invalid peer fetch payload", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, err := h.service.PeerFetchFileLocal(ctx, payload.DeviceID, payload.RemotePath)
	if err != nil {
		common.Error(w, http.StatusBadGateway, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"result": text})
}

func (h *AgentHandler) HandlePeerDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 14*time.Second)
	defer cancel()
	text, err := h.service.DeviceListLocal(ctx)
	if err != nil {
		common.Error(w, http.StatusBadGateway, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"result": text})
}

func (h *AgentHandler) HandlePeerDeviceInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 14*time.Second)
	defer cancel()
	text, err := h.service.DeviceInfoLocal(ctx, r.URL.Query().Get("device_id"))
	if err != nil {
		common.Error(w, http.StatusBadGateway, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"result": text})
}

func (h *AgentHandler) HandlePeerNote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	defer r.Body.Close()
	var payload struct {
		DeviceID string `json:"device_id"`
		Key      string `json:"key"`
		Value    string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&payload); err != nil {
		common.Error(w, http.StatusBadRequest, "Invalid peer note payload", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	text, err := h.service.DeviceNoteLocal(ctx, payload.DeviceID, payload.Key, payload.Value)
	if err != nil {
		common.Error(w, http.StatusBadGateway, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"result": text})
}

// HandlePeerGates GET 读 / POST 写本机两枚 peer 门禁开关（peer_exec_enabled /
// peer_fetch_enabled，2026-11-07 dashboard 面）。写经 proxyIfNeeded 落到
// user-agent：编排在云服务端且凭据（user JWT）在用户态进程，同 peer 家族
// 双注册纪律。POST 载荷至少一个显式布尔键（部分更新语义）。
func (h *AgentHandler) HandlePeerGates(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		ctx, cancel := context.WithTimeout(r.Context(), 14*time.Second)
		defer cancel()
		gates, err := h.service.DeviceGatesLocal(ctx)
		if err != nil {
			common.Error(w, http.StatusBadGateway, err.Error(), nil)
			return
		}
		common.Success(w, gates)
	case http.MethodPost:
		var req struct {
			PeerExecEnabled  *bool `json:"peer_exec_enabled"`
			PeerFetchEnabled *bool `json:"peer_fetch_enabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			common.ErrorBadRequest(w, "Invalid request body: boolean keys required", nil)
			return
		}
		if req.PeerExecEnabled == nil && req.PeerFetchEnabled == nil {
			common.ErrorBadRequest(w, "at least one of peer_exec_enabled / peer_fetch_enabled required", nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		gates, err := h.service.DeviceGateSetLocal(ctx, req.PeerExecEnabled, req.PeerFetchEnabled)
		if err != nil {
			common.Error(w, http.StatusBadGateway, err.Error(), nil)
			return
		}
		common.Success(w, gates)
	default:
		// common.Error 收业务码（100-299），直传 http.StatusMethodNotAllowed 会被
		// 映射成 500；此处须真实 405，同 HandlePeerMcp 的 http.Error 惯例。
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandlePeerGrants 按调用方授权管理面(Phase 2 互传语义统一,2026-11-29):
// GET 读 target(缺省=本机)的 grants 列表;PUT 授予/更新 caller 的 scopes
// (exec/fetch/transfer);DELETE 撤销 caller(查询参数 caller_device_id)。
// 透传云端 /api/devices/{target}/peer-grants 三端点(已在线),形状预检本地拦。
func (h *AgentHandler) HandlePeerGrants(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		ctx, cancel := context.WithTimeout(r.Context(), 14*time.Second)
		defer cancel()
		grants, err := h.service.PeerGrantsLocal(ctx, r.URL.Query().Get("target_device_id"))
		if err != nil {
			common.Error(w, http.StatusBadGateway, err.Error(), nil)
			return
		}
		common.Success(w, grants)
	case http.MethodPut:
		var req struct {
			TargetDeviceID string   `json:"target_device_id"`
			CallerDeviceID string   `json:"caller_device_id"`
			Scopes         []string `json:"scopes"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			common.ErrorBadRequest(w, "Invalid request body", nil)
			return
		}
		if strings.TrimSpace(req.CallerDeviceID) == "" {
			common.ErrorBadRequest(w, "caller_device_id is required", nil)
			return
		}
		if len(req.Scopes) == 0 {
			common.ErrorBadRequest(w, "scopes must contain at least one of exec / fetch / transfer", nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		grant, err := h.service.PeerGrantSetLocal(ctx, req.TargetDeviceID, req.CallerDeviceID, req.Scopes)
		if err != nil {
			common.Error(w, http.StatusBadGateway, err.Error(), nil)
			return
		}
		common.Success(w, grant)
	case http.MethodDelete:
		caller := strings.TrimSpace(r.URL.Query().Get("caller_device_id"))
		if caller == "" {
			common.ErrorBadRequest(w, "caller_device_id query parameter is required", nil)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		result, err := h.service.PeerGrantRevokeLocal(ctx, r.URL.Query().Get("target_device_id"), caller)
		if err != nil {
			common.Error(w, http.StatusBadGateway, err.Error(), nil)
			return
		}
		common.Success(w, result)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *AgentHandler) HandleAIApprovalHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		// 必须走 http.Error 而非 common.Error：后者把 code 当业务码过
		// ErrorCodeToHTTPStatus，405 落 default → HTTP 500（handleAIMCPOp /
		// HandlePeerMcp 同款修法，TODOS agent-as-MCP 遗留账 5）。
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()
	var payload map[string]interface{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&payload); err != nil {
		common.Error(w, http.StatusBadRequest, "Invalid approval hook payload", nil)
		return
	}
	response, _ := h.service.HandleAIApprovalHook(
		r.Context(),
		r.URL.Query().Get("session_id"),
		r.URL.Query().Get("message_id"),
		r.URL.Query().Get("token"),
		payload,
	)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

// HandleAIMCPStart POST /api/agent/ai/mcp/start —— agent-as-MCP 工具面发起。
// 外部 MCP 客户端（Claude Code 等）的 ai_run_start 工具，经 stdio 工具面转成
// 对本端点的 POST；真正起 run 的是 runtime 进程里的 AI 管理器。
func (h *AgentHandler) HandleAIMCPStart(w http.ResponseWriter, r *http.Request) {
	h.handleAIMCPOp(w, r, func(ctx context.Context, body map[string]string) (map[string]interface{}, int, error) {
		return h.service.AgentMCPStart(ctx, body["project_path"], body["content"], body["provider"], body["session_id"])
	})
}

// HandleAIMCPStatus POST /api/agent/ai/mcp/status —— 查询工具面会话运行态。
func (h *AgentHandler) HandleAIMCPStatus(w http.ResponseWriter, r *http.Request) {
	h.handleAIMCPOp(w, r, func(ctx context.Context, body map[string]string) (map[string]interface{}, int, error) {
		return h.service.AgentMCPStatus(ctx, body["session_id"])
	})
}

// HandleAIMCPApprove POST /api/agent/ai/mcp/approve —— 对工具面会话的待审批项下决议。
func (h *AgentHandler) HandleAIMCPApprove(w http.ResponseWriter, r *http.Request) {
	h.handleAIMCPOp(w, r, func(ctx context.Context, body map[string]string) (map[string]interface{}, int, error) {
		return h.service.AgentMCPApprove(ctx, body["session_id"], body["approval_id"], body["decision"])
	})
}

// handleAIMCPOp 是三个工具面端点共用的壳：方法闸 → 双进程分流 → 限长解码 →
// 转调 → 信封。
//
// 执行顺序不能换：method 闸必须在 proxyIfNeeded 之前（否则 GET 也会被转发到
// runtime，多一跳无谓错误）；proxyIfNeeded 必须在解码之前（core 侧只做透明
// 转发，body 要原样到达 runtime，先解码就会把流吃掉）。
//
// 信封形态由下游决定：invokeTool（cmd/mcp.go）只解包 data.result 字符串，
// 所以成功分支把 payload 序列化成字符串塞进 result，形状错整次工具调用报废。
func (h *AgentHandler) handleAIMCPOp(w http.ResponseWriter, r *http.Request, op func(context.Context, map[string]string) (map[string]interface{}, int, error)) {
	if r.Method != http.MethodPost {
		// 必须走 http.Error，不能走 common.Error：后者把 code 当业务码过
		// ErrorCodeToHTTPStatus，405 落在 default → HTTP 500（同型 bug 曾在
		// HandleAIApprovalHook：本意 405 实发 500，已修）。手写 405 还附带正确的
		// Allow 语义（ServeMux 兜底那条路径也带）。
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	body := map[string]string{}
	if err := common.DecodeRequest(r, &body); err != nil {
		common.ErrorBadRequest(w, "请求体非法", nil)
		return
	}
	payload, status, err := op(r.Context(), body)
	if err != nil {
		// 按 op 给出的 HTTP 语义码分流，不用业务码判断：两条路各有各的坑。
		// 503/405 必须走 http.Error（业务码 CodeServiceUnavailable=201 落在
		// 200-299 段，common.Error 会映射成 HTTP 500）。
		switch status {
		case http.StatusServiceUnavailable:
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		case http.StatusForbidden:
			common.Error(w, common.CodeForbidden, err.Error(), nil)
		case http.StatusConflict:
			common.Error(w, common.CodeConflict, err.Error(), nil)
		default:
			common.Error(w, common.CodeBadRequest, err.Error(), nil)
		}
		return
	}
	raw, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		common.ErrorInternalServer(w, "响应序列化失败", map[string]interface{}{"error": marshalErr.Error()})
		return
	}
	common.Success(w, map[string]interface{}{"result": string(raw)})
}

// HandleListenerMCPCreate POST /api/agent/listeners/mcp/create —— 监听器
// stdio MCP 面(监听器批 plan Task 13)。`aliang mcp` 的 listener_create 工具
// 经 stdio 面转成对本端点的 POST;真正干活的是 services 侧复用的 Task 12
// 共享处理器(零上下文:无环境会话,target_session_id 必填 fail-fast)。
func (h *AgentHandler) HandleListenerMCPCreate(w http.ResponseWriter, r *http.Request) {
	h.handleListenerMCPOp(w, r, services.ListenerMCPCreate)
}

// HandleListenerMCPList POST /api/agent/listeners/mcp/list —— 监听器全量列表。
func (h *AgentHandler) HandleListenerMCPList(w http.ResponseWriter, r *http.Request) {
	h.handleListenerMCPOp(w, r, services.ListenerMCPList)
}

// HandleListenerMCPUpdate POST /api/agent/listeners/mcp/update —— 监听器部分更新。
func (h *AgentHandler) HandleListenerMCPUpdate(w http.ResponseWriter, r *http.Request) {
	h.handleListenerMCPOp(w, r, services.ListenerMCPUpdate)
}

// HandleListenerMCPDelete POST /api/agent/listeners/mcp/delete —— 监听器删除。
func (h *AgentHandler) HandleListenerMCPDelete(w http.ResponseWriter, r *http.Request) {
	h.handleListenerMCPOp(w, r, services.ListenerMCPDelete)
}

// handleListenerMCPOp 是监听器 stdio 面四端点共用的壳:方法闸 → 双进程分流
// → 限长解码 → invoke → 信封。顺序约束与 handleAIMCPOp 同源:method 闸必须
// 在 proxyIfNeeded 之前;proxy 必须在解码之前(core 侧只做透明转发,body 要
// 原样到达 runtime)。
//
// 两处与 handleAIMCPOp 的刻意差异:
//  1. 解码目标是 map[string]interface{} 而非 map[string]string——create 的
//     source 是嵌套对象(params 对象整体透传),字符串表会把它吃掉;
//  2. 错误分支一律走 JSON 信封(common.Error)而非 http.Error——stdio 面
//     invokeTool 对纯文本 body 会整段丢弃并报「response is not JSON」,
//     msg 必须活在信封里才能如实到达模型(handleAIMCPOp 的 503 走
//     http.Error 是存量缺陷,不在此复制)。成功 data 是结构化对象,stdio
//     侧走 rawData 原样透传(mesh 读面同形)。
func (h *AgentHandler) handleListenerMCPOp(w http.ResponseWriter, r *http.Request, op func(context.Context, map[string]interface{}) (interface{}, int, error)) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		common.ErrorBadRequest(w, "读取请求体失败", nil)
		return
	}
	args := map[string]interface{}{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			common.ErrorBadRequest(w, "请求体非法", nil)
			return
		}
	}
	payload, status, err := op(r.Context(), args)
	if err != nil {
		switch status {
		case http.StatusServiceUnavailable:
			// 刻意映射:业务码 CodeServiceUnavailable=201 经 ErrorCodeToHTTPStatus
			// 落 HTTP 500(handleAIMCPOp 同款,非 bug)——stdio 面只消费
			// code!=0+msg,信封业务码 201 才承载「服务不可用」语义。
			common.Error(w, common.CodeServiceUnavailable, err.Error(), nil)
		case http.StatusConflict:
			common.Error(w, common.CodeConflict, err.Error(), nil)
		default:
			common.Error(w, common.CodeBadRequest, err.Error(), nil)
		}
		return
	}
	common.Success(w, payload)
}

func (h *AgentHandler) HandleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	common.Success(w, h.service.Status())
}

// HandleConfirmRebind 让本机属主放行「换绑到另一个账号」(NET-01 验收②)。
// 鉴权:必须是本机回环请求,或持有效仪表盘会话——与其它管理面写操作同口径。
func (h *AgentHandler) HandleConfirmRebind(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	resp, err := h.service.ConfirmRebind(middleware.IsLoopbackRequest(r) && r.Header.Get(services.AgentForwardedAuthorizationHeader) == "")
	if err != nil {
		writeAgentServiceError(w, "Failed to confirm rebind", err)
		return
	}
	common.Success(w, resp)
}

// HandleRejectRebind 让本机属主拒绝换绑,保持原绑定。
func (h *AgentHandler) HandleRejectRebind(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	h.service.RejectRebind()
	common.Success(w, h.service.Status())
}

func (h *AgentHandler) HandleEnable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	resp, err := h.service.EnableWithUserContext(r.Header.Get(services.AgentForwardedAuthorizationHeader), r.Header.Get(services.AgentForwardedUserKeyHeader))
	if err != nil {
		writeAgentServiceError(w, "Failed to enable agent", err)
		return
	}
	common.Success(w, resp)
}

// HandleAuthRecover re-enables an agent that was terminal-disabled by an
// auth_expired session, but only if a fresh valid token is now available. It is
// self-gating (RecoverIfAuthExpired is a no-op otherwise), so it is safe to
// nudge after every successful token refresh. Proxied to the user-agent server
// when this process isn't the runtime that owns agent state.
func (h *AgentHandler) HandleAuthRecover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	resp, err := h.service.RecoverIfAuthExpired()
	if err != nil {
		writeAgentServiceError(w, "Failed to recover agent", err)
		return
	}
	common.Success(w, resp)
}

// HandleReconnect (re)establishes the remote agent link. Idempotent: a no-op
// when already connected/connecting, or when no device_token / agent disabled.
// Proxied to the user-agent server when this process isn't the runtime that
// owns the WS connection. Used to bring the link back once the user session is
// restored (login or a successful token refresh). Note a session expiry does
// deregister: a WS-handshake 401 terminally disables the agent
// (disableWithReasonMessage clears Device/Registered), and registration only
// comes back through the recovery chain — auth rejection is forwarded to the
// session owner, whose refresh either re-enables and re-registers the device
// (RecoverIfAuthExpired) or lands in the refresh_invalid terminal state.
func (h *AgentHandler) HandleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	if err := h.service.EnsureRemoteConnection(); err != nil {
		writeAgentServiceError(w, "Failed to reconnect agent", err)
		return
	}
	common.Success(w, h.service.Status())
}

func (h *AgentHandler) HandleDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	reason := strings.TrimSpace(r.URL.Query().Get("reason"))
	if r.Body != nil {
		defer r.Body.Close()
		var req models.AgentDisableRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err == nil && strings.TrimSpace(req.Reason) != "" {
			reason = req.Reason
		}
	}
	common.Success(w, h.service.DisableWithReason(reason))
}

func (h *AgentHandler) HandleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	// DEBT-13:core 推来的 installation 级 device_id 优先于本进程自生成的
	// (Windows 双运行时身份分裂)。已注册绑定时 Adopt 拒换并返回 error,
	// 这里只 Warn 不阻断 sync——注册态照旧,身份分裂留给人处理。
	if coreID := strings.TrimSpace(r.Header.Get(services.AgentForwardedDeviceIDHeader)); coreID != "" {
		if err := h.service.AdoptCoreDeviceID(coreID); err != nil {
			logger.Warn(fmt.Sprintf("[AGENT-BOOT] adopt_core_device_id rejected error=%v", err))
		}
	}
	if err := h.service.SyncNowWithUserContext(r.Header.Get(services.AgentForwardedAuthorizationHeader), r.Header.Get(services.AgentForwardedUserKeyHeader)); err != nil {
		writeAgentServiceError(w, "Failed to sync agent device", err)
		return
	}
	common.Success(w, h.service.Status())
}

// HandleCoreIdentity GET /api/agent/core-identity —— 仅 core(routes.go),
// 56433 不注册(route parity 例外)。返回 core 进程的 installation 级
// device_id,供 user-agent 启动时对齐身份(DEBT-13):/api/agent/status 在 core
// 管理面恒 proxyIfNeeded 到 user-agent,user-agent 从 core 拉它会拿回自己。
func (h *AgentHandler) HandleCoreIdentity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if services.IsUserAgentRuntime() {
		common.Error(w, common.CodeNotFound, "not found", nil)
		return
	}
	common.Success(w, map[string]any{"device_id": services.GetSharedAgentService().CurrentDeviceID()})
}

// HandleTriggerUserAgentSync POST /api/agent/sync-user-agent —— 仅 core
// (routes.go),56433 不注册(route parity 例外)。让 core 向 user-agent 重推一次
// 凭据(RequestUserAgentStartupSync → POST 56433 /api/agent/sync 带
// X-Aliang-User-Authorization)。
//
// 场景:user-agent 的转发凭据是进程内存态,单独重启(独立的 systemd 单元 /
// 崩溃恢复)后为空,而 `start` 形态没有 IPC server 也没有 tray,没人触发
// sync。user-agent boot 时调本端点自取。回环免 cookie(RemoteDashboardAccess
// 中间件的回环分支);非回环 401。幂等:core 侧同 authHeader 合并。
func (h *AgentHandler) HandleTriggerUserAgentSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if services.IsUserAgentRuntime() {
		common.Error(w, common.CodeNotFound, "not found", nil)
		return
	}
	if err := services.RequestUserAgentStartupSync("user_agent_boot"); err != nil {
		// 没登录态时 requestLocalUserAgentSyncAfterAuth 会因 authHeader 空而
		// 报错——那是「没东西可推」,不是故障,200 带说明让调用方静默。
		common.Success(w, map[string]any{"synced": false, "reason": err.Error()})
		return
	}
	common.Success(w, map[string]any{"synced": true})
}

func (h *AgentHandler) HandleTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	common.Success(w, map[string]interface{}{"tools": h.service.Tools()})
}

func (h *AgentHandler) HandleProtocol(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	common.Success(w, models.DefaultAgentProtocolContract())
}

func (h *AgentHandler) HandleLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyIfNeeded(w, r) {
		return
	}
	var req models.AgentLaunchRequest
	if err := common.DecodeRequest(r, &req); err != nil {
		common.ErrorBadRequest(w, "Invalid request body", map[string]interface{}{"error": err.Error()})
		return
	}
	resp, err := h.service.Launch(req)
	if err != nil {
		common.ErrorBadRequest(w, err.Error(), nil)
		return
	}
	common.Success(w, resp)
}

// HandleAgentIntegrations 返回「MCP 与技能」页的只读报告（设备侧 MCP server
// 与 skill 清单 + 每项对 AliangCode 内核的生效状态）。纯读：不改任何配置。
// 非 runtime 角色走数据面代理（扫描 ~/.claude.json 等文件，冷读可能较慢）。
func (h *AgentHandler) HandleAgentIntegrations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyDataIfNeeded(w, r) {
		return
	}
	common.Success(w, h.service.AgentIntegrations())
}

// HandleAgentCapabilities RUN-08:内核 × 操作的能力矩阵(网页 / 手机同一份)。内核
// 语义是代码常量,外部 CLI 可用性看 PATH——本进程即可回答,不走数据面代理。
func (h *AgentHandler) HandleAgentCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if provider := strings.TrimSpace(r.URL.Query().Get("provider")); provider != "" {
		pc, ok := h.service.AgentProviderCapabilities(provider)
		if !ok {
			common.Error(w, common.CodeBadRequest, "unsupported AI provider", map[string]interface{}{"provider": provider})
			return
		}
		common.Success(w, pc)
		return
	}
	common.Success(w, h.service.AgentCapabilities())
}

// HandleVibeSessions returns local AI coding sessions as summaries. When this
// process is not the user-agent runtime and the runtime is unreachable, an
// empty list is returned so the page can show an empty state instead of an error.
func (h *AgentHandler) HandleVibeSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if services.IsUserAgentRuntime() {
		common.Success(w, map[string]interface{}{"sessions": h.service.VibeSessions()})
		return
	}
	// 数据面代理：runtime 侧冷扫描可能远超 12s 控制面超时，12s 掐断后这里的
	// 兜底空列表会把「运行中的 agent」误报成离线（2026-10-21 liang-dev 实测）。
	// 改走 dataClient + agentProxyDataTimeout 期限，兜底语义保持不变。
	ctx, cancel := context.WithTimeout(r.Context(), agentProxyDataTimeout)
	defer cancel()
	if err := h.proxyToUserAgentClient(ctx, w, r, h.dataClient); err != nil {
		common.Success(w, map[string]interface{}{"sessions": []interface{}{}})
		return
	}
}

// HandleRuntimeSessions returns only sessions currently executing in the
// user-agent process. The main process proxies this request to that runtime.
func (h *AgentHandler) HandleRuntimeSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if services.IsUserAgentRuntime() {
		common.Success(w, h.service.RuntimeSessions())
		return
	}
	// 数据面代理：与 HandleVibeSessions 同理，走 dataClient + 更长期限。
	ctx, cancel := context.WithTimeout(r.Context(), agentProxyDataTimeout)
	defer cancel()
	if err := h.proxyToUserAgentClient(ctx, w, r, h.dataClient); err != nil {
		common.Success(w, models.AgentRuntimeSnapshot{
			AIConversations: []models.AgentVibeSession{},
			Terminals:       []models.AgentTerminalRuntime{},
			CollectedAt:     time.Now().UTC().Format(time.RFC3339),
		})
	}
}

// HandleVibeSession returns one session's transcript page (?id=&limit=&before=).
func (h *AgentHandler) HandleVibeSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	if h.proxyDataIfNeeded(w, r) {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		common.ErrorBadRequest(w, "id is required", nil)
		return
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	session, err := h.service.VibeSessionDetail(id, limit, r.URL.Query().Get("before"))
	if err != nil {
		common.ErrorNotFound(w, err.Error())
		return
	}
	common.Success(w, session)
}

// HandleTerminalScrollback returns a terminal session's recent output
// (?limit= bytes, default 64KiB, cap 512KiB). Mirrors HandleRuntimeSessions:
// the terminal manager lives in the user-agent runtime, so non-runtime
// processes proxy there via proxyDataIfNeeded（数据面期限，见 agentProxyDataTimeout）.
func (h *AgentHandler) HandleTerminalScrollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		// common.Error 收业务码（100-299），直传 http.StatusMethodNotAllowed 会被
		// 映射成 500；此处须真实 405，参照 session_event_broker 的 http.Error 惯例。
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sessionID := strings.TrimSpace(r.PathValue("sessionId"))
	if sessionID == "" {
		common.ErrorBadRequest(w, "sessionId is required", nil)
		return
	}
	if h.proxyDataIfNeeded(w, r) {
		return
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	resp, ok := h.service.TerminalScrollback(sessionID, limit)
	if !ok {
		common.ErrorNotFound(w, "terminal session not found")
		return
	}
	common.Success(w, resp)
}

// HandleScanDirectories GET 读取 / POST 设置扫描目录过滤（经 proxyIfNeeded 代理到 runtime，
// runtime 直接读写本地 state 并持久化）。
func (h *AgentHandler) HandleScanDirectories(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		dirs, enabled := h.service.ScanDirectoriesConfig()
		common.Success(w, map[string]interface{}{"enabled": enabled, "directories": dirs})
	case http.MethodPost:
		var req struct {
			Enabled     bool     `json:"enabled"`
			Directories []string `json:"directories"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			common.ErrorBadRequest(w, "Invalid request body", nil)
			return
		}
		dirs, enabled, err := h.service.SetScanDirectoriesConfig(req.Directories, req.Enabled)
		if err != nil {
			common.ErrorInternalServer(w, "Failed to save scan directories", map[string]interface{}{"error": err.Error()})
			return
		}
		common.Success(w, map[string]interface{}{"enabled": enabled, "directories": dirs})
	default:
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
	}
}

// HandlePeerMcp GET 读取 / POST 应用 aliang-peer 跨设备 MCP 注册(经
// proxyIfNeeded 代理到 runtime:注册写入的是用户家目录的内核配置文件,
// 必须发生在用户态进程;core 侧同名注册只做透传,双注册教训同 peer 家族)。
func (h *AgentHandler) HandlePeerMcp(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		common.Success(w, h.service.PeerMCPStatus())
	case http.MethodPost:
		// 载荷=完整 peer_mcp 配置对象(载荷即真相):runtime 内存配置是启动
		// 快照,core 侧持久化同步有延迟,显式载荷保证两段式保存的立即性。
		// nil 子键=跟随总开关(三态由前端归一层保证「显式布尔才产键」)。
		var req struct {
			PeerMCP *config.PeerMCPConfig `json:"peer_mcp"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.PeerMCP == nil {
			common.ErrorBadRequest(w, "Invalid request body: peer_mcp object required", nil)
			return
		}
		common.Success(w, h.service.SetPeerMCPRegistration(req.PeerMCP))
	default:
		// common.Error 收业务码(100-299),直传 http.StatusMethodNotAllowed 会被
		// 映射成 500;此处须真实 405,同 HandleTerminalScrollback 的 http.Error 惯例。
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleOpenVikingStatus GET 读取 OpenViking 卡读点(配置态+注册态+拨测态,
// spec Phase2 §7.7)。经 proxyIfNeeded 落到 user-agent 进程(状态在 agent 侧)。
func (h *AgentHandler) HandleOpenVikingStatus(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	common.Success(w, h.service.OpenVikingStatus())
}

// HandleOpenVikingApply POST 显式 apply(批次 1 spec §5.3):开关切换后即对齐三处,
// 不必等下个 boot。请求体可选:带 openviking 段=载荷即真相(同步进 runtime 内存
// 后接线),带 take_over=跳过 BYO 判定;不带=读 runtime 内存配置(混版兼容)。
// 载荷非法 400;接线结果 failed 500 + 原因(状态已记录,前端刷新照常渲染);
// partial / byo 仍 200,卡片琥珀呈现。
func (h *AgentHandler) HandleOpenVikingApply(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, services.OpenVikingApplyMaxBytes))
	if err != nil {
		common.ErrorBadRequest(w, "Invalid request body", nil)
		return
	}
	status, err := h.service.ApplyOpenVikingNow(body)
	if err != nil {
		var ae *services.OpenVikingApplyError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
			common.ErrorBadRequest(w, ae.Text, nil)
			return
		}
		common.Error(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	common.Success(w, status)
}

// HandleAgentMemoryApply POST /api/agent/memory/apply(批次 1 spec §5.3(b)):把
// 「记忆」总开关同步进 runtime 内存。必须挂在 AgentHandler 上经 proxyIfNeeded
// 转发到 runtime,不挂无状态的 AgentMemoryHandler——它没有代理面,core 侧会
// 直接本地应答,只改 core 进程的内存,而 capture 在 runtime。
func (h *AgentHandler) HandleAgentMemoryApply(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, agentCoreMemoryRequestMaxBytes)
	var body struct {
		MemoryEnabled *bool `json:"memory_enabled"`
	}
	if err := common.DecodeRequest(r, &body); err != nil {
		common.ErrorBadRequest(w, "Invalid request body", nil)
		return
	}
	common.Success(w, map[string]interface{}{
		"memory_enabled_effective": h.service.ApplyAgentMemoryEnabled(body.MemoryEnabled),
	})
}

// HandleOpenVikingPurge POST 云端记忆全量删除(spec 2026-11-27 §6.3):
// BYO 激活态 400(服务层闸),云端状态码透传,超时本地合成 504。
func (h *AgentHandler) HandleOpenVikingPurge(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := h.service.OpenVikingPurge(); err != nil {
		var pe *services.OpenVikingPurgeStatusError
		if errors.As(err, &pe) {
			// 必须用 SendError 直写状态码(common.SendError 带 deprecated 标注,
			// 此处刻意用之:直写 pe.Status 是本契约的全部意义):common.Error
			// 会把 code 走 ErrorCodeToHTTPStatus 映射(common/errors.go:61),
			// 400/502/504 全落 default→500,破坏 spec §7 透传契约。
			common.SendError(w, pe.Text, pe.Status, nil)
			return
		}
		common.Error(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	common.Success(w, map[string]interface{}{"purged": true})
}

// HandleFileAccess GET 读取「文件访问授权」状态快照。
//
// 必须经 proxyIfNeeded 落到 user-agent 进程：tccguard 的 grant 以可执行文件的
// stamp 为键，在 core（root LaunchDaemon）里探测写下的授权，与真正执行工具的
// agent 进程对不上，用户会看到「已授权」但下次照样卡死。
func (h *AgentHandler) HandleFileAccess(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	common.Success(w, services.GetSharedAgentFileAccessService().Snapshot())
}

// HandleFileAccessRequest POST 启动一次授权 sweep（立即返回，不阻塞等弹窗）。
func (h *AgentHandler) HandleFileAccessRequest(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	snap, started := services.GetSharedAgentFileAccessService().Start()
	common.Success(w, map[string]interface{}{"started": started, "snapshot": snap})
}

// HandleFileAccessSettings POST 打开 macOS 系统设置的隐私面板。
//
// 完全磁盘访问权限（FDA）无法程序化申请，只能把用户送到面板前自己勾选。
func (h *AgentHandler) HandleFileAccessSettings(w http.ResponseWriter, r *http.Request) {
	if h.proxyIfNeeded(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	var req struct {
		Pane string `json:"pane"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	if err := services.OpenFileAccessSystemSettings(req.Pane); err != nil {
		common.ErrorInternalServer(w, "Failed to open System Settings", map[string]interface{}{"error": err.Error()})
		return
	}
	common.Success(w, map[string]interface{}{"opened": true})
}

func (h *AgentHandler) proxyIfNeeded(w http.ResponseWriter, r *http.Request) bool {
	if services.IsUserAgentRuntime() {
		return false
	}

	if err := h.proxyToUserAgent(w, r); err != nil {
		if r.URL.Path == "/api/agent/status" {
			common.Success(w, services.UserAgentOfflineStatus(err))
			return true
		}
		common.Error(w, common.CodeServiceUnavailable, "User agent process is not running", map[string]interface{}{
			"error": err.Error(),
			"url":   services.UserAgentBaseURL(),
		})
		return true
	}
	return true
}

// proxyFSIfNeeded 是 FS 数据面端点(网页终端文件浏览 download/upload 大文件
// 流)专用的代理入口:与 proxyDataIfNeeded 同族(2026-10-21 数据面 12s 掐断
// 事故的教训),但走零硬超时的 fsClient 且不加 context 期限——100MiB 上传/
// 下载在慢链路下轻松超 12s/45s,任何硬期限都会把流式中途掐断并误报 503
// 「user agent 未运行」;取消交由浏览器请求 ctx(客户端断开即取消)。
func (h *AgentHandler) proxyFSIfNeeded(w http.ResponseWriter, r *http.Request) bool {
	if services.IsUserAgentRuntime() {
		return false
	}

	if err := h.proxyToUserAgentClient(r.Context(), w, r, h.fsClient); err != nil {
		common.Error(w, common.CodeServiceUnavailable, "User agent process is not running", map[string]interface{}{
			"error": err.Error(),
			"url":   services.UserAgentBaseURL(),
		})
		return true
	}
	return true
}

// proxyDataIfNeeded 是数据面端点（会话列表/转录/终端回放）专用的代理入口：
// 与 proxyIfNeeded 行为一致，但走无硬超时的 dataClient 并施加
// agentProxyDataTimeout 期限，避免 12s 控制面 client 把冷扫描掐成空列表。
func (h *AgentHandler) proxyDataIfNeeded(w http.ResponseWriter, r *http.Request) bool {
	if services.IsUserAgentRuntime() {
		return false
	}

	ctx, cancel := context.WithTimeout(r.Context(), agentProxyDataTimeout)
	defer cancel()
	if err := h.proxyToUserAgentClient(ctx, w, r, h.dataClient); err != nil {
		common.Error(w, common.CodeServiceUnavailable, "User agent process is not running", map[string]interface{}{
			"error": err.Error(),
			"url":   services.UserAgentBaseURL(),
		})
		return true
	}
	return true
}

func (h *AgentHandler) proxyToUserAgent(w http.ResponseWriter, r *http.Request) error {
	return h.proxyToUserAgentClient(r.Context(), w, r, h.client)
}

func (h *AgentHandler) proxyToUserAgentClient(ctx context.Context, w http.ResponseWriter, r *http.Request, client *http.Client) error {
	target := services.UserAgentBaseURL() + r.URL.RequestURI()
	req, err := http.NewRequestWithContext(ctx, r.Method, target, r.Body)
	if err != nil {
		return err
	}
	copyAgentProxyHeaders(req.Header, r.Header)
	req.Header.Set("X-Aliang-Agent-Proxy", "dashboard")
	req.Header.Del(services.AgentForwardedAuthorizationHeader)
	req.Header.Del(services.AgentForwardedUserKeyHeader)
	if authHeader := services.CurrentAgentRegisterAuthorizationHeader(); authHeader != "" {
		req.Header.Set(services.AgentForwardedAuthorizationHeader, authHeader)
	}
	if userKey := services.CurrentAgentRegisterUserKey(); userKey != "" {
		req.Header.Set(services.AgentForwardedUserKeyHeader, userKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	copyAgentProxyHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		return fmt.Errorf("copy user agent response: %w", err)
	}
	return nil
}

func copyAgentProxyHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		if strings.EqualFold(key, "Host") {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func writeAgentServiceError(w http.ResponseWriter, message string, err error) {
	details := map[string]interface{}{"error": err.Error()}
	errText := strings.ToLower(err.Error())
	switch {
	case strings.Contains(errText, "returned 401") || strings.Contains(errText, "missing_bearer_token") || strings.Contains(errText, "log in before"):
		common.Error(w, common.CodeUnauthorized, message, details)
	case strings.Contains(errText, "returned 403"):
		common.Error(w, common.CodeForbidden, message, details)
	case strings.Contains(errText, "can only be confirmed by the device owner"):
		// 换绑批准的属主闸(NET-01 ②):pending 账号本人/第三会话不得自批——是
		// 授权边界而非服务器故障,按 403 回。
		common.Error(w, common.CodeForbidden, message, details)
	case strings.Contains(errText, "returned 404"):
		common.Error(w, common.CodeNotFound, message, details)
	case strings.Contains(errText, "returned 409") || strings.Contains(errText, "already_bound"):
		common.Error(w, common.CodeConflict, message, details)
	default:
		common.ErrorInternalServer(w, message, details)
	}
}

// HandleSessionEvent applies a forwarded session transition (from the dashboard
// authority) to the user-agent connection lifecycle.
// POST /api/agent/session-event {to, reason}
func (h *AgentHandler) HandleSessionEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		common.Error(w, http.StatusMethodNotAllowed, "Method not allowed", nil)
		return
	}
	var req struct {
		To     string `json:"to"`
		Reason string `json:"reason"`
	}
	if err := common.DecodeRequest(r, &req); err != nil {
		common.ErrorBadRequest(w, "Invalid request format", nil)
		return
	}
	h.service.ApplySessionEvent(req.To, req.Reason)
	common.Success(w, map[string]interface{}{"status": "ok"})
}
