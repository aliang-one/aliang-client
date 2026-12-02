package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/common/cache"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
)

// setupAgentIdentityTestEnv isolates on-disk agent state (and the cache-dir
// singleton) into a per-test temp directory so device-identity persistence can
// be exercised across simulated restarts.
func setupAgentIdentityTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})
}

// agentIdentityFilePathForTest derives the dedicated identity file path from the
// state path so tests do not depend on a not-yet-implemented helper.
func agentIdentityFilePathForTest(t *testing.T) string {
	t.Helper()
	statePath, err := agentStatePath()
	if err != nil {
		t.Fatalf("agentStatePath() error = %v", err)
	}
	return filepath.Join(filepath.Dir(statePath), "device_identity.json")
}

// The device_id is an installation-permanent identity: generated once and never
// regenerated. A fresh process that reads the same on-disk identity file must
// resolve the exact same id without minting any secondary credential.
func TestAgentDeviceIdentityGeneratedOncePersistsAcrossRestart(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	svc1 := NewAgentService()
	svc1.mu.Lock()
	id1 := svc1.resolveDeviceIDLocked()
	_ = svc1.saveStateLocked()
	svc1.mu.Unlock()
	if !strings.HasPrefix(id1, "dev-") {
		t.Fatalf("first device_id = %q, want dev- prefix", id1)
	}

	// Simulated restart: brand-new service reads the persisted identity file.
	svc2 := NewAgentService()
	svc2.mu.Lock()
	id2 := svc2.resolveDeviceIDLocked()
	svc2.mu.Unlock()
	if id2 != id1 {
		t.Fatalf("device_id changed across restart: %q -> %q", id1, id2)
	}
}

// Permanence must hold even if the mutable session-state file is lost/corrupted:
// the device_id is recovered from the dedicated identity file, not regenerated.
func TestAgentDeviceIdentitySurvivesStateFileLoss(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	svc1 := NewAgentService()
	svc1.mu.Lock()
	id1 := svc1.resolveDeviceIDLocked()
	_ = svc1.saveStateLocked()
	svc1.mu.Unlock()

	statePath, err := agentStatePath()
	if err != nil {
		t.Fatalf("agentStatePath() error = %v", err)
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("remove state file: %v", err)
	}

	// loadState now finds no state file -> empty in-memory state. The identity
	// file must still pin the original device_id.
	svc2 := NewAgentService()
	svc2.mu.Lock()
	id2 := svc2.resolveDeviceIDLocked()
	svc2.mu.Unlock()
	if id2 != id1 {
		t.Fatalf("device_id changed after state file loss: %q -> %q (want %q)", id1, id2, id1)
	}
}

// "Regardless of who logs in": disable (auth_expired/logout) and user-switch
// must never mutate the device_id.
func TestAgentDeviceIdentityUnchangedByDisableAndUserSwitch(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	svc := NewAgentService()
	svc.mu.Lock()
	id := svc.resolveDeviceIDLocked()
	svc.mu.Unlock()

	svc.DisableWithReason("auth_expired")
	svc.mu.Lock()
	afterDisable := svc.resolveDeviceIDLocked()
	// Drive the user-switch rebind gate directly through BOTH transitions
	// (pending → owner-approved consume): neither may touch the device_id.
	// (NET-01 ②: cross-account login now pends instead of silently re-binding,
	// so the "reset" is split into the pending transition and the approval
	// consumption; the identity invariant must hold across both.)
	svc.state.Registered = true
	svc.state.RegisteredUser = "user-A"
	if err := svc.rebindGateLocked("user-B"); !isRebindPendingError(err) {
		svc.mu.Unlock()
		t.Fatalf("cross-account gate error = %v, want errRebindPending", err)
	}
	afterPending := svc.state.DeviceID
	registeredAfterPending := svc.state.Registered
	svc.state.PendingRebindApproved = true
	if err := svc.rebindGateLocked("user-B"); err != nil {
		svc.mu.Unlock()
		t.Fatalf("approved gate error = %v, want nil", err)
	}
	afterSwitch := svc.state.DeviceID
	registeredAfter := svc.state.Registered
	svc.mu.Unlock()

	if afterDisable != id {
		t.Fatalf("device_id changed after disable: %q -> %q", id, afterDisable)
	}
	if afterPending != id {
		t.Fatalf("device_id changed on rebind pending: %q -> %q", id, afterPending)
	}
	if !registeredAfterPending {
		t.Fatal("rebind pending must keep the existing registration (binding stays with the owner until approved)")
	}
	if afterSwitch != id {
		t.Fatalf("device_id changed after user switch: %q -> %q", id, afterSwitch)
	}
	if registeredAfter {
		t.Fatal("user-switch reset should clear registration")
	}
}

