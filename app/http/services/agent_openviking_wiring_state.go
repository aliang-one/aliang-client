package services

// OpenViking 接线状态(批次 1 spec §5.2):尝试结果的进程内记录 + wiring_state
// 纯函数推导 + status 契约组装。
//
// 为什么状态要由纯函数「注册表现状(实时)+ 最近一次尝试结果」推导,而不是直接
// 取最近一次尝试的成败:条目被用户从 MCP 页删掉后,卡片会停在过期的绿;反过来
// 重刷 key 时的瞬时失败(credential 端点不可达)会把一条其实还好的接线翻红。
// 两头都错,所以注册表对齐与否每次实时读文件,尝试结果只决定「未对齐时是 idle
// 还是 failed」「已对齐时是否 partial」。

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/processor/config"
)

// 一次接线尝试的结果,五种(spec §5.1):
//   - ok:三处按规则处理完毕(含 claude 留给用户的提示态);
//   - partial:注册表已处理(已写或本就对齐),但 claude 条目或 codex 块未能处理;
//   - failed:准备失败 / 落盘段写注册表失败 / 托管非接管且读不到 claude 条目而
//     reg 不存在 / 清理出错(前三者没有文件被改动);
//   - byo:命中 BYO 且注册表未对齐;
//   - off:未启用,清理完成。
type openVikingAttemptResult string

const (
	openVikingResultOK      openVikingAttemptResult = "ok"
	openVikingResultPartial openVikingAttemptResult = "partial"
	openVikingResultFailed  openVikingAttemptResult = "failed"
	openVikingResultBYO     openVikingAttemptResult = "byo"
	openVikingResultOff     openVikingAttemptResult = "off"
)

// wiring_state 六态(spec §5.2 判定表)。
const (
	openVikingWiringOff     = "off"
	openVikingWiringIdle    = "idle"
	openVikingWiringOK      = "ok"
	openVikingWiringPartial = "partial"
	openVikingWiringFailed  = "failed"
	openVikingWiringBYO     = "byo"
)

// byo_surface 两个落点:注册表条目 / claude.json 条目。
const (
	openVikingBYORegistry = "registry"
	openVikingBYOClaude   = "claude"
)

// openVikingManagedBy 归属标记值(spec §5.5):OpenViking 接线写入的注册表条目带它。
const openVikingManagedBy = "openviking"

// openVikingStaleRegistryError 注册表未对齐而 last_error 为空时的固定提示
// (典型成因:接线成功后条目被从 MCP 页删除/停用/改动)。
const openVikingStaleRegistryError = "注册表条目缺失或已被改动,等待重试"

// openVikingWiringRecord 进程生命周期内最近一次接线尝试的记录。计数与时间只存
// 进程内存,重启归零,UI 文案标注「本次运行以来」。
type openVikingWiringRecord struct {
	result        openVikingAttemptResult // "" = 从未尝试
	lastAttemptAt string                  // RFC3339 UTC,空 = 未尝试
	lastOKAt      string                  // 空 = 从未成功;结果为 byo/off 时不更新
	lastError     string                  // 结果为 ok/byo/off 时清空
	byoSurface    string                  // 每次尝试从头重算:命中即置位,不命中即清空
	lastEndpoint  string                  // 目标端点:最近一次准备段成功拿到的端点
}

var (
	openVikingWiringMu  sync.Mutex
	openVikingWiringRec openVikingWiringRecord

	// openVikingAttemptSeq 全局尝试序号 S(spec §5.1 第 6 条的去重参照):每记录
	// 一次尝试结果加一。apply、自愈循环、登录唤醒各自触发的尝试共用同一个序号,
	// 循环据此知道「期间有没有别的尝试完成过」。
	openVikingAttemptSeq atomic.Uint64
)

// openVikingRecordLoad 读记录快照(值拷贝)。
func openVikingRecordLoad() openVikingWiringRecord {
	openVikingWiringMu.Lock()
	defer openVikingWiringMu.Unlock()
	return openVikingWiringRec
}

// openVikingRecordAttempt 记录一次尝试的结果并推进全局序号。byoSurface 每次
// 从头重算(调用方传本次的值,未命中传空)。byo 命中不算失败:更新 last_attempt_at、
// 清空 last_error;last_ok_at 只在结果 ok(含 claude 提示态)时更新。
func openVikingRecordAttempt(res openVikingAttemptResult, byoSurface, errMsg string, now time.Time) {
	openVikingWiringMu.Lock()
	defer openVikingWiringMu.Unlock()
	rec := openVikingWiringRec
	rec.result = res
	rec.lastAttemptAt = now.UTC().Format(time.RFC3339)
	rec.byoSurface = byoSurface
	switch res {
	case openVikingResultOK:
		rec.lastOKAt = rec.lastAttemptAt
		rec.lastError = ""
	case openVikingResultBYO, openVikingResultOff:
		rec.lastError = ""
	default:
		rec.lastError = errMsg
	}
	openVikingWiringRec = rec
	openVikingAttemptSeq.Add(1)
}

