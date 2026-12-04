package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	httpServer "aliang.one/nursorgate/app/http"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/app/http/storage"
	"aliang.one/nursorgate/app/tunnel"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/common/version"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
	"aliang.one/nursorgate/processor/geoip"
	"aliang.one/nursorgate/processor/rules"
	"aliang.one/nursorgate/processor/runtime"
	"aliang.one/nursorgate/processor/setup"
	"aliang.one/nursorgate/processor/statistic"
	tcphandler "aliang.one/nursorgate/processor/tcp"
	"github.com/spf13/cobra"

	"aliang.one/nursorgate/internal/ipc"
)

var coreCmd = &cobra.Command{
	Use:    "core",
	Short:  "Run as core daemon (system service)",
	Hidden: true, // Users don't directly invoke this
	RunE:   runCore,
}

func init() {
	rootCmd.AddCommand(coreCmd)
}

func runCore(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return runCoreWithContext(ctx)
}

func runCoreWithContext(ctx context.Context) error {
	// 取证埋点(2026-11-25 4070 定案链):core 的致命故障默认走「打 Go 栈→
	// exit(2)」,WER 抓不到任何现场;wer=crash+enableWER 让 RaiseFailFastException
	// 交 WER 落完整 dump(原生栈+堆)。抓到写坏者后可回退本行。
	debug.SetTraceback("wer")
	ensureCoreRuntimeEnvironment()
	auth.SetSessionOwnerProcess(true)
	// core 守护形态进程内标记(2026-11-27 客户案):ensureAgentAfterAuth 用它
	// 实现「core 永不 spawn user agent」的跨平台守卫——原先只靠
	// os.Geteuid()==0,Windows 上恒返回 -1,LocalSystem core 在每次登录
	// 事件后都会 spawn root 身份 agent(HOME=systemprofile),与用户会话
	// agent 抢 56433/flock 互杀。spawn agent 子进程时该标记被
	// userAgentEnv 剥离,不会外泄。
	_ = os.Setenv(services.CoreProcessEnv, "1")

	logger.Info("========================================")
	logger.Info("Starting Aliang Core Daemon")
	logger.Info("========================================")

	// 1. Ensure system-level directories exist
	if err := setup.EnsureCoreDirs(); err != nil {
		writeStartupTrace("runCoreWithContext EnsureCoreDirs failed: %v", err)
		return fmt.Errorf("failed to ensure core directories: %w", err)
	}

	// 2. Initialize IPC Server
	ipcServer := ipc.NewServer()
	registerIPCHandlers(ipcServer)

	if err := ipcServer.Start(); err != nil {
		writeStartupTrace("runCoreWithContext ipcServer.Start failed: %v", err)
		return fmt.Errorf("failed to start IPC server: %w", err)
	}

	// 3. Initialize core subsystems (without starting HTTP)
	if err := initializeCoreSubsystems(); err != nil {
		writeStartupTrace("runCoreWithContext initializeCoreSubsystems failed: %v", err)
		ipcServer.Stop()
		return fmt.Errorf("failed to initialize core subsystems: %w", err)
	}

	logger.Info("Core daemon started successfully")
	logger.Info("IPC server listening, waiting for commands...")

	// On headless platforms (Linux) there is no tray client to request the
	// dashboard over IPC, so the Core daemon brings up the HTTP dashboard itself
	// to keep the deployment self-contained. macOS/Windows rely on the tray.
	startCoreDashboardIfHeadless()

	// 平台代理自愈：56432 run service 运行态不持久化，core 重启后若无人手动
	// run/start，所有手机 AI run 会 Connection refused（10-13/10-15 两次事故）。
	// 认证就绪（CanProxy）后自动拉起一次；仅 boot 后首次就绪的边沿触发，
	// 此后用户显式 stop 不被对抗。
	go services.StartProxyWhenSessionReady(ctx, time.Second,
		auth.GetSessionAuthority().CanProxy,
		func() {
			result := services.GetSharedRunService().StartService()
			if status, ok := result["status"].(string); ok {
				logger.Info("proxy auto-started on session ready: status=" + status)
			}
		})

	// 4. Wait for shutdown signal/context cancellation
	<-ctx.Done()
	logger.Info("Received shutdown signal, stopping core daemon...")

	// 5-8 停止链整体封顶:任何一环挂死(TUN teardown、半起 dashboard 抢锁
	// 等)都不拖住进程退出——svc 路径已有 15s 二道防线,这里让前台/非服务
	// 运行态同样有界。超时响亮留痕后返回,进程退出即兜底(与强杀等价但
	// 有日志)。
	const coreStopDeadline = 10 * time.Second
	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		// Stop HTTP server if running
		httpServer.StopHttpServer()

		// Stop proxy if running
		runService := services.GetSharedRunService()
		if runService.IsRunning() {
			runService.StopService()
		}

		// Stop token refresh
		auth.StopTokenRefresh()

		// Stop IPC server
		ipcServer.Stop()
	}()
	select {
	case <-stopDone:
		logger.Info("Core daemon stopped successfully")
	case <-time.After(coreStopDeadline):
		writeStartupTrace("core stop deadline (%s) exceeded; exiting with teardown incomplete", coreStopDeadline)
		logger.Error(fmt.Sprintf("core stop deadline (%s) exceeded; exiting with teardown incomplete", coreStopDeadline))
	}
	return nil
}

