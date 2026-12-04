package services

// AliangCode（agentcore）MCP 客户端：原始配置采集 + 连接编排 + 工具桥。
// 设计文档 docs/superpowers/specs/2026-10-26-agentcore-mcp-design.md。
//
// 安全红线：server 配置里的 env/headers 值只进 transport 构造，永不进
// 日志/journal/审批卡。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"aliang.one/nursorgate/app/agentcore"
	"aliang.one/nursorgate/common/logger"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// 与设备清单同口径的 server 上限；工具总数上限防 prompt 工具表爆炸。
	agentCoreMCPServerCap   = 24
	agentCoreMCPToolCap     = 128
	agentCoreMCPInitTimeout = 10 * time.Second
	agentCoreMCPDescCap     = 500
	// agentCoreMCPToolListCap 单 server 工具名单上限(写通道 fail-closed)。
	agentCoreMCPToolListCap = 64
	// agentCoreMCPReconnectDeadCap 连续重连失败判死上限，spec §4.3/§6：
	// 连续这么多次「重连后仍失败」就不在本 run 内继续拨号，避免一个死 server
	// 把每轮工具调用的墙钟都拖进重连超时。
	agentCoreMCPReconnectDeadCap = 3
	// 建连超时后等待迟到 dial 返回的宽限窗：返回的会话就地关闭（收尸），
	// 防止孤儿 stdio 进程/连接泄漏。
	agentCoreMCPDialDrainGrace = 2 * time.Second

	// agentCoreMCPDialConcurrency 是并发建连的并发度。
	//
	// 串行 dial 的尾延迟是乘法：单个 server 卡满 10s 超时，24 个就是 4 分钟
	// 的 run 启动空窗（用户看到的是「消息发出去了，几分钟没反应」）。并发后
	// 每个 server 仍各自拿满 10s，墙钟只按批算。并发度有界，避免一次性炸开
	// 一堆子进程把机器拖住。
	agentCoreMCPDialConcurrency = 8
)