// openVikingRecordEndpoint 记下目标端点(准备段成功拿到端点时调用)。
func openVikingRecordEndpoint(endpoint string) {
	if endpoint == "" {
		return
	}
	openVikingWiringMu.Lock()
	openVikingWiringRec.lastEndpoint = endpoint
	openVikingWiringMu.Unlock()
}

// openVikingResetWiringStateForTest 测试用状态复位(spec §5.1 第 9 条):接线记录、
// 全局序号、capture 计数一并归零。包内测试禁 t.Parallel(swap 全局态)。
func openVikingResetWiringStateForTest() {
	openVikingWiringMu.Lock()
	openVikingWiringRec = openVikingWiringRecord{}
	openVikingWiringMu.Unlock()
	openVikingAttemptSeq.Store(0)
	openVikingCaptureMu.Lock()
	openVikingCaptureRec = openVikingCaptureStats{}
	openVikingCaptureMu.Unlock()
}

// ---------------------------------------------------------------------------
// 注册表条目归属(spec §5.5)
// ---------------------------------------------------------------------------

// openVikingRegistryEntryOurs 注册表条目是否本平台的(oursReg):带归属标记;或无
// 标记但 URL 等于平台默认入口 / 目标端点(存量条目——v1.1.180+ 写过的注册表没有
// 标记,按真值处理)。带别的标记值不是本平台的。URL 按 trim 后比较。
func openVikingRegistryEntryOurs(reg *aliangMCPServerEntry, targetEndpoint string) bool {
	if reg == nil {
		return false
	}
	marker := strings.TrimSpace(reg.ManagedBy)
	if marker == openVikingManagedBy {
		return true
	}
	if marker != "" {
		return false
	}
	url := strings.TrimSpace(reg.URL)
	return url == config.OpenVikingDefaultEndpoint ||
		(targetEndpoint != "" && url == strings.TrimSpace(targetEndpoint))
}

// openVikingRegistryAligned 注册表是否已对齐(spec §3):存在、启用、属于本平台、
// 且 URL 等于目标端点。
func openVikingRegistryAligned(reg *aliangMCPServerEntry, targetEndpoint string) bool {
	if reg == nil || !reg.enabled() || !openVikingRegistryEntryOurs(reg, targetEndpoint) {
		return false
	}
	return strings.TrimSpace(reg.URL) == strings.TrimSpace(targetEndpoint)
}

// ---------------------------------------------------------------------------
// wiring_state 推导
// ---------------------------------------------------------------------------

// openVikingWiringSnapshot 推导输入(spec §5.2):注册表现状每次实时读。
type openVikingWiringSnapshot struct {
	enabled       bool
	regExists     bool
	regEnabled    bool
	regOurs       bool
	regAligned    bool
	result        openVikingAttemptResult
	byoSurface    string
	lastAttemptAt string
	lastOKAt      string
	lastError     string
}

// openVikingTargetEndpoint 目标端点(spec §3):最近一次成功拿到的端点,没有则取
// 配置端点。
func openVikingTargetEndpoint(cfg *config.Config, lastEndpoint string) string {
	if ep := strings.TrimSpace(lastEndpoint); ep != "" {
		return ep
	}
	return cfg.EffectiveOpenVikingEndpoint()
}

// openVikingLoadWiringSnapshot 组装推导输入:记录取进程内存,注册表条目现读文件。
// 注册表读不出(坏文件)按「条目不存在」处理——读不出就无法证明对齐。
func openVikingLoadWiringSnapshot(home string) openVikingWiringSnapshot {
	cfg := config.GetGlobalConfig()
	rec := openVikingRecordLoad()
	snap := openVikingWiringSnapshot{
		enabled:       cfg.EffectiveOpenVikingEnabled(),
		result:        rec.result,
		byoSurface:    rec.byoSurface,
		lastAttemptAt: rec.lastAttemptAt,
		lastOKAt:      rec.lastOKAt,
		lastError:     rec.lastError,
	}
	target := openVikingTargetEndpoint(cfg, rec.lastEndpoint)
	reg, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), openVikingManagedServerName)
	if err != nil || !existed {
		return snap
	}
	snap.regExists = true
	snap.regEnabled = reg.enabled()
	snap.regOurs = openVikingRegistryEntryOurs(reg, target)
	snap.regAligned = openVikingRegistryAligned(reg, target)
	return snap
}

// deriveOpenVikingWiringState §5.2 判定表(按序,首个命中)——纯函数,可单测:
//
//	1 未启用                                   → off
//	2 byo_surface 非空且注册表未对齐              → byo
//	3 注册表未对齐:从未尝试 → idle,否则 → failed
//	4 注册表已对齐且最近一次尝试为 partial        → partial
//	5 注册表已对齐                              → ok
//
// 注册表未对齐时永远不会是 ok / partial;已对齐时即使最近一次尝试失败(例如重刷
// key 时 credential 端点不可达)状态仍是 ok,last_error 作为提示显示。
func deriveOpenVikingWiringState(s openVikingWiringSnapshot) string {
	switch {
	case !s.enabled:
		return openVikingWiringOff
	case s.byoSurface != "" && !s.regAligned:
		return openVikingWiringBYO
	case !s.regAligned:
		if s.lastAttemptAt == "" {
			return openVikingWiringIdle
		}
		return openVikingWiringFailed
	case s.result == openVikingResultPartial:
		return openVikingWiringPartial
	default:
		return openVikingWiringOK
	}
}

