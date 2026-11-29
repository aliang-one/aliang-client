package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/cache"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
)

// NET-01 验收②/⑤:非本机属主的账号在这台仪表盘登录后,不能把这台设备换绑走。
//
// 两轮对抗定谳:此前的守卫装在死函数 ReRegisterIfUserIdentityChanged 里(零生产
// 调用方),真实换绑链 Enable/Sync → registerAndSyncLockedWithUserContext →
// resetRegisteredDeviceIfUserChangedLocked 在跨账号登录时静默清注册直接重绑。
// 现在闸装在真实链路上(rebindGateLocked),并采用两阶段批准:
//   - 阶段一:跨账号 sync → pending=id:N、断远端、返回 errRebindPending、零 register;
//   - 阶段二:属主(本机或转发身份==RegisteredUser)confirm → approved=true,不改绑定;
//   - 切换:pending 账号本人再次 sync 时消费批准,清注册→重注册完成换绑。
//
// 全部用例打在真实入口(SyncNowWithUserContext / ConfirmRebind / RejectRebind /
// Enable),register 端点用 httptest stub 计数,断言「闸内零调用 / 放行后被调用」。

// stubRoundTripper 是 agent server 的进程内替身(RoundTripper,零网络——沙箱
// 禁 listen,httptest.NewServer 不可用):任意请求返回注册成功体(inventory
// sync 等后续 POST 同样 200,与 stub 语义一致),registerCalls 只对
// /api/devices/register 计数,供断言闸是否放行了 register。
type stubRoundTripper struct {
	registerCalls atomic.Int32
}

func (s *stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/devices/register") {
		s.registerCalls.Add(1)
	}
	body, _ := json.Marshal(map[string]interface{}{
		"code": 0,
		"data": map[string]interface{}{
			"device": map[string]interface{}{"id": "dev-rebind", "name": "stub"},
		},
	})
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    r,
	}, nil
}

// rebindStubServer 配置 stub agent server 地址(任意域名即可,RoundTrip 不出
// 网)。返回 stub 供 seedBoundAgent 挂到 service 的 http client 上。
func rebindStubServer(t *testing.T) *stubRoundTripper {
	t.Helper()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: "https://agent-stub.invalid"}})
	return &stubRoundTripper{}
}

// seedBoundAgent 构造一台已绑定在 registeredUser 名下的设备,并接上 stub server。
func seedBoundAgent(t *testing.T, registeredUser string) (*AgentService, *atomic.Int32) {
	t.Helper()
	// HOME 指向空目录:register 后的 inventory sync 会扫 ~/.codex、~/.claude 等
	// 历史根目录(collectAgentHistoryRoots),真机上这些目录有数 GB 文件,沙箱 I/O
	// 下一条 sync 可拖到 20-30s;隔离后 sync 秒回,用例只测换绑闸本身。
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	// cache 目录是进程级 sync.Once 单例:不重置就会沿用上一个用例钉住的目录,
	// NewAgentService 的 loadState 读到上一个用例的 agent_state.json(串账号)。
	// 与 agent_device_identity_test.go 的 setupAgentIdentityTestEnv 同款纪律。
	cache.ResetCacheDirForTest()
	auth.ResetAuthPersistenceForTest()
	t.Cleanup(auth.ResetAuthPersistenceForTest)
	stub := rebindStubServer(t)
	s := NewAgentService()
	s.client.Transport = stub
	s.mu.Lock()
	s.state.Enabled = true
	s.state.Registered = true
	s.state.RegisteredUser = registeredUser
	s.state.Device = &models.AgentDevice{ID: "dev-rebind", DeviceID: "dev-rebind", Name: "owner-device"}
	s.state.DeviceID = "dev-rebind"
	s.mu.Unlock()
	// 阻断 remoteConnectionLoop:register 成功后 SyncNow 末尾会 EnsureRemoteConnection
	// → go remoteConnectionLoop。该循环的 401 恢复链会 RefreshSession → 重写进程级
	// auth 内存(实测把下一用例 loginAs 的账号改回本用例账号)。置 wsConnecting 让
	// EnsureRemoteConnection 按 already_active 直接返回,循环根本不启动。
	s.wsMu.Lock()
	s.wsConnecting = true
	s.wsMu.Unlock()
	// 收摊:清注册态+Shutdown(关终端/AI 会话)。刻意不调 Disable()——它会同步
	// 跑 forceDisconnectRemote(~6s),把收摊拖进下一个用例的窗口。
	t.Cleanup(func() {
		s.mu.Lock()
		s.state.Enabled = false
		s.state.Registered = false
		s.mu.Unlock()
		s.Shutdown()
	})
	return s, &stub.registerCalls
}

