package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/cache"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
)

func TestAgentServiceEnableRequiresLogin(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	if err := auth.DeleteUserInfo(); err != nil {
		t.Fatalf("DeleteUserInfo() error = %v", err)
	}
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	service := NewAgentService()
	status, err := service.Enable()
	if err == nil {
		t.Fatal("Enable() error = nil, want login required")
	}
	if status.Enabled || status.Bound || status.Registered {
		t.Fatalf("Enable() status should remain disabled without login: %#v", status)
	}
}

func TestAgentServiceRegisterRefusedWithoutJwtNoFallback(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	if err := auth.DeleteUserInfo(); err != nil {
		t.Fatalf("DeleteUserInfo() error = %v", err)
	}
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	// No user info saved → no JWT available. Registration must be REFUSED
	// (login_required), NEVER falling back to an admin-console / platform
	// identity. This is the invariant: a device binds to an owner only via JWT.
	registerCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/devices/register" {
			registerCalled = true
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "data": map[string]interface{}{}})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	err := service.registerAndSyncLockedWithUserContext("", "")
	status := service.statusLocked()
	service.mu.Unlock()
	if err != nil {
		t.Fatalf("registerAndSyncLockedWithUserContext() error = %v", err)
	}
	if registerCalled {
		t.Fatal("register endpoint was called without a JWT — registration must be refused (login_required), not fall back to admin-console")
	}
	if status.SyncStatus != "login_required" {
		t.Fatalf("SyncStatus = %q, want login_required", status.SyncStatus)
	}
	if status.Enabled || status.Registered || status.Bound {
		t.Fatalf("status should reflect a refused registration (not bound): %#v", status)
	}
}

func TestAgentServiceEnableRegistersLoggedInDevice(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_enable",
		RefreshToken: "refresh_enable",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	var registerPayload map[string]interface{}
	registerCalled := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		registerCalled = true
		if got := r.Header.Get("Authorization"); got != "Bearer access_enable" {
			t.Errorf("Authorization = %q, want Bearer access_enable", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&registerPayload); err != nil {
			t.Errorf("decode register payload: %v", err)
		}
		if got := r.Header.Get("X-Agent-Device-Token"); got != "" {
			t.Errorf("X-Agent-Device-Token = %q, want empty during user-auth registration", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{
				"device_id": "dev_enable",
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	status, err := service.Enable()
	if err != nil {
		t.Fatalf("Enable() error = %v", err)
	}
	if !registerCalled {
		t.Fatal("register endpoint was not called")
	}
	if strings.TrimSpace(remoteString(registerPayload, "device_id")) == "" {
		t.Fatalf("register payload missing device_id: %#v", registerPayload)
	}
	if len(registerPayload) != 1 {
		t.Fatalf("register payload should only contain device_id, got %#v", registerPayload)
	}
	if !status.Enabled || !status.Registered || !status.Bound {
		t.Fatalf("Enable() did not reflect registered device: %#v", status)
	}
	// device_id is client-owned: the registered id (sent in the payload) must
	// be the one retained, not the server's dev_enable.
	registeredID := remoteString(registerPayload, "device_id")
	if status.Device == nil || status.Device.DeviceID != registeredID || registeredID == "" {
		t.Fatalf("Enable() device = %#v, want client-owned permanent id %q", status.Device, registeredID)
	}
	service.Disable()
}

func TestAgentServiceRegisterAndSyncUsesLoggedInSession(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_test",
		RefreshToken: "refresh_test",
		TokenType:    "Bearer",
		Username:     "agent-user",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	var registerPayload map[string]interface{}
	registerCalled := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/register" {
			http.NotFound(w, r)
			return
		}
		registerCalled = true
		if got := r.Header.Get("Authorization"); got != "Bearer access_test" {
			t.Errorf("Authorization = %q, want Bearer access_test", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&registerPayload); err != nil {
			t.Errorf("decode register payload: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"msg":  "success",
			"data": map[string]interface{}{
				"device": map[string]interface{}{
					"id":                      "dev_backend",
					"device_id":               "dev_backend",
					"name":                    "backend-device",
					"platform":                agentPlatform(),
					"status":                  "offline",
					"remote_terminal_enabled": true,
					"ai_control_enabled":      true,
					"bound_at":                "2026-06-10T00:00:00Z",
				},
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	originalDeviceID := service.state.DeviceID
	err := service.registerAndSyncLocked()
	service.mu.Unlock()
	if err != nil {
		t.Fatalf("registerAndSyncLocked() error = %v", err)
	}

	if !registerCalled {
		t.Fatal("register endpoint was not called")
	}
	if remoteString(registerPayload, "device_id") != originalDeviceID {
		t.Fatalf("register payload device_id = %q, want %q", remoteString(registerPayload, "device_id"), originalDeviceID)
	}
	if _, ok := registerPayload["unique_code"]; ok {
		t.Fatal("register payload must not contain unique_code")
	}
	if len(registerPayload) != 1 {
		t.Fatalf("register payload should only contain device_id, got %#v", registerPayload)
	}

	status := service.Status()
	if !status.Enabled || !status.Registered || !status.Bound {
		t.Fatalf("Status() did not reflect registered agent: %#v", status)
	}
	// device_id is client-owned and permanent: it must stay the original id,
	// ignoring the server's dev_backend.
	if status.Device == nil || status.Device.DeviceID != originalDeviceID {
		t.Fatalf("Status() device = %#v, want permanent client id %q", status.Device, originalDeviceID)
	}
	if status.SyncStatus != "connecting" {
		t.Fatalf("SyncStatus = %q, want connecting", status.SyncStatus)
	}
	service.Disable()
}

func TestAgentServiceRegisterAndSyncUploadsInventoryWithUserJWT(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	projectPath := setupAgentExecutionProjectForTest(t)
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_inventory",
		RefreshToken: "refresh_inventory",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	var registerPayload map[string]interface{}
	var statusPayload map[string]interface{}
	statusCalled := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/devices/register":
			if got := r.Header.Get("Authorization"); got != "Bearer access_inventory" {
				t.Errorf("register Authorization = %q, want user auth", got)
			}
			if err := json.NewDecoder(r.Body).Decode(&registerPayload); err != nil {
				t.Errorf("decode register payload: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"data": map[string]interface{}{
					"device": map[string]interface{}{
						"id":                      "dev_inventory",
						"device_id":               "dev_inventory",
						"name":                    "inventory-device",
						"platform":                agentPlatform(),
						"status":                  "offline",
						"remote_terminal_enabled": true,
						"ai_control_enabled":      true,
						"bound_at":                "2026-06-10T00:00:00Z",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/agent/status":
			statusCalled = true
			if got := r.Header.Get("Authorization"); got != "Bearer access_inventory" {
				t.Errorf("status Authorization = %q, want user JWT", got)
			}
			if err := json.NewDecoder(r.Body).Decode(&statusPayload); err != nil {
				t.Errorf("decode status payload: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "ok",
				"device": map[string]interface{}{
					"id":                      "dev_inventory",
					"device_id":               "dev_inventory",
					"name":                    "inventory-device",
					"platform":                agentPlatform(),
					"status":                  "online",
					"remote_terminal_enabled": true,
					"ai_control_enabled":      true,
					"bound_at":                "2026-06-10T00:00:00Z",
				},
				"project_count":      1,
				"vibe_session_count": 1,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	err := service.registerAndSyncLocked()
	service.mu.Unlock()
	if err != nil {
		t.Fatalf("registerAndSyncLocked() error = %v", err)
	}
	if len(registerPayload) != 1 {
		t.Fatalf("register payload should only contain device_id, got %#v", registerPayload)
	}
	if !statusCalled {
		t.Fatal("status sync endpoint was not called after registration")
	}
	// The inventory sync must carry the client's permanent device_id (the same
	// id it registered with), not the server's dev_inventory.
	if remoteString(statusPayload, "device_id") != remoteString(registerPayload, "device_id") {
		t.Fatalf("status payload device_id = %q, want client permanent id %q", remoteString(statusPayload, "device_id"), remoteString(registerPayload, "device_id"))
	}
	projects, ok := statusPayload["projects"].([]interface{})
	if !ok || len(projects) == 0 {
		t.Fatalf("status projects = %#v, want discovered projects", statusPayload["projects"])
	}
	sessions, ok := statusPayload["vibe_sessions"].([]interface{})
	if !ok || len(sessions) == 0 {
		t.Fatalf("status vibe_sessions = %#v, want discovered sessions", statusPayload["vibe_sessions"])
	}
	dirs, ok := statusPayload["authorized_directories"].([]interface{})
	if !ok || len(dirs) == 0 || strings.TrimSpace(remoteString(map[string]interface{}{"path": dirs[0]}, "path")) != projectPath {
		t.Fatalf("status authorized_directories = %#v, want %s", statusPayload["authorized_directories"], projectPath)
	}
	service.Disable()
}

func TestAgentServiceRegisterAndSyncRefreshesExistingRegistration(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_existing",
		RefreshToken: "refresh_existing",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	statusCalled := false
	var statusPayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/devices/register":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"device_id": "dev_existing", "device": map[string]interface{}{"device_id": "dev_existing"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/agent/status":
			statusCalled = true
			if got := r.Header.Get("Authorization"); got != "Bearer access_existing" {
				t.Errorf("status Authorization = %q, want user JWT", got)
			}
			if err := json.NewDecoder(r.Body).Decode(&statusPayload); err != nil {
				t.Errorf("decode status payload: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "ok",
				"device": map[string]interface{}{
					"id":                      "dev_existing",
					"device_id":               "dev_existing",
					"name":                    "existing-device",
					"platform":                agentPlatform(),
					"status":                  "online",
					"remote_terminal_enabled": true,
					"ai_control_enabled":      true,
					"bound_at":                "2026-06-10T00:00:00Z",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	service.state.DeviceID = "dev_existing"
	err := service.registerAndSyncLocked()
	enabled := service.state.Enabled
	registered := service.state.Registered
	service.mu.Unlock()
	if err != nil {
		t.Fatalf("registerAndSyncLocked() error = %v", err)
	}
	if !statusCalled {
		t.Fatal("status sync endpoint was not called for registered device")
	}
	if remoteString(statusPayload, "device_id") != "dev_existing" {
		t.Fatalf("status payload device_id = %q, want dev_existing", remoteString(statusPayload, "device_id"))
	}
	if !enabled || !registered {
		t.Fatalf("state enabled=%t registered=%t, want true/true", enabled, registered)
	}
}

// TestAgentServiceRegisterAndSyncPendsRebindWhenUserChanges 是存量用例
// TestAgentServiceRegisterAndSyncReregistersWhenUserChanges 的新语义改写。
//
// 旧用例钉的是「跨账号登录 → 静默清注册并用新身份重注册」——正是 NET-01
// 验收②两轮对抗评审定谳要堵掉的漏洞(非本机属主的账号在仪表盘登录即可把设备
// 换绑走)。新语义:跨账号 sync → rebindGateLocked 返回 errRebindPending,不发
// register(旧 token 更不许再上线),置 PendingRebindUser + rebind_pending,绑定
// 保持原属主;属主批准后 pending 账号本人下次 sync 才消费批准完成切换(两阶段
// 批准链由 agent_rebind_guard_test.go 的 10 个用例覆盖)。
//
// 与 TestRebindGate_CrossAccountSyncPendsWithoutRegister 的区别:那里走
// SyncNowWithUserContext 空参 + 进程 auth 存储推导身份;这里显式传入
// authHeader+userKey 直打 registerAndSyncLockedWithUserContext,钉住「显式
// userKey 分支同样过闸」与「pending 期间不得打任何 agent server 端点」。
func TestAgentServiceRegisterAndSyncPendsRebindWhenUserChanges(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	var registerCalls, agentServerCalls atomic.Int32
	var callsMu sync.Mutex
	var seenAuth []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsMu.Lock()
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		callsMu.Unlock()
		agentServerCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/devices/register":
			registerCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"device_id": "dev_existing"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	service.state.DeviceID = "dev_existing"
	service.state.Registered = true
	service.state.RegisteredUser = "user:user_one"
	service.state.Enabled = true
	err := service.registerAndSyncLockedWithUserContext("Bearer user_two", "user:user_two")
	pendingUser, approved := service.state.PendingRebindUser, service.state.PendingRebindApproved
	registeredUser, registered := service.state.RegisteredUser, service.state.Registered
	enabled, syncStatus := service.state.Enabled, service.state.LastSyncStatus
	service.mu.Unlock()
	if !isRebindPendingError(err) {
		t.Fatalf("registerAndSyncLockedWithUserContext() error = %v, want errRebindPending for a cross-account sync", err)
	}
	if n := registerCalls.Load(); n != 0 {
		t.Fatalf("register endpoint called %d times for a cross-account sync; the rebind gate must block it", n)
	}
	if n := agentServerCalls.Load(); n != 0 {
		callsMu.Lock()
		t.Fatalf("cross-account sync reached the agent server %d times (auth seen: %q); nothing may be sent while a rebind is pending", n, seenAuth)
		callsMu.Unlock()
	}
	if pendingUser != "user:user_two" || approved {
		t.Fatalf("pending rebind = %q approved=%v, want user:user_two/false (owner has not confirmed)", pendingUser, approved)
	}
	if registeredUser != "user:user_one" || !registered {
		t.Fatalf("binding must stay with the owner while pending: registered_user=%q registered=%v", registeredUser, registered)
	}
	if enabled {
		t.Fatal("agent must not stay enabled while a rebind is pending")
	}
	if syncStatus != "rebind_pending" {
		t.Fatalf("LastSyncStatus = %q, want rebind_pending", syncStatus)
	}
}

func TestAgentServiceRegisterAndSyncAcceptsAliangPhoneServerResponse(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_phone_server",
		RefreshToken: "refresh_phone_server",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	var registerPayload map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/register" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer access_phone_server" {
			t.Errorf("Authorization = %q, want Bearer access_phone_server", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&registerPayload); err != nil {
			t.Errorf("decode register payload: %v", err)
		}
		now := time.Now().UTC().Format(time.RFC3339)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"device": map[string]interface{}{
				"id":                      "dev_phone_server",
				"device_id":               "dev_phone_server",
				"user_id":                 "user_123",
				"user":                    map[string]interface{}{"id": "user_123", "email": "user@example.local", "name": "User 123", "role": "user"},
				"name":                    "phone-server-device",
				"platform":                agentPlatform(),
				"agent_version":           agentVersion(),
				"status":                  "offline",
				"capabilities":            agentCapabilities(),
				"tools":                   []interface{}{},
				"history":                 []interface{}{},
				"remote_terminal_enabled": true,
				"ai_control_enabled":      true,
				"created_at":              now,
				"paired_at":               now,
				"bound_at":                now,
			},
			"device_id": "dev_phone_server",
			"user":      map[string]interface{}{"id": "user_123", "email": "user@example.local", "name": "User 123", "role": "user"},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	err := service.registerAndSyncLocked()
	service.mu.Unlock()
	if err != nil {
		t.Fatalf("registerAndSyncLocked() error = %v", err)
	}

	if strings.TrimSpace(remoteString(registerPayload, "device_id")) == "" {
		t.Fatalf("register payload missing device_id: %#v", registerPayload)
	}
	if len(registerPayload) != 1 {
		t.Fatalf("register payload should only contain device_id, got %#v", registerPayload)
	}

	status := service.Status()
	if !status.Enabled || !status.Registered || !status.Bound {
		t.Fatalf("Status() did not reflect registered phone server device: %#v", status)
	}
	if status.Device == nil {
		t.Fatal("Status() missing registered device")
	}
	// device_id is client-owned: the id the client registered with is retained,
	// not the server's dev_phone_server.
	if status.Device.DeviceID != remoteString(registerPayload, "device_id") {
		t.Fatalf("DeviceID = %q, want client permanent id %q", status.Device.DeviceID, remoteString(registerPayload, "device_id"))
	}
	if status.Device.UserID != "user_123" {
		t.Fatalf("UserID = %q, want user_123", status.Device.UserID)
	}
	if status.Device.User == nil || status.Device.User.Email != "user@example.local" {
		t.Fatalf("User = %#v, want phone server user identity", status.Device.User)
	}
	service.Disable()
}

func TestAgentServiceRegisterUsesForwardedUserAuthorization(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/register" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer forwarded_user" {
			t.Errorf("Authorization = %q, want forwarded user auth", got)
		}
		if got := r.Header.Get("X-Agent-Device-Token"); got != "" {
			t.Errorf("X-Agent-Device-Token = %q, want empty", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{
				"device_id": "dev_forwarded",
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	status, err := service.EnableWithAuthorization("Bearer forwarded_user")
	if err != nil {
		t.Fatalf("EnableWithAuthorization() error = %v", err)
	}
	service.mu.Lock()
	forwardedDeviceID := service.state.DeviceID
	service.mu.Unlock()
	// device_id is client-owned: must be the client's permanent id, not the
	// server's dev_forwarded.
	if !status.Enabled || status.Device == nil || status.Device.DeviceID != forwardedDeviceID || forwardedDeviceID == "" {
		t.Fatalf("status did not reflect forwarded auth registration: %#v", status)
	}
	service.Disable()
}

func TestAgentServiceRegisterUsesUserAccessTokenWithoutSecondaryDeviceCredential(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_user_only",
		RefreshToken: "refresh_user_only",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/register" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{
				"access_token": "user_access_token_is_not_device_token",
				"device_id":    "dev_user_token_only",
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	status, err := service.Enable()
	if err != nil {
		t.Fatalf("Enable() error = %v", err)
	}
	if !status.Registered || status.Device == nil {
		t.Fatalf("Enable() status = %#v, want registered device", status)
	}
	service.Disable()
}

func TestAgentServiceDisableWithReasonClearsRemoteState(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	deviceID := service.state.DeviceID
	service.state.Enabled = true
	service.state.Registered = true
	service.state.RemoteConnected = true
	service.state.Device = &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		Name:                  "disable-reason-device",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: true,
		AIControlEnabled:      true,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	service.mu.Unlock()

	status := service.DisableWithReason("auth_expired")
	if status.Enabled || status.Registered || status.Bound || status.Device != nil || status.RemoteConnected {
		t.Fatalf("DisableWithReason() status = %#v, want fully disconnected", status)
	}
	if status.SyncStatus != "auth_expired" {
		t.Fatalf("SyncStatus = %q, want auth_expired", status.SyncStatus)
	}
	if !strings.Contains(status.SyncMessage, "session expired") {
		t.Fatalf("SyncMessage = %q, want session expired", status.SyncMessage)
	}
}

func TestAgentServiceRejectsRemoteCommandsAfterDisable(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	deviceID := service.state.DeviceID
	service.state.Enabled = true
	service.state.Registered = true
	service.state.Device = &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		Name:                  "old-ws-device",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: true,
		AIControlEnabled:      true,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	service.mu.Unlock()
	service.DisableWithReason("auth_expired")

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":       "terminal.create",
		"session_id": "term_after_disable",
		"cwd":        os.TempDir(),
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "agent.error", func(event map[string]interface{}) bool {
		return strings.Contains(remoteString(event, "error"), "disabled")
	})
}

func TestAgentServiceUserJwtUnauthorizedPropagatesFromStatusSync(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})
	if err := auth.SaveUserInfo(&auth.UserInfo{AccessToken: "access_invalid", RefreshToken: "refresh_invalid", TokenType: "Bearer"}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/devices/register" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"device_id": "dev-invalid"})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/agent/status" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code":    http.StatusUnauthorized,
				"message": "user authorization expired",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL}})

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	deviceID := service.state.DeviceID
	service.state.Enabled = true
	service.state.Registered = true
	service.state.Device = &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		Name:                  "invalid-token-device",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: true,
		AIControlEnabled:      true,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	err := service.syncAgentInventoryLocked("test_user_jwt_invalid")
	service.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("syncAgentInventoryLocked() error = %v, want 401", err)
	}

	if service.Status().Registered {
		t.Fatal("401 status sync must not be reported as a healthy registered Agent")
	}
}

// TestAgentServiceSyncDoesNotResurrectAfterLogoutWithoutForwardedJwt locks in
// the fix for "user logs out but the agent reconnects on its own". After a
// logout the agent is sticky-disabled (LastSyncStatus=logout). Even if a stale
// JWT is still observable through a legacy/local
// fallback, a
// background sync (startup_sync / watchdog respawn / in-flight post-logout sync)
// arrives with NO forwarded JWT — the dashboard is logged out. That sync must
// NOT re-register the device. Only an explicitly forwarded JWT (a fresh login)
// may clear the sticky logout state.
func TestAgentServiceSyncDoesNotResurrectAfterLogoutWithoutForwardedJwt(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	registerCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/devices/register" {
			registerCalled = true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{
				"device_id": "dev_resurrected",
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL, APIServer: server.URL}})

	service := NewAgentService()
	// Simulate a previously-registered, online device.
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	service.state.Enabled = true
	service.state.Registered = true
	service.state.LastSyncStatus = "online"
	_ = service.saveStateLocked()
	service.mu.Unlock()

	// User logs out: Agent is disabled and the logout state is sticky.
	service.DisableWithReason("logout")

	// Simulate a stale JWT still observable through a legacy/local fallback.
	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "stale_access_after_logout",
		RefreshToken: "stale_refresh_after_logout",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	// Background sync with NO forwarded JWT — the post-logout self-resurrection
	// path (authHeader falls back to the agent's own stale cached JWT).
	if err := service.SyncNow(); err != nil {
		t.Fatalf("SyncNow() error = %v", err)
	}

	if registerCalled {
		t.Fatal("register endpoint was called after logout without a forwarded JWT — agent must not self-resurrect via a stale cached JWT")
	}
	status := service.Status()
	if status.Enabled || status.Registered || status.Bound {
		t.Fatalf("agent resurrected after logout: %#v, want sticky-disabled", status)
	}
}

// TestAgentServiceSyncReRegistersAfterLogoutWithForwardedJwt is the companion
// invariant: a sync that carries an explicitly forwarded JWT (the dashboard just
// authenticated the user again) MUST still clear the sticky logout state and
// re-register. Otherwise the logout fix would also break re-login.
//
// NET-01 语义辨明(2026-11-29 复审):本用例是「同账号重登录须照常重注册」形态,
// 不是跨账号换绑——logout 清掉了本地注册态(RegisteredUser=""),随后同一属主
// 重新登录,属主 userKey 与 JWT 一致,走的是 rebindGateLocked 的「无已绑定属主
// → 无换绑语义」放行分支,register 必须照常发出。跨账号形态(另一账号登录 →
// errRebindPending、register 零调用)由 TestAgentServiceRegisterAndSyncPendsRebindWhenUserChanges
// 与 agent_rebind_guard_test.go 钉住;「仍处绑定态的同账号 sync(属主回到自己
// 账号/同账号身份修正)照常 register 且清掉残留 pending」的 carve-out 由
// TestRebindGate_SameAccountSyncRegisters / TestRebindGate_OwnerReloginClearsPending
// 钉住,本用例不重复。
//
// 夹具纪律(两处都是复验坐实的 flake 根因,非语义改动):
//   - HOME 指向空目录:user-agent 运行时下 agentStatePath 走 UserStateDir()
//     =$HOME/.aliang,此前用例读到的是开发者真机 agent 的 agent_state.json
//     (与真机 agent 争写同一文件),且 register 后的 inventory sync 扫真机
//     ~/.codex、~/.claude 实测 23s,把用例窗口拉长到远超 15s 的
//     ScheduleBootReconnectFallback 宽限。
//   - 预置 wsConnecting=true:阻断 remoteConnectionLoop(EnsureRemoteConnection
//     按 already_active 返回),与 seedBoundAgent 同款。此前 loop 在 sync 返回
//     后立刻 dial→失败→setRemoteConnectionState 抢 s.mu,而 Status() 走
//     TryLock 锁忙降级读,拿到的是 logout 时存的「disabled」陈旧快照,断言
//     误报 "agent not re-registered"(独立复验 3 败/复跑 1 败的 flake 成分)。
func TestAgentServiceSyncReRegistersAfterLogoutWithForwardedJwt(t *testing.T) {
	// 本用例验证的是「转发的 JWT 清掉 sticky logout 并重新注册」——转发凭证是
	// user-agent 进程的概念(非 user-agent 运行时 resolveForwardedUserContextLocked
	// 不记忆显式传入的 header,EnsureRemoteConnection 随后读不到它)。此前测试
	// 没声明这个前提,靠前面用例泄漏的 AgentRuntimeEnv 才通过;单跑或在 Linux CI
	// 上(顺序不同)就失败。
	t.Setenv(AgentRuntimeEnv, "1")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	var registerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/devices/register" {
			registerCalls.Add(1)
			if got := r.Header.Get("Authorization"); got != "Bearer fresh_jwt_on_relogin" {
				t.Errorf("Authorization = %q, want Bearer fresh_jwt_on_relogin", got)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{
				"device_id": "dev_relogin",
			},
		})
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL, APIServer: server.URL}})

	service := NewAgentService()
	// 阻断 remoteConnectionLoop(见函数注释夹具纪律第二条)。
	service.wsMu.Lock()
	service.wsConnecting = true
	service.wsMu.Unlock()
	// User logs out: Agent is disabled and the logout state is sticky.
	service.DisableWithReason("logout")

	// Same owner logs back in; the dashboard forwards the fresh JWT.
	if err := service.SyncNowWithUserContext("Bearer fresh_jwt_on_relogin", ""); err != nil {
		t.Fatalf("SyncNowWithUserContext() error = %v", err)
	}
	if n := registerCalls.Load(); n != 1 {
		t.Fatalf("register endpoint called %d times for a re-login sync with a forwarded JWT, want exactly 1", n)
	}
	status := service.Status()
	if !status.Enabled || !status.Registered {
		t.Fatalf("agent not re-registered after re-login sync: %#v", status)
	}
	if status.SyncStatus == "logout" {
		t.Fatalf("sticky logout status survived a re-login sync: %#v", status)
	}
	// Logout left no stale pending rebind behind (same-account re-login is not a
	// rebind); the dashboard must not show a "confirm rebind" banner.
	service.mu.Lock()
	pending := service.state.PendingRebindUser
	service.mu.Unlock()
	if pending != "" {
		t.Fatalf("same-account re-login left PendingRebindUser=%q, want empty", pending)
	}

	// No remote loop was ever started (wsConnecting pre-set), so there is nothing
	// to drain: just persist the disabled state so no leaked goroutine races the
	// cache-dir reset in cleanup.
	service.wsMu.Lock()
	service.wsConnecting = false
	service.wsMu.Unlock()
	service.DisableWithReason("logout")
}

func TestAgentServiceKeepsForwardedAccessTokenInMemory(t *testing.T) {
	t.Setenv(AgentRuntimeEnv, "1")
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.SetSessionOwnerProcess(false)
	t.Cleanup(func() {
		auth.SetSessionOwnerProcess(true)
		cache.ResetCacheDirForTest()
	})

	service := NewAgentService()
	service.mu.Lock()
	_, _, changed := service.resolveForwardedUserContextLocked("Bearer access-1", "id:1")
	service.mu.Unlock()
	if !changed {
		t.Fatal("first forwarded access token was not recorded as changed")
	}
	if got := service.currentAccessToken(); got != "access-1" {
		t.Fatalf("currentAccessToken() = %q, want access-1", got)
	}

	// A stale auth-package snapshot must never override the owner-forwarded token
	// inside the user-agent process.
	auth.SetCurrentUserInfo(&auth.UserInfo{AccessToken: "stale-from-sqlite", TokenType: "Bearer"})
	service.mu.Lock()
	_, _, changed = service.resolveForwardedUserContextLocked("Bearer access-2", "id:1")
	service.mu.Unlock()
	if !changed {
		t.Fatal("rotated forwarded access token was not recorded as changed")
	}
	if got := service.currentAccessToken(); got != "access-2" {
		t.Fatalf("currentAccessToken() = %q, want access-2", got)
	}

	service.DisableWithReason("logout")
	if got := service.currentAccessToken(); got != "" {
		t.Fatalf("currentAccessToken() after logout = %q, want empty", got)
	}
}

// TestAgentServiceRegisterAuth401RecoversSessionBeforeWiping locks in the fix
// for "login expires very quickly". When the agent server returns 401 on the
// register call, the local user session must NOT be wiped immediately — a
// recovery refresh should be attempted first (the 401 may be a stale/expired
// JWT, not a truly dead session). Here the refresh token is still valid, so the
// session must survive.
func TestAgentServiceRegisterAuth401RecoversSessionBeforeWiping(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_about_to_be_rejected",
		RefreshToken: "refresh_still_valid",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/devices/register":
			// Agent server rejects the (stale) user JWT.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": "authentication_required"})
		case "/api/v1/auth/refresh":
			// But the refresh token is still valid → session is recoverable.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"data": map[string]interface{}{
					"access_token":  "access_recovered",
					"refresh_token": "refresh_rotated",
					"expires_in":    3600,
					"token_type":    "Bearer",
				},
			})
		case "/api/v1/user/profile":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"data": map[string]interface{}{
					"id": "1", "email": "x@y.z", "username": "x", "role": "admin", "status": "active",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: server.URL, APIServer: server.URL}})

	// Mirror the real flow: login precedes any register-401, so the authority is
	// Active when access is rejected (otherwise NotifyAccessRejected no-ops and
	// the SoftExpired coordinator bails before refreshing). Do NOT reset the
	// authority — its init-registered listeners must stay attached.
	auth.GetSessionAuthority().NotifyLoggedIn(&auth.UserInfo{})

	service := NewAgentService()
	// SyncNow triggers register → 401 → RecoverOrExpire → SoftExpired + async
	// recovery. The recovery refresh succeeds, so the session must survive with
	// a renewed token (recovery runs in a goroutine; poll for it).
	_ = service.SyncNow()

	deadline := time.Now().Add(3 * time.Second)
	var recovered *auth.UserInfo
	for time.Now().Before(deadline) {
		if u := auth.GetCurrentUserInfoOrLoad(); u != nil && u.AccessToken == "access_recovered" {
			recovered = u
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if recovered == nil {
		t.Fatal("session was not recovered after a register 401 with a valid refresh token — recovery refresh did not complete (session should survive, not wipe)")
	}
}

func TestRequestUserAgentSyncAfterAuthRequestsLocalUserAgentWithUserAuthorization(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	originalLocalUserAgentBaseURL := localUserAgentBaseURL
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
		sharedAgentServiceMu.Lock()
		sharedAgentService = nil
		sharedAgentServiceMu.Unlock()
		localUserAgentBaseURL = originalLocalUserAgentBaseURL
	})

	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken:  "access_direct",
		RefreshToken: "refresh_direct",
		TokenType:    "Bearer",
	}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	syncCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/sync" {
			http.NotFound(w, r)
			return
		}
		syncCalled = true
		if got := r.Header.Get(AgentForwardedAuthorizationHeader); got != "Bearer access_direct" {
			t.Errorf("%s = %q, want Bearer access_direct", AgentForwardedAuthorizationHeader, got)
		}
		if got := r.Header.Get("X-Agent-Device-Token"); got != "" {
			t.Errorf("X-Agent-Device-Token = %q, want empty", got)
		}
		if got := r.URL.Query().Get("reason"); got != "test_local_user_agent" {
			t.Errorf("reason = %q, want test_local_user_agent", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0,
			"data": map[string]interface{}{"status": "ok"},
		})
	}))
	defer server.Close()
	localUserAgentBaseURL = func() string { return server.URL }

	if err := RequestUserAgentSyncAfterAuth("test_local_user_agent"); err != nil {
		t.Fatalf("RequestUserAgentSyncAfterAuth() error = %v", err)
	}
	if !syncCalled {
		t.Fatal("local user-agent sync endpoint was not called")
	}
}