// normalizeAgentCoreMCPToolList 工具名单归一:trim/去空串/dedup(保首现顺序)。
// 写通道落盘前与读通道过滤前共用(读侧兜住手改文件,沿 type 归一先例)。
func normalizeAgentCoreMCPToolList(list []string) []string {
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, v := range list {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// agentCoreMCPRawServer 是一条未脱敏的 server 配置（连接用）。
type agentCoreMCPRawServer struct {
	Name    string            // 配置原始键（user 域为 server 名；插件域为 plugin:<p>:<s>）
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Type    string            `json:"type"` // ""|stdio / http / sse
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	// IncludeTools/ExcludeTools 消费侧过滤名单;注册表源携带,其余源零值
	// (Task 3 生效,本层只解析透传)。
	IncludeTools []string `json:"include_tools"`
	ExcludeTools []string `json:"exclude_tools"`
}

type agentCoreMCPRawEntry struct {
	Command  string            `json:"command"`
	Args     []string          `json:"args"`
	Env      map[string]string `json:"env"`
	Type     string            `json:"type"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers"`
	Disabled bool              `json:"disabled"`
	// 消费侧过滤名单;本层只解析透传,过滤在 agentCoreMCPServerToolDefs 生效(Task 3)
	IncludeTools []string `json:"include_tools"`
	ExcludeTools []string `json:"exclude_tools"`
}

// sanitizeAgentCoreMCPSegment 工具名段白名单化。Anthropic API 工具名必须
// ^[a-zA-Z0-9_-]{1,128}$；插件复合键带冒号，直接用必整轮请求 400。
func sanitizeAgentCoreMCPSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if len(out) > 64 {
		out = out[:64]
	}
	if out == "" {
		out = "srv"
	}
	return out
}

// agentCoreMCPRawServersIn 采集 user 域原始 MCP 配置（未脱敏，连接专用）。
// 数据源与清单层同源：~/.claude.json 顶层 mcpServers + 已启用插件 .mcp.json
// + 统一注册表 ~/.aliang/mcp.json（遗留源之后合并，同名键注册表胜出），
// 解析直接复用清单层的 readMCPServersFile / readPluginMCPDeclaration（它们
// 填充的是未脱敏原始 map，脱敏发生在更下游的 FromClaudeRaw，我们绕开它）。
// 畸形/disabled 条目跳过；上限 24，按键排序保证截断确定性。
func agentCoreMCPRawServersIn(home string) []agentCoreMCPRawServer {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	raw := map[string]interface{}{}
	_ = readMCPServersFile(filepath.Join(home, ".claude.json"), raw)
	for _, inst := range enabledUserScopePluginInstallsIn(home) {
		readPluginMCPDeclaration(inst.installPath, inst.pluginName, raw)
	}
	// 统一注册表(~/.aliang/mcp.json):遗留源之后合并,同名键注册表胜出
	// (enabled/畸形条目在读通道已跳过)。
	readAliangMCPRegistryInto(home, raw)
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []agentCoreMCPRawServer
	for _, key := range keys {
		if len(out) >= agentCoreMCPServerCap {
			logger.Warn(fmt.Sprintf("agentcore-mcp: server 超上限截断 cap=%d", agentCoreMCPServerCap))
			break
		}
		body, err := json.Marshal(raw[key])
		if err != nil {
			continue
		}
		var entry agentCoreMCPRawEntry
		if err := json.Unmarshal(body, &entry); err != nil {
			logger.Warn(fmt.Sprintf("agentcore-mcp: 畸形条目跳过 key=%s err=%v", key, err))
			continue
		}
		if entry.Disabled {
			continue
		}
		isHTTP := strings.EqualFold(entry.Type, "http") || strings.EqualFold(entry.Type, "sse")
		if !isHTTP && strings.TrimSpace(entry.Command) == "" {
			logger.Warn(fmt.Sprintf("agentcore-mcp: 缺 command 的条目跳过 key=%s", key))
			continue
		}
		if isHTTP && strings.TrimSpace(entry.URL) == "" {
			logger.Warn(fmt.Sprintf("agentcore-mcp: 缺 url 的条目跳过 key=%s", key))
			continue
		}
		out = append(out, agentCoreMCPRawServer{
			Name: key, Command: entry.Command, Args: entry.Args, Env: entry.Env,
			Type: entry.Type, URL: entry.URL, Headers: entry.Headers,
			IncludeTools: entry.IncludeTools, ExcludeTools: entry.ExcludeTools,
		})
	}
	return out
}

// agentCoreMCPSessionHolder 同 server 全部桥共享的会话持有者(spec §4.1)。
// 锁内换会话,closeAll 永远关到当前会话——重连换新后零泄漏。内核每 run 串行
// 执行工具,锁是纵深防御不承担正确性主责。dial 与测试注入同源(coreMCPDialForTest)。
type agentCoreMCPSessionHolder struct {
	mu         sync.Mutex
	session    *mcp.ClientSession
	closeFn    func() // 关当前会话(内含子 ctx cancel)
	raw        agentCoreMCPRawServer
	dial       func(context.Context, agentCoreMCPRawServer) (*mcp.ClientSession, func(), error)
	consecFail int  // 连续「重连后仍失败」计数(spec §4.3)
	dead       bool // run 内判死:后续调用快速失败不再拨号
}

func newAgentCoreMCPSessionHolder(session *mcp.ClientSession, closeFn func(), raw agentCoreMCPRawServer, dial func(context.Context, agentCoreMCPRawServer) (*mcp.ClientSession, func(), error)) *agentCoreMCPSessionHolder {
	return &agentCoreMCPSessionHolder{session: session, closeFn: closeFn, raw: raw, dial: dial}
}

// Close 锁内关当前会话。closeAll 语义锚点:closeFn 一律经此处走,换会话后
// 关到的是新会话。
func (h *agentCoreMCPSessionHolder) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closeFn != nil {
		h.closeFn()
	}
	h.session = nil
	h.closeFn = nil
	h.dead = true // 防关闭后再触发重连(泄漏面)
}

