package services

// OpenViking 会话 capture(Phase2 spec §7.3 + 批次 1 spec §5.4):成功回合收尾旁路,
// 把本回合的用户消息与助手正文沉淀到 OpenViking(remember 受理 → 服务端
// Compress→Archive→Memory Extraction 全后台)。
//
// 纪律(与记忆抽取旁路同族):
//   - detached + 60s 超时 + recover,任何失败只 Warn 绝不影响 run;
//   - 仅成功回合(调用点在 agentAIRunSideEffectsAllowed 分支内),中断/
//     stopped/失败/僵尸迟返回不捕获——被丢弃的输出没有沉淀价值;
//   - 转录只取用户消息与助手正文:tool/approval/end 记录(env/headers 值
//     红线家族)与 thinking 内部推理不进 capture;
//   - <openviking-context> 标记块剥离防自吞(官方插件教训:recall 注入的
//     内容回灌会自我强化)。
//
// 传输:只使用注册表中本平台接线(oursReg)的 openviking 条目。BYO(registry) 态
// (注册表里是用户手写的、指向别处的条目)不沉淀——卡片写着「未接管」,对话就
// 不能被发往一个卡片没有确认过的服务。条目缺失/未启用/非本平台 = 静默跳过。
//
// 「写入成功」不再只看 HTTP 200:上游的 JSON-RPC error、result.isError、
// 「Nothing was committed」同样是 200,一律按 §5.4 的响应判定表分类计数——
// `capture committed` 只在服务端真正受理时出现。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

const (
	// openVikingCaptureTimeout 单次 capture 上传超时(spec §7.3:60s)。
	openVikingCaptureTimeout = 60 * time.Second
	// openVikingCaptureMaxContent 单条消息正文的截断上限(助手正文可能很长;
	// 记忆抽取吃的是要点,不是全文)。
	openVikingCaptureMaxContent = 32 * 1024
	// openVikingCaptureMaxResponse 响应体读取上限(防异常服务端把内存拖垮)。
	openVikingCaptureMaxResponse = 1 << 20
	// openVikingJSONRPCID remember 请求的 JSON-RPC id;SSE 响应按它匹配。
	openVikingJSONRPCID = 1
	// openVikingUnproductivePrefix 上游 v0.5.5「未产出」文案
	// (openviking/server/mcp_endpoint.py);上游改文案会退化为「受理」,已知。
	openVikingUnproductivePrefix = "Nothing was committed"
)

// openVikingContextBlockRe recall 注入标记块:接受任意属性、忽略大小写,含未闭合
// 首段(防拼接截断漏剥)。
var openVikingContextBlockRe = regexp.MustCompile(`(?is)<openviking-context\b[^>]*>.*?</openviking-context>|<openviking-context\b[^>]*>.*$`)

// openVikingAttachmentListRe 附件位置清单(agent_ai_tool.go 的
// agentAIAttachmentPromptSuffix 拼进提示的 UI 产物):自标记行起,到下一个空行
// 为止。其中是本机路径与 URL;内联的文本附件正文保留(属用户内容)。标记前的
// 空行一并吃掉,免得留下三四个连续换行。
var openVikingAttachmentListRe = regexp.MustCompile(`(?:\n\n|\n)?Attachments available for this request:\n(?:[^\n]+\n?)*`)

// openVikingProbeState §7.5 拨测状态:连续失败计数 + 当前健康位,由仪表盘卡
// (§7.7)与 integrations 报告(§7.5)消费。
var (
	openVikingProbeFails atomic.Int32
	openVikingProbeOK    atomic.Bool
)

// OpenVikingProbeHealthy 拨测读点:最近一次探针是否健康(未跑过=false)。
func OpenVikingProbeHealthy() bool { return openVikingProbeOK.Load() }

// OpenVikingProbeConsecutiveFails 拨测读点:当前连续失败次数。
func OpenVikingProbeConsecutiveFails() int32 { return openVikingProbeFails.Load() }

