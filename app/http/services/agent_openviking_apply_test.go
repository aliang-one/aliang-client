package services

// OpenViking apply 载荷与记忆开关 apply(批次 1 spec §5.3、§8「apply」「记忆开关
// apply」)。

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// openVikingApplyIsolated apply 用例夹具:假家目录、不出网的生产依赖、唤醒与
// 异步拨测落点换成可观测的桩。
type openVikingApplyIsolated struct {
	home   string
	h      *openVikingHarness
	slot   *openVikingWakeSlot
	probes int
	mu     sync.Mutex
}

func setupOpenVikingApply(t *testing.T) *openVikingApplyIsolated {
	t.Helper()
	openVikingIsolated(t)
	a := &openVikingApplyIsolated{home: t.TempDir(), slot: newOpenVikingWakeSlot()}
	useOpenVikingHome(t, a.home)
	a.h = newOpenVikingHarness(a.home)
	oldDeps := openVikingProdDeps
	openVikingProdDeps = a.h.deps
	oldSink := openVikingHealWakeSink
	openVikingHealWakeSink = a.slot
	oldProbe := openVikingApplyAsyncProbe
	openVikingApplyAsyncProbe = func() { a.mu.Lock(); a.probes++; a.mu.Unlock() }
	t.Cleanup(func() {
		openVikingProdDeps = oldDeps
		openVikingHealWakeSink = oldSink
		openVikingApplyAsyncProbe = oldProbe
	})
	return a
}

func (a *openVikingApplyIsolated) probeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.probes
}

// 请求体分类表逐行。
func TestDecodeOpenVikingApplyBodyTable(t *testing.T) {
	legacy := func(name, body string) {
		t.Run(name, func(t *testing.T) {
			req, err := DecodeOpenVikingApplyBody([]byte(body))
			if err != nil {
				t.Fatalf("不得 400: %v", err)
			}
			if req.OpenViking != nil {
				t.Fatalf("应归入无载荷(旧行为): %+v", req)
			}
		})
	}
	legacy("空字节串(缺失)", "")
	legacy("EOF/纯空白", "  \n\t")
	legacy("空对象", `{}`)
	legacy("null 段", `{"openviking": null}`)
	legacy("空段", `{"openviking": {}}`)
	legacy("段内只有空值字段", `{"openviking": {"mode": "", "endpoint": "", "api_key": ""}}`)

	t.Run("带字段的段=载荷", func(t *testing.T) {
		req, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": {"enabled": false, "mode": "byo", "endpoint": " https://x/mcp ", "api_key": "k"}}`))
		if err != nil {
			t.Fatal(err)
		}
		ov := req.OpenViking
		if ov == nil || ov.Enabled == nil || *ov.Enabled || ov.Mode != config.OpenVikingModeBYO || ov.APIKey != "k" {
			t.Fatalf("载荷不符: %+v", ov)
		}
	})
	t.Run("mode 归一:空串按 managed、大小写不敏感、去空白", func(t *testing.T) {
		for in, want := range map[string]string{"": "managed", "  ByO ": "byo", "MANAGED": "managed"} {
			// 段里再带一个字段,才算「至少一个字段」的载荷(全零值段归无载荷)
			req, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": {"enabled": true, "mode": "` + in + `"}}`))
			if err != nil || req.OpenViking == nil || req.OpenViking.Mode != want {
				t.Fatalf("mode %q 归一不符: req=%+v err=%v", in, req, err)
			}
		}
	})
	t.Run("非法 mode 400", func(t *testing.T) {
		_, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": {"mode": "wat"}}`))
		var ae *OpenVikingApplyError
		if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
			t.Fatalf("非法 mode 必须 400: %v", err)
		}
	})
	t.Run("非法 JSON 400", func(t *testing.T) {
		_, err := DecodeOpenVikingApplyBody([]byte(`{"openviking": `))
		var ae *OpenVikingApplyError
		if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
			t.Fatalf("非法 JSON 必须 400: %v", err)
		}
	})
	t.Run("载荷与 take_over 同时出现", func(t *testing.T) {
		req, err := DecodeOpenVikingApplyBody([]byte(`{"take_over": true, "openviking": {"enabled": true}}`))
		if err != nil || !req.TakeOver || req.OpenViking == nil {
			t.Fatalf("应同时保留: %+v err=%v", req, err)
		}
	})
	t.Run("只有 take_over", func(t *testing.T) {
		req, err := DecodeOpenVikingApplyBody([]byte(`{"take_over": true}`))
		if err != nil || !req.TakeOver || req.OpenViking != nil {
			t.Fatalf("应只有接管意图: %+v err=%v", req, err)
		}
	})
}

