package services

// codex 远程回合观察器(2026-12-20「撞锁直投 + 四态路由」spec §4.2/§4.3/§4.6)。
//
// 线程被外部客户端(终端 TUI / VS Code / daemon / ChatGPT 桌面版)持有时,
// runCodexAppServer 的撞锁分支已把消息用 thread/queue/add 投进 codex 队列,
// 回合将在持有方进程里原地跑;本文件负责隔着进程把这一回合观察回来:
//
//   - 消费信号:只读查 ~/.codex/queue_1.sqlite 队行是否消失——队行消失发生在
//     消费瞬间、早于 rollout 落盘,是最早最准的信号;sqlite 打不开时退化为看
//     rollout 新 task_started。
//   - 回传:rollout tail 增量读 → 帧映射。rollout 只有 item_completed、没有逐
//     token delta,所以 ai.delta 是整条消息一帧。
//   - 收口:我们回合的 task_complete / turn_aborted;态 B/E 45s 未消费 →
//     thread/queue/delete 撤回并回落到只留 fork 的询问卡;整体 30min 上限;
//     ctx 取消按 §4.6 停止语义(未消费可撤回,已消费只能告知不可逆)。
//
// 看门狗豁免:remoteObserving 置位期间 idlePaused()/staleDeathReason() 都不判死
// (watchdog.go 两处豁免)——远程回合一个长工具就静默十几分钟,而本进程唯一的
// 活性信号是 10s 心跳,心跳按口径不刷活性。
//
// 外部依赖(sqlite 探测 / tail 读器 / queue/delete RPC)全部经包内 var 注入:单测不起
// codex 二进制、不碰 ~/.codex,用假 probe / 假 tail 驱动帧序列。
//
// §4.8 重启恢复(sidecar 持久化 + 重启后重挂观察器)已移除(2026-12-21 终审定谳:对线上
// PhoneServer 负收益——hello 时 restartSettle 把上一进程的 run 结算为 executor_lost,
// 重挂的帧全被 wrong_run 栅栏丢弃,重建会话持有的 cancel 还会拒绝后续新消息)。崩溃即丢
// 观察;队行由持有方照常消费,只是回传不到手机。撤回原语见 agent_ai_codex_queue_delete.go。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/logger"
)

// ---- 契约:前置任务提供的依赖面(本文件只声明注入点,不实现) ----

// codexQueueConsumedProbe 是队列消费探测的最小依赖面,生产实现是
// agent_ai_codex_queue.go 的 *codexQueueProbe(只读查 ~/.codex/queue_1.sqlite 的
// queued_items 行是否还在;DSN 绝不能加 immutable=1,否则读不到 WAL 里刚发生的
// 删行,spec §4.2.3/§4.2.10)。consumed 出错 = 本 tick 未知,观察器按「未消费」
// 处理、下个 tick 再查——既不能当成已消费,也不能当成未消费。
type codexQueueConsumedProbe interface {
	// consumed 报告队行是否已消失:消失 = codex 已取走消息,回合即将/正在持有方跑。
	consumed(queuedID string) (bool, error)
	// Close 释放句柄(幂等)。*codexQueueProbe 底层的 *sql.DB 按 DSN 引用计数共享,
	// 最后一个 Close 才真正关库并摘掉 codexQueueOpens 缓存项——不 Close 就把缓存项
	// 连同句柄钉住进程终生:codex 重建库文件(schema bump)后,钉住的旧句柄盯着已
	// unlink 的 inode,新队行永远查不到 → consumed() 对第一次探测就假阳性,45s 未
	// 消费回落与外来回合归属同时失效。打开方(observeRemoteTurn)用完必须 Close。
	Close() error
}

