package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"aliang.one/nursorgate/app/mesh/lanbeacon"
	"aliang.one/nursorgate/processor/config"
)

// BridgeClient 搭桥请求 C 侧(NET-02 优化 A 第三步 b 半)。
//
// C 从 beacon 候选拿到 B 的 (device_id, addr, host_key 指纹),向 B 发签名
// 请求;B 批准后 C 把 B 钉进自己的 customer.mesh.peers 并设 fallback.next_hop
// ——这是细化稿 §4 第一步.4 里「今天要手做的三件事」中 B 代劳不了的那件
// (B 看不到 C 的配置面)。
//
// 信任锚:B 的 host_key 指纹来自 beacon 自报,可伪造。C 侧在钉扎前用
// roster(services.MeshRosterEntryFor,平台下发的带外权威)交叉核验:
// roster 里 B 登记的 host_key_fp 必须与 target.HostKeyFp 精确相等,
// 否则拒绝钉扎(fail-closed,与 B 侧自动批准对称)。
type BridgeClient struct {
	cfg     *CustomerConfigService
	selfKey func() (privPEM, pubLine string)
	now     func() time.Time
	roster  func(deviceID string) (hostKeyFp string, ok bool)
	selfID  func() string
	http    *http.Client
}

// NewBridgeClient 构造。cfg 为 nil 时用默认 CustomerConfigService;
// 密钥/roster/时钟/HTTP 缝由装配层注入(测试覆盖),生产留 nil 走默认。
func NewBridgeClient(cfg *CustomerConfigService) *BridgeClient {
	return &BridgeClient{
		cfg:  cfg,
		// 搭桥 request 本机毫秒级;enroll 要 B 代调官网两次(scan+confirm),
		// 官网慢时 4s+/次——共用一个 client 时超时取大者。
		http: &http.Client{Timeout: 30 * time.Second},
	}
}

// BridgeTarget 是 C 想搭桥到的出口设备(来自 LAN 候选)。
type BridgeTarget struct {
	DeviceID  string   `json:"device_id"`
	Addr      string   `json:"addr"`        // B 的地址(base URL,http://host:port;端口可能是 beacon 的 mesh_port)
	HostKeyFp string   `json:"host_key_fp"` // B 的 ssh_ingress host key 指纹(SHA256:…)
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	// MgmtPort B 的管理面监听口(beacon 新字段;0=B 旧版未广播,按 Addr 原样打)。
	// 搭桥请求必须打到管理面——mesh_port 是代理载体口,server 形态的机器不开。
	MgmtPort int `json:"mgmt_port,omitempty"`
	// SSHPort B 的 SSH 入口实际监听口(beacon 新字段;0=B 未开 ssh_ingress
	// 或旧版未广播)。peers.lan_addrs 用它——mesh-exit 载体是 SSH,不是 mesh_port。
	SSHPort int `json:"ssh_port,omitempty"`
}

// lanAddrForPeer peers.lan_addrs 的口径:host 取自 Addr,端口优先 SSHPort,
// 0 时保留 Addr 原端口(旧版兼容)。
func (t BridgeTarget) lanAddrForPeer() string {
	host := hostOnly(t.Addr)
	if t.SSHPort > 0 && t.SSHPort <= 65535 {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		return net.JoinHostPort(host, strconv.Itoa(t.SSHPort))
	}
	return host
}

// bridgeEndpoint 把 Addr 的端口换成 MgmtPort(非 0 时),返回完整的请求 URL。
func (t BridgeTarget) bridgeEndpoint() string {
	base := strings.TrimRight(strings.TrimSpace(t.Addr), "/")
	if t.MgmtPort > 0 && t.MgmtPort <= 65535 {
		u, err := url.Parse(base)
		if err == nil && u.Host != "" {
			// Hostname() 已剥方括号;JoinHostPort 对含冒号的 host 自己加括号。
			u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(t.MgmtPort))
			base = strings.TrimRight(u.String(), "/")
		}
	}
	return base + "/api/mesh/bridge/request"
}

// BridgeResult 是 B 的回包。
type BridgeResult struct {
	DeviceID string   `json:"device_id"`
	State    string   `json:"state"`
	Auto     bool     `json:"auto"`
	Scopes   []string `json:"scopes"`
}

// SetSeams 装配生产缝。必须在第一次 Request 前调用。
func (c *BridgeClient) SetSeams(selfKey func() (string, string), roster func(string) (string, bool), selfID func() string) {
	c.selfKey = selfKey
	c.roster = roster
	c.selfID = selfID
}

var (
	errBridgeClientNoKey      = errors.New("bridge client: mesh identity key not configured")
	errBridgeClientNoAddr     = errors.New("bridge client: target addr is empty")
	errBridgeClientNoHostKey  = errors.New("bridge client: target host_key fingerprint is empty")
	errBridgeClientRosterMiss = errors.New("bridge client: target host_key does not match platform roster")
)

