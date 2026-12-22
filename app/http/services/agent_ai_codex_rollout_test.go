package services

// codex rollout 回合边界判定 + glob 定位（spec §5 第一组）：边界事件按 turn_id
// 配对（两种终结事件）、翻倍尾窗、半行丢弃、解析容错、无 ordinal 按行序、线程 id
// 校验防 glob 注入。全部用 t.TempDir() 造 jsonl，不依赖网络与真 codex；事件名用
// 字面量而非实现常量，钉住线上格式（spec §6：边界事件名变化由夹具拦截）。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	codexRolloutTestThreadID = "01a212c8-fdcb-7352-98f3-db39479b4764"
	codexRolloutTestTurnA    = "01a22ab8-ee4e-73d1-af35-2eca73237d08"
	codexRolloutTestTurnB    = "01a23307-ae65-7781-a8dc-a4e74f865a45"
)

// codexRolloutBoundaryLine 造一条带 ordinal 的 event_msg 回合边界行（0.172+ 形态）。
func codexRolloutBoundaryLine(ordinal int64, event, turnID string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-20T01:59:20.000Z","ordinal":%d,"type":"event_msg","payload":{"type":%q,"turn_id":%q}}`, ordinal, event, turnID)
}

// codexRolloutTaskStartedLine 造 0.174+ 形态的 task_started：带 turn_attribution，
// parentTurnID 为空 = 顶层回合，非空 = 子 agent 回合。
func codexRolloutTaskStartedLine(ordinal int64, turnID, parentTurnID string) string {
	parent := "null"
	if parentTurnID != "" {
		parent = fmt.Sprintf("%q", parentTurnID)
	}
	return fmt.Sprintf(`{"timestamp":"2026-12-20T01:59:20.000Z","ordinal":%d,"type":"event_msg","payload":{"type":"task_started","turn_id":%q,"turn_attribution":{"turn_id":%q,"parent_turn_id":%s,"root_turn_id":%q}}}`, ordinal, turnID, turnID, parent, turnID)
}

// codexRolloutBoundaryLineNoOrdinal 造 0.164 桌面版形态的边界行（行无 ordinal）。
func codexRolloutBoundaryLineNoOrdinal(event, turnID string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-20T01:59:20.000Z","type":"event_msg","payload":{"type":%q,"turn_id":%q}}`, event, turnID)
}

