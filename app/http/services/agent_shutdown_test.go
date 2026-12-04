package services

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

// TestAgentServiceShutdownKillsManagedChild 锁死 RUN-03:agent 进程退出前
// 调 Shutdown,在途回合派生的托管子进程必须被杀,不得成为孤儿继续跑。
//
// 此前 StopLocalServer 只做 HTTP shutdown + 停 usage/keepalive,从不调
// closeAll——run 的 ctx 不被 cancel,进程组组杀就不会触发。
func TestAgentServiceShutdownKillsManagedChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX 进程组语义;Windows 由 Job Object 覆盖")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ALIANG_CACHE_DIR", t.TempDir())

	s := NewAgentService()
	// 用与生产完全相同的构造器起一个长活子进程:它带 Setpgid 与
	// Cancel(-pgid SIGKILL),就是 RUN-03 要验证的那条组杀路径。
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(runCtx, "sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	// exec.CommandContext 的 Cancel 回调由 Wait 的 goroutine 驱动:生产里 run
	// goroutine 一直在 Wait,这里必须同样起一个,否则 ctx 取消后 Cancel 不执行。
	waitDone := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(waitDone)
	}()
	childPid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(-childPid, syscall.SIGKILL)
		select {
		case <-waitDone:
		case <-time.After(3 * time.Second):
		}
	})
	if !processAlive(childPid) {
		t.Fatal("child died before shutdown; test setup is wrong")
	}

	// 把这个 ctx 登记成一个在途回合的 cancel,正是 Shutdown 要收口的东西。
	s.mu.Lock()
	s.ai.sessions["s-shutdown"] = &agentAISession{
		id:           "s-shutdown",
		cancel:       cancel,
		lastActiveAt: time.Now(),
	}
	s.mu.Unlock()

	s.Shutdown()

	// 组杀是异步送达的,给一个短窗。
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(childPid) {
		if time.Now().After(deadline) {
			t.Fatalf("managed child pid=%d still alive 5s after Shutdown; it would keep writing the workspace", childPid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// 会话与终端 map 都应被清空。
	s.mu.Lock()
	aiLeft := len(s.ai.sessions)
	s.mu.Unlock()
	if aiLeft != 0 {
		t.Fatalf("ai sessions left after Shutdown: %d", aiLeft)
	}
	// 幂等:重复调用不 panic。
	s.Shutdown()
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	// 僵尸进程在父进程 Wait 前仍占 pid,kill(0) 返回成功;用 ps 区分。
	if err == syscall.ESRCH {
		return false
	}
	out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	stat := strings.TrimSpace(string(out))
	return !strings.HasPrefix(stat, "Z")
}

// ——— T4:进程 Shutdown 的 assist 终局(审计 major:退出链不落终态/零上行/
// 不收观看扇出)—— ——

// TestShutdownEndsActiveAssistAndNotifiesViews active 会话:Shutdown 落
// device_restart 终态+杀 PTY+观看端收 assist.end+上行同帧。
func TestShutdownEndsActiveAssistAndNotifiesViews(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	sid, err := h.svc.assist.RequestAndSignal("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.assist.OnRemoteFrame(map[string]interface{}{
		"type": models.AgentEventAssistApproved, "session_id": sid,
	}); err != nil {
		t.Fatal(err)
	}
	if !assistWaitUntil(5*time.Second, func() bool { return h.fakeTerminalAlive(sid) }) {
		t.Fatal("approved must spawn the assist PTY")
	}
	probe := &assistViewProbe{}
	h.svc.assist.RegisterViewSink(sid, "view-shutdown", probe.fan)

	h.svc.Shutdown()

	if snap := h.svc.assist.Snapshot(); snap.State != "ended" || snap.EndReason != AssistEndDeviceRestart {
		t.Fatalf("shutdown must land ended/device_restart, got %+v", snap)
	}
	// 观看收摊已异步化(S5:assistOnEnded 的 notifyAndClearViews 包 safeGo,
	// 终态钩子不被卡死观看端拖住)——终帧改轮询断言;上行腿(EndAndSignal)
	// 仍同步,可直接断言。
	if !assistWaitUntil(5*time.Second, func() bool {
		_, ok := probe.endFrame()
		return ok
	}) {
		t.Fatalf("view sink must receive assist.end on shutdown, got %v", probe.frames)
	}
	if end, _ := probe.endFrame(); end["reason"] != string(AssistEndDeviceRestart) {
		t.Fatalf("assist.end reason = %v, want device_restart", end["reason"])
	}
	found := false
	for _, f := range h.upOfTypes(models.AgentEventAssistEnd) {
		if f["session_id"] == sid && f["reason"] == string(AssistEndDeviceRestart) {
			found = true
		}
	}
	if !found {
		t.Fatalf("uplink must carry assist.end(device_restart), got %v", h.upOfTypes(models.AgentEventAssistEnd))
	}
	// Shutdown 已杀 PTY(EndAndSignal 的 onEnded 联动 assistCloseTerminal);
	// waiter 放行后 exit 帧可达(幂等覆盖由 closeAll 兜)。
	h.spawner.releaseExit()
}

// TestShutdownRequestedAssistEndsWithDeviceRestart requested(未批)会话:
// Shutdown 同样落 device_restart,上行帧型 assist.end(非 cancel——设备侧
// 非客户端原因族走 assist.end 分帧规则)。
func TestShutdownRequestedAssistEndsWithDeviceRestart(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	sid, err := h.svc.assist.RequestAndSignal("")
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Shutdown()
	if snap := h.svc.assist.Snapshot(); snap.State != "ended" || snap.EndReason != AssistEndDeviceRestart {
		t.Fatalf("shutdown must end the pending session, got %+v", snap)
	}
	found := false
	for _, f := range h.upOfTypes(models.AgentEventAssistEnd) {
		if f["session_id"] == sid && f["reason"] == string(AssistEndDeviceRestart) {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending session must uplink assist.end(device_restart), got %v", h.upOfTypes(models.AgentEventAssistEnd))
	}
}

// TestShutdownIdleAssistSilentAndDrainsGhostViews idle(无会话):上行无帧
// (EndAndSignal 幂等吞)+ DrainViewsForShutdown 收幽灵观看桶;二次 Shutdown
// 幂等不 panic。
func TestShutdownIdleAssistSilentAndDrainsGhostViews(t *testing.T) {
	h := newTestAssistManagerWithFakeTerminal(t)
	probe := &assistViewProbe{}
	h.svc.assist.RegisterViewSink("ghost-sid", "view-ghost", probe.fan)

	upBefore := len(h.upSnapshot())
	h.svc.Shutdown()
	if _, ok := probe.endFrame(); !ok {
		t.Fatal("ghost view sink must receive assist.end via DrainViewsForShutdown")
	}
	for _, f := range h.upOfTypes(models.AgentEventAssistEnd) {
		if f["session_id"] == "ghost-sid" {
			t.Fatalf("idle shutdown must not uplink assist.end for a ghost session, got %v", f)
		}
	}
	if len(h.upSnapshot()) != upBefore {
		t.Fatalf("idle shutdown must not uplink any assist frames, before=%d after=%d", upBefore, len(h.upSnapshot()))
	}
	h.svc.Shutdown() // 幂等:不 panic、不重复帧
	if n := probe.count(); n > 1 {
		t.Fatalf("second shutdown must not re-notify the drained sink, got %d frames", n)
	}
}
