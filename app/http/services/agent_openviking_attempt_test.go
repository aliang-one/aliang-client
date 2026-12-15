package services

// 两段式接线尝试、所有权、指纹与清理的文件级用例(批次 1 spec §5.1/§5.5、§8
// 「两段式尝试」「所有权」「指纹与轮换」「清理」)。全部用 t.TempDir 假家目录。

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// openVikingIsolated 全局态隔离:接线记录归零。目标端点(lastEndpoint)与
// byo_surface 都是进程级状态,上一条用例的残留会改变本条用例的归属判定。
func openVikingIsolated(t *testing.T) {
	t.Helper()
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
}

// setOpenVikingManaged 托管模式配置(平台默认端点)。
func setOpenVikingManaged(t *testing.T) {
	t.Helper()
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true)})
}

// setOpenVikingCard 卡片自带配置。
func setOpenVikingCard(t *testing.T, endpoint, apiKey string) {
	t.Helper()
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", Endpoint: endpoint, APIKey: apiKey})
}

// openVikingHarness 假依赖:哑凭据 + 可编程的 credential 端点 + 日志捕获。
type openVikingHarness struct {
	deps     openVikingWiringDeps
	mu       sync.Mutex
	infos    []string
	warns    []string
	fetches  int
	key      string
	endpoint string
	fetchErr error
	onFetch  func()
}

// newOpenVikingHarness 默认哑凭据(managed 用例显式注入),端点指向假签发方。
func newOpenVikingHarness(home string) *openVikingHarness {
	h := &openVikingHarness{key: "k1", endpoint: "https://minted.example/mcp"}
	h.deps = openVikingWiringDeps{
		forwardedAuth: func() string { return "Bearer dummy-token" },
		diskAuth:      func() string { return "" },
		deviceID:      func() string { return "dev-test" },
		fetchCredential: func(_ *config.Config, _, _ string) (string, string, error) {
			h.mu.Lock()
			h.fetches++
			h.mu.Unlock()
			if h.onFetch != nil {
				h.onFetch()
			}
			return h.key, h.endpoint, h.fetchErr
		},
		registryPath: aliangMCPRegistryPath,
		claudePath:   func(home string) string { return filepath.Join(home, ".claude.json") },
		info:         func(msg string) { h.mu.Lock(); h.infos = append(h.infos, msg); h.mu.Unlock() },
		warn:         func(msg string) { h.mu.Lock(); h.warns = append(h.warns, msg); h.mu.Unlock() },
		now:          time.Now,
	}
	return h
}

func (h *openVikingHarness) fetchCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fetches
}