func loginAs(t *testing.T, id int64, email string) {
	t.Helper()
	if err := auth.SaveUserInfo(&auth.UserInfo{
		AccessToken: "jwt-" + email,
		ID:          id,
		Email:       email,
	}); err != nil {
		t.Fatalf("SaveUserInfo: %v", err)
	}
}

// syncAs 以当前登录身份(id:<n>)发起 sync,返回错误与 Status 快照。
// 显式带上 JWT:登录后的真实路径(前端登录 → 带凭据 sync)是 hasExplicitAuth=true,
// 不带的话登出后的 sticky-disabled 分支会先 return nil,根本走不到换绑闸。
func syncAs(t *testing.T, s *AgentService) (error, models.AgentStatusResponse) {
	t.Helper()
	token := ""
	if cur := auth.GetCurrentUserInfoOrLoad(); cur != nil && cur.AccessToken != "" {
		token = "Bearer " + cur.AccessToken
	}
	err := s.SyncNowWithUserContext(token, "")
	return err, s.Status()
}

// 1) 跨账号 sync:必须搁置,register 零调用,绑定不动,Status 暴露 pending。
func TestRebindGate_CrossAccountSyncPendsWithoutRegister(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")

	err, st := syncAs(t, s)
	if !isRebindPendingError(err) {
		t.Fatalf("cross-account sync error = %v, want errRebindPending", err)
	}
	if n := registerCalls.Load(); n != 0 {
		t.Fatalf("register endpoint called %d times while rebind is pending; the gate must block it", n)
	}
	s.mu.Lock()
	pending, approved, regUser, registered, enabled, status := s.state.PendingRebindUser, s.state.PendingRebindApproved, s.state.RegisteredUser, s.state.Registered, s.state.Enabled, s.state.LastSyncStatus
	s.mu.Unlock()
	if pending != "id:2" {
		t.Fatalf("PendingRebindUser = %q, want id:2", pending)
	}
	if approved {
		t.Fatal("PendingRebindApproved must be false before the owner confirms")
	}
	if regUser != "id:1" || !registered {
		t.Fatalf("binding must stay with owner (registered_user=id:1 registered=true), got %q/%v", regUser, registered)
	}
	if enabled {
		t.Fatal("agent must not stay enabled while a rebind is pending")
	}
	if status != "rebind_pending" {
		t.Fatalf("LastSyncStatus = %q, want rebind_pending", status)
	}
	// Status() 管道(⑤ 横幅数据源)
	if st.PendingRebindUser != "id:2" || st.RegisteredUser != "id:1" || st.SyncStatus != "rebind_pending" {
		t.Fatalf("Status() = pending %q / registered %q / sync %q, want id:2 / id:1 / rebind_pending",
			st.PendingRebindUser, st.RegisteredUser, st.SyncStatus)
	}
	if st.PendingRebindApproved {
		t.Fatal("Status().PendingRebindApproved must be false before owner confirms")
	}
}

// 2) 同账号 sync:正常走到 register(stub 200),无 pending。
func TestRebindGate_SameAccountSyncRegisters(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:7")
	loginAs(t, 7, "owner@example.com")

	err, st := syncAs(t, s)
	if err != nil {
		t.Fatalf("same-account sync must succeed, got %v", err)
	}
	if n := registerCalls.Load(); n != 1 {
		t.Fatalf("register endpoint called %d times, want exactly 1", n)
	}
	if st.PendingRebindUser != "" || st.SyncStatus == "rebind_pending" {
		t.Fatalf("same-account sync must not pend: pending=%q status=%q", st.PendingRebindUser, st.SyncStatus)
	}
	if st.RegisteredUser != "id:7" || !st.Registered {
		t.Fatalf("same-account sync must keep binding: registered_user=%q registered=%v", st.RegisteredUser, st.Registered)
	}
}

// 3) pending 账号本人(经仪表盘中转,非本机)不得自批。
func TestRebindGate_PendingAccountCannotSelfApprove(t *testing.T) {
	s, _ := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}

	_, err := s.ConfirmRebind(false)
	if err == nil {
		t.Fatal("pending account confirming via forwarded dashboard session must be refused")
	}
	s.mu.Lock()
	pending, approved := s.state.PendingRebindUser, s.state.PendingRebindApproved
	s.mu.Unlock()
	if pending != "id:2" {
		t.Fatalf("refused confirm must keep pending=id:2, got %q", pending)
	}
	if approved {
		t.Fatal("refused confirm must not set approved")
	}
}