// 注入点:生产默认指向真实实现,单测替换为假 probe / 假 delete。
// deleteRemoteQueuedSubmissionFn 的签名含 projectPath:撤回 spawn 的短命 app-server
// 与 runCodexAppServer 同源设 cmd.Dir(agent_ai_codex_queue_delete.go)。
// 探测与撤回用闭包包一层、返回接口,是为了让 var 的类型是「返回接口」,测试才能
// 塞进任意假实现;tail 读器直接返回具体类型 *codexRolloutTail(agent_ai_codex_rollout.go
// 尾段),单测读 t.TempDir() 里的真 jsonl 走生产读器,不在观察器与读器之间再复制
// 一套解析。
var (
	openCodexQueueProbeFn = func() (codexQueueConsumedProbe, error) {
		// openCodexQueueProbe 对「库不存在」返回 (nil, nil):必须先拆成具体指针再
		// 装进接口,否则接口里装着 typed-nil,probe != nil 为真而句柄不可用。
		probe, err := openCodexQueueProbe(agentHome())
		if err != nil || probe == nil {
			return nil, err
		}
		return probe, nil
	}
	newCodexRolloutTailFn = func(path string, startOffset int64) (*codexRolloutTail, error) {
		return newCodexRolloutTail(path, startOffset), nil
	}
	deleteRemoteQueuedSubmissionFn = deleteRemoteQueuedSubmission
)

// 时限与周期。env 覆盖在 observeRemoteTurn 入口处经 resolveEnvDuration 解析
// (与 thread_busy.go 的 askTO 同形:每次调用读 env,单测用 t.Setenv 即可生效);
// 测试也可直接改写这几个包内 var 缩短周期。
var (
	// codexRemoteConsumeTimeout 态 B/E 的消费超时。实测消费延迟已达 17s
	// (轮询器 10s + 抖动),20s 预算不够;态 D 不设消费超时(对方回合可能很长)。
	codexRemoteConsumeTimeout = 45 * time.Second
	// codexRemoteTurnMax 整体观察上限:到期删队行并按 deleted 分叉收口。
	codexRemoteTurnMax = 30 * time.Minute
	// codexRemotePollInterval rollout tail 轮询周期。
	codexRemotePollInterval = 250 * time.Millisecond
	// codexRemoteHeartbeatInterval ai.run.progress 心跳周期,与直连路径同值。
	codexRemoteHeartbeatInterval = agentAIRunProgressInterval
	// codexRemoteDeleteTimeout 撤回队行 RPC 的单次上限:ctx 可能已取消(停止
	// 路径),撤回是收口动作,必须有机会完成。
	codexRemoteDeleteTimeout = 10 * time.Second
)

const (
	codexRemoteConsumeTimeoutEnv = "ALIANG_AI_CODEX_REMOTE_CONSUME_TIMEOUT"
	codexRemoteTurnMaxEnv        = "ALIANG_AI_CODEX_REMOTE_TURN_MAX"
)

// ai.run.notice code(RN/网页是封闭白名单,新增 code 必须同步两端文案,spec §4.7)。
const (
	codexNoticeQueuedRemote           = "codex_queued_remote"
	codexNoticeQueuedBehindTurn       = "codex_queued_behind_turn"
	codexNoticeQueuedUnconsumed       = "codex_queued_unconsumed"
	codexNoticeRemoteTurnIrreversible = "codex_remote_turn_irreversible"
)

// ai.error 的 error_code(agentAIErrorPayload 据此附在帧上)。
const (
	codexErrRemoteTurnFailed = "codex_remote_turn_failed"
	codexErrQueuedTimeout    = "codex_queued_timeout"
)

// agentAICodexRemoteError 远程回合的终态错误,带稳定 error_code(先例:
// agentAICodexThreadBusyError → "codex_thread_busy")。
type agentAICodexRemoteError struct {
	code string
	msg  string
}

func (e *agentAICodexRemoteError) Error() string     { return e.msg }
func (e *agentAICodexRemoteError) ErrorCode() string { return e.code }