func (h *openVikingHarness) infoContaining(sub string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.infos {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func (h *openVikingHarness) warnContaining(sub string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.warns {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

// errForCaller 测试助手:把尝试结论折算成旧式 error(failed / partial 才是错误)。
// 生产侧的 apply 已改为按结果分类返回 HTTP 状态(批次 1 Task 6),不再有这个
// 返回面,所以只留在测试里。
func (o openVikingAttemptOutcome) errForCaller() error {
	if o.Result == openVikingResultFailed || o.Result == openVikingResultPartial {
		return errors.New(o.Err)
	}
	return nil
}

// ensureOpenVikingOnceForTest 默认依赖下的单次接线(home 注入):failed / partial
// 返回原因,ok / byo / off 返回 nil。
func ensureOpenVikingOnceForTest(home string) error {
	out := openVikingAttempt(home, openVikingDefaultDeps(), false)
	if out.Superseded {
		return nil
	}
	return out.errForCaller()
}

// openVikingRegEntry 读假家目录注册表的 openviking 条目(nil=不存在)。
func openVikingRegEntry(t *testing.T, home string) *aliangMCPServerEntry {
	t.Helper()
	e, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), openVikingManagedServerName)
	if err != nil || !existed {
		return nil
	}
	return e
}

// openVikingClaudeBearerOf 读假家目录 claude.json 条目的 bearer(""=无条目或无头)。
func openVikingClaudeBearerOf(t *testing.T, home string) string {
	t.Helper()
	claude, err := readOpenVikingClaudeEntryAt(filepath.Join(home, ".claude.json"))
	if err != nil || claude == nil {
		return ""
	}
	return openVikingClaudeBearer(claude)
}

// blockClaudePath 把 claude 路径指到读不出的位置(父路径是普通文件 → ENOTDIR)。
// 不靠目录权限:root 无视权限,那样写的用例在容器里会假绿或假红。
func blockClaudePath(h *openVikingHarness, home string) {
	blocker := filepath.Join(home, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		panic(err)
	}
	h.deps.claudePath = func(home string) string { return filepath.Join(home, "blocker", ".claude.json") }
}

func restoreClaudePath(h *openVikingHarness) {
	h.deps.claudePath = func(home string) string { return filepath.Join(home, ".claude.json") }
}

func writeCodexConfigRaw(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// 两段式:锁、被取代、快速失败
// ---------------------------------------------------------------------------

// credential 调用在注册表锁外:用会阻塞的假端点断言尝试期间未持注册表锁。
func TestOpenVikingAttemptCredentialOutsideRegistryLock(t *testing.T) {
	openVikingIsolated(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"endpoint":"https://minted.example/mcp","api_key":"sk-1"}`))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(releaseFn) // Cleanup 按 LIFO 执行:先放行 handler,再关 server

	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, srv.URL)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	done := make(chan openVikingAttemptOutcome, 1)
	go func() { done <- openVikingAttempt(home, h.deps, false) }()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("credential 端点没有被调用")
	}
	if !aliangMCPRegistryMu.TryLock() {
		t.Fatal("credential 调用期间不得持注册表锁(自愈循环每次失败尝试会占锁约 10 秒)")
	}
	aliangMCPRegistryMu.Unlock()
	releaseFn()
	select {
	case out := <-done:
		if out.Result != openVikingResultOK {
			t.Fatalf("放行后尝试必须 ok: %+v", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("尝试没有结束")
	}
}

// 准备与落盘之间 OpenViking 配置段变化 → 放弃本次:不计结果、不打日志、不写
// 文件;无关配置段的变化(记忆开关 apply 换了 Config 指针)不算被取代。
func TestOpenVikingAttemptSupersededWhenOpenVikingConfigChanged(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.onFetch = func() {
		setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "x", Endpoint: "https://changed.example/mcp"})
	}
	out := openVikingAttempt(home, h.deps, false)
	if h.fetchCount() != 1 {
		t.Fatalf("第一段必须进入 fetchCredential: %d", h.fetchCount())
	}
	if !out.Superseded {
		t.Fatalf("配置段已变必须判被取代: %+v", out)
	}
	if _, err := os.Stat(aliangMCPRegistryPath(home)); !os.IsNotExist(err) {
		t.Fatalf("被取代的尝试不得写文件: %v", err)
	}
	if openVikingAttemptSeq.Load() != 0 || openVikingRecordLoad() != (openVikingWiringRecord{}) {
		t.Fatalf("被取代的尝试不计结果: seq=%d rec=%+v", openVikingAttemptSeq.Load(), openVikingRecordLoad())
	}
	if len(h.infos) != 0 || len(h.warns) != 0 {
		t.Fatalf("被取代的尝试不打日志: %v %v", h.infos, h.warns)
	}

	// 无关段变化:先切回托管态保证走 fetchCredential,在准备期间换 Config 指针 + 翻转记忆开关
	setOpenVikingManaged(t)
	h2 := newOpenVikingHarness(home)
	swapped := false
	h2.onFetch = func() {
		old := config.GetGlobalConfig()
		next := *old
		next.Customer = &config.CustomerConfig{
			OpenViking: &config.OpenVikingConfig{Enabled: boolPtr(true)},
			AgentCore:  &config.AgentCoreTuningConfig{MemoryEnabled: boolPtr(false)},
		}
		config.SetGlobalConfig(&next)
		swapped = true
	}
	out = openVikingAttempt(home, h2.deps, false)
	if h2.fetchCount() != 1 || !swapped {
		t.Fatalf("第二段必须真实触发 fetchCredential 与无关段换指针: fetches=%d swapped=%v", h2.fetchCount(), swapped)
	}
	if out.Superseded || out.Result != openVikingResultOK {
		t.Fatalf("无关配置段的变化不算被取代: %+v", out)
	}
}

// 慢网回归:fetchCredential 阻塞期间用户切换配置(关闭或改 BYO)并 apply 成功,
// 随后旧尝试 fetchErr 非空返回 → 必须判 Superseded,不得覆写已有记录或递增序号。
func TestOpenVikingAttemptPrepareErrorSupersededDoesNotPolluteRecord(t *testing.T) {
	t.Run("切为关闭并完成清理后过期失败不污染已关闭记录", func(t *testing.T) {
		openVikingIsolated(t)
		home := t.TempDir()
		setOpenVikingManaged(t)
		h := newOpenVikingHarness(home)
		h.fetchErr = errors.New("credential timeout")
		h.onFetch = func() {
			setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
			offOut := openVikingAttempt(home, openVikingDefaultDeps(), false)
			if offOut.Result != openVikingResultOff {
				t.Fatalf("前置:切换关闭并清理必须 off: %+v", offOut)
			}
		}
		out := openVikingAttempt(home, h.deps, false)
		if !out.Superseded {
			t.Fatalf("准备期间配置已变且 fetchErr 非空必须判被取代: %+v", out)
		}
		if openVikingAttemptSeq.Load() != 1 {
			t.Fatalf("被取代的准备失败不得递增序号: got %d", openVikingAttemptSeq.Load())
		}
		rec := openVikingRecordLoad()
		if rec.result != openVikingResultOff || rec.lastError != "" || rec.byoSurface != "" {
			t.Fatalf("被取代的准备失败不得污染已关闭记录: %+v", rec)
		}
		st := openVikingBuildStatus(home)
		if st.Enabled || st.LastError != "" || st.WiringState != openVikingWiringOff {
			t.Fatalf("已关闭卡片不得被过期错误染红: %+v", st)
		}
	})

	t.Run("切为卡片自带并完成接线后过期失败不清空 byo_surface", func(t *testing.T) {
		openVikingIsolated(t)
		home := t.TempDir()
		writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
		setOpenVikingManaged(t)
		h := newOpenVikingHarness(home)
		h.fetchErr = errors.New("credential timeout")
		h.onFetch = func() {
			setOpenVikingCard(t, "https://card.example/mcp", "ck")
			byoOut := openVikingAttempt(home, openVikingDefaultDeps(), false)
			if byoOut.Result != openVikingResultOK || byoOut.ByoSurface != openVikingBYOClaude {
				t.Fatalf("前置:卡片自带接线必须 ok 且带 claude 提示: %+v", byoOut)
			}
		}
		out := openVikingAttempt(home, h.deps, false)
		if !out.Superseded {
			t.Fatalf("准备期间配置已变且 fetchErr 非空必须判被取代: %+v", out)
		}
		if openVikingAttemptSeq.Load() != 1 {
			t.Fatalf("被取代的准备失败不得递增序号: got %d", openVikingAttemptSeq.Load())
		}
		rec := openVikingRecordLoad()
		if rec.result != openVikingResultOK || rec.byoSurface != openVikingBYOClaude || rec.lastError != "" {
			t.Fatalf("被取代的准备失败不得覆写卡片自带态记录: %+v", rec)
		}
	})
}

// 两个凭据来源都为空时不发请求直接失败;agent 家目录不可得同样记失败。
func TestOpenVikingAttemptFastFailWithoutCredentialsOrHome(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.deps.forwardedAuth = func() string { return "" }
	h.deps.diskAuth = func() string { return "" }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "managed 铸 key 未就绪:未登录") {
		t.Fatalf("无凭据必须以未登录记失败: %+v", out)
	}
	if h.fetchCount() != 0 {
		t.Fatalf("无凭据不得发请求: %d", h.fetchCount())
	}
	if rec := openVikingRecordLoad(); rec.result != openVikingResultFailed || rec.lastError == "" {
		t.Fatalf("准备失败必须入记录: %+v", rec)
	}

	h2 := newOpenVikingHarness(home)
	out = openVikingAttempt("", h2.deps, false)
	if out.Result != openVikingResultFailed || out.Err != "agent home unavailable" {
		t.Fatalf("家目录不可得必须记失败: %+v", out)
	}
	if h2.fetchCount() != 0 {
		t.Fatalf("家目录不可得不得发请求: %d", h2.fetchCount())
	}
}

// 落盘段写注册表失败 → failed,没有文件被改动(读得到、写不进:注册表条目数到上限)。
func TestOpenVikingAttemptRegistryWriteFailureIsFailed(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	for i := 0; i < aliangMCPServerMaxCount; i++ {
		name := fmt.Sprintf("srv-%02d", i)
		if err := upsertAliangMCPServerForTest(home, name, aliangMCPServerEntry{Command: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "写 MCP 注册表失败") {
		t.Fatalf("写注册表失败必须 failed: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("写注册表失败后不得继续写 claude.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("写注册表失败后不得继续写 codex 块: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 所有权判定阶段读不到 claude 条目:模式 × reg 矩阵
// ---------------------------------------------------------------------------

func TestOpenVikingAttemptClaudeUnreadableMatrix(t *testing.T) {
	seedReg := func(t *testing.T, home string, e aliangMCPServerEntry) {
		t.Helper()
		if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, e); err != nil {
			t.Fatal(err)
		}
	}
	oursReg := func() aliangMCPServerEntry {
		return aliangMCPServerEntry{
			Type: "http", URL: "https://minted.example/mcp", ManagedBy: openVikingManagedBy,
			Headers: map[string]string{"Authorization": "Bearer k0"},
		}
	}
	foreignReg := func() aliangMCPServerEntry {
		return aliangMCPServerEntry{Type: "http", URL: "https://mine.example/mcp"}
	}
	cases := []struct {
		name      string
		setup     func(t *testing.T, home string, h *openVikingHarness)
		takeOver  bool
		wantRes   openVikingAttemptResult
		wantReg   string // ""=注册表不得存在;"k2"=必须是新 key
		wantBYO   string
		wantClaud string // 期望 Err 含该子串
	}{
		{"托管/非接管/reg 不存在 → 不写任何文件、记失败", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
		}, false, openVikingResultFailed, "", "", "未写入任何文件"},
		{"托管/非接管/reg 外来 → 记 byo", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
			seedReg(t, home, foreignReg())
		}, false, openVikingResultBYO, "mine", openVikingBYORegistry, ""},
		{"托管/非接管/reg 是本平台 → 注册表照写(新 key)、claude 记部分完成、byo_surface 为空", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
			seedReg(t, home, oursReg())
		}, false, openVikingResultPartial, "k2", "", "claude 条目未能处理"},
		{"卡片自带 → 注册表照写、claude 记部分完成", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingCard(t, "https://card.example/mcp", "ck")
		}, false, openVikingResultPartial, "ck", "", "claude 条目未能处理"},
		{"接管 → 注册表照写、claude 记部分完成", func(t *testing.T, home string, h *openVikingHarness) {
			setOpenVikingManaged(t)
		}, true, openVikingResultPartial, "k2", "", "claude 条目未能处理"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			openVikingIsolated(t)
			home := t.TempDir()
			h := newOpenVikingHarness(home)
			h.key = "k2"
			tc.setup(t, home, h)
			blockClaudePath(h, home)
			out := openVikingAttempt(home, h.deps, tc.takeOver)
			if out.Result != tc.wantRes || out.ByoSurface != tc.wantBYO {
				t.Fatalf("结果不符: %+v (want %s/%q)", out, tc.wantRes, tc.wantBYO)
			}
			if tc.wantClaud != "" && !strings.Contains(out.Err, tc.wantClaud) {
				t.Fatalf("原因应含 %q: %q", tc.wantClaud, out.Err)
			}
			reg := openVikingRegEntry(t, home)
			switch tc.wantReg {
			case "":
				if reg != nil {
					t.Fatalf("不得写注册表: %+v", reg)
				}
				if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
					t.Fatalf("不得写 codex 块: %v", err)
				}
			case "k2", "ck":
				if reg == nil || openVikingRegBearer(reg) != "Bearer "+tc.wantReg || reg.ManagedBy != openVikingManagedBy {
					t.Fatalf("注册表必须已按新 key 写入: %+v", reg)
				}
			default:
				if reg == nil || reg.URL != "https://mine.example/mcp" {
					t.Fatalf("外来注册表条目必须原样保留: %+v", reg)
				}
			}
			if tc.wantRes == openVikingResultFailed && out.Err != "" {
				if rec := openVikingRecordLoad(); rec.lastError != out.Err {
					t.Fatalf("失败原因必须入记录: %+v", rec)
				}
			}
		})
	}
}

// claude.json 不可解析与读不到同款:托管非接管且 reg 不存在 → 不写任何文件。
func TestOpenVikingAttemptClaudeUnparseableIsFailed(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":`)
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "未写入任何文件") {
		t.Fatalf("claude.json 不可解析且 reg 不存在必须 failed: %+v", out)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("不得写注册表")
	}
}

// ---------------------------------------------------------------------------
// 注册表已处理之后的失败:不回滚注册表,记部分完成,codex 照常同步
// ---------------------------------------------------------------------------

// claude 条目写失败:注册表已落新 key 与归属标记,codex 块照常同步,结果 partial。
func TestOpenVikingAttemptClaudeWriteFailurePartialNoRollback(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error {
		return errors.New("disk full")
	}
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial || !strings.Contains(out.Err, "claude 条目写入失败(disk full)") {
		t.Fatalf("claude 写失败必须 partial 并带原因: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || openVikingRegBearer(reg) != "Bearer k1" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("claude 写失败不得回滚注册表: %+v", reg)
	}
	codexRaw, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil || !strings.Contains(string(codexRaw), "aliang-mcp-openviking") {
		t.Fatalf("claude 写失败后 codex 块照常同步: %v %s", err, codexRaw)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("写失败的 claude.json 不得出现: %v", err)
	}
}

// codex 块同步失败:注册表与 claude 已写,不回滚,结果 partial 带原因。
func TestOpenVikingAttemptCodexFailurePartialNoRollback(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeCodexConfigRaw(t, home, "[mcp_servers.\"aliang-mcp-openviking\"]\ncommand = \"old\"\n") // 非规范表头 → 同步器拒写
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial || !strings.Contains(out.Err, "codex 块同步失败") {
		t.Fatalf("codex 失败必须 partial 并带原因: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || openVikingRegBearer(reg) != "Bearer k1" {
		t.Fatalf("codex 失败不得回滚注册表: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("codex 失败不得回滚 claude 条目: %q", got)
	}
}

// ---------------------------------------------------------------------------
// 指纹维护
// ---------------------------------------------------------------------------

// 首次创建 claude 条目后指纹即等于所写 key 的哈希;换 key 时 claude 更新、指纹跟进。
func TestOpenVikingFingerprintFirstCreateAndRotation(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("首次接线必须 ok: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("首次创建 claude 条目后指纹必须等于所写 key 的哈希: %+v", reg)
	}
	h.key = "k2"
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("换 key 必须 ok: %+v", out)
	}
	reg = openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || openVikingClaudeBearerOf(t, home) != "Bearer k2" {
		t.Fatalf("key 轮换后注册表与 claude 都必须是新 key")
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k2") {
		t.Fatalf("claude 写成功后指纹必须推进: %s", reg.ClaudeKeySha256)
	}
	// 稳态幂等:指纹已等于期望值时不再触发第二次 advanceFingerprint 读写
	advanceCalls := 0
	h.deps.advanceFingerprintFn = func(regPath, fp string) error {
		advanceCalls++
		return openVikingAdvanceFingerprint(regPath, fp)
	}
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("稳态重试必须 ok: %+v", out)
	}
	if advanceCalls != 0 {
		t.Fatalf("稳态指纹已对齐时不得重复调用 advanceFingerprint: %d", advanceCalls)
	}
}

// 换 key 时写注册表不推进指纹,claude 写成功后才推进:claude 写失败一次 → 注册表
// 已是新 key、指纹仍是旧 key 的哈希、claude 还是旧 key → 恢复后的下次尝试 ② 成立
// 并改写 claude。
func TestOpenVikingFingerprintNotAdvancedWhenClaudeWriteFails(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	h.key = "k2"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial {
		t.Fatalf("claude 写失败必须 partial: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("写注册表不推进指纹: reg=%+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("claude 应仍是旧 key: %q", got)
	}
	h.deps.writeClaudeEntryFn = nil
	out = openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("恢复后 ② 成立应改写 claude 并转 ok: %+v", out)
	}
	reg = openVikingRegEntry(t, home)
	if openVikingClaudeBearerOf(t, home) != "Bearer k2" || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k2") {
		t.Fatalf("恢复后 claude 必须改写、指纹必须推进: claude=%q reg=%+v", openVikingClaudeBearerOf(t, home), reg)
	}
}

// 推进指纹的第二次小写失败 → partial;下一次尝试 ① 成立,把指纹补正后转 ok;
// 之后再换 key 加 claude 写失败一次,仍能改写 claude(陈旧指纹已被纠正)。
func TestOpenVikingFingerprintAdvanceFailureThenCorrected(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	h.key = "k2"
	h.deps.advanceFingerprintFn = func(string, string) error { return errors.New("registry locked") }
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial || !strings.Contains(out.Err, "指纹推进失败(registry locked)") {
		t.Fatalf("推进失败必须 partial 并带原因: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || openVikingClaudeBearerOf(t, home) != "Bearer k2" {
		t.Fatalf("推进失败不回滚 claude 与注册表: reg=%+v", reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("推进失败后指纹仍是旧值(陈旧指纹): %s", reg.ClaudeKeySha256)
	}
	h.deps.advanceFingerprintFn = nil
	if out = openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("陈旧指纹纠正后必须 ok: %+v", out)
	}
	reg = openVikingRegEntry(t, home)
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k2") {
		t.Fatalf("① 成立时指纹必须被对齐: %s", reg.ClaudeKeySha256)
	}
	// 再换 k3,claude 写失败一次:② 靠刚纠正的指纹认出 claude 条目
	h.key = "k3"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out = openVikingAttempt(home, h.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("claude 写失败必须 partial: %+v", out)
	}
	h.deps.writeClaudeEntryFn = nil
	if out = openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("仍能改写 claude: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k3" {
		t.Fatalf("claude 必须改写到 k3: %q", got)
	}
}

// 归属未确认时保留指纹:换 key 时 claude.json 不可读 → 注册表换新 key 且指纹
// 仍是旧 key 的哈希 → 恢复可读后的下次尝试 ② 成立并改写 claude。
func TestOpenVikingFingerprintPreservedWhenClaudeUnconfirmed(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	h.key = "k2"
	blockClaudePath(h, home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultPartial {
		t.Fatalf("claude 不可读必须 partial: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer k2" || reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("归属未确认时注册表换新 key 且指纹保留现值: %+v", reg)
	}
	restoreClaudePath(h)
	out = openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || openVikingClaudeBearerOf(t, home) != "Bearer k2" {
		t.Fatalf("恢复可读后 ② 成立并改写 claude: %+v claude=%q", out, openVikingClaudeBearerOf(t, home))
	}
}

// 跨重启的轮换自愈:claude 条目由上一进程写入 + 换 key + claude 写失败一次 →
// 模拟重启后的下次尝试仍改写 claude,随后关闭态清理能删除(①)。
func TestOpenVikingRotationSurvivesRestart(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:上一进程接线必须 ok: %+v", out)
	}
	// 模拟重启:进程内存归零,磁盘文件还在
	openVikingResetWiringStateForTest()
	h = newOpenVikingHarness(home)
	h.key = "k2"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("重启后换 key + claude 写失败必须 partial: %+v", out)
	}
	h.deps.writeClaudeEntryFn = nil
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("重启后的下次尝试仍须改写 claude: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k2" {
		t.Fatalf("claude 必须改写到 k2: %q", got)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOff {
		t.Fatalf("关闭清理必须 off: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "" {
		t.Fatalf("关闭态清理必须能删除 claude 条目: %q", got)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("关闭态清理必须删除注册表条目")
	}
}

// 接管:改写用户自有的 claude 条目后同样推进指纹,byo_surface 清空。
func TestOpenVikingTakeOverAdvancesFingerprint(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("前置:非接管应落 BYO(claude): %+v", out)
	}
	if h.infoContaining("已按接管意图") {
		t.Fatal("普通尝试不得打接管日志")
	}
	out := openVikingAttempt(home, h.deps, true)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("接管必须 ok 且清空 byo_surface: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" || openVikingRegBearer(reg) != "Bearer k1" {
		t.Fatalf("接管必须三处改写: claude=%q reg=%+v", got, reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("接管改写后指纹必须推进: %s", reg.ClaudeKeySha256)
	}
	if !h.infoContaining("已按接管意图") {
		t.Fatalf("接管必须留痕: %v", h.infos)
	}
	if rec := openVikingRecordLoad(); rec.byoSurface != "" {
		t.Fatalf("接管后记录的 byo_surface 必须为空: %+v", rec)
	}
}

// ---------------------------------------------------------------------------
// 所有权(托管态)
// ---------------------------------------------------------------------------

// 默认托管态下的自建用户不被劫持:只在 ~/.claude.json 配了 OpenViking、注册表
// 无条目 → byo_surface=claude 且三处都不动。
func TestOpenVikingManagedClaudeOnlySelfHostedIsBYO(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("只在 claude.json 自建 → BYO(claude): %+v", out)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("注册表不得被接管")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("codex 块不得落: %v", err)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("claude 条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
	if rec := openVikingRecordLoad(); rec.lastError != "" || rec.lastOKAt != "" || rec.lastAttemptAt == "" {
		t.Fatalf("BYO 命中不算失败:更新 last_attempt_at、清空 last_error、不更新 last_ok_at: %+v", rec)
	}
}

// 存量设备形态(注册表平台形态无标记 + claude 手工 key):claude 不动,注册表与
// codex 照写并补归属标记(打 Info),结果 ok 带提示态;key 轮换后注册表跟随刷新。
func TestOpenVikingManagedLegacyDeviceKeepsClaudeRewritesRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://my.example/mcp","headers":{"Authorization":"Bearer handwritten"}}}}`)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp",
		Headers: map[string]string{"Authorization": "Bearer old-platform-key"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("存量设备形态应 ok 并带提示态: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || openVikingRegBearer(reg) != "Bearer k1" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("注册表必须照写并补标记: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer handwritten" {
		t.Fatalf("claude 手工条目不得改写: %q", got)
	}
	if reg.ClaudeKeySha256 != "" {
		t.Fatalf("claude 归属未确认时指纹保持现值(此处原本为空): %q", reg.ClaudeKeySha256)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatalf("codex 块必须照写: %v", err)
	}
	if !h.infoContaining("无归属标记") {
		t.Fatalf("存量条目补标记必须打 Info: %v", h.infos)
	}
	// key 轮换:注册表跟随刷新,claude 仍不动
	h.key = "k2"
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("轮换必须 ok: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); openVikingRegBearer(reg) != "Bearer k2" {
		t.Fatalf("轮换后注册表必须是新 key: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer handwritten" {
		t.Fatalf("轮换不得改写 claude 手工条目: %q", got)
	}
}

// 注册表外来条目(http 指向别处 / stdio 形态)→ BYO(registry),三处都不写。
func TestOpenVikingManagedForeignRegistryIsBYORegistry(t *testing.T) {
	for name, reg := range map[string]aliangMCPServerEntry{
		"http 指向别处": {Type: "http", URL: "https://mine.example/mcp", Headers: map[string]string{"Authorization": "Bearer mine"}},
		"stdio 形态":  {Command: "npx", Args: []string{"-y", "my-ov"}},
	} {
		t.Run(name, func(t *testing.T) {
			openVikingIsolated(t)
			home := t.TempDir()
			if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, reg); err != nil {
				t.Fatal(err)
			}
			before := readRegistryServerRaw(t, home, openVikingManagedServerName)
			setOpenVikingManaged(t)
			h := newOpenVikingHarness(home)
			out := openVikingAttempt(home, h.deps, false)
			if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYORegistry {
				t.Fatalf("外来注册表条目 → BYO(registry): %+v", out)
			}
			after := readRegistryServerRaw(t, home, openVikingManagedServerName)
			if fmt.Sprint(before) != fmt.Sprint(after) {
				t.Fatalf("外来条目必须原样保留:\nbefore=%v\nafter=%v", before, after)
			}
			if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
				t.Fatalf("BYO(registry) 不得写 claude.json: %v", err)
			}
		})
	}
}

// 恢复一条被用户在 MCP 注册表页停用的条目(启停后标记丢失,但 URL 仍是平台入口)
// → 按真值恢复并打 Warn。
func TestOpenVikingRestoresDisabledRegistryEntryWithWarn(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	disabled := false
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp", Enabled: &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("停用的平台条目必须恢复: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || !reg.enabled() || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("条目必须恢复启用并补标记: %+v", reg)
	}
	if !h.warnContaining("已被停用") {
		t.Fatalf("恢复被停用的条目必须打 Warn: %v", h.warns)
	}
}

// spec §5.5 两台手工接线 Windows 设备形态:注册表无归属标记但指向平台入口,
// 且与 ~/.claude.json 持有同一把手工 key → 三处改写为平台托管 key、推进指纹并打
// 「已接管手工条目」Info。
func TestOpenVikingManagedAdoptsLegacySharedManualKeyWithInfo(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://minted.example/mcp","headers":{"Authorization":"Bearer manual-shared"}}}}`)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp",
		Headers: map[string]string{"Authorization": "Bearer manual-shared"},
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("手工同 key 存量设备应 ok 且无 BYO 提示: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.ManagedBy != openVikingManagedBy || openVikingRegBearer(reg) != "Bearer k1" {
		t.Fatalf("注册表必须改写为托管 key 并补归属标记: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("claude 条目必须一并改写为托管 key: %q", got)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer k1") {
		t.Fatalf("改写后指纹必须推进: %s", reg.ClaudeKeySha256)
	}
	if !h.infoContaining("已接管手工条目") {
		t.Fatalf("接管手工同 key 条目必须打 Info 留痕: %v", h.infos)
	}
}

// 凭据端点返回的 api_key / endpoint 带首尾空白时须统一 TrimSpace,确保注册表、
// claude.json 与指纹 ② 哈希完全一致(跨 key 轮换 + claude 写失败仍能认出)。
func TestOpenVikingManagedTrimsCredentialWhitespace(t *testing.T) {
	openVikingIsolated(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"endpoint":"  https://ov-trimmed.example/mcp \n","api_key":"  sk-trimmed \n"}`))
	}))
	defer srv.Close()

	home := t.TempDir()
	setOpenVikingManagedWithAgentServer(t, srv.URL)
	h := newOpenVikingHarness(home)
	h.deps.fetchCredential = fetchOpenVikingCredential
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("首次接线必须 ok: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.URL != "https://ov-trimmed.example/mcp" || openVikingRegBearer(reg) != "Bearer sk-trimmed" {
		t.Fatalf("endpoint 与 api_key 必须已 trim: %+v", reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer sk-trimmed") {
		t.Fatalf("指纹必须与 trim 后的 Bearer 哈希一致: %s", reg.ClaudeKeySha256)
	}
	// 随后换新 key 且 claude 写失败一次,再恢复:② 路指纹必须仍能认出 claude 条目
	h2 := newOpenVikingHarness(home)
	h2.endpoint = "  https://ov-trimmed.example/mcp  "
	h2.key = "  sk-next  "
	h2.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out := openVikingAttempt(home, h2.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("claude 写失败必须 partial: %+v", out)
	}
	h2.deps.writeClaudeEntryFn = nil
	if out := openVikingAttempt(home, h2.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("恢复后 ② 路指纹必须认出并改写 claude: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer sk-next" {
		t.Fatalf("claude 必须改写为 trim 后的新 key: %q", got)
	}
}

// ---------------------------------------------------------------------------
// 所有权(卡片自带态)
// ---------------------------------------------------------------------------

// claude 与期望相同 → 幂等(claude.json 字节不变)且注册表照写。
func TestOpenVikingCardBYOSameClaudeIdempotent(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	writeOpenVikingClaudeRaw(t, home, "{\n  \"mcpServers\": {\n    \"openviking\": {\n      \"type\": \"http\",\n      \"url\": \"https://card.example/mcp\",\n      \"headers\": {\n        \"Authorization\": \"Bearer ck\"\n      }\n    }\n  }\n}")
	before := readOpenVikingClaudeRaw(t, home)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("claude 与卡片相同必须幂等: %+v", out)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != before {
		t.Fatalf("claude.json 必须逐字节不变:\nbefore=%s\ngot=%s", before, got)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || openVikingRegBearer(reg) != "Bearer ck" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("注册表必须照写: %+v", reg)
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer ck") {
		t.Fatalf("与期望逐字节相同 = 归属已确认,指纹对齐: %q", reg.ClaudeKeySha256)
	}
}

// claude 用户自有且与卡片不一致 → 不动并置提示(不算失败),注册表照写。
func TestOpenVikingCardBYOUserClaudeKeptWithHint(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	foreign := `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`
	writeOpenVikingClaudeRaw(t, home, foreign)
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("用户自有 claude 不算失败,接线继续: %+v", out)
	}
	if got := readOpenVikingClaudeRaw(t, home); got != foreign {
		t.Fatalf("用户自有 claude 条目必须原样保留:\nwant=%s\ngot=%s", foreign, got)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || openVikingRegBearer(reg) != "Bearer ck" {
		t.Fatalf("注册表必须照写: %+v", reg)
	}
}

// 卡片换 key → 注册表跟随卡片;claude 是本平台的(①)时一并改写。
func TestOpenVikingCardBYOKeyRotationUpdatesRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://card.example/mcp", "ck1")
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	setOpenVikingCard(t, "https://card.example/mcp", "ck2")
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("卡片换 key 必须 ok: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if openVikingRegBearer(reg) != "Bearer ck2" || openVikingClaudeBearerOf(t, home) != "Bearer ck2" {
		t.Fatalf("卡片换 key 后注册表跟随、本平台的 claude 条目一并改写: reg=%+v claude=%q", reg, openVikingClaudeBearerOf(t, home))
	}
	if reg.ClaudeKeySha256 != openVikingSHA256Hex("Bearer ck2") {
		t.Fatalf("指纹必须推进: %s", reg.ClaudeKeySha256)
	}
}

// 卡片自带切回托管:注册表条目带标记 → oursReg → 按托管真值改写为平台入口;
// claude 条目若是用户自有则留提示。
func TestOpenVikingCardBYOToManagedRewritesRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:卡片自带接线必须 ok: %+v", out)
	}
	setOpenVikingManaged(t)
	h.key = "platform-key"
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK || out.ByoSurface != openVikingBYOClaude {
		t.Fatalf("切回托管必须 ok(claude 用户自有留提示): %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.URL != "https://minted.example/mcp" || openVikingRegBearer(reg) != "Bearer platform-key" {
		t.Fatalf("切回托管后注册表必须改写为平台入口与托管 key: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer mine" {
		t.Fatalf("用户自有 claude 条目留提示不改写: %q", got)
	}
}

// 启停后标记丢失(MCP 页的启停会清零 managed_by)再切回托管:URL 不是平台入口
// → BYO(registry),卡片琥珀「未接管」;点一次接管即恢复。
func TestOpenVikingMarkerLostThenManagedIsBYORegistryUntilTakeOver(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	if err := ensureOpenVikingOnceForTest(home); err != nil {
		t.Fatal(err)
	}
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	disabled := false
	// MCP 页启停:原始条目回传 + enabled=false → managed_by 被清零
	if res := (&AgentService{}).UpsertAliangMCPServer(openVikingManagedServerName, AliangMCPServerRequest{
		Type: "http", URL: "https://card.example/mcp", Headers: map[string]string{"Authorization": "Bearer ck"}, Enabled: &disabled,
	}); res.RegistryErr != "" {
		t.Fatalf("模拟 MCP 页启停失败: %s", res.RegistryErr)
	}
	if res := (&AgentService{}).UpsertAliangMCPServer(openVikingManagedServerName, AliangMCPServerRequest{
		Type: "http", URL: "https://card.example/mcp", Headers: map[string]string{"Authorization": "Bearer ck"},
	}); res.RegistryErr != "" {
		t.Fatalf("模拟 MCP 页启用失败: %s", res.RegistryErr)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || reg.ManagedBy != "" {
		t.Fatalf("前置:启停后标记应已丢失: %+v", reg)
	}

	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	h.key = "platform-key"
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYORegistry {
		t.Fatalf("标记丢失后切回托管 → BYO(registry): %+v", out)
	}
	if reg := openVikingRegEntry(t, home); openVikingRegBearer(reg) != "Bearer ck" {
		t.Fatalf("BYO(registry) 不得改写注册表: %+v", reg)
	}
	out = openVikingAttempt(home, h.deps, true)
	if out.Result != openVikingResultOK || out.ByoSurface != "" {
		t.Fatalf("接管后恢复: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); reg.URL != "https://minted.example/mcp" || reg.ManagedBy != openVikingManagedBy {
		t.Fatalf("接管必须按托管真值改写并补标记: %+v", reg)
	}
}

// BYO(registry) 的说明日志只记 host:用户自建入口的 key 可能就在 URL 的查询串
// 里,整条 URL 落日志等于落密钥。
func TestOpenVikingBYORegistryLogOmitsURLPathAndQuery(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
	const secret = "sk-user-secret-9f3a"
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp/nested?api_key=" + secret,
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultBYO || out.ByoSurface != openVikingBYORegistry {
		t.Fatalf("应落 BYO(registry): %+v", out)
	}
	if h.infoContaining(secret) || h.warnContaining(secret) || h.infoContaining("/mcp/nested") {
		t.Fatalf("自带入口的 URL 可能带 key,路径与查询串不得落日志: infos=%v warns=%v", h.infos, h.warns)
	}
	if !h.infoContaining("host=mine.example") {
		t.Fatalf("应有一条只记 host 的说明: %v", h.infos)
	}
}

// openVikingLogHost 的边界:解析不出或没有 host 记 <invalid>,不带出原串。
func TestOpenVikingLogHost(t *testing.T) {
	cases := map[string]string{
		"https://ov.example.com/mcp?api_key=sk-1": "ov.example.com",
		"http://127.0.0.1:56433/mcp":              "127.0.0.1:56433",
		"  https://a.example/x  ":                 "a.example",
		"":                                        "<invalid>",
		"://bad-path?api_key=sk-1":                "<invalid>",
		"api_key=sk-1":                            "<invalid>",
	}
	for in, want := range cases {
		if got := openVikingLogHost(in); got != want {
			t.Fatalf("openVikingLogHost(%q) = %q, want %q", in, got, want)
		}
	}
}

// 卡片自带覆盖无标记的外来条目时打 Info。
func TestOpenVikingCardBYOOverwritesForeignRegistryWithInfo(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingCard(t, "https://card.example/mcp", "ck")
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOK {
		t.Fatalf("卡片自带必须无条件写: %+v", out)
	}
	reg := openVikingRegEntry(t, home)
	if reg == nil || reg.URL != "https://card.example/mcp" {
		t.Fatalf("注册表必须跟随卡片真值: %+v", reg)
	}
	if !h.infoContaining("覆盖注册表既有条目") {
		t.Fatalf("覆盖无标记的外来条目必须打 Info: %v", h.infos)
	}
}

// ---------------------------------------------------------------------------
// 关闭态清理
// ---------------------------------------------------------------------------

// 先 claude 后注册表:claude 停在旧 key(只有指纹能证明归属)时仍能被删——若先删
// 注册表,指纹随之丢失,claude 就删不掉了。①② 两路各一例。
func TestOpenVikingCleanupClaudeBeforeRegistry(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOK {
		t.Fatalf("前置:首次接线必须 ok: %+v", out)
	}
	// 制造「注册表已换 k2、claude 还停在 k1」:只有 ② 能证明 claude 是本平台的
	h.key = "k2"
	h.deps.writeClaudeEntryFn = func(string, map[string]interface{}) error { return errors.New("disk full") }
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultPartial {
		t.Fatalf("前置:换 key + claude 写失败必须 partial: %+v", out)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h.deps.writeClaudeEntryFn = nil
	if out := openVikingAttempt(home, h.deps, false); out.Result != openVikingResultOff {
		t.Fatalf("清理必须 off: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "" {
		t.Fatalf("② 成立的 claude 条目必须被删(先 claude 后注册表): %q", got)
	}
	if openVikingRegEntry(t, home) != nil {
		t.Fatal("oursReg 的注册表条目必须被删")
	}
}

// 只删 oursReg 的注册表条目;外来注册表条目与外来 claude 条目保留并有 Warn 日志。
func TestOpenVikingCleanupKeepsForeignSurfacesWithLogs(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOff {
		t.Fatalf("外来条目保留不算失败: %+v", out)
	}
	if reg := openVikingRegEntry(t, home); reg == nil || reg.URL != "https://mine.example/mcp" {
		t.Fatalf("外来注册表条目必须保留: %+v", reg)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer mine" {
		t.Fatalf("外来 claude 条目必须保留: %q", got)
	}
	if !h.warnContaining("非平台接线,已保留") || !h.warnContaining("非本平台写入,已保留") {
		t.Fatalf("保留外来条目必须有 Warn: %v", h.warns)
	}
}

// 注册表条目缺失(指纹随之丢失)而 claude.json 留着本平台写的条目:归属无法证明,
// 保留并 Warn(已知局限,如实可见)。
func TestOpenVikingCleanupRegistryMissingKeepsClaude(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	writeOpenVikingClaudeRaw(t, home, `{"mcpServers":{"openviking":{"type":"http","url":"https://minted.example/mcp","headers":{"Authorization":"Bearer k1"}}}}`)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOff {
		t.Fatalf("清理必须 off: %+v", out)
	}
	if got := openVikingClaudeBearerOf(t, home); got != "Bearer k1" {
		t.Fatalf("注册表条目缺失时归属无法证明,claude 条目保留: %q", got)
	}
	if !h.warnContaining("非本平台写入,已保留") {
		t.Fatalf("保留必须有 Warn: %v", h.warns)
	}
}

// 清除 byo_surface;清理出错时 last_error 非空、清理成功时清空。
func TestOpenVikingCleanupClearsBYOAndReportsErrors(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	setOpenVikingManaged(t)
	h := newOpenVikingHarness(home)
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYOClaude, "", time.Now())
	writeCodexConfigRaw(t, home, "[mcp_servers.\"aliang-mcp-openviking\"]\ncommand = \"old\"\n") // 非规范表头 → codex 同步失败
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "清理未完成") {
		t.Fatalf("清理出错必须 failed: %+v", out)
	}
	rec := openVikingRecordLoad()
	if rec.lastError == "" {
		t.Fatalf("清理出错时 last_error 必须非空: %+v", rec)
	}
	// 修好 codex 配置后重试:幂等清理补齐 → off,last_error 清空,byo_surface 清空
	if err := os.Remove(filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatal(err)
	}
	out = openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultOff {
		t.Fatalf("修好后重试必须 off: %+v", out)
	}
	rec = openVikingRecordLoad()
	if rec.lastError != "" || rec.byoSurface != "" || rec.result != openVikingResultOff {
		t.Fatalf("清理成功后 last_error 与 byo_surface 必须清空: %+v", rec)
	}
}

// 损坏的 mcp.json 触发关闭清理:必须返回失败,且不得调用 codex 同步误删
// ~/.codex/config.toml 中用户其它 [mcp_servers.aliang-mcp-*] 托管块;同时 claude
// 保留日志须如实说明注册表不可读,不误报「非本平台写入」。
func TestOpenVikingCleanupCorruptRegistryKeepsOtherCodexBlocks(t *testing.T) {
	openVikingIsolated(t)
	home := t.TempDir()
	codexBefore := strings.Join([]string{
		"[mcp_servers.user_own]",
		`command = "npx"`,
		"",
		"[mcp_servers.aliang-mcp-other]",
		`command = "my-mcp"`,
		"",
		"[mcp_servers.aliang-mcp-openviking]",
		`url = "https://minted.example/mcp"`,
		"",
	}, "\n")
	writeCodexConfigRaw(t, home, codexBefore)
	claudeBefore := `{"mcpServers":{"openviking":{"type":"http","url":"https://minted.example/mcp","headers":{"Authorization":"Bearer k1"}}}}`
	writeOpenVikingClaudeRaw(t, home, claudeBefore)
	writeRegistryFile(t, home, `{"version":1,"servers":{broken`)

	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	h := newOpenVikingHarness(home)
	out := openVikingAttempt(home, h.deps, false)
	if out.Result != openVikingResultFailed || !strings.Contains(out.Err, "清理未完成") || !strings.Contains(out.Err, "读取 MCP 注册表失败") {
		t.Fatalf("损坏 mcp.json 清理必须 failed 并报读注册表失败: %+v", out)
	}
	codexAfter, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(codexAfter) != codexBefore {
		t.Fatalf("注册表不可读时不得同步并误删其它 codex 托管块:\nwant=%s\ngot=%s", codexBefore, string(codexAfter))
	}
	if got := readOpenVikingClaudeRaw(t, home); got != claudeBefore {
		t.Fatalf("注册表不可读时 claude 条目必须原样保留:\nwant=%s\ngot=%s", claudeBefore, got)
	}
	if !h.warnContaining("注册表不可读") {
		t.Fatalf("注册表不可读时 claude 保留日志须如实说明原因: %v", h.warns)
	}
	if h.warnContaining("非本平台写入") {
		t.Fatalf("注册表不可读时不得误报非本平台写入: %v", h.warns)
	}
}
