package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"aliang.one/nursorgate/app/http/storage"
	sshin "aliang.one/nursorgate/inbound/ssh"
	"aliang.one/nursorgate/processor/config"
)

func newBridgeClientKey(t *testing.T) (privPEM, pubLine string) {
	t.Helper()
	key, err := sshin.GenerateIngressKey()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pub, _, _, _, err := gossh.ParseAuthorizedKey([]byte(key.PublicKey))
	if err != nil {
		t.Fatalf("parse pub: %v", err)
	}
	return key.PrivateKey, string(gossh.MarshalAuthorizedKey(pub))
}

func resetBridgeClientEnv(t *testing.T) {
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

func seedBridgeClientConfig(t *testing.T, selfID string) {
	t.Helper()
	priv, pub := newBridgeClientKey(t)
	mesh := &config.MeshConfig{PrivateKey: priv}
	on := true
	config.SetGlobalConfig(&config.Config{
		Core: &config.CoreConfig{APIServer: "https://api.aliang.one"},
		Customer: &config.CustomerConfig{
			Mesh: mesh,
			// mesh 配 peers 的保存期依赖:SSH 入口必须开,且至少一把 mesh 键。
			SSHIngress: &config.SSHIngressConfig{
				Enable:             &on,
				MeshAuthorizedKeys: []string{strings.TrimSpace(pub)},
			},
		},
	})
	_ = selfID
}

// C 发请求 → B 自动批准 → C 钉扎:B 的 device/host_key/addr 进 peers,
// fallback.next_hop=B, enable=true。
func TestBridgeClientApproveThenPinsPeer(t *testing.T) {
	resetBridgeClientEnv(t)
	seedBridgeClientConfig(t, "dev-c")
	priv, pub := newBridgeClientKey(t)
	rosterPub, _ := newBridgeClientKey(t)
	_ = rosterPub

	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0, "msg": "success",
			"data": map[string]any{"device_id": "dev-b", "state": "approved", "auto": true, "scopes": []string{"egress"}},
		})
	}))
	defer srv.Close()

	c := NewBridgeClient(nil)
	c.selfKey = func() (string, string) { return priv, pub }
	c.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	target := BridgeTarget{DeviceID: "dev-b", Addr: srv.URL, HostKeyFp: "SHA256:bbbb", Scopes: []string{"egress"}}
	res, err := c.Request(context.Background(), target)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if res.State != "approved" {
		t.Fatalf("state=%q, want approved", res.State)
	}
	// 请求体必须带签名与公钥。
	if gotBody["sig"] == "" || gotBody["mesh_pub_key"] != pub {
		t.Fatalf("request body missing signature/pubkey: %v", gotBody)
	}
	// 钉扎落盘。
	cfg := config.GetGlobalConfig()
	if len(cfg.Customer.Mesh.Peers) != 1 || cfg.Customer.Mesh.Peers[0].DeviceID != "dev-b" {
		t.Fatalf("peers not pinned: %+v", cfg.Customer.Mesh.Peers)
	}
	if cfg.Customer.Mesh.Peers[0].HostKey != "SHA256:bbbb" {
		t.Fatalf("host_key not pinned: %+v", cfg.Customer.Mesh.Peers[0])
	}
	if cfg.Customer.Mesh.Fallback == nil || cfg.Customer.Mesh.Fallback.NextHop != "dev-b" {
		t.Fatalf("fallback.next_hop not set: %+v", cfg.Customer.Mesh.Fallback)
	}
	if cfg.Customer.Mesh.Fallback == nil || cfg.Customer.Mesh.Fallback.Enable == nil || !*cfg.Customer.Mesh.Fallback.Enable {
		t.Fatalf("fallback.enable not true: %+v", cfg.Customer.Mesh.Fallback)
	}
}

