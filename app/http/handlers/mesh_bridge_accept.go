package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"aliang.one/nursorgate/app/http/common"
	"aliang.one/nursorgate/app/http/middleware"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/app/mesh/lanbeacon"
	"aliang.one/nursorgate/common/logger"
)

// BridgeRequest 领域类型住在 services 包(避免 handlers↔services 循环依赖);
// 这里保留别名让 acceptor 代码读起来不变。
type BridgeRequest = services.BridgeRequest

// 搭桥请求 B 侧接收端(NET-02 优化 A 第二步)。
//
// 信任模型:请求帧自带的 Ed25519 签名是唯一凭据——验签通过证明「发起方持有
// 该 mesh 身份的私钥」。是否放行看 AccountHash:
//   - 与本机账号哈希相等 → 同账号已知设备,自动批准(细化稿 §4 第一步.3)
//   - 否则 → 入待批准队列,等 B 的仪表盘/手机确认
//
// 队列与授权表本批只驻内存(进程重启即清);落盘与 authorized_keys 自动钉扎
// 是下一步(优化 A 第三步),这里先把判定与生命周期钉死。

// BridgeAcceptor 驻内存的搭桥请求台账。零值不可用,经 NewBridgeAcceptor 构造。
type BridgeAcceptor struct {
	mu         sync.Mutex
	ownHash    func() string
	now        func() time.Time
	replay     lanbeacon.BridgeReplayWindow
	byDevice   map[string]*BridgeRequest
	order      []string
	maxPending int
	pendingTTL time.Duration
	// onApprove 批准(含自动批准)后的钩子:装配层注入「钉扎」逻辑——把 C 的
	// 公钥写进 mesh_authorized_keys、确保 forward_enable=true。nil=不钉扎
	// (测试/未装配)。钩子失败不回滚批准状态:批准是用户意图,钉扎是机械
	// 动作,失败留日志由用户在组网页重试,不把「已批准」伪造成「未批准」。
	onApprove func(req BridgeRequest) error
	// rosterLookup 带外权威回查:device_id → 平台登记的 mesh 公钥行。自动批准
	// 必须同时满足「AccountHash 相等」与「请求公钥 == roster 登记公钥」。
	// 只看 AccountHash 不够——它是 sha256(账号ID) 截断,可从 beacon 嗅探,
	// 攻击者伪造 device_id + 自签一对钥匙就能冒同账号。nil=无 roster(未登录/
	// 未拉取),任何请求都不自动批准,一律进 pending。
	rosterLookup func(deviceID string) (pubLine string, ok bool)
	// onReject 拒绝/撤销后的钩子:装配层注入 Unpin(把该 device 的公钥从
	// mesh_authorized_keys 删掉)。nil=不处理。失败只记日志。
	onReject func(req BridgeRequest) error
}

const (
	bridgeStatePending  = "pending"
	bridgeStateApproved = "approved"
	bridgeStateRejected = "rejected"

	bridgeDefaultMaxPending = 64
	bridgeDefaultPendingTTL = 10 * time.Minute
)

// NewBridgeAcceptor 构造接收端。ownHash 返回本机账号哈希(空=未登录,
// 任何请求都只能进待批准队列)。
func NewBridgeAcceptor(ownHash func() string) *BridgeAcceptor {
	return &BridgeAcceptor{
		ownHash:    ownHash,
		now:        time.Now,
		byDevice:   map[string]*BridgeRequest{},
		maxPending: bridgeDefaultMaxPending,
		pendingTTL: bridgeDefaultPendingTTL,
	}
}

var (
	errBridgeBadPayload = errors.New("bad payload")
	errBridgeUnsigned   = errors.New("signature verification failed")
	errBridgeReplay     = errors.New("replayed request")
	errBridgeQueueFull  = errors.New("bridge request queue is full")
	errBridgeNotPending = errors.New("no pending request for this device")
)

type bridgeRequestBody struct {
	DeviceID    string   `json:"device_id"`
	MeshPubKey  string   `json:"mesh_pub_key"`
	AccountHash string   `json:"account_hash"`
	Name        string   `json:"name"`
	Scopes      []string `json:"scopes"`
	TS          int64    `json:"ts"`
	Sig         string   `json:"sig"`
}

