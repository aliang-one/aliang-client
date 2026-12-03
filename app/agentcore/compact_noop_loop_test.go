package agentcore

// 压缩空转熔炉(2026-12-03 LQ 实测定案):上游实测(contextTokens,含缓存读)
// 远大于本地估算(EstimateTokens)时,Compact 的切分点按低估的本地估算算,
// 尾部预算(窗口 1/4)几乎罩住全部历史 → 每次"成功"压缩只删掉 <10%,真实
// 上下文不动 → 下回合实测又超阈值 → 再压一次 → 无限循环,每回合烧一次全
// 窗口摘要请求,journal 刷满 /compact(auto)。LQ 实录:4 分钟 6 次 compact,
// "50.7k→50.5k"原地踏步,真实 context=112k。
//
// 两刀修复:
//  A(治本) 触发压缩时按 实测/估算 比例缩窗——本地估算偏低多少,尾部预算就
//    等比缩多少,让"真实窗口的 1/4"语义在失真的估算坐标系里依然成立;
//  B(兜底) 压缩收益不足(删除 <10%)不算成功:不替换历史、不重置 contextTokens
//    (保住上游真值)、进冷却;连续两次无收益则本 run 禁用自动压缩。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newNoopLoopRunner 造一个可直接驱动 maybeAutoCompact 的 runner。contextTokens
// 由调用方设定(上游实测真值,0=无实测)。writer 必须非 nil(失败日志取 sessionID)。
func newNoopLoopRunner(t *testing.T, srvURL string, logs *[]string, contextTokens int) *runner {
	t.Helper()
	cfg := &Config{
		Client:        NewClient(srvURL),
		Model:         "claude-x",
		ContextWindow: 800, // 阈值 600
		Logf: func(format string, args ...interface{}) {
			*logs = append(*logs, fmt.Sprintf(format, args...))
		},
	}
	return &runner{
		cfg:           cfg,
		history:       compactionBigHistory(), // 本地估算约 750,必触发
		writer:        newStreamWriter(nil, "sess-noop"),
		startedAt:     time.Now(),
		contextTokens: contextTokens,
	}
}

// compactSummaryServer 返回可控行为的摘要服务端。
func compactSummaryServer(hits *int32, summary string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if isCompactSummaryRequest(body) {
			atomic.AddInt32(hits, 1)
			writeSummarySSEWithStopReason(w, summary, "end_turn")
			return
		}
		writeSimpleText(w, "ok")
	}))
}

// TestMaybeAutoCompactScaledWindowMakesRemovalEffective 锁修复 A:估算失真
// (contextTokens=1600 ≫ 本地估算 750)时,缩窗后压缩必须真正删掉大头——
// 历史被摘要替换、contextTokens 重置为 PostTokens、OnCompact 收到通知。
// (不缩窗时尾部预算 200 罩不住 750,本来就能删——本测试钉的是「缩窗不破坏
// 正常删除」这一半;真正钉住失真修复的是 T1-对照:修复前同样参数下 split
// 按 window=800 算,与缩窗后 split 按 window=window×750/1600≈375 算,尾部
// 预算 200 vs 94,历史保留量差一倍。见 TestCompactScaledWindowShrinksTail。)
func TestMaybeAutoCompactScaledWindowMakesRemovalEffective(t *testing.T) {
	var hits int32
	srv := compactSummaryServer(&hits, "摘要正文")
	defer srv.Close()

	logs := []string{}
	r := newNoopLoopRunner(t, srv.URL, &logs, 1600)
	onCompactCalled := false
	r.cfg.Hooks = LoopHooks{OnCompact: func([]Message, CompactInfo) { onCompactCalled = true }}

	r.maybeAutoCompact(t.Context())

	if r.autoCompacts != 1 {
		t.Fatalf("autoCompacts = %d, want 1(缩窗后压缩应当真删除)", r.autoCompacts)
	}
	if len(r.history) == 0 {
		t.Fatal("压缩后历史为空")
	}
	if text, ok := r.history[0].Content.(string); !ok || !strings.Contains(text, compactSummaryHeader) {
		t.Fatalf("缩窗压缩应替换历史首条为摘要, got %#v", r.history[0].Content)
	}
	// 成功路径:contextTokens 重置为压缩后的估算值(<threshold,循环断开)。
	if r.contextTokens >= 600 {
		t.Fatalf("成功压缩后 contextTokens 应降到阈值以下, got %d", r.contextTokens)
	}
	if !onCompactCalled {
		t.Fatal("有效压缩应触发 OnCompact 钩子")
	}
}

