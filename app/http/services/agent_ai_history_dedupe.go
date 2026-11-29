package services

// 用户发言写入 session.history 的防重发去重（2026-11-30 聊天重复修复）。
//
// 缺陷原形：同一条用户发言被追加进宿主历史两份（客户端重发、断线重连重放、
// outbox 双投）。首回合 buildAgentAIPrompt 压平历史时整段喂给 CLI，agentcore
// 则每回合经 agentCoreMessages 进内核 messages——费 token 且污染上下文。
// journal 层早有 sessionID+role+messageID 幂等，但宿主内存历史此前没有任何
// 防线：重发帧换了 id（或缺 id 被现场铸造）时原样落两份。
//
// 两道闸（均要求调用方已持 m.mu）：
//  ① 精确重发：同 messageID 已在历史 → 吞。幂等语义与 journal appendMsg 对齐。
//  ② 相邻同文（仅回合追加路径启用）：历史尾部就是 user 行且内容逐字节相同
//     → 吞。回合路径有单跑守卫（session.cancel != nil 即拒新回合），相邻
//     user 行只能来自重发；吞掉无害——上一份同文仍在历史里，prompt/内核
//     照样看得到。steer 插话路径刻意不启用②：「继续」「继续」连发两针是
//     合法插话模式，按内容吞等于静默丢插话（违背「宁重复不丢失」纪律，
//     见 resolveAgentAIUserMessageID 注释的同款取舍）。
//
// 吞掉只影响历史追加，不拒回合：ai.message.received ack 与 run 照常，重复
// 帧被幂等吸收（与 journal appendMsg 行为同口径），并留 Info 轨迹供取证。

import (
	"fmt"
	"strings"

	"aliang.one/nursorgate/common/logger"
)

// appendUserHistoryLocked 回合追加路径（message → runUserMessage / TUI 回合）。
// 返回是否真的追加（false = 重复被吞）。调用方必须持有 m.mu。

func appendUserHistoryLocked(session *agentAISession, incoming agentAIMessage) bool {
	return appendHistoryDedupedLocked(session, incoming, true)
}

// appendSteerHistoryLocked 插话追加路径（ai.steer / TUI 插话）：只做 messageID
// 精确去重，不做相邻同文折叠。调用方必须持有 m.mu。

func appendSteerHistoryLocked(session *agentAISession, incoming agentAIMessage) bool {
	return appendHistoryDedupedLocked(session, incoming, false)
}

func appendHistoryDedupedLocked(session *agentAISession, incoming agentAIMessage, collapseAdjacent bool) bool {
	if session == nil {
		return false
	}
	id := strings.TrimSpace(incoming.MessageID)
	// ① 精确重发：同 messageID 已在历史。
	if id != "" {
		for i := range session.history {
			if strings.TrimSpace(session.history[i].MessageID) == id {
				logger.Info(fmt.Sprintf("ai.history: 重复用户发言吸收（同 message_id）session=%s id=%s", session.id, id))
				return false
			}
		}
	}
	// ② 相邻同文（回合路径限定，理由见文件头注释）。
	if n := len(session.history); collapseAdjacent && n > 0 {
		last := session.history[n-1]
		if strings.EqualFold(last.Role, "user") && last.Content == incoming.Content {
			logger.Info(fmt.Sprintf("ai.history: 重复用户发言吸收（相邻同文）session=%s id=%q", session.id, id))
			return false
		}
	}
	session.history = append(session.history, incoming)
	return true
}
