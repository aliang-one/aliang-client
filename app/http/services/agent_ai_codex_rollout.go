package services

// codex rollout 回合边界判定 + 直接 glob 定位（2026-12-20 Codex 远程遥控 §4.1）。
//
// 为什么要读 rollout：writer conflict 的锁只在客户端存活期持有、与有没有回合在跑
// 无关，而态 B/E（空闲被持有 → queue 直投）与态 D（运行中 → queue 顺延）的分岔点
// 恰恰是「该线程此刻有没有回合在跑」。rollout 用 event_msg 标记回合边界：
// task_started{turn_id} 开始，task_complete{turn_id}（可带 error = 失败结束）或
// turn_aborted{turn_id}（用户 Esc 中断）结束——终结事件有两种，漏掉 turn_aborted
// 会把全库 32/222 个被中断过的 rollout 误判成运行中。
//
// 为什么不走 findRecentAgentFiles：那是面向 inventory 的预算 walker（6000 条目 /
// 500ms 封顶），对已知 id 是不确定查找；这里线程 id 已知，直接 glob
// sessions/*/*/*/rollout-*-<id>[_<段id>].jsonl 一步命中，不存在封顶丢目标的问题。
//
// 为什么翻倍窗口：评审实证 53% 的回合跨度 >256KB（最大 8MB），固定尾窗会把运行中
// 回合误判 idle；另有 14% 的文件尾窗「含终结事件但无 task_started」。所以从
// 256KB 起翻倍，直到窗口内出现至少一个 task_started（或扫完全文 → idle）再配对。
// 只在撞锁路径触发一次，MB 级文件可接受。
//
// 本文件后半(spec §4.2 第 6 条)是 rollout 增量 tail 读器——远程回合观察期从撞锁时刻的
// 文件字节偏移起轮询新增行,解析成归一化事件回传手机;assistant/reasoning 只认 response_item
// 来源(item_completed 是同 id 的双写副本)。

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// codexRolloutTailWindow 初始尾窗字节数（评审口径 256KB）；窗口内没有
	// task_started 就翻倍。
	codexRolloutTailWindow = 256 * 1024

	// rollout event_msg.payload.type 的三种回合边界事件。
	codexRolloutEventTaskStarted  = "task_started"
	codexRolloutEventTaskComplete = "task_complete"
	codexRolloutEventTurnAborted  = "turn_aborted"
)

// codexRolloutTurnLine 是回合边界判定用的 rollout 单行解析形状。Ordinal 用指针区分
// 「行无 ordinal」（0.164 桌面版）与显式 0；Type 取值 event_msg / response_item /
// session_meta 等，只有 event_msg 携带回合边界。
type codexRolloutTurnLine struct {
	Ordinal *int64 `json:"ordinal"`
	Type    string `json:"type"`
	Payload struct {
		Type   string `json:"type"`
		TurnID string `json:"turn_id"`
		// TurnAttribution 0.174+ 形态：顶层回合 parent_turn_id 为 null，子 agent
		// 回合非空；0.164 老格式整个字段缺失（零值 = 视为顶层）。
		TurnAttribution struct {
			ParentTurnID string `json:"parent_turn_id"`
		} `json:"turn_attribution"`
	} `json:"payload"`
}

// codexRolloutTurnEvent 是一条回合边界事件。seq 是排序键：行有 ordinal 用
// ordinal，没有则退回窗口内行序（rollout 按时间追加，行序即 ordinal 序）。配对
// 前提是同一文件要么行行带 ordinal、要么行行不带（codex 一个文件只由一个版本
// 写入）；两者混进同一窗口时 seq 落在不同空间、可能错配，不做防御。
type codexRolloutTurnEvent struct {
	kind   string
	turnID string
	seq    int64
	// topLevel 仅对 task_started 有意义：true = 顶层回合（parent_turn_id 空，
	// 或老格式无 attribution）。子 agent 回合为 false，不参与「取代」。
	topLevel bool
}

