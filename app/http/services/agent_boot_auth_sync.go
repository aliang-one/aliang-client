package services

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/internal/ipc"
)

// errBootNoUserAuthorization 是 EnsureRemoteConnection 在「已注册但本进程无
// 凭据」时的哨兵。boot fallback 据此触发向 core 的 auth sync 请求。
var errBootNoUserAuthorization = errors.New("user authorization is not available")

// requestCoreAuthSyncBoot 让 core 重新推一次凭据(IPC sync_agent_auth)。
//
// 背景(2026-12-03 真机,222.1):user-agent 的转发凭据是 atomic.Value 纯内存,
// 进程重启即丢;唯一补给路径是 core 在 auth sync 时 POST 56433 带
// X-Aliang-User-Authorization。而触发 auth sync 的只有 tray(companion_watchdog)
// 和登录/刷新 hook——Linux user systemd 直起 `aliang agent`、没有 tray,
// user-agent 单独重启(升级/崩溃恢复)后永远 no_user_authorization,设备
// 从平台视角离线直到有人登录。
//
// 做法:user-agent 启动 fallback 时主动 IPC 请求 core 推一次。core 侧
// handleSyncAgentAuth 幂等(同 authHeader 合并),没登录态时返回 skipped
// 不报错。IPC 不可达(core 没起/socket 不可连)静默降级——不改变原有
// boot_reconnect_fallback 的失败语义。
//
// 超时 5s:core 在回环,正常毫秒级;SyncUserAgentAfterAuthWithRetry 内部
// 自带重试窗,这里只等它的首次应答。
// coreAuthSyncSender 是 IPC 请求的抽象(生产=真 ipc.Client;测试=stub)。
type coreAuthSyncSender interface {
	Send(action string, args interface{}) (*ipc.Response, error)
	Close() error
}

// newCoreAuthSyncClient 构造生产 IPC 客户端;包级 var 供测试替换。
var newCoreAuthSyncClient = func() (coreAuthSyncSender, error) {
	c := ipc.NewClient()
	if err := c.Connect(); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *AgentService) requestCoreAuthSyncBoot() error {
	// 路径一:IPC(core 命令形态有 socket;tray 走的就是这条)。
	client, err := newCoreAuthSyncClient()
	if err == nil {
		resp, sendErr := client.Send(ipc.ActionSyncAgentAuth, ipc.SyncAgentAuthArgs{Reason: "agent_boot"})
		_ = client.Close()
		if sendErr == nil {
			if !resp.OK {
				return errors.New("core rejected sync_agent_auth: " + resp.Error)
			}
			return nil
		}
		err = sendErr
	}
	// 路径二:HTTP 回环(start 形态没有 IPC server——Linux `aliang` 无参数即
	// start,222.1 部署实证 dial /run/aliang-core.sock: no such file)。
	httpErr := requestCoreTriggerUserAgentSync()
	if httpErr != nil {
		return fmt.Errorf("ipc: %v; http: %w", err, httpErr)
	}
	return nil
}

// requestCoreTriggerUserAgentSync 调 core 管理面的 POST /api/agent/sync-user-agent。
func requestCoreTriggerUserAgentSync() error {
	ownerBase := strings.TrimRight(strings.TrimSpace(os.Getenv(SessionOwnerAddrEnv)), "/")
	if ownerBase == "" {
		ownerBase = DefaultSessionOwnerAddr()
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Post(ownerBase+"/api/agent/sync-user-agent", "application/json", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// ensureRemoteConnectionWithBootAuthSync 是 boot fallback 的连接入口:
// 先试本地凭据;no_user_authorization 则向 core 要一次再试。
func (s *AgentService) ensureRemoteConnectionWithBootAuthSync() error {
	err := s.EnsureRemoteConnection()
	if err == nil || !strings.Contains(err.Error(), "user authorization is not available") {
		return err
	}
	logger.Info("[AGENT-BOOT] boot_auth_sync requesting core to push credentials (no_user_authorization)")
	deadline := time.Now().Add(5 * time.Second)
	for attempt := 0; attempt < 3; attempt++ {
		if syncErr := s.requestCoreAuthSyncBoot(); syncErr != nil {
			logger.Warn("[AGENT-BOOT] boot_auth_sync ipc failed: " + syncErr.Error())
			return err
		}
		// core 收到请求后会 POST 56433 /api/agent/sync(异步),凭据落地有
		// 毫秒级延迟;短等后重读。
		time.Sleep(300 * time.Millisecond)
		if retry := s.EnsureRemoteConnection(); retry == nil {
			logger.Info("[AGENT-BOOT] boot_auth_sync converged")
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
	}
	return err
}
