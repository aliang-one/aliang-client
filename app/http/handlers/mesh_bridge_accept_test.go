package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"aliang.one/nursorgate/app/mesh/lanbeacon"
	sshin "aliang.one/nursorgate/inbound/ssh"
)

type bridgeTestPeer struct {
	key     *sshin.GeneratedIngressKey
	pub     gossh.PublicKey
	pubLine string
}

func newBridgeTestPeer(t *testing.T) *bridgeTestPeer {
	t.Helper()
	key, err := sshin.GenerateIngressKey()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	pub, _, _, _, err := gossh.ParseAuthorizedKey([]byte(key.PublicKey))
	if err != nil {
		t.Fatalf("parse pub: %v", err)
	}
	return &bridgeTestPeer{key: key, pub: pub, pubLine: string(bytes.TrimSpace(gossh.MarshalAuthorizedKey(pub)))}
}

// signedBody 造一条带签名的请求体。
func (p *bridgeTestPeer) signedBody(t *testing.T, devID, accountHash string, scopes []string, ts int64) []byte {
	t.Helper()
	sig, err := lanbeacon.SignBridgeRequest(p.key.PrivateKey, lanbeacon.BridgeRequestFields{
		DeviceID: devID, MeshPubKey: p.pubLine, AccountHash: accountHash, Name: "dev-" + devID, Scopes: scopes, TS: ts,
	})
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	body, _ := json.Marshal(map[string]any{
		"device_id": devID, "mesh_pub_key": p.pubLine, "account_hash": accountHash,
		"name": "dev-" + devID, "scopes": scopes, "ts": ts, "sig": sig,
	})
	return body
}

// newBridgeTestHandler 构造测试用 handler。roster 是 device_id → 公钥行的
// 带外权威种子(nil=无 roster,自动批准永不触发)。
func newBridgeTestHandler(t *testing.T, ownHash string, now *time.Time, roster map[string]string) (*MeshHandler, *BridgeAcceptor) {
	t.Helper()
	h := &MeshHandler{}
	a := NewBridgeAcceptor(func() string { return ownHash })
	if now != nil {
		a.now = func() time.Time { return *now }
	}
	if roster != nil {
		a.SetRosterLookup(func(deviceID string) (string, bool) {
			pub, ok := roster[deviceID]
			return pub, ok
		})
	}
	h.SetBridge(a)
	return h, a
}

func postBridge(t *testing.T, h *MeshHandler, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/bridge/request", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.HandleBridgeRequest(rec, req)
	return rec
}

