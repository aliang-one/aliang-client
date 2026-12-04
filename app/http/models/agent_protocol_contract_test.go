package models

import "testing"

// 2026-10-28 跨端会话统一：新帧型契约锁（spec §4.1/§4.3）。
// 方向基准=远端 /ws/agent 链路（client=agent 拨号方，server=云端）。
func TestContractCrossDeviceSessionUnifyFrames(t *testing.T) {
	c := DefaultAgentProtocolContract()
	wantTypes := map[string]struct {
		inClient bool
		inServer bool
		required []string
	}{
		AgentEventAISessionSubscribe:   {false, true, []string{"type", "session_id"}},
		AgentEventAISessionUnsubscribe: {false, true, []string{"type", "session_id"}},
		AgentEventAISessionSnapshot:    {true, false, []string{"type", "session_id"}},
		AgentEventAIRunNotice:          {true, false, []string{"type", "session_id", "code"}},
	}
	for typ, want := range wantTypes {
		foundClient, foundServer := false, false
		for _, e := range c.WebSocket.ClientSends {
			if e.Type == typ {
				foundClient = true
			}
		}
		for _, e := range c.WebSocket.ServerSends {
			if e.Type == typ {
				foundServer = true
			}
		}
		if foundClient != want.inClient || foundServer != want.inServer {
			t.Fatalf("contract %s: client=%t server=%t, want client=%t server=%t", typ, foundClient, foundServer, want.inClient, want.inServer)
		}
		// Required 集合锁（顺序无关）。
		var schema *AgentProtocolEvent
		if want.inClient {
			schema = findProtocolEvent(c.WebSocket.ClientSends, typ)
		} else {
			schema = findProtocolEvent(c.WebSocket.ServerSends, typ)
		}
		if schema == nil {
			t.Fatalf("contract %s: 帧已登记但 schema 未找到", typ)
		}
		if !sameStringSet(schema.Required, want.required) {
			t.Fatalf("contract %s Required=%v, want %v", typ, schema.Required, want.required)
		}
	}
	// 审批 request 的 expires_at 进 Optional 表
	for _, e := range c.WebSocket.ClientSends {
		if e.Type == AgentEventAIApprovalRequest {
			ok := false
			for _, f := range e.Optional {
				if f == "expires_at" {
					ok = true
				}
			}
			if !ok {
				t.Fatalf("ai.approval.request Optional 缺 expires_at")
			}
		}
	}
}

// 2026-10-31 撤回重发：create 侧 truncate_before_message_id 与回显
// truncate_applied 必须双双登记进契约表（表对外下发，漏登=前端拿不到契约）。
func TestContractTruncateRecallFields(t *testing.T) {
	c := DefaultAgentProtocolContract()
	create := findProtocolEvent(c.WebSocket.ServerSends, AgentEventAISessionCreate)
	if create == nil {
		t.Fatalf("契约表缺 ai.session.create")
	}
	found := false
	for _, f := range create.Optional {
		if f == "truncate_before_message_id" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ai.session.create Optional 缺 truncate_before_message_id")
	}
	created := findProtocolEvent(c.WebSocket.ClientSends, AgentEventAISessionCreated)
	if created == nil {
		t.Fatalf("契约表缺 ai.session.created")
	}
	found = false
	for _, f := range created.Optional {
		if f == "truncate_applied" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ai.session.created Optional 缺 truncate_applied")
	}
}

// 2026-11-08 决策跨端同步：ai.option.request 的 resolved 同型帧字段
// （status/selected/custom_text）必须登记进契约 Optional 表（表对外下发，
// 漏登=前端拿不到契约提示）。
func TestContractOptionResolvedFields(t *testing.T) {
	c := DefaultAgentProtocolContract()
	schema := findProtocolEvent(c.WebSocket.ServerSends, AgentEventAIOptionRequest)
	if schema == nil {
		schema = findProtocolEvent(c.WebSocket.ClientSends, AgentEventAIOptionRequest)
	}
	if schema == nil {
		t.Fatalf("契约表缺 ai.option.request")
	}
	want := map[string]bool{"status": false, "selected": false, "custom_text": false}
	for _, f := range schema.Optional {
		if _, ok := want[f]; ok {
			want[f] = true
		}
	}
	for f, found := range want {
		if !found {
			t.Fatalf("ai.option.request Optional 缺 %s（resolved 同型帧字段）", f)
		}
	}
}