// emitRemoteObserveNotice 发 ai.run.notice(payload 形状同 thread_busy.go 的
// fork_fallback_fresh / run_state.go 的 resume_missing:信息性帧,回合照常)。
func (m *agentAIManager) emitRemoteObserveNotice(writeJSON agentTerminalWriter, run *agentAIRun, code, detail string) {
	if writeJSON == nil {
		return
	}
	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventAIRunNotice,
		"session_id": run.sessionID,
		"message_id": agentAssistantMessageID(run.messageID),
		"code":       code,
		"detail":     detail,
	})
}

// remoteObserveTerminalPayload 把「我们的回合」的终结事件映射成终态帧(spec §4.2.6 帧表):
// task_complete 带 error → ai.error{codex_remote_turn_failed};task_complete 正常 → ai.done
// (带 source_session_id+codex_thread_id=原线程,无 forked_from);turn_aborted → ai.status
// interrupted(不带 message_id,与观察器自身的 emitInterrupted、直连 cancel 收口同形)。
// observeRemoteTurn.handleEvent 据此构造终态帧。非终结种类返回 nil。
func remoteObserveTerminalPayload(sessionID, messageID, threadID string, ev codexRolloutEvent) map[string]interface{} {
	switch ev.Kind {
	case codexRolloutKindTurnAborted:
		return map[string]interface{}{
			"type":       models.AgentEventAIStatus,
			"session_id": sessionID,
			"status":     "interrupted",
		}
	case codexRolloutKindTaskComplete:
		if ev.Error != "" {
			// 评审实证:带 error 的 task_complete 的 last_agent_message 为 null,
			// 裸 ai.done 会把失败显示成「成功但无正文」。
			return agentAIErrorPayload(sessionID, messageID, &agentAICodexRemoteError{code: codexErrRemoteTurnFailed, msg: ev.Error})
		}
		// 无 forked_from:线程没换,服务端绑定不动(source_session_id =
		// 原线程,PhoneServer sourceIds.ts 读的是它)。
		return map[string]interface{}{
			"type":              models.AgentEventAIDone,
			"session_id":        sessionID,
			"message_id":        agentAssistantMessageID(messageID),
			"codex_thread_id":   threadID,
			"source_session_id": threadID,
			"native_goal":       nil,
		}
	}
	return nil
}

