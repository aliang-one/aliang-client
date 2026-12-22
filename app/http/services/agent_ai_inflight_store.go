package services

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"aliang.one/nursorgate/common/logger"
)

// inflightRun 一条在途回合的持久化记录(RUN-01 崩溃路径)。
//
// 写入时机:attachRunGuard 挂载成功(run 起跑);删除时机:markDone(正常
// 完成)或 forceFinalize(判死)。agent 崩溃/被杀时记录留在盘上,下次启动
// 读入——这些 run 的执行者已经不在,必须标记中断,否则服务端侧要等
// stale 超时(10 分钟)才收敛,而 RUN-01 要求 60 秒内。
type inflightRun struct {
	SessionID string    `json:"session_id"`
	RunID     string    `json:"run_id"`
	RunSeq    int       `json:"run_seq"`
	StartedAt time.Time `json:"started_at"`
}

const inflightRunsFilename = "inflight_runs.json"

// inflightInterruptedReason 上报帧与会话详情系统消息共用的人话原因。
const inflightInterruptedReason = "Agent restarted mid-run; the in-flight turn can no longer continue"

// interruptedReasonWithCount 连续中断 ≥2 次时把次数写进原因(RUN-04:用户可见
// 原因和中断次数);首次中断只用基础原因。
func interruptedReasonWithCount(count int) string {
	if count <= 1 {
		return inflightInterruptedReason
	}
	return fmt.Sprintf("%s (%d consecutive interruptions)", inflightInterruptedReason, count)
}

var (
	inflightMu    sync.Mutex
	inflightRuns  = map[string]inflightRun{} // key=sessionID+"/"+runID
	inflightOnce  = new(sync.Once)           // 指针:测试可整体替换以模拟新进程,不拷贝锁
	inflightPath  string
	pendingReport []inflightRun // 启动时读入的上一进程遗留,WS 首连后上报
	// interruptedMarkers 记录「该会话上一回合已中断」的人话原因(上报成功时写入,
	// 该会话下一次起跑时清除)。仪表盘重开会话只装 journal 详情、且重启窗口里错过
	// 了终态帧——没有这个标记,用户重开只看到「!」不知道为什么(2026-12-06 真机)。
	// **落盘**:回合在用户态 agent 进程跑、标记写在它内存里,而仪表盘的详情由核心
	// 进程直接读 journal——跨进程看不见,必须经 interrupted_markers.json 传递。
	interruptedMarkers = map[string]interruptedMarker{}
)

type interruptedMarker struct {
	// Reason 空 = 当前没有「上一回合中断」说明(新回合已起跑把它停用),但链计数
	// 仍保留——同一回合链再次中断时在 Count 上继续累加。
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// Count 该会话回合链的连续中断次数(RUN-04):中断时 +1;新回合正常完成
	// (markDone)才清零;新回合起跑只停用说明、不清计数。
	Count int `json:"count"`
}

const interruptedMarkersFilename = "interrupted_markers.json"

func interruptedMarkersFilePath() (string, error) {
	statePath, err := agentStatePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(statePath), interruptedMarkersFilename), nil
}