func ensureCoreRuntimeEnvironment() {
	if strings.TrimSpace(os.Getenv("ALIANG_DATA_DIR")) == "" {
		_ = os.Setenv("ALIANG_DATA_DIR", setup.CoreDataDir())
	}
	if strings.TrimSpace(os.Getenv("ALIANG_CACHE_DIR")) == "" {
		_ = os.Setenv("ALIANG_CACHE_DIR", setup.CoreDataDir())
	}
	if strings.TrimSpace(os.Getenv("ALIANG_LOG_DIR")) == "" {
		_ = os.Setenv("ALIANG_LOG_DIR", setup.CoreLogDir())
	}
	if socketPath := strings.TrimSpace(setup.CoreSocketPath()); socketPath != "" && strings.TrimSpace(os.Getenv("ALIANG_SOCKET_PATH")) == "" {
		_ = os.Setenv("ALIANG_SOCKET_PATH", socketPath)
	}
}

// initializeCoreSubsystems initializes core subsystems without starting HTTP server.
func initializeCoreSubsystems() error {
	logger.Info("Initializing core subsystems...")

	// Initialize auth persistence
	if err := auth.InitializeAuthPersistence(); err != nil {
		writeStartupTrace("initializeCoreSubsystems auth init failed: %v", err)
		return fmt.Errorf("failed to initialize auth persistence: %w", err)
	}

	// Initialize software config store
	if err := storage.InitializeSoftwareConfigStore(); err != nil {
		writeStartupTrace("initializeCoreSubsystems storage init failed: %v", err)
		return fmt.Errorf("failed to initialize software config store: %w", err)
	}

	// Load configuration (honor --config when provided by CLI/service args)
	if err := ApplyStartupConfigForMode(setup.RuntimeModeDaemon, configPath); err != nil {
		writeStartupTrace("initializeCoreSubsystems ApplyStartupConfig failed: %v", err)
		return fmt.Errorf("failed to initialize config: %w", err)
	}

	// Initialize startup state
	startupState := runtime.GetStartupState()
	initialStatus := determineCoreInitialStatus()
	startupState.SetStatus(initialStatus)
	logger.Info(fmt.Sprintf("Core initial status: %s", initialStatus))

	// Initialize user (try to load persisted info - InitializeUser handles this)
	if err := InitializeUser(""); err != nil {
		writeStartupTrace("initializeCoreSubsystems InitializeUser warning: %v", err)
		logger.Warn(fmt.Sprintf("Failed to initialize user: %v (continuing anyway)", err))
	}

	// Initialize global rule engine
	if err := initializeCoreRuleEngine(); err != nil {
		writeStartupTrace("initializeCoreSubsystems initializeCoreRuleEngine warning: %v", err)
		logger.Warn(fmt.Sprintf("Failed to initialize rule engine: %v (continuing anyway)", err))
	}

	// mesh LAN 载体 + beacon 生产装配(Task 14):core 进程拥有 mesh 数据面
	// (beacon 发现候选/56432 AI 出口/TUN),装配挂在此处而非
	// NewAgentService——后者在 user agent runtime 也会构造,双装会抢
	// 56440/56441 并广播双 beacon。device_id 解析常驻身份文件,幂等。
	tunnel.StartMeshLANAssembly(services.GetSharedAgentService().CurrentDeviceID)
	// 自动组网探针接线(自动组网批次):config.MeshAutoPeerFor → beacon
	// 同账号自动表。
	tunnel.WireMeshAutoPeerProbe(services.MeshRosterEntryFor)
	// roster 同步循环接线(同 start.go:接线孤儿治理第三例)——漏接则
	// auto_peers 信任锚永不填充,恒 fail-closed。幂等,失败仅日志不阻断。
	services.StartMeshRosterSync()
	// 出口委托 peer 源启动接线(2026-11-19 0.196 登录死锁根治,见
	// WireMeshAssemblySeams 注):登录恢复要刷新→刷新要出口→出口要接线,
	// 而接线的原唯一触发点(Configure)被平台下发隧道配置驱动,四环互扣。
	// selfID 懒解析(身份常驻文件,与上方 StartMeshLANAssembly 同款纪律)。
	if m := services.GetSharedAgentService().TunnelManager(); m != nil {
		m.WireMeshAssemblySeams(services.GetSharedAgentService().CurrentDeviceID)
	}
	// SSH 入口启动恢复:customer 配置已在上方加载完成,按其期望态 reconcile
	// ——重启后自动恢复已启用入口(平台代理自愈的同款纪律:失败仅日志不
	// 阻断 boot)。与配置提交协调路径共用 services.ReconcileSSHIngressFromConfig
	// 防两处漂移;入口归 core 进程所有(配置提交与路由管线都在 core),
	// user-agent 侧不接线(拆分所有权重叠,见该函数注释与任务报告)。
	services.ReconcileSSHIngressFromConfig(config.GetGlobalConfig())
	// 统一入口绑定防漂移:56432 的绑定面随 ssh_ingress 开关变化(SPEC §5.5),
	// 启动期若代理已起来(自愈先于本行/上次绑定残留)则按当前配置校正;代理
	// 未起时本行为空操作(起口归 run service)。与提交协调路径共用同一函数
	// 防漂移。
	services.ReconcileUnifiedIngressBinding(config.GetGlobalConfig())

	logger.Info("Core subsystems initialized")
	return nil
}

