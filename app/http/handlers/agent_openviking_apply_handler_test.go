package handlers

// OpenViking apply 与记忆开关 apply 的 handler 层纪律(OpenViking 批次 1 spec
// §5.3、§8「apply」「记忆开关 apply」)。
//
// 全部用例要么 t.Setenv(AgentRuntimeEnv,"1") 让 proxyIfNeeded 直通(且只走
// 400/405 关卡,绝不落到真接线——handlers 包 stub 不了 services 的家目录与
// 依赖),要么把 config.DefaultUserAgentAddr 换成 httptest stub(agent_ai_mcp_
// handler_test.go 同款护栏,防打到本机活体 agent)。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/processor/config"
)

func TestHandleOpenVikingApplyMethodNotAllowed(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1")
	h := &AgentHandler{}
	req := httptest.NewRequest(http.MethodGet, "/api/agent/openviking/apply", nil)
	rec := httptest.NewRecorder()
	h.HandleOpenVikingApply(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("code = %d, want 405; body=%s", rec.Code, rec.Body.String())
	}
}

// 载荷非法 → 400(非法 JSON / 非法 mode / take_over 配未启用),都不落到接线。
func TestHandleOpenVikingApplyBadRequest(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1")
	h := &AgentHandler{}
	cases := map[string]struct {
		body    string
		disable bool
	}{
		"非法 JSON":        {body: `{"openviking": `},
		"非法 mode":        {body: `{"openviking": {"mode": "wat"}}`},
		"take_over 配未启用": {body: `{"take_over": true, "openviking": {"enabled": false}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			old := config.GetGlobalConfig()
			t.Cleanup(func() { config.SetGlobalConfig(old) })
			if tc.disable {
				config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{OpenViking: &config.OpenVikingConfig{Enabled: new(bool)}}})
			}
			req := httptest.NewRequest(http.MethodPost, "/api/agent/openviking/apply", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.HandleOpenVikingApply(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("code = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHandleAgentMemoryApplyMethodNotAllowed(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "1")
	h := &AgentHandler{}
	req := httptest.NewRequest(http.MethodGet, "/api/agent/memory/apply", nil)
	rec := httptest.NewRecorder()
	h.HandleAgentMemoryApply(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("code = %d, want 405; body=%s", rec.Code, rec.Body.String())
	}
}

// TestHandleAgentMemoryApplyProxiesToRuntime 钉 core 侧代理:记忆开关 apply 挂在
// AgentHandler 上,非 runtime 进程必须把请求(path/method/body 原样)转发到
// config.DefaultUserAgentAddr,并把 stub 响应原样回给调用方——不挂无状态的
// AgentMemoryHandler 正是为了这一点(它没有代理面,core 会本地应答,runtime 不变)。
func TestHandleAgentMemoryApplyProxiesToRuntime(t *testing.T) {
	t.Setenv(services.AgentRuntimeEnv, "0")

	type captured struct {
		method string
		path   string
		body   string
	}
	got := make(chan captured, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- captured{method: r.Method, path: r.URL.Path, body: string(body)}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"memory_enabled_effective":false}}`))
	}))
	defer stub.Close()

	orig := config.DefaultUserAgentAddr
	config.DefaultUserAgentAddr = strings.TrimPrefix(stub.URL, "http://")
	t.Cleanup(func() { config.DefaultUserAgentAddr = orig })

	h := &AgentHandler{client: &http.Client{}}
	req := httptest.NewRequest(http.MethodPost, "/api/agent/memory/apply", strings.NewReader(`{"memory_enabled":false}`))
	rec := httptest.NewRecorder()
	h.HandleAgentMemoryApply(rec, req)

	select {
	case c := <-got:
		if c.method != http.MethodPost || c.path != "/api/agent/memory/apply" {
			t.Fatalf("转发 method/path 不符: %+v", c)
		}
		if c.body != `{"memory_enabled":false}` {
			t.Fatalf("转发 body 丢了原文: %s", c.body)
		}
	default:
		t.Fatal("请求没有被转发到 stub(core 侧本地应答了)")
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"memory_enabled_effective":false`) {
		t.Fatalf("stub 响应没有原样回到调用方: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
