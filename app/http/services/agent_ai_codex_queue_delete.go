package services

// 短命 `codex app-server --stdio` 发 `thread/queue/delete` 撤回未消费的队行。
//
// 原在 agent_ai_codex_remote_recovery.go;§4.8 重启恢复(sidecar 持久化 + 重启后按
// sidecar 重挂观察器)2026-12-21 终审后整体移除——对线上 PhoneServer 是净负收益
// (hello 时 restartSettle 把上一进程的 run 强制结算为 executor_lost,重挂观察器的帧
// 全被 wrong_run 栅栏丢弃,重建会话持有的 cancel 还会拒绝后续新消息)。本文件只剩
// 撤回原语:observeRemoteTurn 经 deleteRemoteQueuedSubmissionFn 调用(45s 未消费回落 /
// 停止 / turn-max 三条路径)。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// codexAppServerOneShot 是一次短命 `codex app-server --stdio` 的最小句柄：stdin 写
// JSON-RPC 行、stdout 读应答、kill 收尾。stderr 可为 nil（真 spawn 必带，仅诊断用）。
type codexAppServerOneShot struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.Reader
	kill   func()
}

// codexAppServerOneShotSpawn 启动一次短命 app-server。projectPath 非空时设 cmd.Dir，
// 与 runCodexAppServer 同源（短命进程与长驻进程在同一个项目目录下解析 codex 配置）。
// 抽成包级变量是给测试注入 io.Pipe 假进程（不依赖真 codex 二进制，也不依赖平台
// shell）——与 agentAIRunJournalPathFn 同款缝。
var codexAppServerOneShotSpawn = spawnCodexAppServerOneShot

func spawnCodexAppServerOneShot(ctx context.Context, projectPath string) (*codexAppServerOneShot, error) {
	path, err := lookPathCLI("codex")
	if err != nil {
		return nil, fmt.Errorf("AI CLI %q was not found in PATH: %w", "codex", err)
	}
	childCtx, cancel := context.WithCancel(ctx)
	cmd := newBackgroundCommandContext(childCtx, path, "app-server", "--stdio")
	if projectPath != "" {
		cmd.Dir = projectPath
	}
	cmd.Env = agentChildProcessEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return &codexAppServerOneShot{
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		kill: func() {
			// cancel 触发 newBackgroundCommandContext 的进程组 SIGKILL（codex 可能
			// 再拉子进程）；Wait 回收僵尸并关管道。幂等由调用方（delete 内的
			// finish）保证。
			cancel()
			_ = cmd.Wait()
		},
	}, nil
}