// Ingest 是验签 + 分类 + 入队/自动批准的唯一入口。返回入库后的请求与
// 是否自动批准;错误对应 HTTP 状态由 HandleBridgeRequest 决定。
func (a *BridgeAcceptor) Ingest(body []byte, remoteAddr string) (*BridgeRequest, error) {
	var req bridgeRequestBody
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, errBridgeBadPayload
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	req.MeshPubKey = strings.TrimSpace(req.MeshPubKey)
	req.Name = strings.TrimSpace(req.Name)
	if req.DeviceID == "" || req.MeshPubKey == "" || req.Sig == "" || len(req.DeviceID) > 160 || len(req.Name) > 120 {
		return nil, errBridgeBadPayload
	}
	pub, _, _, _, err := gossh.ParseAuthorizedKey([]byte(req.MeshPubKey + "\n"))
	if err != nil {
		return nil, errBridgeBadPayload
	}
	fields := lanbeacon.BridgeRequestFields{
		DeviceID:    req.DeviceID,
		MeshPubKey:  req.MeshPubKey,
		AccountHash: req.AccountHash,
		Name:        req.Name,
		Scopes:      req.Scopes,
		TS:          req.TS,
	}
	now := a.now()
	if !lanbeacon.VerifyBridgeRequest(pub, fields, req.Sig, now.Unix()) {
		return nil, errBridgeUnsigned
	}
	if !a.replay.Accept(req.DeviceID, req.TS) {
		return nil, errBridgeReplay
	}
	scopes, _ := lanbeacon.NormalizeBridgeScopes(req.Scopes)
	own := ""
	if a.ownHash != nil {
		own = strings.TrimSpace(a.ownHash())
	}
	auto := false
	if own != "" && req.AccountHash == own && a.rosterLookup != nil {
		if rosterPub, ok := a.rosterLookup(req.DeviceID); ok && strings.TrimSpace(rosterPub) == req.MeshPubKey {
			auto = true
		}
	}
	br := &BridgeRequest{
		DeviceID:   req.DeviceID,
		MeshPubKey: req.MeshPubKey,
		Name:       req.Name,
		Scopes:     scopes,
		Auto:       auto,
		State:      bridgeStatePending,
		ReceivedAt: now,
	}
	if auto {
		br.State = bridgeStateApproved
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.evictLocked(now)
	if prev, ok := a.byDevice[req.DeviceID]; ok {
		// 同设备重发(C 轮询批准结果就是这条路径):属主已表态的 approved/
		// rejected 必须保持——否则 C 第二次 apply 把 approved 覆盖回 pending,
		// C 永远拿不到批准。只有 prev 仍是 pending 才用新请求覆盖(刷新
		// scopes/名字/时间戳);auto 批准的新请求也能把 pending 推成 approved。
		if prev.State != bridgeStatePending && !br.Auto {
			cp := *prev
			return &cp, nil
		}
		*prev = *br
		a.fireApproveLocked(br)
		return br, nil
	}
	if !auto {
		pending := 0
		for _, r := range a.byDevice {
			if r.State == bridgeStatePending {
				pending++
			}
		}
		if pending >= a.maxPending {
			return nil, errBridgeQueueFull
		}
	}
	a.byDevice[req.DeviceID] = br
	a.order = append(a.order, req.DeviceID)
	a.fireApproveLocked(br)
	return br, nil
}

// fireApproveLocked 批准即触发钉扎钩子(锁内调用——钩子只做配置写入,
// 不回探 acceptor,无递归加锁风险)。失败只记日志:见 onApprove 字段注。
func (a *BridgeAcceptor) fireApproveLocked(br *BridgeRequest) {
	if br.State != bridgeStateApproved || a.onApprove == nil {
		return
	}
	if err := a.onApprove(*br); err != nil {
		logger.Warn(fmt.Sprintf("[MESH-BRIDGE] pin_after_approve_failed device=%s error=%v", br.DeviceID, err))
	}
}

// SetOnApprove 装配批准钩子。须在开始接收请求前调用(非并发安全)。
func (a *BridgeAcceptor) SetOnApprove(fn func(BridgeRequest) error) { a.onApprove = fn }

// SetRosterLookup 装配 roster 回查(services.MeshRosterEntryFor 的包装)。
// 须在开始接收请求前调用(非并发安全)。
func (a *BridgeAcceptor) SetRosterLookup(fn func(deviceID string) (pubLine string, ok bool)) {
	a.rosterLookup = fn
}

// evictLocked 清掉过期 pending。approved/rejected 不按 TTL 清——它们是
// 用户已表态的结果,留着供仪表盘回看,直到被同设备新请求覆盖。
func (a *BridgeAcceptor) evictLocked(now time.Time) {
	if a.pendingTTL <= 0 {
		return
	}
	var kept []string
	for _, id := range a.order {
		r, ok := a.byDevice[id]
		if !ok {
			continue
		}
		if r.State == bridgeStatePending && now.Sub(r.ReceivedAt) > a.pendingTTL {
			delete(a.byDevice, id)
			continue
		}
		kept = append(kept, id)
	}
	a.order = kept
}

// Decide 对 pending 条目表态。approve=true 批准,false 拒绝。
func (a *BridgeAcceptor) Decide(deviceID string, approve bool) (*BridgeRequest, error) {
	deviceID = strings.TrimSpace(deviceID)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.evictLocked(a.now())
	r, ok := a.byDevice[deviceID]
	if !ok || r.State != bridgeStatePending {
		return nil, errBridgeNotPending
	}
	if approve {
		r.State = bridgeStateApproved
		a.fireApproveLocked(r)
	} else {
		r.State = bridgeStateRejected
		a.fireRejectLocked(r)
	}
	cp := *r
	return &cp, nil
}

// Revoke 撤销一个已批准的请求:状态翻 rejected + 触发 Unpin。幂等:已 revoked
// 直接返回当前态(不重复 Unpin)。不存在的 device 报错。
func (a *BridgeAcceptor) Revoke(deviceID string) (*BridgeRequest, error) {
	deviceID = strings.TrimSpace(deviceID)
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.byDevice[deviceID]
	if !ok {
		return nil, errBridgeNotPending
	}
	if r.State == bridgeStateApproved {
		r.State = bridgeStateRejected
		a.fireRejectLocked(r)
	}
	cp := *r
	return &cp, nil
}

func (a *BridgeAcceptor) fireRejectLocked(br *BridgeRequest) {
	if a.onReject == nil {
		return
	}
	if err := a.onReject(*br); err != nil {
		logger.Warn(fmt.Sprintf("[MESH-BRIDGE] unpin_after_reject_failed device=%s error=%v", br.DeviceID, err))
	}
}

// SetOnReject 装配撤销钩子。须在开始接收请求前调用(非并发安全)。
func (a *BridgeAcceptor) SetOnReject(fn func(BridgeRequest) error) { a.onReject = fn }

// List 返回按到达序的全部请求副本。
func (a *BridgeAcceptor) List() []BridgeRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.evictLocked(a.now())
	out := make([]BridgeRequest, 0, len(a.order))
	for _, id := range a.order {
		if r, ok := a.byDevice[id]; ok {
			out = append(out, *r)
		}
	}
	return out
}