// openvikingCaptureAsync 成功回合收尾旁路入口(调用点 agent_ai_agentcore.go
// 成功分支,与 agentCoreMemoryExtractAsync 相邻)。userText/assistantOutput
// 任一非空才上传;内部全兜底,绝不 panic 外泄。
//
// 记忆总闸(spec §5.4(c)):seam 只在调用方 goroutine 读一次存局部值再传入——
// 测试会用 t.Cleanup 还原 seam,detached goroutine 内直接读在 -race 下成批报
// 竞态(仓内纪律,见 agentCoreMemoryExtractAsync)。为 false 时整个 capture 直接
// 返回(静默,非错误);接线不受总闸影响。
func openvikingCaptureAsync(sessionID, userText, assistantOutput string) {
	_ = openvikingCaptureAsyncDone(agentCoreMemoryEnabledFn(), sessionID, userText, assistantOutput)
}

// openvikingCaptureAsyncDone openvikingCaptureAsync 的可测本体:总闸值由调用方
// 传入,返回完成信号(goroutine 末尾 close;早退路径同步 close),测试用它替代
// sleep/轮询建立 happens-before。
func openvikingCaptureAsyncDone(memoryEnabled bool, sessionID, userText, assistantOutput string) chan struct{} {
	done := make(chan struct{})
	if !memoryEnabled {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				logger.Warn(fmt.Sprintf("openviking: capture panic recovered session=%s err=%v", sessionID, r))
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), openVikingCaptureTimeout)
		defer cancel()
		// 任何失败都只记录(openVikingRecordCapture 记计数 + Warn),绝不影响 run。
		openvikingCaptureRun(ctx, sessionID, userText, assistantOutput)
	}()
	return done
}

// openvikingCaptureRun capture 同步本体(测试注入点)。失败不返回 error——结论
// 全部进 capture_* 计数与 capture_last_error(卡片消费),调用方无需再处理。
func openvikingCaptureRun(ctx context.Context, sessionID, userText, assistantOutput string) {
	if !config.GetGlobalConfig().EffectiveOpenVikingEnabled() {
		return // 未启用:静默,非错误
	}
	if OpenVikingProbeConsecutiveFails() >= openVikingProbeFailMax {
		// spec §7.3 触发门「MCP 建连健康」:拨测判死(连续失败≥阈值)时静默
		// 跳过,恢复后自动续流。未跑过首探时(fails=0)不拦。
		return
	}
	endpoint, headers, ok := openvikingTransportFromRegistry()
	if !ok {
		return // 注册表无本平台条目(未接线/已卸载/BYO registry 未接管):静默
	}
	var messages []map[string]interface{}
	redacted := 0
	if c, n := openvikingCaptureContent(userText); c != "" {
		messages = append(messages, map[string]interface{}{"role": "user", "content": c})
		redacted += n
	}
	if c, n := openvikingCaptureContent(assistantOutput); c != "" {
		messages = append(messages, map[string]interface{}{"role": "assistant", "content": c})
		redacted += n
	}
	if len(messages) == 0 {
		return
	}
	res := openvikingRememberPost(ctx, endpoint, headers, messages)
	openVikingRecordCapture(sessionID, len(messages), redacted, res)
}

// openVikingRecordCapture 把一次 capture 的结论记进计数(spec §5.2 字段语义):
//   - accepted:capture_ok 加一、记 capture_last_at、分类 accepted、清空
//     capture_last_error,Info `capture committed`;
//   - unproductive:capture_unproductive 加一、分类 unproductive,Warn 一条;
//     capture_ok、capture_failed、capture_last_error 都不变;
//   - failed:capture_failed 加一、记 capture_last_error、分类 failed,Warn。
//
// 401 与 403 另发外部唤醒:托管 key 被吊销(purge 后)时,下一次 capture 就能
// 触发重新接线。日志里的 redacted=N 是上云前脱敏的命中数。
func openVikingRecordCapture(sessionID string, msgs, redacted int, res openVikingRememberResult) {
	tail := fmt.Sprintf("session=%s msgs=%d redacted=%d", sessionID, msgs, redacted)
	// 锁内只做计数更新并用 defer 解锁:这是进程级互斥量,panic 若跳过解锁,之后
	// 每次沉淀与状态读取都会死锁(仪表盘状态接口跟着挂)。
	func() {
		openVikingCaptureMu.Lock()
		defer openVikingCaptureMu.Unlock()
		rec := openVikingCaptureRec
		switch res.outcome {
		case openVikingCaptureUnproductive:
			rec.unproductive++
			rec.lastOutcome = openVikingCaptureUnproductive
		case openVikingCaptureAccepted:
			rec.ok++
			rec.lastAt = time.Now().UTC().Format(time.RFC3339)
			rec.lastOutcome = openVikingCaptureAccepted
			rec.lastError = ""
		default:
			rec.failed++
			rec.lastOutcome = openVikingCaptureFailed
			// 当前所有 failed 返回路径都带 err;这里只防后来者新增路径时漏带。
			if res.err != nil {
				rec.lastError = res.err.Error()
			}
		}
		openVikingCaptureRec = rec
	}()

	switch res.outcome {
	case openVikingCaptureUnproductive:
		logger.Warn(fmt.Sprintf("openviking: capture unproductive(服务端回复未产出记忆) %s", tail))
	case openVikingCaptureAccepted:
		logger.Info(fmt.Sprintf("openviking: capture committed %s", tail))
	default:
		logger.Warn(fmt.Sprintf("openviking: capture failed %s err=%v", tail, res.err))
	}
	if res.status == http.StatusUnauthorized || res.status == http.StatusForbidden {
		wakeOpenVikingHeal(openVikingWakeExternal)
	}
}