// loadInterruptedMarkers 读盘(每次调用现读:文件极小、详情请求低频;核心进程没有
// 内存表,只能靠文件)。缺失/解析失败按空处理。
func loadInterruptedMarkers() map[string]interruptedMarker {
	out := map[string]interruptedMarker{}
	path, err := interruptedMarkersFilePath()
	if err != nil {
		return out
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// persistInterruptedMarkersLocked 原子写(tmp+rename)。调用方持 inflightMu。
func persistInterruptedMarkersLocked() {
	path, err := interruptedMarkersFilePath()
	if err != nil {
		return
	}
	data, err := json.MarshalIndent(interruptedMarkers, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func rememberInterrupted(sessionID, reason string, at time.Time) interruptedMarker {
	if sessionID == "" {
		return interruptedMarker{}
	}
	inflightMu.Lock()
	// 以盘上为准合并:标记可能由上一进程写入,本进程内存表未必完整。
	interruptedMarkers = loadInterruptedMarkers()
	next := interruptedMarkers[sessionID].Count + 1
	interruptedMarkers[sessionID] = interruptedMarker{Reason: reason, At: at, Count: next}
	persistInterruptedMarkersLocked()
	inflightMu.Unlock()
	return interruptedMarker{Reason: reason, At: at, Count: next}
}

// InterruptedMarkerFor 会话详情用:上一回合的中断原因(无则零值,false)。
// 新回合起跑后说明被停用(Reason 空)→ 视为无标记;链计数经 InterruptedChainCount 仍可读。
func InterruptedMarkerFor(sessionID string) (interruptedMarker, bool) {
	// 现读盘:核心进程没有内存表;agent 进程内存表与盘一致(写即落盘)。
	m, ok := loadInterruptedMarkers()[sessionID]
	if !ok || m.Reason == "" {
		return interruptedMarker{Count: m.Count}, false
	}
	return m, true
}

// InterruptedChainCount 会话回合链的连续中断次数(0 = 无记录)。
func InterruptedChainCount(sessionID string) int {
	return loadInterruptedMarkers()[sessionID].Count
}

// deactivateInterruptedMarker 新回合起跑:上一回合的中断说明退场,链计数保留
// (RUN-04:计数只在正常完成时清零)。
func deactivateInterruptedMarker(sessionID string) {
	inflightMu.Lock()
	interruptedMarkers = loadInterruptedMarkers()
	if m, ok := interruptedMarkers[sessionID]; ok {
		m.Reason = ""
		m.At = time.Time{}
		interruptedMarkers[sessionID] = m
	}
	persistInterruptedMarkersLocked()
	inflightMu.Unlock()
}

// resetInterruptedChain 回合正常完成:连续中断链清零(下一次中断重新从 1 数)。
func resetInterruptedChain(sessionID string) {
	inflightMu.Lock()
	interruptedMarkers = loadInterruptedMarkers()
	delete(interruptedMarkers, sessionID)
	persistInterruptedMarkersLocked()
	inflightMu.Unlock()
}

// inflightKey 一条记录的唯一键(同 session 可能多回合,runID 区分)。
// 仪表盘发起的回合没有 run_id(网页 ai.message 不带,服务端也不代发),此时
// 退化为会话级键——同一会话同一时刻只跑一个回合,不会撞键。
func inflightKey(sessionID, runID string) string {
	if runID == "" {
		return sessionID + "/"
	}
	return sessionID + "/" + runID
}

// initInflightStore 解析路径并读入上一进程遗留的在途回合(幂等)。
// 读入的记录进 pendingReport,待 WS 首次连上后上报中断。
func initInflightStore() {
	inflightOnce.Do(func() {
		if inflightPath != "" {
			return // 测试已注入路径,不覆盖
		}
		path, err := agentInflightRunsPath()
		if err != nil {
			logger.Warn(fmt.Sprintf("[ai.inflight] path_resolve_failed err=%v", err))
			return
		}
		inflightPath = path
		loaded := loadInflightRuns(path)
		if len(loaded) > 0 {
			inflightMu.Lock()
			pendingReport = loaded
			inflightMu.Unlock()
			logger.Info(fmt.Sprintf("[ai.inflight] recovered_from_previous_process count=%d", len(loaded)))
		}
	})
}

// agentInflightRunsPath 在途回合记录文件路径(与 agent_state.json 同目录)。
func agentInflightRunsPath() (string, error) {
	statePath, err := agentStatePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(statePath), inflightRunsFilename), nil
}

// loadInflightRuns 读盘。文件缺失=无遗留(空);解析失败按无遗留处理并
// 保留原文件(排障),不阻断启动。
func loadInflightRuns(path string) []inflightRun {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var runs []inflightRun
	if err := json.Unmarshal(raw, &runs); err != nil {
		logger.Warn(fmt.Sprintf("[ai.inflight] parse_failed path=%s err=%v", path, err))
		return nil
	}
	return runs
}

// addInflightRun run 起跑后登记。调用方不得持 m.mu(文件 IO 在锁外)。
func addInflightRun(run inflightRun) {
	if run.SessionID == "" {
		return
	}
	deactivateInterruptedMarker(run.SessionID) // 新回合起跑:说明退场,链计数保留(RUN-04)
	initInflightStore()
	inflightMu.Lock()
	inflightRuns[inflightKey(run.SessionID, run.RunID)] = run
	inflightMu.Unlock()
	persistInflightRuns()
}

// removeInflightRun run 终态后注销(正常完成与判死同一路径)。
func removeInflightRun(sessionID, runID string) {
	if sessionID == "" {
		return
	}
	inflightMu.Lock()
	delete(inflightRuns, inflightKey(sessionID, runID))
	inflightMu.Unlock()
	persistInflightRuns()
}

// persistInflightRuns 原子写(tmp+rename)。空表写 "[]" 而非删文件——
// 删文件会让"上一进程遗留"与"从未有过"不可区分。
func persistInflightRuns() {
	if inflightPath == "" {
		return
	}
	inflightMu.Lock()
	runs := make([]inflightRun, 0, len(inflightRuns))
	for _, r := range inflightRuns {
		runs = append(runs, r)
	}
	inflightMu.Unlock()
	data, err := json.MarshalIndent(runs, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(inflightPath), 0o700); err != nil {
		logger.Warn(fmt.Sprintf("[ai.inflight] mkdir_failed err=%v", err))
		return
	}
	tmp := inflightPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		logger.Warn(fmt.Sprintf("[ai.inflight] write_failed err=%v", err))
		return
	}
	if err := os.Rename(tmp, inflightPath); err != nil {
		logger.Warn(fmt.Sprintf("[ai.inflight] rename_failed err=%v", err))
		_ = os.Remove(tmp)
	}
}

// pendingInterruptedRuns 返回待上报快照(不移除;写成功的才由 reportInterruptedRuns
// 逐条移除,写失败的留着下次 agent.registered 重试)。
func pendingInterruptedRuns() []inflightRun {
	inflightMu.Lock()
	defer inflightMu.Unlock()
	runs := make([]inflightRun, len(pendingReport))
	copy(runs, pendingReport)
	return runs
}

// reportInterruptedRuns WS 建立后上报上一进程遗留的在途回合(RUN-01)。
// 只报一次(take 后清空),重连不重复。status=interrupted 让服务端把对应
// run 从 running 收敛(V2 run 按 run_id 对账;无 run_id 的仪表盘回合按会话
// 收敛——两者服务端都有识别分支)。
func (m *agentAIManager) reportInterruptedRuns(write agentTerminalWriter) {
	if m == nil || write == nil {
		return
	}
	// 新进程里 pendingReport 只有在 initInflightStore 读盘后才有值——WS 首连可能
	// 早于本进程第一次 addInflightRun,这里必须自己初始化(2026-12-06 真机发现:
	// 此前不初始化,重启后永远报不出遗留回合)。
	initInflightStore()
	runs := pendingInterruptedRuns()
	reported := 0
	for _, run := range runs {
		// 上报帧带链计数(RUN-04):以盘上计数 +1 预估——写成功后 rememberInterrupted
		// 从盘上累加,正常情况下同值;写失败不消耗计数(pendingReport 保留下次重试)。
		count := InterruptedChainCount(run.SessionID) + 1
		payload := map[string]interface{}{
			"type":       "ai.status",
			"session_id": run.SessionID,
			"run_id":     run.RunID,
			"run_seq":    run.RunSeq,
			"status":     "interrupted",
			"reason":     "agent_restart",
			// 网页终态气泡优先显示 e.error(人话原因),没有就落本地化兜底文案。
			"error":           interruptedReasonWithCount(count),
			"interrupt_count": count,
		}
		if err := write(payload); err != nil {
			logger.Warn(fmt.Sprintf("[ai.inflight] report_failed session=%s run=%s err=%v",
				run.SessionID, run.RunID, err))
			continue
		}
		reported++
		marker := rememberInterrupted(run.SessionID, interruptedReasonWithCount(count), time.Now())
		// RUN-09:说明行同时落 journal(role=system,id 与详情注入行同式),续跑后重开
		// 仍能看到中断记录;详情注入见到尾部同文不再重复。
		if m.coreJournal != nil {
			m.coreJournal.appendInterruptedNote(
				run.SessionID,
				"interrupted-"+strconv.FormatInt(marker.At.UnixNano(), 36),
				marker.Reason,
				marker.At.UTC().Format(time.RFC3339),
				marker.Count,
			)
		}
		// 写成功才出队并清盘上记录——否则每次重启都会把已收口的回合再「恢复」一遍。
		inflightMu.Lock()
		pendingReport = removeInflightRunFrom(pendingReport, run.SessionID, run.RunID)
		inflightMu.Unlock()
		removeInflightRun(run.SessionID, run.RunID)
	}
	if reported > 0 {
		logger.Info(fmt.Sprintf("[ai.inflight] reported_interrupted count=%d", reported))
	}
}

func removeInflightRunFrom(list []inflightRun, sessionID, runID string) []inflightRun {
	out := list[:0]
	for _, r := range list {
		if r.SessionID == sessionID && r.RunID == runID {
			continue
		}
		out = append(out, r)
	}
	return out
}
