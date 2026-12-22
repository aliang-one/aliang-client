package services

// OpenViking 接线状态推导与 status 契约(批次 1 spec §5.2、§8「状态推导」「status」)。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// useOpenVikingHome 把 status / capture 的注册表读取指到假家目录(swap 期间禁并行)。
func useOpenVikingHome(t *testing.T, home string) {
	t.Helper()
	old := mcpRegistryHome
	mcpRegistryHome = func() string { return home }
	t.Cleanup(func() { mcpRegistryHome = old })
}

// alignedSnap 一条「已启用、注册表已对齐、最近一次 ok」的基线快照。
func alignedSnap() openVikingWiringSnapshot {
	return openVikingWiringSnapshot{
		enabled: true, regExists: true, regEnabled: true, regOurs: true, regAligned: true,
		result: openVikingResultOK, lastAttemptAt: "2026-12-06T00:00:00Z", lastOKAt: "2026-12-06T00:00:00Z",
	}
}

// §5.2 判定表逐行,外加两条交叉:未对齐×最近成功落 failed、已对齐×最近失败落 ok。
func TestDeriveOpenVikingWiringStateTable(t *testing.T) {
	cases := []struct {
		name string
		mut  func(s openVikingWiringSnapshot) openVikingWiringSnapshot
		want string
	}{
		{"未启用 → off", func(s openVikingWiringSnapshot) openVikingWiringSnapshot { s.enabled = false; return s }, openVikingWiringOff},
		{"未对齐 + byo_surface 非空 → byo", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.regAligned = false
			s.byoSurface = openVikingBYORegistry
			return s
		}, openVikingWiringBYO},
		{"未对齐 + 从未尝试 → idle", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.regAligned = false
			s.lastAttemptAt = ""
			s.result = ""
			return s
		}, openVikingWiringIdle},
		{"未对齐 + 最近尝试成功 → failed", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.regAligned = false
			return s
		}, openVikingWiringFailed},
		{"已对齐 + 最近 partial → partial", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.result = openVikingResultPartial
			return s
		}, openVikingWiringPartial},
		{"已对齐 + 最近失败 → ok", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.result = openVikingResultFailed
			s.lastError = "credential endpoint status 503"
			return s
		}, openVikingWiringOK},
		{"已对齐 + ok → ok", func(s openVikingWiringSnapshot) openVikingWiringSnapshot { return s }, openVikingWiringOK},
		{"已对齐 + claude 提示态(byo_surface=claude) → ok", func(s openVikingWiringSnapshot) openVikingWiringSnapshot {
			s.byoSurface = openVikingBYOClaude
			return s
		}, openVikingWiringOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveOpenVikingWiringState(tc.mut(alignedSnap())); got != tc.want {
				t.Fatalf("wiring_state = %q, want %q", got, tc.want)
			}
		})
	}
}

// 快照组装:注册表现状实时读——条目缺失 / 停用 / 外来都判未对齐;目标端点回退到
// 配置端点;最近成功端点优先于配置端点。
func TestOpenVikingLoadWiringSnapshotReadsRegistryLive(t *testing.T) {
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	home := t.TempDir()
	useOpenVikingHome(t, home)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})

	// 无条目
	snap := openVikingLoadWiringSnapshot(home)
	if snap.regExists || snap.regAligned {
		t.Fatalf("无条目不得判对齐: %+v", snap)
	}

	// 本平台条目且 URL 等于配置端点 → 对齐
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if !snap.regAligned || !snap.regOurs {
		t.Fatalf("带标记且 URL 等于配置端点必须对齐: %+v", snap)
	}

	// 停用 → 未对齐(条目还在,registered 口径照旧如实)
	disabled := false
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy, Enabled: &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if snap.regAligned || !snap.regExists || snap.regEnabled {
		t.Fatalf("停用条目必须判未对齐且如实报告存在: %+v", snap)
	}

	// 外来条目(指向别处、无标记)→ 未对齐、非本平台
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://mine.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if snap.regAligned || snap.regOurs {
		t.Fatalf("外来条目不得判本平台/对齐: %+v", snap)
	}

	// 存量无标记条目指向目标端点 → 本平台;目标端点优先取最近成功端点
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	openVikingRecordEndpoint("https://minted.example/mcp")
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://minted.example/mcp",
	}); err != nil {
		t.Fatal(err)
	}
	snap = openVikingLoadWiringSnapshot(home)
	if !snap.regOurs || !snap.regAligned {
		t.Fatalf("无标记但指向目标端点的存量条目必须按本平台对齐: %+v", snap)
	}
}