func TestSanitizeAgentEndpointRedactsAllCredentialQueryParameters(t *testing.T) {
	raw := "wss://agent.example/ws?token=device-secret&User-Token=user-secret&access_token=access-secret&authorization=bearer-secret&API-Key=api-secret&safe=value"
	got := sanitizeAgentEndpoint(raw)
	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"token", "User-Token", "access_token", "authorization", "API-Key"} {
		if value := parsed.Query().Get(key); value != "<redacted>" {
			t.Fatalf("%s = %q, want redacted", key, value)
		}
	}
	if value := parsed.Query().Get("safe"); value != "value" {
		t.Fatalf("safe query value = %q", value)
	}
}

func resetAgentAuthSyncCoordinatorForTest(t *testing.T) {
	t.Helper()
	originalAttempt := agentAuthSyncAttempt
	originalSleep := agentAuthSyncSleep
	originalRejectedHandler := agentAuthRejectedHandler
	originalOwner := auth.IsSessionOwnerProcess()
	agentAuthSyncStateMu.Lock()
	lastAgentSyncedAuth = ""
	agentAuthSyncStateMu.Unlock()
	agentAuthSyncGroup.Forget("session-owner-agent-sync")
	t.Cleanup(func() {
		agentAuthSyncAttempt = originalAttempt
		agentAuthSyncSleep = originalSleep
		agentAuthRejectedHandler = originalRejectedHandler
		auth.SetSessionOwnerProcess(originalOwner)
		auth.SetCurrentUserInfo(nil)
		agentAuthSyncStateMu.Lock()
		lastAgentSyncedAuth = ""
		agentAuthSyncStateMu.Unlock()
		agentAuthSyncGroup.Forget("session-owner-agent-sync")
	})
}

func TestSyncUserAgentAfterAuthWithRetryConvergesAfterAgentStarts(t *testing.T) {
	resetAgentAuthSyncCoordinatorForTest(t)
	auth.SetSessionOwnerProcess(true)
	auth.SetCurrentUserInfo(&auth.UserInfo{AccessToken: "access-retry", TokenType: "Bearer"})

	var attempts int
	agentAuthSyncAttempt = func(string) error {
		attempts++
		if attempts < 3 {
			return errors.New("dial tcp 127.0.0.1:56433: connect: connection refused")
		}
		return nil
	}
	agentAuthSyncSleep = func(time.Duration) {}

	if err := SyncUserAgentAfterAuthWithRetry("login"); err != nil {
		t.Fatalf("SyncUserAgentAfterAuthWithRetry() error = %v", err)
	}
	if attempts != 3 {
		t.Fatalf("sync attempts = %d, want 3", attempts)
	}
}

func TestSyncUserAgentAfterAuthWithRetryAbortsOnPrePushRefreshFailure(t *testing.T) {
	resetAgentAuthSyncCoordinatorForTest(t)
	origFresh := ensureFreshRegisterAuthHeaderForPush
	t.Cleanup(func() { ensureFreshRegisterAuthHeaderForPush = origFresh })
	// 过期 token 且刷新失败：推送必须中止，绝不把死 token 递给注册路径。
	ensureFreshRegisterAuthHeaderForPush = func() (string, error) {
		return "", errors.New("pre-push token refresh failed: dial tcp: connection refused")
	}

	var attempts int
	agentAuthSyncAttempt = func(string) error {
		attempts++
		return nil
	}
	agentAuthSyncSleep = func(time.Duration) {}

	err := SyncUserAgentAfterAuthWithRetry("login")
	if err == nil {
		t.Fatalf("SyncUserAgentAfterAuthWithRetry() error = nil, want pre-push refresh failure")
	}
	if attempts != 0 {
		t.Fatalf("sync attempts = %d, want 0 (push must not proceed with a stale token)", attempts)
	}
}

func TestSyncUserAgentAfterAuthWithRetryInvokesFreshnessGuardBeforePush(t *testing.T) {
	resetAgentAuthSyncCoordinatorForTest(t)
	origFresh := ensureFreshRegisterAuthHeaderForPush
	t.Cleanup(func() { ensureFreshRegisterAuthHeaderForPush = origFresh })
	var guardCalls int
	ensureFreshRegisterAuthHeaderForPush = func() (string, error) {
		guardCalls++
		return "Bearer access-guarded", nil
	}

	agentAuthSyncAttempt = func(string) error { return nil }
	agentAuthSyncSleep = func(time.Duration) {}

	if err := SyncUserAgentAfterAuthWithRetry("login"); err != nil {
		t.Fatalf("SyncUserAgentAfterAuthWithRetry() error = %v", err)
	}
	if guardCalls != 1 {
		t.Fatalf("freshness guard calls = %d, want 1", guardCalls)
	}
}

