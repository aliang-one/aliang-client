package tcp

import (
	"testing"
	"time"

	meshproxy "aliang.one/nursorgate/outbound/proxy/mesh"
)

// resetMeshDialByPeerForTest 清空 per-peer 记录(包级 map,测试隔离)。
func resetMeshDialByPeerForTest(t *testing.T) {
	t.Helper()
	meshDialByPeerMu.Lock()
	meshDialByPeer = map[string]MeshDialRecord{}
	meshDialByPeerMu.Unlock()
	t.Cleanup(func() {
		meshDialByPeerMu.Lock()
		meshDialByPeer = map[string]MeshDialRecord{}
		meshDialByPeerMu.Unlock()
	})
}

// TestMeshDialByPeerRecordsAndReplaces per-peer 记录:成功拨号写入,同 peer
// 再拨覆盖为最近一次;空 deviceID/空载体不记录(失败路径无意义)。
func TestMeshDialByPeerRecordsAndReplaces(t *testing.T) {
	resetMeshDialByPeerForTest(t)

	recordMeshDialByPeer("dev-a", meshproxy.DialTrace{
		Used: "lan", Elapsed: 30 * time.Millisecond,
		Attempts: []meshproxy.CarrierAttempt{{Name: "lan", Status: "used"}},
	})
	recordMeshDialByPeer("dev-b", meshproxy.DialTrace{
		Used: "piko", Elapsed: 120 * time.Millisecond,
		Attempts: []meshproxy.CarrierAttempt{{Name: "piko", Status: "used"}},
	})
	got := MeshDialByPeer()
	if len(got) != 2 {
		t.Fatalf("MeshDialByPeer() len = %d, want 2", len(got))
	}
	if got[0].DeviceID != "dev-a" || got[0].Carrier != "lan" || got[0].Elapsed != 30*time.Millisecond {
		t.Fatalf("dev-a record = %+v", got[0])
	}

	// 同 peer 再拨:覆盖为最近一次
	recordMeshDialByPeer("dev-a", meshproxy.DialTrace{Used: "piko", Elapsed: 200 * time.Millisecond})
	got = MeshDialByPeer()
	if len(got) != 2 {
		t.Fatalf("覆盖后 len = %d, want 2", len(got))
	}
	if got[0].Carrier != "piko" || got[0].Elapsed != 200*time.Millisecond {
		t.Fatalf("dev-a 应被覆盖为 piko/200ms, got %+v", got[0])
	}

	// 空 deviceID / 空载体:不记录
	recordMeshDialByPeer("", meshproxy.DialTrace{Used: "lan"})
	recordMeshDialByPeer("dev-c", meshproxy.DialTrace{})
	if got := MeshDialByPeer(); len(got) != 2 {
		t.Fatalf("空键/空载体不应记录, len = %d", len(got))
	}
}