// Pending 返回 pending 条目数。
func (a *BridgeAcceptor) Pending() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.evictLocked(a.now())
	n := 0
	for _, r := range a.byDevice {
		if r.State == bridgeStatePending {
			n++
		}
	}
	return n
}

// bridgeRequestBodyLimit 请求体上限:字段都是短字符串,4KiB 足够。
const bridgeRequestBodyLimit = 4 << 10

// HandleBridgeRequest POST /api/mesh/bridge/request —— C 侧发起搭桥的入口。
// 这是局域网面(优化 F):不走 dashboard session,凭据是请求帧签名。
// 调用方(MeshHandler)负责把它挂在 mux 上;本函数只管协议。
func (h *MeshHandler) HandleBridgeRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a := h.bridge
	if a == nil {
		common.Error(w, common.CodeServiceUnavailable, "bridge acceptor not assembled", nil)
		return
	}
	body, err := readBridgeBody(r)
	if err != nil {
		common.Error(w, common.CodeBadRequest, err.Error(), nil)
		return
	}
	br, err := a.Ingest(body, r.RemoteAddr)
	if err != nil {
		code := common.CodeBadRequest
		switch {
		case errors.Is(err, errBridgeUnsigned), errors.Is(err, errBridgeReplay):
			code = common.CodeForbidden
		case errors.Is(err, errBridgeQueueFull):
			code = common.CodeTooManyRequests
		}
		common.Error(w, code, err.Error(), nil)
		return
	}
	common.Success(w, map[string]any{
		"device_id": br.DeviceID,
		"state":     br.State,
		"auto":      br.Auto,
		"scopes":    br.Scopes,
	})
}

func readBridgeBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	var buf [bridgeRequestBodyLimit + 1]byte
	n, err := io.ReadFull(r.Body, buf[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	if n > bridgeRequestBodyLimit {
		return nil, errBridgeBadPayload
	}
	return buf[:n], nil
}

// HandleBridgeDecide POST /api/mesh/bridge/decide —— B 侧仪表盘对 pending
// 请求表态。这是管理面写操作:回环或有效 dashboard session(与 ConfirmRebind
// 同口径)。
func (h *MeshHandler) HandleBridgeDecide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	a := h.bridge
	if a == nil {
		common.Error(w, common.CodeServiceUnavailable, "bridge acceptor not assembled", nil)
		return
	}
	var in struct {
		DeviceID string `json:"device_id"`
		Approve  bool   `json:"approve"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bridgeRequestBodyLimit)).Decode(&in); err != nil {
		common.Error(w, common.CodeBadRequest, "bad payload", nil)
		return
	}
	br, err := a.Decide(in.DeviceID, in.Approve)
	if err != nil {
		common.Error(w, common.CodeNotFound, err.Error(), nil)
		return
	}
	common.Success(w, br)
}

// HandleBridgeEnroll POST /api/mesh/bridge/enroll —— 入号流程 C 侧:在未登录
// 的本机经已搭桥的出口设备完成登录。管理面(回环或 dashboard session):
// 登录是本机属主的动作,不能由局域网随意触发。
func (h *MeshHandler) HandleBridgeEnrollApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	c := h.bridgeClient
	if c == nil {
		common.Error(w, common.CodeServiceUnavailable, "bridge client not assembled", nil)
		return
	}
	var target services.BridgeTarget
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bridgeRequestBodyLimit)).Decode(&target); err != nil {
		common.Error(w, common.CodeBadRequest, "bad payload", nil)
		return
	}
	info, err := c.EnrollViaBridge(r.Context(), target, 90*time.Second)
	if err != nil {
		common.Error(w, common.CodeBadRequest, err.Error(), nil)
		return
	}
	common.Success(w, map[string]any{"user_id": info.ID, "username": info.Username})
}

// HandleBridgeRevoke POST /api/mesh/bridge/revoke —— B 侧撤销已批准的搭桥
// (管理面,回环或 dashboard session)。请求后该 device 的公钥从
// mesh_authorized_keys 删除。
func (h *MeshHandler) HandleBridgeRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	a := h.bridge
	if a == nil {
		common.Error(w, common.CodeServiceUnavailable, "bridge acceptor not assembled", nil)
		return
	}
	var in struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bridgeRequestBodyLimit)).Decode(&in); err != nil {
		common.Error(w, common.CodeBadRequest, "bad payload", nil)
		return
	}
	br, err := a.Revoke(in.DeviceID)
	if err != nil {
		common.Error(w, common.CodeNotFound, err.Error(), nil)
		return
	}
	common.Success(w, br)
}

// HandleBridgeEnroll POST /api/mesh/bridge/enroll —— 入号流程 B 侧(NET-02
// §4 第三步)。局域网面:凭据是请求里的 scan_code(一次性二维码内容),本机
// 必须有官网 session 才能代确认。C 侧详见 services.EnrollViaExitDevice。
func (h *MeshHandler) HandleBridgeEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		ScanCode string `json:"scan_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bridgeRequestBodyLimit)).Decode(&in); err != nil {
		common.Error(w, common.CodeBadRequest, "bad payload", nil)
		return
	}
	state, err := services.EnrollViaExitDevice(in.ScanCode)
	if err != nil {
		code := common.CodeBadRequest
		if strings.Contains(err.Error(), "no website session") {
			code = common.CodeConflict
		}
		common.Error(w, code, err.Error(), nil)
		return
	}
	common.Success(w, map[string]any{"state": state})
}

// HandleBridgeList GET /api/mesh/bridge/requests —— B 侧仪表盘读待批准
// 项与已表态结果。
func (h *MeshHandler) HandleBridgeList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	a := h.bridge
	if a == nil {
		common.Success(w, map[string]any{"requests": []BridgeRequest{}, "pending": 0})
		return
	}
	common.Success(w, map[string]any{
		"requests": a.List(),
		"pending":  a.Pending(),
	})
}

// HandleBridgeApply POST /api/mesh/bridge/apply —— C 侧仪表盘发起搭桥
// (优化 A 第三步 b 半)。管理面写操作:回环或有效 dashboard session。
// 请求体 = BridgeTarget;approved 时 C 已自动钉扎,响应回 B 的状态。
func (h *MeshHandler) HandleBridgeApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !middleware.IsLoopbackRequest(r) && !middleware.RequireDashboardSession(w, r) {
		return
	}
	c := h.bridgeClient
	if c == nil {
		common.Error(w, common.CodeServiceUnavailable, "bridge client not assembled", nil)
		return
	}
	var target services.BridgeTarget
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bridgeRequestBodyLimit)).Decode(&target); err != nil {
		common.Error(w, common.CodeBadRequest, "bad payload", nil)
		return
	}
	res, err := c.Request(r.Context(), target)
	if err != nil {
		common.Error(w, common.CodeBadRequest, err.Error(), nil)
		return
	}
	common.Success(w, res)
}