// 带载荷:runtime 以其为准并同步进内存(指针交换,旧指针不被改),接线按载荷落。
func TestApplyOpenVikingNowPayloadIsTruth(t *testing.T) {
	a := setupOpenVikingApply(t)
	setOpenVikingManaged(t) // 内存里是托管;载荷切成卡片自带
	old := config.GetGlobalConfig()
	st, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"openviking": {"enabled": true, "mode": "byo", "endpoint": "https://card.example/mcp", "api_key": "card-key"}}`))
	if err != nil {
		t.Fatalf("apply 应成功: %v", err)
	}
	if st.WiringState != openVikingWiringOK || st.Mode != "byo" {
		t.Fatalf("接线应按载荷完成: %+v", st)
	}
	cur := config.GetGlobalConfig()
	if cur == old {
		t.Fatal("带载荷必须换 Config 指针")
	}
	if ov := openVikingConfigSection(cur); ov == nil || ov.Mode != "byo" || ov.APIKey != "card-key" || ov.Enabled == nil || !*ov.Enabled {
		t.Fatalf("内存配置必须已同步为载荷: %+v", ov)
	}
	if ov := openVikingConfigSection(old); ov == nil || ov.Mode != "" {
		t.Fatalf("旧指针不得被改: %+v", ov)
	}
	if a.h.fetchCount() != 0 {
		t.Fatalf("载荷是卡片自带,不得调 credential 端点: %d", a.h.fetchCount())
	}
	reg := openVikingRegEntry(t, a.home)
	if reg == nil || reg.URL != "https://card.example/mcp" || openVikingRegBearer(reg) != "Bearer card-key" {
		t.Fatalf("三处应按载荷写: %+v", reg)
	}
	if a.probeCount() != 1 {
		t.Fatalf("apply 后应异步拨测一次: %d", a.probeCount())
	}
	if w, ok := a.slot.take(); !ok || w.kind != openVikingWakeExternal {
		t.Fatal("apply 后应发外部唤醒(循环按去重规则只归零退避)")
	}
}

// 不带载荷(空体 / {} / null 段 / 空段)→ 旧行为:读 runtime 内存配置,不动内存指针。
func TestApplyOpenVikingNowLegacyBodyUsesMemoryConfig(t *testing.T) {
	for name, body := range map[string]string{
		"空体": "", "空对象": `{}`, "null 段": `{"openviking": null}`, "空段": `{"openviking": {}}`,
	} {
		t.Run(name, func(t *testing.T) {
			a := setupOpenVikingApply(t)
			setOpenVikingCard(t, "https://memory.example/mcp", "memory-key")
			old := config.GetGlobalConfig()
			st, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(body))
			if err != nil {
				t.Fatalf("不得 400: %v", err)
			}
			if config.GetGlobalConfig() != old {
				t.Fatal("无载荷不得动内存")
			}
			if st.WiringState != openVikingWiringOK {
				t.Fatalf("应按内存配置接线: %+v", st)
			}
			if reg := openVikingRegEntry(t, a.home); reg == nil || openVikingRegBearer(reg) != "Bearer memory-key" {
				t.Fatalf("应使用 runtime 内存配置: %+v", reg)
			}
		})
	}
}

// take_over:先同步载荷再接管,三处改写并清除 byo_surface;未启用时 400 且不动内存。
func TestApplyOpenVikingNowTakeOver(t *testing.T) {
	a := setupOpenVikingApply(t)
	writeOpenVikingClaudeRaw(t, a.home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingManaged(t)
	if _, err := GetSharedAgentService().ApplyOpenVikingNow(nil); err != nil {
		t.Fatal(err)
	}
	if rec := openVikingRecordLoad(); rec.byoSurface != openVikingBYOClaude {
		t.Fatalf("前置:应落 BYO(claude): %+v", rec)
	}
	st, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"take_over": true, "openviking": {"enabled": true, "mode": "byo", "endpoint": "https://card.example/mcp", "api_key": "card-key"}}`))
	if err != nil {
		t.Fatalf("接管应成功: %v", err)
	}
	if st.ByoSurface != "" || st.WiringState != openVikingWiringOK || st.Mode != "byo" {
		t.Fatalf("接管必须清除提示态并接线: %+v", st)
	}
	reg := openVikingRegEntry(t, a.home)
	if got := openVikingClaudeBearerOf(t, a.home); got != "Bearer card-key" || openVikingRegBearer(reg) != "Bearer card-key" {
		t.Fatalf("接管必须按同步后的配置改写三处: claude=%q reg=%+v", got, reg)
	}
}

