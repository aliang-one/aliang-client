package services

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"aliang.one/nursorgate/common/cache"
	config "aliang.one/nursorgate/processor/config"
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

// 回归护栏(2026-11-29 Phase 0):设备侧对 PhoneServer 的一切出站请求必须恒附
// X-Aliang-Device-ID——设备身份是 peer 授权模型(grants/总闸)的判定前提。
// 101327e4 曾给「本地互传代理」开过按路径省设备头的口子,把云端形状围栏
// 旁路成了零闸任意 B→C 写通道,Phase 0 已连同该端点整体拆除;本测试钉死
// 「通用调用入口无条件带头」,防止未来再有任何按路径豁免悄悄回归。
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