// On device_id_already_bound the agent must KEEP its permanent device_id and
// surface a conflict status — never silently mint a new id. (Replaces the old
// "rotate on already_bound" behavior.)
func TestAgentServiceRegisterKeepsPermanentDeviceIDOnAlreadyBound(t *testing.T) {
	setupAgentIdentityTestEnv(t)
	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_conflict",
		RefreshToken: "refresh_conflict",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	registerCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/register" {
			http.NotFound(w, r)
			return
		}
		registerCalls++
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": "device_id_already_bound"})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	svc := NewAgentService()
	svc.mu.Lock()
	svc.state.DeviceID = "dev_permanent"
	err := svc.registerAndSyncLocked()
	idAfter := svc.state.DeviceID
	status := svc.state.LastSyncStatus
	svc.mu.Unlock()

	if err == nil {
		t.Fatal("registerAndSyncLocked() error = nil, want conflict error")
	}
	if idAfter != "dev_permanent" {
		t.Fatalf("device_id changed on already_bound: %q -> %q (must stay dev_permanent)", "dev_permanent", idAfter)
	}
	if registerCalls != 1 {
		t.Fatalf("register call count = %d, want 1 (no rotation retry)", registerCalls)
	}
	if !strings.Contains(status, "conflict") {
		t.Fatalf("LastSyncStatus = %q, want a conflict marker", status)
	}
}

// A server-assigned device_id in the register response must NOT override the
// client-owned permanent identity.
func TestAgentServiceRegisterIgnoresServerAssignedDeviceID(t *testing.T) {
	setupAgentIdentityTestEnv(t)
	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_local",
		RefreshToken: "refresh_local",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/api/agent/status" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok"})
			return
		}
		if r.URL.Path != "/api/devices/register" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{
				"device_id": "dev_server_assigned",
				"device": map[string]interface{}{
					"id":        "dev_server_assigned",
					"device_id": "dev_server_assigned",
					"name":      "server-named",
				},
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	svc := NewAgentService()
	svc.mu.Lock()
	svc.state.DeviceID = "dev_local"
	err := svc.registerAndSyncLocked()
	idAfter := svc.state.DeviceID
	svc.mu.Unlock()

	if err != nil {
		t.Fatalf("registerAndSyncLocked() error = %v", err)
	}
	if idAfter != "dev_local" {
		t.Fatalf("server device_id overrode permanent id: %q (want dev_local)", idAfter)
	}
}

