package services

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"aliang.one/nursorgate/app/http/models"
)

// setupInflightTest 隔离:把记录文件指向临时目录,清空内存表与待上报队列。
func setupInflightTest(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), inflightRunsFilename)
	oldPath := inflightPath
	inflightPath = path
	inflightMu.Lock()
	inflightRuns = map[string]inflightRun{}
	pendingReport = nil
	inflightMu.Unlock()
	t.Cleanup(func() {
		inflightPath = oldPath
		inflightMu.Lock()
		inflightRuns = map[string]inflightRun{}
		pendingReport = nil
		inflightMu.Unlock()
	})
	return path
}

// TestInflightRunPersistLifecycle 登记后落盘、注销后清空。
func TestInflightRunPersistLifecycle(t *testing.T) {
	path := setupInflightTest(t)

	addInflightRun(inflightRun{SessionID: "sess-1", RunID: "run-1", RunSeq: 1, StartedAt: time.Now()})
	loaded := loadInflightRuns(path)
	if len(loaded) != 1 || loaded[0].SessionID != "sess-1" || loaded[0].RunID != "run-1" {
		t.Fatalf("落盘记录 = %+v, want sess-1/run-1", loaded)
	}

	removeInflightRun("sess-1", "run-1")
	if loaded = loadInflightRuns(path); len(loaded) != 0 {
		t.Fatalf("注销后落盘记录 = %+v, want 空", loaded)
	}
}

// TestInflightRunProductionPathResolve 不注入 inflightPath,走生产的路径解析
// (2026-12-06 真机测试发现:既有用例全部注入路径,生产解析从未被测——222.1 上
// 回合起跑后 inflight_runs.json 没有落盘)。隔离 HOME / ALIANG_DATA_DIR 与 once。
func TestInflightRunProductionPathResolve(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ALIANG_DATA_DIR", home)
	oldPath, oldOnce := inflightPath, inflightOnce
	inflightPath = ""
	inflightOnce = new(sync.Once)
	inflightMu.Lock()
	inflightRuns = map[string]inflightRun{}
	pendingReport = nil
	inflightMu.Unlock()
	t.Cleanup(func() {
		inflightPath, inflightOnce = oldPath, oldOnce
		inflightMu.Lock()
		inflightRuns = map[string]inflightRun{}
		pendingReport = nil
		inflightMu.Unlock()
	})

	addInflightRun(inflightRun{SessionID: "sess-p", RunID: "run-p", RunSeq: 1, StartedAt: time.Now()})

	if inflightPath == "" {
		t.Fatal("生产路径解析后 inflightPath 仍为空(addInflightRun 内的 initInflightStore 未生效)")
	}
	if _, err := os.Stat(inflightPath); err != nil {
		t.Fatalf("登记后文件未落盘 path=%s err=%v", inflightPath, err)
	}
	if loaded := loadInflightRuns(inflightPath); len(loaded) != 1 || loaded[0].SessionID != "sess-p" {
		t.Fatalf("落盘内容 = %+v, want sess-p", loaded)
	}
}

// TestInflightRunEmptyKeyIgnored 空 session/run 不登记(防御)。
// 空 SessionID 忽略;空 RunID 合法(仪表盘回合没有 run_id,2026-12-06 真机修正)。
func TestInflightRunEmptySessionIgnored(t *testing.T) {
	setupInflightTest(t)
	addInflightRun(inflightRun{RunID: "run-1"})
	addInflightRun(inflightRun{SessionID: "sess-1", RunSeq: 1})
	inflightMu.Lock()
	n := len(inflightRuns)
	inflightMu.Unlock()
	if n != 1 {
		t.Fatalf("登记了 %d 条, want 1(空 SessionID 忽略,空 RunID 登记)", n)
	}
}

// TestLoadInflightRunsCorruptFile 文件损坏按无遗留处理,不 panic。
func TestLoadInflightRunsCorruptFile(t *testing.T) {
	path := setupInflightTest(t)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadInflightRuns(path); got != nil {
		t.Fatalf("corrupt file loaded = %+v, want nil", got)
	}
}

// TestPendingInterruptedRunsSnapshot 快照不移除:出队只发生在写成功之后
// (2026-12-06 真机修正——此前 take 即清空,写失败就丢记录)。
func TestPendingInterruptedRunsSnapshot(t *testing.T) {
	setupInflightTest(t)
	inflightMu.Lock()
	pendingReport = []inflightRun{{SessionID: "s", RunID: "r"}}
	inflightMu.Unlock()

	got := pendingInterruptedRuns()
	if len(got) != 1 {
		t.Fatalf("snapshot = %d, want 1", len(got))
	}
	// 快照是副本:改快照不影响队列;再取仍为 1。
	got[0].SessionID = "mutated"
	if again := pendingInterruptedRuns(); len(again) != 1 || again[0].SessionID != "s" {
		t.Fatalf("snapshot must be a non-destructive copy: %+v", again)
	}
}

