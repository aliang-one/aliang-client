package services

// mesh roster 同步单测(自动组网批次):缓存读写/准入组合闸三段
// (auto_peers 开关→beacon 四要素→roster 核验)的排布语义钉。
// 组合闸本体在 tunnel.WireMeshAutoPeerProbe 闭包(依赖 config/tunnel 双
// 层,单测以 MeshAutoPeerFor nil 语义+探针镜像复刻排布);roster 缓存/
// 访问器在此直测。

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"aliang.one/nursorgate/app/mesh/lanbeacon"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
)

func TestMeshRosterEntryFor(t *testing.T) {
	meshRosterMu.Lock()
	meshRosterCache = map[string]meshRosterEntry{
		"dev-real": {PubKeyLine: "ssh-ed25519 AAAA_real", HostKeyFp: "SHA256:real"},
	}
	meshRosterMu.Unlock()
	t.Cleanup(func() { seedMeshRosterForTest(nil) })

	if pubLine, fp, ok := MeshRosterEntryFor("dev-real"); !ok || pubLine != "ssh-ed25519 AAAA_real" || fp != "SHA256:real" {
		t.Fatalf("命中条目字段不符: %q %q %v", pubLine, fp, ok)
	}
	if _, _, ok := MeshRosterEntryFor("dev-miss"); ok {
		t.Fatal("未命中应 false")
	}
}

// TestMeshAutoPeerForNoProbeConfig 探针未注入 = MeshAutoPeerFor 恒 false
// (config 层缝的 nil 语义——routing/tcp/delegate 三面 fail-closed 的根基)。
func TestMeshAutoPeerForNoProbeConfig(t *testing.T) {
	config.SetMeshAutoPeerProbe(nil)
	t.Cleanup(func() { config.SetMeshAutoPeerProbe(nil) })
	if _, ok := config.MeshAutoPeerFor("dev-any"); ok {
		t.Fatal("探针未注入应恒未命中")
	}
}

// TestAutoPeersViewPromotion 派生视图 promotion 语义(与
// lanbeacon.AutoPeers 同源;此处以 services 视角复验 beacon 侧调用路径的
// 数据形状——四要素闸的单元钉在 lanbeacon 包,此处只验装配投影)。
func TestAutoPeersViewPromotion(t *testing.T) {
	if got := lanbeacon.AutoPeers(); got == nil {
		t.Fatal("Default() 未装配时 AutoPeers 应返回空数组而非 nil(/api 序列化契约)")
	}
}

// TestMeshRosterSyncStatusThreeStates 三态齐全(D2):从未同步(synced=false)
// / 同步过且健康(last_error 空)/ 同步过但上一轮失败(last_error 非空)。
// 末段再真走一次 fetchMeshRoster 成功 fetch(包内先例:直调
// callAgentServer+httptest,零外部依赖),钉死「成功轮清零 last_error」行
// ——否则该清零行零测试路径经过。
func TestMeshRosterSyncStatusThreeStates(t *testing.T) {
	t.Cleanup(func() {
		meshRosterMu.Lock()
		meshRosterCache = nil
		meshRosterFetchedAt = time.Time{}
		meshRosterLastError = ""
		meshRosterMu.Unlock()
	})

	// 态 1:从未同步(D1 未接线即此态)
	meshRosterMu.Lock()
	meshRosterCache = nil
	meshRosterFetchedAt = time.Time{}
	meshRosterLastError = ""
	meshRosterMu.Unlock()
	st := MeshRosterSyncStatus()
	if st.Synced || st.LastSyncAt != "" || st.LastError != "" {
		t.Fatalf("从未同步态应为全零: %+v", st)
	}

	// 态 2:同步过且健康
	seedMeshRosterForTest(map[string]meshRosterEntry{"dev-a": {PubKeyLine: "k", HostKeyFp: "f"}})
	st = MeshRosterSyncStatus()
	if !st.Synced || st.LastSyncAt == "" || st.LastError != "" {
		t.Fatalf("健康态应为 synced=true+时间+无错: %+v", st)
	}
	if _, err := time.Parse(time.RFC3339, st.LastSyncAt); err != nil {
		t.Fatalf("last_sync_at 应为 RFC3339: %v", err)
	}

	// 态 3:上一轮拉取失败(旧缓存仍在)。记账 helper 同包直调(零 HTTP
	// 依赖);先手工归零,保证非空是 helper 写入的功劳而非态 1 遗留。
	meshRosterMu.Lock()
	meshRosterLastError = ""
	meshRosterMu.Unlock()
	recordMeshRosterFetchError(errors.New("502 bad gateway"))
	st = MeshRosterSyncStatus()
	if !st.Synced || st.LastError == "" {
		t.Fatalf("失败态应为 synced=true+last_error 非空: %+v", st)
	}
	if st.LastError != "502 bad gateway" {
		t.Fatalf("last_error 应贯通记账原文: %q", st.LastError)
	}

	// 态 4(清零行钉扎):真走一次 fetchMeshRoster 成功 fetch——态 3 留下的
	// 错误必须被成功轮清零;响应字段带前导空白,顺带钉死清洗循环的 TrimSpace。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"roster":[{"device_id":"dev-x","mesh_pub_key":" kx","host_key_fingerprint":" fx"}]}`))
	}))
	defer srv.Close()
	svc := &AgentService{client: &http.Client{Timeout: 2 * time.Second}}
	fetchMeshRoster(svc, &config.Config{Core: &config.CoreConfig{AgentServer: srv.URL}})
	st = MeshRosterSyncStatus()
	if !st.Synced || st.LastError != "" {
		t.Fatalf("成功轮应清零 last_error: %+v", st)
	}
	if pubLine, fp, ok := MeshRosterEntryFor("dev-x"); !ok || pubLine != "kx" || fp != "fx" {
		t.Fatalf("成功轮应落清洗后缓存: %q %q %v", pubLine, fp, ok)
	}
}

