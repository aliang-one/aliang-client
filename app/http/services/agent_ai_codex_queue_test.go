package services

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	// 夹具用可写连接造 codex 队列库;与实现文件注册的是同一个驱动。
	_ "github.com/mattn/go-sqlite3"
)

// newCodexQueueFixture 在临时目录造一个 codex 队列库:表结构照 codex 真库的
// queued_items。journal 指定日志模式——DELETE 是 sqlite 默认(删行回写主文件),
// WAL 是 codex 真库的形态(删行活在 -wal 里直到 checkpoint)。返回的写连接由
// Cleanup 关闭,用例内保持打开:最后一个连接 Close 会 checkpoint 并删掉 -wal,
// 那就证明不了「只读连接读得到 WAL 内的删除」。
func newCodexQueueFixture(t *testing.T, journal string) (*sql.DB, string) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatalf("mkdir .codex: %v", err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(home, ".codex", "queue_1.sqlite")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open fixture writer: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var got string
	if err := db.QueryRow("PRAGMA journal_mode = " + journal).Scan(&got); err != nil {
		t.Fatalf("set journal_mode %s: %v", journal, err)
	}
	if !strings.EqualFold(got, journal) {
		t.Fatalf("journal_mode = %q, want %q", got, journal)
	}
	if _, err := db.Exec(`CREATE TABLE queued_items (
		id            TEXT PRIMARY KEY,
		thread_id     TEXT NOT NULL,
		payload_json  TEXT,
		queue_order   INTEGER,
		created_at_ms INTEGER,
		updated_at_ms INTEGER
	)`); err != nil {
		t.Fatalf("create queued_items: %v", err)
	}
	return db, home
}

