package services

import (
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	sshin "aliang.one/nursorgate/inbound/ssh"

	"aliang.one/nursorgate/app/http/storage"
	"aliang.one/nursorgate/processor/config"
)

func resetBridgePinnerTestEnv(t *testing.T) {
	t.Helper()
	config.ResetGlobalConfigForTest()
	config.ResetEffectiveConfigCommitCoordinatorForTest()
	storage.ResetSoftwareConfigDBForTest()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	t.Cleanup(func() {
		config.ResetGlobalConfigForTest()
		config.ResetEffectiveConfigCommitCoordinatorForTest()
		storage.ResetSoftwareConfigDBForTest()
	})
}

// realPubLine 生成一把真 Ed25519 mesh 身份密钥,返回 authorized_keys 行。
// config.Validate 会真的解析 base64,假键过不了。
func realPubLine(t *testing.T) string {
	t.Helper()
	key, err := sshin.GenerateIngressKey()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pub, _, _, _, err := gossh.ParseAuthorizedKey([]byte(key.PublicKey))
	if err != nil {
		t.Fatalf("parse pub: %v", err)
	}
	return strings.TrimSpace(string(gossh.MarshalAuthorizedKey(pub)))
}

func seedBridgePinnerConfig(t *testing.T, existingKeys []string, forward bool) {
	t.Helper()
	mesh := &config.MeshConfig{}
	mesh.ForwardEnable = &forward
	baseCfg := &config.Config{
		Core: &config.CoreConfig{APIServer: "https://api.aliang.one"},
		Customer: &config.CustomerConfig{
			Mesh: mesh,
			SSHIngress: &config.SSHIngressConfig{
				Enable:             boolPtr(true),
				MeshAuthorizedKeys: existingKeys,
			},
		},
	}
	config.SetGlobalConfig(baseCfg)
}

// 批准后钉扎:公钥追加进 mesh_authorized_keys(尾注释=device_id),
// forward_enable 翻 true。存量键不丢。
func TestBridgePinnerApproveAppendsKeyAndEnablesForward(t *testing.T) {
	resetBridgePinnerTestEnv(t)
	oldKey := realPubLine(t)
	newKey := realPubLine(t)
	seedBridgePinnerConfig(t, []string{oldKey + " dev-old"}, false)

	p := NewBridgePinner(NewCustomerConfigService())
	err := p.Pin(BridgeRequest{
		DeviceID:   "dev-c",
		MeshPubKey: newKey,
		Scopes:     []string{"egress"},
	})
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	cfg := config.GetGlobalConfig()
	keys := cfg.Customer.SSHIngress.MeshAuthorizedKeys
	if len(keys) != 2 || keys[0] != oldKey+" dev-old" {
		t.Fatalf("existing keys must survive: %v", keys)
	}
	want := newKey + " dev-c"
	if keys[1] != want {
		t.Fatalf("appended key = %q, want %q", keys[1], want)
	}
	if !cfg.Customer.Mesh.EffectiveForwardEnabled() {
		t.Fatal("forward_enable must be true after approve")
	}
}

// 幂等:同设备重复批准不重复追加。
func TestBridgePinnerIsIdempotent(t *testing.T) {
	resetBridgePinnerTestEnv(t)
	seedBridgePinnerConfig(t, nil, false)
	p := NewBridgePinner(NewCustomerConfigService())
	req := BridgeRequest{DeviceID: "dev-c", MeshPubKey: realPubLine(t), Scopes: []string{"egress"}}
	if err := p.Pin(req); err != nil {
		t.Fatalf("Pin#1: %v", err)
	}
	if err := p.Pin(req); err != nil {
		t.Fatalf("Pin#2: %v", err)
	}
	keys := config.GetGlobalConfig().Customer.SSHIngress.MeshAuthorizedKeys
	if len(keys) != 1 {
		t.Fatalf("idempotent Pin must not duplicate: %v", keys)
	}
}