// TestReportInterruptedRunsPayload 上报 payload 字段完整,且只报一次。
func TestReportInterruptedRunsPayload(t *testing.T) {
	setupInflightTest(t)
	m := newAgentAIManager()
	inflightMu.Lock()
	pendingReport = []inflightRun{{SessionID: "sess-9", RunID: "run-9"}}
	inflightMu.Unlock()

	var sent []map[string]interface{}
	writer := func(p interface{}) error {
		sent = append(sent, p.(map[string]interface{}))
		return nil
	}
	m.reportInterruptedRuns(writer)
	if len(sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(sent))
	}
	if sent[0]["type"] != models.AgentEventAIStatus || sent[0]["status"] != "interrupted" {
		t.Fatalf("payload = %v, want ai.status/interrupted", sent[0])
	}
	if sent[0]["session_id"] != "sess-9" || sent[0]["run_id"] != "run-9" {
		t.Fatalf("payload ids = %v", sent[0])
	}
	// 第二次(模拟重连)不再发
	m.reportInterruptedRuns(writer)
	if len(sent) != 1 {
		t.Fatalf("reconnect resent, sent = %d, want 1", len(sent))
	}
}

// TestPersistInflightRunsAtomic 空表写 "[]" 而非删文件。
func TestPersistInflightRunsAtomic(t *testing.T) {
	path := setupInflightTest(t)
	persistInflightRuns()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("空表未落盘: %v", err)
	}
	var got []inflightRun
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("空表内容不是 JSON: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("空表内容 = %+v, want []", got)
	}
}

// 2026-12-06 真机发现:仪表盘发起的回合没有 run_id(网页 ai.message 不带),此前
// addInflightRun 对空 RunID 静默早退——这类回合从没被登记,崩溃后报不出来。
func TestInflightRunWithoutRunIDRegisteredAndRemoved(t *testing.T) {
	path := setupInflightTest(t)
	addInflightRun(inflightRun{SessionID: "sess-local", RunSeq: 3, StartedAt: time.Now()})
	if loaded := loadInflightRuns(path); len(loaded) != 1 || loaded[0].SessionID != "sess-local" || loaded[0].RunSeq != 3 {
		t.Fatalf("无 run_id 的回合未登记: %+v", loaded)
	}
	removeInflightRun("sess-local", "")
	if loaded := loadInflightRuns(path); len(loaded) != 0 {
		t.Fatalf("无 run_id 的回合未注销: %+v", loaded)
	}
}

// 2026-12-06 真机发现:新进程 WS 首连早于本进程第一次 addInflightRun 时,
// pendingReport 只有在 initInflightStore 读盘后才有值——此前上报函数不初始化,
// 重启后永远报不出遗留回合。走生产路径解析(注入路径会跳过读盘,掩盖该 bug)。
func TestReportInterruptedRunsLoadsDiskOnFreshProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ALIANG_DATA_DIR", home)
	oldPath, oldOnce := inflightPath, inflightOnce
	inflightPath = ""
	inflightOnce = new(sync.Once)
	inflightMu.Lock()
	inflightRuns = map[string]inflightRun{}
	pendingReport = nil
	inflightMu.Unlock()
	t.Cleanup(func() {
		inflightPath, inflightOnce = oldPath, oldOnce
		inflightMu.Lock()
		inflightRuns = map[string]inflightRun{}
		pendingReport = nil
		inflightMu.Unlock()
	})

	// 上一进程:登记后崩溃(内存表与 pendingReport 随进程消失,只剩盘上文件)。
	addInflightRun(inflightRun{SessionID: "sess-disk", RunID: "run-disk", RunSeq: 2, StartedAt: time.Now()})
	diskPath := inflightPath
	inflightMu.Lock()
	inflightRuns = map[string]inflightRun{}
	pendingReport = nil
	inflightMu.Unlock()
	// 新进程语义:路径未解析、once 未消费(reportInterruptedRuns 内的 init 自己读盘)。
	inflightPath = ""
	inflightOnce = new(sync.Once)

	var sent []map[string]interface{}
	writer := func(p interface{}) error {
		sent = append(sent, p.(map[string]interface{}))
		return nil
	}
	newAgentAIManager().reportInterruptedRuns(writer)
	if len(sent) != 1 || sent[0]["session_id"] != "sess-disk" || sent[0]["run_id"] != "run-disk" {
		t.Fatalf("新进程首连未从盘上恢复并上报(disk=%s): %+v", diskPath, sent)
	}
	if sent[0]["error"] == "" || sent[0]["run_seq"] != 2 {
		t.Fatalf("上报帧缺可读 error / run_seq: %v", sent[0])
	}
}

