// transfer_proxy_route_removed_test.go — 死代理腿拆除护栏(Phase 0 止血)。
// POST /api/agent/transfers(loopback 建单转发)自 2026-10-30 起功能性死亡:
// 强制 target_device_id 的载荷 + 出站恒附 X-Aliang-Device-ID,必撞 PhoneServer
// 形状围栏 400 device_fetch_target_forbidden;101327e4 的「带 target 省设备头」
// 分支更是把围栏旁路成了零闸任意 B→C 写通道。仪表盘 UI 从未接线(全历史
// grep 零调用),本路由整体退役;Phase 1 起设备 AI 推送走受 grants 管辖的
// /api/agent/peer/transfer-file。本测试钉死「路由必须不存在」,防未来静默
// 复活——任何想恢复此端点的人必须先删掉本测试并给出新的授权设计。
package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTransferProxyRouteRemoved(t *testing.T) {
	h := NewHandlers()
	mux := http.NewServeMux()
	RegisterRoutes(h, mux)

	req := httptest.NewRequest(http.MethodPost, "/api/agent/transfers",
		nil)
	req.RemoteAddr = "127.0.0.1:55555"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST /api/agent/transfers must be gone (404), got %d body=%s",
			rec.Code, rec.Body.String())
	}
}