// B 返回 pending:C 不钉扎,原样返回 pending 状态供 UI 显示「等待批准」。
func TestBridgeClientPendingDoesNotPin(t *testing.T) {
	resetBridgeClientEnv(t)
	seedBridgeClientConfig(t, "dev-c")
	priv, pub := newBridgeClientKey(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0, "data": map[string]any{"device_id": "dev-b", "state": "pending"},
		})
	}))
	defer srv.Close()
	c := NewBridgeClient(nil)
	c.selfKey = func() (string, string) { return priv, pub }
	c.now = time.Now
	res, err := c.Request(context.Background(), BridgeTarget{DeviceID: "dev-b", Addr: srv.URL, HostKeyFp: "SHA256:bbbb"})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if res.State != "pending" {
		t.Fatalf("state=%q, want pending", res.State)
	}
	if cfg := config.GetGlobalConfig(); len(cfg.Customer.Mesh.Peers) != 0 {
		t.Fatalf("pending must not pin: %+v", cfg.Customer.Mesh.Peers)
	}
}

// B 返回 403(验签失败/重放):C 侧报错,不钉扎。
func TestBridgeClientForbiddenIsError(t *testing.T) {
	resetBridgeClientEnv(t)
	seedBridgeClientConfig(t, "dev-c")
	priv, pub := newBridgeClientKey(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":102,"msg":"signature verification failed"}`))
	}))
	defer srv.Close()
	c := NewBridgeClient(nil)
	c.selfKey = func() (string, string) { return priv, pub }
	c.now = time.Now
	if _, err := c.Request(context.Background(), BridgeTarget{DeviceID: "dev-b", Addr: srv.URL, HostKeyFp: "SHA256:bbbb"}); err == nil {
		t.Fatal("403 must surface as error")
	}
}

// 目标 host_key 为空(beacon 自报空=对端 ssh_ingress 未配置):拒绝发起,
// 不钉一个空指纹(fail-closed,MeshPeer.HostKey 空=该 peer 不可用)。
func TestBridgeClientRefusesEmptyHostKey(t *testing.T) {
	resetBridgeClientEnv(t)
	seedBridgeClientConfig(t, "dev-c")
	priv, pub := newBridgeClientKey(t)
	c := NewBridgeClient(nil)
	c.selfKey = func() (string, string) { return priv, pub }
	if _, err := c.Request(context.Background(), BridgeTarget{DeviceID: "dev-b", Addr: "http://127.0.0.1:1", HostKeyFp: "  "}); err == nil {
		t.Fatal("empty host_key must be refused before sending")
	}
}

// 端口替换:beacon 给的 addr 带 mesh_port(代理载体口,server 形态不开),
// 搭桥请求要打到 MgmtPort(管理面)。MgmtPort=0 时原样(旧版兼容)。
func TestBridgeTargetEndpointReplacesPort(t *testing.T) {
	cases := []struct {
		name   string
		target BridgeTarget
		want   string
	}{
		{"replaces mesh_port with mgmt_port", BridgeTarget{Addr: "http://172.16.222.1:56432", MgmtPort: 56431}, "http://172.16.222.1:56431/api/mesh/bridge/request"},
		{"keeps addr when mgmt_port is 0", BridgeTarget{Addr: "http://10.0.0.5:56432/"}, "http://10.0.0.5:56432/api/mesh/bridge/request"},
		{"keeps addr when mgmt_port out of range", BridgeTarget{Addr: "http://10.0.0.5:56432", MgmtPort: 70000}, "http://10.0.0.5:56432/api/mesh/bridge/request"},
		{"ipv6 host gets brackets", BridgeTarget{Addr: "http://[fd00::1]:56432", MgmtPort: 56431}, "http://[fd00::1]:56431/api/mesh/bridge/request"},
	}
	for _, c := range cases {
		if got := c.target.bridgeEndpoint(); got != c.want {
			t.Errorf("%s: endpoint = %q, want %q", c.name, got, c.want)
		}
	}
}

// peers.lan_addrs 端口优先 SSHPort(mesh-exit 载体是 SSH);0 时保留原端口。
func TestBridgeTargetLANAddrUsesSSHPort(t *testing.T) {
	cases := []struct {
		name   string
		target BridgeTarget
		want   string
	}{
		{"replaces with ssh_port", BridgeTarget{Addr: "http://172.16.222.1:56432", SSHPort: 56442}, "172.16.222.1:56442"},
		{"keeps when ssh_port is 0", BridgeTarget{Addr: "http://10.0.0.5:56432"}, "10.0.0.5:56432"},
	}
	for _, c := range cases {
		if got := c.target.lanAddrForPeer(); got != c.want {
			t.Errorf("%s: lan_addr = %q, want %q", c.name, got, c.want)
		}
	}
}
