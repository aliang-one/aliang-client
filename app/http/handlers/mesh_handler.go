package handlers

import (
	"net/http"

	"aliang.one/nursorgate/app/http/common"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/app/mesh/lanbeacon"
	"aliang.one/nursorgate/app/tunnel"
	"aliang.one/nursorgate/processor/config"
)

// MeshHandler mesh 面端点(Task 10:LAN beacon 候选只读;Task 14 追加
// /api/mesh/status 状态聚合)。beacon 源取进程级默认实例(组装层
// SetDefault/Stop 交接,Task 14 生命周期接线),handler 不持有生命周期、
// 未装配时候选恒空——离线面板拿空表是合法态,不是 5xx。
//
// 全部数据源走注入缝(生产钉进程级单例/服务):beacon 候选、全局配置
// (peers/开关现值)、本机 device_id(services 常驻身份)、LAN 监听口端口
// (app/tunnel 装配态)。写路径不做独立 POST——mesh 配置走既有
// /api/config/customer 的 customer.mesh(计划 Task 14 决策,避免 peer_mcp
// 两段式复杂度)。
type MeshHandler struct {
	beacon   func() *lanbeacon.Beacon
	config   func() *config.Config
	deviceID func() string
	lanPort  func() int

	// 运行态真值三缝(D2 假绿治理):Enable/Effective 是配置推导,下面
	// 三缝才是「活着」事实——开关开而 beacon_running=false 即装配假绿现场。
	beaconRunning func() bool
	lanRunning    func() bool
	rosterSync    func() services.MeshRosterSyncSnapshot

	// bridge 搭桥请求接收端(NET-02 优化 A)。nil=未装配,相关端点返回 503。
	bridge *BridgeAcceptor
	// bridgeClient 搭桥请求发起端(C 侧,优化 A 第三步 b 半)。
	bridgeClient *services.BridgeClient
}

// Bridge 返回接收端(装配层在 boot 时 Set);nil 表示未装配。
func (h *MeshHandler) Bridge() *BridgeAcceptor { return h.bridge }

// SetBridge 装配接收端。幂等覆盖。
func (h *MeshHandler) SetBridge(a *BridgeAcceptor) { h.bridge = a }

// NewMeshHandler 构造 handler,候选源钉 lanbeacon.Default()(取调用时值,
// 组装层可后注册/清空);其余缝钉生产单例。
func NewMeshHandler() *MeshHandler {
	return &MeshHandler{
		beacon:   lanbeacon.Default,
		config:   config.GetGlobalConfig,
		deviceID: services.GetSharedAgentService().CurrentDeviceID,
		lanPort:  tunnel.MeshLANPort,

		beaconRunning: func() bool {
			if b := lanbeacon.Default(); b != nil {
				return b.Running()
			}
			return false
		},
		lanRunning: tunnel.MeshLANRunning,
		rosterSync: services.MeshRosterSyncStatus,
		// 搭桥请求接收端(NET-02 优化 A):同账号判定用本机账号哈希。
		bridge:       newBridgeAcceptorWithPinner(),
		bridgeClient: newBridgeClient(),
	}
}

// newBridgeAcceptorWithPinner 构造接收端并接上批准钩子。钩子延迟到真正
// 批准时才构造 BridgePinner——routes 构造期 CustomerConfigService 可能
// 尚未就绪,不能在 NewMeshHandler 里直接解引用。
func newBridgeAcceptorWithPinner() *BridgeAcceptor {
	a := NewBridgeAcceptor(tunnel.MeshAccountHash)
	a.SetRosterLookup(func(deviceID string) (string, bool) {
		pubLine, _, ok := services.MeshRosterEntryFor(deviceID)
		return pubLine, ok
	})
	a.SetOnApprove(func(req services.BridgeRequest) error {
		return services.NewBridgePinner(nil).Pin(req)
	})
	a.SetOnReject(func(req services.BridgeRequest) error {
		return services.NewBridgePinner(nil).Unpin(req)
	})
	return a
}

// newBridgeClient 构造 C 侧发起端并接上生产缝:身份密钥(tunnel.MeshIdentity)、
// roster 核验(services.MeshRosterEntryFor 取 host_key_fp)、本机 device_id。
func newBridgeClient() *services.BridgeClient {
	c := services.NewBridgeClient(nil)
	services.SetBridgeAccountHashProvider(tunnel.MeshAccountHash)
	c.SetSeams(tunnel.MeshIdentity, func(deviceID string) (string, bool) {
		_, hostFp, ok := services.MeshRosterEntryFor(deviceID)
		return hostFp, ok
	}, services.GetSharedAgentService().CurrentDeviceID)
	return c
}

// lanPeersResponse GET /api/mesh/lan_peers 的 data 载荷。
type lanPeersResponse struct {
	Peers []lanbeacon.LanPeerCandidate `json:"peers"`
}