// 只申请 peer(互访)不申请 egress 的,不开 forward_enable——forward 是
// 「允许被搭桥出网」,互访不需要它。
func TestBridgePinnerPeerOnlyDoesNotEnableForward(t *testing.T) {
	resetBridgePinnerTestEnv(t)
	seedBridgePinnerConfig(t, nil, false)
	p := NewBridgePinner(NewCustomerConfigService())
	if err := p.Pin(BridgeRequest{DeviceID: "dev-c", MeshPubKey: realPubLine(t), Scopes: []string{"peer"}}); err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if config.GetGlobalConfig().Customer.Mesh.EffectiveForwardEnabled() {
		t.Fatal("peer-only request must not enable forward")
	}
	if got := config.GetGlobalConfig().Customer.SSHIngress.MeshAuthorizedKeys; len(got) != 1 {
		t.Fatalf("peer-only must still pin the key: %v", got)
	}
}

// 公钥行形态不合法(不是 ssh-xxx 开头)直接拒,不写进 authorized_keys。
func TestBridgePinnerRejectsMalformedKey(t *testing.T) {
	resetBridgePinnerTestEnv(t)
	seedBridgePinnerConfig(t, nil, false)
	p := NewBridgePinner(NewCustomerConfigService())
	err := p.Pin(BridgeRequest{DeviceID: "dev-c", MeshPubKey: "not-a-key", Scopes: []string{"egress"}})
	if err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("malformed key must fail with 'malformed', got %v", err)
	}
	if got := config.GetGlobalConfig().Customer.SSHIngress.MeshAuthorizedKeys; len(got) != 0 {
		t.Fatalf("nothing must be written: %v", got)
	}
}

// 撤销/拒绝后要把对应公钥从 mesh_authorized_keys 删掉——按尾注释 device_id
// 精确匹配(公钥本体可能轮换,只认注释)。存量其它键不动;不存在幂等。
func TestBridgePinnerUnpinRemovesKeyByDeviceComment(t *testing.T) {
	resetBridgePinnerTestEnv(t)
	keepKey := realPubLine(t)
	targetKey := realPubLine(t)
	seedBridgePinnerConfig(t, []string{keepKey + " dev-keep", targetKey + " dev-c"}, false)
	p := NewBridgePinner(NewCustomerConfigService())
	if err := p.Unpin(BridgeRequest{DeviceID: "dev-c"}); err != nil {
		t.Fatalf("Unpin: %v", err)
	}
	keys := config.GetGlobalConfig().Customer.SSHIngress.MeshAuthorizedKeys
	if len(keys) != 1 || keys[0] != keepKey+" dev-keep" {
		t.Fatalf("only dev-c key must be removed, got %v", keys)
	}
	// 幂等:再删一次不报错不变。
	if err := p.Unpin(BridgeRequest{DeviceID: "dev-c"}); err != nil {
		t.Fatalf("Unpin#2: %v", err)
	}
	if got := config.GetGlobalConfig().Customer.SSHIngress.MeshAuthorizedKeys; len(got) != 1 {
		t.Fatalf("idempotent unpin changed keys: %v", got)
	}
}

// 畸形 device_id 拒,不动配置。
func TestBridgePinnerUnpinRejectsMalformedDeviceID(t *testing.T) {
	resetBridgePinnerTestEnv(t)
	seedBridgePinnerConfig(t, []string{realPubLine(t) + " dev-c"}, false)
	p := NewBridgePinner(NewCustomerConfigService())
	for _, bad := range []string{"", "dev-c extra", "not-dev"} {
		if err := p.Unpin(BridgeRequest{DeviceID: bad}); err == nil {
			t.Fatalf("malformed device_id %q must be rejected", bad)
		}
	}
	if got := config.GetGlobalConfig().Customer.SSHIngress.MeshAuthorizedKeys; len(got) != 1 {
		t.Fatalf("malformed unpin must not change keys: %v", got)
	}
}