// codexRolloutItemLine 造一条 response_item 非边界行，text 长度由调用方决定
// （填尾窗用）。
func codexRolloutItemLine(ordinal int64, text string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-20T01:59:20.000Z","ordinal":%d,"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}}`, ordinal, text)
}

// codexRolloutFillerLines 造 n 条 1KB 级非边界行，ordinal 从 first 起递增。
func codexRolloutFillerLines(first int64, n int) []string {
	lines := make([]string, 0, n)
	for i := 0; i < n; i++ {
		lines = append(lines, codexRolloutItemLine(first+int64(i), strings.Repeat("x", 1024)))
	}
	return lines
}

// writeCodexRolloutRaw 把原始内容落成临时目录里的 rollout 文件，返回路径。
func writeCodexRolloutRaw(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-2026-12-20T09-59-14-"+codexRolloutTestThreadID+".jsonl")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// writeCodexRollout 把行拼成带结尾换行的 jsonl 落盘，返回路径。
func writeCodexRollout(t *testing.T, lines ...string) string {
	t.Helper()
	return writeCodexRolloutRaw(t, strings.Join(lines, "\n")+"\n")
}

// writeCodexRolloutAt 在指定路径落一个空 rollout（mkdir -p 父目录）。
func writeCodexRolloutAt(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o644))
}

func TestCodexRolloutTurnState(t *testing.T) {
	tests := []struct {
		name            string
		lines           []string
		noTrailingNL    bool // 最后一行不带结尾换行（文件尾正在写的半行）
		wantRunning     bool
		wantLastOrdinal int64
	}{
		{
			name:            "dangling task_started → running",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA)},
			wantRunning:     true,
			wantLastOrdinal: 1,
		},
		{
			name:            "task_started → task_complete → idle",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA), codexRolloutBoundaryLine(2, "task_complete", codexRolloutTestTurnA)},
			wantLastOrdinal: 2,
		},
		{
			name:            "task_started → turn_aborted → idle",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA), codexRolloutBoundaryLine(2, "turn_aborted", codexRolloutTestTurnA)},
			wantLastOrdinal: 2,
		},
		{
			name:            "task_started → turn_aborted → task_started dangling → running",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA), codexRolloutBoundaryLine(2, "turn_aborted", codexRolloutTestTurnA), codexRolloutBoundaryLine(3, "task_started", codexRolloutTestTurnB)},
			wantRunning:     true,
			wantLastOrdinal: 3,
		},
		{
			// task_complete 可带 error（失败结束，评审实证 63/63 条 error 的
			// last_agent_message 为 null）——仍是终结事件，不能只认无 error 的。
			name: "task_complete carrying error still closes the turn",
			lines: []string{
				codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA),
				`{"timestamp":"2026-12-20T04:31:37.538Z","ordinal":2,"type":"event_msg","payload":{"type":"task_complete","turn_id":"` + codexRolloutTestTurnA + `","last_agent_message":null,"error":{"message":"exceeded retry limit, last status: 429 Too Many Requests"}}}`,
			},
			wantLastOrdinal: 2,
		},
		{
			// 子 agent 回合有独立 turn_id 且插在父回合中间：按 turn_id 配对不混，
			// 子回合闭合不能把仍在跑的父回合带成 idle。
			// child 用带 parent_turn_id 的 0.174+ 形态：子回合不是顶层，不清父的悬空。
			// （老格式的 child 会被当顶层取代父——那是老格式下的保守取舍，见下方
			// legacy 用例；真实子 agent 回合一定带 attribution。）
			name:            "sub-agent turn closed while parent still open → running",
			lines:           []string{codexRolloutTaskStartedLine(1, "parent-turn", ""), codexRolloutTaskStartedLine(2, "child-turn", "parent-turn"), codexRolloutBoundaryLine(3, "task_complete", "child-turn")},
			wantRunning:     true,
			wantLastOrdinal: 3,
		},
		{
			name:            "parent and sub-agent both closed → idle",
			lines:           []string{codexRolloutTaskStartedLine(1, "parent-turn", ""), codexRolloutTaskStartedLine(2, "child-turn", "parent-turn"), codexRolloutBoundaryLine(3, "task_complete", "child-turn"), codexRolloutBoundaryLine(4, "task_complete", "parent-turn")},
			wantLastOrdinal: 4,
		},
		{
			// 终结事件的 turn_id 与悬空回合不同 → 不闭合（不按「最后一条是终结事件」判）。
			name:            "terminal for another turn does not close the dangling one",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA), codexRolloutBoundaryLine(2, "task_complete", codexRolloutTestTurnB)},
			wantRunning:     true,
			wantLastOrdinal: 2,
		},
		{
			// turn_id 复用：同 turn_id 的 task_complete 先于它的 task_started（seq 更小）出现，
			// seq 守卫要求终结事件 seq 大于 start 才闭合——后到的 start 不能被先前的 complete 误闭合。
			name:            "terminal with same turn_id before its start → still running",
			lines:           []string{codexRolloutBoundaryLine(1, "task_complete", codexRolloutTestTurnA), codexRolloutBoundaryLine(2, "task_started", codexRolloutTestTurnA)},
			wantRunning:     true,
			wantLastOrdinal: 2,
		},
		{
			// 生产实锤（2026-12-22 liang-dev 线程 01a2991b）：agent 被重启/杀掉的回合
			// 不写 task_complete/turn_aborted，rollout 留下悬空 task_started；之后线程
			// 跑了完整的新顶层回合。按 turn_id 配对会让悬空回合永不闭合 → 线程被永久
			// 判「运行中」→ 撞锁投递永远走 behind_turn 顺延、观察器等一个早已死掉的
			// 回合终结 → 零回传。规则：新的顶层 task_started（parent_turn_id 空）取代
			// 之前所有悬空回合——codex 一个线程同一时刻只有一个顶层活跃回合。
			name:            "stale dangling top-level turn superseded by a later complete top-level turn → idle",
			lines:           []string{codexRolloutTaskStartedLine(1, "stale-turn", ""), codexRolloutTaskStartedLine(2, "fresh-turn", ""), codexRolloutBoundaryLine(3, "task_complete", "fresh-turn")},
			wantRunning:     false,
			wantLastOrdinal: 3,
		},
		{
			// 悬空 + 新顶层回合也在跑：running（新回合才是「当前回合」）。
			name:            "stale dangling turn superseded by a later RUNNING top-level turn → running",
			lines:           []string{codexRolloutTaskStartedLine(1, "stale-turn", ""), codexRolloutTaskStartedLine(2, "fresh-turn", "")},
			wantRunning:     true,
			wantLastOrdinal: 2,
		},
		{
			// 子 agent 回合（parent_turn_id 非空）不是顶层，不能清父回合的悬空。
			name:            "sub-agent task_started does not supersede the dangling parent → running",
			lines:           []string{codexRolloutTaskStartedLine(1, "parent-turn", ""), codexRolloutTaskStartedLine(2, "child-turn", "parent-turn"), codexRolloutBoundaryLine(3, "task_complete", "child-turn")},
			wantRunning:     true,
			wantLastOrdinal: 3,
		},
		{
			// 老格式（0.164，无 turn_attribution）：task_started 一律视为顶层——保守
			// 地让新回合取代旧的，避免老线程被永久判忙。
			name:            "legacy task_started without attribution counts as top-level",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", "stale-turn"), codexRolloutBoundaryLine(2, "task_started", "fresh-turn"), codexRolloutBoundaryLine(3, "task_complete", "fresh-turn")},
			wantRunning:     false,
			wantLastOrdinal: 3,
		},
		{
			name:            "lastOrdinal is the file high-water mark incl. non-boundary lines",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA), codexRolloutItemLine(7, "answer")},
			wantRunning:     true,
			wantLastOrdinal: 7,
		},
		{
			name:            "no ordinal → paired by line order, idle",
			lines:           []string{codexRolloutBoundaryLineNoOrdinal("task_started", codexRolloutTestTurnA), codexRolloutBoundaryLineNoOrdinal("task_complete", codexRolloutTestTurnA)},
			wantLastOrdinal: 0,
		},
		{
			name:            "no ordinal → aborted then dangling start → running",
			lines:           []string{codexRolloutBoundaryLineNoOrdinal("task_started", codexRolloutTestTurnA), codexRolloutBoundaryLineNoOrdinal("turn_aborted", codexRolloutTestTurnA), codexRolloutBoundaryLineNoOrdinal("task_started", codexRolloutTestTurnB)},
			wantRunning:     true,
			wantLastOrdinal: 0,
		},
		{
			name:            "all lines garbage → idle",
			lines:           []string{"not json", "{oops", "null", "[1,2]"},
			wantLastOrdinal: 0,
		},
		{
			name:            "valid JSON without boundary events → idle",
			lines:           []string{`{"timestamp":"2026-12-20T01:59:14.000Z","ordinal":0,"type":"session_meta","payload":{"id":"` + codexRolloutTestThreadID + `"}}`, codexRolloutItemLine(1, "hi")},
			wantLastOrdinal: 1,
		},
		{
			// 文件尾正在写的半行（无结尾换行）解析失败 → 跳行，不影响已闭合判定。
			name:            "partial last line without newline is skipped",
			lines:           []string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA), codexRolloutBoundaryLine(2, "task_complete", codexRolloutTestTurnA), `{"timestamp":"2026-12-20T01:59:2`},
			noTrailingNL:    true,
			wantLastOrdinal: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := strings.Join(tt.lines, "\n") + "\n"
			if tt.noTrailingNL {
				content = strings.Join(tt.lines, "\n")
			}
			running, lastOrdinal, err := codexRolloutTurnState(writeCodexRolloutRaw(t, content))
			require.NoError(t, err)
			assert.Equal(t, tt.wantRunning, running, "running")
			assert.Equal(t, tt.wantLastOrdinal, lastOrdinal, "lastOrdinal")
		})
	}

	t.Run("empty file → idle", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "rollout-empty.jsonl")
		require.NoError(t, os.WriteFile(path, nil, 0o644))
		running, lastOrdinal, err := codexRolloutTurnState(path)
		require.NoError(t, err)
		assert.False(t, running)
		assert.Equal(t, int64(0), lastOrdinal)
	})

	t.Run("missing file → error (caller treats as idle)", func(t *testing.T) {
		_, _, err := codexRolloutTurnState(filepath.Join(t.TempDir(), "nope.jsonl"))
		require.Error(t, err)
	})
}