// 4) 属主会话(转发身份==RegisteredUser)confirm → approved;pending 账号 sync → 切换。
func TestRebindGate_OwnerApprovesThenPendingAccountSwitches(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}

	// 属主重新登录,经仪表盘中转 confirm(非本机回环)。
	loginAs(t, 1, "owner@example.com")
	st, err := s.ConfirmRebind(false)
	if err != nil {
		t.Fatalf("owner confirm must succeed, got %v", err)
	}
	s.mu.Lock()
	pending, approved, regUser, registered := s.state.PendingRebindUser, s.state.PendingRebindApproved, s.state.RegisteredUser, s.state.Registered
	s.mu.Unlock()
	if !approved || pending != "id:2" {
		t.Fatalf("after owner confirm: approved=%v pending=%q, want true/id:2", approved, pending)
	}
	if regUser != "id:1" || !registered {
		t.Fatal("approval must NOT switch the binding itself (two-phase: owner lacks the pending account's JWT)")
	}
	if st.SyncStatus != "rebind_approved" {
		t.Fatalf("SyncStatus after confirm = %q, want rebind_approved", st.SyncStatus)
	}
	if !st.PendingRebindApproved || st.PendingRebindUser != "id:2" {
		t.Fatalf("Status after confirm = approved %v pending %q, want true/id:2", st.PendingRebindApproved, st.PendingRebindUser)
	}
	if n := registerCalls.Load(); n != 0 {
		t.Fatalf("confirm must not call register (owner cannot register on behalf of the pending account), got %d", n)
	}

	// pending 账号本人再 sync:消费批准,清注册→重注册,RegisteredUser 切换。
	loginAs(t, 2, "attacker@example.com")
	err, st = syncAs(t, s)
	if err != nil {
		t.Fatalf("approved pending-account sync must succeed, got %v", err)
	}
	if n := registerCalls.Load(); n != 1 {
		t.Fatalf("register endpoint called %d times after approval, want exactly 1", n)
	}
	s.mu.Lock()
	pending, approved, regUser = s.state.PendingRebindUser, s.state.PendingRebindApproved, s.state.RegisteredUser
	s.mu.Unlock()
	if pending != "" || approved {
		t.Fatalf("approval must be consumed after switch: pending=%q approved=%v", pending, approved)
	}
	if regUser != "id:2" {
		t.Fatalf("RegisteredUser after switch = %q, want id:2", regUser)
	}
	if st.RegisteredUser != "id:2" || st.PendingRebindUser != "" {
		t.Fatalf("Status after switch = registered %q pending %q, want id:2/empty", st.RegisteredUser, st.PendingRebindUser)
	}
}

// 5) 本机无转发(local=true)confirm → approved。
func TestRebindGate_LocalLoopbackConfirmApproves(t *testing.T) {
	s, _ := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}

	if _, err := s.ConfirmRebind(true); err != nil {
		t.Fatalf("local confirm must succeed, got %v", err)
	}
	s.mu.Lock()
	pending, approved := s.state.PendingRebindUser, s.state.PendingRebindApproved
	s.mu.Unlock()
	if !approved || pending != "id:2" {
		t.Fatalf("local confirm: approved=%v pending=%q, want true/id:2", approved, pending)
	}
	// 幂等:已 approved 再次 confirm 直接返回 status。
	st, err := s.ConfirmRebind(true)
	if err != nil {
		t.Fatalf("repeat confirm must be idempotent, got %v", err)
	}
	if !st.PendingRebindApproved {
		t.Fatal("repeat confirm must keep approved=true")
	}
}

// 6) RejectRebind 清 pending+approved,RegisteredUser 保持;无 pending 时幂等。
func TestRebindGate_RejectClearsPendingKeepsBinding(t *testing.T) {
	s, _ := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}
	if _, err := s.ConfirmRebind(true); err != nil {
		t.Fatalf("approve: %v", err)
	}

	s.RejectRebind()
	s.mu.Lock()
	pending, approved, regUser, registered := s.state.PendingRebindUser, s.state.PendingRebindApproved, s.state.RegisteredUser, s.state.Registered
	s.mu.Unlock()
	if pending != "" || approved {
		t.Fatalf("reject must clear pending+approved, got %q/%v", pending, approved)
	}
	if regUser != "id:1" || !registered {
		t.Fatalf("reject must keep owner binding, got %q/%v", regUser, registered)
	}

	// 无 pending 时 reject 幂等,且不得盖章 rebind_rejected。
	s.mu.Lock()
	before := s.state.LastSyncStatus
	s.mu.Unlock()
	s.RejectRebind()
	s.mu.Lock()
	after, pending2 := s.state.LastSyncStatus, s.state.PendingRebindUser
	s.mu.Unlock()
	if pending2 != "" {
		t.Fatalf("no-op reject must leave pending empty, got %q", pending2)
	}
	if after != before {
		t.Fatalf("no-op reject must not stamp status: before=%q after=%q", before, after)
	}
}