// 归属判定纯函数:标记优先;别的标记值不是本平台;无标记看 URL(平台默认入口 /
// 目标端点);stdio 外来条目(URL 空)不是本平台。
func TestOpenVikingRegistryEntryOurs(t *testing.T) {
	if !openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: "x", ManagedBy: openVikingManagedBy}, "https://t/mcp") {
		t.Fatal("带标记必须是本平台")
	}
	if openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: "x", ManagedBy: "someone-else"}, "https://t/mcp") {
		t.Fatal("别的标记值不是本平台")
	}
	if !openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: config.OpenVikingDefaultEndpoint}, "") {
		t.Fatal("无标记指向平台默认入口必须是本平台(存量条目)")
	}
	if !openVikingRegistryEntryOurs(&aliangMCPServerEntry{URL: "https://minted.example/mcp"}, "https://minted.example/mcp") {
		t.Fatal("无标记指向目标端点必须是本平台")
	}
	if openVikingRegistryEntryOurs(&aliangMCPServerEntry{Command: "npx"}, "https://minted.example/mcp") {
		t.Fatal("stdio 外来条目不是本平台")
	}
	if openVikingRegistryEntryOurs(nil, "https://t/mcp") {
		t.Fatal("nil 不是本平台")
	}
}

// 记录生命周期 + status 契约:新字段齐全;last_error 在 ok/byo/off 时清空;last_ok_at
// 在 claude 提示态下更新、在 byo 下不更新;从 failed 切到关闭并清理成功后是灰
// 「已关闭」而不是红。
func TestOpenVikingStatusContract(t *testing.T) {
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	home := t.TempDir()
	useOpenVikingHome(t, home)
	now := time.Date(2026, 12, 6, 1, 2, 3, 0, time.UTC)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})

	// 从未尝试且注册表无条目:idle,last_* 全空
	st := openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringIdle || st.LastAttemptAt != "" || st.LastOKAt != "" || st.LastError != "" {
		t.Fatalf("从未尝试的状态不符: %+v", st)
	}
	if err := upsertAliangMCPServerForTest(home, openVikingManagedServerName, aliangMCPServerEntry{
		Type: "http", URL: "https://cfg.example/mcp", ManagedBy: openVikingManagedBy,
	}); err != nil {
		t.Fatal(err)
	}

	// failed → 原因入 last_error;随后 byo → 清空原因、不更新 last_ok_at
	openVikingRecordAttempt(openVikingResultFailed, "", "managed 铸 key 未就绪:boom", now)
	if st = openVikingBuildStatus(home); st.LastError != "managed 铸 key 未就绪:boom" {
		t.Fatalf("failed 的原因必须透出: %+v", st)
	}
	openVikingRecordAttempt(openVikingResultBYO, openVikingBYORegistry, "", now.Add(time.Second))
	if st = openVikingBuildStatus(home); st.LastError != "" || st.LastOKAt != "" {
		t.Fatalf("byo 必须清空 last_error 且不更新 last_ok_at: %+v", st)
	}

	// ok(claude 提示态):byo_surface=claude,last_ok_at 更新,state 仍 ok
	openVikingRecordAttempt(openVikingResultOK, openVikingBYOClaude, "", now.Add(2*time.Second))
	st = openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringOK || st.ByoSurface != openVikingBYOClaude {
		t.Fatalf("claude 提示态必须是 ok 且带 byo_surface=claude: %+v", st)
	}
	if st.LastOKAt != now.Add(2*time.Second).Format(time.RFC3339) || st.LastAttemptAt != st.LastOKAt {
		t.Fatalf("claude 提示态必须更新 last_ok_at: %+v", st)
	}

	// failed 后关闭并清理成功:off + last_error 清空
	openVikingRecordAttempt(openVikingResultFailed, "", "boom", now.Add(3*time.Second))
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	openVikingRecordAttempt(openVikingResultOff, "", "", now.Add(4*time.Second))
	st = openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringOff || st.LastError != "" {
		t.Fatalf("关闭并清理成功必须是灰「已关闭」: %+v", st)
	}

	// 未对齐且原因为空 → 固定提示
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true), Mode: "byo", APIKey: "k", Endpoint: "https://cfg.example/mcp"})
	openVikingRecordAttempt(openVikingResultOK, "", "", now.Add(5*time.Second))
	if _, err := deleteAliangMCPServerForTest(home, openVikingManagedServerName); err != nil {
		t.Fatal(err)
	}
	st = openVikingBuildStatus(home)
	if st.WiringState != openVikingWiringFailed || st.LastError != openVikingStaleRegistryError {
		t.Fatalf("条目被删后必须 failed 并带固定提示: %+v", st)
	}
	if st.Registered {
		t.Fatalf("registered 必须如实反映条目缺失: %+v", st)
	}
}