func TestCodexRolloutTurnStateDoublesTailWindow(t *testing.T) {
	t.Run("tail 256KB without boundary, task_started far ahead → running (two doublings)", func(t *testing.T) {
		lines := append([]string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA)}, codexRolloutFillerLines(2, 700)...)
		path := writeCodexRollout(t, lines...)
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Greater(t, info.Size(), int64(512*1024), "夹具必须跨过两次翻倍，否则测不到窗口增长")
		running, lastOrdinal, err := codexRolloutTurnState(path)
		require.NoError(t, err)
		assert.True(t, running, "固定 256KB 窗口会把这个运行中回合误判 idle")
		assert.Equal(t, int64(701), lastOrdinal)
	})

	t.Run("lone terminal in tail, start outside window → idle", func(t *testing.T) {
		lines := append(append([]string{codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA)}, codexRolloutFillerLines(2, 300)...), codexRolloutBoundaryLine(302, "task_complete", codexRolloutTestTurnA))
		path := writeCodexRollout(t, lines...)
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Greater(t, info.Size(), int64(256*1024), "夹具尾部 256KB 内不能出现 task_started")
		running, lastOrdinal, err := codexRolloutTurnState(path)
		require.NoError(t, err)
		assert.False(t, running)
		assert.Equal(t, int64(302), lastOrdinal)
	})

	t.Run("tail holds sub-turn terminal while parent start lies ahead → doubles → running", func(t *testing.T) {
		// 尾窗只有子回合的 task_complete：不能「见到终结事件就停」判 idle，
		// 必须翻倍到父回合的 task_started 再配对。
		lines := append(append([]string{codexRolloutTaskStartedLine(1, "parent-turn", ""), codexRolloutTaskStartedLine(2, "child-turn", "parent-turn")}, codexRolloutFillerLines(3, 300)...), codexRolloutBoundaryLine(303, "task_complete", "child-turn"))
		path := writeCodexRollout(t, lines...)
		running, lastOrdinal, err := codexRolloutTurnState(path)
		require.NoError(t, err)
		assert.True(t, running)
		assert.Equal(t, int64(303), lastOrdinal)
	})

	t.Run("window lands inside one giant line → zero events → keeps doubling", func(t *testing.T) {
		// 全库最大单行 3.8MB：初始 256KB 窗口整个落在单行内部时既无事件也无换行，
		// 必须继续翻倍而不是把半行当整行或直接判 idle。
		path := writeCodexRolloutRaw(t, codexRolloutBoundaryLine(1, "task_started", codexRolloutTestTurnA)+"\n"+codexRolloutItemLine(2, strings.Repeat("y", 300*1024))+"\n")
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Greater(t, info.Size(), int64(256*1024))
		running, lastOrdinal, err := codexRolloutTurnState(path)
		require.NoError(t, err)
		assert.True(t, running)
		assert.Equal(t, int64(2), lastOrdinal)
	})
}