// 7) 属主重新登录后 sync → 清 pending+approved,绑定不变。
func TestRebindGate_OwnerReloginClearsPending(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}
	if _, err := s.ConfirmRebind(true); err != nil {
		t.Fatalf("approve: %v", err)
	}

	loginAs(t, 1, "owner@example.com")
	err, st := syncAs(t, s)
	if err != nil {
		t.Fatalf("owner re-login sync must succeed, got %v", err)
	}
	s.mu.Lock()
	pending, approved, regUser := s.state.PendingRebindUser, s.state.PendingRebindApproved, s.state.RegisteredUser
	s.mu.Unlock()
	if pending != "" || approved {
		t.Fatalf("owner re-login must clear pending+approved, got %q/%v", pending, approved)
	}
	if regUser != "id:1" {
		t.Fatalf("owner re-login must keep binding id:1, got %q", regUser)
	}
	if st.SyncStatus == "rebind_pending" || st.SyncStatus == "rebind_approved" {
		t.Fatalf("SyncStatus after owner sync = %q, must not stay in rebind_*", st.SyncStatus)
	}
	if n := registerCalls.Load(); n != 1 {
		t.Fatalf("owner sync must register exactly once, got %d", n)
	}
}

// 8) pending 后调 Enable():LastSyncStatus 保持 rebind_pending,不被 enable_failed 覆盖。
func TestRebindGate_EnableKeepsRebindPendingStatus(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}

	_, err := s.Enable()
	if !isRebindPendingError(err) {
		t.Fatalf("Enable() during pending error = %v, want errRebindPending", err)
	}
	st := s.Status()
	if st.SyncStatus != "rebind_pending" {
		t.Fatalf("SyncStatus after Enable() = %q, must stay rebind_pending (not enable_failed)", st.SyncStatus)
	}
	if n := registerCalls.Load(); n != 0 {
		t.Fatalf("Enable() must not register while pending, got %d calls", n)
	}
}

// 9) pending(已 approved)期间第三账号登录 sync → pending 改写为第三账号且 approved=false。
func TestRebindGate_ThirdAccountRewritesPendingAndRevokesApproval(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("setup: want errRebindPending, got %v", err)
	}
	if _, err := s.ConfirmRebind(true); err != nil {
		t.Fatalf("approve: %v", err)
	}

	loginAs(t, 3, "third@example.com")
	err, st := syncAs(t, s)
	if !isRebindPendingError(err) {
		t.Fatalf("third-account sync error = %v, want errRebindPending", err)
	}
	s.mu.Lock()
	pending, approved := s.state.PendingRebindUser, s.state.PendingRebindApproved
	s.mu.Unlock()
	if pending != "id:3" {
		t.Fatalf("third account must rewrite pending to id:3, got %q", pending)
	}
	if approved {
		t.Fatal("rewrite must revoke the previous approval (approved for id:2 must not carry over to id:3)")
	}
	if n := registerCalls.Load(); n != 0 {
		t.Fatalf("register must stay blocked after rewrite, got %d calls", n)
	}
	if st.PendingRebindUser != "id:3" || st.PendingRebindApproved {
		t.Fatalf("Status = pending %q approved %v, want id:3/false", st.PendingRebindUser, st.PendingRebindApproved)
	}
}

// errRebindPending 是哨兵:errors.Is 可穿透 wrap,且与其它服务端错误区分。
func TestRebindGate_SentinelIsDistinct(t *testing.T) {
	if !errors.Is(errRebindPending, errRebindPending) {
		t.Fatal("errors.Is must match the sentinel itself")
	}
	if isRebindPendingError(errors.New("device_id_already_bound")) {
		t.Fatal("unrelated error must not classify as rebind pending")
	}
}

// --- 债1/债3 修复(2026-11-29) ---