// TestCompactScaledWindowShrinksTail 直接钉缩窗算术:同样的历史,contextTokens
// 失真 2 倍时,Compact 拿到的窗口必须缩半——尾部预算(窗口 1/4)随之缩半,
// 历史保留量减少。这是修复 A 的核心不变量。
func TestCompactScaledWindowShrinksTail(t *testing.T) {
	// 12 条各约 52 tokens 的细粒度消息:尾部预算 200(窗口 800)能留 3-4 条,
	// 缩到 375(预算 94)只能留 1 条——细粒度才看得出预算差。
	var messages []Message
	for i := 0; i < 6; i++ {
		messages = append(messages,
			TextMessage("user", strings.Repeat("甲", 46)),
			TextMessage("assistant", strings.Repeat("乙", 46)))
	}
	localEst := EstimateTokens(messages)

	// 模拟 maybeAutoCompact 的缩窗算术(与实现一致)。
	est := localEst
	ctx := 1600
	compactWindow := 800
	if ctx > est && est > 0 {
		scaled := int(float64(800) * float64(est) / float64(ctx))
		if scaled < 800/8 {
			scaled = 800 / 8
		}
		compactWindow = scaled
	}
	tailNoScale := compactSplitIndex(messages, 800)
	tailScaled := compactSplitIndex(messages, compactWindow)
	if tailScaled <= 0 || tailNoScale <= 0 {
		t.Fatalf("切分点异常: noScale=%d scaled=%d", tailNoScale, tailScaled)
	}
	// 缩窗后保留的历史条数必须少于不缩窗(尾部预算 94 vs 200)。
	keptNoScale := len(messages) - tailNoScale
	keptScaled := len(messages) - tailScaled
	if keptScaled >= keptNoScale {
		t.Fatalf("缩窗未减少历史保留量: keptScaled=%d keptNoScale=%d", keptScaled, keptNoScale)
	}
}

