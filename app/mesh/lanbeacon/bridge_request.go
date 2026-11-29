package lanbeacon

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// BridgeRequestFields 是搭桥请求(NET-02 优化 A)的签名域。C 向可达的出口
// 设备 B 发起「经你出网 / 与你互访」的申请,材料与 beacon 同源:同一把 mesh
// 身份 Ed25519 私钥签名,B 用 C 广播过的公钥(或本次请求携带的公钥)验签。
//
// 序列化形状即协议(canonicalBridgeSignBytes):新增字段必须同步加进签名域,
// 否则该字段可被中间人改写。
type BridgeRequestFields struct {
	DeviceID    string
	MeshPubKey  string
	AccountHash string
	Name        string
	// Scopes 申请的权限范围,规范序(egress 在前,peer 在后;去重)。
	// 空视为非法——申请总要有个目的。
	Scopes []string
	TS     int64
}

// bridgeRequestMaxSkew 是请求时间戳与 B 本机时钟的最大偏差。局域网内设备
// 时钟不该差太多;120s 足够容忍 NTP 未同步的机器,又把重放窗口压到可接受。
const bridgeRequestMaxSkew = 120 * time.Second

var validBridgeScopes = map[string]bool{"egress": true, "peer": true}

// NormalizeBridgeScopes 去重、按固定序排列 scopes;遇到未知 scope 返回 false
// (fail-closed:请求里出现不认识的权限一律拒,不猜)。
func NormalizeBridgeScopes(in []string) ([]string, bool) {
	seen := map[string]bool{}
	var out []string
	for _, want := range []string{"egress", "peer"} {
		for _, s := range in {
			if s != want || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range in {
		if !validBridgeScopes[s] {
			return nil, false
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// canonicalBridgeSignBytes 定长序拼接(NUL 分隔,与 beacon 同款),scopes 用
// 逗号连接后整体进签名域。
func canonicalBridgeSignBytes(f BridgeRequestFields) []byte {
	return []byte(strings.Join([]string{
		"mesh-bridge-request-v1",
		f.DeviceID,
		f.MeshPubKey,
		f.AccountHash,
		f.Name,
		strings.Join(f.Scopes, ","),
		strconv.FormatInt(f.TS, 10),
	}, "\x00"))
}

// SignBridgeRequest 用 mesh 身份私钥(PEM)对请求签名,返回 b64。
func SignBridgeRequest(privateKeyPEM string, f BridgeRequestFields) (string, error) {
	scopes, ok := NormalizeBridgeScopes(f.Scopes)
	if !ok {
		return "", errors.New("bridge request: scopes must be a non-empty subset of {egress, peer}")
	}
	f.Scopes = scopes
	signer, err := gossh.ParsePrivateKey([]byte(privateKeyPEM))
	if err != nil {
		return "", fmt.Errorf("parse mesh identity key: %w", err)
	}
	sig, err := signer.Sign(nil, canonicalBridgeSignBytes(f))
	if err != nil {
		return "", fmt.Errorf("sign bridge request: %w", err)
	}
	if sig.Format != gossh.KeyAlgoED25519 {
		return "", fmt.Errorf("mesh identity key must be Ed25519, got %q", sig.Format)
	}
	return base64.StdEncoding.EncodeToString(sig.Blob), nil
}

// VerifyBridgeRequest 用 C 的 mesh 公钥验签,并校验时间窗。nowUnix 是 B 的
// 本机时钟(秒),便于测试注入。
func VerifyBridgeRequest(pub gossh.PublicKey, f BridgeRequestFields, sigB64 string, nowUnix int64) bool {
	if pub == nil {
		return false
	}
	scopes, ok := NormalizeBridgeScopes(f.Scopes)
	if !ok {
		return false
	}
	f.Scopes = scopes
	skew := f.TS - nowUnix
	if skew < 0 {
		skew = -skew
	}
	if skew > int64(bridgeRequestMaxSkew/time.Second) {
		return false
	}
	blob, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return false
	}
	return pub.Verify(canonicalBridgeSignBytes(f), &gossh.Signature{Format: gossh.KeyAlgoED25519, Blob: blob}) == nil
}

// BridgeReplayWindow 按 device_id 记最近一次已接受的 ts,只接受严格递增。
// 验签通过后再过这一道,挡住「合法请求原样重放」。
type BridgeReplayWindow struct {
	lastTS map[string]int64
}

// Accept 返回 true 表示该 (device_id, ts) 是新的;同一 ts 或更早的 ts 拒。
func (w *BridgeReplayWindow) Accept(deviceID string, ts int64) bool {
	if last, ok := w.lastTS[deviceID]; ok && ts <= last {
		return false
	}
	if w.lastTS == nil {
		w.lastTS = map[string]int64{}
	}
	w.lastTS[deviceID] = ts
	return true
}