// agentCoreMCPCallError 携带面向模型的最终文案。Execute 原样采用，不再二次
// 包装——判死文案与「已自动重连」文案都由 holder 定型，避免出现
// 「MCP 调用失败: MCP 调用失败(已自动重连): ...」双层前缀。
type agentCoreMCPCallError struct{ text string }

func (e *agentCoreMCPCallError) Error() string { return e.text }

// call 锁内 CallTool；transport 层失败（err != nil）触发重连：关旧会话 →
// 重拨（子 ctx 带 cancel，deadline 由 DialWithTimeout 外部施加）→ 换新 →
// 单次重试。IsError=true 的结果是工具逻辑报错（协议链路健康），不重连。
// 判死：连续 agentCoreMCPReconnectDeadCap 次「重连后仍失败」→ dead，后续
// 调用快速失败。重拨失败路径 holder.session 保持为已关闭旧会话、不置 nil
// ——判死路径与拨号计数断言依赖此语义（spec §4.3c）。
//
// 判死检查先行——Close 后 dead=true，nil session 不会被解引用。
func (h *agentCoreMCPSessionHolder) call(ctx context.Context, tool string, args map[string]interface{}) (*mcp.CallToolResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dead {
		return nil, &agentCoreMCPCallError{text: fmt.Sprintf("MCP server 已在本次运行内判死(连续 %d 次重连失败),本 run 内请勿继续调用该 server 工具", agentCoreMCPReconnectDeadCap)}
	}
	res, err := h.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err == nil {
		h.consecFail = 0
		return res, nil
	}
	if h.closeFn != nil {
		h.closeFn()
	}
	dctx, dcancel := context.WithCancel(ctx)
	session, closeFn, derr := agentCoreMCPDialWithTimeout(h.dial, dctx, h.raw, agentCoreMCPInitTimeout)
	if derr != nil {
		dcancel()
		h.noteReconnectFailure(derr)
		return nil, &agentCoreMCPCallError{text: "MCP 调用失败(已自动重连): " + err.Error()}
	}
	h.session = session
	h.closeFn = func() { closeFn(); dcancel() }
	logger.Info(fmt.Sprintf("agentcore-mcp: server=%s 重连成功", sanitizeAgentCoreMCPSegment(h.raw.Name)))
	res2, err2 := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err2 != nil {
		h.noteReconnectFailure(err2)
		return nil, &agentCoreMCPCallError{text: "MCP 调用失败(已自动重连): " + err2.Error()}
	}
	h.consecFail = 0
	return res2, nil
}

// noteReconnectFailure 记账：连续失败达判死阈值则标记，本 run 不再拨号。
func (h *agentCoreMCPSessionHolder) noteReconnectFailure(err error) {
	h.consecFail++
	logger.Warn(fmt.Sprintf("agentcore-mcp: server=%s 重连失败(第 %d 次): %v", sanitizeAgentCoreMCPSegment(h.raw.Name), h.consecFail, err))
	if h.consecFail >= agentCoreMCPReconnectDeadCap {
		h.dead = true
		logger.Warn(fmt.Sprintf("agentcore-mcp: server=%s 已判死,本 run 内不再重连", sanitizeAgentCoreMCPSegment(h.raw.Name)))
	}
}

// agentCoreMCPBridge 把一个 MCP 工具包成内核 agentcore.Tool。
type agentCoreMCPBridge struct {
	holder      *agentCoreMCPSessionHolder
	rawTool     string // server 侧原始工具名
	name        string // mcp__<server>__<tool>，段已白名单清洗
	description string
	schema      map[string]interface{}
	// onCall：journal v2 工具行回调（宿主注入；nil=不记）。result=失败时的
	// 工具输出原文（成功时传值 journal 层也忽略）。
	onCall func(tool, summary string, isErr bool, result string)
}