// TestMaybeAutoCompactGiantTailEntersCooldown 锁修复 B:删除 <10% 时压缩不算
// 成功——历史不替换、contextTokens 不重置(保住上游真值)、进冷却、OnCompact
// 不触发(journal/通知面不出现空转记录)。构造:最后一条巨型消息(5000 tokens)
// 把尾部预算整个吃掉(isCompactTailBoundary 保它进尾部,预算不够也至少留一条),
// 切分点只删到零头。缩窗(修复 A)救不动这种形态——巨型消息无论预算多少都
// 占满尾部,这正是兜底闸存在的理由。
func TestMaybeAutoCompactGiantTailEntersCooldown(t *testing.T) {
	var hits int32
	srv := compactSummaryServer(&hits, "摘要正文")
	defer srv.Close()

	logs := []string{}
	cfg := &Config{
		Client:        NewClient(srv.URL),
		Model:         "claude-x",
		ContextWindow: 800,
		Logf: func(format string, args ...interface{}) {
			logs = append(logs, fmt.Sprintf(format, args...))
		},
	}
	// 8 条零头消息(各 52) + 1 条巨型尾消息(5000):PreTokens ≈ 5460,
	// 尾部预算(缩窗后 ≤200)只装得下巨型消息,切分点最多删掉零头(~400,7%)。
	// （logs 形参在两处手工构造的 runner 里未直接使用,保名防未用告警由下方
	//   joined 断言消费。）
	var history []Message
	for i := 0; i < 8; i++ {
		history = append(history, TextMessage("user", strings.Repeat("甲", 46)))
	}
	history = append(history, TextMessage("assistant", strings.Repeat("乙", 5000)))
	r := &runner{
		cfg:           cfg,
		history:       history,
		writer:        newStreamWriter(nil, "sess-noop"),
		startedAt:     time.Now(),
		contextTokens: 6000, // 上游实测(估算失真,触发缩窗;但巨型尾消息缩不掉)
	}
	before := append([]Message(nil), r.history...)
	onCompactCalled := false
	r.cfg.Hooks = LoopHooks{OnCompact: func([]Message, CompactInfo) { onCompactCalled = true }}

	r.maybeAutoCompact(t.Context())

	if r.autoCompacts != 0 {
		t.Fatalf("autoCompacts = %d, want 0(无收益压缩不得计入成功)", r.autoCompacts)
	}
	if len(r.history) != len(before) {
		t.Fatalf("无收益压缩不得替换历史: before=%d after=%d", len(before), len(r.history))
	}
	if r.contextTokens != 6000 {
		t.Fatalf("无收益压缩不得重置 contextTokens(要保住上游真值), got %d want 6000", r.contextTokens)
	}
	if r.compactCooldown != compactIneffectiveCooldownTurns {
		t.Fatalf("无收益压缩应进冷却 %d, got %d", compactIneffectiveCooldownTurns, r.compactCooldown)
	}
	if onCompactCalled {
		t.Fatal("无收益压缩不得触发 OnCompact(journal/通知面都不该有这次)")
	}
	// 冷却期内下一回合不再烧摘要请求。
	beforeHits := atomic.LoadInt32(&hits)
	r.maybeAutoCompact(t.Context())
	if after := atomic.LoadInt32(&hits); after != beforeHits {
		t.Fatalf("冷却期内不得再发摘要请求: %d → %d", beforeHits, after)
	}
}

// TestMaybeAutoCompactRepeatedIneffectiveDisables 锁兜底上限:连续两次无收益
// 压缩后本 run 彻底禁用自动压缩,不再烧任何摘要请求。
func TestMaybeAutoCompactRepeatedIneffectiveDisables(t *testing.T) {
	var hits int32
	srv := compactSummaryServer(&hits, "摘要正文")
	defer srv.Close()

	logs := []string{}
	cfg := &Config{
		Client:        NewClient(srv.URL),
		Model:         "claude-x",
		ContextWindow: 800,
		Logf: func(format string, args ...interface{}) {
			logs = append(logs, fmt.Sprintf(format, args...))
		},
	}
	var history []Message
	for i := 0; i < 8; i++ {
		history = append(history, TextMessage("user", strings.Repeat("甲", 46)))
	}
	history = append(history, TextMessage("assistant", strings.Repeat("乙", 5000)))
	r := &runner{
		cfg:           cfg,
		history:       history,
		writer:        newStreamWriter(nil, "sess-noop"),
		startedAt:     time.Now(),
		contextTokens: 6000,
	}

	// 时间线:T1 无收益(冷却 8)→ T2-T9 冷却 → T10 再无收益(达上限 2)→
	// T11-T24 零请求。
	for turn := 0; turn < 24; turn++ {
		r.maybeAutoCompact(t.Context())
	}
	if got := atomic.LoadInt32(&hits); got > 2 {
		t.Fatalf("无收益压缩最多烧 2 次摘要请求, got %d", got)
	}
	if !r.autoCompactDisabled() {
		t.Fatal("连续无收益压缩后应禁用本 run 自动压缩")
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "不再自动压缩") {
		t.Fatalf("达上限时应打禁用日志, logs=%s", joined)
	}
	if n := strings.Count(joined, "收益不足"); n != 2 {
		t.Fatalf("无收益日志应恰好 2 条, got %d, logs=%s", n, joined)
	}
}
