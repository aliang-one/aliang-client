package ipc

import "encoding/json"

// Request represents an incoming IPC request.
type Request struct {
	ID     string          `json:"id"`
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args,omitempty"`
}

// Response represents an outgoing IPC response.
type Response struct {
	ID    string      `json:"id"`
	OK    bool        `json:"ok"`
	Data  interface{} `json:"data,omitempty"`
	Error string      `json:"error,omitempty"`
}

// Event represents an asynchronous event sent from server to client.
type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Action handlers
const (
	ActionPing          = "ping"
	ActionStartHTTP     = "start_http"
	ActionSyncAgentAuth = "sync_agent_auth"
	ActionStopHTTP      = "stop_http"
	ActionGetStatus     = "get_status"
	ActionStartProxy    = "start_proxy"
	ActionStopProxy     = "stop_proxy"
	ActionSwitchMode    = "switch_mode"
	ActionShutdown      = "shutdown"
	// ActionSyncTunnelRelay 把 agent 收到的 piko 中继配置同步给 core:隧道
	// 在 agent 进程,56432 代理流量的 mesh 拨号在 core 进程,piko 拨号缝是
	// 进程级变量跨进程不共享——不同步则 core 的 piko 载体恒 absent。
	ActionSyncTunnelRelay = "sync_tunnel_relay"

	// ActionProxyStartBlockedReason reports why the current login/session state
	// blocks starting the proxy ("", "" when starting is permitted).
	ActionProxyStartBlockedReason = "proxy_start_blocked_reason"
)

// StatusResponse represents the status returned by get_status.
type StatusResponse struct {
	HTTPEnabled bool   `json:"http_enabled"`
	ProxyStatus string `json:"proxy_status"` // "running", "stopped", etc.
	CurrentMode string `json:"current_mode"` // "http", "tun", etc.
	Version     string `json:"version"`
}

// StartHTTPResponse represents the response from start_http.
type StartHTTPResponse struct {
	Port int    `json:"port"`
	URL  string `json:"url"`
}

// SwitchModeArgs represents arguments for switch_mode action.
type SwitchModeArgs struct {
	Mode string `json:"mode"` // "http" or "tun"
}

// SyncAgentAuthArgs identifies why the login-user runtime needs a fresh
// identity handoff from the session-owner core.
type SyncAgentAuthArgs struct {
	Reason string `json:"reason,omitempty"`
}

// SyncTunnelRelayArgs 承载 piko 代理面配置(两个字符串,不落盘)。
// PikoProxyURL 空 = 清除(隧道停止/配置撤销)。
type SyncTunnelRelayArgs struct {
	PikoProxyURL string `json:"piko_proxy_url,omitempty"`
	TunnelToken  string `json:"tunnel_token,omitempty"`
}

// ErrorResponse creates an error response.
func ErrorResponse(id string, err error) *Response {
	return &Response{
		ID:    id,
		OK:    false,
		Error: err.Error(),
	}
}

// OKResponse creates a success response.
func OKResponse(id string, data interface{}) *Response {
	return &Response{
		ID:   id,
		OK:   true,
		Data: data,
	}
}
