package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"aliang.one/nursorgate/common/logger"
	pauth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
	"aliang.one/nursorgate/processor/egress"
)

// 入号流程 B 侧(NET-02 §4 第三步):C 把 scan_code 经搭桥链路交给 B,B 用
// **自己的官网 session** 代调 /auth/scan/scan + /auth/scan/confirm——B 在
// 这一步扮演的就是「扫码确认的那台手机」。
//
// 信任边界(细化稿原话「B 看不到 C 的令牌」):B 只拿到 scan_code(一次性二维码
// 内容),device_code 从不离开 C;C 的 status 轮询经 B 的 mesh-exit TLS 隧道
// 端到端发出,B 只转发字节。所以 B 能做的只有「批准这个二维码」,拿不到 C 的
// session_token——与手机扫同一个二维码的权限完全一致。
//
// 前置:B 必须已登录(官网 session 在本进程 auth 里)。B 未登录时 C 侧应回落到
// 「直接显示二维码,走今天的扫码登录」(细化稿兜底)。

const bridgeEnrollTimeout = 15 * time.Second

var (
	errBridgeEnrollNoSession = errors.New("bridge enroll: exit device has no website session")
	errBridgeEnrollBadCode   = errors.New("bridge enroll: scan_code is empty or malformed")
)

// scanCodePattern:官网 scan_code 形态(字母数字 + 短横/下划线,8..256)。
// 只做形态闸,真伪由官网判定。
var scanCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,256}$`)

// EnrollViaExitDevice 是 B 侧入口:对 C 送来的 scan_code 完成 scan+confirm。
// 返回官网的最终状态,供 C 侧决定下一步(通常 C 自己轮询 status,这里只作回执)。
func EnrollViaExitDevice(scanCode string) (string, error) {
	scanCode = strings.TrimSpace(scanCode)
	if !scanCodePattern.MatchString(scanCode) {
		return "", errBridgeEnrollBadCode
	}
	authHeader := strings.TrimSpace(pauth.GetCurrentAuthorizationHeader())
	if authHeader == "" {
		return "", errBridgeEnrollNoSession
	}
	// scan:把二维码标记为「已扫」,绑定到 B 的账号。
	if err := postWebsiteScanAction("/auth/scan/scan", scanCode, authHeader); err != nil {
		return "", fmt.Errorf("bridge enroll scan: %w", err)
	}
	// confirm:B 作为属主确认这次登录。
	if err := postWebsiteScanAction("/auth/scan/confirm", scanCode, authHeader); err != nil {
		return "", fmt.Errorf("bridge enroll confirm: %w", err)
	}
	logger.Info("[MESH-BRIDGE] enroll confirmed on exit device (scan_code consumed)")
	return "authorized", nil
}

func postWebsiteScanAction(path string, scanCode string, authHeader string) error {
	cfg := config.GetGlobalConfig()
	if cfg == nil {
		return errors.New("config not initialized")
	}
	url := strings.TrimRight(cfg.APIBaseURL(), "/") + path
	body, _ := json.Marshal(map[string]string{"code": scanCode})
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", authHeader)
	resp, err := egress.PlatformClient(bridgeEnrollTimeout).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("website returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