func TestSyncUserAgentAfterAuthWithRetryCoalescesConcurrentRefreshAndRestore(t *testing.T) {
	resetAgentAuthSyncCoordinatorForTest(t)
	auth.SetSessionOwnerProcess(true)
	auth.SetCurrentUserInfo(&auth.UserInfo{AccessToken: "access-shared", TokenType: "Bearer"})

	started := make(chan struct{})
	release := make(chan struct{})
	var attempts atomic.Int32
	agentAuthSyncAttempt = func(string) error {
		if attempts.Add(1) == 1 {
			close(started)
		}
		<-release
		return nil
	}

	errs := make(chan error, 2)
	go func() { errs <- SyncUserAgentAfterAuthWithRetry("session_refreshed") }()
	<-started
	go func() { errs <- SyncUserAgentAfterAuthWithRetry("restore_session") }()
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent sync error = %v", err)
		}
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("sync attempts = %d, want 1", got)
	}
}

func TestSyncUserAgentAfterAuthWithRetryDelegates401ToSessionOwner(t *testing.T) {
	resetAgentAuthSyncCoordinatorForTest(t)
	auth.SetSessionOwnerProcess(true)
	auth.SetCurrentUserInfo(&auth.UserInfo{AccessToken: "access-rejected", TokenType: "Bearer"})

	recovered := false
	agentAuthRejectedHandler = func() { recovered = true }
	agentAuthSyncAttempt = func(string) error {
		return &localUserAgentResponseError{
			StatusCode: http.StatusUnauthorized,
			Body:       `{"error":"authentication_required"}`,
		}
	}

	err := SyncUserAgentAfterAuthWithRetry("login")
	if err == nil {
		t.Fatal("SyncUserAgentAfterAuthWithRetry() error = nil, want 401")
	}
	if !recovered {
		t.Fatal("session owner recovery was not requested after forwarded authorization 401")
	}
}

func TestAgentServiceAppliesRemoteDeviceSettings(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	deviceID := service.state.DeviceID
	service.state.Enabled = true
	service.state.Registered = true
	service.state.Device = &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		Name:                  "before",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: true,
		AIControlEnabled:      true,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	service.mu.Unlock()

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type": "device.settings.updated",
		"device": map[string]interface{}{
			"id":                      "dev_remote",
			"device_id":               "dev_remote",
			"name":                    "remote-name",
			"status":                  "online",
			"bound_at":                "2026-06-10T00:00:00Z",
			"capabilities":            []interface{}{"terminal", "ai_chat"},
			"remote_terminal_enabled": false,
			"ai_control_enabled":      false,
		},
	}, func(interface{}) error { return nil })

	status := service.Status()
	if status.Device == nil {
		t.Fatal("Status() missing device after remote settings update")
	}
	// Remote settings must update name/capabilities/toggles but NOT the
	// device_id — that is client-owned and permanent (ignores dev_remote).
	if status.Device.DeviceID != deviceID || status.Device.Name != "remote-name" {
		t.Fatalf("device settings not applied (device_id must stay %q): %#v", deviceID, status.Device)
	}
	if status.Device.BoundAt != "2026-06-10T00:00:00Z" {
		t.Fatalf("BoundAt = %q, want cloud bound_at", status.Device.BoundAt)
	}
	if status.Device.RemoteTerminalEnabled || status.Device.AIControlEnabled {
		t.Fatalf("remote feature toggles not applied: %#v", status.Device)
	}
	if got := strings.Join(status.Device.Capabilities, ","); got != "terminal,ai_chat" {
		t.Fatalf("capabilities = %q, want terminal,ai_chat", got)
	}
	if status.SyncStatus != "settings_updated" {
		t.Fatalf("SyncStatus = %q, want settings_updated", status.SyncStatus)
	}
}

func TestAgentServiceRejectsRemoteCommandsWhenDeviceFeaturesDisabled(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	deviceID := service.state.DeviceID
	service.state.Enabled = true
	service.state.Registered = true
	service.state.Device = &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		Name:                  "disabled-device",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: false,
		AIControlEnabled:      false,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	service.mu.Unlock()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":       "terminal.create",
		"session_id": "term_disabled",
		"cwd":        os.TempDir(),
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "terminal.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_disabled" && strings.Contains(remoteString(event, "error"), "disabled")
	})

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_disabled",
		"project_path": os.TempDir(),
		"mode":         "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_disabled" && strings.Contains(remoteString(event, "error"), "disabled")
	})
}

func TestAgentServiceLaunchRejectsWhenRemoteTerminalDisabled(t *testing.T) {
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	deviceID := service.state.DeviceID
	service.state.Enabled = true
	service.state.Registered = true
	service.state.Device = &models.AgentDevice{
		ID:                    deviceID,
		DeviceID:              deviceID,
		Name:                  "disabled-device",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: false,
		AIControlEnabled:      true,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	service.mu.Unlock()

	_, err := service.Launch(models.AgentLaunchRequest{CommandLine: "go version"})
	if err == nil || !strings.Contains(err.Error(), "remote terminal is disabled") {
		t.Fatalf("Launch() error = %v, want remote terminal disabled", err)
	}
}

func TestAgentDeviceFeatureFlagsSerializeFalse(t *testing.T) {
	raw, err := json.Marshal(models.AgentDevice{
		ID:                    "dev_test",
		Name:                  "test",
		Platform:              agentPlatform(),
		RemoteTerminalEnabled: false,
		AIControlEnabled:      false,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("marshal device: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"remote_terminal_enabled":false`) {
		t.Fatalf("remote_terminal_enabled=false missing from JSON: %s", text)
	}
	if !strings.Contains(text, `"ai_control_enabled":false`) {
		t.Fatalf("ai_control_enabled=false missing from JSON: %s", text)
	}
}

func TestAgentDeviceFeatureFlagsDefaultEnabledForLegacyState(t *testing.T) {
	raw := []byte(`{"device":{"id":"dev_legacy","name":"legacy","platform":"darwin-arm64","bound_at":"2026-06-10T00:00:00Z"}}`)
	var state agentState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("unmarshal legacy state: %v", err)
	}

	applyAgentDeviceFeatureDefaults(raw, &state)

	if state.Device == nil {
		t.Fatal("device missing after unmarshal")
	}
	if !state.Device.RemoteTerminalEnabled {
		t.Fatal("legacy remote terminal flag should default to enabled")
	}
	if !state.Device.AIControlEnabled {
		t.Fatal("legacy AI control flag should default to enabled")
	}
}

func TestCurrentAgentWebSocketURLUsesDevServerPort(t *testing.T) {
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: "http://localhost:5174"}})

	got, err := currentAgentWebSocketURL()
	if err != nil {
		t.Fatalf("currentAgentWebSocketURL() error = %v", err)
	}
	if got != "ws://localhost:4000/ws/agent" {
		t.Fatalf("currentAgentWebSocketURL() = %q, want localhost:4000 ws URL", got)
	}
}

func TestAgentTerminalManagerShellSession(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	manager := newAgentTerminalManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":       "terminal.create",
		"session_id": "term_test",
		"cwd":        projectPath,
	}, writeJSON)

	waitForAgentEvent(t, &mu, &events, "terminal.created", func(event map[string]interface{}) bool {
		if event["session_id"] != "term_test" {
			return false
		}
		if agentNativePTYSupported() && event["pty"] != true {
			t.Fatalf("terminal.created pty = %#v, want true", event["pty"])
		}
		return true
	})

	command := "echo ALIANG_AGENT_TERMINAL_TEST\nexit\n"
	if runtime.GOOS == "windows" {
		command = "echo ALIANG_AGENT_TERMINAL_TEST\r\nexit\r\n"
	}
	manager.write(map[string]interface{}{
		"type":       "terminal.input",
		"session_id": "term_test",
		"data":       command,
	}, writeJSON)

	waitForAgentEvent(t, &mu, &events, "terminal.output", func(event map[string]interface{}) bool {
		return strings.Contains(remoteString(event, "data"), "ALIANG_AGENT_TERMINAL_TEST")
	})
	waitForAgentEvent(t, &mu, &events, "terminal.exit", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_test"
	})
}

func TestAgentTerminalManagerResizesPTY(t *testing.T) {
	if !agentNativePTYSupported() {
		t.Skip("native PTY is not supported on this platform")
	}

	projectPath := setupAgentExecutionProjectForTest(t)
	manager := newAgentTerminalManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":       "terminal.create",
		"session_id": "term_resize",
		"cwd":        projectPath,
		"rows":       31,
		"cols":       101,
	}, writeJSON)

	waitForAgentEvent(t, &mu, &events, "terminal.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_resize" && event["pty"] == true && remoteInt(event, "rows", 0) == 31 && remoteInt(event, "cols", 0) == 101
	})

	manager.resize(map[string]interface{}{
		"type":       "terminal.resize",
		"session_id": "term_resize",
		"rows":       33,
		"cols":       120,
	}, writeJSON)

	waitForAgentEvent(t, &mu, &events, "terminal.resized", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_resize" && event["pty"] == true && remoteInt(event, "rows", 0) == 33 && remoteInt(event, "cols", 0) == 120
	})
}

func TestAgentTerminalManagerRejectsUnsafeRemoteExecution(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	manager := newAgentTerminalManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":       "terminal.create",
		"session_id": "term_shell",
		"cwd":        projectPath,
		"shell":      "not-a-shell",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "terminal.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_shell" && strings.Contains(remoteString(event, "error"), "unsupported terminal shell")
	})

	manager.create(map[string]interface{}{
		"type":       "terminal.create",
		"session_id": "term_input",
		"cwd":        projectPath,
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "terminal.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_input"
	})
	manager.write(map[string]interface{}{
		"type":       "terminal.input",
		"session_id": "term_input",
		"data":       strings.Repeat("x", agentTerminalInputLimitBytes+1),
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "terminal.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "term_input" && strings.Contains(remoteString(event, "error"), "terminal.input exceeds")
	})
}

