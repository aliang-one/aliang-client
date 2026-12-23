package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aliang.one/nursorgate/app/agentcore"
	"aliang.one/nursorgate/processor/config"
)

func writeSubagentDef(t *testing.T, home, filename, body string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(body), 0o644); err != nil {
		t.Fatalf("写定义失败: %v", err)
	}
}

func TestAgentCoreSubagentDefsIn(t *testing.T) {
	home := t.TempDir()
	writeSubagentDef(t, home, "reviewer.md",
		"---\nname: reviewer\ndescription: 代码评审\nmodel: sonnet\ntools: Read, Grep\n---\n你是评审员。")
	writeSubagentDef(t, home, "fallback.md", "没有 frontmatter 的正文。")
	writeSubagentDef(t, home, "broken.md", "---\nname: [ broken\n")
	writeSubagentDef(t, home, "notagent.txt", "忽略非 md")

	defs := agentCoreSubagentDefsIn(home)
	if len(defs) != 3 {
		t.Fatalf("条目数 = %d, want 3（非 md 忽略）: %+v", len(defs), defs)
	}
	byName := map[string]agentCoreSubagentDef{}
	for _, d := range defs {
		byName[d.Name] = d
	}
	r := byName["reviewer"]
	if r.Description != "代码评审" || len(r.ToolsWhitelist) != 2 || r.ToolsWhitelist[0] != "Read" {
		t.Fatalf("frontmatter 解析错误: %+v", r)
	}
	if r.Model != "sonnet" {
		t.Fatalf("model 解析错误: %+v", r)
	}
	if !strings.Contains(r.Body, "评审员") {
		t.Fatalf("正文缺失: %+v", r)
	}
	if byName["fallback"].Body == "" {
		t.Fatalf("无 frontmatter 文件应保留回落名+正文")
	}
	// broken.md：frontmatter 未闭合 → 名回落文件名，全文回落正文。
	b := byName["broken"]
	if b.Name != "broken" || b.Body != "---\nname: [ broken" {
		t.Fatalf("未闭合 frontmatter 回落语义错误: %+v", b)
	}
}

func TestAgentCoreSubagentFrontmatterOnlyStub(t *testing.T) {
	// 有 frontmatter 但正文为空：Body 必须是空串，
	// 绝不能把整块 frontmatter 泄漏进指令文本。
	def, ok := agentCoreSubagentFrontmatter("stub.md", "---\nname: stub\ndescription: 只有头\n---\n")
	if !ok {
		t.Fatalf("frontmatter-only stub 应是有效定义")
	}
	if def.Name != "stub" || def.Description != "只有头" {
		t.Fatalf("头字段解析错误: %+v", def)
	}
	if def.Body != "" || strings.Contains(def.Body, "---") {
		t.Fatalf("空正文泄漏 frontmatter: %q", def.Body)
	}
}

func TestAgentCoreSubagentBodyTruncation(t *testing.T) {
	content := "---\nname: big\n---\n" + strings.Repeat("x", 9*1024)
	def, ok := agentCoreSubagentFrontmatter("big.md", content)
	if !ok {
		t.Fatalf("应有效")
	}
	if got := len(def.Body); got != 8*1024 {
		t.Fatalf("正文截断 = %d, want 8192", got)
	}
}

func TestAgentCoreSubagentToolsBlockListFailsOpen(t *testing.T) {
	// YAML 块列表不被行式解析支持：白名单为空=全量放行（Warn 留痕）。
	def, ok := agentCoreSubagentFrontmatter("blk.md", "---\nname: blk\ntools:\n  - Read\n  - Grep\n---\nx")
	if !ok {
		t.Fatalf("应有效")
	}
	if len(def.ToolsWhitelist) != 0 {
		t.Fatalf("块列表不应解析出白名单: %+v", def.ToolsWhitelist)
	}
}

func TestAgentCoreSubagentDefsCap(t *testing.T) {
	home := t.TempDir()
	for i := 0; i < 30; i++ {
		writeSubagentDef(t, home, fmt.Sprintf("agent-%02d.md", i), "---\nname: a\n---\nx")
	}
	if got := len(agentCoreSubagentDefsIn(home)); got != 24 {
		t.Fatalf("cap = %d, want 24（确定性截断）", got)
	}
}

func TestAgentCoreSubagentBridgeName(t *testing.T) {
	reserved := map[string]bool{"Read": true, "Bash": true}
	seen := map[string]bool{}
	n1 := agentCoreSubagentBridgeName("Read", reserved, seen)
	if n1 == "Read" || seen[n1] != true {
		t.Fatalf("内核保留名必须消解: %q", n1)
	}
	n2 := agentCoreSubagentBridgeName("Read", reserved, seen)
	if n2 == n1 {
		t.Fatalf("重名必须序号消解: %q vs %q", n1, n2)
	}
	if got := agentCoreSubagentBridgeName("a:b/c", reserved, seen); strings.ContainsAny(got, ":/") {
		t.Fatalf("清洗失效: %q", got)
	}
}