// codexRolloutGlobPath 按线程 id 直接定位 rollout 文件，返回该线程当前正在追加
// 的那一个（sessions 优先于 archived_sessions），没有命中返回空串。
//
// archived_sessions 分支是前向兼容、生产上不可达：~/.codex/archived_sessions/
// 是平铺目录、只放 *.jsonl.zst（本机 codex-cli 0.177.4 实证 6 个文件、0 个子目录，
// 最早的归档 2026-04 就已是此布局），下面的 /*/*/*/ glob 对它永远不命中。留着是防
// codex 哪天把归档也按 sessions/ 的 YYYY/MM/DD 嵌套存放；撞锁路径的目标线程一定是
// sessions/YYYY/MM/DD/ 下活的未压缩写入方，第一个 root 就兜住了，归档覆盖对本用途
// 不是必需。
//
// 为什么不是「第一个命中」：一线程并非恒一文件。客户端每次 thread/resume 都会新开
// 一个段文件 rollout-<ts>-<id>_<段id>.jsonl，ordinal 从上一段续写（本机实证：线程
// 01a212c8… 的裸名文件停在 11-25，之后 9 个段文件一路写到 12-20；另 3 个有段文件
// 的线程裸名文件同样停写）。Glob 的 lexical 第一个命中恰是最老、已停写的那个，拿它
// 判回合边界必错——而被 resume 过的线程正是撞锁路径的目标客户。所以两个已知文件名
// 形态都 glob，取 mtime 最新的 = 笔当前落着的段。
//
// threadID 先过 uuid.Parse 再取 String() 规范形拼进模式：模式里只可能出现
// [0-9a-f-]，glob 元字符（* ? [ \）与路径分隔符结构性混不进来——threadID 来自
// 服务端下发的 resume 会话 id，不经校验直接拼模式就是 glob 注入。
func codexRolloutGlobPath(home, threadID string) string {
	home = strings.TrimSpace(home)
	parsed, err := uuid.Parse(strings.TrimSpace(threadID))
	if home == "" || err != nil {
		return ""
	}
	id := parsed.String()
	patterns := []string{"rollout-*-" + id + ".jsonl", "rollout-*-" + id + "_*.jsonl"}
	for _, root := range []string{"sessions", "archived_sessions"} {
		best, bestMod := "", time.Time{}
		for _, pattern := range patterns {
			matches, err := filepath.Glob(filepath.Join(home, ".codex", root, "*", "*", "*", pattern))
			if err != nil {
				continue
			}
			for _, match := range matches {
				info, err := os.Stat(match)
				if err != nil {
					continue
				}
				if best == "" || info.ModTime().After(bestMod) {
					best, bestMod = match, info.ModTime()
				}
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// codexRolloutTurnState 判定 rollout 对应线程此刻有没有回合在跑，并返回文件内
// 最大 ordinal（仅供诊断/单测断言——远程观察侧按字节偏移而非 ordinal 识别我们
// 自己的回合，见 agent_ai_codex_proto.go 的 codexRolloutTurnProbe；行无 ordinal
// 的文件返回 0）。
//
// 判定：尾窗 256KB 起翻倍，直到窗口内出现至少一个 task_started 或扫完全文；再按
// turn_id 配对——task_started 之后（ordinal 更大）出现同 turn_id 的 task_complete /
// turn_aborted 即闭合，仍有未闭合回合 → running。扫完全文没有 task_started → idle。
// 容错口径一律乐观：解析失败跳行、全坏 idle（走 queue；协议方法自有 schema，真错
// 了会在 queue/add 上报错）。err 只报打开/读取失败，由调用方按同口径当 idle。
func codexRolloutTurnState(path string) (running bool, lastOrdinal int64, err error) {
	file, err := os.Open(path)
	if err != nil {
		return false, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, 0, err
	}
	size := info.Size()
	if size == 0 {
		return false, 0, nil
	}
	window := int64(codexRolloutTailWindow)
	for {
		start := size - window
		if start < 0 {
			start = 0
		}
		// 多读一字节窥视窗口首字节的前一字节：是 '\n' 即窗口恰好从行首开始，
		// 否则首行是从中间切进来的半行，整行丢弃。
		readStart := start
		if start > 0 {
			readStart = start - 1
		}
		buf := make([]byte, size-readStart)
		n, readErr := file.ReadAt(buf, readStart)
		if readErr != nil && readErr != io.EOF {
			return false, 0, readErr
		}
		buf = buf[:n]
		prev := byte('\n')
		body := buf
		if start > 0 {
			if len(buf) == 0 {
				// Stat 之后文件被截断（rollout 只追加，理论不发生）：零事件按 idle。
				return false, 0, nil
			}
			prev = buf[0]
			body = buf[1:]
		}
		events, maxOrdinal := codexRolloutWindowEvents(body, prev)
		if start == 0 || codexRolloutHasTaskStarted(events) {
			return codexRolloutRunningTurn(events), maxOrdinal, nil
		}
		window *= 2
	}
}

// codexRolloutWindowEvents 解析一次尾窗读取的内容：返回窗口内的回合边界事件
// （按文件行序）与最大 ordinal。
//
// prev 是窗口首字节在文件里的前一字节（窗口从文件起点开始时传 '\n'）：prev != '\n'
// 即窗口首行是从中间切进来的半行，整行丢弃。不靠「半行 JSON 必然解析失败」顺手
// 跳过——窗口里一个换行都没有时（全库最大单行 3.8MB，256KB 窗口整个落在行内）
// 必须显式得到零事件，上层才知道该继续翻倍而不是误判。
func codexRolloutWindowEvents(data []byte, prev byte) (events []codexRolloutTurnEvent, lastOrdinal int64) {
	if prev != '\n' {
		newline := bytes.IndexByte(data, '\n')
		if newline < 0 {
			return nil, 0
		}
		data = data[newline+1:]
	}
	for lineNo, raw := range bytes.Split(data, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var row codexRolloutTurnLine
		if err := json.Unmarshal(line, &row); err != nil {
			continue
		}
		seq := int64(lineNo)
		if row.Ordinal != nil {
			seq = *row.Ordinal
			if seq > lastOrdinal {
				lastOrdinal = seq
			}
		}
		if row.Type != "event_msg" {
			continue
		}
		switch row.Payload.Type {
		case codexRolloutEventTaskStarted, codexRolloutEventTaskComplete, codexRolloutEventTurnAborted:
		default:
			continue
		}
		events = append(events, codexRolloutTurnEvent{
			kind:     row.Payload.Type,
			turnID:   row.Payload.TurnID,
			seq:      seq,
			topLevel: strings.TrimSpace(row.Payload.TurnAttribution.ParentTurnID) == "",
		})
	}
	return events, lastOrdinal
}

// codexRolloutHasTaskStarted 是翻倍的停止条件——窗口内出现一个 task_started 就够
// 配对，再多读只是浪费。
func codexRolloutHasTaskStarted(events []codexRolloutTurnEvent) bool {
	for _, event := range events {
		if event.kind == codexRolloutEventTaskStarted {
			return true
		}
	}
	return false
}

// codexRolloutRunningTurn 按 turn_id 配对：task_started 登记未闭合回合，之后
// （seq 更大）出现同 turn_id 的终结事件才闭合。用「未闭合回合集合」而不是「倒数
// 最后一个 task_started」：子 agent 回合有独立 turn_id 且插在父回合中间，只看最后
// 一个 start 会把「子回合已结束、父回合仍在跑」误判 idle。
func codexRolloutRunningTurn(events []codexRolloutTurnEvent) bool {
	open := make(map[string]int64)
	for _, event := range events {
		if event.kind == codexRolloutEventTaskStarted {
			if event.topLevel {
				// 新的顶层回合取代之前所有悬空回合：codex 一个线程同一时刻只有
				// 一个顶层活跃回合，更早还没闭合的只可能是被中断/崩溃没写终结
				// 事件的历史（agent 重启实锤 2026-12-22，见 TestCodexRolloutTurnState
				// 「stale dangling top-level turn」用例）。不清会让线程被永久判忙。
				open = make(map[string]int64)
			}
			open[event.turnID] = event.seq
			continue
		}
		if startSeq, ok := open[event.turnID]; ok && event.seq > startSeq {
			delete(open, event.turnID)
		}
	}
	return len(open) > 0
}

// ---------------------------------------------------------------------------
// rollout 增量 tail 读器(远程回合回传,spec §4.2 第 6 条)
// ---------------------------------------------------------------------------

// codexRolloutEvent.Kind 取值。回合边界三件套与 §4.1 判定侧是同一组字符串,直接
// 别名复用。item_completed 只认 UserMessage(带 client_id)与四类工具项;
// AgentMessage/Reasoning 是 response_item 的双写副本,忽略。
const (
	codexRolloutKindTaskStarted      = codexRolloutEventTaskStarted
	codexRolloutKindTaskComplete     = codexRolloutEventTaskComplete
	codexRolloutKindTurnAborted      = codexRolloutEventTurnAborted
	codexRolloutKindItemCompleted    = "item_completed" // 其他 item 类型(CollabAgentToolCall 等),只作心跳明细
	codexRolloutKindAssistantMessage = "assistant_message"
	codexRolloutKindReasoning        = "reasoning"
	codexRolloutKindUserMessage      = "user_message"
	codexRolloutKindToolItem         = "tool_item"
)

// codexRolloutEvent 是 tail 读器从 rollout 一行提炼出的事件,只保留帧映射
// (spec §4.2 帧表)用得上的字段:TurnID 给「我们的回合」配对,Error 给
// ai.error(codex_remote_turn_failed),Text 给 ai.delta/ai.thinking 的整条正文,
// ClientID 给 user_message 对账(rollout 不落 client id 的 response_item 不取)。
type codexRolloutEvent struct {
	Ordinal  int64
	Kind     string
	TurnID   string
	Error    string // task_complete.payload.error.message,失败结束时非空
	Text     string // assistant_message / reasoning 正文
	ClientID string // user_message 的 item.client_id
}

// codexRolloutLine 是 rollout 一行的信封。0.177.4 实测:
// {"timestamp":..,"ordinal":12,"type":"response_item","payload":{..},"metadata":{..}};
// 0.164 桌面版(全库 189295/321777 行)没有 ordinal 字段 → Ordinal 恒 0,不参与去重。
type codexRolloutLine struct {
	Ordinal int64           `json:"ordinal"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// codexRolloutEventMsg 是 event_msg 的 payload。回合边界三件套共用 turn_id;
// task_complete 失败时 error 非 null(评审实证 63/63 带 error 的 last_agent_message
// 为 null,裸 ai.done 会把失败显示成成功无正文);item_completed 靠 item.type 归类。
type codexRolloutEventMsg struct {
	Type   string             `json:"type"`
	TurnID string             `json:"turn_id"`
	Error  *codexRolloutError `json:"error"`
	Item   *codexRolloutItem  `json:"item"`
}

type codexRolloutError struct {
	Message string `json:"message"`
}

type codexRolloutItem struct {
	Type     string `json:"type"`
	ClientID string `json:"client_id"`
}

// codexRolloutResponseItem 是 response_item 的 payload:assistant 正文在
// content[].text(output_text),reasoning 正文在 summary[].text(summary_text)。
type codexRolloutResponseItem struct {
	Type    string                 `json:"type"`
	Role    string                 `json:"role"`
	Content []codexRolloutTextPart `json:"content"`
	Summary []codexRolloutTextPart `json:"summary"`
}

type codexRolloutTextPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// codexRolloutTail 按 offset 增量读一个 rollout 文件,只回放新增行里观察方
// 关心的事件。单 goroutine 属主(observeRemoteTurn 的 250ms 轮询协程),不加锁。
type codexRolloutTail struct {
	path   string
	offset int64          // 已读到的文件偏移(含暂存在 buf 里的半行)
	seen   map[int64]bool // 已回放过的 ordinal;文件截断时整体作废
	buf    []byte         // 跨 poll 的半行缓冲:codex 追加可能停在行中间
}

// newCodexRolloutTail 从 startOffset 起读。撞锁路径传撞锁时刻的文件 size:
// 之前的回合历史不回放,只看 queue 消费后新写入的行。
func newCodexRolloutTail(path string, startOffset int64) *codexRolloutTail {
	return &codexRolloutTail{path: path, offset: startOffset, seen: make(map[int64]bool)}
}

// poll 读自 offset 起新增的字节,切行解析,返回新事件(无新增返回 nil)。
// 文件比 offset 短 = 被截断/重写 → offset 归零、seen 清空,从新内容重读
// (旧 ordinal 对新内容毫无意义,不清会把重写后的首个 task_started 当重复吞掉)。
// Stat/Open/Read 错误原样返回:调用方按瞬态处理(下一轮再试),判死由调用方的
// 观察上限兜底,这里不替它决定。等长/更长的原地改写天然不可见——offset-tail
// 的固有限界(fileTailWatcher 同款),一线程一 rollout 文件(209/209 实证)下可接受。
func (t *codexRolloutTail) poll() ([]codexRolloutEvent, error) {
	info, err := os.Stat(t.path)
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size < t.offset {
		t.offset = 0
		t.seen = make(map[int64]bool)
		t.buf = nil
	}
	if size == t.offset {
		return nil, nil
	}
	f, err := os.Open(t.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	chunk := make([]byte, size-t.offset)
	n, err := f.ReadAt(chunk, t.offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	// Stat 与 ReadAt 之间文件又被截短时 ReadAt 以 io.EOF 短读:只消化真实读到的
	// 字节。截到 offset 以下时由下一轮的截断分支重置;落在 offset 与 size 之间的
	// 改写同样不可见(与 fileTailWatcher 一致,rollout 追加写不会触发)。
	t.offset += int64(n)
	data := append(t.buf, chunk[:n]...)
	t.buf = nil
	// 最后一个 \n 之后的是半行,留给下轮拼接
	cut := bytes.LastIndexByte(data, '\n')
	if cut < 0 {
		t.buf = data
		return nil, nil
	}
	var events []codexRolloutEvent
	for _, raw := range bytes.Split(data[:cut], []byte{'\n'}) {
		if ev, ok := t.parseLine(raw); ok {
			events = append(events, ev)
		}
	}
	if rest := data[cut+1:]; len(rest) > 0 {
		t.buf = append([]byte(nil), rest...)
	}
	return events, nil
}

// parseLine 解析一行并提炼事件。ok=false 表示该行不产生事件:非关心类型、
// 双写的另一份、坏行或 ordinal 已回放。坏行跳过而非报错——半行撕裂、未来
// 格式变化都不能让观察停摆(spec §4.1 解析容错)。
func (t *codexRolloutTail) parseLine(raw []byte) (codexRolloutEvent, bool) {
	raw = bytes.TrimRight(raw, "\r")
	if len(bytes.TrimSpace(raw)) == 0 {
		return codexRolloutEvent{}, false
	}
	var line codexRolloutLine
	if err := json.Unmarshal(raw, &line); err != nil {
		return codexRolloutEvent{}, false
	}
	// ordinal 去重只对带 ordinal 的格式生效:0.164 桌面版全行无此字段,Ordinal
	// 全为 0,若也按 ordinal 去重会把整文件误判成重复而一行不出。
	if line.Ordinal > 0 {
		if t.seen[line.Ordinal] {
			return codexRolloutEvent{}, false
		}
		// 零值构造(&codexRolloutTail{path: p})时 seen 为 nil:读 nil map 安全,写入前懒初始化
		if t.seen == nil {
			t.seen = make(map[int64]bool)
		}
		t.seen[line.Ordinal] = true
	}
	switch line.Type {
	case "event_msg":
		return parseCodexRolloutEventMsg(line.Ordinal, line.Payload)
	case "response_item":
		return parseCodexRolloutResponseItem(line.Ordinal, line.Payload)
	}
	return codexRolloutEvent{}, false
}

// parseCodexRolloutEventMsg 把 event_msg 的 payload 归类成事件。回合边界
// 三件套的 Kind 直接沿用 payload.type。
func parseCodexRolloutEventMsg(ordinal int64, payload json.RawMessage) (codexRolloutEvent, bool) {
	var msg codexRolloutEventMsg
	if err := json.Unmarshal(payload, &msg); err != nil {
		return codexRolloutEvent{}, false
	}
	switch msg.Type {
	case codexRolloutKindTaskStarted, codexRolloutKindTaskComplete, codexRolloutKindTurnAborted:
		ev := codexRolloutEvent{Ordinal: ordinal, Kind: msg.Type, TurnID: msg.TurnID}
		if msg.Type == codexRolloutKindTaskComplete && msg.Error != nil {
			ev.Error = msg.Error.Message
		}
		return ev, true
	case "item_completed":
		return parseCodexRolloutItemCompleted(ordinal, msg)
	}
	return codexRolloutEvent{}, false
}

// parseCodexRolloutItemCompleted 处理 item_completed。AgentMessage/Reasoning
// 与 response_item 的 message/reasoning 是同一消息的双写(payload.id 相同、
// ordinal 不同,35/35 配对),按 ordinal 去重无效——只认 response_item 那一份,
// 否则 ai.delta/ai.thinking 会双发。
func parseCodexRolloutItemCompleted(ordinal int64, msg codexRolloutEventMsg) (codexRolloutEvent, bool) {
	if msg.Item == nil {
		return codexRolloutEvent{}, false
	}
	ev := codexRolloutEvent{Ordinal: ordinal, TurnID: msg.TurnID}
	switch msg.Item.Type {
	case "UserMessage":
		ev.Kind = codexRolloutKindUserMessage
		ev.ClientID = msg.Item.ClientID
	case "CommandExecution", "McpToolCall", "FileChange", "WebSearch":
		ev.Kind = codexRolloutKindToolItem
	case "AgentMessage", "Reasoning":
		return codexRolloutEvent{}, false
	default:
		ev.Kind = codexRolloutKindItemCompleted
	}
	return ev, true
}

// parseCodexRolloutResponseItem 只取 response_item 的 assistant message 与
// reasoning(整条正文)。空正文不出事件:直连路径 emitCodexThinkingIfPresent
// 同样跳过空 text,空的 ai.delta/ai.thinking 只会是噪声。
func parseCodexRolloutResponseItem(ordinal int64, payload json.RawMessage) (codexRolloutEvent, bool) {
	var item codexRolloutResponseItem
	if err := json.Unmarshal(payload, &item); err != nil {
		return codexRolloutEvent{}, false
	}
	var kind, text string
	switch {
	case item.Type == "message" && item.Role == "assistant":
		kind, text = codexRolloutKindAssistantMessage, joinCodexRolloutText(item.Content)
	case item.Type == "reasoning":
		kind, text = codexRolloutKindReasoning, joinCodexRolloutText(item.Summary)
	default:
		return codexRolloutEvent{}, false
	}
	if strings.TrimSpace(text) == "" {
		return codexRolloutEvent{}, false
	}
	return codexRolloutEvent{Ordinal: ordinal, Kind: kind, Text: text}, true
}

// joinCodexRolloutText 把 content[]/summary[] 各段 text 以换行拼成整条正文
// (实库 assistant message 与 reasoning summary 几乎都是单段,多段是纵深)。
func joinCodexRolloutText(parts []codexRolloutTextPart) string {
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}