func writeFakeCodexAppServerForTest(t *testing.T, binDir string) string {
	t.Helper()
	codexPath := filepath.Join(binDir, "codex")
	if runtime.GOOS == "windows" {
		t.Skip("fake codex app-server shell is POSIX-only")
	}
	script := `#!/bin/sh
if [ "$1" != "app-server" ]; then
  echo "expected codex app-server, got: $*" >&2
  exit 2
fi
if [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi

mode="${ALIANG_FAKE_CODEX_MODE:-basic}"
thread_method="start"
thread_seen="0"

while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":0,"result":{"userAgent":"fake-codex","codexHome":"/tmp","platformFamily":"unix","platformOs":"macos"}}\n'
      ;;
    *'"method":"thread/resume"'*)
      thread_method="resume"
      if printf '%s' "$line" | grep -q 'codex-session-raw'; then
        thread_seen="1"
      fi
      if [ "$mode" = "resume_missing" ]; then
        printf '{"id":1,"error":{"code":-32000,"message":"thread not found"}}\n'
        exit 0
      fi
      printf '{"id":1,"result":{"thread":{"id":"thr_fake"},"model":"fake","modelProvider":"openai","serviceTier":null,"cwd":"%s","instructionSources":[],"approvalPolicy":"on-request","approvalsReviewer":"user","sandbox":{},"reasoningEffort":null}}\n' "$PWD"
      ;;
    *'"method":"thread/start"'*)
      thread_method="start"
      if [ "$mode" = "thread_error" ]; then
        printf '{"id":1,"error":{"code":-32600,"message":"thread/start.runtimeWorkspaceRoots requires experimentalApi capability"}}\n'
        exit 0
      fi
      printf '{"id":1,"result":{"thread":{"id":"thr_fake"},"model":"fake","modelProvider":"openai","serviceTier":null,"cwd":"%s","instructionSources":[],"approvalPolicy":"on-request","approvalsReviewer":"user","sandbox":{},"reasoningEffort":null}}\n' "$PWD"
      ;;
	    *'"method":"thread/goal/set"'*)
	      if printf '%s' "$line" | grep -q '"id":3' && printf '%s' "$line" | grep -q 'Ship native Goal'; then
	        printf '{"id":3,"result":{"goal":{"threadId":"thr_fake","objective":"Ship native Goal","status":"active","tokenBudget":null,"tokensUsed":0,"timeUsedSeconds":0,"createdAt":10,"updatedAt":10}}}\n'
	      elif printf '%s' "$line" | grep -q '"id":5' && printf '%s' "$line" | grep -q '"status":"complete"'; then
	        printf '{"id":5,"result":{"goal":{"threadId":"thr_fake","objective":"Ship native Goal","status":"complete","tokenBudget":null,"tokensUsed":125,"timeUsedSeconds":20,"createdAt":10,"updatedAt":30}}}\n'
	      elif printf '%s' "$line" | grep -q '"id":5' && printf '%s' "$line" | grep -q '"status":"blocked"'; then
	        printf '{"id":5,"result":{"goal":{"threadId":"thr_fake","objective":"Ship native Goal","status":"blocked","tokenBudget":null,"tokensUsed":125,"timeUsedSeconds":20,"createdAt":10,"updatedAt":30}}}\n'
	      else
	        printf '{"id":3,"error":{"code":-32602,"message":"unexpected native Goal request"}}\n'
	        exit 5
	      fi
	      ;;
	    *'"method":"thread/goal/get"'*)
	      printf '{"id":4,"result":{"goal":{"threadId":"thr_fake","objective":"Ship native Goal","status":"active","tokenBudget":null,"tokensUsed":100,"timeUsedSeconds":18,"createdAt":10,"updatedAt":25}}}\n'
	      ;;
    *'"method":"turn/start"'*)
      printf '{"id":2,"result":{"turn":{"id":"turn_fake"}}}\n'
      case "$mode" in
        approval)
          printf '{"method":"item/commandExecution/requestApproval","id":77,"params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"cmd_fake","startedAtMs":1,"reason":"needs shell","command":"git push","cwd":"%s","availableDecisions":["accept","acceptForSession","decline","cancel"]}}\n' "$PWD"
          ;;
        history)
          if [ "$thread_method" = "resume" ]; then
            text="SECOND_CONTEXT_OK"
          else
            text="FIRST ANSWER ALIANG_FIRST_ASSISTANT"
          fi
          printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"%s"}}\n' "$text"
          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
          exit 0
          ;;
        resume)
          prompt_seen="0"
          if printf '%s' "$line" | grep -q 'continue this imported session'; then
            prompt_seen="1"
          fi
          printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"METHOD:%s THREAD:%s PROMPT:%s PWD:%s"}}\n' "$thread_method" "$thread_seen" "$prompt_seen" "$PWD"
          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
          exit 0
          ;;
        structured)
          printf '{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"reason_struct","summaryIndex":0,"delta":"分析中"}}\n'
          printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thr_fake","turnId":"turn_fake","tokenUsage":{"last":{"inputTokens":120,"cachedInputTokens":20,"outputTokens":30,"reasoningOutputTokens":10,"totalTokens":150},"total":{"inputTokens":120,"cachedInputTokens":20,"outputTokens":30,"reasoningOutputTokens":10,"totalTokens":150},"modelContextWindow":200000}}}\n'
          printf '{"method":"turn/plan/updated","params":{"threadId":"thr_fake","turnId":"turn_fake","explanation":"执行计划","plan":[{"step":"检查代码","status":"completed"},{"step":"修复问题","status":"inProgress"}]}}\n'
          printf '{"method":"item/started","params":{"threadId":"thr_fake","turnId":"turn_fake","item":{"type":"commandExecution","id":"cmd_struct","command":["echo","hello"],"cwd":"%s"}}}\n' "$PWD"
          printf '{"method":"item/commandExecution/outputDelta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"cmd_struct","delta":"hello "}}\n'
          printf '{"method":"item/completed","params":{"threadId":"thr_fake","turnId":"turn_fake","item":{"type":"commandExecution","id":"cmd_struct","exitCode":0,"stdout":"hello world"}}}\n'
          printf '{"method":"item/started","params":{"threadId":"thr_fake","turnId":"turn_fake","item":{"type":"fileChange","id":"fc_struct","changes":[{"path":"%s/out.txt","kind":"edit","diff":"@@ -1,1 +1,2 @@\\n-old\\n+new\\n+newer\\n"}]}}}\n' "$PWD"
          printf '{"method":"item/completed","params":{"threadId":"thr_fake","turnId":"turn_fake","item":{"type":"fileChange","id":"fc_struct","changes":[{"path":"%s/out.txt","kind":"edit","diff":"@@ -1,1 +1,2 @@\\n-old\\n+new\\n+newer\\n"}]}}}\n' "$PWD"
          printf '{"method":"turn/diff/updated","params":{"threadId":"thr_fake","turnId":"turn_fake","diff":"diff --git a/out.txt b/out.txt"}}\n'
          printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"STRUCTURED_DONE"}}\n'
          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
          exit 0
          ;;
        steer)
          ;;
        user_input)
          printf '{"method":"item/tool/requestUserInput","id":88,"params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"input_fake","questions":[{"id":"strategy","header":"实现策略","question":"选择实现策略","options":[{"label":"稳健方案","description":"优先兼容"},{"label":"激进方案","description":"优先速度"}],"isOther":true}]}}\n'
          ;;
	        unknown_request)
	          printf '{"method":"item/tool/call","id":89,"params":{"threadId":"thr_fake","turnId":"turn_fake","tool":"unknown"}}\n'
	          ;;
	        goal_native)
	          printf '%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"native done\nALIANG_GOAL_REPORT: {\"schema_version\":1,\"outcome\":\"task_completed\",\"summary\":\"done\",\"evidence_refs\":[],\"completion_proposed\":true}"}}'
	          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
	          ;;
	        goal_native_failed)
	          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"failed","error":{"message":"native provider failed"}}}}\n'
	          ;;
        *)
          printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"ALIANG_FAKE_CODEX_OUTPUT"}}\n'
          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
          exit 0
          ;;
      esac
      ;;
    *'"id":77'*)
      if printf '%s' "$line" | grep -q '"decision":"accept'; then
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"APPROVED_OK"}}\n'
        printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
        exit 0
      fi
      printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"failed"}}}\n'
      exit 1
      ;;
    *'"id":88'*)
      if printf '%s' "$line" | grep -q '"answers"' && printf '%s' "$line" | grep -q '稳健方案'; then
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"USER_INPUT_OK"}}\n'
        printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
        exit 0
      fi
      exit 3
      ;;
    *'"id":89'*)
      if printf '%s' "$line" | grep -q '"code":-32601'; then
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"UNKNOWN_REQUEST_REJECTED"}}\n'
        printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
        exit 0
      fi
      exit 4
      ;;
    *'"method":"turn/steer"'*)
      if [ "$mode" = "steer" ]; then
        if printf '%s' "$line" | grep -q '"expectedTurnId":"turn_fake"' && printf '%s' "$line" | grep -q 'steer now'; then
          printf '{"id":"aliang_steer_101","result":{"turnId":"turn_fake"}}\n'
          printf '{"method":"item/agentMessage/delta","params":{"threadId":"thr_fake","turnId":"turn_fake","itemId":"msg_fake","delta":"STEER_APPLIED"}}\n'
          printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"completed"}}}\n'
          exit 0
        fi
        printf '{"id":"aliang_steer_101","error":{"code":"bad_steer","message":"bad steer payload"}}\n'
        printf '{"method":"turn/completed","params":{"threadId":"thr_fake","turn":{"id":"turn_fake","status":"failed","error":{"message":"bad steer"}}}}\n'
        exit 1
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(codexPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
	return codexPath
}

func TestAgentAIManagerCodexNativeGoalLifecycle(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "goal_native")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()
	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event := payload.(map[string]interface{})
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type": "ai.session.create", "session_id": "goal_native",
		"project_path": projectPath, "provider": "codex", "mode": "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "goal_native"
	})
	request := map[string]interface{}{
		"type": "ai.run.start", "session_id": "goal_native", "run_id": "run-native",
		"message_id": "message-native", "content": "execute native task", "provider": "codex",
		"goal_driver": "hybrid",
		"native_goal": map[string]interface{}{"provider": "codex", "objective": "Ship native Goal", "status": "active"},
	}
	for key, value := range testGoalIdentity() {
		request[key] = value
	}
	manager.runStart(request, writeJSON)
	bound := waitForAgentEvent(t, &mu, &events, models.AgentEventAISessionBound, func(event map[string]interface{}) bool {
		return event["session_id"] == "goal_native"
	})
	if remoteString(bound, "native_session_id") != "thr_fake" || remoteString(bound, "run_id") != "run-native" {
		t.Fatalf("Codex binding = %#v", bound)
	}
	done := waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "goal_native"
	})
	snapshot := mapIf(done["native_goal"])
	if snapshot == nil || remoteString(snapshot, "status") != "complete" || remoteInt(snapshot, "tokens_used", 0) != 125 {
		t.Fatalf("native Goal snapshot = %#v", done["native_goal"])
	}
	if report := mapIf(done["goal_report"]); report == nil || remoteString(report, "outcome") != "task_completed" {
		t.Fatalf("goal report = %#v", done["goal_report"])
	}
}

func TestAgentAIManagerCodexNativeGoalFailureClosesNativeState(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "goal_native_failed")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()
	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		mu.Lock()
		events = append(events, payload.(map[string]interface{}))
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type": "ai.session.create", "session_id": "goal_native_failed",
		"project_path": projectPath, "provider": "codex", "mode": "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", nil)
	request := map[string]interface{}{
		"type": "ai.run.start", "session_id": "goal_native_failed", "run_id": "run-native-failed",
		"message_id": "message-native-failed", "content": "execute native task", "provider": "codex",
		"goal_driver": "hybrid",
		"native_goal": map[string]interface{}{"provider": "codex", "objective": "Ship native Goal", "status": "active"},
	}
	for key, value := range testGoalIdentity() {
		request[key] = value
	}
	manager.runStart(request, writeJSON)
	failed := waitForAgentEvent(t, &mu, &events, "ai.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "goal_native_failed"
	})
	snapshot := mapIf(failed["native_goal"])
	if snapshot == nil || remoteString(snapshot, "status") != "blocked" {
		t.Fatalf("native Goal failure snapshot = %#v", failed["native_goal"])
	}
	if report := mapIf(failed["goal_report"]); report == nil || remoteString(report, "outcome") != "failed" {
		t.Fatalf("goal report = %#v", failed["goal_report"])
	}
}

func TestAgentAIManagerRunsFakeCodex(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "basic")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_test",
		"project_path": projectPath,
		"mode":         "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_test"
	})

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_test",
		"message_id": "msg_test",
		"content":    "hello fake codex",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.delta", func(event map[string]interface{}) bool {
		return strings.Contains(remoteString(event, "delta"), "ALIANG_FAKE_CODEX_OUTPUT")
	})
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_test" && event["message_id"] == "assistant_msg_test"
	})
}

func TestAgentAIManagerCodexThreadStartErrorSurfaces(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "thread_error")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_thread_error",
		"project_path": projectPath,
		"provider":     "codex",
		"mode":         "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_thread_error"
	})

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_thread_error",
		"message_id": "msg_thread_error",
		"content":    "hello broken codex",
	}, writeJSON)

	errEvent := waitForAgentEvent(t, &mu, &events, "ai.error", func(event map[string]interface{}) bool {
		errText := remoteString(event, "error")
		return event["session_id"] == "ai_thread_error" &&
			strings.Contains(errText, "Codex app-server thread/start failed") &&
			strings.Contains(errText, "experimentalApi capability")
	})
	if errEvent["message_id"] != "assistant_msg_thread_error" {
		t.Fatalf("message_id = %v, want assistant_msg_thread_error", errEvent["message_id"])
	}
	mu.Lock()
	defer mu.Unlock()
	for _, event := range events {
		if remoteString(event, "type") == "ai.run.started" && event["session_id"] == "ai_thread_error" {
			t.Fatalf("ai.run.started should not be emitted after thread/start failure: %#v", events)
		}
	}
}

func TestAgentAIManagerCodexSteerSendsTurnSteer(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "steer")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_steer",
		"project_path": projectPath,
		"provider":     "codex",
		"mode":         "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_steer"
	})

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_steer",
		"message_id": "msg_steer_root",
		"content":    "start and wait",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.run.started", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_steer"
	})

	manager.steer(map[string]interface{}{
		"type":       "ai.steer",
		"session_id": "ai_steer",
		"message_id": "msg_steer",
		"content":    "steer now",
	}, writeJSON)

	waitForAgentEvent(t, &mu, &events, "ai.steer.ack", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_steer" &&
			event["message_id"] == "msg_steer" &&
			remoteString(event, "result") == "queued"
	})
	waitForAgentEvent(t, &mu, &events, "ai.steer.ack", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_steer" &&
			event["message_id"] == "msg_steer" &&
			remoteString(event, "result") == "applied"
	})
	waitForAgentEvent(t, &mu, &events, "ai.delta", func(event map[string]interface{}) bool {
		return strings.Contains(remoteString(event, "delta"), "STEER_APPLIED")
	})
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_steer"
	})
}

func TestAgentAIManagerSteerRejectsUnsupportedAndNotRunning(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	manager := newAgentAIManager()
	defer manager.closeAll()
	mu, events, writer := captureAIWriter(t)

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_idle_steer",
		"project_path": projectPath,
		"provider":     "codex",
	}, writer)
	waitForAgentEvent(t, mu, events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_idle_steer"
	})
	manager.steer(map[string]interface{}{
		"type":       "ai.steer",
		"session_id": "ai_idle_steer",
		"message_id": "msg_idle_steer",
		"content":    "too early",
	}, writer)
	waitForAgentEvent(t, mu, events, "ai.steer.ack", func(event map[string]interface{}) bool {
		return event["message_id"] == "msg_idle_steer" &&
			remoteString(event, "result") == "not_running"
	})

	manager.mu.Lock()
	manager.sessions["ai_claude_steer"] = &agentAISession{
		id:          "ai_claude_steer",
		mode:        "agent",
		projectPath: projectPath,
		provider:    "claudecode",
		cancel:      func() {},
		runSeq:      1,
	}
	manager.mu.Unlock()
	manager.steer(map[string]interface{}{
		"type":       "ai.steer",
		"session_id": "ai_claude_steer",
		"message_id": "msg_claude_steer",
		"content":    "not supported",
	}, writer)
	waitForAgentEvent(t, mu, events, "ai.steer.ack", func(event map[string]interface{}) bool {
		return event["message_id"] == "msg_claude_steer" &&
			remoteString(event, "result") == "unsupported"
	})
}

func TestAgentAIManagerEmitsStructuredCodexEvents(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "structured")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		if event, ok := payload.(map[string]interface{}); ok {
			mu.Lock()
			events = append(events, event)
			mu.Unlock()
		}
		return nil
	}

	manager.create(map[string]interface{}{
		"type": "ai.session.create", "session_id": "ai_struct",
		"project_path": projectPath, "mode": "agent",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_struct"
	})

	manager.message(map[string]interface{}{
		"type": "ai.message", "session_id": "ai_struct",
		"message_id": "msg_struct", "content": "run it",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_struct"
	})

	commands := filterEvents(&mu, &events, "ai.command")
	if len(commands) != 3 {
		t.Fatalf("ai.command events = %d, want 3 (started+running+completed)", len(commands))
	}
	byStatus := map[string]map[string]interface{}{}
	for _, ev := range commands {
		byStatus[remoteString(ev, "status")] = ev
	}
	if started := byStatus["started"]; started == nil || remoteString(started, "command") != "echo hello" {
		t.Fatalf("ai.command started = %#v, want command echo hello", started)
	}
	if running := byStatus["running"]; running == nil || remoteString(running, "output_delta") != "hello " {
		t.Fatalf("ai.command running = %#v, want output delta", running)
	}
	if completed := byStatus["completed"]; completed == nil {
		t.Fatal("missing ai.command completed")
	} else {
		if remoteString(completed, "command") != "echo hello" {
			t.Fatalf("completed command = %q, want echo hello", remoteString(completed, "command"))
		}
		if code, ok := eventInt(completed, "exit_code"); !ok || code != 0 {
			t.Fatalf("completed exit_code = %v, want 0", completed["exit_code"])
		}
		if remoteString(completed, "output") != "hello world" {
			t.Fatalf("completed output = %q, want hello world", remoteString(completed, "output"))
		}
	}

	allFileChanges := filterEvents(&mu, &events, "ai.file_change")
	var fileChanges []map[string]interface{}
	for _, event := range allFileChanges {
		if remoteString(event, "item_id") == "fc_struct" {
			fileChanges = append(fileChanges, event)
		}
	}
	if len(fileChanges) != 1 {
		t.Fatalf("file change item events = %d, want 1; all=%+v", len(fileChanges), allFileChanges)
	}
	fc := fileChanges[0]
	if !strings.HasSuffix(remoteString(fc, "path"), "/out.txt") {
		t.Fatalf("file_change path = %q, want .../out.txt", remoteString(fc, "path"))
	}
	if remoteString(fc, "kind") != "edit" {
		t.Fatalf("file_change kind = %q, want edit", remoteString(fc, "kind"))
	}
	if added, ok := eventInt(fc, "added"); !ok || added != 2 {
		t.Fatalf("file_change added = %v, want 2", fc["added"])
	}
	if removed, ok := eventInt(fc, "removed"); !ok || removed != 1 {
		t.Fatalf("file_change removed = %v, want 1", fc["removed"])
	}
	if remoteString(fc, "diff") == "" {
		t.Fatal("file_change diff should be forwarded to the cloud")
	}
	thinking := filterEvents(&mu, &events, "ai.thinking")
	if len(thinking) != 1 || remoteString(thinking[0], "delta") != "分析中" {
		t.Fatalf("thinking events = %+v", thinking)
	}
	usage := filterEvents(&mu, &events, "ai.usage")
	if len(usage) != 1 {
		t.Fatalf("usage events = %+v", usage)
	}
	if input, ok := eventInt(usage[0], "input_tokens"); !ok || input != 120 {
		t.Fatalf("usage input_tokens = %v", usage[0]["input_tokens"])
	}
	if contextWindow, ok := eventInt(usage[0], "model_context_window"); !ok || contextWindow != 200000 {
		t.Fatalf("usage model_context_window = %v", usage[0]["model_context_window"])
	}
	tasks := filterEvents(&mu, &events, "ai.task")
	if len(tasks) != 1 {
		t.Fatalf("task events = %+v", tasks)
	}
	var turnDiff map[string]interface{}
	for _, event := range allFileChanges {
		if remoteString(event, "item_id") == "turn_diff" {
			turnDiff = event
			break
		}
	}
	if turnDiff == nil || remoteString(turnDiff, "diff") == "" {
		t.Fatalf("turn diff event = %+v", turnDiff)
	}
}

func filterEvents(mu *sync.Mutex, events *[]map[string]interface{}, eventType string) []map[string]interface{} {
	mu.Lock()
	defer mu.Unlock()
	out := make([]map[string]interface{}, 0)
	for _, ev := range *events {
		if remoteString(ev, "type") == eventType {
			out = append(out, ev)
		}
	}
	return out
}

// eventInt reads a numeric event field whether it is stored as a Go int (in-process
// writeJSON capture) or a float64 (after a JSON round-trip over the wire).
func eventInt(event map[string]interface{}, key string) (int, bool) {
	switch v := event[key].(type) {
	case int:
		return v, true
	case float64:
		return int(v), true
	}
	return 0, false
}

func TestAgentAIManagerPersistsCodexThreadAcrossTurns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell prompt inspection in this test is POSIX-only")
	}

	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "history")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_history",
		"project_path": projectPath,
		"provider":     "codex",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_history"
	})

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_history",
		"message_id": "msg_first",
		"content":    "ALIANG_FIRST_USER",
	}, writeJSON)
	firstDone := waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_history" && event["message_id"] == "assistant_msg_first"
	})
	if remoteString(firstDone, "source_session_id") != "thr_fake" || remoteString(firstDone, "codex_thread_id") != "thr_fake" {
		t.Fatalf("first done thread ids = %+v", firstDone)
	}
	manager.mu.Lock()
	resumeID := manager.sessions["ai_history"].resumeSessionID
	manager.mu.Unlock()
	if resumeID != "thr_fake" {
		t.Fatalf("resumeSessionID = %q, want thr_fake", resumeID)
	}

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_history",
		"message_id": "msg_second",
		"content":    "ALIANG_SECOND_USER",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.delta", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_history" && event["message_id"] == "assistant_msg_second" && strings.Contains(remoteString(event, "delta"), "SECOND_CONTEXT_OK")
	})
}

func TestAgentAIManagerResumesImportedCodexSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell prompt inspection in this test is POSIX-only")
	}

	projectPath := setupAgentExecutionProjectForTest(t)
	resolvedProjectPath := projectPath
	if resolved, err := filepath.EvalSymlinks(projectPath); err == nil {
		resolvedProjectPath = resolved
	}
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "resume")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":              "ai.session.create",
		"session_id":        "ai_imported",
		"project_path":      projectPath,
		"provider":          "codex",
		"resume_session_id": "codex-session-raw",
		"transcript": []interface{}{
			map[string]interface{}{"id": "msg_old", "role": "user", "content": "old local prompt"},
		},
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_imported" && event["resume_session_id"] == "codex-session-raw"
	})

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_imported",
		"message_id": "msg_resume",
		"content":    "continue this imported session",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_imported" && event["message_id"] == "assistant_msg_resume"
	})
	mu.Lock()
	var output strings.Builder
	for _, event := range events {
		if event["session_id"] == "ai_imported" && remoteString(event, "type") == "ai.delta" {
			output.WriteString(remoteString(event, "delta"))
		}
	}
	mu.Unlock()
	got := output.String()
	if !strings.Contains(got, "METHOD:resume") || !strings.Contains(got, "THREAD:1") || !strings.Contains(got, "PROMPT:1") || !strings.Contains(got, "PWD:"+resolvedProjectPath) {
		t.Fatalf("codex resume output = %q, want thread/resume, latest prompt, and project cwd", got)
	}
	if strings.Contains(got, "--color") {
		t.Fatalf("codex resume output = %q, want no unsupported color flag on resume", got)
	}
}

func TestAgentAIManagerCodexResumeMissingFallsBackFresh(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "resume_missing")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()
	mu, events, writer := captureAIWriter(t)
	manager.create(map[string]interface{}{
		"type":              "ai.session.create",
		"session_id":        "ai_resume_missing",
		"project_path":      projectPath,
		"provider":          "codex",
		"resume_session_id": "missing-thread",
		"transcript": []interface{}{
			map[string]interface{}{"id": "old", "role": "user", "content": "old context"},
		},
	}, writer)
	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_resume_missing",
		"message_id": "msg_resume_missing",
		"content":    "continue after fallback",
		"provider":   "codex",
	}, writer)
	done := waitForAgentEvent(t, mu, events, "ai.done", func(event map[string]interface{}) bool {
		return remoteString(event, "session_id") == "ai_resume_missing"
	})
	if remoteString(done, "source_session_id") != "thr_fake" {
		t.Fatalf("done = %+v, want fresh thr_fake", done)
	}
	manager.mu.Lock()
	resumeID := manager.sessions["ai_resume_missing"].resumeSessionID
	manager.mu.Unlock()
	if resumeID != "thr_fake" {
		t.Fatalf("resumeSessionID = %q, want thr_fake", resumeID)
	}
	if got := findAIEvents(mu, events, "ai.error"); len(got) != 0 {
		t.Fatalf("resume fallback emitted errors: %+v", got)
	}
}

func TestAgentAIManagerCodexRequestUserInputUsesOptionProtocol(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "user_input")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()
	mu, events, writer := captureAIWriter(t)
	manager.create(map[string]interface{}{
		"type": "ai.session.create", "session_id": "ai_user_input", "project_path": projectPath, "provider": "codex",
	}, writer)
	manager.message(map[string]interface{}{
		"type": "ai.message", "session_id": "ai_user_input", "message_id": "msg_user_input", "content": "ask me", "provider": "codex",
	}, writer)
	option := waitForAgentEvent(t, mu, events, "ai.option.request", func(event map[string]interface{}) bool {
		return remoteString(event, "session_id") == "ai_user_input"
	})
	if remoteString(option, "question_id") != "strategy" || remoteString(option, "question") != "选择实现策略" {
		t.Fatalf("option request = %+v", option)
	}
	manager.optionResponse(map[string]interface{}{
		"type": "ai.option.response", "session_id": "ai_user_input", "option_id": remoteString(option, "option_id"), "selected": []interface{}{"option_1"},
	}, writer)
	waitForAgentEvent(t, mu, events, "ai.delta", func(event map[string]interface{}) bool {
		return strings.Contains(remoteString(event, "delta"), "USER_INPUT_OK")
	})
	waitForAgentEvent(t, mu, events, "ai.done", func(event map[string]interface{}) bool {
		return remoteString(event, "session_id") == "ai_user_input"
	})
}

func TestAgentAIManagerCodexRejectsUnknownServerRequest(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "unknown_request")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()
	mu, events, writer := captureAIWriter(t)
	manager.create(map[string]interface{}{
		"type": "ai.session.create", "session_id": "ai_unknown_request", "project_path": projectPath, "provider": "codex",
	}, writer)
	manager.message(map[string]interface{}{
		"type": "ai.message", "session_id": "ai_unknown_request", "message_id": "msg_unknown", "content": "run", "provider": "codex",
	}, writer)
	waitForAgentEvent(t, mu, events, "ai.delta", func(event map[string]interface{}) bool {
		return strings.Contains(remoteString(event, "delta"), "UNKNOWN_REQUEST_REJECTED")
	})
}

func TestResolveNamedAgentAIToolIgnoresProviderPlaceholderModel(t *testing.T) {
	binDir := t.TempDir()
	claudeName := "claude"
	script := "#!/bin/sh\n"
	if runtime.GOOS == "windows" {
		claudeName = "claude.bat"
		script = "@echo off\r\n"
	}
	claudePath := filepath.Join(binDir, claudeName)
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tool, err := resolveNamedAgentAITool("claude", "你好", "claude", "", "claude-session-id")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	got := strings.Join(tool.args, " ")
	if strings.Contains(got, "--model claude") {
		t.Fatalf("claude args = %q, want provider placeholder model omitted", got)
	}
	if !strings.Contains(got, "--resume claude-session-id") {
		t.Fatalf("claude args = %q, want resume session id", got)
	}
}

func TestResolveNamedAgentAIToolDoesNotSlimClaudeHeadlessByDefault(t *testing.T) {
	binDir := t.TempDir()
	claudeName := "claude"
	script := "#!/bin/sh\n"
	if runtime.GOOS == "windows" {
		claudeName = "claude.bat"
		script = "@echo off\r\n"
	}
	claudePath := filepath.Join(binDir, claudeName)
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ALIANG_CLAUDE_HEADLESS_SLIM", "")
	t.Setenv("ALIANG_CLAUDE_HEADLESS_TOOLS", "")
	t.Setenv("ALIANG_CLAUDE_HEADLESS_ENABLE_MCP", "")

	tool, err := resolveNamedAgentAITool("claude", "hello", "", "", "")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	got := strings.Join(tool.args, " ")
	if strings.Contains(got, "--tools") || strings.Contains(got, "--strict-mcp-config") {
		t.Fatalf("claude args = %q, want no slim flags by default", got)
	}
}

func TestResolveNamedAgentAIToolClaudeHeadlessSlimStaysDisabledEvenWhenEnvSet(t *testing.T) {
	binDir := t.TempDir()
	claudeName := "claude"
	script := "#!/bin/sh\n"
	if runtime.GOOS == "windows" {
		claudeName = "claude.bat"
		script = "@echo off\r\n"
	}
	claudePath := filepath.Join(binDir, claudeName)
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// slim 已永久停用(会把 tools 砍到 6 个、清空 MCP, 导致被网关判为 openclaw):
	// 即使 env 显式开启, 也不应再注入 --tools / --strict-mcp-config。
	t.Setenv("ALIANG_CLAUDE_HEADLESS_SLIM", "1")
	t.Setenv("ALIANG_CLAUDE_HEADLESS_TOOLS", "")
	t.Setenv("ALIANG_CLAUDE_HEADLESS_ENABLE_MCP", "")

	tool, err := resolveNamedAgentAITool("claude", "hello", "", "", "")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	got := strings.Join(tool.args, " ")
	if strings.Contains(got, "--tools") || strings.Contains(got, "--strict-mcp-config") {
		t.Fatalf("claude args = %q, want NO slim flags even with ALIANG_CLAUDE_HEADLESS_SLIM=1 (slim disabled to keep full tool set)", got)
	}
}

func TestAgentAIManagerStreamsClaudeCodeTextDelta(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake claude in this test is POSIX-only")
	}

	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	script := `#!/bin/sh
printf '{"type":"system","subtype":"init","cwd":"ignored"}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"SECRET_THINKING"}}}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"你"}}}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"好"}}}\n'
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"你好"}]}}\n'
printf '{"type":"result","result":"你好"}\n'
`
	claudePath := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_claude_stream",
		"project_path": projectPath,
		"provider":     "claudecode",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_claude_stream"
	})

	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_claude_stream",
		"message_id": "msg_hello",
		"content":    "你好",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_claude_stream" && event["message_id"] == "assistant_msg_hello"
	})

	mu.Lock()
	var output strings.Builder
	for _, event := range events {
		if event["session_id"] == "ai_claude_stream" && remoteString(event, "type") == "ai.delta" {
			output.WriteString(remoteString(event, "delta"))
			if remoteString(event, "channel") != "assistant" {
				t.Fatalf("claude delta channel = %q, want assistant", remoteString(event, "channel"))
			}
		}
	}
	mu.Unlock()
	got := output.String()
	if got != "你好" {
		t.Fatalf("claude streamed output = %q, want only visible assistant text", got)
	}
	if strings.Contains(got, "SECRET_THINKING") || strings.Contains(got, "system") {
		t.Fatalf("claude streamed output leaked non-assistant event: %q", got)
	}
}

func TestAgentAIManagerStreamsClaudeStructuredEvents(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake claude in this test is POSIX-only")
	}
	projectPath := setupAgentExecutionProjectForTest(t)
	binDir := t.TempDir()
	script := `#!/bin/sh