func TestApplyOpenVikingNowTakeOverDisabledBadRequest(t *testing.T) {
	// 载荷配未启用:400,且不动内存(不留半应用状态)
	a := setupOpenVikingApply(t)
	setOpenVikingCard(t, "https://memory.example/mcp", "memory-key")
	old := config.GetGlobalConfig()
	_, err := GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"take_over": true, "openviking": {"enabled": false, "mode": "byo", "api_key": "x"}}`))
	var ae *OpenVikingApplyError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		t.Fatalf("take_over 配未启用载荷必须 400: %v", err)
	}
	if config.GetGlobalConfig() != old {
		t.Fatal("400 时不得动内存")
	}
	if openVikingRegEntry(t, a.home) != nil {
		t.Fatal("400 时不得接线")
	}

	// 无载荷 + 内存未启用:同样 400
	setOpenVikingGlobal(t, &config.OpenVikingConfig{Enabled: boolPtr(false)})
	old = config.GetGlobalConfig()
	_, err = GetSharedAgentService().ApplyOpenVikingNow([]byte(`{"take_over": true}`))
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		t.Fatalf("未启用时 take_over 必须 400: %v", err)
	}
	if config.GetGlobalConfig() != old {
		t.Fatal("400 时不得动内存")
	}
}

// 结果映射:partial / byo 不算错误(200);failed 返回 500 错误且状态已记录;被取代
// 按无结果处理。
func TestApplyOpenVikingNowResultMapping(t *testing.T) {
	// failed:注册表条目数到上限 → 500,状态已记录
	a := setupOpenVikingApply(t)
	for i := 0; i < aliangMCPServerMaxCount; i++ { // 注册表条目数到上限 → 写不进
		if err := upsertAliangMCPServerForTest(a.home, fmt.Sprintf("srv-%02d", i), aliangMCPServerEntry{Command: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	setOpenVikingCard(t, "https://card.example/mcp", "k")
	_, err := GetSharedAgentService().ApplyOpenVikingNow(nil)
	var ae *OpenVikingApplyError
	if !errors.As(err, &ae) || ae.Status != http.StatusInternalServerError || ae.Text == "" {
		t.Fatalf("failed 必须 500 + 原因: %v", err)
	}
	if rec := openVikingRecordLoad(); rec.result != openVikingResultFailed || rec.lastError == "" {
		t.Fatalf("failed 的状态必须已记录: %+v", rec)
	}

	// byo:200
	a2 := setupOpenVikingApply(t)
	writeOpenVikingClaudeRaw(t, a2.home, `{"mcpServers":{"openviking":{"type":"http","url":"https://mine.example/mcp","headers":{"Authorization":"Bearer mine"}}}}`)
	setOpenVikingManaged(t)
	st, err := GetSharedAgentService().ApplyOpenVikingNow(nil)
	if err != nil || st.WiringState != openVikingWiringBYO {
		t.Fatalf("byo 仍返回 200: st=%+v err=%v", st, err)
	}

	// partial:200
	a3 := setupOpenVikingApply(t)
	writeCodexConfigRaw(t, a3.home, "[mcp_servers.\"aliang-mcp-openviking\"]\ncommand = \"old\"\n")
	setOpenVikingCard(t, "https://card.example/mcp", "k")
	st, err = GetSharedAgentService().ApplyOpenVikingNow(nil)
	if err != nil || st.WiringState != openVikingWiringPartial {
		t.Fatalf("partial 仍返回 200: st=%+v err=%v", st, err)
	}
}

// 接线结果 failed 时错误里不得带 api_key。
func TestApplyOpenVikingNowErrorOmitsAPIKey(t *testing.T) {
	a := setupOpenVikingApply(t)
	blockClaudePath(a.h, a.home)  // 托管 + 读不到 claude + reg 不存在 → failed(没有任何文件被改动)
	openVikingProdDeps = a.h.deps // 夹具持的是 deps 的值拷贝:改字段后要重新挂上去
	a.h.key = "secret-key-value"
	setOpenVikingManaged(t)
	_, err := GetSharedAgentService().ApplyOpenVikingNow(nil)
	if err == nil {
		t.Fatal("前置:此处应为 failed")
	}
	if strings.Contains(err.Error(), "secret-key-value") {
		t.Fatalf("失败原因不得含 api_key: %v", err)
	}
	if rec := openVikingRecordLoad(); strings.Contains(rec.lastError, "secret-key-value") {
		t.Fatalf("记录的 last_error 不得含 api_key: %+v", rec)
	}
}
