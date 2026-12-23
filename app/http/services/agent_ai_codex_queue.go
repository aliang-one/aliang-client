package services

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	// 显式注册 sqlite3 驱动(sql.Open 只认 init() 注册过的驱动名)。storage 包经
	// gorm 已间接引入同一驱动,但这里不依赖「别的包恰好 import 了它」。
	//
	// 本包既有 sqlite 访问都走 gorm(usage/auth/software_config 三处),这里刻意用裸
	// database/sql——queue_1.sqlite 是 codex 的外部库(无 model、不迁移),探测只是
	// 一次按主键的点查,且 mode=ro 是驱动层 URI 语义,gorm 的 Open 封装反而碍事。
	_ "github.com/mattn/go-sqlite3"
)

// codexQueueDBName codex 跨进程队列库文件名。thread/queue/add 与持有方的消费
// 轮询共享这一个文件,是唯一的跨进程通道(spec §2 关键推论)。
const codexQueueDBName = "queue_1.sqlite"

// codexQueueDSN 拼只读连接串(spec §4.2 第 10 条)。
//
// 三段各有不可替代的作用:
//   - mode=ro:SQLite 层只读打开。DSN 必须以 file: 开头——mattn/go-sqlite3 只在
//     file: 前缀下把整个 URI(含 ? 之后的参数)原样交给 sqlite3_open_v2;否则查询
//     串会被整体剥掉,mode=ro 根本到不了 SQLite(驱动 Open 里的
//     `if !strings.HasPrefix(dsn, "file:") { dsn = dsn[:pos] }`)。
//   - _busy_timeout=5000:WAL 模式下读不被写阻塞,真正会撞 SQLITE_BUSY 的是
//     checkpoint/WAL 重启期间的 -shm 读标记竞争和 shm 恢复——那一刻等 5s 而不是
//     立刻放弃,消费那一瞬正是观察方最不能漏掉的一眼;=5000 与仓内三处先例同值。
//   - _query_only=1:连接级再上一道写闸,杜绝观察侧误写 codex 的库。
//
// 绝不能加 immutable=1:immutable 让 SQLite 无视 WAL、只读主文件,而 codex 不常
// checkpoint,消费删行就活在 WAL 里——加了会把「已消费」误判成「未消费」,45s 后
// 撤回一条其实已经在跑的消息。
func codexQueueDSN(path string) string {
	return "file:" + path + "?mode=ro&_busy_timeout=5000&_query_only=1"
}

// codexQueueProbe 是 ~/.codex/queue_1.sqlite 的只读消费探测句柄:一个句柄对应
// 一次观察(打开一次、按 tick 轮询多次、收口关一次),不是每次 poll 新开连接。
//
// 单 goroutine 持有——Close 写 p.db、consumed 读 p.db 都不加锁,同一个 probe 跨
// goroutine 用是数据竞争;每个观察器 open 自己的 probe(底层 *sql.DB 按引用计数共享)。
type codexQueueProbe struct {
	db   *sql.DB
	path string
}

// codexQueueOpen 包级缓存项:同一 DSN 的 *sql.DB 全进程共用一份,按引用计数。
type codexQueueOpen struct {
	db   *sql.DB
	refs int
}

// codexQueueOpens 按 DSN 复用 *sql.DB(sql.Open 每个路径只调一次)。并发多会话
// queue 同一线程(spec §6)时各自拿到引用同一连接池的句柄;最后一个 Close 才
// 真正关库并摘掉缓存项——否则先收口的一方会把另一方脚下的连接关掉。摘掉而不是
// 永久驻留:codex 重建库文件后,驻留句柄会盯着已被 unlink 的旧 inode。
// 不变量:缓存项存在 ⇔ refs ≥ 1,且 refs 恰等于活着的句柄数(每个句柄 Close 幂等,
// 只减一次),所以 Close 按 path 反查到的一定是自己加过计数的那一项。
var codexQueueOpens = struct {
	mu    sync.Mutex
	opens map[string]*codexQueueOpen
}{opens: map[string]*codexQueueOpen{}}