func determineCoreInitialStatus() runtime.StartupStatus {
	hasLocalUserInfo, _ := auth.HasPersistedUserInfo()
	if hasLocalUserInfo {
		return runtime.READY
	}
	return runtime.UNCONFIGURED
}

func initializeCoreRuleEngine() error {
	// 持久化路由开关装载必须早于任何连接处理：从 <state>/routing.json 恢复
	// 用户上次 egress 开关；无文件 → 走既有 bootstrap 推导；失败仅 Warn 不阻断。
	if err := loadPersistedRoutingSwitches(); err != nil {
		writeStartupTrace("initializeCoreRuleEngine routing persisted load failed: %v", err)
	}

	ruleEngine := rules.GetEngine()
	if err := ruleEngine.Initialize(config.GetGlobalConfig()); err != nil {
		return fmt.Errorf("failed to initialize rule engine: %w", err)
	}
	logger.Info("Core rule engine initialized")

	// GeoIP 数据库：本地优先装载，缺失后台下载；失败由调用方按既有
	// writeStartupTrace 警告模式处理，不阻断 core 启动
	if err := geoip.GetService().EnsureLoadedAsync(); err != nil {
		return fmt.Errorf("failed to orchestrate GeoIP database: %w", err)
	}
	return nil
}

// registerIPCHandlers registers all IPC handlers for Core commands.
func registerIPCHandlers(s *ipc.Server) {
	s.Register(ipc.ActionPing, handlePing)
	s.Register(ipc.ActionStartHTTP, handleStartHTTP)
	s.Register(ipc.ActionSyncAgentAuth, handleSyncAgentAuth)
	s.Register(ipc.ActionSyncTunnelRelay, handleSyncTunnelRelay)
	s.Register(ipc.ActionStopHTTP, handleStopHTTP)
	s.Register(ipc.ActionGetStatus, handleGetStatus)
	s.Register(ipc.ActionStartProxy, handleStartProxy)
	s.Register(ipc.ActionStopProxy, handleStopProxy)
	s.Register(ipc.ActionSwitchMode, handleSwitchMode)
	s.Register(ipc.ActionShutdown, handleShutdown)
	s.Register(ipc.ActionProxyStartBlockedReason, handleProxyStartBlockedReason)
}

