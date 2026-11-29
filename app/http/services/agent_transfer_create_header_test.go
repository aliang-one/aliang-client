package services

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/cache"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
)

// captureRoundTripper 记录每个出站请求的头快照,返回空 200 信封。
type captureRoundTripper struct {
	mu     sync.Mutex
	calls  []capturedRequest
	respon func(r *http.Request) (*http.Response, error)
}

type capturedRequest struct {
	Method   string
	Path     string
	DeviceID string
	Auth     string
}

func (c *captureRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.calls = append(c.calls, capturedRequest{
		Method:   r.Method,
		Path:     r.URL.Path,
		DeviceID: r.Header.Get("X-Aliang-Device-ID"),
		Auth:     r.Header.Get("Authorization"),
	})
	c.mu.Unlock()
	if c.respon != nil {
		return c.respon(r)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(newStringReader(`{"code":0,"data":{"id":"t1"}}`)),
		Request:    r,
	}, nil
}

func (c *captureRoundTripper) last() capturedRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) == 0 {
		return capturedRequest{}
	}
	return c.calls[len(c.calls)-1]
}

// 修复项 2(本地互传代理功能性死亡,2026-10-30 起必撞 400):
// HandleTransferCreate 本地强制必填 target_device_id,payload 原样透传
// CreateTransferViaServer → doCallAgentServer 恒附加 X-Aliang-Device-ID 头 →
// 云端 POST /api/transfers 的形状围栏对「带设备头+target_device_id」必 400
// device_fetch_target_forbidden。修法:该路径 body 含 target_device_id 时不附加
// 设备头(服务端人工互传分支只验 JWT 属主,设备头非必需);其余代理路径不受影响。
func TestCreateTransferViaServer_OmitsDeviceHeaderWhenTargetDeviceIDPresent(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // 隔离 ~/.codex 等历史根目录扫描(沙箱 I/O 可拖 20s+)
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest() // cache 目录是 sync.Once 单例,不重置会沿用上一用例的
	auth.ResetAuthPersistenceForTest()
	t.Cleanup(auth.ResetAuthPersistenceForTest)
	loginAs(t, 1, "owner@example.com") // 真实形态:发起互传时必有登录会话(JWT 属主)
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: "https://agent-stub.invalid"}})

	capture := &captureRoundTripper{}
	s := NewAgentService()
	s.client.Transport = capture
	s.mu.Lock()
	s.state.DeviceID = "dev-self"
	s.state.Registered = true
	s.state.RegisteredUser = "id:1"
	s.state.Device = &models.AgentDevice{ID: "dev-self", DeviceID: "dev-self"}
	s.mu.Unlock()

	_, err := s.CreateTransferViaServer(map[string]interface{}{
		"source_path":      "/tmp/a.txt",
		"target_device_id": "dev-peer",
	})
	if err != nil {
		t.Fatalf("CreateTransferViaServer() error = %v", err)
	}
	got := capture.last()
	if got.Path != "/api/transfers" {
		t.Fatalf("request path = %q, want /api/transfers", got.Path)
	}
	if got.DeviceID != "" {
		t.Fatalf("transfer-create with target_device_id must NOT carry X-Aliang-Device-ID (server shape fence rejects it with 400 device_fetch_target_forbidden), got %q", got.DeviceID)
	}
	if got.Auth == "" {
		t.Fatal("transfer-create must still carry Authorization (server validates JWT owner)")
	}
}

// 回归:其它代理路径仍带设备头(只有 transfer-create 一条路径改)。
func TestAgentServerCall_OtherPathsStillCarryDeviceHeader(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ALIANG_DATA_DIR", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())
	cache.ResetCacheDirForTest()
	config.ResetGlobalConfigForTest()
	t.Cleanup(config.ResetGlobalConfigForTest)
	config.SetGlobalConfig(&config.Config{Core: &config.CoreConfig{AgentServer: "https://agent-stub.invalid"}})

	capture := &captureRoundTripper{}
	s := NewAgentService()
	s.client.Transport = capture
	s.mu.Lock()
	s.state.DeviceID = "dev-self"
	s.mu.Unlock()

	// 直走通用调用入口(callAgentServer),与 register/inbox/confirm 等 26 个
	// 调用方同一条路——它们必须照旧附带设备头。
	if _, err := s.callAgentServer(http.MethodGet, "https://agent-stub.invalid/api/transfers/inbox", nil, "Bearer x"); err != nil {
		t.Fatalf("callAgentServer() error = %v", err)
	}
	if got := capture.last().DeviceID; got != "dev-self" {
		t.Fatalf("generic agent-server call must still carry X-Aliang-Device-ID, got %q", got)
	}
}

func newStringReader(s string) *strings.Reader { return strings.NewReader(s) }