// Request 向 B 发搭桥请求。approved 时钉扎并返回;pending 时只返回不钉扎;
// B 返回 4xx/5xx 时返回 error(不钉扎)。
func (c *BridgeClient) Request(ctx context.Context, target BridgeTarget) (*BridgeResult, error) {
	target.DeviceID = strings.TrimSpace(target.DeviceID)
	target.Addr = strings.TrimSpace(target.Addr)
	target.HostKeyFp = strings.TrimSpace(target.HostKeyFp)
	if target.Addr == "" {
		return nil, errBridgeClientNoAddr
	}
	if target.HostKeyFp == "" {
		return nil, errBridgeClientNoHostKey
	}
	if c.selfKey == nil {
		return nil, errBridgeClientNoKey
	}
	privPEM, pubLine := c.selfKey()
	if privPEM == "" || pubLine == "" {
		return nil, errBridgeClientNoKey
	}
	scopes := target.Scopes
	if len(scopes) == 0 {
		scopes = []string{"egress"}
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	ts := now().Unix()
	sig, err := lanbeacon.SignBridgeRequest(privPEM, lanbeacon.BridgeRequestFields{
		DeviceID:    c.deviceID(),
		MeshPubKey:  pubLine,
		AccountHash: c.accountHash(),
		Name:        target.Name,
		Scopes:      scopes,
		TS:          ts,
	})
	if err != nil {
		return nil, fmt.Errorf("bridge client: sign: %w", err)
	}
	body, _ := json.Marshal(map[string]any{
		"device_id":    c.deviceID(),
		"mesh_pub_key": pubLine,
		"account_hash": c.accountHash(),
		"name":         target.Name,
		"scopes":       scopes,
		"ts":           ts,
		"sig":          sig,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.bridgeEndpoint(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("bridge client: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bridge client: post: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bridge client: target returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var envelope struct {
		Code int          `json:"code"`
		Msg  string       `json:"msg"`
		Data BridgeResult `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("bridge client: decode: %w", err)
	}
	if envelope.Code != 0 {
		return nil, fmt.Errorf("bridge client: target rejected: code=%d msg=%s", envelope.Code, envelope.Msg)
	}
	res := envelope.Data
	if res.State != BridgeStateApproved {
		return &res, nil
	}
	if err := c.pin(target, scopes); err != nil {
		return &res, fmt.Errorf("bridge client: pin after approve: %w", err)
	}
	return &res, nil
}

// pin 把 B 钉进 customer.mesh.peers(host_key 精确值)+ fallback.next_hop。
// roster 交叉核验在前:beacon 自报指纹可伪造,roster 是带外权威。
func (c *BridgeClient) pin(target BridgeTarget, scopes []string) error {
	if c.roster != nil {
		rosterFp, ok := c.roster(target.DeviceID)
		if !ok || strings.TrimSpace(rosterFp) != target.HostKeyFp {
			return errBridgeClientRosterMiss
		}
	}
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil {
		return errors.New("bridge client: global config not initialized")
	}
	var peers []config.MeshPeer
	if cfg.Customer.Mesh != nil {
		peers = append(peers, cfg.Customer.Mesh.Peers...)
	}
	// 幂等:同 device 已在则只更新 host_key/lan_addrs,不重复追加。
	found := false
	for i := range peers {
		if strings.TrimSpace(peers[i].DeviceID) == target.DeviceID {
			peers[i].HostKey = target.HostKeyFp
			peers[i].LANAddrs = []string{target.lanAddrForPeer()}
			found = true
			break
		}
	}
	if !found {
		peers = append(peers, config.MeshPeer{
			DeviceID: target.DeviceID,
			LANAddrs: []string{target.lanAddrForPeer()},
			HostKey:  target.HostKeyFp,
		})
	}
	meshPatch := map[string]any{
		"peers":    peers,
		"fallback": map[string]any{"enable": true, "next_hop": target.DeviceID},
	}
	payload, _ := json.Marshal(map[string]any{"customer": map[string]any{"mesh": meshPatch}})
	if c.cfg == nil {
		c.cfg = NewCustomerConfigService()
	}
	if _, err := c.cfg.UpdateCommittedCustomerConfig(payload); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (c *BridgeClient) deviceID() string {
	if c.selfID != nil {
		return strings.TrimSpace(c.selfID())
	}
	return ""
}

func (c *BridgeClient) accountHash() string {
	if c.selfID == nil {
		return ""
	}
	// AccountHash 由 mesh 身份密钥所属账号派生;这里复用 tunnel 的
	// 账号哈希源(经 seam 注入避免循环依赖)。
	if fn := accountHashProviderForBridge; fn != nil {
		return strings.TrimSpace(fn())
	}
	return ""
}

// accountHashProviderForBridge 由 tunnel 包装配时注入(meshAccountHashProvider
// 的包装)。放包级 var 是因为 services 不能 import tunnel(会成环)。
var accountHashProviderForBridge func() string

// SetBridgeAccountHashProvider 装配账号哈希源(tunnel 包调用)。
func SetBridgeAccountHashProvider(fn func() string) { accountHashProviderForBridge = fn }

// hostOnly 从 base URL 抽 host:port(peers.lan_addrs 的口径)。
func hostOnly(addr string) string {
	s := strings.TrimSpace(addr)
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return s
}