// resetMeshRosterForTest 归零 roster 同步态(缓存/时间戳/错误),用例起步与收尾各一次。
func resetMeshRosterForTest() {
	meshRosterMu.Lock()
	meshRosterCache = nil
	meshRosterFetchedAt = time.Time{}
	meshRosterLastError = ""
	meshRosterMu.Unlock()
}

// newMeshRosterTestServer 起充当 roster 端点的 httptest:计数命中并回单条名单。
func newMeshRosterTestServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/api/agent/mesh-roster" {
			t.Errorf("roster 拉取路径 = %s, want /api/agent/mesh-roster", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"roster":[{"device_id":"dev-y","mesh_pub_key":"ky","host_key_fingerprint":"fy"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// pointUnconfiguredMeshConfigAt 把全局配置指到 roster 测试端点,customer 段无
// mesh 键(用户从未触及 mesh 的合法态)。
func pointUnconfiguredMeshConfigAt(t *testing.T, srvURL string) {
	t.Helper()
	prev := config.GetGlobalConfig()
	config.SetGlobalConfig(&config.Config{
		Core:     &config.CoreConfig{AgentServer: srvURL},
		Customer: &config.CustomerConfig{},
	})
	t.Cleanup(func() { config.SetGlobalConfig(prev) })
}

// TestMeshRosterSyncUnconfiguredMeshFetches mesh 块缺失(Mesh==nil,用户从未
// 触及 mesh 的合法态)时 roster 同步照常拉取:总开关 nil=默认开,状态面对此
// 报 enable=true(/api/mesh/status 结构体初值);若同步循环却因 Mesh==nil 整轮
// 早退,roster 就永远停在 synced=false 且 last_error 为空——「开关开而功能
// 从未运行、连失败都不记」的假绿现场(全量未配置设备的信任锚永不落地)。
// 经 syncMeshRosterOnce 本体(守卫所在层)驱动,httptest 充当 roster 端点。
func TestMeshRosterSyncUnconfiguredMeshFetches(t *testing.T) {
	auth.ResetAuthPersistenceForTest()
	t.Cleanup(auth.ResetAuthPersistenceForTest)
	resetMeshRosterForTest()
	t.Cleanup(resetMeshRosterForTest)
	// 已登录:roster 是「同账号名单」,拉取须有账号身份。
	if err := auth.SaveUserInfo(&auth.UserInfo{AccessToken: "test-user-jwt", TokenType: "Bearer"}); err != nil {
		t.Fatalf("SaveUserInfo() error = %v", err)
	}

	var hits atomic.Int32
	pointUnconfiguredMeshConfigAt(t, newMeshRosterTestServer(t, &hits).URL)

	syncMeshRosterOnce()

	if got := hits.Load(); got != 1 {
		t.Fatalf("mesh 块缺失时 roster 端点应被拉取 1 次, got %d", got)
	}
	st := MeshRosterSyncStatus()
	if !st.Synced || st.LastError != "" {
		t.Fatalf("mesh 块缺失时拉取成功应落 synced=true 且无错: %+v", st)
	}
	if pubLine, fp, ok := MeshRosterEntryFor("dev-y"); !ok || pubLine != "ky" || fp != "fy" {
		t.Fatalf("roster 条目应落缓存: %q %q %v", pubLine, fp, ok)
	}
}

// TestMeshRosterSyncSkipsWithoutCredential 无用户凭据(未登录/已登出)时整轮
// 静默:roster 是账号内资源,无凭据拉取必 401,且空鉴权的 401 不进通道退避。
// 总开关默认开之后未配置设备也进本循环——这道闸让登出态设备不至每 30s 白拉
// 一次并刷两行日志(改动前只有显式配置 mesh 的登出设备会如此)。
func TestMeshRosterSyncSkipsWithoutCredential(t *testing.T) {
	// 凭据库换一份空库:ResetAuthPersistenceForTest 只清内存句柄,磁盘上的
	// token 会被下一轮 Load 读回——须让「无凭据」成为真实前置(清理按 LIFO:
	// 先 Reset 关句柄,再由 Setenv 还原路径)。
	t.Setenv("ALIANG_AUTH_SESSION_DB", filepath.Join(t.TempDir(), "auth.data"))
	auth.ResetAuthPersistenceForTest()
	t.Cleanup(auth.ResetAuthPersistenceForTest)
	resetMeshRosterForTest()
	t.Cleanup(resetMeshRosterForTest)

	var hits atomic.Int32
	pointUnconfiguredMeshConfigAt(t, newMeshRosterTestServer(t, &hits).URL)

	syncMeshRosterOnce()

	if got := hits.Load(); got != 0 {
		t.Fatalf("无用户凭据时不应拉取 roster, got %d 次", got)
	}
	st := MeshRosterSyncStatus()
	if st.Synced || st.LastError != "" {
		t.Fatalf("无凭据跳过应保持未同步且不记错: %+v", st)
	}
}

// roster 自愈(2026-11-29 真机定谳):PhoneServer 的 meshIdentity 驻内存,pod
// 重启即清;agent 侧靠签名去重不重传 → roster 永远空。拉回 roster 后判自身
// 缺席/不一致就该清签名逼重传。
func TestRosterSelfStale(t *testing.T) {
	const pub, fp = "ssh-ed25519 AAAA", "SHA256:bbbb"
	cases := []struct {
		name   string
		roster map[string]meshRosterEntry
		selfID string
		want   string
	}{
		{"self missing", map[string]meshRosterEntry{}, "dev-a", "missing from roster"},
		{"self present and fresh", map[string]meshRosterEntry{"dev-a": {PubKeyLine: pub, HostKeyFp: fp}}, "dev-a", ""},
		{"pub mismatch", map[string]meshRosterEntry{"dev-a": {PubKeyLine: "ssh-ed25519 OTHER", HostKeyFp: fp}}, "dev-a", "entry stale on server"},
		{"fp mismatch", map[string]meshRosterEntry{"dev-a": {PubKeyLine: pub, HostKeyFp: "SHA256:zzzz"}}, "dev-a", "entry stale on server"},
		{"whitespace tolerant", map[string]meshRosterEntry{"dev-a": {PubKeyLine: " " + pub + " ", HostKeyFp: fp}}, "dev-a", ""},
		{"no self id → never stale", map[string]meshRosterEntry{}, "", ""},
	}
	for _, c := range cases {
		got := rosterSelfStale(c.roster, c.selfID, pub, fp)
		if got != c.want {
			t.Errorf("%s: rosterSelfStale = %q, want %q", c.name, got, c.want)
		}
	}
	// 本机身份不齐(公钥空)不判——没东西可重传。
	if got := rosterSelfStale(map[string]meshRosterEntry{}, "dev-a", "", fp); got != "" {
		t.Errorf("no local pub must not flag stale, got %q", got)
	}
}

// 止血上限:连续 stale 超过 3 轮后不再清签名(不再重传),升级一条 Warn;
// roster 恢复正常后 streak 归零。真机:服务端旧版滤 self 时一天刷 3480 条。
func TestRosterSelfStaleGivesUpAfterMaxStreak(t *testing.T) {
	meshRosterMu.Lock()
	meshIdentitySig = "sig"
	meshRosterSelfStaleStreak = 0
	meshRosterMu.Unlock()
	t.Cleanup(func() {
		meshRosterMu.Lock()
		meshRosterSelfStaleStreak = 0
		meshRosterMu.Unlock()
	})

	// 前 3 轮:每次清签名、streak 递增。
	for i := 1; i <= meshRosterSelfStaleMaxStreak; i++ {
		meshRosterMu.Lock()
		meshIdentitySig = "sig"
		meshRosterMu.Unlock()
		applyMeshRosterSelfHeal(map[string]meshRosterEntry{}, "dev-a", "ssh-ed25519 AAAA", "SHA256:bbbb")
		meshRosterMu.Lock()
		gotSig, gotStreak := meshIdentitySig, meshRosterSelfStaleStreak
		meshRosterMu.Unlock()
		if gotSig != "" {
			t.Fatalf("round %d: signature must be cleared for re-upload, got %q", i, gotSig)
		}
		if gotStreak != i {
			t.Fatalf("round %d: streak = %d", i, gotStreak)
		}
	}
	// 第 4 轮(cap):清签名做最后一次重传 + Warn,streak 递增到 cap+1。
	meshRosterMu.Lock()
	meshIdentitySig = "sig"
	meshRosterMu.Unlock()
	applyMeshRosterSelfHeal(map[string]meshRosterEntry{}, "dev-a", "ssh-ed25519 AAAA", "SHA256:bbbb")
	meshRosterMu.Lock()
	gotSig, gotStreak := meshIdentitySig, meshRosterSelfStaleStreak
	meshRosterMu.Unlock()
	if gotSig != "" {
		t.Fatalf("at cap: signature must be cleared for the final re-upload, got %q", gotSig)
	}
	if gotStreak != meshRosterSelfStaleMaxStreak+1 {
		t.Fatalf("at cap: streak should be cap+1, got %d", gotStreak)
	}
	// 之后 cap+1..cap+9 轮:签名保留(静默)。
	for i := 1; i < meshRosterSelfStaleRetryEvery; i++ {
		meshRosterMu.Lock()
		meshIdentitySig = "sig"
		meshRosterMu.Unlock()
		applyMeshRosterSelfHeal(map[string]meshRosterEntry{}, "dev-a", "ssh-ed25519 AAAA", "SHA256:bbbb")
		meshRosterMu.Lock()
		gotSig = meshIdentitySig
		meshRosterMu.Unlock()
		if gotSig != "sig" {
			t.Fatalf("round cap+%d: must stay silent (sig kept), got %q", i, gotSig)
		}
	}
	// cap+10 轮:周期性探测,再清一次签名。
	meshRosterMu.Lock()
	meshIdentitySig = "sig"
	meshRosterMu.Unlock()
	applyMeshRosterSelfHeal(map[string]meshRosterEntry{}, "dev-a", "ssh-ed25519 AAAA", "SHA256:bbbb")
	meshRosterMu.Lock()
	gotSig = meshIdentitySig
	meshRosterMu.Unlock()
	if gotSig != "" {
		t.Fatalf("periodic probe round: signature must be cleared, got %q", gotSig)
	}
	// roster 恢复:streak 归零。
	applyMeshRosterSelfHeal(map[string]meshRosterEntry{"dev-a": {PubKeyLine: "ssh-ed25519 AAAA", HostKeyFp: "SHA256:bbbb"}}, "dev-a", "ssh-ed25519 AAAA", "SHA256:bbbb")
	meshRosterMu.Lock()
	gotStreak = meshRosterSelfStaleStreak
	meshRosterMu.Unlock()
	if gotStreak != 0 {
		t.Fatalf("healthy roster must reset streak, got %d", gotStreak)
	}
}
