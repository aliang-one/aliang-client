package services

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// PeerTransferFileLocal 统一互传入口(Phase 3 互传语义统一,2026-11-29):
// 「二选一、缺省侧=本机」契约——sourceID/targetID 恰好一个非空;fetch 方向
// (target 缺省)发 {source_device_id, source_path}(存量形状,零漂移);push
// 方向(source 缺省)发 {target_device_id, source_device_id=本机, source_path}。
// 出站经 doAgentServerJSON 恒带设备头+user JWT(设备身份=云端 grants 判定前提)。
// 取代 peer_fetch_file 单向语义:AI 面只见「transfer(A→B)」,fetch/push 二分
// 从模型视野消失。

func TestPeerTransferFileLocal_FetchDirection(t *testing.T) {
	ts := newPeerToolsTestServer(t, http.StatusCreated, `{"transfer":{"transfer_id":"tr-fetch-1","status":"pending"}}`)
	svc := peerToolsTestEnv(t, ts)

	text, err := svc.PeerTransferFileLocal(t.Context(), "device-a", "", "/srv/a.txt")
	if err != nil {
		t.Fatalf("PeerTransferFileLocal() error = %v", err)
	}
	method, path, auth, devID, body := ts.last()
	if method != http.MethodPost || path != "/api/transfers" {
		t.Fatalf("request = %s %s, want POST /api/transfers", method, path)
	}
	if auth == "" || devID != "device-b" {
		t.Fatalf("outbound must carry Authorization + X-Aliang-Device-ID(device-b), got auth=%q dev=%q", auth, devID)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, body)
	}
	if payload["source_device_id"] != "device-a" {
		t.Fatalf("fetch body source_device_id = %v, want device-a", payload["source_device_id"])
	}
	if payload["source_path"] != "/srv/a.txt" {
		t.Fatalf("fetch body source_path = %v", payload["source_path"])
	}
	if _, exists := payload["target_device_id"]; exists {
		t.Fatalf("fetch body must NOT carry target_device_id (server shape contract), got %v", payload["target_device_id"])
	}
	if !strings.Contains(text, "tr-fetch-1") {
		t.Fatalf("result must mention transfer_id, got %.200s", text)
	}
}

func TestPeerTransferFileLocal_PushDirection(t *testing.T) {
	ts := newPeerToolsTestServer(t, http.StatusCreated, `{"transfer":{"transfer_id":"tr-push-1","status":"pending"}}`)
	svc := peerToolsTestEnv(t, ts)

	text, err := svc.PeerTransferFileLocal(t.Context(), "", "device-a", "/srv/a.txt")
	if err != nil {
		t.Fatalf("PeerTransferFileLocal() error = %v", err)
	}
	_, path, _, _, body := ts.last()
	if path != "/api/transfers" {
		t.Fatalf("request path = %s, want /api/transfers", path)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, body)
	}
	if payload["target_device_id"] != "device-a" {
		t.Fatalf("push body target_device_id = %v, want device-a", payload["target_device_id"])
	}
	// push 的 source 恒=发起机(本机):服务端 v1 禁 relay,push_source_not_self。
	if payload["source_device_id"] != "device-b" {
		t.Fatalf("push body source_device_id = %v, want self (device-b)", payload["source_device_id"])
	}
	if payload["source_path"] != "/srv/a.txt" {
		t.Fatalf("push body source_path = %v", payload["source_path"])
	}
	if !strings.Contains(text, "tr-push-1") {
		t.Fatalf("result must mention transfer_id, got %.200s", text)
	}
}

func TestPeerTransferFileLocal_RequiresExactlyOneRemoteEndpoint(t *testing.T) {
	ts := newPeerToolsTestServer(t, http.StatusCreated, `{"transfer":{"transfer_id":"tr-x"}}`)
	svc := peerToolsTestEnv(t, ts)

	if _, err := svc.PeerTransferFileLocal(t.Context(), "device-a", "device-b", "/x"); err == nil {
		t.Fatal("both endpoints set must be a local error (exactly-one contract)")
	}
	if _, err := svc.PeerTransferFileLocal(t.Context(), "", "", "/x"); err == nil {
		t.Fatal("neither endpoint set must be a local error (exactly-one contract)")
	}
	ts.mu.Lock()
	n := len(ts.methods)
	ts.mu.Unlock()
	if n != 0 {
		t.Fatalf("precheck failures must not burn a network round trip, got %d outbound requests", n)
	}
}

func TestPeerReasonReadable_TransferCodes(t *testing.T) {
	cases := []struct{ reason, wantSubstring string }{
		{"peer_transfer_not_allowed", "transfer master switch"},
		{"peer_transfer_grant_denied", "grant"},
		{"push_source_not_self", "source"},
		{"self_transfer_not_allowed", "itself"},
		{"device_fetch_target_forbidden", "upgraded"},
	}
	for _, tc := range cases {
		got := peerReasonReadable(tc.reason)
		if !strings.Contains(got, tc.wantSubstring) {
			t.Fatalf("peerReasonReadable(%q) = %.160s, want substring %q", tc.reason, got, tc.wantSubstring)
		}
	}
}