printf '{"type":"system","subtype":"init","cwd":"ignored"}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"PLANNING_THOUGHT"}}}\n'
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"ok"},{"type":"tool_use","id":"call_b1","name":"Bash","input":{"command":"echo hi","cwd":"/repo"}},{"type":"tool_use","id":"call_w1","name":"Write","input":{"file_path":"/repo/x.txt","content":"alpha"}},{"type":"tool_use","id":"call_t1","name":"TodoWrite","input":{"todos":[{"content":"t1","status":"in_progress","activeForm":"doing t1"}]}}],"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3}}}\n'
printf '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call_b1","content":"hi","is_error":false}]}}\n'
printf '{"type":"result","result":"ok"}\n'
`
	claudePath := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		if event, ok := payload.(map[string]interface{}); ok {
			mu.Lock()
			events = append(events, event)
			mu.Unlock()
		}
		return nil
	}

	manager.create(map[string]interface{}{
		"type": "ai.session.create", "session_id": "ai_struct_claude",
		"project_path": projectPath, "provider": "claudecode",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_struct_claude"
	})
	manager.message(map[string]interface{}{
		"type": "ai.message", "session_id": "ai_struct_claude",
		"message_id": "msg_sc", "content": "go",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_struct_claude"
	})

	thinking := filterEvents(&mu, &events, "ai.thinking")
	if len(thinking) != 1 || remoteString(thinking[0], "delta") != "PLANNING_THOUGHT" {
		t.Fatalf("ai.thinking events = %#v, want one PLANNING_THOUGHT", thinking)
	}

	commands := filterEvents(&mu, &events, "ai.command")
	if len(commands) != 2 {
		t.Fatalf("ai.command events = %d, want 2 (started+completed)", len(commands))
	}
	var started, completed map[string]interface{}
	for _, ev := range commands {
		if remoteString(ev, "status") == "started" {
			started = ev
		}
		if remoteString(ev, "status") == "completed" {
			completed = ev
		}
	}
	if started == nil || remoteString(started, "command") != "echo hi" {
		t.Fatalf("ai.command started = %#v, want echo hi", started)
	}
	if completed == nil {
		t.Fatal("missing ai.command completed from tool_result")
	}
	if remoteString(completed, "command") != "echo hi" || remoteString(completed, "output") != "hi" {
		t.Fatalf("ai.command completed = %#v, want echo hi / hi", completed)
	}
	if code, _ := eventInt(completed, "exit_code"); code != 0 {
		t.Fatalf("completed exit_code = %v, want 0", completed["exit_code"])
	}

	fileChanges := filterEvents(&mu, &events, "ai.file_change")
	if len(fileChanges) != 1 {
		t.Fatalf("ai.file_change events = %d, want 1", len(fileChanges))
	}
	if got := remoteString(fileChanges[0], "path"); got != "/repo/x.txt" {
		t.Fatalf("file_change path = %q, want /repo/x.txt", got)
	}
	if added, _ := eventInt(fileChanges[0], "added"); added != 1 {
		t.Fatalf("file_change added = %v, want 1", fileChanges[0]["added"])
	}

	tasks := filterEvents(&mu, &events, "ai.task")
	if len(tasks) != 1 {
		t.Fatalf("ai.task events = %d, want 1", len(tasks))
	}
	taskList, ok := tasks[0]["tasks"].([]map[string]interface{})
	if !ok || len(taskList) != 1 || remoteString(taskList[0], "subject") != "t1" {
		t.Fatalf("ai.task tasks = %#v, want one subject t1", tasks[0]["tasks"])
	}

	usage := filterEvents(&mu, &events, "ai.usage")
	if len(usage) != 1 {
		t.Fatalf("ai.usage events = %d, want 1", len(usage))
	}
	if in, _ := eventInt(usage[0], "input_tokens"); in != 10 {
		t.Fatalf("usage input_tokens = %v, want 10", usage[0]["input_tokens"])
	}
	if out, _ := eventInt(usage[0], "output_tokens"); out != 5 {
		t.Fatalf("usage output_tokens = %v, want 5", usage[0]["output_tokens"])
	}
}

// TestAgentServiceDispatchLocalAIStreamsClaudeDeltas exercises the in-process
// dispatch path used by the in-app chat WebSocket: DispatchLocalAI must route
// ai.session.create / ai.message to the manager so the page receives the live
// ai.run.started -> ai.delta -> ai.done stream, exactly as it would over the
// remote agent link.
func TestAgentServiceDispatchLocalAIStreamsClaudeDeltas(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake claude in this test is POSIX-only")
	}

	projectPath := setupAgentExecutionProjectForTest(t)
	// resolveAgentAICWD no longer touches the authorized-dirs cache (display
	// cache, not an execution ACL); setupAgentExecutionProjectForTest clears it
	// on cleanup for the paths that still read it.
	binDir := t.TempDir()
	script := `#!/bin/sh