// observeRemoteTurn 驱动层入口(run_state.go 收到 agentAIRunQueuedRemote 后调用,
// 不进 handleAgentAICodexThreadBusy——那是兜底)。run 上必须已有:resumeSessionID
// = 原线程、remoteQueuedID = queue/add 响应的 queuedSubmission.id、
// remoteRolloutPath / remoteRolloutOffset = 撞锁时定位的 rollout 与当时的文件字节
// size(tail 从这里之后起读)、remoteBehindTurn = 撞锁时对方回合是否在跑。
// 阻塞到终态帧发出为止。
func (m *agentAIManager) observeRemoteTurn(ctx context.Context, run *agentAIRun, writeJSON agentTerminalWriter) {
	threadID := strings.TrimSpace(run.resumeSessionID)
	queuedID := strings.TrimSpace(run.remoteQueuedID)
	started := time.Now()
	consumeTimeout := resolveEnvDuration(codexRemoteConsumeTimeoutEnv, codexRemoteConsumeTimeout)
	turnMax := resolveEnvDuration(codexRemoteTurnMaxEnv, codexRemoteTurnMax)
	// 周期在入口快照成局部值:心跳 goroutine 只读快照,不碰包内 var(单测会在
	// Cleanup 里改回这些 var,goroutine 晚一步读就是数据竞争)。
	pollEvery, heartbeatEvery := codexRemotePollInterval, codexRemoteHeartbeatInterval
	log := func(msg string) {
		logger.Info(fmt.Sprintf("ai.codex.remote-observe: session=%s runSeq=%d thread=%s queued=%s elapsed=%s %s",
			run.sessionID, run.runSeq, threadID, queuedID, time.Since(started).Round(time.Millisecond), msg))
	}

	// 1. 看门狗豁免(spec §4.2.9):两处判死都看这个标志。activity 按回合新建,
	//    这里 defer 清零即可,clearRunning 无需改。
	// endExemption 也给回落 fork 询问的出口显式调用(Task 4 评审 I1):fork 二趟是
	// 跑在同一 activity、同一条看门狗下的本地 runCodexAppServer 回合,豁免留到那时
	// 它的 idle/no_progress/hard_ceiling 与 L3 stalled 整体失效。不需要额外 bump():
	// askAgentAIThreadBusyFork 的 defer setAwaitingApproval(false) 在 runCodexAppServer
	// 之前已刷过 lastActivityAt(setAwaitingApproval 尾部 a.bump()),idleFor() 从交接点起算。
	endExemption := func() {
		if run.activity != nil {
			run.activity.remoteObserving.Store(false)
		}
	}
	if run.activity != nil {
		run.activity.remoteObserving.Store(true)
	}
	defer endExemption()

	// 观察状态。
	var (
		consumed          = false                // 队行已消失(probe 或 rollout 任一给出)
		ourTurnID         = ""                   // 我们的回合 turn_id;""=尚未开始
		awaitingOtherTurn = run.remoteBehindTurn // 等当前对方回合的终结事件(态 D)
		assistantOut      strings.Builder        // 回传的 assistant 正文(收口时入 history)
	)

	// 终态出口统一收口:先停心跳再发终态帧。心跳先停是为了不让 ticker 在函数
	// 返回后还多跑一个周期(emitter 另有终态闸,双保险)。
	progressStop := make(chan struct{})
	var stopOnce sync.Once
	stopHeartbeat := func() { stopOnce.Do(func() { close(progressStop) }) }
	defer stopHeartbeat()
	finish := func(payload map[string]interface{}) {
		stopHeartbeat()
		_ = writeJSON(payload)
	}
	emitInterrupted := func() {
		// 与直连 cancel 收口同形(proto.go:1333-1337)。
		finish(map[string]interface{}{
			"type":       models.AgentEventAIStatus,
			"session_id": run.sessionID,
			"status":     "interrupted",
		})
	}

	// 2. ai.run.started:撞锁路径在 thread/resume 就退出了,直连路径的
	//    emitRunStarted(turn/start 之后)从未执行,这里补发——PhoneServer 据此把
	//    run 置 running,§4.3 的 RUN-10 分层(第 2 条起手机消息被服务端队列
	//    拦截)依赖它。payload 照抄 proto.go emitRunStarted。
	_ = writeJSON(map[string]interface{}{
		"type":         models.AgentEventAIRunStarted,
		"session_id":   run.sessionID,
		"message_id":   agentAssistantMessageID(run.messageID),
		"provider":     "codex",
		"mode":         run.mode,
		"project_path": run.projectPath,
		"state":        "running",
	})
	noticeCode, noticeDetail := codexNoticeQueuedRemote,
		"原 Codex 会话正在其他客户端中打开，消息已排入该会话队列，回合将在原客户端执行并回传到这里；模型与推理强度沿用原会话设置，审批需在原客户端处理。"
	if run.remoteBehindTurn {
		noticeCode, noticeDetail = codexNoticeQueuedBehindTurn,
			"原 Codex 会话正有一个回合在运行，消息已排队，将在该回合结束后自动执行；期间后续消息会依次排队。"
	}
	m.emitRemoteObserveNotice(writeJSON, run, noticeCode, noticeDetail)

	// 3. 10s 心跳全程开,与 rollout 事件解耦(照抄 proto.go:856-874):远程回合
	//    一个长工具就静默十几分钟,PhoneServer aiStaleRunTimeoutMs 默认 10min、
	//    网页 90s,没有心跳外部回合会被判死。
	go func() {
		ticker := time.NewTicker(heartbeatEvery)
		defer ticker.Stop()
		for {
			select {
			case <-progressStop:
				return
			case <-ticker.C:
				_ = writeJSON(map[string]interface{}{
					"type":              models.AgentEventAIRunProgress,
					"session_id":        run.sessionID,
					"message_id":        agentAssistantMessageID(run.messageID),
					"git_changed_count": countGitChanged(run.projectPath),
				})
			}
		}
	}()

	// 撤回队行。ctx 可能已取消(停止路径),用脱离取消的短超时 ctx。
	deleteQueued := func() bool {
		deleteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), codexRemoteDeleteTimeout)
		defer cancel()
		deleted, err := deleteRemoteQueuedSubmissionFn(deleteCtx, run.projectPath, threadID, queuedID)
		if err != nil {
			logger.Warn(fmt.Sprintf("ai.codex.remote-observe: session=%s queue delete failed thread=%s queued=%s error=%v",
				run.sessionID, threadID, queuedID, err))
		}
		log(fmt.Sprintf("queue_delete deleted=%v", deleted))
		return deleted
	}
	// onStop 是 §4.6 停止语义:未消费 → 撤回,撤回成功 = 消息不会执行;撤回时
	// 发现已被取走 / 本就已完成消费 → 无法跨进程中断对方回合,只能告知不可逆。
	onStop := func() {
		if !consumed && deleteQueued() {
			emitInterrupted()
			return
		}
		m.emitRemoteObserveNotice(writeJSON, run, codexNoticeRemoteTurnIrreversible,
			"消息已被原 Codex 会话取走开始执行，无法撤回或中断；回答不会回传到手机，请到原客户端查看。")
		emitInterrupted()
	}

	// 依赖面:探测失败只降级(probe=nil → 看 rollout 新 task_started),tail
	// 失败则无法回传——撤回后诚实落终态,绝不静默挂死(硬性原则:所有异常必须
	// 有状态返回)。
	probe, err := openCodexQueueProbeFn()
	if err != nil {
		probe = nil
		logger.Warn(fmt.Sprintf("ai.codex.remote-observe: session=%s queue probe unavailable, falling back to rollout task_started: %v", run.sessionID, err))
	}
	// 句柄随观察器收口释放(终审 Fix B,MAJOR):*sql.DB 按 DSN 引用计数共享,归零才关库
	// 摘缓存项——不 Close 就钉住进程终生,codex 重建库后探测对新队行恒答「已消费」。
	// probe 此后不再被改写,闭包直接捕获。Close 失败只 Warn:观察已经收口,句柄泄漏
	// 不影响已发出的终态。
	if probe != nil {
		defer func() {
			if closeErr := probe.Close(); closeErr != nil {
				logger.Warn(fmt.Sprintf("ai.codex.remote-observe: session=%s queue probe close failed: %v", run.sessionID, closeErr))
			}
		}()
	}
	// probeConsumed 把「本 tick 查询出错」折成 false:consumed() 的错误语义是
	// 「未知」,对观察器而言未知与未消费同样意味着「继续等、下 tick 再查」。
	probeConsumed := func() bool {
		if probe == nil {
			return false
		}
		got, err := probe.consumed(queuedID)
		if err != nil {
			logger.Warn(fmt.Sprintf("ai.codex.remote-observe: session=%s queue probe query failed queued=%s: %v", run.sessionID, queuedID, err))
			return false
		}
		return got
	}
	tail, err := newCodexRolloutTailFn(run.remoteRolloutPath, run.remoteRolloutOffset)
	if err != nil || tail == nil {
		deleted := deleteQueued()
		msg := "远程回合无法观察：原 Codex 会话的记录文件不可读"
		if deleted {
			msg += "；排队消息已撤回，请重新打开原会话后重发"
		} else {
			msg += "；消息已被原客户端取走执行，请到原 Codex 客户端查看回答"
		}
		finish(agentAIErrorPayload(run.sessionID, run.messageID, &agentAICodexRemoteError{code: codexErrRemoteTurnFailed, msg: msg}))
		return
	}
	if probeConsumed() {
		// 观察起点晚于消费:队行已不在,直接进已消费阶段。
		consumed = true
		log("consumed source=probe_initial")
	}

	// handleEvent 按 §4.2.6 帧映射处理一条事件;返回非 nil = 本回合终态帧。
	// 事件种类与字段是 tail 读器(agent_ai_codex_rollout.go)的 codexRolloutEvent /
	// codexRolloutKind*:assistant / reasoning 已在读器侧只取 response_item 来源
	// (event_msg item_completed 的 AgentMessage/Reasoning 双写被抑制)。
	handleEvent := func(ev codexRolloutEvent) map[string]interface{} {
		switch ev.Kind {
		case codexRolloutKindTaskStarted:
			if ourTurnID != "" {
				// 我们的回合已在跑:后续 task_started 是子 agent(独立 turn_id)
				// 或紧随的下一回合,与我们无关。
				return nil
			}
			if awaitingOtherTurn {
				// 对方回合尚未终结:这个 task_started 属于对方(子 agent / 连发),
				// 继续等对方的终结事件(spec §4.2.4)。
				return nil
			}
			if !consumed && probe != nil {
				// 队行仍在却有回合开跑:再探一次排除 WAL 读延迟;仍在 → 是对方
				// 客户端同时发的消息排在我们前面,不是我们的回合,等它终结。
				if !probeConsumed() {
					awaitingOtherTurn = true
					// 操作员诊断:为什么队行还在却看到回合开跑、且这段回合的输出
					// 不会回传手机(是别人的)。也给测试一个「foreign 已分类」的确定信号。
					log(fmt.Sprintf("turn_started turn=%s attributed=other (queue row still present)", ev.TurnID))
					return nil
				}
				consumed = true
			}
			// 队行已消失后观察到的第一个 task_started 就是我们的回合
			// (spec §4.2.7;probe 不可用时 task_started 本身就是消费证据)。
			ourTurnID = ev.TurnID
			consumed = true
			log(fmt.Sprintf("turn_started turn=%s", ev.TurnID))
			return nil
		case codexRolloutKindTaskComplete, codexRolloutKindTurnAborted:
			if ourTurnID == "" {
				// 对方回合终结:解除「等对方」基线,下一个 task_started 才是我们的。
				awaitingOtherTurn = false
				return nil
			}
			if ev.TurnID != ourTurnID {
				return nil
			}
			switch {
			case ev.Kind == codexRolloutKindTurnAborted:
				// 用户在原客户端按 Esc:与直连 cancel 收口同形。
				log(fmt.Sprintf("turn_aborted turn=%s", ev.TurnID))
			case ev.Error != "":
				log(fmt.Sprintf("turn_failed turn=%s error=%s", ev.TurnID, ev.Error))
			default:
				log(fmt.Sprintf("turn_complete turn=%s", ev.TurnID))
				m.appendAssistantHistory(run.sessionID, run.runSeq, run.messageID, assistantOut.String())
			}
			// 帧形状由 remoteObserveTerminalPayload 统一构造。
			return remoteObserveTerminalPayload(run.sessionID, run.messageID, threadID, ev)
		case codexRolloutKindAssistantMessage:
			if ourTurnID == "" || strings.TrimSpace(ev.Text) == "" {
				// 对方回合的正文不回传:帧按本回合 message_id 归属,串了就是把
				// 别人的回答记到我们头上。
				return nil
			}
			// 直连路径同款(stream.go emitAIDelta):channel=assistant、整条一帧。
			emitAIDelta(ev.Text, *run, "assistant", writeJSON, nil, func(text string) { assistantOut.WriteString(text) })
			return nil
		case codexRolloutKindReasoning:
			if ourTurnID == "" || strings.TrimSpace(ev.Text) == "" {
				return nil
			}
			run.activity.bump()
			_ = writeJSON(map[string]interface{}{
				"type":       models.AgentEventAIThinking,
				"session_id": run.sessionID,
				"message_id": agentAssistantMessageID(run.messageID),
				"delta":      ev.Text,
			})
			return nil
		case codexRolloutKindToolItem:
			if ourTurnID == "" {
				return nil
			}
			// 工具明细回传是 P2;这里只发一帧 ai.run.progress 心跳,让两端都
			// 看到「在干活」(payload 同 10s 心跳)。
			run.activity.bump()
			_ = writeJSON(map[string]interface{}{
				"type":              models.AgentEventAIRunProgress,
				"session_id":        run.sessionID,
				"message_id":        agentAssistantMessageID(run.messageID),
				"git_changed_count": countGitChanged(run.projectPath),
			})
			return nil
		}
		return nil
	}

	// 4. 主循环。态 D 不设消费超时:consumeC 为 nil channel 永远阻塞。
	pollTicker := time.NewTicker(pollEvery)
	defer pollTicker.Stop()
	var consumeC <-chan time.Time
	if !run.remoteBehindTurn {
		consumeTimer := time.NewTimer(consumeTimeout)
		defer consumeTimer.Stop()
		consumeC = consumeTimer.C
	}
	turnMaxTimer := time.NewTimer(turnMax)
	defer turnMaxTimer.Stop()

	for {
		select {
		case <-ctx.Done():
			log(fmt.Sprintf("stopped consumed=%v ourTurn=%s", consumed, ourTurnID))
			onStop()
			return
		case <-turnMaxTimer.C:
			// 观察上限(spec §4.2.8):到期删队行,按 deleted 分叉——true = 队行还在
			// (从未消费,消息已撤回);false = 已被取走(对方回合或我们的回合仍在跑)。
			deleted := deleteQueued()
			msg := fmt.Sprintf("远程回合超过观察上限（%s）仍在原 Codex 客户端运行，已停止回传；请到原客户端查看结果", turnMax)
			if deleted {
				msg = "原会话回合仍未结束，消息已撤回，请稍后重发"
			}
			log(fmt.Sprintf("turn_max deleted=%v", deleted))
			finish(agentAIErrorPayload(run.sessionID, run.messageID, &agentAICodexRemoteError{code: codexErrQueuedTimeout, msg: msg}))
			return
		case <-consumeC:
			if consumed {
				// 边界上刚好被取走(probe 先一步看见):timer 只触发一次,跳过即可。
				continue
			}
			// 消费超时(spec §4.2.5):先读 deleted 再决定——删成功 = 未执行;
			// false = 已被消费(评审指出的删行竞态),继续观察。
			if deleted := deleteQueued(); deleted {
				log("unconsumed_timeout")
				m.emitRemoteObserveNotice(writeJSON, run, codexNoticeQueuedUnconsumed,
					"原 Codex 会话在 45 秒内没有取走排队消息（可能被 ChatGPT 桌面版持有，或原客户端已关闭），消息已撤回。")
				// 兜底询问卡(§4.4):直接调,不经 handle 入口的 threadBusyHandled
				// 钉子。fork 二趟有自己的心跳,先停掉观察期的;豁免也先撤。
				stopHeartbeat()
				endExemption() // 必须在 resolve 之前(I1)
				m.resolveAgentAICodexThreadBusy(ctx, run, writeJSON, threadID)
				if ctx.Err() != nil {
					// 询问期间被停:询问侧已发 tool_ask.cancel,这里补终态
					// (emitter 终态闸保证 fork 二趟已收口时不会双发)。
					emitInterrupted()
				}
				return
			}
			consumed = true
			log("consumed source=delete_race")
		case <-pollTicker.C:
			if !consumed && probeConsumed() {
				consumed = true
				log("consumed source=probe")
			}
			events, err := tail.poll()
			if err != nil {
				// 单次读失败不致命(文件可能正在被 codex 追加/轮转),下个周期再读。
				logger.Warn(fmt.Sprintf("ai.codex.remote-observe: session=%s rollout poll failed path=%s error=%v", run.sessionID, run.remoteRolloutPath, err))
				continue
			}
			for _, ev := range events {
				if terminal := handleEvent(ev); terminal != nil {
					finish(terminal)
					return
				}
			}
		}
	}
}
