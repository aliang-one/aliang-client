package services

// SUB-08 子 agent 工作区隔离（git worktree）：
//
// 需求验收「Git 项目中两个写任务并行修改同名文件，各自只看到自己的修改，主工作区
// 干净。用户可看出任务的工作区归属；不具备隔离能力时，界面明确告知并限制并行写入」。
//
// 设计：
//   - 子 agent 定义 frontmatter 增加 `worktree: true`（显式声明才隔离——默认共享
//     目录，保持既有行为；模型/用户可从定义名看出归属，journal start 行与
//     ai.subagent 帧带 worktree_path）。
//   - 桥在拿到并发槽后创建 `git worktree add --detach <base>/.aliang-wt/<taskID>
//     <HEAD>`（detach：子 run 的提交不进主分支，成果以 diff/报告形式回主对话，
//     由用户决定是否 cherry-pick——写任务并行不抢 HEAD）。子 run 的 ToolEnv
//     ProjectPath 指向 worktree。
//   - 收尾 defer：子 run 正常结束后保留 worktree 一段时间供用户检查/合并？——
//     否。验收口径是「各自只看到自己的修改，主工作区干净」，worktree 本身不进
//     主工作区（在 .aliang-wt/ 下，git 默认忽略），但留着会积累。收尾打印
//     `git -C <wt> diff HEAD` 摘要进报告（脱敏截断），然后 `worktree remove
//     --force`。失败/中断同样清理（成果已丢失的 diff 无从恢复，报告里说明）。
//   - 非 git 项目 / git 不可用 / worktree add 失败 → 回退共享目录 + 报告说明
//     （验收的「不具备隔离能力时明确告知」），绝不 fail-closed 卡死任务。
//
// 边界：显式拒绝跨设备（worktree 必须在主项目文件系统上）；不处理 LFS/子模块
// （worktree 不带未提交内容——这正是「主工作区干净」的另一面：子 run 看不到
// 主工作区未提交的改动，报告里说明）。

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aliang.one/nursorgate/common/logger"
)

// worktreeDirName 是主项目下的隔离工作区根。git 对未跟踪目录不做任何处理，
// 主工作区 status 干净；`.aliang-wt` 前缀清晰标示归属（验收「用户可看出归属」）。
const worktreeDirName = ".aliang-wt"

// worktreeKeepAfterRemove 保留 worktree 元数据清理的失败日志窗口，不影响主流程。
const worktreeCmdTimeout = 30 * time.Second

var taskIDWorktreeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// worktreeSanitizeTaskID 把 taskID 压成目录安全段（uuid 形态天然安全，防御
// 非常规 id）。空 id 用时间戳兜底。
func worktreeSanitizeTaskID(id string) string {
	s := taskIDWorktreeRe.ReplaceAllString(strings.TrimSpace(id), "-")
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" || s == "-" {
		s = fmt.Sprintf("t%d", time.Now().UnixNano())
	}
	return s
}

// worktreeCreate 在 projectPath（必须是 git 仓库）创建 detach worktree，
// 返回 (worktreePath, true)。任何失败返回 ("", false)——调用方回退共享目录。
func worktreeCreate(projectPath, taskID string) (string, bool) {
	if strings.TrimSpace(projectPath) == "" {
		return "", false
	}
	root := filepath.Join(projectPath, worktreeDirName)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", false
	}
	wt := filepath.Join(root, worktreeSanitizeTaskID(taskID))
	// 已存在（同 task 重派/上次清理失败）→ 先清，保证拿到干净副本。
	worktreeRemove(projectPath, wt)
	ctx, cancel := context.WithTimeout(context.Background(), worktreeCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", projectPath, "worktree", "add", "--detach", wt, "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		logger.Warn(fmt.Sprintf("subagent worktree create failed project=%s wt=%s: %v %s",
			projectPath, wt, err, truncateAgentText(string(out), 200)))
		return "", false
	}
	return wt, true
}

// worktreeDiff 返回 worktree 相对 HEAD 的变更摘要（stat 形态，不带内容——
// 脱敏红线：完整 diff 可能含密钥/大块输出）。空仓/无变更返回空串。
func worktreeDiff(projectPath, wt string) string {
	ctx, cancel := context.WithTimeout(context.Background(), worktreeCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", wt, "diff", "--stat", "HEAD")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// worktreeRemove 清理 worktree（--force：子 run 可能留未提交改动）。失败只
// 记日志——收尾不因清理失败而改变任务结果语义。
func worktreeRemove(projectPath, wt string) {
	if wt == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreeCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", projectPath, "worktree", "remove", "--force", wt)
	if out, err := cmd.CombinedOutput(); err != nil {
		logger.Warn(fmt.Sprintf("subagent worktree remove failed project=%s wt=%s: %v %s",
			projectPath, wt, err, truncateAgentText(string(out), 200)))
	}
}

// worktreeReportBlock 组装进子 run 报告尾部的隔离说明（有 worktree 时）。
func worktreeReportBlock(wt string, diffStat string) string {
	if wt == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n---\n【工作区隔离】本任务在独立 git worktree 中执行（")
	b.WriteString(wt)
	b.WriteString("），主工作区未受影响；改动未合并回主分支，需人工确认后 cherry-pick。")
	if diffStat != "" {
		b.WriteString("\n变更摘要：\n")
		b.WriteString(truncateAgentText(diffStat, 1200))
	} else {
		b.WriteString("\n（无文件变更）")
	}
	return b.String()
}

// worktreeFallbackNote 是隔离申请失败时的告知文案（验收「不具备隔离能力时
// 明确告知」）——进报告尾部与 ai.subagent summary。
func worktreeFallbackNote() string {
	return "\n\n---\n【工作区隔离不可用】本任务与主工作区共享目录（git worktree 创建失败或非 git 项目）；" +
		"并行的其他写任务可能看到本任务的中间改动。"
}