func (b *agentCoreMCPBridge) Name() string                        { return b.name }
func (b *agentCoreMCPBridge) Description() string                 { return b.description }
func (b *agentCoreMCPBridge) InputSchema() map[string]interface{} { return b.schema }

// Execute：CallTool + journal 回调。内核 executeOne 已有全量 recover（loop.go
// d2da2b5 修复），这里的 recover 是纵深防御——panic 转成定向报错文案 +
// journal isErr，不许裸穿（曾因 defer 里漏调 recover() 变死代码，评审实证）。
func (b *agentCoreMCPBridge) Execute(ctx context.Context, input map[string]interface{}, _ *agentcore.ToolEnv) (result agentcore.ToolResult) {
	summary := summarizeAgentCoreMCPInput(input)
	defer func() {
		if rec := recover(); rec != nil {
			result = agentcore.ToolResult{Content: fmt.Sprintf("MCP 工具执行崩溃（已兜底）: %v", rec), IsError: true}
			b.safeOnCall(summary, true, result.Content)
		}
	}()
	res, err := b.holder.call(ctx, b.rawTool, input)
	var text string
	isErr := false
	if err != nil {
		isErr, text = true, err.Error() // agentCoreMCPCallError 携带最终文案
	} else {
		text, isErr = agentCoreMCPResultText(res)
	}
	text = truncateAgentCoreMCPOutput(text)
	b.safeOnCall(summary, isErr, text)
	return agentcore.ToolResult{Content: text, IsError: isErr}
}

// safeOnCall journal 回调的 panic 不许二次炸、也不许搅了已定的工具结果。
func (b *agentCoreMCPBridge) safeOnCall(summary string, isErr bool, result string) {
	if b.onCall == nil {
		return
	}
	defer func() { _ = recover() }()
	b.onCall(b.name, summary, isErr, result)
}

// agentCoreMCPResultText 拼接 content blocks 的文本（非 Text 块跳过）。
// CallToolResult.IsError=true 是「工具报错但协议成功」，语义上等价工具失败。
func agentCoreMCPResultText(res *mcp.CallToolResult) (string, bool) {
	if res == nil {
		return "", false
	}
	var b strings.Builder
	for _, block := range res.Content {
		if tc, ok := block.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), res.IsError
}

// truncateAgentCoreMCPOutput 桥自实现 64KB 字节上限。⚠️ 内核的
// truncateToolOutput 未导出、且只在各内置工具 Execute 内部自调（loop.go 无
// 集中截断）——MCP 桥必须自截，否则异常 server 的巨量输出直接打进模型上下文。
//
// 已知限制：字节级截断（本包 desc/summary/output/工具名段及其重截共 5 处）
// 可能在切点劈开多字节 rune，经 encoding/json 净化为 U+FFFD——纯观感降级，
// 不炸请求。
func truncateAgentCoreMCPOutput(s string) string {
	const capBytes = 64 * 1024
	if len(s) <= capBytes {
		return s
	}
	cut := s[:capBytes]
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i]
	}
	return fmt.Sprintf("%s\n…[原始 %d 字节，仅显示前 %d 字节]", cut, len(s), len(cut))
}

// summarizeAgentCoreMCPInput 稳定摘要：key=value 按 key 排序拼接，截 200。
func summarizeAgentCoreMCPInput(input map[string]interface{}) string {
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		v, _ := json.Marshal(input[k])
		b.WriteString(k + "=" + string(v))
		if b.Len() >= 200 {
			break
		}
	}
	out := b.String()
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// listAgentCoreMCPTools 跟随 nextCursor 分页取尽工具（部分 server 启用分页，
// 只取第一页会静默丢工具）。
func listAgentCoreMCPTools(ctx context.Context, session *mcp.ClientSession) ([]*mcp.Tool, error) {
	var out []*mcp.Tool
	cursor := ""
	for {
		res, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, err
		}
		out = append(out, res.Tools...)
		if res.NextCursor == "" || len(out) >= agentCoreMCPToolCap {
			break
		}
		cursor = res.NextCursor
	}
	return out, nil
}