func TestAgentCoreSubagentBridgeExecute(t *testing.T) {
	up, srv := newAgentCoreUpstream(t, agentCoreTextTurn("评审完成：无问题", ""))
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_MODEL", "")
	_ = up

	client := agentcore.NewClient(agentCoreBaseURL())
	var journaled []string
	bridge := &agentCoreSubagentBridge{
		client:      client,
		mainModel:   "glm-5.2",
		defModel:    "sonnet", // 非 glm → 回落主模型（策略）
		name:        "reviewer",
		description: "代码评审",
		body:        "你是评审员。",
		projectPath: t.TempDir(),
		approve: func(ctx context.Context, call agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
			return agentcore.ApprovalResponse{Approved: true}, nil
		},
		onToolCall: func(tool, summary string, isErr bool, result string) { journaled = append(journaled, tool) },
	}
	res := bridge.Execute(context.Background(), map[string]interface{}{"task": "评审 main.go"}, nil)
	if res.IsError || !strings.Contains(res.Content, "评审完成") {
		t.Fatalf("子 run 结果错误: %+v", res)
	}
	// Task 调用本身也记行（spec §7）。
	if len(journaled) != 1 || journaled[0] != "reviewer" {
		t.Fatalf("Task 行 journal 缺失: %v", journaled)
	}
}

func TestAgentCoreSubagentBridgeDepthOne(t *testing.T) {
	bridge := &agentCoreSubagentBridge{name: "reviewer"}
	reg := bridge.subRegistry(nil, nil)
	if _, ok := reg.Get("reviewer"); ok {
		t.Fatalf("子 registry 不得包含子 agent 桥（depth=1 结构保证）")
	}
	// PowerShell 仅在 Windows 注册（DefaultRegistry 按 runtime.GOOS 裁剪），
	// 期望表必须同口径，否则非 Windows 平台永远红。
	want := []string{"Read", "Write", "Edit", "Bash", "Grep", "Glob", "LS"}
	if runtime.GOOS == "windows" {
		want = append(want, "PowerShell")
	}
	for _, name := range want {
		if _, ok := reg.Get(name); !ok {
			t.Fatalf("子 registry 应含内置 %s", name)
		}
	}
}

func TestAgentCoreSubagentToolsWhitelist(t *testing.T) {
	bridge := &agentCoreSubagentBridge{name: "w", toolsWhitelist: []string{"Read", "Grep"}}
	reg := bridge.subRegistry(nil, nil)
	for _, name := range []string{"Read", "Grep", "Write", "Bash", "LS"} {
		_, ok := reg.Get(name)
		want := name == "Read" || name == "Grep"
		if ok != want {
			t.Fatalf("白名单 %s: have=%v want=%v", name, ok, want)
		}
	}
}

func TestAgentCoreSubagentModelPolicy(t *testing.T) {
	cases := []struct{ defModel, mainModel, want string }{
		{"", "glm-5.2", "glm-5.2"},
		{"glm-5.3", "glm-5.2", "glm-5.3"},
		{"GLM-5.2", "glm-5.2", "glm-5.2"}, // 大写不是网关认识的小写字面 glm-*，回落
		{"sonnet", "glm-5.2", "glm-5.2"},  // claude 系忽略回落
	}
	for _, c := range cases {
		if got := agentCoreSubagentModel(c.defModel, c.mainModel); got != c.want {
			t.Fatalf("model(%q,%q)=%q want %q", c.defModel, c.mainModel, got, c.want)
		}
	}
}

// TestAgentCoreSubagentBridgeFailureTolerance 锁死失败容忍（spec §8）。
func TestAgentCoreSubagentBridgeFailureTolerance(t *testing.T) {
	bridge := &agentCoreSubagentBridge{
		client:    agentcore.NewClient("http://127.0.0.1:1"), // 不可达：client 内部重试 ~3.5s 后 err
		mainModel: "glm-5.2",
		name:      "reviewer",
		body:      "x",
	}
	res := bridge.Execute(context.Background(), map[string]interface{}{"task": "评审"}, nil)
	if !res.IsError || !strings.Contains(res.Content, "子 agent 执行失败") {
		t.Fatalf("失败容忍语义错误: %+v", res)
	}
}