// openVikingStripUnclosedOptionsFence 剥未闭合的 aliang-options 围栏:开标签之后
// 不再出现任何闭合行(```)的块,从开标签起到文末整段剥除。围栏标签与
// extractUnclosedAgentAIOptionBlocks 同源,但这里不校验 JSON 形态、刻意更激进
// (上云内容宁可多剥,不留半截选项卡片)——散文里内联提到标签时,标签之后的尾巴
// 也会被一并剥掉,可接受。
func openVikingStripUnclosedOptionsFence(s string) string {
	tag := agentAIOptionFenceTag
	searchFrom := 0
	for {
		idx := strings.Index(s[searchFrom:], tag)
		if idx < 0 {
			return s
		}
		idx += searchFrom
		if !strings.Contains(s[idx+len(tag):], "\n```") {
			return s[:idx]
		}
		searchFrom = idx + len(tag)
	}
}

// openvikingCaptureContent 单条消息正文整备(spec §5.4(d),按序执行):
//  1. 剥 <openviking-context …> 块(任意属性、忽略大小写,含未闭合首段);
//  2. 剥 aliang-options 围栏块(闭合与未闭合;给手机的方案卡片用的 UI 产物);
//  3. 剥附件位置清单;
//  4. 密钥脱敏(规则表见 agent_openviking_redact.go);
//  5. 去空白、按上限截断(带截断标记,不静默丢尾)。
//
// 截断按 rune 边界切——按字节切会拦腰断 UTF-8,把非法字节序列上送服务端。
// 第二个返回值是脱敏命中数。
func openvikingCaptureContent(s string) (string, int) {
	s = openVikingContextBlockRe.ReplaceAllString(s, "")
	s = aliangOptionsBlockRe.ReplaceAllString(s, "")
	s = openVikingStripUnclosedOptionsFence(s)
	s = openVikingAttachmentListRe.ReplaceAllString(s, "")
	s, redacted := openVikingRedactSecrets(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return "", redacted
	}
	runes := 0
	for i := range s {
		if runes == openVikingCaptureMaxContent {
			return s[:i] + "\n…[截断]", redacted
		}
		runes++
	}
	return s, redacted
}

// openvikingTransportFromRegistry 从统一注册表取 openviking 条目的传输参数——
// 只认本平台接线的条目(spec §5.4(a))。BYO(registry) 态不沉淀;归属按 §5.5 的
// oursReg 判(带标记,或无标记但 URL 等于平台默认入口/目标端点——升级前写入的
// 存量条目没有标记,必须继续可用)。
func openvikingTransportFromRegistry() (string, map[string]string, bool) {
	home := mcpRegistryHome()
	reg, existed, err := aliangMCPRawEntryAt(aliangMCPRegistryPath(home), openVikingManagedServerName)
	if err != nil || !existed || !reg.enabled() || strings.TrimSpace(reg.URL) == "" {
		return "", nil, false
	}
	target := openVikingTargetEndpoint(config.GetGlobalConfig(), openVikingRecordLoad().lastEndpoint)
	if !openVikingRegistryEntryOurs(reg, target) {
		return "", nil, false
	}
	return reg.URL, reg.Headers, true
}

