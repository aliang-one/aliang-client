package services

import (
	"encoding/json"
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

// TestTakePendingInterruptedRuns 取后清空,第二次返回空(WS 重连不重复上报)。
func TestTakePendingInterruptedRuns(t *testing.T) {
	setupInflightTest(t)
	inflightMu.Lock()
	pendingReport = []inflightRun{{SessionID: "s", RunID: "r"}}
	inflightMu.Unlock()

	if got := takePendingInterruptedRuns(); len(got) != 1 {
		t.Fatalf("first take = %d, want 1", len(got))
	}
	if got := takePendingInterruptedRuns(); len(got) != 0 {
		t.Fatalf("second take = %d, want 0", len(got))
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
