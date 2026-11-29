package services

import (
	"encoding/json"
	"net/http"
	"testing"
)

// PeerGrants 管理面(Phase 2 互传语义统一,2026-11-29):仪表盘经 agent 本地
// 路由 /api/agent/peer/grants 透传云端 /api/devices/{target}/peer-grants。
// target 缺省=本机;PUT scopes 空数组本地拒(服务端 zod min(1),不烧网络往返)。
func TestPeerGrantsLocal_GetPutDelete(t *testing.T) {
	ts := newPeerToolsTestServer(t, http.StatusOK, `{"device_id":"device-b","grants":[{"caller_device_id":"device-a","scopes":["transfer"],"granted_at":"2026-11-29T00:00:00Z"}]}`)
	svc := peerToolsTestEnv(t, ts)
	ctx := t.Context()

	// GET:target 缺省 → 本机
	grants, err := svc.PeerGrantsLocal(ctx, "")
	if err != nil {
		t.Fatalf("PeerGrantsLocal(GET) error = %v", err)
	}
	_, path, _, _, _ := ts.last()
	if path != "/api/devices/device-b/peer-grants" {
		t.Fatalf("GET path = %s, want /api/devices/device-b/peer-grants", path)
	}
	list := grants["grants"].([]map[string]interface{})
	if len(list) != 1 || list[0]["caller_device_id"] != "device-a" {
		t.Fatalf("grants shape broken: %+v", list)
	}

	// PUT:scopes 走 transfer scope
	ts2 := newPeerToolsTestServer(t, http.StatusOK, `{"device_id":"device-b","caller_device_id":"device-a","scopes":["transfer"],"granted_at":"2026-11-29T00:00:00Z"}`)
	svc2 := peerToolsTestEnv(t, ts2)
	if _, err := svc2.PeerGrantSetLocal(ctx, "device-b", "device-a", []string{"exec", "fetch", "transfer"}); err != nil {
		t.Fatalf("PeerGrantSetLocal error = %v", err)
	}
	method, path2, _, _, body := ts2.last()
	if method != http.MethodPut || path2 != "/api/devices/device-b/peer-grants" {
		t.Fatalf("PUT = %s %s, want PUT /api/devices/device-b/peer-grants", method, path2)
	}
	var payload map[string]interface{}
	_ = json.Unmarshal([]byte(body), &payload)
	if payload["caller_device_id"] != "device-a" {
		t.Fatalf("PUT body caller = %v", payload["caller_device_id"])
	}
	scopes := payload["scopes"].([]interface{})
	if len(scopes) != 3 || scopes[2] != "transfer" {
		t.Fatalf("PUT body scopes = %v, want exec/fetch/transfer", scopes)
	}

	// DELETE
	ts3 := newPeerToolsTestServer(t, http.StatusOK, `{"device_id":"device-b","caller_device_id":"device-a","revoked":true}`)
	svc3 := peerToolsTestEnv(t, ts3)
	if _, err := svc3.PeerGrantRevokeLocal(ctx, "", "device-a"); err != nil {
		t.Fatalf("PeerGrantRevokeLocal error = %v", err)
	}
	method3, path3, _, _, _ := ts3.last()
	if method3 != http.MethodDelete || path3 != "/api/devices/device-b/peer-grants/device-a" {
		t.Fatalf("DELETE = %s %s", method3, path3)
	}
}

func TestPeerGrantsLocal_EmptyScopesRejectedLocally(t *testing.T) {
	ts := newPeerToolsTestServer(t, http.StatusOK, `{}`)
	svc := peerToolsTestEnv(t, ts)
	if _, err := svc.PeerGrantSetLocal(t.Context(), "", "device-a", nil); err == nil {
		t.Fatal("empty scopes must be rejected locally (server zod min(1))")
	}
	ts.mu.Lock()
	n := len(ts.methods)
	ts.mu.Unlock()
	if n != 0 {
		t.Fatalf("empty-scopes rejection must not burn a network round trip, got %d calls", n)
	}
}