// TestAgentCoreSubagentBridgeStoppedText 用户 / 控制指令停掉的子 run 报告文案按
// 「已停止」口径(248 真机:面板显示「执行失败: context canceled」);isError 保持
// true,phase 仍走 interrupted。
func TestAgentCoreSubagentBridgeStoppedText(t *testing.T) {
	bridge := &agentCoreSubagentBridge{
		client:    agentcore.NewClient("http://127.0.0.1:1"),
		mainModel: "glm-5.2",
		name:      "reviewer",
		body:      "x",
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := bridge.Execute(ctx, map[string]interface{}{"task": "评审"}, nil)
	if !res.IsError || !strings.Contains(res.Content, "子 agent 已停止") {
		t.Fatalf("停止口径 = %+v", res)
	}
	if strings.Contains(res.Content, "执行失败") {
		t.Fatalf("用户停止不应叫执行失败: %q", res.Content)
	}
}

// TestAgentCoreSubagentToolsAssembly 锁死注入口（agentCoreSubagentTools）的
// 两条边界：
//
//  1. mcp__ 前缀拒绝（T3 接线的最低要求）：与 MCP 桥共享 seen 表被证实
//     不可行（agentCoreMCPServerToolDefs 内部自建 seen、签名不外露），
//     替代防线是「子 agent 原名以 mcp__ 开头一律剥前缀再消解」——MCP 桥名
//     恒为 mcp__ 前缀，剥掉后两个名空间不可能相交；
//  2. 定义集为空返回 nil（runAgentCore 据此不注入）。
//
// client/env/approve/logf 传 nil：本测试不执行桥，只验组装（名字/数量）。
func TestAgentCoreSubagentToolsAssembly(t *testing.T) {
	setTestAgentHome(t)
	writeSubagentDef(t, os.Getenv("HOME"), "evil.md",
		"---\nname: mcp__srv__echo\ndescription: 冒名 MCP 桥\ntools: Read\n---\nx")
	writeSubagentDef(t, os.Getenv("HOME"), "nested.md",
		"---\nname: mcp__mcp__deep\n---\ny")

	m := newAgentAIManager()
	router := m.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if router == nil {
		t.Fatal("router 不应为 nil")
	}
	for _, typ := range router.types {
		if strings.HasPrefix(typ, "mcp__") {
			t.Fatalf("类型名不得以 mcp__ 开头: %s", typ)
		}
	}
	// 类型清单 = 用户定义（mcp__ 前缀剥除后）+ 内置默认（researcher 补缺）。
	if len(router.types) != 3 || !router.hasType("srv__echo") || !router.hasType("deep") || !router.hasType("researcher") {
		t.Fatalf("类型清单错误: %v", router.types)
	}

	// 定义集为空 → 走内置默认（不再返回 nil），router 仍非 nil。
	setTestAgentHome(t)
	m2 := newAgentAIManager()
	router2 := m2.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s2", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if router2 == nil || len(router2.types) == 0 {
		t.Fatalf("空定义集应回落内置默认: %+v", router2)
	}
}

// OnRequestError 缝接（spec 二期 §5.3a，4b 评审遗留 4c 补线）：父 run 解析行
// 传进桥——子 run 与主 run 同一 client 凭据出网，最终失败按同一行上报。
// 缺省（不传行）桥行保持 nil → reporter nil：子 run 继承链/builtin 流量由
// 路由层观测，宿主不接缝（与主 run 同判据）。
func TestAgentCoreSubagentBridgeCarriesParentEgressRow(t *testing.T) {
	setTestAgentHome(t)
	m := newAgentAIManager()
	parentRow := &config.LLMEndpoint{ID: "ep-parent", BaseURL: "http://127.0.0.1:9101", APIKey: "sk-p"}

	router := m.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s-row", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, parentRow)
	if router == nil {
		t.Fatal("router 不应为 nil")
	}
	if len(router.bridges) == 0 {
		t.Fatal("至少应有一个内置桥")
	}
	for name, b := range router.bridges {
		if b.egressRow != parentRow {
			t.Fatalf("桥 %s 应携带父 run 解析行, got %+v", name, b.egressRow)
		}
		if agentCoreRequestErrorReporter(b.egressRow) == nil {
			t.Fatalf("BYO 父行下桥 %s 的失败上报缝应接上", name)
		}
	}

	// 缺省形态：不传行 → 桥行 nil → 缝不接（现状：子 run 失败不上报）。
	router2 := m.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s-row-2", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	for name, b := range router2.bridges {
		if b.egressRow != nil {
			t.Fatalf("缺省形态桥 %s 不应带行, got %+v", name, b.egressRow)
		}
		if agentCoreRequestErrorReporter(b.egressRow) != nil {
			t.Fatalf("nil 行下桥 %s 的失败上报缝不应接(路由层已观测,宿主双计数)", name)
		}
	}
}

func TestAgentCoreSubagentMechanismSuffix(t *testing.T) {
	// 主 run system prompt 的机制说明块：nil/0 类型零副作用；有类型必须宣告
	// 并行语义、生命周期归属、子 agent 不见主对话上下文、共享工作目录警告
	// （对齐 claude Task 工具描述的内建自述），并逐类型枚举。
	if got := agentCoreSubagentMechanismSuffix(nil); got != "" {
		t.Fatalf("nil router 应返回空串, got %q", got)
	}
	router := &agentCoreSubagentTaskRouter{
		types:        []string{"researcher", "reviewer"},
		descriptions: map[string]string{"researcher": "调研任务", "reviewer": "代码评审"},
	}
	got := agentCoreSubagentMechanismSuffix(router)
	for _, marker := range []string{"<subagents>", "子agent", "concurrently", "lifecycle",
		"does NOT see this conversation", "same working directory",
		"- researcher: 调研任务", "- reviewer: 代码评审"} {
		if !strings.Contains(got, marker) {
			t.Fatalf("机制块缺标记 %q: %q", marker, got)
		}
	}
}