printf '{"type":"system","subtype":"init","cwd":"ignored"}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"SECRET"}}}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"你"}}}\n'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"好"}}}\n'
printf '{"type":"result","result":"你好"}\n'
`
	claudePath := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	svc := &AgentService{ai: newAgentAIManager()}
	defer svc.ai.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	svc.DispatchLocalAI(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "dispatch_local",
		"project_path": projectPath,
		"provider":     "claudecode",
		"mode":         "vibe",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "dispatch_local"
	})

	svc.DispatchLocalAI(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "dispatch_local",
		"message_id": "msg_dispatch",
		"content":    "你好",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.run.started", func(event map[string]interface{}) bool {
		return event["session_id"] == "dispatch_local"
	})
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "dispatch_local"
	})

	mu.Lock()
	var output strings.Builder
	sawStarted := false
	for _, event := range events {
		if event["session_id"] != "dispatch_local" {
			continue
		}
		switch remoteString(event, "type") {
		case "ai.run.started":
			sawStarted = true
		case "ai.delta":
			output.WriteString(remoteString(event, "delta"))
		}
	}
	mu.Unlock()

	if !sawStarted {
		t.Fatalf("expected ai.run.started before ai.done")
	}
	if got := output.String(); got != "你好" {
		t.Fatalf("dispatched streamed output = %q, want 你好", got)
	}
}

func TestAgentServiceDispatchLocalAIHandlesCodexAppServerApproval(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	defer func() {
		agentAuthorizedDirsMu.Lock()
		agentAuthorizedDirsCache = nil
		agentAuthorizedDirsMu.Unlock()
	}()
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "approval")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	svc := &AgentService{ai: newAgentAIManager()}
	defer svc.ai.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	svc.DispatchLocalAI(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "codex_approval",
		"project_path": projectPath,
		"provider":     "codex",
		"mode":         "vibe",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "codex_approval"
	})

	svc.DispatchLocalAI(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "codex_approval",
		"message_id": "msg_approval",
		"content":    "run a command",
	}, writeJSON)
	approval := waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "codex_approval" &&
			remoteString(event, "status") == "pending" &&
			remoteString(event, "kind") == models.AgentAIApprovalKindCommand &&
			remoteString(event, "command") == "git push"
	})

	svc.DispatchLocalAI(map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "codex_approval",
		"message_id":  remoteString(approval, "message_id"),
		"approval_id": remoteString(approval, "approval_id"),
		"decision":    "accept",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "codex_approval" &&
			remoteString(event, "approval_id") == remoteString(approval, "approval_id") &&
			remoteString(event, "status") == "resolved" &&
			remoteString(event, "decision") == models.AgentAIApprovalDecisionAccept
	})
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "codex_approval" && event["message_id"] == "assistant_msg_approval"
	})

	mu.Lock()
	var output strings.Builder
	for _, event := range events {
		if event["session_id"] == "codex_approval" && remoteString(event, "type") == "ai.delta" {
			output.WriteString(remoteString(event, "delta"))
		}
	}
	mu.Unlock()
	if got := output.String(); got != "APPROVED_OK" {
		t.Fatalf("codex approval output = %q, want APPROVED_OK", got)
	}
}

func TestAgentServiceDispatchLocalAIListsSlashCommandsByProvider(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	defer func() {
		agentAuthorizedDirsMu.Lock()
		agentAuthorizedDirsCache = nil
		agentAuthorizedDirsMu.Unlock()
	}()

	cmdDir := filepath.Join(projectPath, ".claude", "commands")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "demo.md"), []byte("---\ndescription: Demo command\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := &AgentService{ai: newAgentAIManager()}
	defer svc.ai.closeAll()

	listSlash := func(provider string) map[string]interface{} {
		var mu sync.Mutex
		var got map[string]interface{}
		writeJSON := func(payload interface{}) error {
			if event, ok := payload.(map[string]interface{}); ok {
				if remoteString(event, "type") == models.AgentEventSlashCommandsListResult {
					mu.Lock()
					got = event
					mu.Unlock()
				}
			}
			return nil
		}
		svc.DispatchLocalAI(map[string]interface{}{
			"type":         models.AgentEventSlashCommandsList,
			"request_id":   "req-" + provider,
			"project_path": projectPath,
			"provider":     provider,
		}, writeJSON)
		mu.Lock()
		defer mu.Unlock()
		return got
	}

	namesByProvider := func(result map[string]interface{}) map[string]string {
		out := map[string]string{}
		if result == nil {
			return out
		}
		cmds, _ := result["commands"].([]map[string]interface{})
		for _, c := range cmds {
			out[remoteString(c, "name")] = remoteString(c, "provider")
		}
		return out
	}

	claude := listSlash("claude")
	if claude == nil {
		t.Fatal("claude: expected slash.commands.list.result over the local AI stream")
	}
	claudeNames := namesByProvider(claude)
	if _, ok := claudeNames["demo"]; !ok {
		t.Errorf("claude result missing project command 'demo': %v", claudeNames)
	}
	for name, prov := range claudeNames {
		if prov != "claude" {
			t.Errorf("claude result entry %q has provider=%q, want claude", name, prov)
		}
	}

	codex := listSlash("codex")
	if codex == nil {
		t.Fatal("codex: expected slash.commands.list.result over the local AI stream")
	}
	codexNames := namesByProvider(codex)
	if _, ok := codexNames["model"]; !ok {
		t.Errorf("codex result missing builtin 'model': %v", codexNames)
	}
	if _, leaked := codexNames["demo"]; leaked {
		t.Errorf("codex result must not include the claude project command 'demo': %v", codexNames)
	}
	for name, prov := range codexNames {
		if prov != "codex" {
			t.Errorf("codex result entry %q has provider=%q, want codex", name, prov)
		}
	}
}

func TestAgentServiceRemoteAIApprovalResponseUnblocksCodexAppServer(t *testing.T) {
	t.Setenv(AgentRuntimeEnv, "1")
	projectPath := setupAgentExecutionProjectForTest(t)
	defer func() {
		agentAuthorizedDirsMu.Lock()
		agentAuthorizedDirsCache = nil
		agentAuthorizedDirsMu.Unlock()
	}()
	binDir := t.TempDir()
	writeFakeCodexAppServerForTest(t, binDir)
	t.Setenv("ALIANG_FAKE_CODEX_MODE", "approval")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	svc := &AgentService{
		terminal: newAgentTerminalManager(),
		ai:       newAgentAIManager(),
	}
	// The remote link gates every AI event behind remoteControlAllowed()
	// (Enabled + registered device + user JWT). The local dispatch path bypasses that gate, so
	// only this remote test must opt into the enabled state to reach ai.create.
	svc.mu.Lock()
	svc.state.Enabled = true
	svc.state.Registered = true
	svc.state.DeviceID = "dev_test"
	svc.storeForwardedCredential("Bearer test-user-jwt")
	svc.mu.Unlock()
	defer svc.ai.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	svc.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "remote_codex_approval",
		"project_path": projectPath,
		"provider":     "codex",
		"mode":         "vibe",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "remote_codex_approval"
	})

	svc.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":       "ai.message",
		"session_id": "remote_codex_approval",
		"message_id": "msg_remote_approval",
		"content":    "run a command",
	}, writeJSON)
	approval := waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "remote_codex_approval" &&
			remoteString(event, "status") == "pending" &&
			remoteString(event, "kind") == models.AgentAIApprovalKindCommand &&
			remoteString(event, "command") == "git push"
	})

	svc.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "remote_codex_approval",
		"message_id":  remoteString(approval, "message_id"),
		"approval_id": remoteString(approval, "approval_id"),
		"decision":    "accept",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "remote_codex_approval" &&
			remoteString(event, "approval_id") == remoteString(approval, "approval_id") &&
			remoteString(event, "status") == "resolved" &&
			remoteString(event, "decision") == models.AgentAIApprovalDecisionAccept
	})
	waitForAgentEvent(t, &mu, &events, "ai.done", func(event map[string]interface{}) bool {
		return event["session_id"] == "remote_codex_approval" && event["message_id"] == "assistant_msg_remote_approval"
	})

	mu.Lock()
	var output strings.Builder
	for _, event := range events {
		if event["session_id"] == "remote_codex_approval" && remoteString(event, "type") == "ai.delta" {
			output.WriteString(remoteString(event, "delta"))
		}
	}
	mu.Unlock()
	if got := output.String(); got != "APPROVED_OK" {
		t.Fatalf("remote codex approval output = %q, want APPROVED_OK", got)
	}

	mu.Lock()
	beforeDuplicate := len(events)
	mu.Unlock()
	svc.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "remote_codex_approval",
		"message_id":  remoteString(approval, "message_id"),
		"approval_id": remoteString(approval, "approval_id"),
		"decision":    "decline",
	}, writeJSON)

	mu.Lock()
	defer mu.Unlock()
	for _, event := range events[beforeDuplicate:] {
		if remoteString(event, "type") == models.AgentEventAIStatus && remoteString(event, "status") == "approval_not_found" {
			t.Fatalf("duplicate approval response emitted approval_not_found: %#v", event)
		}
		if remoteString(event, "type") == models.AgentEventAIError {
			t.Fatalf("duplicate approval response emitted error: %#v", event)
		}
	}
}

func TestAgentAIManagerRoutesDuplicateApprovalIDsBySession(t *testing.T) {
	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	type approvalResult struct {
		response agentAIApprovalResponse
		err      error
	}
	ctxA, cancelA := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelA()
	ctxB, cancelB := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelB()
	resultA := make(chan approvalResult, 1)
	resultB := make(chan approvalResult, 1)

	go func() {
		response, err := manager.requestApproval(ctxA, agentAIRun{
			sessionID: "approval_session_a",
			messageID: "msg_a",
			runSeq:    1,
			provider:  "codex",
		}, writeJSON, agentAIApprovalRequest{
			ID:   "same_approval_id",
			Kind: models.AgentAIApprovalKindCommand,
		})
		resultA <- approvalResult{response: response, err: err}
	}()
	go func() {
		response, err := manager.requestApproval(ctxB, agentAIRun{
			sessionID: "approval_session_b",
			messageID: "msg_b",
			runSeq:    1,
			provider:  "codex",
		}, writeJSON, agentAIApprovalRequest{
			ID:   "same_approval_id",
			Kind: models.AgentAIApprovalKindCommand,
		})
		resultB <- approvalResult{response: response, err: err}
	}()

	waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "approval_session_a" &&
			remoteString(event, "approval_id") == "same_approval_id" &&
			remoteString(event, "status") == "pending"
	})
	waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "approval_session_b" &&
			remoteString(event, "approval_id") == "same_approval_id" &&
			remoteString(event, "status") == "pending"
	})

	manager.approval(map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "approval_session_b",
		"approval_id": "same_approval_id",
		"decision":    "decline",
	}, writeJSON)
	select {
	case result := <-resultB:
		if result.err != nil {
			t.Fatalf("session B approval error = %v", result.err)
		}
		if result.response.Decision != models.AgentAIApprovalDecisionDecline {
			t.Fatalf("session B decision = %q, want decline", result.response.Decision)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for session B approval result")
	}
	select {
	case result := <-resultA:
		t.Fatalf("session A was resolved by session B response: %#v", result)
	case <-time.After(100 * time.Millisecond):
	}

	manager.approval(map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "approval_session_a",
		"approval_id": "same_approval_id",
		"decision":    "accept",
	}, writeJSON)
	select {
	case result := <-resultA:
		if result.err != nil {
			t.Fatalf("session A approval error = %v", result.err)
		}
		if result.response.Decision != models.AgentAIApprovalDecisionAccept {
			t.Fatalf("session A decision = %q, want accept", result.response.Decision)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for session A approval result")
	}
}

func TestAgentServiceHandleAIApprovalHookRoundTrip(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	svc := &AgentService{ai: newAgentAIManager()}
	defer svc.ai.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	svc.ai.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "hook_session",
		"project_path": projectPath,
		"provider":     "claudecode",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "hook_session"
	})

	_, runCancel := context.WithCancel(context.Background())
	defer runCancel()
	svc.ai.mu.Lock()
	session := svc.ai.sessions["hook_session"]
	if session == nil {
		svc.ai.mu.Unlock()
		t.Fatal("hook_session was not created")
	}
	session.cancel = runCancel
	session.activeWriter = writeJSON
	session.approvalToken = "token-hook"
	session.runSeq = 1
	svc.ai.mu.Unlock()

	type hookResult struct {
		response map[string]interface{}
		err      error
	}
	hookCtx, cancelHook := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelHook()
	resultCh := make(chan hookResult, 1)
	go func() {
		response, err := svc.HandleAIApprovalHook(hookCtx, "hook_session", "msg_hook", "token-hook", map[string]interface{}{
			"tool_name":         "Bash",
			"permission_prompt": "Needs shell access",
			"tool_input": map[string]interface{}{
				"command": "git push",
			},
		})
		resultCh <- hookResult{response: response, err: err}
	}()

	approval := waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "hook_session" &&
			remoteString(event, "message_id") == "assistant_msg_hook" &&
			remoteString(event, "kind") == models.AgentAIApprovalKindCommand &&
			remoteString(event, "command") == "git push"
	})
	svc.DispatchLocalAI(map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "hook_session",
		"approval_id": remoteString(approval, "approval_id"),
		"decision":    "accept",
	}, writeJSON)

	select {
	case result := <-resultCh:
		if result.err != nil {
			t.Fatalf("HandleAIApprovalHook() error = %v", result.err)
		}
		hookOutput, _ := result.response["hookSpecificOutput"].(map[string]interface{})
		if remoteString(hookOutput, "hookEventName") != "PermissionRequest" {
			t.Fatalf("hookEventName = %#v, want PermissionRequest", hookOutput["hookEventName"])
		}
		decision, _ := hookOutput["decision"].(map[string]interface{})
		if remoteString(decision, "behavior") != "allow" {
			t.Fatalf("decision.behavior = %#v, want allow", decision["behavior"])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approval hook response")
	}
}

func TestAgentServiceHandleAIPreToolUseApprovalHookRoundTrip(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	svc := &AgentService{ai: newAgentAIManager()}
	defer svc.ai.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	svc.ai.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "pretool_session",
		"project_path": projectPath,
		"provider":     "claudecode",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "pretool_session"
	})

	_, runCancel := context.WithCancel(context.Background())
	defer runCancel()
	svc.ai.mu.Lock()
	session := svc.ai.sessions["pretool_session"]
	if session == nil {
		svc.ai.mu.Unlock()
		t.Fatal("pretool_session was not created")
	}
	session.cancel = runCancel
	session.activeWriter = writeJSON
	session.approvalToken = "token-pretool"
	session.runSeq = 1
	svc.ai.mu.Unlock()

	type hookResult struct {
		response map[string]interface{}
		err      error
	}
	hookCtx, cancelHook := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelHook()
	resultCh := make(chan hookResult, 1)
	go func() {
		response, err := svc.HandleAIApprovalHook(hookCtx, "pretool_session", "msg_pretool", "token-pretool", map[string]interface{}{
			"hook_event_name": "PreToolUse",
			"tool_name":       "Bash",
			"tool_input": map[string]interface{}{
				"command": "git push",
			},
		})
		resultCh <- hookResult{response: response, err: err}
	}()

	approval := waitForAgentEvent(t, &mu, &events, "ai.approval.request", func(event map[string]interface{}) bool {
		return event["session_id"] == "pretool_session" &&
			remoteString(event, "message_id") == "assistant_msg_pretool" &&
			remoteString(event, "kind") == models.AgentAIApprovalKindCommand &&
			remoteString(event, "command") == "git push"
	})
	svc.DispatchLocalAI(map[string]interface{}{
		"type":        "ai.approval.response",
		"session_id":  "pretool_session",
		"approval_id": remoteString(approval, "approval_id"),
		"decision":    "accept",
	}, writeJSON)

	select {
	case result := <-resultCh:
		if result.err != nil {
			t.Fatalf("HandleAIApprovalHook() error = %v", result.err)
		}
		hookOutput, _ := result.response["hookSpecificOutput"].(map[string]interface{})
		if remoteString(hookOutput, "hookEventName") != "PreToolUse" {
			t.Fatalf("hookEventName = %#v, want PreToolUse", hookOutput["hookEventName"])
		}
		if remoteString(hookOutput, "permissionDecision") != "allow" {
			t.Fatalf("permissionDecision = %#v, want allow", hookOutput["permissionDecision"])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approval hook response")
	}
}

func TestGoalApprovalHookUsesProtocolIdentityInsteadOfSessionPrefix(t *testing.T) {
	setupAgentPolicyTestEnv(t)
	projectPath := setupAgentExecutionProjectForTest(t)
	manager := newAgentAIManager()
	svc := &AgentService{ai: manager}
	manager.service = svc
	defer manager.closeAll()

	mu, events, writer := captureAIWriter(t)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager.sessions["ai_goal_actual"] = &agentAISession{
		id:            "ai_goal_actual",
		projectPath:   projectPath,
		provider:      "claudecode",
		cancel:        cancel,
		activeWriter:  writer,
		approvalToken: "goal-token",
		runSeq:        1,
		activeRunID:   "goal-run-1",
		goalIdentity: map[string]interface{}{
			"goal_id":     "goal-1",
			"goal_run_id": "goal-run-1",
		},
	}

	response, err := manager.handleClaudeApprovalHook(
		context.Background(),
		"ai_goal_actual",
		"assistant_goal:goal-run-1",
		"goal-token",
		map[string]interface{}{
			"hook_event_name": "PreToolUse",
			"tool_name":       "Bash",
			"tool_input": map[string]interface{}{
				"command": "cat /etc/passwd",
			},
		},
	)
	if err != nil {
		t.Fatalf("handleClaudeApprovalHook() error = %v", err)
	}
	hookOutput, _ := response["hookSpecificOutput"].(map[string]interface{})
	if remoteString(hookOutput, "permissionDecision") != "allow" {
		t.Fatalf("permissionDecision = %#v, want allow", hookOutput["permissionDecision"])
	}
	if got := findAIEvents(mu, events, models.AgentEventAIApprovalRequest); len(got) != 0 {
		t.Fatalf("Goal hook escalated to cloud approval: %#v", got)
	}
}

func TestNewGoalRunPreemptsStuckRunAndClearsApproval(t *testing.T) {
	manager := newAgentAIManager()
	mu, events, writer := captureAIWriter(t)
	runCtx, cancel := context.WithCancel(context.Background())
	manager.sessions["ai_goal_actual"] = &agentAISession{
		id:           "ai_goal_actual",
		cancel:       cancel,
		activeWriter: writer,
		runSeq:       1,
		activeRunID:  "goal-run-old",
	}
	registerPendingApproval(manager, "ai_goal_actual", "approval-old", 1)
	go func() {
		<-runCtx.Done()
		manager.clearRunning("ai_goal_actual", 1, writer)
	}()

	err := manager.preemptForGoalRun(
		"ai_goal_actual",
		"goal-run-new",
		map[string]interface{}{"goal_id": "goal-1", "goal_run_id": "goal-run-new"},
		time.Second,
	)
	if err != nil {
		t.Fatalf("preemptForGoalRun() error = %v", err)
	}
	manager.mu.Lock()
	session := manager.sessions["ai_goal_actual"]
	stillRunning := session != nil && session.cancel != nil
	_, approvalPending := manager.approvals[agentAIApprovalMapKey("ai_goal_actual", "approval-old")]
	manager.mu.Unlock()
	if stillRunning || approvalPending {
		t.Fatalf("preemption left state running=%t approvalPending=%t", stillRunning, approvalPending)
	}
	cancelled := lastAIEvent(mu, events, models.AgentEventAIApprovalCancelled)
	if cancelled == nil || remoteString(cancelled, "reason") != "goal_run_preempted" {
		t.Fatalf("approval cancellation = %#v", cancelled)
	}
}

func TestStopRunIDFenceDoesNotCancelNewerRun(t *testing.T) {
	manager := newAgentAIManager()
	_, _, writer := captureAIWriter(t)
	var cancelled atomic.Bool
	manager.sessions["ai_goal_actual"] = &agentAISession{
		id:           "ai_goal_actual",
		cancel:       func() { cancelled.Store(true) },
		activeWriter: writer,
		runSeq:       2,
		activeRunID:  "goal-run-new",
	}

	manager.stop(map[string]interface{}{
		"session_id": "ai_goal_actual",
		"run_id":     "goal-run-old",
	}, writer)
	if cancelled.Load() {
		t.Fatal("stale ai.stop cancelled the newer Goal run")
	}
}

func TestApprovalRequestWriteRetriesTransientDisconnect(t *testing.T) {
	attempts := 0
	writer := func(interface{}) error {
		attempts++
		if attempts < 3 {
			return errors.New("remote writer unavailable")
		}
		return nil
	}
	err := writeAgentAIApprovalRequest(
		context.Background(),
		writer,
		map[string]interface{}{"type": models.AgentEventAIApprovalRequest},
		3,
		time.Millisecond,
	)
	if err != nil {
		t.Fatalf("writeAgentAIApprovalRequest() error = %v", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

func TestGoalErrorIncludesImmediateProviderFailureInReport(t *testing.T) {
	mu, events, writer := captureAIWriter(t)
	emitter := newAgentAIRunEmitter(agentAIRun{
		runID: "goal-run-1",
		goalIdentity: map[string]interface{}{
			"goal_id":     "goal-1",
			"goal_run_id": "goal-run-1",
		},
	}, writer)
	if err := emitter.emit(map[string]interface{}{
		"type":  models.AgentEventAIError,
		"error": "ai session is already running",
	}); err != nil {
		t.Fatalf("emit() error = %v", err)
	}
	failed := lastAIEvent(mu, events, models.AgentEventAIError)
	report, _ := failed["goal_report"].(map[string]interface{})
	if !strings.Contains(remoteString(report, "output"), "already running") {
		t.Fatalf("goal_report.output = %#v", report["output"])
	}
}

func TestClaudeCodeToolFallsBackToClaudeBinary(t *testing.T) {
	binDir := t.TempDir()
	script := "#!/bin/sh\nprintf 'fallback-ok\\n'\n"
	claudePath := filepath.Join(binDir, "claude")
	if runtime.GOOS == "windows" {
		claudePath = filepath.Join(binDir, "claude.bat")
		script = "@echo off\r\necho fallback-ok\r\n"
	}
	if err := os.WriteFile(claudePath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tool, err := resolveNamedAgentAITool("claudecode", "你好", "", "", "")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	if tool.id != "claudecode" {
		t.Fatalf("tool.id = %q, want claudecode", tool.id)
	}
	if !strings.Contains(strings.Join(tool.args, " "), "--output-format stream-json") {
		t.Fatalf("claudecode args = %v, want stream-json output", tool.args)
	}
}

// TestCodexEffortSuffixApplied locks in the codex reasoning-effort mechanism:
// effort is conveyed to the codex CLI as a `<base>-<effort>` model-name suffix
// (the downstream gateway derives reasoning_effort from it). The suffix is
// applied AFTER normalization and never doubled.
func TestCodexEffortSuffixApplied(t *testing.T) {
	binDir := t.TempDir()
	script := "#!/bin/sh\nprintf 'codex-ok\\n'\n"
	codexPath := filepath.Join(binDir, "codex")
	if runtime.GOOS == "windows" {
		codexPath = filepath.Join(binDir, "codex.bat")
		script = "@echo off\r\necho codex-ok\r\n"
	}
	if err := os.WriteFile(codexPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// 1) effort appended to base model.
	tool, err := resolveNamedAgentAITool("codex", "你好", "gpt-5.4", "xhigh", "")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	joined := strings.Join(tool.args, " ")
	if !strings.Contains(joined, "--model gpt-5.4-xhigh") {
		t.Fatalf("codex args = %v, want --model gpt-5.4-xhigh", tool.args)
	}

	// 2) double-suffix guard: a model already carrying a suffix is left alone.
	tool2, err := resolveNamedAgentAITool("codex", "你好", "gpt-5.4-xhigh", "high", "")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	joined2 := strings.Join(tool2.args, " ")
	if strings.Contains(joined2, "gpt-5.4-xhigh-high") {
		t.Fatalf("codex args = %v, suffix double-applied", tool2.args)
	}
	if !strings.Contains(joined2, "--model gpt-5.4-xhigh") {
		t.Fatalf("codex args = %v, want --model gpt-5.4-xhigh (preserved)", tool2.args)
	}

	// 3) empty effort → no suffix (base model forwarded as-is).
	tool3, err := resolveNamedAgentAITool("codex", "你好", "gpt-5.4", "", "")
	if err != nil {
		t.Fatalf("resolveNamedAgentAITool() error = %v", err)
	}
	joined3 := strings.Join(tool3.args, " ")
	if !strings.Contains(joined3, "--model gpt-5.4") {
		t.Fatalf("codex args = %v, want --model gpt-5.4", tool3.args)
	}
}

func TestAgentAIManagerRejectsUnsafeRemoteExecution(t *testing.T) {
	projectPath := setupAgentExecutionProjectForTest(t)
	manager := newAgentAIManager()
	defer manager.closeAll()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_provider",
		"project_path": projectPath,
		"provider":     "danger",
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_provider" && strings.Contains(remoteString(event, "error"), "unsupported AI provider")
	})

	manager.create(map[string]interface{}{
		"type":         "ai.session.create",
		"session_id":   "ai_message_limit",
		"project_path": projectPath,
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.session.created", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_message_limit"
	})
	manager.message(map[string]interface{}{
		"type":       "ai.message",
		"session_id": "ai_message_limit",
		"message_id": "msg_big",
		"content":    strings.Repeat("x", agentAIMessageLimitBytes+1),
	}, writeJSON)
	waitForAgentEvent(t, &mu, &events, "ai.error", func(event map[string]interface{}) bool {
		return event["session_id"] == "ai_message_limit" && strings.Contains(remoteString(event, "error"), "ai.message exceeds")
	})
}

func TestAgentProtocolContractDefinesRemoteFlow(t *testing.T) {
	contract := models.DefaultAgentProtocolContract()
	if contract.Version == "" {
		t.Fatal("protocol version is empty")
	}
	if len(contract.HTTP) != 3 || contract.HTTP[0].Path != models.AgentHTTPRegisterEndpoint || contract.HTTP[1].Path != models.AgentHTTPStatusSyncEndpoint || contract.HTTP[2].Path != "/api/agent/disable" {
		t.Fatalf("HTTP contract = %#v, want register, status sync, and local disable endpoints", contract.HTTP)
	}
	if got := strings.Join(contract.HTTP[0].RequestFields, ","); got != "device_id" {
		t.Fatalf("register request fields = %q, want device_id", got)
	}
	if !strings.Contains(contract.HTTP[0].Auth, "user_access_token") {
		t.Fatalf("register auth = %q, want user auth", contract.HTTP[0].Auth)
	}
	if !strings.Contains(contract.HTTP[1].Auth, "user_access_token") {
		t.Fatalf("status sync auth = %q, want user JWT auth", contract.HTTP[1].Auth)
	}
	if !stringSliceContains(contract.HTTP[2].RequestFields, "reason?") {
		t.Fatalf("disable request fields = %#v, want optional reason", contract.HTTP[2].RequestFields)
	}
	if !stringSliceContains(contract.HTTP[1].RequestFields, "projects") || !stringSliceContains(contract.HTTP[1].RequestFields, "vibe_sessions") {
		t.Fatalf("status sync fields = %#v, want projects and vibe_sessions", contract.HTTP[1].RequestFields)
	}
	if contract.WebSocket.Path != models.AgentWSEndpoint || !strings.Contains(contract.WebSocket.Auth, "user_access_token") {
		t.Fatalf("websocket contract = %#v, want user JWT websocket", contract.WebSocket)
	}
	if !protocolEventsContain(contract.WebSocket.ServerSends, models.AgentEventTerminalResize) {
		t.Fatal("protocol missing terminal.resize server event")
	}
	if !protocolEventsContain(contract.WebSocket.ClientSends, models.AgentEventAIDelta) {
		t.Fatal("protocol missing ai.delta client stream event")
	}
}

func TestAgentHelloPayloadIncludesProjectsAndVibeSessionSummaries(t *testing.T) {
	// authorized-dirs 缓存清理:本测试经 agentHelloPayload 把 temp 项目目录
	// 灌进全局 agentAuthorizedDirsCache,不清理会毒化后续终端族测试
	// (fallback cwd 拿到已删路径 → create 失败 → S6 terminal_limit 竞态翻车,
	// 2026-12-04 全量套件实锤)。照 dispatch 族 :2974 同款惯例。
	t.Cleanup(func() {
		agentAuthorizedDirsMu.Lock()
		agentAuthorizedDirsCache = nil
		agentAuthorizedDirsMu.Unlock()
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	codexProject := filepath.Join(home, "work", "codex-project")
	claudeProject := filepath.Join(home, "work", "claude-project")
	if err := os.MkdirAll(filepath.Join(codexProject, ".git"), 0o700); err != nil {
		t.Fatalf("mkdir codex project: %v", err)
	}
	if err := os.MkdirAll(claudeProject, 0o700); err != nil {
		t.Fatalf("mkdir claude project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(codexProject, "go.mod"), []byte("module codex-project\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(codexProject, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}

	// 2026-11-26 时间窗后清单只收近期会话,fixture 日期必须相对新鲜(固定
	// 老日期会随窗口语义准时出局,与测试意图——三路合并——无关)。
	freshTS := time.Now().UTC().Add(-time.Hour)
	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "06", "13")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatalf("mkdir codex sessions: %v", err)
	}
	codexID := "codex-session-1"
	indexLine := `{"id":"` + codexID + `","thread_name":"Codex history title","updated_at":"` + freshTS.Format(time.RFC3339) + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(home, ".codex", "session_index.jsonl"), []byte(indexLine), 0o600); err != nil {
		t.Fatalf("write codex index: %v", err)
	}
	metaLine := `{"timestamp":"` + freshTS.Add(-time.Minute).Format(time.RFC3339) + `","type":"session_meta","payload":{"id":"` + codexID + `","cwd":"` + codexProject + `","model":"gpt-5-codex","model_provider":"OpenAI","git":{"branch":"main"}}}` + "\n"
	userLine := `{"timestamp":"` + freshTS.Format(time.RFC3339) + `","type":"message","payload":{"role":"user","content":[{"type":"input_text","text":"Codex user prompt"}]}}` + "\n"
	assistantLine := `{"timestamp":"` + freshTS.Add(time.Minute).Format(time.RFC3339) + `","type":"message","payload":{"role":"assistant","content":[{"type":"output_text","text":"Codex assistant reply"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(codexDir, "session.jsonl"), []byte(metaLine+userLine+assistantLine), 0o600); err != nil {
		t.Fatalf("write codex session: %v", err)
	}

	claudeDir := filepath.Join(home, ".claude", "projects", "-tmp-claude-project")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatalf("mkdir claude sessions: %v", err)
	}
	claudeIndex := `{"version":1,"originalPath":"` + claudeProject + `","entries":[{"sessionId":"claude-session-1","firstPrompt":"Claude prompt","summary":"Claude summary","messageCount":7,"created":"` + freshTS.Add(-2*time.Minute).Format(time.RFC3339) + `","modified":"` + freshTS.Add(time.Minute).Format(time.RFC3339) + `","gitBranch":"feature","projectPath":"` + claudeProject + `","isSidechain":false}]}`
	if err := os.WriteFile(filepath.Join(claudeDir, "sessions-index.json"), []byte(claudeIndex), 0o600); err != nil {
		t.Fatalf("write claude index: %v", err)
	}
	// 索引通道存在性校验契约(2026-10-18):条目须有转录文件支撑。
	writeIndexSupportTranscript(t, claudeDir, "claude-session-1", claudeProject)

	service := NewAgentService()
	payload := service.agentHelloPayload()

	projects, ok := payload["projects"].([]models.AgentProject)
	if !ok || len(projects) != 2 {
		t.Fatalf("hello projects = %#v, want two discovered projects", payload["projects"])
	}
	sessions, ok := payload["vibe_sessions"].([]models.AgentVibeSession)
	if !ok || len(sessions) != 2 {
		t.Fatalf("hello vibe_sessions = %#v, want two discovered sessions", payload["vibe_sessions"])
	}
	dirs, ok := payload["authorized_directories"].([]string)
	if !ok || len(dirs) != 2 {
		t.Fatalf("hello authorized_directories = %#v, want two project paths", payload["authorized_directories"])
	}
	if !agentProjectsContain(projects, codexProject) || !agentProjectsContain(projects, claudeProject) {
		t.Fatalf("hello projects missing expected paths: %#v", projects)
	}
	if !agentVibeSessionsContain(sessions, "codex_"+codexID) || !agentVibeSessionsContain(sessions, "claude_claude-session-1") {
		t.Fatalf("hello vibe sessions missing expected ids: %#v", sessions)
	}
	var codexSession models.AgentVibeSession
	for _, session := range sessions {
		if session.ID == "codex_"+codexID {
			codexSession = session
			break
		}
	}
	if codexSession.MessageCount != 2 {
		t.Fatalf("codex message count = %d, want 2", codexSession.MessageCount)
	}
	if len(codexSession.Transcript) != 0 {
		t.Fatalf("codex transcript = %#v, want summary-only hello payload", codexSession.Transcript)
	}
}

func TestAgentHelloPayloadOverlaysActiveAIRun(t *testing.T) {
	// authorized-dirs 缓存清理:本测试经 agentHelloPayload 把 temp 项目目录
	// 灌进全局 agentAuthorizedDirsCache,不清理会毒化后续终端族测试
	// (fallback cwd 拿到已删路径 → create 失败 → S6 terminal_limit 竞态翻车,
	// 2026-12-04 全量套件实锤)。照 dispatch 族 :2974 同款惯例。
	t.Cleanup(func() {
		agentAuthorizedDirsMu.Lock()
		agentAuthorizedDirsCache = nil
		agentAuthorizedDirsMu.Unlock()
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	projectPath := filepath.Join(home, "work", "active-project")
	if err := os.MkdirAll(projectPath, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}

	service := NewAgentService()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.ai.mu.Lock()
	service.ai.sessions["live-session-1"] = &agentAISession{
		id:          "live-session-1",
		mode:        "vibe",
		projectPath: projectPath,
		provider:    "claude",
		model:       "claude-sonnet-4-5",
		cancel:      cancel,
		runSeq:      1,
		history: []agentAIMessage{{
			Role:      "user",
			MessageID: "msg-1",
			Content:   "Keep working on the active task",
			CreatedAt: time.Date(2026, 6, 29, 1, 2, 3, 0, time.UTC),
		}},
	}
	service.ai.mu.Unlock()

	payload := service.agentHelloPayload()
	sessions, ok := payload["vibe_sessions"].([]models.AgentVibeSession)
	if !ok {
		t.Fatalf("hello vibe_sessions = %T, want []AgentVibeSession", payload["vibe_sessions"])
	}
	var live models.AgentVibeSession
	for _, session := range sessions {
		if session.ID == "live-session-1" {
			live = session
			break
		}
	}
	if live.ID == "" || live.Status != "running" || live.ProjectPath != projectPath {
		t.Fatalf("live session = %#v, want running session for %s", live, projectPath)
	}

	projects, ok := payload["projects"].([]models.AgentProject)
	if !ok {
		t.Fatalf("hello projects = %T, want []AgentProject", payload["projects"])
	}
	var activeProject models.AgentProject
	for _, project := range projects {
		if project.Path == projectPath {
			activeProject = project
			break
		}
	}
	if activeProject.Path == "" || activeProject.Status != "running" {
		t.Fatalf("active project = %#v, want running project", activeProject)
	}
}

func TestAgentStatusSyncPayloadOverlaysActiveAIRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	projectPath := filepath.Join(home, "work", "status-active-project")
	if err := os.MkdirAll(projectPath, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}

	service := NewAgentService()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.ai.mu.Lock()
	service.ai.sessions["status-live-session"] = &agentAISession{
		id:          "status-live-session",
		mode:        "vibe",
		projectPath: projectPath,
		provider:    "codex",
		model:       "gpt-5-codex",
		cancel:      cancel,
		runSeq:      1,
		history: []agentAIMessage{{
			Role:      "user",
			MessageID: "msg-2",
			Content:   "Still running",
			CreatedAt: time.Date(2026, 6, 29, 2, 3, 4, 0, time.UTC),
		}},
	}
	service.ai.mu.Unlock()

	service.mu.Lock()
	payload := service.buildAgentStatusSyncPayloadLocked("online")
	service.mu.Unlock()

	var live models.AgentVibeSession
	for _, session := range payload.VibeSessions {
		if session.ID == "status-live-session" {
			live = session
			break
		}
	}
	if live.ID == "" || live.Status != "running" || live.Provider != "codex" {
		t.Fatalf("status live session = %#v, want running codex session", live)
	}
	var activeProject models.AgentProject
	for _, project := range payload.Projects {
		if project.Path == projectPath {
			activeProject = project
			break
		}
	}
	if activeProject.Path == "" || activeProject.Status != "running" {
		t.Fatalf("status active project = %#v, want running project", activeProject)
	}
}

func TestAgentVibeSessionsOverlaysActiveAIRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	projectPath := filepath.Join(home, "work", "local-active-project")
	if err := os.MkdirAll(projectPath, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}

	service := NewAgentService()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.ai.mu.Lock()
	service.ai.sessions["local-live-session"] = &agentAISession{
		id:          "local-live-session",
		mode:        "vibe",
		projectPath: projectPath,
		provider:    "claude",
		cancel:      cancel,
		runSeq:      1,
		history: []agentAIMessage{{
			Role:      "user",
			MessageID: "msg-local",
			Content:   "Local view should still show running",
			CreatedAt: time.Date(2026, 6, 29, 3, 4, 5, 0, time.UTC),
		}},
	}
	service.ai.mu.Unlock()

	sessions := service.VibeSessions()
	for _, session := range sessions {
		if session.ID == "local-live-session" {
			if session.Status != "running" || session.ProjectPath != projectPath {
				t.Fatalf("local live session = %#v, want running session for %s", session, projectPath)
			}
			return
		}
	}
	t.Fatalf("local live session missing from VibeSessions(): %#v", sessions)
}

func TestAgentRemoteDetailRequestsReturnProjectAndVibeSessionDetail(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	projectPath := filepath.Join(home, "work", "detail-project")
	if err := os.MkdirAll(filepath.Join(projectPath, ".git"), 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projectPath, "go.mod"), []byte("module detail-project\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projectPath, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projectPath, "README.md"), []byte("# Detail Project\n\nREADME body"), 0o600); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projectPath, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}

	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "06", "14")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatalf("mkdir codex sessions: %v", err)
	}
	codexID := "detail-session-1"
	lines := []string{
		`{"timestamp":"2026-06-14T00:00:00Z","type":"session_meta","payload":{"id":"` + codexID + `","cwd":"` + projectPath + `","model":"gpt-5-codex","model_provider":"OpenAI","git":{"branch":"main"}}}`,
		`{"timestamp":"2026-06-14T00:01:00Z","type":"message","payload":{"role":"user","content":[{"type":"input_text","text":"Detail user prompt"}]}}`,
		`{"timestamp":"2026-06-14T00:02:00Z","type":"message","payload":{"role":"assistant","content":[{"type":"output_text","text":"Detail assistant reply"}]}}`,
		`{"timestamp":"2026-06-14T00:03:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Desktop user prompt"}]}}`,
		`{"timestamp":"2026-06-14T00:04:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"output_text","text":"Desktop assistant reply"}]}}`,
		`{"timestamp":"2026-06-14T00:05:00Z","type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"Developer context"}]}}`,
	}
	if err := os.WriteFile(filepath.Join(codexDir, "detail-session.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write codex session: %v", err)
	}

	service := NewAgentService()
	service.mu.Lock()
	service.ensureDeviceIdentityLocked()
	service.state.Enabled = true
	service.state.Registered = true
	service.state.Device = &models.AgentDevice{
		ID:                    service.state.DeviceID,
		DeviceID:              service.state.DeviceID,
		Name:                  "detail-device",
		Platform:              agentPlatform(),
		Status:                "online",
		RemoteTerminalEnabled: true,
		AIControlEnabled:      true,
		BoundAt:               time.Now().UTC().Format(time.RFC3339),
	}
	service.mu.Unlock()

	var mu sync.Mutex
	events := make([]map[string]interface{}, 0)
	writeJSON := func(payload interface{}) error {
		event, ok := payload.(map[string]interface{})
		if !ok {
			t.Fatalf("payload type = %T, want map[string]interface{}", payload)
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":         "project.detail",
		"request_id":   "req_project",
		"project_id":   "proj_detail",
		"project_path": projectPath,
	}, writeJSON)
	projectEvent := waitForAgentEvent(t, &mu, &events, "project.detail.result", func(event map[string]interface{}) bool {
		return event["request_id"] == "req_project"
	})
	expectedProjectPath, err := cleanExistingAgentDirectory(projectPath)
	if err != nil {
		t.Fatalf("clean project path: %v", err)
	}
	project, ok := projectEvent["project"].(*models.AgentProject)
	if !ok || project.Path != expectedProjectPath || !strings.Contains(project.Readme, "README body") || project.FileCount == 0 {
		t.Fatalf("project detail event = %#v project=%+v ok=%t", projectEvent, project, ok)
	}

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":         "file.list",
		"request_id":   "req_files",
		"project_path": projectPath,
		"path":         projectPath,
		"max_entries":  2,
	}, writeJSON)
	fileListEvent := waitForAgentEvent(t, &mu, &events, "file.list.result", func(event map[string]interface{}) bool {
		return event["request_id"] == "req_files"
	})
	entries, ok := fileListEvent["entries"].([]map[string]interface{})
	if !ok || len(entries) != 2 || fileListEvent["truncated"] != true {
		t.Fatalf("file list event = %#v entries=%+v ok=%t", fileListEvent, entries, ok)
	}

	service.handleRemoteAgentMessage(context.Background(), map[string]interface{}{
		"type":              "ai.session.detail",
		"request_id":        "req_session",
		"source_session_id": codexID,
		"project_path":      projectPath,
	}, writeJSON)
	sessionEvent := waitForAgentEvent(t, &mu, &events, "ai.session.detail.result", func(event map[string]interface{}) bool {
		return event["request_id"] == "req_session"
	})
	session, ok := sessionEvent["session"].(models.AgentVibeSession)
	if !ok || session.ID != codexID || len(session.Transcript) != 4 {
		t.Fatalf("session detail event = %#v", sessionEvent)
	}
	if session.Transcript[0].Role != "user" || session.Transcript[0].Content != "Detail user prompt" {
		t.Fatalf("first session detail message = %#v", session.Transcript[0])
	}
	if session.Transcript[3].Role != "assistant" || session.Transcript[3].Content != "Desktop assistant reply" {
		t.Fatalf("desktop session detail message = %#v", session.Transcript[3])
	}
	// developer/system 工件（如 codex 的 Developer context）只占索引位，不进 transcript
	// ——与 claude reader 及本地展示路径 summarizeVibeTranscriptForDisplay 的语义一致。
	for _, msg := range session.Transcript {
		if msg.Role == "system" {
			t.Fatalf("system artifact leaked into transcript: %#v", msg)
		}
	}
}