// insertCodexQueueRow 插一行队行(模拟 thread/queue/add 落库)。
func insertCodexQueueRow(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO queued_items (id, thread_id, payload_json, queue_order, created_at_ms, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?)`, id, "thread-1", `{"kind":"message"}`, 1, 1700000000000, 1700000000000); err != nil {
		t.Fatalf("insert queued row %s: %v", id, err)
	}
}

func codexQueueFileSize(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return st.Size()
}

// TestCodexQueueDSN 钉住 DSN 三段参数,并钉死「不含 immutable」:immutable 让
// SQLite 无视 WAL,会把已消费误判成未消费(spec §4.2 第 10 条)。
func TestCodexQueueDSN(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "unix path keeps file: prefix so sqlite sees mode=ro",
			path: "/Users/u/.codex/queue_1.sqlite",
			want: "file:/Users/u/.codex/queue_1.sqlite?mode=ro&_busy_timeout=5000&_query_only=1",
		},
		{
			name: "windows path passed through verbatim",
			path: `C:\Users\u\.codex\queue_1.sqlite`,
			want: `file:C:\Users\u\.codex\queue_1.sqlite?mode=ro&_busy_timeout=5000&_query_only=1`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := codexQueueDSN(tt.path)
			if got != tt.want {
				t.Fatalf("codexQueueDSN() = %q, want %q", got, tt.want)
			}
			if strings.Contains(got, "immutable") {
				t.Fatalf("codexQueueDSN() must not contain immutable (WAL 内的删行会看不见): %q", got)
			}
		})
	}
}

// TestOpenCodexQueueProbeUnavailable 库不可用时返回 (nil, nil) 而不是错误:
// codex 从未 queue/add 过就没有这个文件,观察方按「探测不可用」走超时兜底。
func TestOpenCodexQueueProbeUnavailable(t *testing.T) {
	home := t.TempDir()
	tests := []struct {
		name string
		home string
	}{
		{name: "empty home", home: ""},
		{name: "queue db absent", home: home},
		{name: "codex dir absent", home: filepath.Join(home, "nope")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe, err := openCodexQueueProbe(tt.home)
			if err != nil {
				t.Fatalf("openCodexQueueProbe() err = %v, want nil", err)
			}
			if probe != nil {
				probe.Close()
				t.Fatalf("openCodexQueueProbe() probe = %+v, want nil (不可用)", probe)
			}
		})
	}
}

// TestCodexQueueProbeConsumed 走一遍真实时序:开探测 → 行在(未消费)→ 持有方
// 删行(消费)→ 行不在(已消费)。WAL 用例是关键:删行只活在 -wal 里,只读连接
// 必须看得见。
func TestCodexQueueProbeConsumed(t *testing.T) {
	tests := []struct {
		name    string
		journal string
	}{
		{name: "rollback journal", journal: "DELETE"},
		{name: "wal", journal: "WAL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, home := newCodexQueueFixture(t, tt.journal)
			insertCodexQueueRow(t, db, "queued-1")
			if tt.journal == "WAL" {
				// 先把表和行 checkpoint 进主文件(TRUNCATE 顺带把 -wal 清零),让之后的
				// DELETE 成为「唯一活在 WAL 里的东西」——也贴近 codex 真库形态:表早
				// 就建好、多次 checkpoint,删行是近期写入。不做这一步,主文件里连表都
				// 没有,下面的 immutable 句柄只会报 no such table,证明不了任何事。
				var busy, walFrames, ckpt int
				if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &walFrames, &ckpt); err != nil {
					t.Fatalf("wal_checkpoint: %v", err)
				}
				if busy != 0 {
					t.Fatalf("wal_checkpoint busy = %d, want 0(此刻不应有读者挡住 checkpoint)", busy)
				}
				if size := codexQueueFileSize(t, filepath.Join(home, ".codex", "queue_1.sqlite-wal")); size != 0 {
					t.Fatalf("-wal size after checkpoint = %d, want 0(TRUNCATE 应清零,否则后面 > 0 的检查没有牙)", size)
				}
			}

			probe, err := openCodexQueueProbe(home)
			if err != nil {
				t.Fatalf("openCodexQueueProbe() err = %v", err)
			}
			if probe == nil {
				t.Fatal("openCodexQueueProbe() probe = nil, want non-nil")
			}
			defer probe.Close()

			got, err := probe.consumed("queued-1")
			if err != nil {
				t.Fatalf("consumed(before delete) err = %v", err)
			}
			if got {
				t.Fatal("consumed(before delete) = true, want false")
			}

			// 持有方消费 = 删行;写连接保持打开,不 checkpoint
			if _, err := db.Exec("DELETE FROM queued_items WHERE id = ?", "queued-1"); err != nil {
				t.Fatalf("delete queued row: %v", err)
			}
			if tt.journal == "WAL" {
				// 钉住前提:删除此刻只活在 WAL 里、尚未 checkpoint 回主文件——本用例
				// 证明的才是「只读连接读得到 WAL 内的删除」。两条各有牙:① 上面 checkpoint
				// 已把 -wal 清零,此刻 > 0 只可能是 DELETE 写进去的;② immutable=1 让
				// SQLite 无视 WAL、只读主文件,这条句柄仍看得见这一行 ⇔ 删除还没回写主文件。
				if size := codexQueueFileSize(t, filepath.Join(home, ".codex", "queue_1.sqlite-wal")); size <= 0 {
					t.Fatalf("-wal size = %d, want > 0 (删行应落在 WAL 内)", size)
				}
				dbPath := filepath.Join(home, ".codex", "queue_1.sqlite")
				immutable, err := sql.Open("sqlite3", "file:"+dbPath+"?immutable=1")
				if err != nil {
					t.Fatalf("open immutable handle: %v", err)
				}
				defer immutable.Close()
				var one int
				if err := immutable.QueryRow("SELECT 1 FROM queued_items WHERE id = ?", "queued-1").Scan(&one); err != nil {
					t.Fatalf("immutable(无视 WAL)句柄应仍看得见未 checkpoint 的行, err = %v", err)
				}
			}

			got, err = probe.consumed("queued-1")
			if err != nil {
				t.Fatalf("consumed(after delete) err = %v", err)
			}
			if !got {
				t.Fatal("consumed(after delete) = false, want true")
			}
		})
	}
}

// TestCodexQueueProbeIsReadOnly 证明 DSN 两道闸都真正落到了连接上。先关掉
// _query_only 再写,才能分辨是 mode=ro 在拦:少了 file: 前缀时 mattn 会把 ? 后的
// 参数整体剥掉,连接以读写打开,这条当场抓住。
func TestCodexQueueProbeIsReadOnly(t *testing.T) {
	db, home := newCodexQueueFixture(t, "WAL")
	insertCodexQueueRow(t, db, "queued-1")

	probe, err := openCodexQueueProbe(home)
	if err != nil {
		t.Fatalf("openCodexQueueProbe() err = %v", err)
	}
	defer probe.Close()

	var queryOnly int
	if err := probe.db.QueryRow("PRAGMA query_only").Scan(&queryOnly); err != nil {
		t.Fatalf("read query_only: %v", err)
	}
	if queryOnly != 1 {
		t.Fatalf("PRAGMA query_only = %d, want 1", queryOnly)
	}
	if _, err := probe.db.Exec("PRAGMA query_only = 0"); err != nil {
		t.Fatalf("clear query_only: %v", err)
	}
	if _, err := probe.db.Exec("DELETE FROM queued_items WHERE id = ?", "queued-1"); err == nil {
		t.Fatal("只读探测句柄写库成功, want error(mode=ro 未生效)")
	}

	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM queued_items WHERE id = ?", "queued-1").Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("row count = %d, want 1 (行不应被观察侧删掉)", count)
	}
}

// TestCodexQueueProbeSharedUntilLastClose 同一队列库的多个探测句柄共用一个
// *sql.DB(每个路径 sql.Open 只调一次);一方 Close 不影响另一方;最后一个
// Close 才关库并摘掉缓存;Close 幂等。
func TestCodexQueueProbeSharedUntilLastClose(t *testing.T) {
	db, home := newCodexQueueFixture(t, "DELETE")
	insertCodexQueueRow(t, db, "queued-1")
	dsn := codexQueueDSN(filepath.Join(home, ".codex", "queue_1.sqlite"))

	a, err := openCodexQueueProbe(home)
	if err != nil || a == nil {
		t.Fatalf("open a = %+v, %v", a, err)
	}
	b, err := openCodexQueueProbe(home)
	if err != nil || b == nil {
		t.Fatalf("open b = %+v, %v", b, err)
	}
	if a.db != b.db {
		t.Fatalf("a.db 与 b.db 应是同一个 *sql.DB(每次 poll 不新建连接)")
	}
	shared := a.db

	if err := a.Close(); err != nil {
		t.Fatalf("a.Close() err = %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("a.Close() 二次调用应幂等, err = %v", err)
	}
	if _, err := a.consumed("queued-1"); err == nil {
		t.Fatal("已 Close 的句柄 consumed() 应报错")
	}
	if got, err := b.consumed("queued-1"); err != nil || got {
		t.Fatalf("a.Close() 后 b.consumed() = %v, %v; want false, nil", got, err)
	}
	if !codexQueueOpenHeld(dsn) {
		t.Fatal("本 DSN 的缓存项应仍在(最后一个 Close 之前不摘)")
	}

	if err := b.Close(); err != nil {
		t.Fatalf("b.Close() err = %v", err)
	}
	if codexQueueOpenHeld(dsn) {
		t.Fatal("本 DSN 的缓存项应已摘掉(最后一个 Close 应关库并摘掉)")
	}

	c, err := openCodexQueueProbe(home)
	if err != nil || c == nil {
		t.Fatalf("reopen = %+v, %v", c, err)
	}
	defer c.Close()
	if c.db == shared {
		t.Fatal("全部 Close 后重开应拿到新的 *sql.DB,而不是已关闭的旧句柄")
	}
	if got, err := c.consumed("queued-1"); err != nil || got {
		t.Fatalf("reopen 后 consumed() = %v, %v; want false, nil", got, err)
	}
}

// TestCodexQueueProbeConsumedErrors 句柄已关 / 空 id 都必须报错而不是给一个
// 假布尔值:空 id 查不到行会被当成「已消费」。
func TestCodexQueueProbeConsumedErrors(t *testing.T) {
	db, home := newCodexQueueFixture(t, "DELETE")
	insertCodexQueueRow(t, db, "queued-1")
	probe, err := openCodexQueueProbe(home)
	if err != nil || probe == nil {
		t.Fatalf("open = %+v, %v", probe, err)
	}

	if got, err := probe.consumed(""); err == nil || got {
		t.Fatalf("consumed(\"\") = %v, %v; want false, error", got, err)
	}
	if err := probe.Close(); err != nil {
		t.Fatalf("Close() err = %v", err)
	}
	if got, err := probe.consumed("queued-1"); err == nil || got {
		t.Fatalf("closed consumed() = %v, %v; want false, error", got, err)
	}
}

// TestCodexQueueProbeConcurrentOpenClose 并发多会话同时观察同一队列库:引用
// 计数在并发开/关下仍精确归零——不漏缓存项,也不会在别人还在查时把库关掉。
// 本用例的价值是在 -race 下压 mutex;引用计数本身的牙在 TestCodexQueueProbeSharedUntilLastClose。
func TestCodexQueueProbeConcurrentOpenClose(t *testing.T) {
	db, home := newCodexQueueFixture(t, "WAL")
	insertCodexQueueRow(t, db, "queued-1")
	dsn := codexQueueDSN(filepath.Join(home, ".codex", "queue_1.sqlite"))

	// 缓存的 *sql.DB 在 sql.Open 时就钉成单连接(主键点查,多连接共享同一 WAL 索引
	// 没有收益);goroutine 里不能 t.Fatal,所以先在测试 goroutine 开一个看 Stats。
	probe, err := openCodexQueueProbe(home)
	if err != nil || probe == nil {
		t.Fatalf("open = %+v, %v", probe, err)
	}
	if got := probe.db.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", got)
	}
	if err := probe.Close(); err != nil {
		t.Fatalf("Close() err = %v", err)
	}

	const workers = 8
	const rounds = 25
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				probe, err := openCodexQueueProbe(home)
				if err != nil {
					errs <- err
					return
				}
				got, err := probe.consumed("queued-1")
				if cerr := probe.Close(); cerr != nil {
					errs <- cerr
				}
				if err != nil {
					errs <- err
					return
				}
				if got {
					errs <- errors.New("consumed = true, want false (没人删行)")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if codexQueueOpenHeld(dsn) {
		t.Fatal("本 DSN 的缓存项应已归零(全部 Close 后应关库并摘掉)")
	}
}

// codexQueueOpenHeld 报告 DSN 此刻是否有缓存项。只看本用例的那一个 DSN,不数整张
// map——其他用例(并行或遗留)的句柄不该让这里的断言翻车。
func codexQueueOpenHeld(dsn string) bool {
	codexQueueOpens.mu.Lock()
	defer codexQueueOpens.mu.Unlock()
	_, ok := codexQueueOpens.opens[dsn]
	return ok
}