var (
	currentAgentRegisterAuthorizationHeader = services.CurrentAgentRegisterAuthorizationHeader
	syncUserAgentAfterAuthWithRetry         = services.SyncUserAgentAfterAuthWithRetry
)

// handleSyncTunnelRelay 收 agent 同步来的 piko 中继配置(NET-03 ③④):隧道
// 在 agent 进程,56432 代理流量的 mesh 拨号在 core 进程,piko 拨号缝跨进程
// 不共享——agent 每次 configure(含 token 续期)后推送,core 存进包级配置
// 供 ExitClient 的 piko 载体拨号。空 URL = 清除。
func handleSyncTunnelRelay(raw json.RawMessage) (interface{}, error) {
	var args ipc.SyncTunnelRelayArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("invalid sync_tunnel_relay args: %w", err)
		}
	}
	if err := tcphandler.SetMeshRelayConfig(args.PikoProxyURL, args.TunnelToken); err != nil {
		return nil, err
	}
	logger.Info(fmt.Sprintf("[MESH-SEAM] tunnel relay config synced proxy_url_set=%v", args.PikoProxyURL != ""))
	return map[string]interface{}{"status": "ok"}, nil
}

func handleSyncAgentAuth(raw json.RawMessage) (interface{}, error) {
	reason := "agent_started"
	if len(raw) > 0 {
		var args ipc.SyncAgentAuthArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("invalid sync_agent_auth args: %w", err)
		}
		if strings.TrimSpace(args.Reason) != "" {
			reason = strings.TrimSpace(args.Reason)
		}
	}
	if strings.TrimSpace(currentAgentRegisterAuthorizationHeader()) == "" {
		return map[string]interface{}{
			"status":  "skipped",
			"reason":  reason,
			"message": "no authenticated user session",
		}, nil
	}
	if err := syncUserAgentAfterAuthWithRetry(reason); err != nil {
		return nil, err
	}
	return map[string]interface{}{"status": "synced", "reason": reason}, nil
}

func handlePing(_ json.RawMessage) (interface{}, error) {
	return map[string]interface{}{
		"status":  "ok",
		"version": version.String(),
	}, nil
}

func handleStartHTTP(_ json.RawMessage) (interface{}, error) {
	logger.Info("[IPC] Starting HTTP dashboard...")

	// Check if already running
	if httpServer.IsServerRunning() {
		return map[string]interface{}{
			"port": httpServer.GetActualPort(),
			"url":  "http://127.0.0.1:" + httpServer.GetActualPort(),
		}, nil
	}

	// Start HTTP server
	if err := httpServer.StartHttpServer(); err != nil {
		return nil, fmt.Errorf("failed to start HTTP server: %w", err)
	}

	port := httpServer.GetActualPort()
	if port == "" {
		port = fmt.Sprintf("%d", config.DefaultManagementPort)
	}

	logger.Info(fmt.Sprintf("[IPC] HTTP dashboard started on port %s", port))
	return map[string]interface{}{
		"port": port,
		"url":  "http://127.0.0.1:" + port,
	}, nil
}

func handleStopHTTP(_ json.RawMessage) (interface{}, error) {
	logger.Info("[IPC] Stopping HTTP dashboard...")

	// Stop proxy first if running
	runService := services.GetSharedRunService()
	if runService.IsRunning() {
		logger.Info("[IPC] Stopping proxy before stopping HTTP...")
		runService.StopService()
	}

	// Stop HTTP server
	if err := httpServer.StopHttpServer(); err != nil {
		return nil, fmt.Errorf("failed to stop HTTP server: %w", err)
	}

	logger.Info("[IPC] HTTP dashboard stopped")
	return map[string]interface{}{
		"status": "stopped",
	}, nil
}