// HandleLANPeers GET /api/mesh/lan_peers:当前 beacon 收到的 LAN 候选
// (按 last_seen 降序),供仪表盘离线模式点选;点选后由用户手填
// customer.mesh.peers——不做候选→配置自动同步(Task 14 前端职责)。
func (h *MeshHandler) HandleLANPeers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		// common.Error 收业务码(100-299),直传 http.StatusMethodNotAllowed
		// 会被映射成 500;此处须真实 405,同 HandlePeerGates 惯例。
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var beacon *lanbeacon.Beacon
	if h.beacon != nil {
		beacon = h.beacon()
	}
	common.Success(w, lanPeersResponse{Peers: beacon.Candidates()})
}

// meshStatusResponse GET /api/mesh/status 的 data 载荷。peers/lan_peers/
// stun_servers 恒数组(空配置是合法态,null 会逼前端判空);开关取 Effective*
// 现值(与运行时读取同一语义:nil 总开关=默认开,nil forward/punch=默认关);
// stun_servers 在 mesh 块缺失时 [](未配置不冒充默认,与 peers 同款守卫出位),
// 块在则给 EffectiveStunServers 现值(空列表=默认档拷贝)——前端 MeshSettings
// 卡渲染 STUN 现值的数据源(transfer-punch-stun Task 3)。
// Effective 是 mesh 出口的生效门(= enable ∧ ssh_ingress 可用,SPEC §10.3
// 依赖降级一处生效)——前端用它区分「开关开了但 SSH 入口关着导致 mesh
// 未生效」。
type meshStatusResponse struct {
	DeviceID      string                       `json:"device_id"`
	Enable        bool                         `json:"enable"`
	Effective     bool                         `json:"effective"`
	ForwardEnable bool                         `json:"forward_enable"`
	PunchEnable   bool                         `json:"punch_enable"`
	StunServers   []string                     `json:"stun_servers"`
	LANListenPort int                          `json:"lan_listen_port"`
	Peers         []config.MeshPeer            `json:"peers"`
	LANPeers      []lanbeacon.LanPeerCandidate `json:"lan_peers"`

	// 运行态真值三字段(D2 假绿治理):Enable/Effective 是配置推导,下面
	// 三个才是「活着」事实——开关开而 beacon_running=false 即装配假绿现场。
	BeaconRunning bool                            `json:"beacon_running"`
	LANRunning    bool                            `json:"lan_running"`
	RosterSync    services.MeshRosterSyncSnapshot `json:"roster_sync"`
}

// HandleStatus GET /api/mesh/status:仪表盘组网页状态聚合——本机 device_id、
// 总开关/forward_enable/punch_enable/stun_servers 现值、LAN 监听口端口(手填
// 对端地址须知本机端口)、已配 peers、beacon 候选。全只读,写路径走
// /api/config/customer。
func (h *MeshHandler) HandleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	resp := meshStatusResponse{
		Enable:      true, // nil 总开关=默认开,与 MeshConfig.EffectiveEnabled 同语义
		Peers:       []config.MeshPeer{},
		LANPeers:    []lanbeacon.LanPeerCandidate{},
		StunServers: []string{},
		// 运行态真值三缝(nil seam 零值安全:未注入即未装配,不 panic)。
		BeaconRunning: h.beaconRunning != nil && h.beaconRunning(),
		LANRunning:    h.lanRunning != nil && h.lanRunning(),
		RosterSync: func() services.MeshRosterSyncSnapshot {
			if h.rosterSync != nil {
				return h.rosterSync()
			}
			return services.MeshRosterSyncSnapshot{}
		}(),
	}
	if h.deviceID != nil {
		resp.DeviceID = h.deviceID()
	}
	if h.lanPort != nil {
		resp.LANListenPort = h.lanPort()
	}
	if h.config != nil {
		if cfg := h.config(); cfg != nil {
			// Effective 的守卫只有 cfg 非 nil:MeshEffectivelyEnabled 对 nil
			// Customer/Mesh 安全(nil mesh 总开关=默认开),mesh 键缺失而
			// ssh 开启时真值为 true——若也锁进 Mesh!=nil 守卫,这种已生效态
			// 会被误报成 false,正是本字段要防的「已启用却不通没法定位」。
			resp.Effective = cfg.MeshEffectivelyEnabled()
			if cfg.Customer != nil && cfg.Customer.Mesh != nil {
				mesh := cfg.Customer.Mesh
				resp.Enable = mesh.EffectiveEnabled()
				resp.ForwardEnable = mesh.EffectiveForwardEnabled()
				resp.PunchEnable = mesh.EffectivePunchEnabled()
				resp.StunServers = mesh.EffectiveStunServers()
				if len(mesh.Peers) > 0 {
					resp.Peers = mesh.Peers
				}
			}
		}
	}
	if h.beacon != nil {
		if beacon := h.beacon(); beacon != nil {
			resp.LANPeers = beacon.Candidates()
		}
	}
	common.Success(w, resp)
}
