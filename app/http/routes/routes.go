package routes

import (
	"fmt"
	"net/http"

	"aliang.one/nursorgate/app/http/handlers"
	"aliang.one/nursorgate/app/http/repositories"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/statistic"
)

var isDev = true

// Handlers holds all HTTP handler instances
type Handlers struct {
	Logger           *handlers.LogHandler
	ProxyRegistry    *handlers.ProxyRegistryHandler
	SSHKnownHosts    *handlers.SSHKnownHostsHandler
	SSHIngress       *handlers.SSHIngressHandler
	SSHIngressKeygen *handlers.SSHIngressKeygenHandler
	SoftwareCfg      *handlers.SoftwareConfigHandler
	Token            *handlers.TokenHandler
	Run              *handlers.RunHandler
	SystemService    *handlers.SystemServiceHandler
	LogStream        *handlers.LogStreamHandler
	SoftwareUpdate   *handlers.SoftwareUpdateHandler
	Rules            *handlers.RulesHandler
	DNSCache         *handlers.DNSCacheHandler
	Cert             *handlers.CertHandler
	Auth             *handlers.AuthHandler
	Startup          *handlers.StartupHandler
	Config           *handlers.ConfigHandler
	TrafficStats     *handlers.TrafficStatsHandler
	HTTPStats        *handlers.HTTPStatsHandler
	Status           *handlers.StatusHandler
	Chat             *handlers.ChatHandler
	UserCenter       *handlers.UserCenterHandler
	Dashboard        *handlers.DashboardHandler
	QuickSetup       *handlers.QuickSetupHandler
	Tutorial         *handlers.TutorialHandler
	Agent            *handlers.AgentHandler
	Mesh             *handlers.MeshHandler
	MeshDiag         *handlers.MeshDiagHandler
	MeshProbe        *handlers.MeshStunProbeHandler
	Memory           *handlers.AgentMemoryHandler
	Endpoint         *handlers.EndpointHandler

	statsCollector     *statistic.StatsCollector
	httpStatsCollector *statistic.HTTPStatsCollector
}

// NewHandlers creates and initializes all handlers with their dependencies
func NewHandlers() *Handlers {
	return newHandlers(services.NewRunService())
}

// NewHandlersWithRunService creates handlers using a caller-provided run service.
func NewHandlersWithRunService(runService *services.RunService) *Handlers {
	if runService == nil {
		runService = services.NewRunService()
	}
	return newHandlers(runService)
}

func newHandlers(runService *services.RunService) *Handlers {
	logService := services.NewLogService()
	logConfigService := services.NewLogConfigService()
	tokenService := services.NewTokenService()
	softwareCfgService := services.NewSoftwareConfigService()
	certService := services.NewCertService()
	softwareUpdateService := services.GetSharedSoftwareUpdateService()
	agentService := services.GetSharedAgentService()
	proxyRepository := repositories.NewProxyRepository()
	statsCollector := statistic.NewStatsCollector()
	httpStatsCollector := statistic.GetDefaultHTTPStatsCollector()
	aiActivityTracker := statistic.GetDefaultAIActivityTracker()

	return &Handlers{
		Logger:             handlers.NewLogHandler(logService, logConfigService),
		ProxyRegistry:      handlers.NewProxyRegistryHandler(proxyRepository),
		SSHKnownHosts:      handlers.NewSSHKnownHostsHandlerFromCache(),
		SSHIngress:         handlers.NewSSHIngressHandlerFromCache(),
		SSHIngressKeygen:   handlers.NewSSHIngressKeygenHandler(),
		SoftwareCfg:        handlers.NewSoftwareConfigHandler(softwareCfgService),
		Token:              handlers.NewTokenHandler(tokenService),
		Run:                handlers.NewRunHandler(runService),
		SystemService:      handlers.NewSystemServiceHandler(services.NewSystemServiceService()),
		LogStream:          handlers.NewLogStreamHandler(),
		SoftwareUpdate:     handlers.NewSoftwareUpdateHandler(softwareUpdateService),
		Rules:              handlers.NewRulesHandler(),
		DNSCache:           handlers.NewDNSCacheHandler(),
		Cert:               handlers.NewCertHandler(certService),
		Auth:               handlers.NewAuthHandler(),
		Startup:            handlers.NewStartupHandler(),
		Config:             handlers.NewConfigHandler(),
		TrafficStats:       handlers.NewTrafficStatsHandler(statsCollector),
		HTTPStats:          handlers.NewHTTPStatsHandler(httpStatsCollector),
		Status:             handlers.NewStatusHandler(statsCollector, httpStatsCollector, aiActivityTracker, statistic.DefaultManager),
		Chat:               handlers.NewChatHandler(),
		UserCenter:         handlers.NewUserCenterHandler(),
		Dashboard:          handlers.NewDashboardHandler(),
		QuickSetup:         handlers.NewQuickSetupHandler(),
		Tutorial:           handlers.NewTutorialHandler(),
		Agent:              handlers.NewAgentHandler(agentService),
		Mesh:               handlers.NewMeshHandler(),
		MeshDiag:           handlers.NewMeshDiagHandler(),
		MeshProbe:          handlers.NewMeshStunProbeHandler(),
		Memory:             handlers.NewAgentMemoryHandler(),
		Endpoint:           handlers.NewEndpointHandler(services.GetEndpointService()),
		statsCollector:     statsCollector,
		httpStatsCollector: httpStatsCollector,
	}
}