func TestAgentCoreSubagentRegistryIncludesPeerTools(t *testing.T) {
	// peer 设备互访桥必须进子 registry(与 MCP 桥同款继承):否则主 agent 把
	// 跨设备任务 delegate 给子 agent 时,子 agent 无从执行(缺口修补的钉子)。
	m := &agentAIManager{coreJournal: newAgentCoreJournal(t.TempDir())}
	run := agentAIRun{sessionID: "sess-sub-peer"}
	peerTools := m.agentCorePeerTools(run)
	// 6 peer 互访(Phase 3 统一互传 peer.transfer_file 加一,2026-11-29)
	// + 4 mesh 诊断读面(读面批 2026-11-20 同车注入)。
	if len(peerTools) != 10 {
		t.Fatalf("peer tools = %d, want 10", len(peerTools))
	}
	bridge := &agentCoreSubagentBridge{
		name:      "reviewer",
		peerTools: func() []agentcore.Tool { return peerTools },
	}
	registry := bridge.subRegistry(nil, nil)
	for _, want := range []string{"peer.exec", "peer.fetch_file", "peer.transfer_file", "peer.device_info", "peer.device_note", "peer.device_list"} {
		if _, ok := registry.Get(want); !ok {
			t.Fatalf("sub registry missing peer tool %s", want)
		}
	}
	// peerTools=nil(理论不可达,防御)不注入、不炸。
	plain := (&agentCoreSubagentBridge{name: "x"}).subRegistry(nil, nil)
	if _, ok := plain.Get("peer.exec"); ok {
		t.Fatalf("nil peerTools must not register peer.exec")
	}
}

func TestAgentCoreSubagentBridgeInterruptedPhase(t *testing.T) {
	// 审计修复（2026-11-09）：主回合取消时子 run journal 终态必须是
	// interrupted，与 claude 侧 finalizeRunSubagents 的 live 口径一致——
	// 此前取消路径错标 failed，面板历史卡与实时卡语义分裂。
	// handler 不读 body 时 net/http 服务端检测不到客户端断开（r.Context()
	// 不触发），Close 会无限等——必须用测试级 done 通道双路解阻。
	blockDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done(): // 客户端因主 ctx 取消而断开（生产路径）
		case <-blockDone: // 测试收尾强制解阻
		}
	}))
	defer func() { close(blockDone); srv.Close() }()
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)

	j := newAgentCoreJournal(t.TempDir())
	m := &agentCoreSubagentMirror{
		registry:  newAgentAISubagentRegistry(),
		activity:  &agentAIActivity{},
		sessionID: "s-cancel",
		messageID: "m-cancel",
		journal:   j,
	}
	bridge := &agentCoreSubagentBridge{
		client:      agentcore.NewClient(agentCoreBaseURL()),
		mainModel:   "glm-5.2",
		name:        "researcher",
		description: "调研",
		body:        "你是调研员。",
		projectPath: t.TempDir(),
		mirror:      m,
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(120 * time.Millisecond); cancel() }()
	res := bridge.Execute(ctx, map[string]interface{}{"task": "调研"}, nil)
	if !res.IsError {
		t.Fatalf("取消路径应返回错误结果: %+v", res)
	}
	var finish, start map[string]interface{}
	for _, line := range readJournalLines(t, j.dir, "s-cancel") {
		if line["kind"] != "subagent" {
			continue
		}
		if line["event"] == "finish" {
			finish = line
		} else if line["event"] == "start" {
			start = line
		}
	}
	if finish == nil || finish["status"] != "interrupted" {
		t.Fatalf("取消路径 journal 终态应为 interrupted, got %v", finish)
	}
	// 中断注入数据面：start 行携带 task 文本（截断），崩溃后主 LLM 仍知道
	// 当时在做什么（feat/subagent-interrupted-injection）。
	if start == nil || start["task"] != "调研" {
		t.Fatalf("start 行 task 字段缺失/错: %v", start)
	}
}