// Upgrade/migration: an installation that already has a device_id in
// agent_state.json (but no dedicated identity file yet) must ADOPT that id as
// the permanent identity — not regenerate a new one.
func TestAgentDeviceIdentityAdoptsExistingStateOnUpgrade(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	statePath, err := agentStatePath()
	if err != nil {
		t.Fatalf("agentStatePath() error = %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatalf("mkdir state dir: %v", err)
	}
	if err := os.WriteFile(statePath, []byte(`{"device_id":"dev_legacy","unique_code":"adc-legacy","registered":true}`), 0o600); err != nil {
		t.Fatalf("seed state file: %v", err)
	}
	// No device_identity.json exists yet.

	svc := NewAgentService()
	svc.mu.Lock()
	id := svc.resolveDeviceIDLocked()
	_ = svc.saveStateLocked()
	svc.mu.Unlock()
	if id != "dev_legacy" {
		t.Fatalf("device_id = %q, want adopted dev_legacy (not regenerated)", id)
	}

	// The identity file must now persist the adopted id so future restarts keep it.
	identityPath := agentIdentityFilePathForTest(t)
	raw, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatalf("read identity file: %v", err)
	}
	var persisted map[string]string
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("unmarshal identity file: %v", err)
	}
	if persisted["device_id"] != "dev_legacy" {
		t.Fatalf("identity file device_id = %q, want dev_legacy", persisted["device_id"])
	}
	if _, ok := persisted["unique_code"]; ok {
		t.Fatal("identity file must not persist unique_code")
	}
}

// Windows 双运行时身份分裂(DEBT-13,2026-11-29 真机定谳):core(SYSTEM,
// ProgramData)与 user-agent(用户会话,~/.aliang)各持一份 identity,device_id
// 不同——注册在用户态那份,mesh/roster 在 core 那份,roster 404、自动批准失效。
// 修法:core 在 auth sync 时把 device_id 推给 user-agent,user-agent 采用之
// (installation 级身份归 core,用户态跟随)。
func TestAgentDeviceIdentityAdoptsCoreDeviceID(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	svc := NewAgentService()
	svc.mu.Lock()
	own := svc.resolveDeviceIDLocked()
	svc.mu.Unlock()

	// core 推来的 device_id(user-agent 尚未注册时即可采用)。
	if err := svc.AdoptCoreDeviceID("dev-from-core-123"); err != nil {
		t.Fatalf("AdoptCoreDeviceID: %v", err)
	}
	svc.mu.Lock()
	got := svc.state.DeviceID
	svc.identity = nil // 清内存缓存,逼下一次从盘读
	gotFromDisk := svc.permanentDeviceIdentityLocked().DeviceID
	svc.mu.Unlock()
	if got != "dev-from-core-123" || gotFromDisk != "dev-from-core-123" {
		t.Fatalf("after adopt: state=%q disk=%q, want dev-from-core-123 (own was %q)", got, gotFromDisk, own)
	}

	// 模拟重启:新实例必须读到采用后的 id。
	svc2 := NewAgentService()
	svc2.mu.Lock()
	id2 := svc2.resolveDeviceIDLocked()
	svc2.mu.Unlock()
	if id2 != "dev-from-core-123" {
		t.Fatalf("adopted device_id not persisted across restart: %q", id2)
	}
}

// 已注册并绑定属主后,core 推来**不同**的 device_id 不得静默覆盖——那是换机
// 语义,会把注册态撕成两半。空串/同值幂等放行。
func TestAgentDeviceIdentityRejectsCoreOverrideAfterRegistration(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	svc := NewAgentService()
	svc.mu.Lock()
	svc.state.Registered = true
	svc.state.RegisteredUser = "id:1"
	own := svc.resolveDeviceIDLocked()
	svc.mu.Unlock()

	if err := svc.AdoptCoreDeviceID("dev-other-machine"); err == nil {
		t.Fatal("override after registration must fail")
	}
	svc.mu.Lock()
	got := svc.state.DeviceID
	svc.mu.Unlock()
	if got != own {
		t.Fatalf("device_id must stay %q after rejected override, got %q", own, got)
	}
	// 同值幂等 / 空串幂等。
	if err := svc.AdoptCoreDeviceID(own); err != nil {
		t.Fatalf("same-id adopt must be idempotent: %v", err)
	}
	if err := svc.AdoptCoreDeviceID(""); err != nil {
		t.Fatalf("empty adopt must be no-op: %v", err)
	}
}

