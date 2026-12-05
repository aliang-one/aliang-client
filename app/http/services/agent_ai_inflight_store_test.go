package services

import (
	"encoding/json"
	"os"
	"path/filepath"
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

// TestInflightRunEmptyKeyIgnored 空 session/run 不登记(防御)。
func TestInflightRunEmptyKeyIgnored(t *testing.T) {
	setupInflightTest(t)
	addInflightRun(inflightRun{RunID: "run-1"})
	addInflightRun(inflightRun{SessionID: "sess-1"})
	inflightMu.Lock()
	n := len(inflightRuns)
	inflightMu.Unlock()
	if n != 0 {
		t.Fatalf("空键登记了 %d 条, want 0", n)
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