// deleteRemoteQueuedSubmission 撤回一条尚未消费的 queue 队行（spec §4.6 停止语义 /
// §4.2 第 5 条 45s 未消费回落）。spawn 一次短命 codex app-server --stdio（cmd.Dir =
// projectPath，与 runCodexAppServer 同源；空串 = 继承当前目录），initialize
// 必须声明 experimentalApi（E9 能力门），再发 thread/queue/delete{threadId,
// queuedSubmissionId}（E12：queuedSubmissionId 是 queue/add 响应的
// queuedSubmission.id，不是 clientUserMessageId），读 result.deleted 后 Kill。
// 时限由调用方的 ctx 决定（observeRemoteTurn 传 codexRemoteDeleteTimeout 的短超时
// ctx；撤回是收口动作，必须有机会在 run ctx 取消后完成）。
//
// 返回语义：deleted=false 且 err=nil = 队行已不在（被消费了，删不到），调用方按
// 已消费继续观察；err 非 nil（找不到 codex / 超时 / JSON-RPC 错误）时 deleted 恒
// false，调用方不得据此断定「未消费」。
func deleteRemoteQueuedSubmission(ctx context.Context, projectPath, threadID, queuedSubmissionID string) (bool, error) {
	threadID = strings.TrimSpace(threadID)
	queuedSubmissionID = strings.TrimSpace(queuedSubmissionID)
	if threadID == "" || queuedSubmissionID == "" {
		return false, errors.New("thread/queue/delete requires threadId and queuedSubmissionId")
	}
	proc, err := codexAppServerOneShotSpawn(ctx, projectPath)
	if err != nil {
		return false, err
	}
	var stderrBuf strings.Builder
	var stderrWG sync.WaitGroup
	if proc.stderr != nil {
		stderrWG.Add(1)
		go func() {
			defer stderrWG.Done()
			captureAgentAIStderr(proc.stderr, &stderrBuf)
		}()
	}
	// 读 goroutine：只认两条应答——id=0 initialize 的错误、id=1 delete 的
	// result.deleted / error。任一到达即定案（Once 关 settled），之后继续排空
	// stdout 直到 kill 关管道（Wait 契约：读尽再 Wait）。
	type outcome struct {
		deleted bool
		err     error
	}
	settled := make(chan struct{})
	var settleOnce sync.Once
	var result outcome
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		sc := bufio.NewScanner(proc.stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var msg map[string]interface{}
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			switch codexAppServerResponseID(msg) {
			case "0":
				if detail, ok := codexAppServerResponseError(msg); ok {
					settleOnce.Do(func() {
						result = outcome{err: fmt.Errorf("codex app-server initialize failed: %s", detail)}
						close(settled)
					})
				}
			case "1":
				res := outcome{}
				if detail, ok := codexAppServerResponseError(msg); ok {
					res.err = fmt.Errorf("codex app-server thread/queue/delete failed: %s", detail)
				} else if body, ok := msg["result"].(map[string]interface{}); ok {
					res.deleted = remoteBoolValue(body, "deleted")
				} else {
					res.err = errors.New("codex app-server thread/queue/delete returned no result")
				}
				settleOnce.Do(func() {
					result = res
					close(settled)
				})
			}
		}
	}()
	var finishOnce sync.Once
	finish := func() {
		// 先 kill 再等读 goroutine：kill 关 stdout 才能让阻塞中的 Scan 返回。
		// stderrBuf 只能在 stderrWG.Wait 之后读（capture 在另一条 goroutine 写）。
		finishOnce.Do(func() {
			proc.kill()
			// 刻意先 Wait 再等 stderr goroutine——Wait 关闭管道读端把 reader 踢出,避免孙进程持写端时卡死;stderr 尾巴可能被截断,对本用途无关紧要。
			stderrWG.Wait()
			<-readerDone
		})
	}
	defer finish()
	send := func(payload map[string]interface{}) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		_, err = proc.stdin.Write(append(raw, '\n'))
		return err
	}
	// 三帧连发：JSON-RPC over stdio 按序处理，与 runCodexAppServer 同款（不等
	// initialize 应答就发 initialized/thread 方法）。
	if err := send(map[string]interface{}{
		"method": "initialize",
		"id":     0,
		"params": map[string]interface{}{
			"clientInfo":   map[string]interface{}{"name": "alianggate", "title": "Aliang Agent", "version": "0.1.0"},
			"capabilities": map[string]interface{}{"experimentalApi": true},
		},
	}); err != nil {
		return false, err
	}
	if err := send(map[string]interface{}{"method": "initialized", "params": map[string]interface{}{}}); err != nil {
		return false, err
	}
	if err := send(map[string]interface{}{
		"method": "thread/queue/delete",
		"id":     1,
		"params": map[string]interface{}{"threadId": threadID, "queuedSubmissionId": queuedSubmissionID},
	}); err != nil {
		return false, err
	}
	select {
	case <-settled:
	case <-ctx.Done():
		finish()
		if detail := strings.TrimSpace(stderrBuf.String()); detail != "" {
			return false, fmt.Errorf("codex app-server thread/queue/delete: %w; codex stderr: %s", ctx.Err(), truncateForCloud(detail))
		}
		return false, fmt.Errorf("codex app-server thread/queue/delete: %w", ctx.Err())
	}
	return result.deleted, result.err
}