func TestReadClaudeSessionMetaExcludesToolResultArtifacts(t *testing.T) {
	dir := t.TempDir()
	projectPath := filepath.Join(dir, "project")
	if err := os.MkdirAll(projectPath, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	sessionPath := filepath.Join(dir, "claude-session.jsonl")
	lines := []string{
		`{"timestamp":"2026-06-14T01:00:00Z","type":"user","cwd":"` + projectPath + `","sessionId":"claude-role-session","message":{"role":"user","content":[{"type":"text","text":"Claude user prompt"}]}}`,
		`{"timestamp":"2026-06-14T01:01:00Z","type":"assistant","cwd":"` + projectPath + `","sessionId":"claude-role-session","message":{"role":"assistant","content":[{"type":"text","text":"Claude assistant reply"}]}}`,
		`{"timestamp":"2026-06-14T01:02:00Z","type":"user","cwd":"` + projectPath + `","sessionId":"claude-role-session","message":{"role":"user","content":[{"type":"tool_result","content":"Tool output should not be user"}]}}`,
		`{"timestamp":"2026-06-14T01:03:00Z","type":"assistant","cwd":"` + projectPath + `","sessionId":"claude-role-session","message":{"role":"assistant","content":[{"type":"text","text":"Claude assistant after tool"}]}}`,
	}
	if err := os.WriteFile(sessionPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write claude fixture: %v", err)
	}

	session, _ := readClaudeSessionMetaWithOptions(sessionPath, agentVibeSessionReadOptions{Limit: 10, IncludePageMeta: true})
	// tool_result 工件不再进入 transcript（与直播视图一致：工具输出走结构化事件，
	// 不进对话流——否则手机端历史渲染会变成一墙 "Updated task #N status" 状态行）。
	if got := len(session.Transcript); got != 3 {
		t.Fatalf("claude transcript length = %d, want 3 (tool_result excluded)", got)
	}
	for _, msg := range session.Transcript {
		if msg.Role == "system" {
			t.Fatalf("tool_result artifact leaked into transcript: %#v", msg)
		}
	}
	if session.Transcript[0].Role != "user" || session.Transcript[1].Role != "assistant" || session.Transcript[2].Content != "Claude assistant after tool" {
		t.Fatalf("claude transcript = %#v", session.Transcript)
	}
	// 索引位保留：MessageCount 仍统计被排除的 tool_result 行，保证后续消息的
	// stableAgentID（含 messageIndex）与旧解析/已入库消息完全一致——否则 server 端
	// 按 id upsert 会把同一段对话再存一份，渲染成重复气泡。
	if session.MessageCount != 4 {
		t.Fatalf("MessageCount = %d, want 4 (tool_result row still counted for ID stability)", session.MessageCount)
	}
	// MessageCount 是稳定 ID 索引分配器,不是展示计数。手机能渲染的只有 3 条;
	// 若把 MessageCount 当展示数上报,页面就会"计数非零但点开只有 3 条"
	// (2026-10-18 事故:服务端以为有历史,刷新成功却拿到空页)。
	if session.DisplayMessageCount == nil || *session.DisplayMessageCount != 3 {
		t.Fatalf("DisplayMessageCount = %v, want 3 (tool_result artifact not displayable)", session.DisplayMessageCount)
	}
	if session.Transcript[2].ID != stableAgentID("msg", "2026-06-14T01:03:00Z:3:Claude assistant after tool") {
		t.Fatalf("post-tool assistant message ID drifted: %s", session.Transcript[2].ID)
	}
}

func TestReadCodexSessionMetaWithOptionsPaginatesTranscript(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "codex-session.jsonl")
	codexID := "codex-paged-session"
	var lines []string
	lines = append(lines, `{"timestamp":"2026-06-13T00:00:00Z","type":"session_meta","payload":{"id":"`+codexID+`","cwd":"`+strings.ReplaceAll(dir, `\`, `\\`)+`","model":"gpt-5-codex","model_provider":"codex","git":{}}}`)
	for i := 0; i < 60; i++ {
		role := "assistant"
		prefix := "recent"
		if i%2 == 0 {
			role = "user"
		}
		if i < 20 {
			prefix = "old"
		}
		lines = append(lines, `{"timestamp":"2026-06-13T01:`+fmt.Sprintf("%02d", i)+`:00Z","type":"message","payload":{"role":"`+role+`","content":[{"type":"text","text":"`+prefix+` message `+fmt.Sprint(i)+`"}]}}`)
	}
	if err := os.WriteFile(sessionPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write codex fixture: %v", err)
	}

	latest := readCodexSessionMetaWithOptions(sessionPath, agentVibeSessionReadOptions{Limit: 40, IncludePageMeta: true})
	if latest.MessageCount != 60 {
		t.Fatalf("latest MessageCount = %d, want 60", latest.MessageCount)
	}
	if latest.DisplayMessageCount == nil || *latest.DisplayMessageCount != 60 {
		t.Fatalf("latest DisplayMessageCount = %v, want 60 (no artifacts in fixture)", latest.DisplayMessageCount)
	}
	if got := len(latest.Transcript); got != 40 {
		t.Fatalf("latest transcript length = %d, want 40", got)
	}
	if latest.TranscriptPage == nil || !latest.TranscriptPage.HasMore || latest.TranscriptPage.NextBeforeMessageID == "" {
		t.Fatalf("latest page metadata = %#v, want has_more with cursor", latest.TranscriptPage)
	}
	if strings.Contains(latest.Transcript[0].Content, "old message") {
		t.Fatalf("latest page unexpectedly included old message: %#v", latest.Transcript[0])
	}
	if latest.Transcript[0].Index != 20 || latest.Transcript[len(latest.Transcript)-1].Index != 59 {
		t.Fatalf("latest indexes = %d..%d, want 20..59", latest.Transcript[0].Index, latest.Transcript[len(latest.Transcript)-1].Index)
	}

	older := readCodexSessionMetaWithOptions(sessionPath, agentVibeSessionReadOptions{
		Limit:           40,
		BeforeMessageID: latest.TranscriptPage.NextBeforeMessageID,
		IncludePageMeta: true,
	})
	if got := len(older.Transcript); got != 20 {
		t.Fatalf("older transcript length = %d, want 20", got)
	}
	if older.TranscriptPage == nil || older.TranscriptPage.HasMore {
		t.Fatalf("older page metadata = %#v, want no more history", older.TranscriptPage)
	}
	if older.Transcript[0].Index != 0 || older.Transcript[len(older.Transcript)-1].Index != 19 {
		t.Fatalf("older indexes = %d..%d, want 0..19", older.Transcript[0].Index, older.Transcript[len(older.Transcript)-1].Index)
	}
}

func TestAgentHelloPayloadSanitizesReportedVibeSessions(t *testing.T) {
	// authorized-dirs 缓存清理:本测试经 agentHelloPayload 把 temp 项目目录
	// 灌进全局 agentAuthorizedDirsCache,不清理会毒化后续终端族测试
	// (fallback cwd 拿到已删路径 → create 失败 → S6 terminal_limit 竞态翻车,
	// 2026-12-04 全量套件实锤)。照 dispatch 族 :2974 同款惯例。
	t.Cleanup(func() {
		agentAuthorizedDirsMu.Lock()
		agentAuthorizedDirsCache = nil
		agentAuthorizedDirsMu.Unlock()
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)

	projectPath := filepath.Join(home, "work", "claude-long-title")
	if err := os.MkdirAll(projectPath, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	claudeDir := filepath.Join(home, ".claude", "projects", "-tmp-long-title")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatalf("mkdir claude dir: %v", err)
	}
	longTitle := strings.Repeat("题", 260)
	// 2026-11-26 时间窗后 fixture 日期须相对新鲜(见 IncludesProjects 同注)。
	freshTS := time.Now().UTC().Add(-time.Hour)
	claudeIndex := `{"version":1,"originalPath":"` + projectPath + `","entries":[` +
		`{"sessionId":"claude-long","firstPrompt":"` + longTitle + `","summary":"` + strings.Repeat("摘", 620) + `","messageCount":2,"created":"` + freshTS.Add(-2*time.Minute).Format(time.RFC3339) + `","modified":"` + freshTS.Format(time.RFC3339) + `","projectPath":"` + projectPath + `","isSidechain":false},` +
		`{"sessionId":"claude-root","firstPrompt":"root","messageCount":1,"created":"` + freshTS.Add(-time.Minute).Format(time.RFC3339) + `","modified":"` + freshTS.Add(-time.Minute).Format(time.RFC3339) + `","projectPath":"/","isSidechain":false}` +
		`]}`
	if err := os.WriteFile(filepath.Join(claudeDir, "sessions-index.json"), []byte(claudeIndex), 0o600); err != nil {
		t.Fatalf("write claude index: %v", err)
	}
	// 索引通道存在性校验契约(2026-10-18):条目须有转录文件支撑
	// (claude-root 走 isSafeAgentProjectPath 过滤,无需支撑)。
	writeIndexSupportTranscript(t, claudeDir, "claude-long", projectPath)

	service := NewAgentService()
	payload := service.agentHelloPayload()
	sessions, ok := payload["vibe_sessions"].([]models.AgentVibeSession)
	if !ok || len(sessions) != 1 {
		t.Fatalf("hello vibe_sessions = %#v, want only safe session", payload["vibe_sessions"])
	}
	if len([]rune(sessions[0].Title)) > 200 {
		t.Fatalf("session title length = %d, want <= 200", len([]rune(sessions[0].Title)))
	}
	if len([]rune(sessions[0].Summary)) > 500 {
		t.Fatalf("session summary length = %d, want <= 500", len([]rune(sessions[0].Summary)))
	}
	dirs, ok := payload["authorized_directories"].([]string)
	if !ok || len(dirs) != 1 || dirs[0] != projectPath {
		t.Fatalf("authorized_directories = %#v, want only %s", payload["authorized_directories"], projectPath)
	}
}

func protocolEventsContain(events []models.AgentProtocolEvent, eventType string) bool {
	for _, event := range events {
		if event.Type == eventType {
			return true
		}
	}
	return false
}

func agentProjectsContain(projects []models.AgentProject, path string) bool {
	for _, project := range projects {
		if project.Path == path {
			return true
		}
	}
	return false
}

func agentVibeSessionsContain(sessions []models.AgentVibeSession, id string) bool {
	for _, session := range sessions {
		if session.ID == id {
			return true
		}
	}
	return false
}

func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func setupAgentExecutionProjectForTest(t *testing.T) string {
	t.Helper()
	setAgentAuthorizedExecutionDirectoriesCache(nil)
	t.Cleanup(func() { setAgentAuthorizedExecutionDirectoriesCache(nil) })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	projectPath := filepath.Join(home, "work", "execution-project")
	if err := os.MkdirAll(projectPath, 0o700); err != nil {
		t.Fatalf("mkdir execution project: %v", err)
	}

	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "06", "13")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatalf("mkdir codex sessions: %v", err)
	}
	sessionID := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	indexRow, err := json.Marshal(map[string]interface{}{
		"id":          sessionID,
		"thread_name": "Execution guard test",
		"updated_at":  "2026-06-13T01:00:00Z",
	})
	if err != nil {
		t.Fatalf("marshal codex index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "session_index.jsonl"), append(indexRow, '\n'), 0o600); err != nil {
		t.Fatalf("write codex index: %v", err)
	}

	metaRow, err := json.Marshal(map[string]interface{}{
		"timestamp": "2026-06-13T00:59:00Z",
		"type":      "session_meta",
		"payload": map[string]interface{}{
			"id":             sessionID,
			"cwd":            projectPath,
			"model":          "gpt-5-codex",
			"model_provider": "OpenAI",
		},
	})
	if err != nil {
		t.Fatalf("marshal codex session: %v", err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "session.jsonl"), append(metaRow, '\n'), 0o600); err != nil {
		t.Fatalf("write codex session: %v", err)
	}
	return projectPath
}

func TestResolveAgentLaunchSpecCommandLine(t *testing.T) {
	spec, err := resolveAgentLaunchSpec(modelsAgentLaunchRequestForTest("go version"))
	if err != nil {
		t.Fatalf("resolveAgentLaunchSpec() error = %v", err)
	}
	if spec.ToolID != "command" {
		t.Fatalf("ToolID = %q, want command", spec.ToolID)
	}
	if spec.Path == "" {
		t.Fatal("Path is empty")
	}
	if len(spec.Args) != 1 || spec.Args[0] != "version" {
		t.Fatalf("Args = %#v, want [version]", spec.Args)
	}
}

func TestSessionInvalidAgentStatesBlockBackgroundSync(t *testing.T) {
	service := NewAgentService()
	for _, reason := range []string{"logout", "auth_expired", "refresh_invalid", "soft_expiry_timeout", "revoked"} {
		t.Run(reason, func(t *testing.T) {
			service.mu.Lock()
			service.state.LastSyncStatus = reason
			blocked := service.shouldBlockBackgroundSyncLocked()
			service.mu.Unlock()
			if !blocked {
				t.Fatalf("background sync not blocked for %q", reason)
			}
			if !service.shouldPreserveDisabledStatus() {
				t.Fatalf("disabled status not preserved for %q", reason)
			}
		})
	}
}

func modelsAgentLaunchRequestForTest(commandLine string) models.AgentLaunchRequest {
	return models.AgentLaunchRequest{CommandLine: commandLine}
}

func TestReadCodexSessionMetaSeparatesDisplayCountFromIndexCount(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "codex-artifacts.jsonl")
	codexID := "codex-artifact-session"
	lines := []string{
		`{"timestamp":"2026-06-13T00:00:00Z","type":"session_meta","payload":{"id":"` + codexID + `","cwd":"` + strings.ReplaceAll(dir, `\`, `\\`) + `","model":"gpt-5-codex","model_provider":"codex","git":{}}}`,
		`{"timestamp":"2026-06-13T00:01:00Z","type":"message","payload":{"role":"user","content":[{"type":"text","text":"codex real question"}]}}`,
		// developer 工件(codex 的 Developer context):只占索引位,不进 transcript。
		`{"timestamp":"2026-06-13T00:02:00Z","type":"message","payload":{"role":"developer","content":[{"type":"text","text":"<permissions instructions>"}]}}`,
		`{"timestamp":"2026-06-13T00:03:00Z","type":"message","payload":{"role":"assistant","content":[{"type":"text","text":"codex real answer"}]}}`,
	}
	if err := os.WriteFile(sessionPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write codex fixture: %v", err)
	}

	session := readCodexSessionMetaWithOptions(sessionPath, agentVibeSessionReadOptions{Limit: 10, IncludePageMeta: true})
	if session.MessageCount != 3 {
		t.Fatalf("MessageCount = %d, want 3 (developer row still counted for ID stability)", session.MessageCount)
	}
	if got := len(session.Transcript); got != 2 {
		t.Fatalf("transcript length = %d, want 2 (developer excluded)", got)
	}
	for _, msg := range session.Transcript {
		if msg.Role == "system" {
			t.Fatalf("developer artifact leaked into transcript: %#v", msg)
		}
	}
	if session.DisplayMessageCount == nil || *session.DisplayMessageCount != 2 {
		t.Fatalf("DisplayMessageCount = %v, want 2 (developer artifact not displayable)", session.DisplayMessageCount)
	}
}

func waitForAgentEvent(t *testing.T, mu *sync.Mutex, events *[]map[string]interface{}, eventType string, match func(map[string]interface{}) bool) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, event := range *events {
			if remoteString(event, "type") == eventType && (match == nil || match(event)) {
				mu.Unlock()
				return event
			}
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("timed out waiting for %s in events: %#v", eventType, *events)
	return nil
}

// ——— 远程协助 P1 Task 3:总开关零值纪律 + 持久化往返 + 翻转联动 ———

// newAssistTestService 构造带隔离 state 目录的 AgentService(照既有用例的
// t.Setenv(ALIANG_DATA_DIR)+cache/auth/config 复位手法);同一 temp 目录上
// 再构造一次即为「重启重载」夹具。
func newAssistTestService(t *testing.T) *AgentService {
	t.Helper()
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	// 防御性隔离:前置测试若漏清全局 agentAuthorizedDirsCache,assist 激活
	// 的终端 create 走 fallback 会拿到已删除的 stale 目录 → S6 按
	// terminal_limit 收口 → 抢在 client_end 前翻车(2026-12-04 全量套件实锤)。
	agentAuthorizedDirsMu.Lock()
	agentAuthorizedDirsCache = nil
	agentAuthorizedDirsMu.Unlock()
	auth.ResetAuthPersistenceForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(func() {
		auth.ResetAuthPersistenceForTest()
		config.ResetGlobalConfigForTest()
	})
	return NewAgentService()
}

// TestRemoteAssistEnabledDefaultsFalse 零值纪律(spec §14 坑 6):键缺席时
// remote_assist_enabled 必须是 false——不进任何缺省 true 分支
// (applyAgentDeviceFeatureDefaults 对 remote_terminal/ai_control 的缺省
// true 补丁刻意不复刻)。
func TestRemoteAssistEnabledDefaultsFalse(t *testing.T) {
	s := newAssistTestService(t)
	if s.RemoteAssistEnabled() {
		t.Fatal("remote_assist_enabled must default to false")
	}

	// 落盘零值同样必须显式 false(web_terminal_enabled 同款断言;
	// agent_state.json 走 MarshalIndent,key 后带空格)。
	s.mu.Lock()
	if err := s.saveStateLocked(); err != nil {
		s.mu.Unlock()
		t.Fatalf("saveStateLocked() error = %v", err)
	}
	statePath, err := agentStatePath()
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("agentStatePath() error = %v", err)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read persisted state: %v", err)
	}
	if !strings.Contains(string(raw), `"remote_assist_enabled": false`) {
		t.Fatalf("persisted JSON must carry explicit remote_assist_enabled:false: %s", raw)
	}

	// 键缺席经 applyAgentDeviceFeatureDefaults 不得翻 true(remote_terminal
	// 的缺省 true 分支反例护栏)。
	var state agentState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("unmarshal persisted state: %v", err)
	}
	applyAgentDeviceFeatureDefaults(raw, &state)
	if state.RemoteAssistEnabled {
		t.Fatal("applyAgentDeviceFeatureDefaults must not default remote_assist_enabled to true")
	}
}

