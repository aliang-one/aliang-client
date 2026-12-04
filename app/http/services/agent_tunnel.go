package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/app/tunnel"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/internal/ipc"
)

func (s *AgentService) configureTunnel(msg map[string]interface{}, writeJSON func(interface{}) error) {
	requestID := remoteString(msg, "request_id")
	deviceID := remoteString(msg, "device_id")
	expectedDeviceID := s.currentDeviceID()
	if requestID == "" {
		emitTunnelConfigureError(writeJSON, "", errors.New("request_id is required"))
		return
	}
	if deviceID == "" || deviceID != expectedDeviceID {
		emitTunnelConfigureError(writeJSON, requestID, errors.New("tunnel configuration targets another device"))
		return
	}
	expiresAt, err := time.Parse(time.RFC3339, remoteString(msg, "expires_at"))
	if err != nil {
		emitTunnelConfigureError(writeJSON, requestID, errors.New("expires_at must be an RFC3339 timestamp"))
		return
	}
	if s.tunnel == nil {
		emitTunnelConfigureError(writeJSON, requestID, errors.New("tunnel manager is unavailable"))
		return
	}

	pikoProxyURL := remoteString(msg, "piko_proxy_url")
	tunnelToken := remoteString(msg, "tunnel_token")
	status, changed, err := s.tunnel.Configure(tunnel.Config{
		DeviceID:            deviceID,
		PikoUpstreamURL:     remoteString(msg, "piko_upstream_url"),
		PikoProxyURL:        pikoProxyURL,
		TunnelToken:         tunnelToken,
		RoutePublicKey:      remoteString(msg, "route_public_key"),
		ExpiresAt:           expiresAt,
		AllowPrivateTargets: remoteBool(msg, "allow_private_targets", true),
		TCPEnabled:          remoteBool(msg, "enable_tcp", false),
	})
	if err != nil {
		emitTunnelConfigureError(writeJSON, requestID, err)
		return
	}
	if status.State != "connected" {
		// 30s: the WSS handshake traverses the public entry chain (VPS nginx →
		// frps → ingress → piko); slow office networks can exceed 10s.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		status, err = s.tunnel.WaitConnected(ctx, deviceID)
		if err != nil {
			emitTunnelConfigureError(writeJSON, requestID, err)
			return
		}
	}
	// core 进程没有隧道(56432 代理流量的 mesh 拨号在此),piko 拨号缝跨进程
	// 不共享——每次 configure(含 token 续期)后把配置推过去。失败只日志:
	// core 侧 piko 载体退化为 absent,LAN 载体不受影响。
	s.syncTunnelRelayToCore(pikoProxyURL, tunnelToken)
	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventTunnelConfigured,
		"request_id": requestID,
		"device_id":  status.DeviceID,
		"state":      status.State,
		"changed":    changed,
	})
}

// syncTunnelRelayToCore 把 piko 中继配置推给 core 进程(NET-03 ③④)。
// start 形态(Linux `aliang` 无参数)没有 IPC server,连不上即静默返回——
// 那个形态的 core 不处理代理流量,不需要 piko 拨号能力。
func (s *AgentService) syncTunnelRelayToCore(proxyURL, token string) {
	client := ipc.NewClient()
	if err := client.Connect(); err != nil {
		_ = client.Close()
		return
	}
	resp, err := client.Send(ipc.ActionSyncTunnelRelay, ipc.SyncTunnelRelayArgs{
		PikoProxyURL: strings.TrimSpace(proxyURL),
		TunnelToken:  strings.TrimSpace(token),
	})
	_ = client.Close()
	if err != nil {
		logger.Debug(fmt.Sprintf("[AGENT-TUNNEL] relay sync to core failed: %v", err))
		return
	}
	if !resp.OK {
		logger.Debug(fmt.Sprintf("[AGENT-TUNNEL] relay sync to core rejected: %s", resp.Error))
	}
}

func (s *AgentService) emitTunnelStatus(status tunnel.Status) {
	writer := s.currentRemoteWriter()
	if writer == nil {
		return
	}
	payload := map[string]interface{}{
		"type":      models.AgentEventTunnelStatus,
		"device_id": status.DeviceID,
		"state":     status.State,
	}
	if message := strings.TrimSpace(status.Error); message != "" {
		payload["error"] = message
		logger.Warn("[AGENT-TUNNEL] state=failed")
	}
	_ = writer(payload)
}

func emitTunnelConfigureError(writeJSON func(interface{}) error, requestID string, err error) {
	payload := map[string]interface{}{
		"type":  models.AgentEventTunnelError,
		"error": err.Error(),
	}
	if requestID != "" {
		payload["request_id"] = requestID
	}
	_ = writeJSON(payload)
}
