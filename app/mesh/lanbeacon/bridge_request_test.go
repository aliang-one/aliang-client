package lanbeacon

import (
	"testing"
	"time"

	sshin "aliang.one/nursorgate/inbound/ssh"
	gossh "golang.org/x/crypto/ssh"
)

// 搭桥请求(NET-02 优化 A):C → B 的局域网内请求帧。本文件钉死四件事:
// 签名可验、签名域覆盖 scopes、时间窗拒绝、重放拒绝。

func newBridgeTestKey(t *testing.T) (*sshin.GeneratedIngressKey, gossh.PublicKey) {
	t.Helper()
	key, err := sshin.GenerateIngressKey()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pub, _, _, _, err := gossh.ParseAuthorizedKey([]byte(key.PublicKey))
	if err != nil {
		t.Fatalf("parse generated public key: %v", err)
	}
	return key, pub
}

func pubLineOf(t *testing.T, pub gossh.PublicKey) string {
	t.Helper()
	return string(gossh.MarshalAuthorizedKey(pub))
}

func sampleBridgeRequest(devID, pubLine, accountHash string, ts int64) BridgeRequestFields {
	return BridgeRequestFields{
		DeviceID:    devID,
		MeshPubKey:  pubLine,
		AccountHash: accountHash,
		Name:        "内网设备 C",
		Scopes:      []string{"egress"},
		TS:          ts,
	}
}

func TestBridgeRequestSignAndVerify(t *testing.T) {
	key, pub := newBridgeTestKey(t)
	f := sampleBridgeRequest("dev-c", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICc", "hash-c", time.Now().Unix())
	sig, err := SignBridgeRequest(key.PrivateKey, f)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if !VerifyBridgeRequest(pub, f, sig, time.Now().Unix()) {
		t.Fatal("valid signature must verify")
	}
}

// 签名域必须覆盖 scopes:攻击者把 egress 扩成 egress+peer 不得通过。
func TestBridgeRequestScopeIsSigned(t *testing.T) {
	key, pub := newBridgeTestKey(t)
	now := time.Now().Unix()
	f := sampleBridgeRequest("dev-c", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICc", "hash-c", now)
	sig, err := SignBridgeRequest(key.PrivateKey, f)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	tampered := f
	tampered.Scopes = []string{"egress", "peer"}
	if VerifyBridgeRequest(pub, tampered, sig, now) {
		t.Fatal("tampered scopes must not verify")
	}
}

func TestBridgeRequestRejectsStaleAndFuture(t *testing.T) {
	key, pub := newBridgeTestKey(t)
	now := time.Now().Unix()
	for _, ts := range []int64{now - 121, now + 121} {
		f := sampleBridgeRequest("dev-c", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICc", "hash-c", ts)
		sig, err := SignBridgeRequest(key.PrivateKey, f)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		if VerifyBridgeRequest(pub, f, sig, now) {
			t.Fatalf("ts=%d (offset %ds) must be rejected as stale/future", ts, ts-now)
		}
	}
}

func TestBridgeRequestRejectsReplay(t *testing.T) {
	key, pub := newBridgeTestKey(t)
	now := time.Now().Unix()
	f := sampleBridgeRequest("dev-c", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICc", "hash-c", now)
	sig, err := SignBridgeRequest(key.PrivateKey, f)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	w := &BridgeReplayWindow{}
	if !VerifyBridgeRequest(pub, f, sig, now) || !w.Accept(f.DeviceID, f.TS) {
		t.Fatal("first delivery must be accepted")
	}
	if w.Accept(f.DeviceID, f.TS) {
		t.Fatal("replay with same ts must be rejected")
	}
	older := f
	older.TS = now - 1
	olderSig, err := SignBridgeRequest(key.PrivateKey, older)
	if err != nil {
		t.Fatalf("sign older: %v", err)
	}
	if VerifyBridgeRequest(pub, older, olderSig, now) && w.Accept(older.DeviceID, older.TS) {
		t.Fatal("replay with older ts must be rejected")
	}
}

func TestBridgeRequestRejectsUnknownAndEmptyScopes(t *testing.T) {
	key, _ := newBridgeTestKey(t)
	now := time.Now().Unix()
	for _, scopes := range [][]string{nil, {}, {"admin"}, {"egress", "admin"}} {
		f := sampleBridgeRequest("dev-c", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICc", "hash-c", now)
		f.Scopes = scopes
		if _, err := SignBridgeRequest(key.PrivateKey, f); err == nil {
			t.Fatalf("scopes=%v must fail to sign", scopes)
		}
	}
}
