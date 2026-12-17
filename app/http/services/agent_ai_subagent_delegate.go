package services

// SUB-09 跨内核委派（方向 A，设计见 specs/2026-12-16-sub09-cross-kernel-delegate-design.md）：
// agentcore 子 agent 可声明 kernel: codex —— 桥 Execute 时 spawn 一个一次性
// `codex app-server --stdio` 子进程跑单 turn，结果作为 tool result 回主对话。
//
// 与主 run 的 codex 路径（runCodexAppServer）刻意分层：委派是「子 run 的子进程」，
// 不建会话、不绑定、不进 PhoneServer 会话账、无 steer/goal —— 只要
// spawn → thread/start → turn/start → 收集 agentMessage + turn/completed。
// 审批是唯一的跨界回调：委派 run 复用 handleCodexAppServerRequest 同源策略链，
// writeJSON 传父回合的 writer —— 审批卡落在父会话（验收「父会话可处理该子任务
// 的审批」），策略门按父 run 的 approvalMode 生效（验收「权限不因委派而扩大」）。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"aliang.one/nursorgate/common/logger"
)

const (
	codexDelegateRequestTimeout = 10 * time.Second
	codexDelegateStartID        = 1
	codexDelegateTurnID         = 2
)

// codexDelegateRun 跑一个单 turn 的 codex 委派，返回最终 assistant 文本。
// run 是父回合（审批/策略/projectPath 语义全部沿用父）；task 是移交的活；
// writeJSON 是父回合的 writer（审批卡经它落父会话）。progress 在工具活动/
// 阶段变化时回调（panel 的 progress 帧喂点）。
func (b *agentCoreSubagentBridge) codexDelegateRun(
	ctx context.Context,
	run agentAIRun,
	task string,
	writeJSON agentTerminalWriter,
	progress func(string),
) (string, error) {
	if strings.TrimSpace(task) == "" {
		return "", errors.New("delegate task is empty")
	}
	path, err := lookPathCLI("codex")
	if err != nil {
		return "", fmt.Errorf("codex CLI not found: %w", err)
	}
	cmd := newBackgroundCommandContext(ctx, path, "app-server", "--stdio")
	cmd.Dir = run.projectPath
	cmd.Env = agentChildProcessEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	var waitOnce sync.Once
	cmdErr := error(nil)
	wait := func() error {
		waitOnce.Do(func() { cmdErr = cmd.Wait() })
		return cmdErr
	}
	// 子进程生命周期严格挂父 ctx（ctx cancel → 等待返回；caller defer 收口）。
	go func() { _ = wait() }()

	send := func(payload map[string]interface{}) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		_, werr := stdin.Write(append(raw, '\n'))
		return werr
	}

	failed := func(err error) (string, error) {
		_ = stdin.Close()
		_ = wait()
		return "", err
	}

	// initialize 与主 run 的 codex 路径同形（2026-12-17 真机：缺 clientInfo
	// 被新版 codex app-server 拒——"Invalid request: missing field clientInfo"；
	// id 用 0 与 thread/start 的 1 不撞）。
	_ = send(map[string]interface{}{
		"method": "initialize",
		"id":     0,
		"params": map[string]interface{}{
			"clientInfo": map[string]interface{}{
				"name":    "alianggate",
				"title":   "Aliang Agent",
				"version": "0.1.0",
			},
			"capabilities": nil,
		},
	})
	_ = send(map[string]interface{}{"method": "initialized", "params": map[string]interface{}{}})
	_ = send(map[string]interface{}{
		"method": "thread/start", "id": codexDelegateStartID,
		"params": map[string]interface{}{
			"cwd":               run.projectPath,
			"approvalPolicy":    "on-request",
			"approvalsReviewer": "user",
			"sandbox":           codexSandboxMode(run.readOnly),
		},
	})
	// turn/start 必须等 thread/start 的响应拿到 threadId 再发（2026-12-17 真机：
	// 与 thread/start 同批发送撞 "missing field threadId"——主 run 路径的
	// bindThread 同样在响应处理里）。threadId 在扫描循环的 id==1 响应里解析。
	var outMu sync.Mutex
	var final strings.Builder
	threadID := ""
	turnSent := false
	completed := false
	turnStatus := ""
	var turnErr string

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return failed(ctx.Err())
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg map[string]interface{}
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if method := remoteString(msg, "method"); method != "" {
			if id, hasID := msg["id"]; hasID && hasCodexApprovalID(id) {
				params, _ := msg["params"].(map[string]interface{})
				result, errorCode, err := b.approvalHandler(ctx, run, writeJSON, method, params, nil)
				if err != nil {
					if errorCode == 0 {
						errorCode = -32000
					}
					_ = send(map[string]interface{}{"id": id, "error": map[string]interface{}{"code": errorCode, "message": err.Error()}})
				} else {
					_ = send(map[string]interface{}{"id": id, "result": result})
				}
				continue
			}
		}
		if idF := fmt.Sprint(msg["id"]); idF == "0" || idF == fmt.Sprint(codexDelegateTurnID) || idF == fmt.Sprint(codexDelegateStartID) {
			if errObj, ok := msg["error"].(map[string]interface{}); ok {
				return failed(errors.New("codex app-server: " + firstNonEmpty(remoteString(errObj, "message"), "error")))
			}
			if idF == fmt.Sprint(codexDelegateStartID) && !turnSent {
				if result, ok := msg["result"].(map[string]interface{}); ok {
					if thread, ok := result["thread"].(map[string]interface{}); ok {
						threadID = remoteString(thread, "id")
					}
				}
				if threadID == "" {
					return failed(errors.New("codex app-server: thread/start response missing thread id"))
				}
				turnSent = true
				_ = send(map[string]interface{}{
					"method": "turn/start", "id": codexDelegateTurnID,
					"params": map[string]interface{}{
						"threadId":            threadID,
						"clientUserMessageId": run.messageID + "-delegate",
						"input":               []map[string]interface{}{{"type": "text", "text": task}},
						"approvalPolicy":      "on-request",
						"approvalsReviewer":   "user",
					},
				})
			}
			continue
		}
		params, _ := msg["params"].(map[string]interface{})
		switch remoteString(msg, "method") {
		case "item/agentMessage/delta":
			if delta := remoteString(params, "delta"); strings.TrimSpace(delta) != "" {
				outMu.Lock()
				final.WriteString(delta)
				outMu.Unlock()
			}
		case "item/started", "item/completed":
			if progress != nil {
				if _, item, ok := codexDelegateItemBrief(msg); ok {
					progress(item)
				}
			}
		case "turn/completed":
			turnStatus, turnErr = codexTurnResult(params)
			completed = true
			goto done
		case "error":
			turnErr = "codex app-server error: " + firstNonEmpty(remoteString(params, "message"), "unknown error")
			goto done
		}
		continue
	done:
		break
	}
	_ = stdin.Close()
	_ = wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if turnErr != "" && turnStatus == "failed" {
		return "", errors.New(turnErr)
	}
	outMu.Lock()
	text := strings.TrimSpace(final.String())
	outMu.Unlock()
	if !completed && text == "" {
		return "", errors.New("codex delegate: app-server exited before turn completed")
	}
	return text, nil
}

