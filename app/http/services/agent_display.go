package services

import (
	"strings"

	"aliang.one/nursorgate/app/http/models"
)

// agentVibeAssistantSummaryRunes is the one-line cap applied to assistant
// messages when surfacing a transcript for display. User prompts are kept in
// full; system/tool messages are dropped.
const agentVibeAssistantSummaryRunes = 120

// summarizeVibeTranscriptForDisplay prepares a transcript for the read-only
// activity view: user messages stay full-text, assistant messages are capped to
// a one-line summary, and system/tool messages are filtered out. It returns a
// new slice and does not mutate the input.
func summarizeVibeTranscriptForDisplay(messages []models.AgentVibeMessage, maxSummaryRunes int) []models.AgentVibeMessage {
	out := make([]models.AgentVibeMessage, 0, len(messages))
	for _, msg := range messages {
		switch msg.Role {
		case "user":
			out = append(out, msg)
		case "assistant":
			clone := msg
			clone.Content = truncateAgentText(msg.Content, maxSummaryRunes)
			out = append(out, clone)
		case "system":
			// RUN-09:agent 持久化的中断说明行(interrupted- 前缀)保留——续跑后重开
			// 仍能看到「上一回合中断」的记录(此前详情路径把全部 system 行丢弃,
			// 中断说明只能靠末尾注入,续跑一起跑就丢);其它 system/tool 行维持丢弃。
			if strings.HasPrefix(msg.ID, "interrupted-") {
				out = append(out, msg)
			}
		default:
			// tool / function: drop
		}
	}
	return out
}