// TestRemoteAssistEnabledPersistRoundTrip 持久化往返:SetRemoteAssistEnabled
// 落盘后,同目录上重建 AgentService(重启语义)必须读回同值。
func TestRemoteAssistEnabledPersistRoundTrip(t *testing.T) {
	s := newAssistTestService(t)
	s.SetRemoteAssistEnabled(true)
	if !s.RemoteAssistEnabled() {
		t.Fatal("RemoteAssistEnabled() must be true after SetRemoteAssistEnabled(true)")
	}

	reloaded := NewAgentService()
	if !reloaded.RemoteAssistEnabled() {
		t.Fatal("remote_assist_enabled must survive process restart (persisted true)")
	}

	reloaded.SetRemoteAssistEnabled(false)
	if reloaded.RemoteAssistEnabled() {
		t.Fatal("RemoteAssistEnabled() must be false after SetRemoteAssistEnabled(false)")
	}
	again := NewAgentService()
	if again.RemoteAssistEnabled() {
		t.Fatal("remote_assist_enabled must persist false after reload")
	}
}

// TestSetRemoteAssistEnabledFalseEndsActiveSession 总开关关闸联动:翻转
// false 时活跃会话按 client_end 终态收口(照 webTerminal.onLock→closeAll
// 联动语义;Task 5 会补终端关闭接线,Task 4 会补云端广播)。
func TestSetRemoteAssistEnabledFalseEndsActiveSession(t *testing.T) {
	s := newAssistTestService(t)
	s.SetRemoteAssistEnabled(true)
	sid, err := s.assist.Request("请帮我看下配置")
	if err != nil {
		t.Fatalf("assist Request: %v", err)
	}
	if err := s.assist.CloudApproved(sid); err != nil {
		t.Fatalf("assist CloudApproved: %v", err)
	}
	if got := s.assist.Snapshot().State; got != assistStateActive {
		t.Fatalf("precondition state = %q, want active", got)
	}

	s.SetRemoteAssistEnabled(false)
	snap := s.assist.Snapshot()
	if snap.State != assistStateEnded || snap.EndReason != AssistEndClient {
		t.Fatalf("after toggle-off snapshot = %+v, want ended/client_end", snap)
	}
	if s.RemoteAssistEnabled() {
		t.Fatal("remote_assist_enabled must be false after toggle-off")
	}
}