// 2026-12-06 真机发现:建连后立刻上报,agent 注册慢于 writer 的等注册期限 → 写
// 失败;旧实现 take 后清空,这条记录就永远丢了,而盘上记录又不清,每次重启都再
// 「恢复」一遍。修正:写失败保留待上报与盘上记录,下次 agent.registered 重试;
// 写成功才出队并清盘。
func TestReportInterruptedRunsRetriesUntilWrittenThenClearsDisk(t *testing.T) {
	path := setupInflightTest(t)
	m := newAgentAIManager()
	inflightMu.Lock()
	pendingReport = []inflightRun{{SessionID: "sess-r", RunID: "run-r", RunSeq: 1}}
	inflightRuns[inflightKey("sess-r", "run-r")] = inflightRun{SessionID: "sess-r", RunID: "run-r", RunSeq: 1}
	inflightMu.Unlock()
	persistInflightRuns()

	// 第一次写失败(模拟 agent 未注册完):记录必须还在。
	m.reportInterruptedRuns(func(interface{}) error { return errors.New("remote agent not registered within deadline") })
	inflightMu.Lock()
	remain := len(pendingReport)
	inflightMu.Unlock()
	if remain != 1 || len(loadInflightRuns(path)) != 1 {
		t.Fatalf("写失败后记录丢失: pending=%d disk=%d, want 1/1", remain, len(loadInflightRuns(path)))
	}
	// 第二次写成功(模拟 agent.registered 后重试):出队并清盘。
	var sent int
	m.reportInterruptedRuns(func(interface{}) error { sent++; return nil })
	inflightMu.Lock()
	remain = len(pendingReport)
	inflightMu.Unlock()
	if sent != 1 || remain != 0 || len(loadInflightRuns(path)) != 0 {
		t.Fatalf("写成功后未出队/清盘: sent=%d pending=%d disk=%d", sent, remain, len(loadInflightRuns(path)))
	}
}

// RUN-01/RUN-09 网页侧重开路径(2026-12-06 真机):仪表盘重开只装 journal 详情、且
// 重启窗口里错过终态帧——上报成功后留「已中断」标记,详情最新页末尾补一条系统
// 消息说明原因;重复读取不叠加;该会话新回合起跑后标记清除。
func TestVibeSessionDetailAppendsInterruptedMarkerUntilNextRun(t *testing.T) {
	setupInflightTest(t)
	setTestAgentHome(t)
	writeAgentCoreJournalFixture(t, agentCoreJournalDir(), "conv-intr", "/tmp/pd")
	svc := NewAgentService()

	base, err := svc.VibeSessionDetail("conv-intr", 24, "")
	if err != nil || base.ID != "conv-intr" {
		t.Fatalf("基线详情: err=%v id=%q", err, base.ID)
	}

	rememberInterrupted("conv-intr", inflightInterruptedReason, time.Now())
	got, err := svc.VibeSessionDetail("conv-intr", 24, "")
	if err != nil {
		t.Fatalf("带标记详情: %v", err)
	}
	if len(got.Transcript) != len(base.Transcript)+1 {
		t.Fatalf("带标记转录 = %d 条, want %d", len(got.Transcript), len(base.Transcript)+1)
	}
	last := got.Transcript[len(got.Transcript)-1]
	if last.Role != "system" || last.Content != inflightInterruptedReason {
		t.Fatalf("末条 = %+v, want system/%q", last, inflightInterruptedReason)
	}
	// 再读一次:不叠加。
	again, _ := svc.VibeSessionDetail("conv-intr", 24, "")
	if len(again.Transcript) != len(got.Transcript) {
		t.Fatalf("重复读取叠加了: %d → %d", len(got.Transcript), len(again.Transcript))
	}
	// 新回合起跑:标记清除,详情回到基线。
	addInflightRun(inflightRun{SessionID: "conv-intr", RunSeq: 1, StartedAt: time.Now()})
	cleared, _ := svc.VibeSessionDetail("conv-intr", 24, "")
	if len(cleared.Transcript) != len(base.Transcript) {
		t.Fatalf("新回合后仍有中断说明: %d 条, want %d", len(cleared.Transcript), len(base.Transcript))
	}
}
