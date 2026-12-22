package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

// aliang-peer 跨设备 MCP 工具面的平台托管注册(spec 2026-11-03 §6)。
//
// 职责:把已存在的 `aliang mcp` stdio 服务端(cmd/mcp.go,server 名
// aliang-peer)注册进 claude(<home>/.claude.json 顶层 mcpServers)与 codex
// (<home>/.codex/config.toml [mcp_servers.aliang-peer])的原生配置,并按
// customer.peer_mcp 总开关做启动自愈对齐。总开关的持久化归 customer 配置
// 通道(仪表盘 → core 落盘/DB),本文件只管「内核配置文件的注册状态」;
// 两态允许短暂分歧,由状态回显如实呈现 + 启动自愈收敛。
//
// 硬约束:
//   - 内核配置是用户文件,合并写绝不语义重写:claude 侧全量 map 往返
//     (json.Decoder.UseNumber 保数字字面量),codex 侧文本级段拼接
//     (保注释/空行/键序,刻意不用 toml re-encode)。
//   - 家目录一律走 peerMCPHome(生产=agentHome(),root agent 下解析登录
//     用户家目录),不写字面 ~。
//   - 写失败只返回错误/记日志,绝不 panic、绝不阻断内核 run。

const peerMCPManagedServerName = "aliang-peer"

// peerMCPHome 与 mcpInventoryHome 同款的测试注入点:生产走 agentHome()。
var peerMCPHome = agentHome

// PeerMCPKernelState 单内核注册状态(诚实回显的取值域)。
type PeerMCPKernelState string

const (
	PeerMCPStateRegistered PeerMCPKernelState = "registered" // 条目在且 command 指向当前二进制
	PeerMCPStateStale      PeerMCPKernelState = "stale"      // 条目在但 command 与当前二进制不一致(含手工注册形态)
	PeerMCPStateMissing    PeerMCPKernelState = "missing"    // 条目不在
)

// PeerMCPApplyResult 单内核注册结果(HTTP 状态回显的数据形状)。
type PeerMCPApplyResult struct {
	Kernel   string             `json:"kernel"`          // "claude" | "codex"
	Expected bool               `json:"expected"`        // 该内核当前有效值(总开关∧子键);expected≠state 即漂移
	State    PeerMCPKernelState `json:"state"`           // 应用后的状态;失败时为应用前状态,应用前读取失败时记 missing 并在 Error 说明
	Error    string             `json:"error,omitempty"` // 非空=该内核应用失败,其余内核不受影响
}

// peerMCPCommand 返回注册进内核配置的 stdio 命令:当前二进制绝对路径 +
// mcp 子命令(与 cmd/mcp.go 头注释给出的手工接入形态一致)。
func peerMCPCommand() (string, []string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, fmt.Errorf("resolve executable: %w", err)
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return "", nil, fmt.Errorf("abs executable path: %w", err)
	}
	return abs, []string{"mcp"}, nil
}

func peerMCPCommandMatches(actual string) bool {
	if strings.TrimSpace(actual) == "" {
		return false
	}
	command, _, err := peerMCPCommand()
	return err == nil && actual == command
}

// ---------------------------------------------------------------------------
// 状态读取(只读,不写)
// ---------------------------------------------------------------------------