// 2026-11-12 mesh UDP 打洞（plan 2026-11-12-mesh-udp-punch Task 1）：peer.punch
// 三帧契约锁。登记位置照 peer.lan 家族先例——整族（含 B→server 的 result）
// 就近落在 ServerSends 块；candidates 为数组字段，表内写法照 entries/messages
// 惯例用裸名（无 [] 后缀）。
func TestContractPeerPunchFrames(t *testing.T) {
	if AgentEventPeerPunchSession != "peer.punch.session" {
		t.Fatalf("AgentEventPeerPunchSession=%q, want peer.punch.session", AgentEventPeerPunchSession)
	}
	if AgentEventPeerPunchSessionResult != "peer.punch.session.result" {
		t.Fatalf("AgentEventPeerPunchSessionResult=%q, want peer.punch.session.result", AgentEventPeerPunchSessionResult)
	}
	if AgentEventPeerPunchCandidates != "peer.punch.candidates" {
		t.Fatalf("AgentEventPeerPunchCandidates=%q, want peer.punch.candidates", AgentEventPeerPunchCandidates)
	}
	c := DefaultAgentProtocolContract()
	want := map[string]struct {
		required []string
		optional []string
		emits    []string
	}{
		AgentEventPeerPunchSession: {
			required: []string{"type", "request_id", "session_id", "token", "ttl_seconds"},
			// purpose/transfer_id 是传输腿复合键(transfer-punch-stun Task 5):
			// mesh 会话缺省,transfer 会话显式捎带——缺省=mesh 的帧面语义见
			// purposeOrMesh。
			optional: []string{"advertise_ip", "purpose", "transfer_id"},
			emits:    []string{AgentEventPeerPunchSessionResult},
		},
		AgentEventPeerPunchSessionResult: {
			required: []string{"type", "request_id", "ok"},
			optional: []string{"port", "fingerprint", "fail_reason", "public"},
		},
		AgentEventPeerPunchCandidates: {
			required: []string{"type", "session_id", "candidates"},
		},
	}
	for typ, w := range want {
		schema := findProtocolEvent(c.WebSocket.ServerSends, typ)
		if schema == nil {
			t.Fatalf("契约表 ServerSends 缺 %s", typ)
		}
		if !sameStringSet(schema.Required, w.required) {
			t.Fatalf("contract %s Required=%v, want %v", typ, schema.Required, w.required)
		}
		if !sameStringSet(schema.Optional, w.optional) {
			t.Fatalf("contract %s Optional=%v, want %v", typ, schema.Optional, w.optional)
		}
		if !sameStringSet(schema.Emits, w.emits) {
			t.Fatalf("contract %s Emits=%v, want %v", typ, schema.Emits, w.emits)
		}
	}
}