// hasCodexApprovalID 判定 JSON-RPC id 是否为审批请求（initialize/thread/start/
// turn/start 用固定小 id；codex 的审批请求 id 是服务端生成的字符串形态）。
// 判定与 runCodexAppServer 同源：凡是带 id 且不是我们发出的三个请求 id 的
// method 都按请求处理——由 handleCodexAppServerRequest 内部的
// isCodexApprovalMethod 守卫兜住非审批方法。
func hasCodexApprovalID(id interface{}) bool {
	switch v := id.(type) {
	case float64:
		return v != 0 && v != codexDelegateStartID && v != codexDelegateTurnID
	case string:
		return v != "0" && v != fmt.Sprint(codexDelegateStartID) && v != fmt.Sprint(codexDelegateTurnID)
	default:
		return false
	}
}

// codexDelegateItemBrief 提取 item/started|completed 的活动摘要（工具名或
// 命令头），喂面板 progress。失败返回 false（不带 item 不刷）。
func codexDelegateItemBrief(msg map[string]interface{}) (string, string, bool) {
	params, ok := msg["params"].(map[string]interface{})
	if !ok {
		return "", "", false
	}
	item, ok := params["item"].(map[string]interface{})
	if !ok {
		return "", "", false
	}
	itemType := remoteString(item, "type")
	switch itemType {
	case "commandExecution":
		cmd := firstNonEmpty(remoteString(item, "command"), codexApprovalCommand(item))
		return itemType, truncateAgentText(cmd, 80), true
	case "fileChange":
		return itemType, truncateAgentText(remoteString(item, "path"), 80), true
	default:
		return itemType, itemType, itemType != ""
	}
}

// codexDelegateEmitProgress 把委派进度桥进面板（agentCoreSubagentMirror.progress
// 同源）：activity 喂看门狗 + progress 帧上手机。nil-safe。
func (m *agentCoreSubagentMirror) codexDelegateEmitProgress(taskID, step, tool string, uses int) {
	if m == nil {
		return
	}
	m.appendToolLine(taskID, tool, step, false, "")
	m.progress(taskID, step, tool, uses)
	logger.Info(fmt.Sprintf("codex-delegate progress task=%s step=%s", taskID, step))
}