// ---------------------------------------------------------------------------
// capture 计数(spec §5.2:进程生命周期内的真受理/失败/未产出)
// ---------------------------------------------------------------------------

// capture 分类三种:accepted / failed / unproductive(空 = 尚无)。
const (
	openVikingCaptureAccepted     = "accepted"
	openVikingCaptureFailed       = "failed"
	openVikingCaptureUnproductive = "unproductive"
)

type openVikingCaptureStats struct {
	ok           int64
	failed       int64
	unproductive int64
	lastAt       string
	lastError    string
	lastOutcome  string
}

var (
	openVikingCaptureMu  sync.Mutex
	openVikingCaptureRec openVikingCaptureStats
)

// openVikingCaptureStatsSnapshot 读计数快照(值拷贝)。
func openVikingCaptureStatsSnapshot() openVikingCaptureStats {
	openVikingCaptureMu.Lock()
	defer openVikingCaptureMu.Unlock()
	return openVikingCaptureRec
}

// ---------------------------------------------------------------------------
// status 契约
// ---------------------------------------------------------------------------

// OpenVikingStatus 仪表盘卡读点(spec §5.2)。既有字段(enabled … byo_detected)
// 只增不改;新增字段如下。计数与时间只存进程内存,重启归零。
type OpenVikingStatus struct {
	Enabled      bool   `json:"enabled"`
	Mode         string `json:"mode"`
	Endpoint     string `json:"endpoint"`
	Registered   bool   `json:"registered"`
	ProbeHealthy bool   `json:"probe_healthy"`
	ProbeFails   int32  `json:"probe_fails"`
	ByoDetected  bool   `json:"byo_detected"`

	WiringState           string `json:"wiring_state"`
	ByoSurface            string `json:"byo_surface"`
	LastAttemptAt         string `json:"last_attempt_at"`
	LastOKAt              string `json:"last_ok_at"`
	LastError             string `json:"last_error"`
	MemoryEnabled         bool   `json:"memory_enabled"`
	CapturePausedByMemory bool   `json:"capture_paused_by_memory"`
	CaptureOK             int64  `json:"capture_ok"`
	CaptureFailed         int64  `json:"capture_failed"`
	CaptureUnproductive   int64  `json:"capture_unproductive"`
	CaptureLastAt         string `json:"capture_last_at"`
	CaptureLastError      string `json:"capture_last_error"`
	CaptureLastOutcome    string `json:"capture_last_outcome"`
}

// OpenVikingStatus 组装卡读点(只读,不加锁;注册表读与写路径的容差同 peer 家族)。
func (s *AgentService) OpenVikingStatus() OpenVikingStatus {
	return openVikingBuildStatus(mcpRegistryHome())
}

// openVikingBuildStatus status 组装本体(home 注入)。wiring_state 每次由注册表
// 现状 + 尝试记录现推;codex 与 claude 的对齐度取最近一次尝试的记录,不在这里
// 解析 ~/.claude.json。
func openVikingBuildStatus(home string) OpenVikingStatus {
	cfg := config.GetGlobalConfig()
	snap := openVikingLoadWiringSnapshot(home)
	cap := openVikingCaptureStatsSnapshot()
	memoryEnabled := agentCoreMemoryEnabledFn()
	st := OpenVikingStatus{
		Enabled:               snap.enabled,
		Mode:                  cfg.EffectiveOpenVikingMode(),
		Endpoint:              cfg.EffectiveOpenVikingEndpoint(),
		Registered:            snap.regExists && snap.regEnabled,
		ProbeHealthy:          OpenVikingProbeHealthy(),
		ProbeFails:            OpenVikingProbeConsecutiveFails(),
		ByoDetected:           openVikingByoDetected.Load(),
		WiringState:           deriveOpenVikingWiringState(snap),
		ByoSurface:            snap.byoSurface,
		LastAttemptAt:         snap.lastAttemptAt,
		LastOKAt:              snap.lastOKAt,
		LastError:             snap.lastError,
		MemoryEnabled:         memoryEnabled,
		CapturePausedByMemory: snap.enabled && !memoryEnabled,
		CaptureOK:             cap.ok,
		CaptureFailed:         cap.failed,
		CaptureUnproductive:   cap.unproductive,
		CaptureLastAt:         cap.lastAt,
		CaptureLastError:      cap.lastError,
		CaptureLastOutcome:    cap.lastOutcome,
	}
	// 注册表未对齐而原因为空:给固定提示,卡片不至于只有一个光秃秃的「未接线」。
	if st.WiringState == openVikingWiringFailed && st.LastError == "" {
		st.LastError = openVikingStaleRegistryError
	}
	return st
}