// 形态校验:非 dev- 前缀 / 超长 / 含空白的 id 一律拒,不写盘。
func TestAgentDeviceIdentityAdoptRejectsMalformed(t *testing.T) {
	setupAgentIdentityTestEnv(t)
	svc := NewAgentService()
	svc.mu.Lock()
	own := svc.resolveDeviceIDLocked()
	svc.mu.Unlock()
	for _, bad := range []string{"not-dev", "dev-" + strings.Repeat("x", 200), "dev- has space", "dev-\tn"} {
		if err := svc.AdoptCoreDeviceID(bad); err == nil {
			t.Fatalf("malformed id %q must be rejected", bad)
		}
	}
	svc.mu.Lock()
	got := svc.state.DeviceID
	svc.mu.Unlock()
	if got != own {
		t.Fatalf("malformed adopt must not change id: %q", got)
	}
}

// DEBT-13 落点二:core 从不主动推 auth sync(222.1 日志实证 user-agent 每次
// boot_reconnect_fallback,core 的 handleSyncAgentAuth 无人调用),「core 推」
// 路径触发不了。改为 user-agent 启动时主动 GET owner 的 /api/agent/status 拿
// core 的 device_id 再 Adopt。
func TestAgentDeviceIdentityAdoptFromOwnerEndpoint(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	var ownerStatusCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/status" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		atomic.AddInt32(&ownerStatusCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"device_id":"dev-from-owner-777","status":"enabled"}}`))
	}))
	defer srv.Close()
	t.Setenv(SessionOwnerAddrEnv, srv.URL)

	svc := NewAgentService()
	if err := svc.adoptCoreDeviceIDFromOwner(); err != nil {
		t.Fatalf("adoptCoreDeviceIDFromOwner: %v", err)
	}
	if atomic.LoadInt32(&ownerStatusCalls) != 1 {
		t.Fatalf("owner status called %d times, want 1", ownerStatusCalls)
	}
	svc.mu.Lock()
	got := svc.state.DeviceID
	svc.mu.Unlock()
	if got != "dev-from-owner-777" {
		t.Fatalf("device_id = %q, want dev-from-owner-777", got)
	}
	// 跨重启持久
	svc2 := NewAgentService()
	svc2.mu.Lock()
	id2 := svc2.resolveDeviceIDLocked()
	svc2.mu.Unlock()
	if id2 != "dev-from-owner-777" {
		t.Fatalf("adopted id not persisted: %q", id2)
	}
}

// owner 不可达 / 没配 owner 地址 / 响应畸形:静默跳过,不报错不阻塞 boot。
func TestAgentDeviceIdentityAdoptFromOwnerDegrades(t *testing.T) {
	setupAgentIdentityTestEnv(t)

	// 没配地址
	t.Setenv(SessionOwnerAddrEnv, "")
	svc := NewAgentService()
	if err := svc.adoptCoreDeviceIDFromOwner(); err != nil {
		t.Fatalf("no owner addr must be a no-op, got %v", err)
	}

	// 先解析出本机自生成的 id,后面所有降级路径都不得改它
	svc.mu.Lock()
	own := svc.resolveDeviceIDLocked()
	svc.mu.Unlock()

	// 地址不可达(回环死端口)
	t.Setenv(SessionOwnerAddrEnv, "http://127.0.0.1:1")
	if err := svc.adoptCoreDeviceIDFromOwner(); err != nil {
		t.Fatalf("unreachable owner must degrade silently, got %v", err)
	}

	// 响应畸形
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()
	t.Setenv(SessionOwnerAddrEnv, srv.URL)
	if err := svc.adoptCoreDeviceIDFromOwner(); err != nil {
		t.Fatalf("malformed owner response must degrade silently, got %v", err)
	}
	svc.mu.Lock()
	got := svc.state.DeviceID
	svc.mu.Unlock()
	if got != own {
		t.Fatalf("device_id must stay own generated id %q, got %q", own, got)
	}
}