// openVikingRememberResult 一次 remember 调用的结论。
type openVikingRememberResult struct {
	outcome string // openVikingCaptureAccepted / Failed / Unproductive
	err     error  // failed 的原因
	status  int    // HTTP 状态码(401/403 触发唤醒);传输错误为 0
}

// openVikingJSONRPCResponse JSON-RPC 响应的最小解码形态。
type openVikingJSONRPCResponse struct {
	ID    interface{} `json:"id"`
	Error *struct {
		Code    int         `json:"code"`
		Message string      `json:"message"`
		Data    interface{} `json:"data"`
	} `json:"error"`
	Result *struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
}

// openVikingFirstResultText result.content 里第一段有文本的 content(去首尾空白)。
func (v openVikingJSONRPCResponse) openVikingFirstResultText() string {
	if v.Result == nil {
		return ""
	}
	for _, c := range v.Result.Content {
		if t := strings.TrimSpace(c.Text); t != "" {
			return t
		}
	}
	return ""
}

// openVikingFailText 取 result.content[0].text 前 200 字符;没有文本时用固定文案。
func (v openVikingJSONRPCResponse) openVikingFailText() string {
	if v.Result != nil && len(v.Result.Content) > 0 {
		if t := strings.TrimSpace(v.Result.Content[0].Text); t != "" {
			r := []rune(t)
			if len(r) > 200 {
				r = r[:200]
			}
			return string(r)
		}
	}
	return "服务端返回 isError 且无说明"
}

// openVikingJudgeResponse 对一个 JSON-RPC 响应按 §5.4 判定表的「error 对象 /
// isError / Nothing was committed / 受理」四行分类(传输与非 200 两行在调用处)。
func openVikingJudgeResponse(v openVikingJSONRPCResponse) openVikingRememberResult {
	switch {
	case v.Error != nil:
		msg := strings.TrimSpace(v.Error.Message)
		if msg == "" {
			msg = fmt.Sprintf("服务端返回 JSON-RPC error %d", v.Error.Code)
		}
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("remember rejected: %s", msg), status: http.StatusOK}
	case v.Result != nil && v.Result.IsError:
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("remember isError: %s", v.openVikingFailText()), status: http.StatusOK}
	case strings.HasPrefix(v.openVikingFirstResultText(), openVikingUnproductivePrefix):
		return openVikingRememberResult{outcome: openVikingCaptureUnproductive, status: http.StatusOK}
	case v.Result != nil:
		return openVikingRememberResult{outcome: openVikingCaptureAccepted, status: http.StatusOK}
	default:
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("响应体无法解析: 既无 result 也无 error"), status: http.StatusOK}
	}
}

// openVikingDecodeJSONRPC 解一个 JSON-RPC 响应对象;id 与本次请求不匹配返回 false。
func openVikingDecodeJSONRPC(raw []byte) (openVikingJSONRPCResponse, bool) {
	var v openVikingJSONRPCResponse
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return v, false
	}
	return v, fmt.Sprint(v.ID) == fmt.Sprint(openVikingJSONRPCID)
}

// openVikingResponseFromSSE 从 text/event-stream 里取 `data:` 行中 id 匹配的
// JSON-RPC 响应。
func openVikingResponseFromSSE(raw []byte) (openVikingJSONRPCResponse, bool) {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if v, ok := openVikingDecodeJSONRPC([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))); ok {
			return v, true
		}
	}
	return openVikingJSONRPCResponse{}, false
}