func handleGetStatus(_ json.RawMessage) (interface{}, error) {
	runService := services.GetSharedRunService()

	status := runService.GetStatus()
	status["http_enabled"] = httpServer.IsServerRunning()
	status["version"] = version.String()

	aiStatus := buildAIStatusPayload()
	if len(aiStatus) > 0 {
		status["ai_status"] = aiStatus
	}

	return status, nil
}

func buildAIStatusPayload() []map[string]interface{} {
	cfg := config.GetGlobalConfig()
	if cfg == nil || cfg.Customer == nil || len(cfg.Customer.AIRules) == 0 {
		return nil
	}

	aiSummary := statistic.GetDefaultAIActivityTracker().Summary()

	trafficSet := make(map[string]*statistic.AIActivityDetection, len(aiSummary.RecentProviderTraffic))
	for _, d := range aiSummary.RecentProviderTraffic {
		trafficSet[config.NormalizeAIProviderKey(d.ProviderKey)] = d
	}

	var result []map[string]interface{}
	for _, preset := range config.PresetAIRuleProviders {
		providerKey := config.NormalizeAIProviderKey(preset.Key)
		rule, exists := config.FindCustomerAIRule(cfg.Customer.AIRules, providerKey)
		if !exists || rule == nil || rule.Enble == nil || !*rule.Enble {
			continue
		}

		label := rule.Label
		if label == "" {
			label = preset.Label
		}

		detected := false
		active := false
		if d, ok := trafficSet[providerKey]; ok {
			detected = true
			active = d.Active
		}

		result = append(result, map[string]interface{}{
			"key":      providerKey,
			"label":    label,
			"enabled":  true,
			"detected": detected,
			"active":   active,
		})
	}
	return result
}

func handleStartProxy(_ json.RawMessage) (interface{}, error) {
	logger.Info("[IPC] Starting proxy...")

	runService := services.GetSharedRunService()
	result := runService.StartService()

	if status, ok := result["status"].(string); ok && status == "failed" {
		return nil, fmt.Errorf("start proxy failed: %v", result)
	}

	logger.Info("[IPC] Proxy started")
	return result, nil
}

// handleProxyStartBlockedReason reports whether the current login/session state
// blocks starting the proxy, so the tray companion can disable the Start item
// before the user clicks it — the same gate StartService enforces on click.
func handleProxyStartBlockedReason(_ json.RawMessage) (interface{}, error) {
	code, msg := services.ProxyStartBlockedReason()
	return map[string]interface{}{"code": code, "msg": msg}, nil
}

func handleStopProxy(_ json.RawMessage) (interface{}, error) {
	logger.Info("[IPC] Stopping proxy...")

	runService := services.GetSharedRunService()
	result := runService.StopService()

	logger.Info("[IPC] Proxy stopped")
	return result, nil
}

func handleSwitchMode(args json.RawMessage) (interface{}, error) {
	var switchArgs ipc.SwitchModeArgs
	if err := json.Unmarshal(args, &switchArgs); err != nil {
		return nil, fmt.Errorf("invalid switch mode args: %w", err)
	}

	logger.Info(fmt.Sprintf("[IPC] Switching mode to %s...", switchArgs.Mode))

	runService := services.GetSharedRunService()
	result := runService.SwitchMode(switchArgs.Mode)

	if status, ok := result["status"].(string); ok && status == "failed" {
		return nil, fmt.Errorf("switch mode failed: %v", result)
	}

	logger.Info(fmt.Sprintf("[IPC] Mode switched to %s", switchArgs.Mode))
	return result, nil
}

func handleShutdown(_ json.RawMessage) (interface{}, error) {
	logger.Info("[IPC] Shutdown requested, stopping all services...")

	// Stop proxy
	runService := services.GetSharedRunService()
	if runService.IsRunning() {
		runService.StopService()
	}

	// Stop HTTP server
	httpServer.StopHttpServer()

	// Stop token refresh
	auth.StopTokenRefresh()

	logger.Info("[IPC] All services stopped, exiting...")
	os.Exit(0)
	return nil, nil
}