func TestCodexRolloutWindowEventsHalfLine(t *testing.T) {
	started := `{"type":"event_msg","payload":{"type":"task_started","turn_id":"A"}}`
	complete := `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"A"}}`
	data := []byte(started + "\n" + complete + "\n")

	t.Run("window starts mid-line → first line dropped even though it parses", func(t *testing.T) {
		events, lastOrdinal := codexRolloutWindowEvents(data, 'x')
		require.Len(t, events, 1)
		assert.Equal(t, "task_complete", events[0].kind)
		assert.Equal(t, int64(0), lastOrdinal)
	})

	t.Run("window starts at a line boundary → first line kept", func(t *testing.T) {
		events, _ := codexRolloutWindowEvents(data, '\n')
		require.Len(t, events, 2)
		assert.Equal(t, "task_started", events[0].kind)
		assert.Equal(t, "task_complete", events[1].kind)
	})

	t.Run("no newline inside window → zero events", func(t *testing.T) {
		events, _ := codexRolloutWindowEvents([]byte(started), 'x')
		assert.Empty(t, events)
	})

	t.Run("last line without trailing newline is still delivered", func(t *testing.T) {
		events, _ := codexRolloutWindowEvents([]byte(started), '\n')
		require.Len(t, events, 1)
	})

	t.Run("unparsable and blank lines are skipped, parseable ones kept", func(t *testing.T) {
		mixed := []byte("garbage\n\n" + started + "\n" + `{"broken":` + "\n" + complete + "\n")
		events, _ := codexRolloutWindowEvents(mixed, '\n')
		require.Len(t, events, 2)
		assert.Equal(t, "task_started", events[0].kind)
		assert.Equal(t, "task_complete", events[1].kind)
	})

	t.Run("seq uses ordinal when present", func(t *testing.T) {
		withOrdinal := []byte(`{"ordinal":9,"type":"event_msg","payload":{"type":"task_started","turn_id":"A"}}` + "\n" + `{"ordinal":10,"type":"event_msg","payload":{"type":"task_complete","turn_id":"A"}}` + "\n")
		events, lastOrdinal := codexRolloutWindowEvents(withOrdinal, '\n')
		require.Len(t, events, 2)
		assert.Equal(t, int64(9), events[0].seq)
		assert.Equal(t, int64(10), events[1].seq)
		assert.Equal(t, int64(10), lastOrdinal)
	})

	t.Run("seq falls back to line order when ordinal is absent", func(t *testing.T) {
		events, lastOrdinal := codexRolloutWindowEvents(data, '\n')
		require.Len(t, events, 2)
		assert.Equal(t, int64(0), events[0].seq)
		assert.Equal(t, int64(1), events[1].seq)
		assert.Equal(t, int64(0), lastOrdinal)
	})
}