// status JSON:既有字段与新增字段全部序列化;capture_paused_by_memory = enabled &&
// !memory_enabled;计数原样透出。
func TestOpenVikingStatusJSONAndMemoryGate(t *testing.T) {
	openVikingResetWiringStateForTest()
	t.Cleanup(openVikingResetWiringStateForTest)
	home := t.TempDir()
	useOpenVikingHome(t, home)

	prev := agentCoreMemoryEnabledFn
	t.Cleanup(func() { agentCoreMemoryEnabledFn = prev })

	openVikingCaptureMu.Lock()
	openVikingCaptureRec = openVikingCaptureStats{ok: 3, failed: 1, unproductive: 2, lastAt: "2026-12-06T00:00:01Z", lastOutcome: openVikingCaptureUnproductive}
	openVikingCaptureMu.Unlock()

	agentCoreMemoryEnabledFn = func() bool { return false }
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(true)})
	st := openVikingBuildStatus(home)
	if !st.CapturePausedByMemory || st.MemoryEnabled {
		t.Fatalf("总闸关闭且启用时必须暂停: %+v", st)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"enabled", "mode", "endpoint", "registered", "probe_healthy", "probe_fails", "byo_detected",
		"wiring_state", "byo_surface", "last_attempt_at", "last_ok_at", "last_error",
		"memory_enabled", "capture_paused_by_memory", "capture_ok", "capture_failed", "capture_unproductive",
		"capture_last_at", "capture_last_error", "capture_last_outcome",
	} {
		if !strings.Contains(string(raw), `"`+key+`":`) {
			t.Fatalf("status 缺字段 %s: %s", key, raw)
		}
	}

	agentCoreMemoryEnabledFn = func() bool { return true }
	st = openVikingBuildStatus(home)
	if st.CapturePausedByMemory || !st.MemoryEnabled {
		t.Fatalf("总闸开启不得暂停: %+v", st)
	}
	if st.CaptureOK != 3 || st.CaptureFailed != 1 || st.CaptureUnproductive != 2 || st.CaptureLastOutcome != openVikingCaptureUnproductive {
		t.Fatalf("capture 计数必须原样透出: %+v", st)
	}

	// 未启用时不叫暂停(总闸只对启用态有意义)
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	agentCoreMemoryEnabledFn = func() bool { return false }
	if st = openVikingBuildStatus(home); st.CapturePausedByMemory {
		t.Fatalf("未启用不得标暂停: %+v", st)
	}
}

// 复位助手:接线记录、全局序号、capture 计数一并归零;每次记录推进序号(自愈循环
// 的去重参照)。
func TestOpenVikingResetWiringStateForTest(t *testing.T) {
	openVikingRecordAttempt(openVikingResultOK, "", "", time.Now())
	openVikingCaptureMu.Lock()
	openVikingCaptureRec = openVikingCaptureStats{ok: 9}
	openVikingCaptureMu.Unlock()
	openVikingResetWiringStateForTest()
	if rec := openVikingRecordLoad(); rec != (openVikingWiringRecord{}) {
		t.Fatalf("接线记录必须归零: %+v", rec)
	}
	if openVikingAttemptSeq.Load() != 0 {
		t.Fatalf("全局序号必须归零: %d", openVikingAttemptSeq.Load())
	}
	if cap := openVikingCaptureStatsSnapshot(); cap != (openVikingCaptureStats{}) {
		t.Fatalf("capture 计数必须归零: %+v", cap)
	}
	openVikingRecordAttempt(openVikingResultFailed, "", "x", time.Now())
	if openVikingAttemptSeq.Load() != 1 {
		t.Fatalf("每次记录必须推进序号: %d", openVikingAttemptSeq.Load())
	}
}
