package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"aliang.one/nursorgate/common/logger"
	pauth "aliang.one/nursorgate/processor/auth"
)

// 入号流程 C 侧(NET-02 §4 第三步):未登录的 C 经已搭桥的 B 完成登录。
//
// 三步:① C 自己向官网 scan/init 拿 device_code+scan_code(这一步已经走 B 的
// mesh-exit 出去——C 没公网);② C 把 scan_code POST 给 B 的 /api/mesh/bridge/
// enroll,B 用自己的官网 session scan+confirm;③ C 轮询 scan/status,authorized
// 时拿到 session_token,ActivateToken 落地本地 session。
//
// 安全边界:device_code 只在 C 手里,② 只交出 scan_code(一次性二维码内容),
// ③ 的 TLS 端到端经 B 转发——B 看不到 C 的 token。
//
// 失败语义:任何一步失败返回 error;B 未登录(errBridgeEnrollNoSession 透传为
// 409)时,C 侧前端回落到「显示二维码,走今天的扫码登录」。

var (
	errEnrollBridgeUnavailable = errors.New("enroll: bridge to exit device unavailable")
	errEnrollDenied            = errors.New("enroll: exit device denied the enroll request")
	errEnrollTimeout           = errors.New("enroll: timed out waiting for exit device confirmation")
)

// EnrollViaBridge 在 C 侧执行完整入号。target 是已搭桥的 B(同 BridgeTarget)。
// timeout 上限(建议 90s:scan_code 有效期通常 2-5min,留足 B 侧人工确认)。
func (c *BridgeClient) EnrollViaBridge(ctx context.Context, target BridgeTarget, timeout time.Duration) (*pauth.UserInfo, error) {
	target.DeviceID = strings.TrimSpace(target.DeviceID)
	if target.DeviceID == "" || strings.TrimSpace(target.Addr) == "" {
		return nil, errEnrollBridgeUnavailable
	}
	// ① C 自己 init(经 B 的 mesh-exit 出网)。
	init, err := pauth.ScanInit()
	if err != nil {
		return nil, fmt.Errorf("enroll scan init: %w", err)
	}
	logger.Info(fmt.Sprintf("[MESH-BRIDGE] enroll scan_init device_code=<len %d> via exit %s", len(init.DeviceCode), target.DeviceID))

	// ② 把 scan_code 交给 B。
	enrollURL := strings.TrimRight(target.bridgeEndpoint(), "/") // .../api/mesh/bridge/request
	enrollURL = strings.TrimSuffix(enrollURL, "/request") + "/enroll"
	body, _ := json.Marshal(map[string]string{"scan_code": init.ScanCode})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, enrollURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errEnrollBridgeUnavailable, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode == http.StatusConflict {
		// B 未登录:调用方回落二维码。
		return nil, fmt.Errorf("%w: exit device has no website session", errEnrollBridgeUnavailable)
	}
	if resp.StatusCode == http.StatusForbidden {
		return nil, errEnrollDenied
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("enroll: exit device returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	// ③ 轮询 status,authorized 时 ActivateToken。
	deadline := time.Now().Add(timeout)
	interval := 2 * time.Second
	if init.ExpiresIn > 0 && init.ExpiresIn < int(timeout/time.Second) {
		deadline = time.Now().Add(time.Duration(init.ExpiresIn) * time.Second)
	}
	for {
		st, err := pauth.ScanStatus(init.DeviceCode)
		if err != nil {
			return nil, fmt.Errorf("enroll scan status: %w", err)
		}
		switch st.Status {
		case "authorized":
			if strings.TrimSpace(st.SessionToken) == "" {
				return nil, errors.New("enroll: authorized but no session_token in response")
			}
			info, err := pauth.ActivateToken(st.SessionToken)
			if err != nil {
				return nil, fmt.Errorf("enroll activate: %w", err)
			}
			logger.Info(fmt.Sprintf("[MESH-BRIDGE] enroll completed user=%s via exit %s", info.Username, target.DeviceID))
			return info, nil
		case "denied":
			return nil, errEnrollDenied
		case "expired":
			return nil, errEnrollTimeout
		}
		if time.Now().After(deadline) {
			return nil, errEnrollTimeout
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
}