// openCodexQueueProbe 打开 <home>/.codex/queue_1.sqlite 的只读探测。
//
// home 为空或文件不存在 → (nil, nil):队列库不可用(codex 从未 queue/add 过就没有
// 这个文件),调用方按「探测不可用」处理,不算错误。存在但打不开(权限/被目录
// 占位)→ 返回错误:sql.Open 是惰性的,只校验驱动名,所以当场 Ping 逼它真正拨到
// 驱动,别等到第一次 poll 才暴露。
func openCodexQueueProbe(home string) (*codexQueueProbe, error) {
	if home == "" {
		return nil, nil
	}
	path := filepath.Join(home, ".codex", codexQueueDBName)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("codex queue probe stat %s: %w", path, err)
	}
	dsn := codexQueueDSN(path)

	codexQueueOpens.mu.Lock()
	defer codexQueueOpens.mu.Unlock()
	open := codexQueueOpens.opens[dsn]
	if open == nil {
		db, err := sql.Open("sqlite3", dsn)
		if err != nil {
			return nil, fmt.Errorf("codex queue probe open %s: %w", path, err)
		}
		// 单连接够用:主键点查,多条只读连接共享同一 WAL 索引没有收益;并发
		// 观察者共用这一条,省掉每 tick 重复建连。
		db.SetMaxOpenConns(1)
		if err := db.Ping(); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("codex queue probe ping %s: %w", path, err)
		}
		open = &codexQueueOpen{db: db}
		codexQueueOpens.opens[dsn] = open
	}
	open.refs++
	return &codexQueueProbe{db: open.db, path: path}, nil
}

// consumed 报告队行 queuedID 是否已被持有方消费(消费 = 删行,spec §2 E7):
// 查不到行 → true;查得到 → false。查询本身出错原样上抛,调用方按「本 tick
// 未知、下个 tick 再查」处理——既不能当成已消费,也不能当成未消费。
func (p *codexQueueProbe) consumed(queuedID string) (bool, error) {
	if p == nil {
		return false, errors.New("codex queue probe: handle closed")
	}
	// p.db 只读一次并当场判空:Close 会把它置 nil,若在判空之后才被置 nil,
	// 下面 QueryRow 走的是本地拷贝——退化成 `sql: database is closed`(以 error
	// 返回)而不是空指针解引用。两次判空合起来才把窗口关死。
	db := p.db
	if db == nil {
		return false, errors.New("codex queue probe: handle closed")
	}
	if queuedID == "" {
		// 空 id 永远查不到行,会被误报成「已消费」;这是上游没拿到
		// queuedSubmission.id 的信号,诚实报错而不是给一个假的 true。
		return false, errors.New("codex queue probe: empty queued id")
	}
	var one int
	err := db.QueryRow("SELECT 1 FROM queued_items WHERE id = ? LIMIT 1", queuedID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("codex queue probe query %s: %w", p.path, err)
	}
	return false, nil
}

// Close 释放句柄(幂等)。引用计数归零时真正关库并摘掉缓存项。
func (p *codexQueueProbe) Close() error {
	if p == nil || p.db == nil {
		return nil
	}
	dsn := codexQueueDSN(p.path)
	p.db = nil
	codexQueueOpens.mu.Lock()
	defer codexQueueOpens.mu.Unlock()
	open := codexQueueOpens.opens[dsn]
	if open == nil {
		// 不变量被破坏(见 codexQueueOpens 注释):有句柄却没缓存项,静默返回会
		// 漏掉一个 *sql.DB——大声报出来而不是吞掉。
		return fmt.Errorf("codex queue probe: close without matching open entry for %s", p.path)
	}
	open.refs--
	if open.refs > 0 {
		return nil
	}
	delete(codexQueueOpens.opens, dsn)
	return open.db.Close()
}