// readPeerMCPClaudeEntry 读 .claude.json 顶层 mcpServers["aliang-peer"] 的
// command。文件缺失/键缺失 → ("", false, nil)。
func readPeerMCPClaudeEntry(home string) (string, bool, error) {
	path := filepath.Join(home, ".claude.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read %s: %w", path, err)
	}
	var root struct {
		MCPServers map[string]struct {
			Command string `json:"command"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", false, fmt.Errorf("parse %s: %w", path, err)
	}
	entry, ok := root.MCPServers[peerMCPManagedServerName]
	if !ok || strings.TrimSpace(entry.Command) == "" {
		return "", false, nil
	}
	return entry.Command, true, nil
}

// readPeerMCPCodexEntry 读 config.toml [mcp_servers.aliang-peer].command。
func readPeerMCPCodexEntry(home string) (string, bool, error) {
	path := filepath.Join(home, ".codex", "config.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg codexConfigFile
	if _, err := toml.Decode(string(raw), &cfg); err != nil {
		return "", false, fmt.Errorf("parse %s: %w", path, err)
	}
	entry, ok := cfg.MCPServers[peerMCPManagedServerName]
	if !ok || strings.TrimSpace(entry.Command) == "" {
		return "", false, nil
	}
	return entry.Command, true, nil
}

func peerMCPKernelState(home, kernel string) (PeerMCPKernelState, error) {
	var (
		command string
		found   bool
		err     error
	)
	switch kernel {
	case "claude":
		command, found, err = readPeerMCPClaudeEntry(home)
	case "codex":
		command, found, err = readPeerMCPCodexEntry(home)
	default:
		return "", fmt.Errorf("unknown kernel %q", kernel)
	}
	if err != nil {
		return "", err
	}
	if !found {
		return PeerMCPStateMissing, nil
	}
	if peerMCPCommandMatches(command) {
		return PeerMCPStateRegistered, nil
	}
	return PeerMCPStateStale, nil
}

// peerMCPRegistrationTargets 读两内核当前注册状态并带上各自有效值 expected
// (只读,不写;expected≠state 即漂移,前端如实呈现)。
func peerMCPRegistrationTargets(home string) ([]PeerMCPApplyResult, error) {
	out := make([]PeerMCPApplyResult, 0, 2)
	for _, kernel := range []string{"claude", "codex"} {
		expected := config.GetGlobalConfig().EffectivePeerMCPClaudeEnabled()
		if kernel == "codex" {
			expected = config.GetGlobalConfig().EffectivePeerMCPCodexEnabled()
		}
		state, err := peerMCPKernelState(home, kernel)
		if err != nil {
			return nil, err
		}
		out = append(out, PeerMCPApplyResult{Kernel: kernel, Expected: expected, State: state})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// 应用(写,逐内核 best-effort)
// ---------------------------------------------------------------------------

// ApplyPeerMCPRegistration 按 register 对齐两内核注册状态。已满足的内核
// 跳过写盘(幂等);单内核失败不影响另一内核;返回应用后的逐内核状态。
// applyPeerMCPKernel 单内核注册对齐原语:幂等(已满足即跳过写盘),失败返回
// 应用前状态+Error,不影响另一内核。
func applyPeerMCPKernel(home, kernel string, register bool) PeerMCPApplyResult {
	result := PeerMCPApplyResult{Kernel: kernel, Expected: register}
	state, err := peerMCPKernelState(home, kernel)
	if err != nil {
		result.State = PeerMCPStateMissing
		result.Error = err.Error()
		return result
	}
	if (register && state == PeerMCPStateRegistered) || (!register && state == PeerMCPStateMissing) {
		result.State = state
		return result
	}
	var applyErr error
	switch kernel {
	case "claude":
		applyErr = applyPeerMCPClaudeRegistration(home, register)
	case "codex":
		applyErr = applyPeerMCPCodexRegistration(home, register)
	}
	if applyErr != nil {
		result.State = state
		result.Error = applyErr.Error()
		return result
	}
	newState, err := peerMCPKernelState(home, kernel)
	if err != nil {
		result.State = state
		result.Error = err.Error()
		return result
	}
	result.State = newState
	return result
}

// ApplyPeerMCPRegistration 按 register 对齐两内核(同值路径,自愈历史形态)。
func ApplyPeerMCPRegistration(home string, register bool) []PeerMCPApplyResult {
	return []PeerMCPApplyResult{
		applyPeerMCPKernel(home, "claude", register),
		applyPeerMCPKernel(home, "codex", register),
	}
}

// ApplyPeerMCPRegistrationFromConfig 按当前内存配置逐内核对齐(claude/codex
// 各自取有效值:总开关∧子键)。启动自愈走这里。
func ApplyPeerMCPRegistrationFromConfig(home string) []PeerMCPApplyResult {
	return []PeerMCPApplyResult{
		applyPeerMCPKernel(home, "claude", config.GetGlobalConfig().EffectivePeerMCPClaudeEnabled()),
		applyPeerMCPKernel(home, "codex", config.GetGlobalConfig().EffectivePeerMCPCodexEnabled()),
	}
}

// EnsurePeerMCPMatchesConfig 启动自愈(runtime 进程专用):按总开关对齐
// 注册状态——开=确保注册且 command 指向当前二进制;关=确保注销。逐内核
// best-effort,失败只 Warn 不阻断启动。
func EnsurePeerMCPMatchesConfig() {
	EnsurePeerMCPMatchesConfigForTest(peerMCPHome())
}

// EnsurePeerMCPMatchesConfigForTest 是 home 可注入的自愈本体。
func EnsurePeerMCPMatchesConfigForTest(home string) {
	if home == "" {
		logger.Warn("peer-mcp: startup heal skipped, agent home unavailable")
		return
	}
	warnPeerMCPFailures("peer-mcp: startup heal", ApplyPeerMCPRegistrationFromConfig(home))
}

// ---------------------------------------------------------------------------
// claude 侧:~/.claude.json 全量 map 往返
// ---------------------------------------------------------------------------

// applyPeerMCPClaudeRegistration 维护 .claude.json 顶层 mcpServers 的
// aliang-peer 条目。全量 map 往返保留其余顶层键与 server;UseNumber 让数字
// 字面量原样回写(时间戳不漂移)。键序经 encoding/json 确定性重排——
// claude CLI 每次自写同样会重排,无语义影响。
func applyPeerMCPClaudeRegistration(home string, register bool) error {
	path := filepath.Join(home, ".claude.json")
	root := map[string]interface{}{}
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if root == nil {
			root = map[string]interface{}{} // 文档字面 null 解出 nil map,直接写键会 panic
		}
	case os.IsNotExist(err):
		if !register {
			return nil // 没文件=没注册,幂等
		}
	default:
		return fmt.Errorf("read %s: %w", path, err)
	}

	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		if !register {
			return nil
		}
		servers = map[string]interface{}{}
		root["mcpServers"] = servers
	}

	if register {
		command, args, err := peerMCPCommand()
		if err != nil {
			return err
		}
		servers[peerMCPManagedServerName] = map[string]interface{}{
			"type":    "stdio",
			"command": command,
			"args":    args,
		}
	} else {
		if _, ok := servers[peerMCPManagedServerName]; !ok {
			return nil // 幂等
		}
		delete(servers, peerMCPManagedServerName)
	}

	// json.Encoder 而非 MarshalIndent:后者默认把用户内容里的 <>& 转义成
	// < 等(语义等价但不必要地改写用户字节);Encoder 自带尾换行。
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	return writePeerMCPFileAtomic(path, buf.Bytes())
}

// ---------------------------------------------------------------------------
// codex 侧:config.toml 文本级段拼接
// ---------------------------------------------------------------------------

// applyPeerMCPCodexRegistration 文本级维护 config.toml 的
// [mcp_servers.aliang-peer] 块:register=true 替换既有块(或文件尾追加),
// false 整块删除。既有块 = 表头行起到下一个 '[' 表头行/文件尾。只认官方
// 表头形态;文件其余内容(注释/空行/键序)原样保留——刻意不走 toml
// re-encode,整文件重编码会毁掉用户注释与排版。
func applyPeerMCPCodexRegistration(home string, register bool) error {
	path := filepath.Join(home, ".codex", "config.toml")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	command, args, err := peerMCPCommand()
	if err != nil {
		return err
	}
	header := "[mcp_servers." + peerMCPManagedServerName + "]"
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil // 空文件归一成零行
	}
	start, end := -1, len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if start < 0 {
			if trimmed == header {
				start = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			end = i
			break
		}
	}
	if start < 0 {
		// 文本扫描只认规范表头,toml 解析器却还认 [mcp_servers."aliang-peer"]
		// 等引号/尾注释等价形态。此形态下 register 盲追加会造出重复表定义
		// 直接打碎用户文件,注销则假幂等静默不删——两分支都拒写,让用户先
		// 把表头规范成官方形态。
		if _, found, parseErr := readPeerMCPCodexEntry(home); parseErr == nil && found {
			return fmt.Errorf("codex config has an aliang-peer entry whose table header is not the canonical %s form; refusing to splice text to avoid corrupting the file; normalize the header manually first", header)
		}
	}

	trimTrailingBlank := func(in []string) []string {
		for len(in) > 0 && strings.TrimSpace(in[len(in)-1]) == "" {
			in = in[:len(in)-1]
		}
		return in
	}

	var out []string
	switch {
	case register && start < 0:
		out = trimTrailingBlank(lines)
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, buildPeerMCPTOMLBlock(command, args)...)
	case register: // 替换既有托管块(含块内旧注释)
		out = append(append(append([]string{}, lines[:start]...), buildPeerMCPTOMLBlock(command, args)...), lines[end:]...)
	case start < 0: // 注销但本来就没有:幂等
		return nil
	default: // 注销:整块移除
		out = trimTrailingBlank(append(append([]string{}, lines[:start]...), lines[end:]...))
		out = append(out, "")
	}
	if register {
		// 全新机器可能连 ~/.codex 都没有;注销路径要么早退要么目录必在,
		// 只有注册路径需要兜底建目录。
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
		}
	}
	return writePeerMCPFileAtomic(path, []byte(strings.Join(out, "\n")))
}

// buildPeerMCPTOMLBlock 生成托管块;末尾空行元素用于 join 后收尾换行。
func buildPeerMCPTOMLBlock(command string, args []string) []string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = quickSetupTOMLQuote(a)
	}
	return []string{
		"[mcp_servers." + peerMCPManagedServerName + "]",
		"command = " + quickSetupTOMLQuote(command),
		"args = [" + strings.Join(quoted, ", ") + "]",
		"",
	}
}

// ---------------------------------------------------------------------------
// 原子写(保留原文件权限)
// ---------------------------------------------------------------------------

// writePeerMCPFileAtomic 原子写:新建文件 0600,目标已存在时保留其原权限。
// 产品知识库批次 2 起是 writePeerMCPFileAtomicMode 的薄包装,签名不变——
// MASA 协调批(agent_coord_outbox.go)按旧签名调用本函数,改签名会让两批合并后
// 编译失败。
func writePeerMCPFileAtomic(path string, data []byte) error {
	return writePeerMCPFileAtomicMode(path, data, 0o600)
}

// writePeerMCPFileAtomicMode 带权限的原子写入口:perm 只作用于**新建**文件;
// 目标已存在时保留其原权限(与 writePeerMCPFileAtomic 一致)——不会把已有的
// config.toml、listeners.json 等改写成别的权限,也不会把用户设成 0600 的
// AGENTS.md 放宽。临时文件名是点前缀随机名、不建父目录(目录存在性由调用方管)。
func writePeerMCPFileAtomicMode(path string, data []byte, perm os.FileMode) error {
	mode := perm
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".aliang-peer-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { tmp.Close(); os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temp: %w", err)
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("chmod temp: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("rename into %s: %w", path, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// AgentService 门面(HTTP handler 用)
// ---------------------------------------------------------------------------

// PeerMCPStatus 返回总开关与两内核注册状态(诚实回显,不写任何文件)。
func (s *AgentService) PeerMCPStatus() map[string]interface{} {
	home := peerMCPHome()
	if home == "" {
		// agentHome 可能解析不出家目录;filepath.Join("",...) 会把路径落进
		// 进程 CWD,宁可如实报错也不读错地方。
		return map[string]interface{}{
			"enabled":      config.GetGlobalConfig().EffectivePeerMCPEnabled(),
			"targets":      nil,
			"status_error": "agent home unavailable",
		}
	}
	targets, err := peerMCPRegistrationTargets(home)
	if err != nil {
		targets = nil
	}
	return map[string]interface{}{
		"enabled":      config.GetGlobalConfig().EffectivePeerMCPEnabled(),
		"targets":      targets,
		"status_error": errorStringOrNil(err),
	}
}

// SetPeerMCPRegistration 应用注册(逐内核 best-effort)并同步本进程内存
// 配置,返回应用后的状态。总开关本身的持久化走 customer.peer_mcp(仪表盘
// 两段式:先存配置再调本端点),本方法不写配置文件。
// SetPeerMCPRegistration 按传入 peer_mcp 配置(载荷即真相,规避 runtime 配置
// 同步竞态)逐内核应用注册,并同步本进程内存配置。返回应用后的状态。总开关
// 本身的持久化走 customer.peer_mcp(仪表盘两段式:先存配置再调本端点)。
func (s *AgentService) SetPeerMCPRegistration(cfg *config.PeerMCPConfig) map[string]interface{} {
	if cfg == nil {
		cfg = &config.PeerMCPConfig{}
	}
	syncPeerMCPConfigInMemory(cfg)
	// 有效值按传入 cfg 现算(不读全局——全局此刻可能还没同步到本进程)。
	probe := &config.Config{Customer: &config.CustomerConfig{PeerMCP: deepCopyPeerMCPConfig(cfg)}}
	claudeOn := probe.EffectivePeerMCPClaudeEnabled()
	codexOn := probe.EffectivePeerMCPCodexEnabled()
	home := peerMCPHome()
	if home == "" {
		// 同 PeerMCPStatus:home 缺失时绝不落盘(filepath.Join("",...) 会写
		// 进进程 CWD),逐内核如实报错。
		results := []PeerMCPApplyResult{
			{Kernel: "claude", Expected: claudeOn, State: PeerMCPStateMissing, Error: "agent home unavailable"},
			{Kernel: "codex", Expected: codexOn, State: PeerMCPStateMissing, Error: "agent home unavailable"},
		}
		warnPeerMCPFailures("peer-mcp: apply per-kernel", results)
		return map[string]interface{}{"enabled": probe.EffectivePeerMCPEnabled(), "targets": results}
	}
	results := []PeerMCPApplyResult{
		applyPeerMCPKernel(home, "claude", claudeOn),
		applyPeerMCPKernel(home, "codex", codexOn),
	}
	warnPeerMCPFailures("peer-mcp: apply per-kernel", results)
	return map[string]interface{}{"enabled": probe.EffectivePeerMCPEnabled(), "targets": results}
}

// warnPeerMCPFailures 逐内核记录应用失败(只 Warn 不阻断)。
func warnPeerMCPFailures(prefix string, results []PeerMCPApplyResult) {
	for _, r := range results {
		if r.Error != "" {
			logger.Warn(fmt.Sprintf("%s kernel=%s err=%s", prefix, r.Kernel, r.Error))
		}
	}
}

// syncPeerMCPConfigInMemory 把开关同步进本进程内存全局配置:runtime 的配置
// 快照只在启动时加载(core 负责落盘与 DB),不同步的话 agentcore 注入门控
// 要等 agent 重启才生效。GetGlobalConfig 返回共享裸指针且读取方(agentcore
// 注入门控每 run 无锁读)与之并发——绝不能锁外直改字段,必须像
// customer_config_service 的提交路径一样:浅拷贝 Config、拷贝 Customer、
// 在拷贝上设 PeerMCP,再 SetGlobalConfig 换指针。指针交换让读取方要么拿
// 旧要么拿新、各自视为不可变,天然免竞争。只动内存,磁盘持久化仍归
// customer 配置通道。
func syncPeerMCPConfigInMemory(cfg *config.PeerMCPConfig) {
	runtimeConfigSwapMu.Lock() // 与 openviking 段、记忆开关的同步互斥,防交叠的读-写丢段
	defer runtimeConfigSwapMu.Unlock()
	old := config.GetGlobalConfig()
	if old == nil {
		return
	}
	next := *old
	next.Customer = &config.CustomerConfig{}
	if old.Customer != nil {
		*next.Customer = *old.Customer
	}
	// 深拷贝入参,避免与调用方/前端载荷共享指针(载荷即真相,内存里自持一份)。
	next.Customer.PeerMCP = deepCopyPeerMCPConfig(cfg)
	config.SetGlobalConfig(&next)
}

func deepCopyPeerMCPConfig(cfg *config.PeerMCPConfig) *config.PeerMCPConfig {
	if cfg == nil {
		return nil
	}
	out := &config.PeerMCPConfig{}
	if cfg.Enable != nil {
		v := *cfg.Enable
		out.Enable = &v
	}
	if cfg.AgentcoreEnabled != nil {
		v := *cfg.AgentcoreEnabled
		out.AgentcoreEnabled = &v
	}
	if cfg.ClaudeEnabled != nil {
		v := *cfg.ClaudeEnabled
		out.ClaudeEnabled = &v
	}
	if cfg.CodexEnabled != nil {
		v := *cfg.CodexEnabled
		out.CodexEnabled = &v
	}
	return out
}

func errorStringOrNil(err error) any {
	if err == nil {
		return nil
	}
	return err.Error()
}

// ---------------------------------------------------------------------------
// 语义等价契约(spec 2026-11-03 §8.4)
// ---------------------------------------------------------------------------

// PeerMCPContractSpec 钉住 stdio 面(cmd/mcp.go peerMCPTools)与 agentcore 面
// (agent_peer_tools.go agentCorePeerTools)五工具的语义等价契约。两处描述符
// 是手维护近似副本:三个工具名不同(agentcore 点名 vs stdio 无前缀)、描述
// 措辞有差,仅执行后端同源。本契约只钉语义(参数面 + 关键行为约束双侧俱在),
// 刻意不做统一改名。
type PeerMCPContractSpec struct {
	CoreName  string   // agentcore 面名(点名)
	StdioName string   // stdio 面名(claude/codex 共用)
	Required  []string // 双侧 required 必须一致
	Optional  []string // 双侧可选参数名集必须一致
	Keywords  []string // 双侧描述都必须出现的关键约束词
}

func PeerMCPContractSpecs() []PeerMCPContractSpec {
	return []PeerMCPContractSpec{
		{
			CoreName: "peer.exec", StdioName: "peer_exec",
			Required: []string{"device_id", "command"},
			Optional: []string{"timeout_ms", "workdir"},
			Keywords: []string{"peer exec enabled", "fail_reason=rate_limited", "Serial"},
		},
		{
			CoreName: "peer.fetch_file", StdioName: "peer_fetch_file",
			Required: []string{"device_id", "remote_path"},
			Keywords: []string{"peer fetch enabled", "transfer_id"},
		},
		{
			CoreName: "peer.device_list", StdioName: "device_list",
			Keywords: []string{"peer exec is enabled", "Call this FIRST"},
		},
		{
			CoreName: "peer.device_info", StdioName: "device_info",
			Optional: []string{"device_id"},
			Keywords: []string{"load summary"},
		},
		{
			CoreName: "peer.device_note", StdioName: "device_note",
			Required: []string{"key", "value"},
			Optional: []string{"device_id"},
			Keywords: []string{"max 64 bytes", "max 4096 bytes"},
		},
		// mesh 诊断读面四件(组网诊断读面批 2026-11-20):全零参读工具,两面
		// 描述逐字同文。Keywords 只用稳定词(idempotent / read-only / busy /
		// NOT idempotent / split-brain 等)——stun_probe 的 NOT idempotent 是
		// 承重锚:它是唯一非幂等条,漏标会让消费方把 UDP 活探测当读缓存。
		{
			CoreName: "mesh.readiness", StdioName: "mesh_readiness",
			Keywords: []string{"idempotent", "read-only", "carrier buckets", "not live-probed", "roster sync state"},
		},
		{
			CoreName: "mesh.identity", StdioName: "mesh_identity",
			Keywords: []string{"idempotent", "read-only", "split-brain"},
		},
		{
			CoreName: "mesh.stun_probe", StdioName: "mesh_stun_probe",
			Keywords: []string{"NOT idempotent", "busy", "budget 8s", "symmetric"},
		},
		{
			CoreName: "mesh.lan_candidates", StdioName: "mesh_lan_candidates",
			Keywords: []string{"idempotent", "read-only", "not auto-paired"},
		},
		// 监听器管理四件(监听器批 2026-11-21,specs/005-event-listener §5):
		// 两面共用 Task 12 共享处理器,描述是手维护近似副本——参数面与关键
		// 行为约束由本行钉住。agentcore 面名与 stdio 面名相同(无前缀族)。
		// 刻意的两面差异只有一处:create 的 target_session_id 在 stdio 面
		// 必填(无环境会话,运行时 1a fail-fast),该语义写在 stdio 描述里、
		// 不进 schema.required——两面共用本行的 Required 集,单方收紧会假红。
		// Keywords 只取两面描述都保得住的稳定词({{event}} 占位契约 /
		// approval_warning 产物 / 源类型枚举 / 挡位词 / LWW 409)。
		{
			CoreName: "listener_create", StdioName: "listener_create",
			Required: []string{"title", "source", "prompt_template", "mode"},
			Optional: []string{"target_session_id"},
			Keywords: []string{"{{event}}", "approval_warning", "file_tail", "http_poll"},
		},
		{
			CoreName: "listener_list", StdioName: "listener_list",
			Keywords: []string{"no second schema", "Read-only"},
		},
		{
			CoreName: "listener_update", StdioName: "listener_update",
			Required: []string{"id"},
			Optional: []string{"title", "prompt_template", "cooldown_ms", "mode", "status", "updated_at"},
			Keywords: []string{"status=paused", "status=active", "409"},
		},
		{
			CoreName: "listener_delete", StdioName: "listener_delete",
			Required: []string{"id"},
			Keywords: []string{"stops firing immediately"},
		},
	}
}