// RegisterRoutes registers all feature-grouped HTTP routes
func RegisterRoutes(h *Handlers, mux *http.ServeMux) {
	catalog := newRouteCatalog()
	register := func(path string, handler http.HandlerFunc, methods ...string) {
		mux.HandleFunc(path, handler)
		catalog.add(path, methods...)
	}

	// Logger routes (/api/logs/*)
	register("/api/logs", h.Logger.HandleGetLogs, http.MethodGet)
	register("/api/logs/clear", h.Logger.HandleClearLogs, http.MethodPost)
	register("/api/logs/level", h.Logger.HandleSetLogLevel, http.MethodPost)
	register("/api/logs/config", h.Logger.HandleLogConfig, http.MethodGet, http.MethodPost)
	register("/api/logs/stream", h.LogStream.HandleLogStream, http.MethodGet)

	// Proxy registry routes (/api/proxy/registry/*)
	register("/api/proxy/list", h.ProxyRegistry.HandleProxyRegistryList, http.MethodGet)
	register("/api/proxy/get", h.ProxyRegistry.HandleProxyRegistryGet, http.MethodGet)
	// SSH TOFU 指纹库管理(spec §⑨):GET 列表 / DELETE 单条或裸删清空。双注册
	// 另一处 agentruntime server.go registerAgentRoutes(缺任一侧=404,2026-10-21 教训)。
	register("/api/proxy/ssh/known-hosts", h.SSHKnownHosts.HandleKnownHosts, http.MethodGet, http.MethodDelete)
	// SSH 入口 host key 指纹(spec §7):GET 只读(缺失=404 未启动语义,生成归
	// Server.Start);双注册另一处 agentruntime server.go registerAgentRoutes
	// (缺任一侧=404 透传,同上 2026-10-21 教训;parity 正则已覆盖 /api/proxy)。
	register("/api/proxy/ssh-ingress/hostkey", h.SSHIngress.HandleHostkey, http.MethodGet)
	// SSH 入口一键生成(spec 2026-11-12 §1.2):POST 无状态纯生成,私钥只在
	// 响应出现一次;双注册另一处 agentruntime server.go registerAgentRoutes
	// (缺任一侧=404 透传,2026-10-21 教训;route_parity_test.go 为护栏)。
	register("/api/proxy/ssh-ingress/keygen", h.SSHIngressKeygen.HandleKeygen, http.MethodPost)

	register("/api/software-config/save", h.SoftwareCfg.HandleSave, http.MethodPost)
	register("/api/software-config/activate", h.SoftwareCfg.HandleActivate, http.MethodPost)
	register("/api/software-config/delete", h.SoftwareCfg.HandleDelete, http.MethodPost)
	register("/api/software-config/list", h.SoftwareCfg.HandleList, http.MethodGet)
	register("/api/software-config/select", h.SoftwareCfg.HandleSelect, http.MethodPost)
	register("/api/software-config/compare", h.SoftwareCfg.HandleCompareWithCloud, http.MethodPost)
	register("/api/software-config/log", h.SoftwareCfg.HandleLogOperation, http.MethodPost)
	register("/api/software-config/cloud/push", h.SoftwareCfg.HandlePushToCloud, http.MethodPost)
	register("/api/software-config/cloud/push-selected", h.SoftwareCfg.HandlePushSelectedToCloud, http.MethodPost)
	register("/api/software-config/cloud/pull", h.SoftwareCfg.HandlePullFromCloud, http.MethodPost)

	// Token routes (/api/token/*)
	register("/api/token/get", h.Token.HandleTokenGet, http.MethodGet)
	register("/api/token/set", h.Token.HandleTokenSet, http.MethodPost)

	// Authentication routes (/api/auth/*)
	register("/api/auth/login", h.Auth.HandleLogin, http.MethodPost)
	register("/api/dashboard/session", h.Auth.HandleDashboardSessionBootstrap, http.MethodPost)
	register("/api/auth/session", h.Auth.HandleRestoreSession, http.MethodGet)
	register("/api/auth/refresh", h.Auth.HandleRefreshSession, http.MethodPost)
	register("/api/auth/me", h.Auth.HandleMe, http.MethodGet)
	register("/api/auth/logout", h.Auth.HandleLogout, http.MethodPost)

	// Agent (non-owner) → owner notification: credentials rejected by the
	// remote (PhoneServer 401). No dashboard-session gate: the agent subprocess
	// holds no cookie; the loopback dashboard listener is the trust boundary.
	register("/api/auth/agent-auth-rejected", h.Auth.HandleAgentAuthRejected, http.MethodPost)

	// Scan-to-login routes (扫码登录) — init/status/activate 全部登录前可用
	register("/api/auth/scan/init", h.Auth.HandleScanInit, http.MethodPost)
	register("/api/auth/scan/status", h.Auth.HandleScanStatus, http.MethodGet)
	register("/api/auth/scan/activate", h.Auth.HandleScanActivate, http.MethodPost)

	// Session-events SSE stream for the dashboard: pushes identity transitions
	// (login/refresh/soft-expired/hard-invalid/logout) instantly to the browser.
	register("/api/session/events", services.ServeSessionEvents, http.MethodGet)

	// Run mode routes (/api/run/*)
	register("/api/run/start", h.Run.HandleRunStart, http.MethodPost)
	register("/api/run/stop", h.Run.HandleRunStop, http.MethodPost)
	register("/api/run/status", h.Run.HandleRunStatus, http.MethodGet)
	register("/api/run/aliang/status", h.Run.HandleAliangLinkStatus, http.MethodGet)
	register("/api/run/wintun/install", h.Run.HandleRunWintunInstall, http.MethodPost)
	register("/api/run/wintun/status", h.Run.HandleRunWintunStatus, http.MethodGet)
	register("/api/run/tun/status", h.Run.HandleRunTUNStatus, http.MethodGet)
	register("/api/run/tun/conflicts", h.Run.HandleRunTUNConflictStatus, http.MethodGet)
	register("/api/run/swift", h.Run.HandleRunSwift, http.MethodPost)
	// 托盘面板唯一读通道(托盘面板 plan Task 5):一次聚合 run/ai/agents/
	// endpoints 四子源,子源缺失/panic → 字段 null 不拖死整体。来源闸在
	// services.ServeTraySummary 内(回环免 cookie ∥ dashboard 会话),与既有
	// /api 家族同监听面,仅本机面板消费,不在 agentruntime 侧双注册。
	register("/api/tray/summary", services.ServeTraySummary, http.MethodGet)
	register("/api/software-update/status", h.SoftwareUpdate.HandleStatus, http.MethodGet)
	register("/api/software-update/dismiss", h.SoftwareUpdate.HandleDismiss, http.MethodPost)

	// Core service lifecycle routes

	// System service routes (/api/system/service/*)
	register("/api/system/service/status", h.SystemService.HandleStatus, http.MethodGet)
	register("/api/system/service/install", h.SystemService.HandleInstall, http.MethodPost)
	register("/api/system/service/uninstall", h.SystemService.HandleUninstall, http.MethodPost)

	// Routing Rules API (/api/rules/*)
	register("/api/rules/geoip/status", h.Rules.HandleGetGeoIPStatus, http.MethodGet)
	register("/api/rules/geoip/lookup", h.Rules.HandleGeoIPLookup, http.MethodPost)
	register("/api/rules/cache/stats", h.Rules.HandleGetCacheStats, http.MethodGet)
	register("/api/rules/cache/clear", h.Rules.HandleClearCache, http.MethodPost)
	register("/api/rules/engine/status", h.Rules.HandleGetRuleEngineStatus, http.MethodGet)
	register("/api/rules/engine/enable", h.Rules.HandleEnableRuleEngine, http.MethodPost)
	register("/api/rules/engine/disable", h.Rules.HandleDisableRuleEngine, http.MethodPost)

	// Certificate Management API (/api/cert/*)
	register("/api/cert/status", h.Cert.HandleGetStatus, http.MethodGet, http.MethodPost)
	register("/api/cert/export", h.Cert.HandleExport, http.MethodPost)
	register("/api/cert/download", h.Cert.HandleDownload, http.MethodGet)
	register("/api/cert/install", h.Cert.HandleInstall, http.MethodPost)
	register("/api/cert/remove", h.Cert.HandleRemove, http.MethodPost)
	register("/api/cert/generate", h.Cert.HandleGenerateCert, http.MethodPost)
	register("/api/cert/import/validate", h.Cert.HandleValidateImport, http.MethodPost)
	register("/api/cert/import", h.Cert.HandleImport, http.MethodPost)
	register("/api/cert/rollback", h.Cert.HandleRollback, http.MethodPost)
	register("/api/cert/info", h.Cert.HandleGetInfo, http.MethodGet)

	// DNS Cache API (/api/dns/*)
	// 注意：更具体的路由必须放在更通用的路由之前，避免路径冲突
	register("/api/dns/cache/query", h.DNSCache.QueryDomain, http.MethodGet)
	register("/api/dns/cache/reverse", h.DNSCache.ReverseQuery, http.MethodGet)
	register("/api/dns/cache/clear", h.DNSCache.ClearAll, http.MethodDelete)
	register("/api/dns/cache/delete/{domain}", h.DNSCache.DeleteEntry, http.MethodDelete)
	register("/api/dns/cache", h.DNSCache.GetCacheEntries, http.MethodGet)
	register("/api/dns/stats", h.DNSCache.GetStatistics, http.MethodGet)
	register("/api/dns/hotspots", h.DNSCache.GetHotspots, http.MethodGet)

	// Startup Status API (/api/startup/*)
	register("/api/startup/status", h.Startup.HandleStartupStatus, http.MethodGet)
	register("/api/startup/detail", h.Startup.HandleStartupDetail, http.MethodGet)

	// Routing Config compatibility API (/api/config/routing/*)
	register("/api/config/routing", h.Config.HandleRoutingConfig, http.MethodGet, http.MethodPost)
	register("/api/config/routing/rules/", h.Config.HandleToggleRuleStatus, http.MethodPut)
	register("/api/config/routing/auto-update", h.Config.HandleAutoUpdateStatus, http.MethodGet, http.MethodPut)
	register("/api/config/customer", h.Config.HandleCustomerConfig, http.MethodGet, http.MethodPost, http.MethodPut)
	register("/api/config/customer/providers", h.Config.HandlePresetAIRuleProviders, http.MethodGet)
	if isDev {
		register("/api/config/core", h.Config.HandleCoreConfig, http.MethodGet, http.MethodPost, http.MethodPut)
	}

	// Traffic Statistics API (/api/stats/traffic/*)
	register("/api/stats/traffic/", h.TrafficStats.HandleGetStats, http.MethodGet)
	register("/api/stats/traffic/current", h.TrafficStats.HandleGetCurrentStats, http.MethodGet)
	register("/api/stats/traffic/cache/info", h.TrafficStats.HandleGetCacheInfo, http.MethodGet)
	register("/api/stats/traffic/cache/clear", h.TrafficStats.HandleClearCache, http.MethodPost)

	// HTTP Statistics API (/api/stats/http/*)
	register("/api/stats/http/requests", h.HTTPStats.HandleGetRequests, http.MethodGet)
	register("/api/stats/http/domains", h.HTTPStats.HandleGetDomainStats, http.MethodGet)
	register("/api/stats/http/chart", h.HTTPStats.HandleGetChartData, http.MethodGet)
	register("/api/stats/http/info", h.HTTPStats.HandleGetStats, http.MethodGet)
	register("/api/stats/http/clear", h.HTTPStats.HandleClear, http.MethodPost, http.MethodDelete)
	register("/api/stats/http/preset-domains", h.HTTPStats.HandleGetPresetDomains, http.MethodGet)
	register("/api/status/summary", h.Status.HandleGetSummary, http.MethodGet)
	register("/api/status/connections", h.Status.HandleGetConnections, http.MethodGet)
	// 接入客户端台账（服务端「谁连进来了」）：GET 只读，数据源 inbound/ssh
	// 进程级 reconcile 实例的会话台账；入口未启动返回 ok=false + 空表。
	// kick/block/unblock 是管理动作（POST）：踢出在线连接；拒绝名单增删
	// （持久化进 customer.ssh_ingress，认证期活闭包即时生效）。
	register("/api/status/ingress", handlers.HandleIngressSessions, http.MethodGet)
	register("/api/status/ingress/kick", handlers.HandleIngressKick, http.MethodPost)
	register("/api/status/ingress/block", handlers.HandleIngressBlock, http.MethodPost)
	register("/api/status/ingress/unblock", handlers.HandleIngressUnblock, http.MethodPost)
	// SSH 出站「测试连接」：POST 无状态现场探测（凭据只活在请求里,不落盘
	// 不触碰注册表）；双注册另一处 agentruntime server.go registerAgentRoutes
	// （缺任一侧=404 透传,2026-10-21 教训;/api/proxy 前缀 parity 护栏覆盖）。
	register("/api/proxy/ssh/test", handlers.HandleSSHTest, http.MethodPost)

	register("/api/chat/completions", h.Chat.HandleCompletions, http.MethodPost)

	register("/api/user-center/profile", h.UserCenter.HandleProfile, http.MethodGet, http.MethodPut)
	register("/api/user-center/usage/summary", h.UserCenter.HandleGetUsageSummary, http.MethodGet)
	register("/api/user-center/usage/progress", h.UserCenter.HandleGetUsageProgress, http.MethodGet)
	register("/api/user-center/api-keys", h.UserCenter.HandleGetAPIKeys, http.MethodGet)
	register("/api/user-center/redeem", h.UserCenter.HandleRedeemCode, http.MethodPost)
	register("/api/dashboard/stats", h.Dashboard.HandleGetStats, http.MethodGet)
	register("/api/dashboard/trend", h.Dashboard.HandleGetTrend, http.MethodGet)
	register("/api/dashboard/models", h.Dashboard.HandleGetModels, http.MethodGet)
	register("/api/dashboard/usage", h.Dashboard.HandleGetUsageRecords, http.MethodGet)
	register("/api/health", h.Dashboard.HandleGetHealth, http.MethodGet)
	register("/api/quick-setup/catalog", h.QuickSetup.HandleCatalog, http.MethodGet)
	register("/api/quick-setup/apply", h.QuickSetup.HandleApply, http.MethodPost)
	register("/api/quick-setup/config-state", h.QuickSetup.HandleConfigState, http.MethodGet)
	register("/api/quick-setup/restore", h.QuickSetup.HandleRestore, http.MethodPost)
	register("/api/quick-setup/combos", h.QuickSetup.HandleCombosCreate, http.MethodPost)
	// {id} 路由用方法前缀模式注册：同一 pattern 双注册会让 ServeMux panic，
	// 且 mux 层先行 405 错误方法（handler 内 method 检查保留作纵深防御）。
	register("PUT /api/quick-setup/combos/{id}", h.QuickSetup.HandleCombosUpdate, http.MethodPut)
	register("DELETE /api/quick-setup/combos/{id}", h.QuickSetup.HandleCombosDelete, http.MethodDelete)
	register("/api/quick-setup/combos/{id}/default", h.QuickSetup.HandleCombosSetDefault, http.MethodPost)

	// User agent routes (/api/agent/*)
	register("/api/agent/status", h.Agent.HandleStatus, http.MethodGet)
	// core 专用(56433 不注册,route parity 例外):user-agent 启动时对齐身份用。
	register("/api/agent/core-identity", h.Agent.HandleCoreIdentity, http.MethodGet)
	register("/api/agent/sync-user-agent", h.Agent.HandleTriggerUserAgentSync, http.MethodPost)
	register("/api/agent/sync", h.Agent.HandleSync, http.MethodPost)
	register("/api/agent/enable", h.Agent.HandleEnable, http.MethodPost)
	register("/api/agent/confirm-rebind", h.Agent.HandleConfirmRebind, http.MethodPost)
	register("/api/agent/reject-rebind", h.Agent.HandleRejectRebind, http.MethodPost)
	register("/api/agent/auth-recover", h.Agent.HandleAuthRecover, http.MethodPost)
	register("/api/agent/reconnect", h.Agent.HandleReconnect, http.MethodPost)
	register("/api/agent/disable", h.Agent.HandleDisable, http.MethodPost)
	register("/api/agent/tools", h.Agent.HandleTools, http.MethodGet)
	register("/api/agent/protocol", h.Agent.HandleProtocol, http.MethodGet)
	register("/api/agent/tools/launch", h.Agent.HandleLaunch, http.MethodPost)
	// 设备互传本地触发端点(/api/agent/transfers)已于 2026-11-29 Phase 0 退役:
	// 101327e4 的省设备头分支把云端形状围栏旁路成零闸任意 B→C 写通道,整条
	// loopback 代理腿拆除。设备 AI 传输走 /api/agent/peer/transfer-file(受
	// peer grants 管辖);仪表盘人工互传(未来)走浏览器直连 PhoneServer 用户分支。
	// 设备互访本地面（peer-link / `aliang mcp` stdio 面的 HTTP 后端）：核心侧
	// 透传到 user agent runtime（双注册教训：缺这里=404，2026-10-21 实测）。
	register("/api/agent/peer/exec", h.Agent.HandlePeerExec, http.MethodPost)
	register("/api/agent/peer/fetch-file", h.Agent.HandlePeerFetchFile, http.MethodPost)
	// 统一互传入口(Phase 3 互传语义统一):二选一、缺省侧=本机,fetch/push 只是
	// 方向;云端 grants/总闸按方向判定。fetch-file 旧端点保留(deprecated 别名)。
	register("/api/agent/peer/transfer-file", h.Agent.HandlePeerTransferFile, http.MethodPost)
	register("/api/agent/peer/devices", h.Agent.HandlePeerDevices, http.MethodGet)
	register("/api/agent/peer/device-info", h.Agent.HandlePeerDeviceInfo, http.MethodGet)
	register("/api/agent/peer/note", h.Agent.HandlePeerNote, http.MethodPost)
	// aliang-peer 跨设备 MCP 平台托管注册/状态(GET 读状态,POST 应用)。
	register("/api/agent/peer/mcp", h.Agent.HandlePeerMcp, http.MethodGet, http.MethodPost)
	// OpenViking 跨设备记忆面(spec Phase2 §7.5/§7.7):拨测读点 + 显式 apply。
	register("/api/agent/openviking/status", h.Agent.HandleOpenVikingStatus, http.MethodGet)
	register("/api/agent/openviking/apply", h.Agent.HandleOpenVikingApply, http.MethodPost)
	// 云端记忆全量删除(spec 2026-11-27 数据与隐私 §6.3)。真身住 user-agent
	// runtime(本侧只 proxyIfNeeded 透传;56433 侧 server.go 同名注册,缺任一
	// 侧=404,双注册教训)。
	register("/api/agent/openviking/purge", h.Agent.HandleOpenVikingPurge, http.MethodPost)
	// 设备门禁开关(GET 读本机现值,POST 部分更新落库)。
	register("/api/agent/peer/gates", h.Agent.HandlePeerGates, http.MethodGet, http.MethodPost)
	// 按调用方授权管理面(Phase 2):仪表盘 grants 区数据源,透传云端三端点。
	register("/api/agent/peer/grants", h.Agent.HandlePeerGrants, http.MethodGet, http.MethodPut, http.MethodDelete)
	// 远程协助总开关 gates(spec 2026-11-26-remote-assist-design §7.1):GET 读 /
	// POST 写 remote_assist_enabled。真身在 user agent runtime,core 侧
	// proxyIfNeeded 透传;双注册另一处 agentruntime/server.go(缺任一侧=404
	// 透传,route_parity_test 兜底)。
	register("/api/agent/assist/gates", h.Agent.HandleAssistGates, http.MethodGet, http.MethodPost)
	// 远程协助客户端会话面(Task 6):request(申请,POST)/session(会话态
	// 轮询,GET)/end(主动结束,POST)/cancel(撤销待审批申请,POST)。core
	// 侧闸门①(双闸)+同源闸+真源标记+proxy 透传且**零 body 解析**
	// (PROXY-FIRST);runtime 腿总开关 403 门+状态机+审计。方法前缀模式防
	// 同路径互相覆盖(同 /api/agent/fs/* 先例)。双注册另一处
	// agentruntime/server.go(缺任一侧=404 透传,route_parity_test 兜底)。
	register("POST /api/agent/assist/request", h.Agent.HandleAssistRequest, http.MethodPost)
	register("GET /api/agent/assist/session", h.Agent.HandleAssistSession, http.MethodGet)
	register("POST /api/agent/assist/end", h.Agent.HandleAssistEnd, http.MethodPost)
	register("POST /api/agent/assist/cancel", h.Agent.HandleAssistCancel, http.MethodPost)
	// 远程协助观看 WS(Task 7,spec §7.1):纯推送只读+回放续屏。真身在本
	// runtime(会话闸/注册/回放/只读循环),core 侧闸门②+同源闸+proxy 透传
	// (proxyAIStream,与聊天/网页终端同管线)。缺任一侧=404(双注册纪律)。
	register("/api/agent/assist/stream", h.Agent.HandleAssistStream, http.MethodGet)
	// 远程协助同构代理路由(P2 Task 2,spec §7.3/§8.3):/assist/service/*
	// 剥前缀反代本机 dashboard 真身(默认 127.0.0.1:56431 self-call),使
	// rrweb 快照的根相对/相对资产 URL 两端 origin 均可解析。方法白名单
	// (GET/HEAD/POST/PUT/PATCH/DELETE)在 handler 内统一裁决——镜像操作面
	// 须放行写方法(评审修订;方法前缀注册一 pattern 只认一个方法,多方法
	// 走裸路径+handler 内闸,同 gates 端点形态)。会话闸真值经探针取自
	// user agent runtime(session 端点)。双注册另一处 agentruntime/server.go
	// (缺任一侧=404;route_parity_test 正则已扩 assist 前缀兜底)。
	register("/assist/service/", h.Agent.HandleAssistServiceProxy, http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete)
	register("/api/agent/operations/events", h.Agent.HandleOperationEvents, http.MethodGet)
	register("/api/agent/ai/stream", h.Agent.HandleAIStream, http.MethodGet)
	register("/api/agent/ai/approval-hook", h.Agent.HandleAIApprovalHook, http.MethodPost)
	// 网页终端(spec docs/superpowers/specs/2026-11-21-web-terminal-design.md):
	// state/command/stream。真身在 user agent runtime(保险箱/令牌/终端管理器),
	// core 侧闸门②+proxy 透传。双注册另一处 agentruntime/server.go(缺任一侧
	// =404 透传,老坑)。同路径双方法用方法前缀模式(同 /api/agent/ai/mcp/*
	// 先例,防 ServeMux 同路径互相覆盖)。
	register("GET /api/agent/web-terminal", h.Agent.HandleWebTerminalState, http.MethodGet)
	register("POST /api/agent/web-terminal", h.Agent.HandleWebTerminalCommand, http.MethodPost)
	register("/api/agent/web-terminal/stream", h.Agent.HandleWebTerminalStream, http.MethodGet)
	// 网页终端文件浏览 FS 面(spec §6.3,阶段 3):list/read/download/upload
	// 四端点。真身在 user agent runtime(路径守卫/令牌/主开关都在彼处),
	// core 侧只闸门②+proxy 透传——upload 的 core 腿零 body 解析(multipart
	// 原样流穿,阶段1 勘误#10)。双注册另一处 agentruntime/server.go(缺任一
	// 侧=404 透传,老坑)。方法前缀模式防同路径互相覆盖(先例同上)。
	register("GET /api/agent/fs/list", h.Agent.HandleWebTerminalFSList, http.MethodGet)
	register("GET /api/agent/fs/read", h.Agent.HandleWebTerminalFSRead, http.MethodGet)
	register("GET /api/agent/fs/download", h.Agent.HandleWebTerminalFSDownload, http.MethodGet)
	register("POST /api/agent/fs/upload", h.Agent.HandleWebTerminalFSUpload, http.MethodPost)
	// FS 写操作三端点(文件管理批,spec §6.3):mkdir/rename/delete 全 POST
	// 小 JSON。core 腿闸门②+marking+proxy 透传且**零 body 解析**(PROXY-FIRST,
	// 同 upload 的阶段1 勘误#10);真身在 user agent runtime(守卫/清洗/审计
	// 全在彼处)。delete 走零硬超时数据面 client(递归删大目录树可超控制面
	// 12s)。双注册另一处 agentruntime/server.go(缺任一侧=404 透传,老坑)。
	register("POST /api/agent/fs/mkdir", h.Agent.HandleWebTerminalFSMkdir, http.MethodPost)
	register("POST /api/agent/fs/rename", h.Agent.HandleWebTerminalFSRename, http.MethodPost)
	register("POST /api/agent/fs/delete", h.Agent.HandleWebTerminalFSDelete, http.MethodPost)
	// agent-as-MCP 工具面端点：真身在 user agent runtime，core 侧只做 proxy
	// 透传（handler 内 proxyIfNeeded 分流）。register 是裸 pattern 透传，方法
	// 前缀必须写进 path——同 /api/agent/memory 六端点先例（2026-10-21 教训）。
	register("POST /api/agent/ai/mcp/start", h.Agent.HandleAIMCPStart, http.MethodPost)
	register("POST /api/agent/ai/mcp/status", h.Agent.HandleAIMCPStatus, http.MethodPost)
	register("POST /api/agent/ai/mcp/approve", h.Agent.HandleAIMCPApprove, http.MethodPost)
	// 监听器 stdio MCP 面四端点(监听器批 plan Task 13,spec §5):真身在
	// user agent runtime(云端凭据住彼处,Task 12 共享处理器在彼处复用),
	// core 侧只做 proxy 透传(handler 内 proxyIfNeeded 分流)。双注册纪律:
	// 缺任一侧=404(ai_run_* 同族,2026-10-21 教训)。
	register("POST /api/agent/listeners/mcp/create", h.Agent.HandleListenerMCPCreate, http.MethodPost)
	register("POST /api/agent/listeners/mcp/list", h.Agent.HandleListenerMCPList, http.MethodPost)
	register("POST /api/agent/listeners/mcp/update", h.Agent.HandleListenerMCPUpdate, http.MethodPost)
	register("POST /api/agent/listeners/mcp/delete", h.Agent.HandleListenerMCPDelete, http.MethodPost)
	// 聊天图片链路（spec 2026-11-05-chat-image-pipeline §3.4）：网页发图上传
	// 与网页显示取图（loopback+Origin 守卫在 handler 内,transfers D13 同源）。
	register("/api/agent/ai/attachment/upload", h.Agent.HandleAttachmentUpload, http.MethodPost)
	register("/api/agent/ai/attachment", h.Agent.HandleAttachmentGet, http.MethodGet)
	// 自有交互工具 MCP 端点(tool_ask bridge):路径含 per-run token,方法由
	// MCP Streamable HTTP 协议决定(POST 消息/GET SSE/DELETE 关会话)。
	register("/mcp/aliang/", h.Agent.HandleToolAskMCP, http.MethodPost, http.MethodGet, http.MethodDelete)
	register("/api/agent/sessions", h.Agent.HandleVibeSessions, http.MethodGet)
	register("/api/agent/runtime-sessions", h.Agent.HandleRuntimeSessions, http.MethodGet)
	// {sessionId} 路由用方法前缀模式注册（同 quick-setup combos 约定，避免 ServeMux panic）
	register("GET /api/agent/terminal/{sessionId}/scrollback", h.Agent.HandleTerminalScrollback, http.MethodGet)
	register("/api/agent/session", h.Agent.HandleVibeSession, http.MethodGet)
	register("/api/agent/scan-directories", h.Agent.HandleScanDirectories, http.MethodGet, http.MethodPost)
	// 文件访问授权（一次性预先授权 macOS 隐私目录）：核心侧透传到 user agent
	// runtime，探测必须在那里发生（grant 按可执行文件 stamp 记录，双注册教训同上）。
	register("/api/agent/file-access", h.Agent.HandleFileAccess, http.MethodGet)
	register("/api/agent/file-access/request", h.Agent.HandleFileAccessRequest, http.MethodPost)
	register("/api/agent/file-access/settings", h.Agent.HandleFileAccessSettings, http.MethodPost)
	// MCP 与技能只读报告（设备侧清单 + 内核生效态）。
	register("/api/agent/integrations", h.Agent.HandleAgentIntegrations, http.MethodGet)
	register("/api/agent/capabilities", h.Agent.HandleAgentCapabilities, http.MethodGet)
	// 统一 MCP 注册表（第一方资产，三内核消费）。{name} 用方法前缀模式注册
	// （同 quick-setup combos 约定，避免 ServeMux 双注册 panic）。
	register("/api/agent/mcp", h.Agent.HandleAliangMCPRegistry, http.MethodGet)
	register("PUT /api/agent/mcp/servers/{name}", h.Agent.HandleAliangMCPServerPut, http.MethodPut)
	register("DELETE /api/agent/mcp/servers/{name}", h.Agent.HandleAliangMCPServerDelete, http.MethodDelete)
	// agentcore 记忆 CRUD(spec §8)。双注册另一处 agentruntime server.go
	// (缺任一侧=404 老坑)。register 是裸 pattern 透传,必须方法前缀防 panic。
	register("GET /api/agent/memory", h.Memory.HandleMemoryList, http.MethodGet)
	register("DELETE /api/agent/memory", h.Memory.HandleMemoryDelete, http.MethodDelete)
	register("POST /api/agent/memory", h.Memory.HandleMemoryPost, http.MethodPost)
	register("PUT /api/agent/memory/{id}", h.Memory.HandleMemoryPut, http.MethodPut)
	register("DELETE /api/agent/memory/{id}", h.Memory.HandleMemoryDelete, http.MethodDelete)
	register("GET /api/agent/memory/projects", h.Memory.HandleMemoryProjects, http.MethodGet)
	// 记忆总开关 apply(OpenViking 批次 1 spec §5.3(b)):必须挂 AgentHandler 经
	// proxyIfNeeded 落到 runtime(capture 在 runtime);双注册另一处 agentruntime
	// server.go(缺任一侧=404)。
	register("POST /api/agent/memory/apply", h.Agent.HandleAgentMemoryApply, http.MethodPost)

	// 事件监听器本地 REST 代理(specs/005-event-listener §2/FR-4/FR-11,plan
	// Task 11):仪表盘侧栏 CRUD 直达 PhoneServer 用户面 /api/listeners*,auth
	// 由 services 层 remoteConnectionSnapshot 同源注入;POST 的 source.device_id
	// 代理层强制覆盖本机;云端不可达 → 502 listener_cloud_offline 绝不静默。
	// 鉴权同 quick-setup CRUD 家族 = handler 内 RequireDashboardSession。{id}
	// 路由用方法前缀模式注册(同 quick-setup combos 约定,避免 ServeMux 双
	// 注册 panic);注册存在性护栏见 services/agent_listener_api_test.go 的
	// TestListenerProxyRoutesWired。
	register("GET /api/listeners", services.HandleListenerList, http.MethodGet)
	register("POST /api/listeners", services.HandleListenerCreate, http.MethodPost)
	register("PATCH /api/listeners/{id}", services.HandleListenerPatch, http.MethodPatch)
	register("DELETE /api/listeners/{id}", services.HandleListenerDelete, http.MethodDelete)
	register("GET /api/listeners/{id}/events", services.HandleListenerEvents, http.MethodGet)
	register("/api/docs/tutorials", h.Tutorial.HandleGetTutorial, http.MethodGet)

	// Mesh LAN 发现(/api/mesh/*):beacon 候选只读,供仪表盘离线模式点选
	// (Task 10;候选→customer.mesh.peers 由用户手填,不做自动同步。beacon
	// 生产 Start/Stop 生命周期接线在 Task 14 收尾,未装配时空表)。
	register("/api/mesh/lan_peers", h.Mesh.HandleLANPeers, http.MethodGet)
	// mesh 状态聚合(Task 14):本机 device_id/开关现值/LAN 监听口/peers/
	// beacon 候选,仪表盘组网页数据源;只读——写路径走 /api/config/customer
	// 的 customer.mesh,不做独立 POST。
	register("/api/mesh/status", h.Mesh.HandleStatus, http.MethodGet)
	// mesh 诊断聚合(组网诊断读面批 Task 5):一次取齐四重闸判定组/roster
	// 三态/beacon 计数+候选/载体五桶/出口委托/打洞 classify+sessions(含
	// memo),全只读零活探测,AI 组网诊断面单点数据源。
	register("/api/mesh/diag", h.MeshDiag.HandleDiag, http.MethodGet)
	// 搭桥请求(NET-02 优化 A):request 是局域网面(凭据=帧签名,不走
	// dashboard session);decide/list 是 B 侧管理面(回环或 session)。
	register("/api/mesh/bridge/request", h.Mesh.HandleBridgeRequest, http.MethodPost)
	register("/api/mesh/bridge/decide", h.Mesh.HandleBridgeDecide, http.MethodPost)
	register("/api/mesh/bridge/requests", h.Mesh.HandleBridgeList, http.MethodGet)
	// C 侧发起搭桥(优化 A 第三步 b 半):管理面,approved 时自动钉扎 B。
	register("/api/mesh/bridge/apply", h.Mesh.HandleBridgeApply, http.MethodPost)
	register("/api/mesh/bridge/revoke", h.Mesh.HandleBridgeRevoke, http.MethodPost)
	// 入号流程(NET-02 §4 第三步):enroll 是局域网面(C 把 scan_code 交给 B,
	// B 用自己 session 代确认);enroll-apply 是管理面(C 本机发起入号)。
	register("/api/mesh/bridge/enroll", h.Mesh.HandleBridgeEnroll, http.MethodPost)
	register("/api/mesh/bridge/enroll-apply", h.Mesh.HandleBridgeEnrollApply, http.MethodPost)
	// mesh 身份一致性(组网诊断读面批 Task 6):四源只读比对(state/identity
	// 常驻文件/beacon 广播 self/roster 本机条目),双身份脑裂一眼可见。
	register("/api/mesh/identity", h.MeshDiag.HandleIdentity, http.MethodGet)
	// mesh STUN 显式活探测(组网诊断读面批 Task 7):POST 零体,每请求新建
	// 独立短命 socket(出厂绑物理口,绝不复用生产打洞 conn——互偷包铁律),
	// 包级 TryLock busy 不排队,预算截断单点在 punch.ClassifyWithBudget。双注册
	// 另一处 agentruntime server.go(缺任一侧=404 透传,2026-10-21 教训)。
	register("/api/mesh/stun_probe", h.MeshProbe.HandleStunProbe, http.MethodPost)

	// LLM endpoint registry 管理面(spec 2026-11-25 §11,Task 4)。core-only
	// 单注册:registry service/健康态/信号量都活在 core 进程(§12),agentruntime
	// 侧不注册(与 proxy/known-hosts 的跨进程双注册特例不同,见本文件:133 注释)。
	// {id} 路由用方法前缀模式(同 quick-setup combos 约定,防 ServeMux 双注册
	// panic);鉴权=handler 内 RequireDashboardSession(与 quick-setup CRUD 同族)。
	register("GET /api/endpoints", h.Endpoint.HandleList, http.MethodGet)
	register("POST /api/endpoints", h.Endpoint.HandleCreate, http.MethodPost)
	register("GET /api/endpoints/{id}", h.Endpoint.HandleGet, http.MethodGet)
	register("PUT /api/endpoints/{id}", h.Endpoint.HandleUpdate, http.MethodPut)
	register("DELETE /api/endpoints/{id}", h.Endpoint.HandleDelete, http.MethodDelete)
	register("POST /api/endpoints/{id}/test", h.Endpoint.HandleTest, http.MethodPost)
	register("POST /api/endpoints/{id}/fetch-models", h.Endpoint.HandleFetchModels, http.MethodPost)
	// 按裸 base_url 探测模型(新建表单自动获取;行未落库没有 id)。
	register("POST /api/endpoints/probe-models", h.Endpoint.HandleProbeModels, http.MethodPost)
	register("POST /api/endpoints/{id}/reset-health", h.Endpoint.HandleResetHealth, http.MethodPost)
	// 托盘组内互斥激活(plan 2026-11-27 Task 2):面板 radio 钉选唯一入口,
	// body {protocol,id},id 来自 tray/summary items(Task 1);语义与错误
	// 映射见 HandleEndpointActivate。精确路径注册在 ServeMux 上优先于
	// {id} 通配,method 前缀模式无双注册冲突。
	register("POST /api/endpoints/activate", h.Endpoint.HandleEndpointActivate, http.MethodPost)
	// 出口指定换绑(spec 2026-11-27 §8):事务换绑,全表至多一行=1;{id} 同族
	// 方法前缀模式(防 ServeMux 双注册 panic)。
	register("POST /api/endpoints/{id}/set-egress-kernel", h.Endpoint.HandleSetEgressKernel, http.MethodPost)
	register("/api/endpoint-groups/auto/policy", h.Endpoint.HandlePolicy, http.MethodGet, http.MethodPut)

	registerDocsRoutes(mux, catalog)
}