func TestCodexRolloutGlobPath(t *testing.T) {
	liveDir := func(home string) string {
		return filepath.Join(home, ".codex", "sessions", "2026", "12", "20")
	}
	livePath := func(home string) string {
		return filepath.Join(liveDir(home), "rollout-2026-12-20T09-59-14-"+codexRolloutTestThreadID+".jsonl")
	}
	segmentPath := func(home, name string) string {
		return filepath.Join(liveDir(home), name)
	}
	archivedPath := func(home string) string {
		return filepath.Join(home, ".codex", "archived_sessions", "2026", "12", "19", "rollout-2026-12-19T09-59-14-"+codexRolloutTestThreadID+".jsonl")
	}
	// setMtime 把 mtime 钉到确定值：选段靠 mtime，不能靠 sleep 或文件系统精度。
	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	setMtime := func(t *testing.T, path string, d time.Duration) {
		t.Helper()
		ts := base.Add(d)
		require.NoError(t, os.Chtimes(path, ts, ts))
	}

	t.Run("sessions YYYY/MM/DD rollout → hit", func(t *testing.T) {
		home := t.TempDir()
		writeCodexRolloutAt(t, livePath(home))
		assert.Equal(t, livePath(home), codexRolloutGlobPath(home, codexRolloutTestThreadID))
	})

	t.Run("resume segment beats the stale plain file", func(t *testing.T) {
		// 客户端 thread/resume 会新开段文件 rollout-<ts>-<id>_<段id>.jsonl 续写 ordinal，
		// 裸名文件从此停写：必须取 mtime 最新的段，而不是 lexical 第一个命中。
		home := t.TempDir()
		writeCodexRolloutAt(t, livePath(home))
		setMtime(t, livePath(home), 0)
		segment := segmentPath(home, "rollout-2026-12-21T09-59-14-"+codexRolloutTestThreadID+"_01a2912c-ae34-7df2-a3f2-04880d934f24.jsonl")
		writeCodexRolloutAt(t, segment)
		setMtime(t, segment, time.Hour)
		assert.Equal(t, segment, codexRolloutGlobPath(home, codexRolloutTestThreadID))
	})

	t.Run("newest segment wins among several", func(t *testing.T) {
		home := t.TempDir()
		older := segmentPath(home, "rollout-2026-12-18T09-59-14-"+codexRolloutTestThreadID+"_01a2846b-bdfa-7c80-8046-fe863f870058.jsonl")
		newer := segmentPath(home, "rollout-2026-12-19T09-59-14-"+codexRolloutTestThreadID+"_01a2912c-ae34-7df2-a3f2-04880d934f24.jsonl")
		writeCodexRolloutAt(t, older)
		writeCodexRolloutAt(t, newer)
		setMtime(t, older, 2*time.Hour)
		setMtime(t, newer, 3*time.Hour)
		assert.Equal(t, newer, codexRolloutGlobPath(home, codexRolloutTestThreadID))
	})

	t.Run("archived_sessions nested layout (forward-compat; real archived are flat .zst) → hit", func(t *testing.T) {
		home := t.TempDir()
		writeCodexRolloutAt(t, archivedPath(home))
		assert.Equal(t, archivedPath(home), codexRolloutGlobPath(home, codexRolloutTestThreadID))
	})

	t.Run("sessions preferred over archived_sessions regardless of mtime", func(t *testing.T) {
		home := t.TempDir()
		writeCodexRolloutAt(t, livePath(home))
		writeCodexRolloutAt(t, archivedPath(home))
		setMtime(t, livePath(home), time.Hour)
		setMtime(t, archivedPath(home), 2*time.Hour)
		assert.Equal(t, livePath(home), codexRolloutGlobPath(home, codexRolloutTestThreadID))
	})

	t.Run("another thread's rollout → empty", func(t *testing.T) {
		home := t.TempDir()
		writeCodexRolloutAt(t, livePath(home))
		assert.Empty(t, codexRolloutGlobPath(home, "01a2912c-ae34-7df2-a3f2-04880d934f24"))
	})

	t.Run("non-UUID thread id → empty, no glob injection", func(t *testing.T) {
		home := t.TempDir()
		writeCodexRolloutAt(t, livePath(home))
		for _, bad := range []string{"*", "*/*/*/rollout-*", codexRolloutTestThreadID + "*", codexRolloutTestThreadID + "_*", "../" + codexRolloutTestThreadID, codexRolloutTestThreadID + ".jsonl", "abc", "", "   "} {
			assert.Empty(t, codexRolloutGlobPath(home, bad), "threadID=%q", bad)
		}
	})

	t.Run("empty home → empty", func(t *testing.T) {
		assert.Empty(t, codexRolloutGlobPath("", codexRolloutTestThreadID))
		assert.Empty(t, codexRolloutGlobPath("  ", codexRolloutTestThreadID))
	})
}