func TestBridgeRequestSameAccountAutoApproves(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, a := newBridgeTestHandler(t, "hash-own", nil, map[string]string{"dev-c": peer.pubLine})
	rec := postBridge(t, h, peer.signedBody(t, "dev-c", "hash-own", []string{"egress"}, time.Now().Unix()))
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			State string `json:"state"`
			Auto  bool   `json:"auto"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Data.State != "approved" || !resp.Data.Auto {
		t.Fatalf("same account must auto-approve: state=%q auto=%v", resp.Data.State, resp.Data.Auto)
	}
	if a.Pending() != 0 {
		t.Fatalf("auto-approved must not sit in pending: %d", a.Pending())
	}
}

func TestBridgeRequestOtherAccountPendsUntilDecided(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, a := newBridgeTestHandler(t, "hash-own", nil, nil)
	rec := postBridge(t, h, peer.signedBody(t, "dev-x", "hash-other", []string{"egress"}, time.Now().Unix()))
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if a.Pending() != 1 {
		t.Fatalf("other account must pend: pending=%d", a.Pending())
	}
	// 仪表盘批准。
	if _, err := a.Decide("dev-x", true); err != nil {
		t.Fatalf("decide: %v", err)
	}
	if a.Pending() != 0 {
		t.Fatalf("after approve pending=%d, want 0", a.Pending())
	}
	for _, r := range a.List() {
		if r.DeviceID == "dev-x" && r.State != "approved" {
			t.Fatalf("dev-x state=%q, want approved", r.State)
		}
	}
	// 重复表态:已不是 pending,必须报错。
	if _, err := a.Decide("dev-x", true); err == nil {
		t.Fatal("second decide on resolved request must fail")
	}
}

func TestBridgeRequestRejectKeepsRecord(t *testing.T) {
	peer := newBridgeTestPeer(t)
	_, a := newBridgeTestHandler(t, "hash-own", nil, nil)
	if _, err := a.Ingest(peer.signedBody(t, "dev-x", "hash-other", []string{"peer"}, time.Now().Unix()), "127.0.0.1:1"); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if _, err := a.Decide("dev-x", false); err != nil {
		t.Fatalf("decide reject: %v", err)
	}
	for _, r := range a.List() {
		if r.DeviceID == "dev-x" && r.State != "rejected" {
			t.Fatalf("dev-x state=%q, want rejected", r.State)
		}
	}
}

// AccountHash 对(可嗅探)但请求公钥与 roster 登记的不一致:攻击者伪造
// device_id  自签钥匙冒同账号,不得自动批准。
func TestBridgeRequestSameHashButUnregisteredKeyDoesNotAutoApprove(t *testing.T) {
	attacker := newBridgeTestPeer(t)
	victim := newBridgeTestPeer(t)
	// roster 登记的是 victim 的钥匙;attacker 冒用 victim 的 device_id。
	h, a := newBridgeTestHandler(t, "hash-own", nil, map[string]string{"dev-victim": victim.pubLine})
	rec := postBridge(t, h, attacker.signedBody(t, "dev-victim", "hash-own", []string{"egress"}, time.Now().Unix()))
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if a.Pending() != 1 {
		t.Fatalf("unregistered key must pend, not auto-approve: pending=%d", a.Pending())
	}
}

// 没有 roster(未登录/未拉取):即使 AccountHash 相等也不自动批准。
func TestBridgeRequestNoRosterNeverAutoApproves(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, a := newBridgeTestHandler(t, "hash-own", nil, nil)
	rec := postBridge(t, h, peer.signedBody(t, "dev-c", "hash-own", []string{"egress"}, time.Now().Unix()))
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if a.Pending() != 1 {
		t.Fatalf("no roster must pend: pending=%d", a.Pending())
	}
}

func TestBridgeRequestForgedSignatureRejected(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, _ := newBridgeTestHandler(t, "hash-own", nil, nil)
	body := peer.signedBody(t, "dev-c", "hash-own", []string{"egress"}, time.Now().Unix())
	// 篡改 scopes 但保留原签名。
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	m["scopes"] = []string{"egress", "peer"}
	forged, _ := json.Marshal(m)
	rec := postBridge(t, h, forged)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("forged scopes status=%d, want 403", rec.Code)
	}
}

func TestBridgeRequestReplayRejected(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, _ := newBridgeTestHandler(t, "hash-own", nil, nil)
	body := peer.signedBody(t, "dev-c", "hash-own", []string{"egress"}, time.Now().Unix())
	if rec := postBridge(t, h, body); rec.Code != 200 {
		t.Fatalf("first status=%d", rec.Code)
	}
	if rec := postBridge(t, h, body); rec.Code != http.StatusForbidden {
		t.Fatalf("replay status=%d, want 403", rec.Code)
	}
}

func TestBridgeRequestQueueFullAndExpiry(t *testing.T) {
	peer := newBridgeTestPeer(t)
	now := time.Now()
	_, a := newBridgeTestHandler(t, "hash-own", &now, nil)
	a.maxPending = 2
	for i, id := range []string{"dev-1", "dev-2"} {
		if _, err := a.Ingest(peer.signedBody(t, id, "hash-other", []string{"egress"}, now.Unix()), ""); err != nil {
			t.Fatalf("ingest %d: %v", i, err)
		}
	}
	if _, err := a.Ingest(peer.signedBody(t, "dev-3", "hash-other", []string{"egress"}, now.Unix()), ""); err == nil {
		t.Fatal("third pending must hit queue limit")
	}
	// 推进 11 分钟:两条 pending 过期清退。
	later := now.Add(11 * time.Minute)
	a.now = func() time.Time { return later }
	if a.Pending() != 0 {
		t.Fatalf("expired pending must be evicted: %d", a.Pending())
	}
}

func TestBridgeDecideAndListRequireOwnerSession(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, _ := newBridgeTestHandler(t, "hash-own", nil, nil)
	if _, err := h.bridge.Ingest(peer.signedBody(t, "dev-x", "hash-other", []string{"egress"}, time.Now().Unix()), ""); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	// 非回环且无 session:401。
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/bridge/decide", bytes.NewReader([]byte(`{"device_id":"dev-x","approve":true}`)))
	req.RemoteAddr = "10.0.0.9:1234"
	rec := httptest.NewRecorder()
	h.HandleBridgeDecide(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback decide status=%d, want 401", rec.Code)
	}
}

// 真机验证抓出:C 第一次 apply 拿 pending → B 批准 → C 第二次 apply 轮询,
// 第二次请求不能把 approved 覆盖回 pending(C 靠重发拿批准结果)。
func TestBridgeRequestResendKeepsDecidedState(t *testing.T) {
	peer := newBridgeTestPeer(t)
	_, a := newBridgeTestHandler(t, "hash-own", nil, nil)
	now := time.Now().Unix()
	if _, err := a.Ingest(peer.signedBody(t, "dev-x", "hash-other", []string{"egress"}, now), ""); err != nil {
		t.Fatalf("ingest#1: %v", err)
	}
	if _, err := a.Decide("dev-x", true); err != nil {
		t.Fatalf("decide: %v", err)
	}
	// C 用新 ts 重发(新签名——重放窗放行)。
	res, err := a.Ingest(peer.signedBody(t, "dev-x", "hash-other", []string{"egress"}, now+1), "")
	if err != nil {
		t.Fatalf("ingest#2: %v", err)
	}
	if res.State != "approved" {
		t.Fatalf("resend after approve must return approved, got %q", res.State)
	}
	if a.Pending() != 0 {
		t.Fatalf("resend must not re-pend: %d", a.Pending())
	}
	// rejected 同理保持(另一个设备走拒绝路径)。
	if _, err := a.Ingest(peer.signedBody(t, "dev-y", "hash-other", []string{"egress"}, now+1), ""); err != nil {
		t.Fatalf("ingest dev-y: %v", err)
	}
	if _, err := a.Decide("dev-y", false); err != nil {
		t.Fatalf("decide reject: %v", err)
	}
	resY, _ := a.Ingest(peer.signedBody(t, "dev-y", "hash-other", []string{"egress"}, now+2), "")
	if resY.State != "rejected" {
		t.Fatalf("resend after reject must return rejected, got %q", resY.State)
	}
}

// 拒绝触发 onReject(Unpin);Revoke 把 approved 翻 rejected 并触发 onReject,
// 再 Revoke 幂等不重复触发。
func TestBridgeDecideRejectAndRevokeFireUnpin(t *testing.T) {
	peer := newBridgeTestPeer(t)
	h, a := newBridgeTestHandler(t, "hash-own", nil, nil)
	var rejected []string
	a.SetOnReject(func(r BridgeRequest) error { rejected = append(rejected, r.DeviceID); return nil })
	_ = h
	now := time.Now().Unix()
	if _, err := a.Ingest(peer.signedBody(t, "dev-x", "hash-other", []string{"egress"}, now), ""); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if _, err := a.Decide("dev-x", false); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if len(rejected) != 1 || rejected[0] != "dev-x" {
		t.Fatalf("reject must fire unpin once: %v", rejected)
	}
	// 另一个设备:批准后撤销。
	if _, err := a.Ingest(peer.signedBody(t, "dev-y", "hash-other", []string{"egress"}, now), ""); err != nil {
		t.Fatalf("ingest dev-y: %v", err)
	}
	if _, err := a.Decide("dev-y", true); err != nil {
		t.Fatalf("approve dev-y: %v", err)
	}
	if len(rejected) != 1 {
		t.Fatalf("approve must not fire unpin: %v", rejected)
	}
	br, err := a.Revoke("dev-y")
	if err != nil || br.State != "rejected" {
		t.Fatalf("revoke: br=%+v err=%v", br, err)
	}
	if len(rejected) != 2 || rejected[1] != "dev-y" {
		t.Fatalf("revoke must fire unpin: %v", rejected)
	}
	if _, err := a.Revoke("dev-y"); err != nil {
		t.Fatalf("revoke#2 (idempotent): %v", err)
	}
	if len(rejected) != 2 {
		t.Fatalf("idempotent revoke must not re-fire unpin: %v", rejected)
	}
	if _, err := a.Revoke("dev-nope"); err == nil {
		t.Fatal("revoke unknown device must fail")
	}
}