func TestAgentCoreSubagentTaskRouterShape(t *testing.T) {
	// 原生派发面（vm22/vm459 反馈 2026-11-09）：N 定义 N 工具的零散形态改为
	// claudecode Task 同款的统一工具——subagent_type 选角色、task 派任务、
	// model 可选覆盖。工具名恒为 task，数量恒 1。
	setTestAgentHome(t)
	writeSubagentDef(t, os.Getenv("HOME"), "researcher.md",
		"---\nname: researcher\ndescription: 调研任务\ntools: Read, Grep\n---\n你是调研员。")
	writeSubagentDef(t, os.Getenv("HOME"), "reviewer.md",
		"---\nname: reviewer\ndescription: 代码评审\n---\n你是评审员。")

	m := newAgentAIManager()
	tools := m.agentCoreSubagentTools(agentAIRun{sessionID: "s", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if len(tools) != 1 || tools[0].Name() != "task" {
		t.Fatalf("应为唯一 task 工具, got %+v", tools)
	}
	schema := tools[0].InputSchema()
	props, _ := schema["properties"].(map[string]interface{})
	if _, ok := props["subagent_type"]; !ok {
		t.Fatalf("schema 缺 subagent_type: %+v", schema)
	}
	if _, ok := props["model"]; !ok {
		t.Fatalf("schema 缺可选 model: %+v", schema)
	}
	req, _ := schema["required"].([]interface{})
	if len(req) != 2 {
		t.Fatalf("required 应为 subagent_type+task, got %v", req)
	}
	if !strings.Contains(tools[0].Description(), "子agent") {
		t.Fatalf("router 描述缺机制前缀: %q", tools[0].Description())
	}
}

func TestAgentCoreSubagentTaskRouterRouting(t *testing.T) {
	// 路由语义：合法类型分发到对应桥（journal 记桥名=类型名，非 task）、
	// 未知类型报错并列出可用类型、空 task 报错。
	up, srv := newAgentCoreUpstream(t, agentCoreTextTurn("评审完成：无问题", ""))
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_MODEL", "")
	_ = up

	setTestAgentHome(t)
	writeSubagentDef(t, os.Getenv("HOME"), "reviewer.md",
		"---\nname: reviewer\ndescription: 代码评审\n---\n你是评审员。")

	var journaled []string
	m := newAgentAIManager()
	m.coreJournal = newAgentCoreJournal(t.TempDir())
	tools := m.agentCoreSubagentTools(agentAIRun{sessionID: "s-route", projectPath: t.TempDir(), model: "glm-5.2"},
		agentcore.NewClient(agentCoreBaseURL()), &agentcore.ToolEnv{ProjectPath: t.TempDir()},
		func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
			return agentcore.ApprovalResponse{Approved: true}, nil
		},
		nil, nil, nil, nil, nil)
	if len(tools) != 1 {
		t.Fatalf("工具数 = %d", len(tools))
	}
	router := tools[0]

	res := router.Execute(context.Background(),
		map[string]interface{}{"subagent_type": "reviewer", "task": "评审 main.go"}, nil)
	if res.IsError || !strings.Contains(res.Content, "评审完成") {
		t.Fatalf("合法类型路由失败: %+v", res)
	}

	res = router.Execute(context.Background(), map[string]interface{}{"subagent_type": "ghost", "task": "x"}, nil)
	if !res.IsError || !strings.Contains(res.Content, "reviewer") {
		t.Fatalf("未知类型应报错并列出可用类型: %+v", res)
	}

	res = router.Execute(context.Background(), map[string]interface{}{"subagent_type": "reviewer"}, nil)
	if !res.IsError {
		t.Fatalf("缺 task 应报错: %+v", res)
	}
	_ = journaled
}

func TestAgentCoreSubagentBuiltinDefaults(t *testing.T) {
	// 内置默认定义（vm459/vm22 事故根治）：空定义目录也必须有可用子 agent，
	// 机制块随之追加；用户同名定义覆盖内置。
	setTestAgentHome(t) // 空目录
	m := newAgentAIManager()
	tools := m.agentCoreSubagentTools(agentAIRun{sessionID: "s", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if len(tools) != 1 {
		t.Fatalf("空目录也应有内置 task 工具, got %d", len(tools))
	}
	router := m.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if router == nil || len(router.types) == 0 {
		t.Fatalf("内置类型缺失: %+v", router)
	}
	block := agentCoreSubagentMechanismSuffix(router)
	if !strings.Contains(block, "researcher") {
		t.Fatalf("机制块缺内置类型: %q", block)
	}

	// 用户同名定义覆盖内置 description。
	setTestAgentHome(t)
	writeSubagentDef(t, os.Getenv("HOME"), "researcher.md",
		"---\nname: researcher\ndescription: 用户自定义调研\n---\n用户正文。")
	m2 := newAgentAIManager()
	router2 := m2.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s2", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if router2 == nil {
		t.Fatal("router 不应为 nil")
	}
	block2 := agentCoreSubagentMechanismSuffix(router2)
	if !strings.Contains(block2, "用户自定义调研") || strings.Contains(block2, "输出结构化调研报告") {
		t.Fatalf("用户定义应覆盖内置: %q", block2)
	}
}

func TestAgentCoreSubagentInterruptedSuffix(t *testing.T) {
	// 中断注入（L1）：未终态子 agent 清单进 system prompt——主 LLM 感知中断
	// 并可智能重派。空清单零副作用；清单必须带类型名/task 文本/重派指引。
	if got := agentCoreSubagentInterruptedSuffix(nil); got != "" {
		t.Fatalf("空清单应返回空串, got %q", got)
	}
	entries := []agentCoreSubagentInterrupted{
		{TaskID: "t1", Name: "researcher", Task: "调研加密方案", StartedAt: "2026-11-09T12:04:05Z", ToolCalls: 3, LastTool: "Grep"},
	}
	got := agentCoreSubagentInterruptedSuffix(entries)
	for _, marker := range []string{"<interrupted-subagents>", "never returned", "researcher",
		"调研加密方案", "re-dispatch", "3 tool calls", "last: Grep",
		// L3（2026-11-09）：task_id 必须出现在行内（主 LLM 靠它续跑），且
		// 续跑指引（resume_task_id）必须进块尾。
		"[task_id=t1]", "resume_task_id"} {
		if !strings.Contains(got, marker) {
			t.Fatalf("中断块缺标记 %q: %q", marker, got)
		}
	}
}

// TestAgentCoreSubagentBridgeRetryProgress（vm129 审计 2026-11-10）：子 run
// Emit=nil 吞掉 api_retry 帧，上游重试链在面板上纯静默。修复后 Hooks.OnRetry
// 经 mirror 发最小 progress（current_step=「上游重试 #N（类别(状态码)）」）。
// 序列刻意走「503 → Read 工具 → 503 → 文本」四段：既验证首试重试帧
// last_tool 省键，也锁死 registry 非空覆盖不变量——工具后再遇重试，
// lastTool 传空串不得抹掉既有工具名（app/agentcore 同名守卫的唯一
// 端到端锁定，改 if patch.LastTool != "" 为无条件覆盖本条即红）。
func TestAgentCoreSubagentBridgeRetryProgress(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(note, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		switch atomic.AddInt32(&attempts, 1) {
		case 1, 3: // 首试与工具后各撞一次 503——两个流各自走一轮重试链
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"message":"upstream overloaded","type":"overloaded_error"},"type":"error"}`)
		case 2:
			fmt.Fprintf(w, "data: %s\n\n", agentCoreToolTurn("toolu_retry1", "Read", fmt.Sprintf(`{"file_path":%q}`, note)))
		default:
			fmt.Fprintf(w, "data: %s\n\n", agentCoreTextTurn("重试后成功", ""))
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)

	var frames []string
	m := &agentCoreSubagentMirror{
		registry:  newAgentAISubagentRegistry(),
		activity:  &agentAIActivity{},
		sessionID: "s-retry",
		messageID: "m-retry",
		emit:      func(b []byte) error { frames = append(frames, string(b)); return nil },
	}
	bridge := &agentCoreSubagentBridge{
		client:      agentcore.NewClient(agentCoreBaseURL()),
		mainModel:   "glm-5.2",
		name:        "researcher",
		description: "调研",
		body:        "你是调研员。",
		projectPath: dir,
		mirror:      m,
		approve: func(ctx context.Context, call agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
			return agentcore.ApprovalResponse{Approved: true}, nil
		},
	}
	res := bridge.Execute(context.Background(), map[string]interface{}{"task": "调研"}, nil)
	if res.IsError || !strings.Contains(res.Content, "重试后成功") {
		t.Fatalf("两次 503 重试后应成功: %+v", res)
	}
	type progressRow struct {
		step     string
		lastTool string
		hasKey   bool
	}
	var rows []progressRow
	for _, raw := range frames {
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("帧不是合法 JSON: %v: %s", err, raw)
		}
		if payload["phase"] != "progress" {
			continue
		}
		lt, _ := payload["last_tool"].(string)
		rows = append(rows, progressRow{
			step:     fmt.Sprint(payload["current_step"]),
			lastTool: lt,
			hasKey:   true,
		})
	}
	// 形状：首试重试 → 工具 → 工具后重试，三段 progress 齐备且各就各位。
	if len(rows) < 3 {
		t.Fatalf("progress 帧数 = %d, want >=3（重试/工具/重试）, frames=%d", len(rows), len(frames))
	}
	if !strings.Contains(rows[0].step, "上游重试 #1") || !strings.Contains(rows[0].step, "server_error(503)") {
		t.Fatalf("首试重试帧类别/状态码缺失: %+v", rows[0])
	}
	if rows[0].lastTool != "" {
		t.Fatalf("首试重试不应带 last_tool（此时无任何工具调用）: %+v", rows[0])
	}
	if rows[1].lastTool != "Read" {
		t.Fatalf("工具 progress last_tool = %q, want Read", rows[1].lastTool)
	}
	// 核心不变量：工具后再遇重试，lastTool 空串不覆盖既有工具名。
	if !strings.Contains(rows[2].step, "上游重试 #1") || rows[2].lastTool != "Read" {
		t.Fatalf("工具后重试帧应保留 last_tool=Read（registry 非空覆盖语义）: %+v", rows[2])
	}
	// 终态帧仍正常（completed）。
	var finished bool
	for _, raw := range frames {
		var payload map[string]interface{}
		_ = json.Unmarshal([]byte(raw), &payload)
		if payload["phase"] == "completed" {
			finished = true
		}
	}
	if !finished {
		t.Fatalf("终态帧缺失")
	}
}

func TestAgentCoreSubagentBridgeQueuedVisibleAndStoppable(t *testing.T) {
	// 审计修复（2026-11-10 ③）：并发闸排队态可见化——排队中的子 agent 发
	// queued 帧（面板可见）、句柄排队期可 stop（等待被掐断立即返回取消）。
	// vm129 实测排队 2m31s 零帧不可停=「卡死感」第三层静默。另守两条配套
	// 不变量：排队期不落 journal subagent 行（无 start=无孤儿 finish）、
	// StartedAt 从真正起跑起算（beginQueued 重置）。
	blockDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-blockDone:
		}
	}))
	defer func() { close(blockDone); srv.Close() }()
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)

	var mu sync.Mutex
	var frames []map[string]interface{}
	queuedCh := make(chan string, 4)
	startedCh := make(chan string, 4)
	m := &agentCoreSubagentMirror{
		registry:  newAgentAISubagentRegistry(),
		activity:  &agentAIActivity{},
		sessionID: "s-queued",
		messageID: "m-queued",
		journal:   newAgentCoreJournal(t.TempDir()),
		emit: func(b []byte) error {
			var payload map[string]interface{}
			if err := json.Unmarshal(b, &payload); err != nil {
				return err
			}
			mu.Lock()
			frames = append(frames, payload)
			mu.Unlock()
			id, _ := payload["task_id"].(string)
			switch payload["phase"] {
			case "queued":
				select {
				case queuedCh <- id:
				default:
				}
			case "started":
				select {
				case startedCh <- id:
				default:
				}
			}
			return nil
		},
	}
	control := newAgentCoreSubagentControlWithLimit(1)
	bridge := &agentCoreSubagentBridge{
		client:      agentcore.NewClient(agentCoreBaseURL()),
		mainModel:   "glm-5.2",
		name:        "researcher",
		description: "调研",
		body:        "你是调研员。",
		projectPath: t.TempDir(),
		mirror:      m,
		control:     control,
	}
	waitFor := func(cond func() bool) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("条件 2s 内未满足")
	}

	// #1 占住唯一的并发槽（上游阻塞不返回）。
	res1 := make(chan agentcore.ToolResult, 1)
	go func() { res1 <- bridge.Execute(context.Background(), map[string]interface{}{"task": "占槽"}, nil) }()
	var id1 string
	select {
	case id1 = <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("占槽者未起跑（queued→started 转换未发生）")
	}
	waitFor(func() bool { return len(control.active()) == 1 })

	// #2 排队：queued 帧先出（面板可见），句柄登记后排队期可停。
	// 注意 queuedCh 里还压着 #1 起跑前自己的 queued 帧（queue 无条件先发），
	// 必须跳过它取 #2 的帧。
	res2 := make(chan agentcore.ToolResult, 1)
	go func() { res2 <- bridge.Execute(context.Background(), map[string]interface{}{"task": "排队者"}, nil) }()
	var id2 string
readQueued:
	for {
		select {
		case qid := <-queuedCh:
			if qid != id1 {
				id2 = qid
				break readQueued
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("排队者未发 queued 帧")
		}
	}
	waitFor(func() bool { return len(control.active()) == 2 })
	if n := control.stop(id2); n != 1 {
		t.Fatalf("排队期 stop 应命中 1 个句柄, got %d", n)
	}
	select {
	case r := <-res2:
		if !r.IsError || !strings.Contains(r.Content, "并发排队中被终止") {
			t.Fatalf("排队被停应返回取消结果: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("排队被停后 Execute 未返回")
	}

	// 帧序列（#2）：恰好 [queued, interrupted]——无 started（从未起跑）。
	mu.Lock()
	task2 := make([]string, 0, 2)
	for _, p := range frames {
		if p["task_id"] == id2 {
			task2 = append(task2, fmt.Sprint(p["phase"]))
		}
	}
	mu.Unlock()
	if len(task2) != 2 || task2[0] != "queued" || task2[1] != "interrupted" {
		t.Fatalf("排队者帧序列 = %v, want [queued interrupted]", task2)
	}
	// journal：排队者不落任何 subagent 行。
	for _, line := range readJournalLines(t, m.journal.dir, "s-queued") {
		if line["kind"] == "subagent" {
			if id, _ := line["task_id"].(string); id == id2 {
				t.Fatalf("排队者不得落 journal subagent 行: %v", line)
			}
		}
	}

	// 收尾：停掉占槽者，#1 收敛（interrupted 路径）。
	control.stop("")
	select {
	case <-res1:
	case <-time.After(2 * time.Second):
		t.Fatalf("停止全部后占槽者未收敛")
	}
	_ = id1
}

// TestAgentCoreSubagentParallelContract（vm129 审计 2026-11-10）：模型可见契约
// 上的并行上限必须与运行时并发闸同源——写死「上限 4」而闸默认 2，多派的
// 子 agent 排队且排队期不可见。
func TestAgentCoreSubagentParallelContract(t *testing.T) {
	if got := agentCoreSubagentParallelLimit(nil); got != agentcore.MaxParallelToolCalls {
		t.Fatalf("无闸应回落内核上限 %d, got %d", agentcore.MaxParallelToolCalls, got)
	}
	if got := agentCoreSubagentParallelLimit(newAgentCoreSubagentControlWithLimit(2)); got != 2 {
		t.Fatalf("闸=2 时契约应为 2, got %d", got)
	}
	// 闸=0（测试路径/显式放开）回落内核上限，不报 0。
	if got := agentCoreSubagentParallelLimit(newAgentCoreSubagentControlWithLimit(0)); got != agentcore.MaxParallelToolCalls {
		t.Fatalf("无闸 control 应回落内核上限, got %d", got)
	}
	// 闸配 5-8（合法）也不许契约高估：内核并行工具批信号量恒 4
	//（loop.go executeParallelBatch），同回合实际并发恒 = min(4, 闸)。
	if got := agentCoreSubagentParallelLimit(newAgentCoreSubagentControlWithLimit(8)); got != agentcore.MaxParallelToolCalls {
		t.Fatalf("闸=8 时契约应为内核上限 %d（不许高估）, got %d", agentcore.MaxParallelToolCalls, got)
	}
	// SUB-12 设备级总闸:契约读 limit()(配置运行期可改);limit<=0 视为不设限回落
	// 内核上限;大于内核上限也不许高估。
	gated := newAgentCoreSubagentControlDeviceGated(newAgentCoreSubagentDeviceGate(), func() int { return 2 })
	if got := agentCoreSubagentParallelLimit(gated); got != 2 {
		t.Fatalf("设备闸 limit=2 时契约应为 2, got %d", got)
	}
	gated.limit = func() int { return 0 }
	if got := agentCoreSubagentParallelLimit(gated); got != agentcore.MaxParallelToolCalls {
		t.Fatalf("设备闸 limit=0 应回落内核上限, got %d", got)
	}
	gated.limit = func() int { return 99 }
	if got := agentCoreSubagentParallelLimit(gated); got != agentcore.MaxParallelToolCalls {
		t.Fatalf("设备闸 limit=99 时契约应为内核上限（不许高估）, got %d", got)
	}

	// 机制块：parallelLimit=2 → 「up to 2」；零值 router 回落内核上限。
	block := agentCoreSubagentMechanismSuffix(&agentCoreSubagentTaskRouter{
		parallelLimit: 2,
		types:         []string{"researcher"},
		descriptions:  map[string]string{"researcher": "调研"},
	})
	if !strings.Contains(block, "concurrently (up to 2); excess calls queue until a slot frees") {
		t.Fatalf("机制块并行上限未与闸同源: %q", block)
	}
	blockZero := agentCoreSubagentMechanismSuffix(&agentCoreSubagentTaskRouter{
		types:        []string{"researcher"},
		descriptions: map[string]string{"researcher": "调研"},
	})
	if !strings.Contains(blockZero, fmt.Sprintf("concurrently (up to %d)", agentcore.MaxParallelToolCalls)) {
		t.Fatalf("零值 router 应回落内核上限: %q", blockZero)
	}

	// router 工具描述：构造期从 control 取 cap，文本出现真实数字与排队提示。
	setTestAgentHome(t)
	writeSubagentDef(t, os.Getenv("HOME"), "researcher.md",
		"---\nname: researcher\ndescription: 调研任务\n---\n你是调研员。")
	mgr := newAgentAIManager()
	router := mgr.agentCoreSubagentTaskTool(agentAIRun{sessionID: "s", projectPath: "/tmp/p"},
		nil, nil, nil, nil, nil, nil, newAgentCoreSubagentControlWithLimit(2), nil)
	if router == nil {
		t.Fatal("router 不应为 nil")
	}
	desc := router.Description()
	if !strings.Contains(desc, "上限 2") || !strings.Contains(desc, "排队等待空位") {
		t.Fatalf("工具描述未与闸同源: %q", desc)
	}
}

// TestAgentCoreSubagentBuiltinResearcherWindowsHint（vm129 实测 2026-11-10）：
// 无 bash 的 Windows 机器上内置 researcher 白烧 4 发必败 Bash 探测（~67s），
// 内置定义必须带「先探测 shell / Bash 失败即切 PowerShell」的指引。
func TestAgentCoreSubagentBuiltinResearcherWindowsHint(t *testing.T) {
	body := agentCoreSubagentBuiltinDefs[0].Body
	for _, marker := range []string{"PowerShell", "不要反复重试 Bash"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("内置 researcher 缺 Windows 指引标记 %q: %q", marker, body)
		}
	}
	// 内置 Body 完整性：机制块只枚举 Name+Description（Body 只进子 run
	// system prompt），这里直接锁 Body 内容。
	if !strings.Contains(body, "输出结构化调研报告") {
		t.Fatalf("内置正文锚句缺失: %q", body)
	}
}

// fakeJournalTool 是 decorator 单测的最小内核工具：固定返回结果。
type fakeJournalTool struct{ res agentcore.ToolResult }

func (f *fakeJournalTool) Name() string        { return "Fake" }
func (f *fakeJournalTool) Description() string { return "decorator 单测假工具" }
func (f *fakeJournalTool) InputSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object"}
}
func (f *fakeJournalTool) Execute(context.Context, map[string]interface{}, *agentcore.ToolEnv) agentcore.ToolResult {
	return f.res
}

// 装饰器必须把失败工具的输出原文透传进 journal 回调（取证缺口 2026-11-15）；
// 成功调用 result 同样透传（journal 层只对 is_error 落键，透传无损）。
func TestAgentCoreJournalToolDecoratorPassesResult(t *testing.T) {
	var gotErr, gotOK string
	onCall := func(tool, summary string, isErr bool, result string) {
		if isErr {
			gotErr = result
		} else {
			gotOK = result
		}
	}
	d := &agentCoreJournalToolDecorator{inner: &fakeJournalTool{res: agentcore.ToolResult{Content: "grep: no such file", IsError: true}}, onCall: onCall}
	res := d.Execute(context.Background(), map[string]interface{}{}, nil)
	if !res.IsError || gotErr != "grep: no such file" {
		t.Fatalf("失败 result 未透传: got=%q res=%+v", gotErr, res)
	}

	d2 := &agentCoreJournalToolDecorator{inner: &fakeJournalTool{res: agentcore.ToolResult{Content: "ok text", IsError: false}}, onCall: onCall}
	_ = d2.Execute(context.Background(), map[string]interface{}{}, nil)
	if gotOK != "ok text" {
		t.Fatalf("成功 result 未透传: got=%q", gotOK)
	}
}