// filterAgentCoreMCPTools include 白名单交集 + exclude 黑名单剔除(spec §5.2)。
// 读通道归一先做(手改注册表文件兜底)。include 引用不存在的工具名 → 整 server
// 判失败(返回 err,调用方走 fail 语义)——把配置错误从「静默丢工具」变成
// 「显式报错」;exclude 未知名仅 Warn(剔除尚不存在的工具可能是有意预留)。
// 调用时序:ListTools 之后、128 cap 与命名之前——被过滤的工具不占预算。
func filterAgentCoreMCPTools(tools []*mcp.Tool, include, exclude []string, serverName string) ([]*mcp.Tool, error) {
	include = normalizeAgentCoreMCPToolList(include)
	exclude = normalizeAgentCoreMCPToolList(exclude)
	names := make(map[string]bool, len(tools))
	for _, t := range tools {
		names[t.Name] = true
	}
	if len(include) > 0 {
		missing := make([]string, 0, len(include))
		for _, n := range include {
			if !names[n] {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("include_tools 引用不存在的工具: %v", missing)
		}
	}
	excl := make(map[string]bool, len(exclude))
	for _, n := range exclude {
		excl[n] = true
		if !names[n] {
			logger.Warn(fmt.Sprintf("agentcore-mcp: server=%s exclude_tools 未匹配任何工具: %q", sanitizeAgentCoreMCPSegment(serverName), n))
		}
	}
	var out []*mcp.Tool
	for _, t := range tools {
		if len(include) > 0 && !slices.Contains(include, t.Name) {
			continue
		}
		if excl[t.Name] {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// agentCoreMCPHeaderTransport 把配置里的自定义 headers 注入每个出站 HTTP
// 请求（Authorization 等）。SDK（go-sdk v1.8.0）自身会在请求上摆协议头
// （MCP-Protocol-Version 等），这里只补配置头、不覆盖已存在的键，两者正交。
// 安全红线锚点：header 值只存在于此 transport 与 sdk 内部，永不进日志。
type agentCoreMCPHeaderTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t *agentCoreMCPHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}

// withAgentCoreMCPHeaders 为 http/sse transport 挂上自定义 headers 的
// http.Client（nil/空 headers 返回 nil，让 SDK 走默认客户端——保持与
// 无 headers 条目完全相同的链路）。
func withAgentCoreMCPHeaders(headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return nil
	}
	return &http.Client{Transport: &agentCoreMCPHeaderTransport{headers: headers}}
}

// agentCoreMCPDial 按 raw 配置建一条连接。transport 选择：stdio→CommandTransport；
// type=http→Streamable；type=sse→SSE。http/sse 带自定义 headers 时经
// header RoundTripper 注入（2026-11-14 起 v1 已知限制解除，spec §5 Amendment）。
// 返回 session 与关闭函数。
func agentCoreMCPDial(ctx context.Context, raw agentCoreMCPRawServer) (*mcp.ClientSession, func(), error) {
	var transport mcp.Transport
	var cmd *exec.Cmd
	var tree *agentcore.ProcessGroupTree
	switch {
	case strings.EqualFold(raw.Type, "http"):
		transport = &mcp.StreamableClientTransport{Endpoint: raw.URL, HTTPClient: withAgentCoreMCPHeaders(raw.Headers)}
	case strings.EqualFold(raw.Type, "sse"):
		transport = &mcp.SSEClientTransport{Endpoint: raw.URL, HTTPClient: withAgentCoreMCPHeaders(raw.Headers)}
	default:
		cmd = exec.Command(raw.Command, raw.Args...)
		cmd.Env = os.Environ()
		for k, v := range raw.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		// RUN-03:MCP server 是长驻子进程(常再 spawn 孙进程,如 npx→node),
		// 必须接入进程树治理——agent 退出时连带终止,不留仍会写文件的孤儿。
		tree = agentcore.PrepareManagedCommand(cmd)
		transport = &mcp.CommandTransport{Command: cmd}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "aliang-agentcore", Version: agentVersion()}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, nil, err
	}
	// Connect 返回时库已 Start 进程,此时 Attach 进 Job(Windows;POSIX 空壳)。
	if cmd != nil && cmd.Process != nil && tree != nil {
		_ = tree.Attach(cmd)
	}
	return session, func() {
		_ = session.Close()
		agentcore.KillManagedCommand(cmd, tree)
	}, nil
}

// agentCoreMCPBridgeName 组装桥工具名，锁两条硬约束：
//  1. 总长 ≤128：Anthropic API 工具名 ^[a-zA-Z0-9_-]{1,128}$，理论最长
//     5+64+2+64=135 会整轮请求 400——server 段按 tool 段剩余预算收缩。
//  2. 全局唯一：清洗把 a.b/a:b 压成同段，Registry.Register 后注册者胜，
//     重名会静默遮蔽——冲突追加 -2/-3 序号，序号占长前先重截 base。
//
// seen 由调用方跨 server 持有（整个 run 一张表）。
func agentCoreMCPBridgeName(serverName, toolName string, seen map[string]bool) string {
	toolSeg := sanitizeAgentCoreMCPSegment(toolName)
	serverMax := 128 - len("mcp__") - len("__") - len(toolSeg)
	if serverMax < 1 {
		serverMax = 1 // 防御：tool 段 64 封顶下实际到不了这里
	}
	serverSeg := sanitizeAgentCoreMCPSegment(serverName)
	if len(serverSeg) > serverMax {
		serverSeg = serverSeg[:serverMax]
	}
	base := "mcp__" + serverSeg + "__" + toolSeg
	name := base
	for n := 2; seen[name]; n++ {
		suffix := "-" + strconv.Itoa(n)
		room := 128 - len(suffix)
		if len(base) > room {
			base = base[:room] // 序号占用长度，重截后再拼
		}
		name = base + suffix
	}
	seen[name] = true
	return name
}

// agentCoreMCPDialWithTimeout 在 timeout 内完成建连握手，但把「握手是否超时」
// 与 session ctx 解耦：ctx 本身不带 deadline，超时由 select + 定时器外部施加。
// 原因见 agentCoreMCPServerToolDefs 的 ctx 语义注记（SSE 的 GET 长流直绑
// ctx，deadline 到期即断）。超时路径下调用方会 cancel ctx，迟到的握手结果
// 由 detached goroutine 收尸关闭，防孤儿 stdio 进程/连接泄漏。
func agentCoreMCPDialWithTimeout(dial func(context.Context, agentCoreMCPRawServer) (*mcp.ClientSession, func(), error), ctx context.Context, raw agentCoreMCPRawServer, timeout time.Duration) (*mcp.ClientSession, func(), error) {
	type dialResult struct {
		session *mcp.ClientSession
		closeFn func()
		err     error
	}
	ch := make(chan dialResult, 1)
	go func() {
		session, closeFn, err := dial(ctx, raw)
		ch <- dialResult{session: session, closeFn: closeFn, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.session, r.closeFn, r.err
	case <-timer.C:
		go func() {
			select {
			case r := <-ch:
				// dial 迟到返回：会话就地关掉（关停可能慢，detached 吸收）。
				if r.closeFn != nil {
					r.closeFn()
				} else if r.session != nil {
					_ = r.session.Close()
				}
			case <-time.After(agentCoreMCPDialDrainGrace):
				// 握手 goroutine 仍不返回：放弃等待，由调用方 cancel ctx 兜底。
			}
		}()
		return nil, nil, fmt.Errorf("connect timeout after %s", timeout)
	}
}

// agentCoreMCPServerToolDefs 连接全部 raw server、拉工具清单并包成桥。
// 返回桥列表（已截 128）与统一关闭函数。单个 server 失败跳过 + Warn；
// 全部失败返回空桥列表（run 照常，纯内置工具）。
// 超时按 server 计（agentCoreMCPInitTimeout 各自一份）——共享预算会让排后
// 的 server 趋零被误杀。
//
// ⚠️ 会话 ctx 只带 cancel、不带 deadline：三种传输的 ctx 语义不同——stdio 的
// CommandTransport 不读 ctx；streamable http 建连后 xcontext.Detach；SSE 的
// GET 长流用 NewRequestWithContext 直绑 ctx（go-sdk v1.8.0）。给 SSE 绑
// deadline 或建连后提前 cancel，都会把已建好的连接掐断，该 server 的
// CallTool 全失败。建连超时因此改由 agentCoreMCPDialWithTimeout 外部施加。
func (m *agentAIManager) agentCoreMCPServerToolDefs(ctx context.Context, raws []agentCoreMCPRawServer, onCall func(tool, summary string, isErr bool, result string)) ([]agentcore.Tool, func()) {
	var holders []*agentCoreMCPSessionHolder
	bridges := make([]agentcore.Tool, 0, agentCoreMCPToolCap)
	seen := map[string]bool{}
	closeAll := func() {
		// ⚠️ 串行关停的代价：stdio server 的 pipeRWC.Close 最坏 10-15s/个
		// （关 stdin→5s 等退出→SIGTERM→再 5s→SIGKILL），多 server 串行最坏
		// 分钟级。该代价已由 runAgentCore 接入点解耦吸收（detached goroutine
		// 调用，决策注释见彼处）；本函数保留串行实现。
		for _, h := range holders {
			h.Close()
		}
	}
	connected, skipped := 0, 0
	fail := func(server string, err error) {
		skipped++
		logger.Warn(fmt.Sprintf("agentcore-mcp: server 跳过 server=%s err=%v", sanitizeAgentCoreMCPSegment(server), err))
	}
	// 注入数量观测（spec §11）：正常返回与工具熔断早退两条出口都要能回答
	// 「该 run 注入了几个 MCP 工具」。
	logInjected := func() {
		logger.Info(fmt.Sprintf("agentcore-mcp: 注入 %d 个 MCP 工具（cap %d）", len(bridges), agentCoreMCPToolCap))
	}

	// 测试注入优先：内存 session 替真 dial（忽略 raw）；nil 走真实路径。
	dial := agentCoreMCPDial
	if m != nil && m.coreMCPDialForTest != nil {
		dial = m.coreMCPDialForTest
	}

	// ---- 阶段一：并发建连 + 枚举工具清单 ----
	//
	// 每个 server 仍拿满自己的 agentCoreMCPInitTimeout（不共享预算——共享预算
	// 会把排后的 server 压到趋零，见上方超时口径注记），并发只把 24 份 10s
	// 从「相加」变成「按批」：全挂死时 run 启动从最坏 4 分钟降到半分钟级。
	type dialOutcome struct {
		raw     agentCoreMCPRawServer
		session *mcp.ClientSession
		closeFn func()
		holder  *agentCoreMCPSessionHolder
		tools   []*mcp.Tool
		err     error
	}
	outcomes := make([]dialOutcome, len(raws))
	sem := make(chan struct{}, agentCoreMCPDialConcurrency)
	var wg sync.WaitGroup
	for k := range raws {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			raw := raws[k]
			sctx, cancel := context.WithCancel(ctx)
			session, closeFn, err := agentCoreMCPDialWithTimeout(dial, sctx, raw, agentCoreMCPInitTimeout)
			if err != nil {
				cancel()
				outcomes[k] = dialOutcome{raw: raw, err: err}
				return
			}
			// ListTools 用独立短 ctx：只裁这一次 RPC（SSE 的请求走独立 POST，
			// 取消它不影响 GET 长流），不触碰会话 ctx。
			lctx, lcancel := context.WithTimeout(ctx, agentCoreMCPInitTimeout)
			tools, terr := listAgentCoreMCPTools(lctx, session)
			lcancel()
			outcomes[k] = dialOutcome{
				raw: raw, session: session, tools: tools, err: terr,
				closeFn: func() {
					closeFn()
					cancel()
				},
				// holder 与桥共享：重连换会话后 closeAll 仍关得到当前会话。
				holder: newAgentCoreMCPSessionHolder(session, func() {
					closeFn()
					cancel()
				}, raw, dial),
			}
		}(k)
	}
	wg.Wait()

	// ---- 阶段二：按原始顺序装配工具 ----
	// 并发建连不改变工具表顺序：顺序变了上游 prompt 缓存全部失效。
	capped := false
	for _, out := range outcomes {
		if out.err != nil {
			fail(out.raw.Name, out.err)
			if out.closeFn != nil {
				// 会话已建好但枚举失败：就地连开关停，不必等 run 结束。
				out.closeFn()
			}
			continue
		}
		tools, ferr := filterAgentCoreMCPTools(out.tools, out.raw.IncludeTools, out.raw.ExcludeTools, out.raw.Name)
		if ferr != nil {
			// 计数互斥(spec §5.2):过滤判失败的 server 只进 skipped,
			// 不进 connected——「已连接 N(跳过 K)」不得双计。
			// 语句序:先 closeFn 后 fail(先关会话防泄漏,再记账)——与既有
			// err 分支(fail 在前)顺序相反,有意为之,勿"纠正"。
			if out.closeFn != nil {
				out.closeFn()
			}
			fail(out.raw.Name, ferr)
			continue
		}
		if len(tools) != len(out.tools) {
			logger.Info(fmt.Sprintf("agentcore-mcp: server=%s 工具过滤 保留 %d/%d(include=%d exclude=%d)",
				sanitizeAgentCoreMCPSegment(out.raw.Name), len(tools), len(out.tools),
				len(out.raw.IncludeTools), len(out.raw.ExcludeTools)))
		}
		if out.holder != nil {
			// 成功路径不 cancel：session 生命周期交给 closeAll（closeFn 内一并
			// cancel，见上）。先登记，保证工具截断提前结束时也不泄漏会话。
			holders = append(holders, out.holder)
		}
		connected++
		if capped {
			continue
		}
		for _, tool := range tools {
			if len(bridges) >= agentCoreMCPToolCap {
				capped = true
				logger.Warn(fmt.Sprintf("agentcore-mcp: 工具超上限截断 cap=%d", agentCoreMCPToolCap))
				break
			}
			schema, _ := tool.InputSchema.(map[string]interface{})
			if schema == nil {
				// 断言失败兜底：null schema 序列化成 "input_schema": null，
				// Anthropic 端必填对象——一个畸形工具会让该 run 每次请求 400。
				schema = map[string]interface{}{"type": "object"}
			}
			desc := tool.Description
			if len(desc) > agentCoreMCPDescCap {
				desc = desc[:agentCoreMCPDescCap]
			}
			bridges = append(bridges, &agentCoreMCPBridge{
				holder: out.holder, rawTool: tool.Name,
				name:        agentCoreMCPBridgeName(out.raw.Name, tool.Name, seen),
				description: desc, schema: schema, onCall: onCall,
			})
		}
	}
	logger.Info(fmt.Sprintf("agentcore-mcp: 已连接 %d/%d 个 server（跳过 %d）", connected, len(raws), skipped))
	logInjected()
	return bridges, closeAll
}