// StartStatsCollector starts the traffic statistics collector background task
func StartStatsCollector(h *Handlers) error {
	if h.statsCollector == nil {
		return fmt.Errorf("stats collector not initialized")
	}

	if err := h.statsCollector.Start(); err != nil {
		logger.Error(fmt.Sprintf("Failed to start stats collector: %v", err))
		return err
	}

	logger.Info("Traffic stats collector started successfully")
	return nil
}

// StopStatsCollector stops the traffic statistics collector
func StopStatsCollector(h *Handlers) {
	if h.statsCollector != nil {
		h.statsCollector.Stop()
		logger.Info("Traffic stats collector stopped")
	}
}

// StartHTTPStatsCollector starts the HTTP statistics collector background task
func StartHTTPStatsCollector(h *Handlers) error {
	if h.httpStatsCollector == nil {
		return fmt.Errorf("http stats collector not initialized")
	}

	if err := h.httpStatsCollector.Start(); err != nil {
		logger.Error(fmt.Sprintf("Failed to start http stats collector: %v", err))
		return err
	}

	logger.Info("HTTP stats collector started successfully")
	return nil
}

// StopHTTPStatsCollector stops the HTTP statistics collector
func StopHTTPStatsCollector(h *Handlers) {
	if h.httpStatsCollector != nil {
		h.httpStatsCollector.Stop()
		logger.Info("HTTP stats collector stopped")
	}
}