// 远程协助帧族契约锁(remote-assist P1/P2,审计 P6 补登):帧族常量早已
// 登记(AgentEventAssist* 块)但契约自述此前漏登整族——对外下发表缺族=
// 按契约构建的生产端断链。want 表照 TestContractPeerPunchFrames 形态锁
// Required/Optional/Emits;方向基准同文件头注(client=设备,server=云端)。
// assist.end 双向帧两端各登一条;rr 三帧载荷键真源在管理端采集侧,Optional
// 键按帧语义保守登记(url/event/snapshot),设备纯中继不改写不回帧。
func TestContractAssistFrames(t *testing.T) {
	for typ, want := range map[string]string{
		AgentEventAssistRequestUp:  "assist.request",
		AgentEventAssistCancel:     "assist.cancel",
		AgentEventAssistApproved:   "assist.approved",
		AgentEventAssistRejected:   "assist.rejected",
		AgentEventAssistEnd:        "assist.end",
		AgentEventAssistState:      "assist.state",
		AgentEventAssistRrEvent:    "assist.rr.event",
		AgentEventAssistRrSnapshot: "assist.rr.snapshot",
		AgentEventAssistNav:        "assist.nav",
	} {
		if typ != want {
			t.Fatalf("常量 %q 漂移, want %q", typ, want)
		}
	}
	c := DefaultAgentProtocolContract()
	want := map[string]struct {
		client   bool
		server   bool
		required []string
		optional []string
	}{
		AgentEventAssistRequestUp:  {client: true, server: false, required: []string{"type", "session_id"}, optional: []string{"message"}},
		AgentEventAssistCancel:     {client: true, server: false, required: []string{"type", "session_id"}},
		AgentEventAssistApproved:   {client: false, server: true, required: []string{"type", "session_id"}},
		AgentEventAssistRejected:   {client: false, server: true, required: []string{"type", "session_id"}},
		AgentEventAssistEnd:        {client: true, server: true, required: []string{"type", "session_id", "reason"}},
		AgentEventAssistState:      {client: false, server: true, required: []string{"type", "session_id"}, optional: []string{"state"}},
		AgentEventAssistRrEvent:    {client: false, server: true, required: []string{"type", "session_id"}, optional: []string{"event"}},
		AgentEventAssistRrSnapshot: {client: false, server: true, required: []string{"type", "session_id"}, optional: []string{"snapshot"}},
		AgentEventAssistNav:        {client: false, server: true, required: []string{"type", "session_id", "url"}},
	}
	for typ, w := range want {
		if gotClient := findProtocolEvent(c.WebSocket.ClientSends, typ) != nil; gotClient != w.client {
			t.Fatalf("contract %s ClientSends=%t, want %t", typ, gotClient, w.client)
		}
		if gotServer := findProtocolEvent(c.WebSocket.ServerSends, typ) != nil; gotServer != w.server {
			t.Fatalf("contract %s ServerSends=%t, want %t", typ, gotServer, w.server)
		}
		// 评审返工(P6):双端登记帧(client&&server,如 assist.end)两侧
		// schema 各断言一遍——此前 if/else 只验一侧,云侧 Required 漏 reason
		// 这类漂移对测试不可见。
		legs := make([]*AgentProtocolEvent, 0, 2)
		if w.client {
			if schema := findProtocolEvent(c.WebSocket.ClientSends, typ); schema != nil {
				legs = append(legs, schema)
			}
		}
		if w.server {
			if schema := findProtocolEvent(c.WebSocket.ServerSends, typ); schema != nil {
				legs = append(legs, schema)
			}
		}
		if len(legs) == 0 {
			t.Fatalf("contract %s: 帧已登记但 schema 未找到", typ)
		}
		for _, schema := range legs {
			if !sameStringSet(schema.Required, w.required) {
				t.Fatalf("contract %s Required=%v, want %v", typ, schema.Required, w.required)
			}
			if !sameStringSet(schema.Optional, w.optional) {
				t.Fatalf("contract %s Optional=%v, want %v", typ, schema.Optional, w.optional)
			}
		}
	}
	// assist.rr 中继流登记(Streams 表):rrweb 事件纯中继,只保 session_id。
	var stream *AgentProtocolStream
	for i := range c.Streams {
		if c.Streams[i].Name == "assist_rr" {
			stream = &c.Streams[i]
		}
	}
	if stream == nil {
		t.Fatalf("Streams 缺 assist_rr(rrweb 事件纯中继流)")
	}
	if stream.Event != AgentEventAssistRrEvent {
		t.Fatalf("assist_rr Event=%q, want %q", stream.Event, AgentEventAssistRrEvent)
	}
	if !sameStringSet(stream.Required, []string{"session_id"}) {
		t.Fatalf("assist_rr Required=%v, want [session_id]", stream.Required)
	}
}

func findProtocolEvent(events []AgentProtocolEvent, typ string) *AgentProtocolEvent {
	for i := range events {
		if events[i].Type == typ {
			return &events[i]
		}
	}
	return nil
}

// sameStringSet 判断两个切片作为多重集是否相等（顺序无关、重复计数敏感）。
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[string]int, len(a))
	for _, s := range a {
		count[s]++
	}
	for _, s := range b {
		if count[s] == 0 {
			return false
		}
		count[s]--
	}
	return true
}