// openvikingRememberPost MCP JSON-RPC tools/call remember,按 §5.4 响应判定表
// 分类(spec §5.4(b))。请求头维持 `Accept: application/json, text/event-stream`;
// 响应体读取上限 1 MiB。
//
//	传输错误(超时、连不上) → 失败;非 200 → 失败(401/403 另发唤醒);
//	200 application/json 的 JSON-RPC error 对象 / isError → 失败;
//	200 text/event-stream:取 data: 行里 id 匹配的响应再按同样规则判;
//	200 受理但 result 文本以 Nothing was committed 开头 → 未产出;
//	200 能解析出 result 且不属于以上各条 → 受理;200 无法解析 → 失败(保守)。
func openvikingRememberPost(ctx context.Context, endpoint string, headers map[string]string, messages []map[string]interface{}) openVikingRememberResult {
	payload := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      openVikingJSONRPCID,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      "remember",
			"arguments": map[string]interface{}{"messages": messages},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("post %s: %w", endpoint, err)}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, openVikingCaptureMaxResponse))
	if resp.StatusCode != http.StatusOK {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("remember status %d", resp.StatusCode), status: resp.StatusCode}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	var v openVikingJSONRPCResponse
	var ok bool
	switch {
	case strings.Contains(ct, "text/event-stream"):
		v, ok = openVikingResponseFromSSE(raw)
	default:
		// 声明是 JSON(或没声明):先按整块 JSON 解;解不出再按 SSE 试——有的
		// 服务端在 200 上回 SSE 却不声明事件流类型。
		if v, ok = openVikingDecodeJSONRPC(raw); !ok {
			v, ok = openVikingResponseFromSSE(raw)
		}
	}
	if !ok {
		return openVikingRememberResult{outcome: openVikingCaptureFailed, err: fmt.Errorf("响应体无法解析"), status: resp.StatusCode}
	}
	return openVikingJudgeResponse(v)
}

// ---------------------------------------------------------------------------
// §7.5 观测拨测:每 10 分钟轻探 /health;连续 3 次失败置「不可达」(edge 触发
// Warn 一次)。不做自动关停——静默降级是特性,但要可见。
// ---------------------------------------------------------------------------

const (
	openVikingProbeInterval = 10 * time.Minute
	openVikingProbeTimeout  = 5 * time.Second
	openVikingProbeFailMax  = 3
)

var openVikingProbeStart sync.Once

// StartOpenVikingProbe 启动拨测循环(boot 挂点;进程级一次)。首探即时(不等
// 首个 10m tick——否则前 10 分钟卡面恒「未探测」,审计批补)。每轮走
// openvikingPeriodicTick:拨测 + 周期 ticker 的唤醒条件。
func StartOpenVikingProbe() {
	openVikingProbeStart.Do(func() {
		go func() {
			openvikingPeriodicTick()
			ticker := time.NewTicker(openVikingProbeInterval)
			defer ticker.Stop()
			for range ticker.C {
				openvikingPeriodicTick()
			}
		}()
	})
}

// openvikingProbeHealthURL 由 MCP 入口推导健康端点:去尾斜杠、剥 /mcp 后缀、
// 拼 /health(顺序不可换,否则尾斜杠形态剥不掉后缀)。
func openvikingProbeHealthURL(endpoint string) string {
	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	base = strings.TrimSuffix(base, "/mcp")
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/health"
}

// openvikingProbeTick 单轮拨测(测试注入点):未启用/无本平台条目 → 状态复位跳过。
// 只更新状态,不发唤醒——自愈循环每次尝试之后与 apply 的异步拨测都调它;唤醒
// 条件只在 openvikingPeriodicTick(周期 ticker)里评估,防「失败 → 拨测发现未
// 对齐 → 唤醒 → 重试」自激成环。
func openvikingProbeTick() {
	if !config.GetGlobalConfig().EffectiveOpenVikingEnabled() {
		openVikingProbeFails.Store(0)
		openVikingProbeOK.Store(false)
		return
	}
	endpoint, _, ok := openvikingTransportFromRegistry()
	if !ok {
		openVikingProbeFails.Store(0)
		openVikingProbeOK.Store(false)
		return
	}
	healthURL := openvikingProbeHealthURL(endpoint)
	if healthURL == "" {
		return
	}
	client := &http.Client{Timeout: openVikingProbeTimeout}
	resp, err := client.Get(healthURL)
	if err == nil {
		resp.Body.Close()
	}
	healthy := err == nil && resp != nil && resp.StatusCode == http.StatusOK
	if healthy {
		if openVikingProbeFails.Load() >= openVikingProbeFailMax {
			logger.Info("openviking: probe recovered (连续失败后恢复)")
		}
		openVikingProbeFails.Store(0)
		openVikingProbeOK.Store(true)
		return
	}
	fails := openVikingProbeFails.Add(1)
	openVikingProbeOK.Store(false)
	if fails == openVikingProbeFailMax {
		logger.Warn(fmt.Sprintf("openviking: probe unreachable (连续 %d 次失败,仪表盘置红;不做自动关停)", fails))
	}
}