// 债3(logout 后首注册语义):登出 = 属主主动放弃绑定(disableWithReasonMessage
// 会向服务端发 devices/release)。登出后登录另一账号按**新绑定**放行——闸不
// 以 LastBoundUser 为参照,否则 release 已成功、属主却已登出无法确认,死锁。
// LastBoundUser 只服务展示:Status() 必须带出它,让前端能显示「本机上次绑定 X」。
func TestRebindGate_LogoutThenDifferentAccountIsFreshBinding(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")

	// 属主登出(服务端 release 已由 dispatchDeviceRelease 异步发出)。
	s.DisableWithReason("logout")
	s.mu.Lock()
	lastBound, regUser := s.state.LastBoundUser, s.state.RegisteredUser
	s.mu.Unlock()
	if lastBound != "id:1" {
		t.Fatalf("LastBoundUser after logout = %q, want id:1 (display value must survive logout)", lastBound)
	}
	if regUser != "" {
		t.Fatalf("RegisteredUser after logout = %q, want empty", regUser)
	}
	st := s.Status()
	if st.LastBoundUser != "id:1" {
		t.Fatalf("Status().LastBoundUser after logout = %q, want id:1", st.LastBoundUser)
	}

	// 另一账号登录:登出已解绑,这是新绑定,必须放行并发 register。
	loginAs(t, 2, "next@example.com")
	before := registerCalls.Load()
	err, _ := syncAs(t, s)
	if err != nil {
		t.Fatalf("after logout, fresh binding sync error = %v, want nil (logout released the device)", err)
	}
	if n := registerCalls.Load(); n != before+1 {
		t.Fatalf("register endpoint called %d times (before=%d); fresh binding must register exactly once", n, before)
	}
	s.mu.Lock()
	lastBound, regUser = s.state.LastBoundUser, s.state.RegisteredUser
	s.mu.Unlock()
	if regUser != "id:2" || lastBound != "id:2" {
		t.Fatalf("after fresh binding RegisteredUser=%q LastBoundUser=%q, want both id:2", regUser, lastBound)
	}
}

// 对照:属主**没**登出时,跨账号必须仍被拦。这条和上一条一起钉死「登出放行、
// 未登出拦截」的分界,防止后人把 LastBoundUser 又接回闸里。
func TestRebindGate_WithoutLogoutCrossAccountStillPends(t *testing.T) {
	s, registerCalls := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("cross-account without logout error = %v, want errRebindPending", err)
	}
	if n := registerCalls.Load(); n != 0 {
		t.Fatalf("register endpoint called %d times; gate must block before register", n)
	}
}

// 债1:登出清掉待换绑标记。pending 是「等属主对一个具体账号表态」,会话没了
// 这个表态就失去了对象;留着会让下次登录撞上陈旧的 pending。
func TestRebindGate_LogoutClearsStalePending(t *testing.T) {
	s, _ := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "attacker@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("precondition: expected errRebindPending, got %v", err)
	}

	s.DisableWithReason("logout")
	s.mu.Lock()
	pending, approved := s.state.PendingRebindUser, s.state.PendingRebindApproved
	s.mu.Unlock()
	if pending != "" || approved {
		t.Fatalf("logout must clear stale pending: pending=%q approved=%t", pending, approved)
	}
}

// LastBoundUser 在换绑完成后指向新账号——后续再登录第三个账号,闸以它为参照。
func TestRebindGate_LastBoundUserAdvancesAfterSwitch(t *testing.T) {
	s, _ := seedBoundAgent(t, "id:1")
	loginAs(t, 2, "next@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("precondition: expected errRebindPending, got %v", err)
	}
	// 属主批准(本机回环)。
	if _, err := s.ConfirmRebind(true); err != nil {
		t.Fatalf("ConfirmRebind: %v", err)
	}
	// pending 账号本人再次 sync → 消费批准。
	if err, _ := syncAs(t, s); err != nil {
		t.Fatalf("sync after approval: %v", err)
	}
	s.mu.Lock()
	lastBound := s.state.LastBoundUser
	s.mu.Unlock()
	if lastBound != "id:2" {
		t.Fatalf("LastBoundUser after switch = %q, want id:2", lastBound)
	}
	// 再登录第三个账号:仍应被拦。
	loginAs(t, 3, "third@example.com")
	if err, _ := syncAs(t, s); !isRebindPendingError(err) {
		t.Fatalf("third account after switch error = %v, want errRebindPending", err)
	}
}

// Status() 要带出 LastBoundUser——前端提示区显示「本机绑定 X」的来源。
func TestRebindGate_StatusCarriesLastBoundUser(t *testing.T) {
	s, _ := seedBoundAgent(t, "id:1")
	s.DisableWithReason("logout")
	st := s.Status()
	if st.LastBoundUser != "id:1" {
		t.Fatalf("Status().LastBoundUser = %q, want id:1", st.LastBoundUser)
	}
}
