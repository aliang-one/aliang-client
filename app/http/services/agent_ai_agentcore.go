package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/shlex"

	"aliang.one/nursorgate/app/agentcore"
	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/logger"
	auth "aliang.one/nursorgate/processor/auth"
	"aliang.one/nursorgate/processor/config"
	"aliang.one/nursorgate/processor/ratelimitwin"
	"aliang.one/nursorgate/processor/tcp"
)

// 内置内核（provider = "agentcore"）的宿主侧接线。
//
// 内核（app/agentcore）禁止 import 本包，所有与宿主状态耦合的能力——出网地址、
// shell 策略、只读围栏、审批——都在这里实现后以窄接口注入。内核自己只负责
// 「跑 agent loop + 发 Claude stream-json 帧」，因此本文件之外没有第二个地方
// 需要知道 provider=="agentcore" 的分支。

// agentCoreDefaultBaseURL 是平台 AI 代理的地址。56432 由 core/owner 进程持有，
// 任何回环:56432 的连接都会被 shouldForceAliangRoute 强制路由到 aliang 隧道，
// 由 relay 层注入 Authorization-Inner。走这条路不需要我们自己管凭据。
const agentCoreDefaultBaseURL = "http://127.0.0.1:56432"

// 模型 id 的唯一权威来源是手机（会话设置里选的那个）。本机不再持有任何
// 「兜底模型」，因此这里没有 const——但下面这段结论要留住，它是手机侧
// MODEL_PRESETS_BY_PROVIDER 里 agentcore 条目的依据：
//
//   - 必须是一个**本账号组真能路由**的 id。曾经写过 claude-sonnet-4-5（真实
//     Anthropic id，指望网关做 model mapping），实测该组对 claude-* 一律返回
//     model_not_found，只有 glm-* 通。
//   - 视觉能力：2026-10-26 实测（容器内真出网，四象限四色图按 左上/右上/
//     左下/右下 提问）glm-5.3 与 glm-5.3-flash[1m] 是真视觉（4/4 全对，5.3
//     甚至自己读出 PNG 的 8×8 尺寸），而 glm-5.2 全盲——洋红纯色图答「棕色」，
//     损坏图它自己说「只提供了一个图片的URL链接」。图片附件走 image 块直达
//     模型，所以手机侧可选模型里必须至少有一个看得见图的。
//   - `[1m]` 后缀 = 1M 上下文窗口。手机没选窗口时，模型自带窗口就是上限。
//
// 与 PhoneServer 的 SEED_PROVIDER_CATALOG、手机 MODEL_PRESETS_BY_PROVIDER
// 的 agentcore 条目保持同一套 id。

// agentCoreSettingsEnv 从 ~/.claude/settings.json 的 env 块里取一个值。
// 与 claudeAuthEnvOverlay（agent_ai.go）同一套查找口径：先看子进程 env，
// 再看 settings.json——quick-setup 写的 ANTHROPIC_BASE_URL 就落在后者。
func agentCoreSettingsEnv(key string) string {
	home := agentHome()
	if home == "" {
		return ""
	}
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		// 不存在/不可读：没有可回退的东西，静默。
		return ""
	}
	var settings struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		logger.Warn(fmt.Sprintf("agentcore: 无法解析 settings %s: %v", settingsPath, err))
		return ""
	}
	return strings.TrimSpace(settings.Env[key])
}

// agentCoreEnvOrSettings 按「子进程 env → settings.json」的顺序取一个值。
func agentCoreEnvOrSettings(key string) string {
	if v, ok := agentChildProcessEnvValue(key); ok {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return agentCoreSettingsEnv(key)
}

// agentCoreGetUserAPIKeysFn 是取用户 API key 列表的入口（测试可替换）。
var agentCoreGetUserAPIKeysFn = auth.GetUserAPIKeys

// 内核 key 缓存。user-center 是网络调用（分页拉全量），不能每轮 run 都打。
// 成功缓存 30 分钟；失败只缓存 1 分钟——既不让一次网络抖动把用户钉在无 key
// 状态半小时，也不让每轮 run 都去重打。
var (
	agentCoreTokenMu     sync.Mutex
	agentCoreTokenCache  string
	agentCoreTokenExpiry time.Time
)

const (
	agentCoreTokenCacheTTL     = 30 * time.Minute
	agentCoreTokenFailCacheTTL = time.Minute
)

// agentCoreGetEndpointServiceFn 是内核出口解析取 endpoint registry 单例的
// 入口（测试可替换）。生产恒 GetEndpointService；单例 sync.Once 构造失败会
// 缓存 nil，测试无法重置，故经此 var 注入独立 service（形状对齐
// agentCoreGetUserAPIKeysFn）。
var agentCoreGetEndpointServiceFn = GetEndpointService

// ---- 内核出口解析（spec 二期 2026-11-27 §5.0：每 run 单次解析；§9：旧字段硬退役）----
//
// 一期的形态是三个解析点（BaseURL/AuthToken/EnsureUpstream）各自调
// agentCoreSelectEndpoint（4+ 个独立 Select 调用点）；二期收拢为「run 开始解析
// 一次拿整行」：agentCoreRunEgress → Acquire per-run → 行经
// agentCoreBaseURLFromRow / agentCoreAuthTokenFromRow / agentCoreEnsureUpstreamForRow
// 传给出网构造，OnRequestError 闭包按行 id 上报失败（§5.3a）。
//
// 旧字段 customer.agentcore_llm（一期显式端点层）在 4c 硬退役（§9）：出网只认
// registry 出口解析，旧字段永不驱动出网（新不变量 17）；存量配置命中时首次
// 解析打一条幂等 Warn（agentCoreWarnLegacyLLMIgnored）。
//
// 无参旧函数（agentCoreBaseURL / agentCoreAuthToken / agentCoreEnsureUpstream）
// 保留为兼容壳：内部自行解析一次（粘性键空串、无 run 级副作用），供存量测试
// 与非 run 的轻量调用点（/compact、memory extract）使用。run 路径必须走
// agentCoreRunEgress 的单次解析结果。

// kernelEndpointResolverFn 宿主取内核出口解析器（kernel_endpoint_resolver.go）。
// 生产按 svc 单例惰性建一份（粘性 map 随进程存续）；svc 指针变化（测试换注入）
// 时重建——粘性绑定随旧 svc 丢弃属可接受代价，注册表换实例只在测试发生。svc
// 为 nil（GetEndpointService 构造失败）返回 nil，调用方判 nil 落 env/settings
// 继承链，不允许 panic。
var (
	kernelEndpointResolverMu     sync.Mutex
	sharedKernelEndpointResolver *kernelEndpointResolver
)

var kernelEndpointResolverFn = func() *kernelEndpointResolver {
	kernelEndpointResolverMu.Lock()
	defer kernelEndpointResolverMu.Unlock()
	svc := agentCoreGetEndpointServiceFn()
	// svc 为 nil 时显式清空缓存并返回 nil——不能把 nil 指针传给
	// newKernelEndpointResolver：形参是 kernelEndpointSvc 接口，nil
	// *EndpointService 装进接口后 != nil（typed-nil 陷阱），构造出的 resolver
	// 会在第一次 egressRow 读取时对 nil 接收者解引用。
	if svc == nil {
		sharedKernelEndpointResolver = nil
		return nil
	}
	if sharedKernelEndpointResolver == nil || sharedKernelEndpointResolver.svc != svc {
		sharedKernelEndpointResolver = newKernelEndpointResolver(svc, nil)
	}
	return sharedKernelEndpointResolver
}

// agentCoreResolveEndpointRow 解析一次并返回整行——无并发闸/打点等 run 级副作用
// 的轻量形态，供 /compact、memory extract 与兼容壳使用：
//   - registry 缺失 / 解析失败 → nil，调用方落继承链（与一期 Select 失败降级
//     同语义）。ErrKernelEgressRateLimited（出口限流）在这里同样降级为 nil +
//     继承链：它是 run 路径的硬错误（agentCoreRunEgress 透传），轻量调用点
//     （摘要/记忆提取）不该因出口限流拒绝工作——限流不是失败，Warn 措辞
//     单独区分（4b 评审 Finding 4），避免误读成解析故障。
//
// stickyKey 是粘性键：对话 run 与 /compact 用 session id（同会话黏同一行），
// memory extract 用 projectPath（spec §5.0 第 4 调用点：同项目黏同一行）；空串
// 跳过粘性。model 为空表示跳过模型过滤（探测/摘要先于模型抽取的合法形态）。
func agentCoreResolveEndpointRow(stickyKey, model string) *config.LLMEndpoint {
	agentCoreWarnLegacyLLMIgnored()
	r := kernelEndpointResolverFn()
	if r == nil {
		return nil
	}
	res, err := r.Resolve(stickyKey, model)
	if err != nil {
		if errors.Is(err, ErrKernelEgressRateLimited) {
			agentCoreResolveWarnFn("agentcore: 出口限流中，轻量调用回落继承链（" + err.Error() + "）")
			return nil
		}
		agentCoreResolveWarnFn(fmt.Sprintf("agentcore: 内核出口解析失败(%v)，出网回落 env/settings 继承链", err))
		return nil
	}
	return res.Endpoint
}

// agentCoreResolveWarnFn 轻量解析降级告警出口（测试替换观测；生产=logger.Warn）。
var agentCoreResolveWarnFn = func(msg string) { logger.Warn(msg) }

// ---- 旧内核端点配置退役告警（spec 二期 §9）------------------------------------
//
// customer.agentcore_llm（一期显式端点层）已硬退役：出网只认 endpoint registry
// 出口解析，该字段不再有任何行为影响。存量用户配置里可能还留着 enabled=true
// ——首次任一解析点被触达时打一条 Warn 告知「已忽略」，幂等（进程内只打一次，
// 防每 run 刷屏）。配置清除后 Warn 自然停发；一期起 UI 卡片删除后用户无 UI
// 手段清空旧值（spec §9 评审修正⑥：接受存量 Warn 长期存在，仅日志噪音）。

// agentCoreLegacyLLMWarnMsg 退役告警文案（用户可读懂「为什么配置不生效了」）。
const agentCoreLegacyLLMWarnMsg = "agentcore: 旧内核端点配置已忽略，出网走 endpoint 管理（customer.agentcore_llm 已退役）"

// agentCoreLegacyLLMWarnHook 告警出口（测试替换观测；生产=logger.Warn）。
var agentCoreLegacyLLMWarnHook = func(msg string) { logger.Warn(msg) }

var (
	agentCoreLegacyLLMWarnMu     sync.Mutex
	agentCoreLegacyLLMWarnedOnce bool
)

// agentCoreWarnLegacyLLMIgnored 解析点进门检查：旧字段仍在配置里 → 打一次
// Warn（幂等）。未配置时不消耗幂等闸——用户中途清掉再配回来仍会提醒一次，
// 语义正确（配置回来了就该再提醒一次）。
func agentCoreWarnLegacyLLMIgnored() {
	if config.GetGlobalConfig().EffectiveAgentCoreLLM() == nil {
		return
	}
	agentCoreLegacyLLMWarnMu.Lock()
	defer agentCoreLegacyLLMWarnMu.Unlock()
	if agentCoreLegacyLLMWarnedOnce {
		return
	}
	agentCoreLegacyLLMWarnedOnce = true
	agentCoreLegacyLLMWarnHook(agentCoreLegacyLLMWarnMsg)
}

// resetAgentCoreLegacyLLMWarnForTest 仅供测试：复位幂等闸。
func resetAgentCoreLegacyLLMWarnForTest() {
	agentCoreLegacyLLMWarnMu.Lock()
	defer agentCoreLegacyLLMWarnMu.Unlock()
	agentCoreLegacyLLMWarnedOnce = false
}

// agentCoreEgressAcquireAttempts 是 Acquire 排队超时后的重选上限（§5.2：满/
// 超时在解析层 exclude 重选而非 run 内等待）。每轮 exclude 一行，上限兜住
// 「全部候选并发都满」的收敛：耗尽后终止 run 给明确文案，不再硬等。
const agentCoreEgressAcquireAttempts = 4

// agentCoreRunEgress 是 run 路径的解析+并发闸入口（§5.0/§5.2/§5.4/§5.7）：
// 每 run 单次解析 → 命中行 Acquire 一个 run 级槽位（run 内多次 LLM 请求共享，
// 防 3×Acquire 自膨胀污染层内负载信号）→ MarkUsed 打点。model 为空合法（解析
// 发生在模型抽取之前，跳过模型过滤——评审修正⑪）。
//
// 返回 (row, release, err)：
//   - err 非空 = 出口限流（§5.4 本地错误，含恢复时刻，不 failover 不硬打）或
//     全部候选并发排队超时——宿主终止 run，错误透传给用户；
//   - row == nil（registry 缺失/解析失败）→ 继承链，release 恒 nil；
//   - 成功时 release 非 nil，宿主必须 defer（run 终结全路径：成功/失败/取消/
//     panic——defer 语义）。
func agentCoreRunEgress(sessionID, model string) (*config.LLMEndpoint, func(), error) {
	agentCoreWarnLegacyLLMIgnored()
	r := kernelEndpointResolverFn()
	if r == nil {
		return nil, nil, nil
	}
	var excluded []string
	for attempt := 0; attempt < agentCoreEgressAcquireAttempts; attempt++ {
		res, err := r.Resolve(sessionID, model, excluded...)
		if err != nil {
			if errors.Is(err, ErrKernelEgressRateLimited) {
				return nil, nil, err // §5.4：不发请求，宿主把本地错误透传给用户
			}
			logger.Warn(fmt.Sprintf("agentcore: 内核出口解析失败(%v)，出网回落 env/settings 继承链", err))
			return nil, nil, nil
		}
		row := res.Endpoint
		// maxConcurrency=0：按行 max_concurrency（仍 0 = 不限并发，不建闸）。
		release, aerr := r.Acquire(row, 0)
		if aerr == nil {
			agentCoreMarkUsedRow(r, row)
			return row, release, nil
		}
		// §5.2：排队超时不算 endpoint 失败（不动健康/计数），exclude 该行重选
		// ——下一轮解析天然命中下一候选或 builtin 兜底。
		logger.Warn(fmt.Sprintf("agentcore: 内核出口 %s 并发排队失败(%v)，exclude 后重选", row.ID, aerr))
		excluded = append(excluded, row.ID)
	}
	return nil, nil, fmt.Errorf("endpoint: 可用 endpoint 并发已满（连续 %d 次排队超时），请稍后重试或调高 endpoint 的 max_concurrency",
		agentCoreEgressAcquireAttempts)
}

// agentCoreMarkUsedRow 解析命中打点（§5.7）：last_used_at 窄写，builtin 兜底行
// 命中同样打点（builtin 可为选中行）。经 resolver 持有的 svc（与选中同源），
// mock 注入（测试假 svc）没有具体类型则跳过——打点是观测列，不拦路由。
func agentCoreMarkUsedRow(r *kernelEndpointResolver, row *config.LLMEndpoint) {
	if row == nil {
		return
	}
	if es, ok := r.svc.(*EndpointService); ok && es != nil {
		es.MarkUsed(row.ID)
	}
}

// agentCoreRequestErrorReporter 把内核 OnRequestError 缝接到 endpoint registry
// （§5.3a）：内核最终失败（不再重试，含 401/402 不可重试与重试耗尽）按选中行
// id 落 ReportFailure；429 用响应头解析冷却截止 until（§5.5，ratelimitwin）。
// status<=0（连接层失败/2xx 体内信封）按普通失败上报——TCP/协议层失败也要能
// 进摘除计数。
//
// builtin 行与 nil row 返回 nil：builtin/继承链流量走 56432 回环代理，失败由
// 路由层的失败上报缝观测（endpoint_router.go），宿主再报一次会对同一行双计数；
// nil row 是解析降级（行未知），无从上报。
func agentCoreRequestErrorReporter(row *config.LLMEndpoint) func(int, http.Header) {
	if row == nil || row.Builtin {
		return nil
	}
	return func(status int, headers http.Header) {
		svc := agentCoreGetEndpointServiceFn()
		if svc == nil {
			logger.Warn(fmt.Sprintf("agentcore: 上游失败 status=%d 但 endpoint registry 不可用，失败上报丢弃", status))
			return
		}
		until := int64(0)
		if status == http.StatusTooManyRequests {
			until = ratelimitwin.Parse(status, headers)
		}
		svc.ReportFailure(row.ID, status, fmt.Sprintf("内核最终失败(status=%d)", status), until)
	}
}

// agentCoreBaseURLFromRow 读已解析行的出网地址（§5.0：解析一次，行随调用链
// 传递，各解析点不再各自 Select）。旧字段 EffectiveAgentCoreLLM 已退役
// （spec 二期 §9：旧字段永不驱动出网，新不变量 17）；row == nil 或 builtin
// （空 base_url = 平台隧道）落继承链（env 回环 → 默认），与一期行为逐字
// 对齐——只有 BYO 行才把出网地址从 56432 改写出去。
func agentCoreBaseURLFromRow(row *config.LLMEndpoint) string {
	// 回环闸只拦**继承链**里意外带进来的远端地址;registry BYO 行是用户在
	// 仪表盘里显式登记的,远端属知情行为(Validate 白名单)。
	if row != nil && !row.Builtin {
		if base := strings.TrimSpace(row.BaseURL); base != "" {
			return base
		}
		// 空 base_url 的 BYO 行(Validate 允许,非内置不强制):当没配过,落继承链。
	}
	if v := agentCoreEnvOrSettings("ANTHROPIC_BASE_URL"); v != "" {
		if agentCoreIsLoopbackBase(v) {
			return v
		}
		logger.Warn(fmt.Sprintf(
			"agentcore: ANTHROPIC_BASE_URL=%s 非回环地址，内核改走 %s 平台代理",
			v, agentCoreDefaultBaseURL))
	}
	return agentCoreDefaultBaseURL
}

// agentCoreAuthTokenFromRow 读已解析行的用户 API key。取值顺序：已解析 BYO 行
// 的 api_key（builtin 行空 key = 平台隧道走登录态，落继承链）→
// ANTHROPIC_AUTH_TOKEN（子进程 env → ~/.claude/settings.json）→ user-center
// key 列表（带缓存）。旧字段显式 key 已退役（spec 二期 §9），不再参与取值。
// 回环 BYO 行允许空 key（Validate 口径）：凭据落继承链。两条链都拿不到返回
// 空串，内核照旧出网（见 agentCoreAuthToken 旧注释：为什么必须带用户 key）。
func agentCoreAuthTokenFromRow(row *config.LLMEndpoint) string {
	if row != nil && !row.Builtin {
		if key := strings.TrimSpace(row.APIKey); key != "" {
			return key
		}
	}
	if v := agentCoreEnvOrSettings("ANTHROPIC_AUTH_TOKEN"); v != "" {
		return v
	}
	return agentCoreCachedUserAPIKey()
}

// ---- 兼容壳（一期签名）：内部解析一次再读行 ----------------------------------
//
// run 路径必须用 agentCoreRunEgress 的单次解析结果（§5.0），本组壳只服务存量
// 测试与非 run 的轻量调用点。粘性键空串（不黏）。

// agentCoreBaseURL 解析出网地址（兼容壳）。
func agentCoreBaseURL() string {
	return agentCoreBaseURLFromRow(agentCoreResolveEndpointRow("", ""))
}

// agentCoreAuthToken 解析内核出网要带的用户 API key（兼容壳）。
func agentCoreAuthToken() string {
	return agentCoreAuthTokenFromRow(agentCoreResolveEndpointRow("", ""))
}

// agentCoreAuthToken 为什么必须带用户 key（历史决策，一期 2026-11 定案）：网关
// /v1/messages 的 key 解析有两条路——请求自带用户的 key 就直接用它
// （source=user-api-key，不做分组门禁）；不带才落到 anthropic-duration 分组的
// 兜底 key。实测新账号（allowed_groups 只有 default）在兜底路径上必得
//
//	group "anthropic-duration" not available for platform "anthropic"
//
// 而 CLI provider 因为 quick-setup 把 ANTHROPIC_AUTH_TOKEN 写成了用户自己的
// {{api_key}}，一直走的是第一条路。内核要与 CLI 同口径，否则「装了客户端就能
// 直接对话」这个承诺对新用户不成立。

func agentCoreCachedUserAPIKey() string {
	agentCoreTokenMu.Lock()
	defer agentCoreTokenMu.Unlock()
	if time.Now().Before(agentCoreTokenExpiry) {
		return agentCoreTokenCache
	}

	key, err := agentCoreFetchUserAPIKey()
	ttl := agentCoreTokenCacheTTL
	if err != nil {
		logger.Warn(fmt.Sprintf("agentcore: 取用户 API key 失败，本轮不带凭据: %v", err))
	}
	if err != nil || key == "" {
		// 没有可用 key 与失败同价：都用短 TTL，等环境变化后尽快重试。
		ttl = agentCoreTokenFailCacheTTL
	}
	agentCoreTokenCache = key
	agentCoreTokenExpiry = time.Now().Add(ttl)
	return key
}

// agentCoreFetchUserAPIKey 从 user-center 的 key 列表里挑一把能用的。
//
// 优先 anthropic 平台的 key：命中 candidate 之后网关会拿这把 key 去请求上游，
// 平台不对的 key 在上游那一步仍然会失败。没有 anthropic key 才退回任意可用
// key——总比不带强（不带是必然的分组门禁）。一把都没有返回空串。
func agentCoreFetchUserAPIKey() (string, error) {
	keys, err := agentCoreGetUserAPIKeysFn()
	if err != nil {
		return "", err
	}
	fallback := ""
	for _, k := range keys {
		if !k.SecretAvailable || strings.EqualFold(strings.TrimSpace(k.Status), "inactive") {
			continue
		}
		key := strings.TrimSpace(k.Key)
		if key == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k.Provider), "anthropic") {
			return key, nil
		}
		if fallback == "" {
			fallback = key
		}
	}
	return fallback, nil
}

// agentCoreResetTokenCache 仅供测试：清掉进程内缓存。
func agentCoreResetTokenCache() {
	agentCoreTokenMu.Lock()
	agentCoreTokenCache = ""
	agentCoreTokenExpiry = time.Time{}
	agentCoreTokenMu.Unlock()
}

// agentCoreBaseURL 的历史决策（一期 2026-11 定案，现读 agentCoreBaseURLFromRow）：
// 与 CLI provider 同口径：都走**回环**:56432，由 shouldForceAliangRoute 强制
// 路由到 aliang 隧道，relay 层注入 Authorization-Inner（标识用户/设备）。用户
// 自己的 API key 另由 agentCoreAuthToken 作为 Authorization 显式带上，两者不是
// 一回事。用户把 ANTHROPIC_BASE_URL 配成远端直连地址时（本机 settings.json 就是
// https://api.aliang.one），不照抄：那条路要完整的 mTLS 客户端凭据，内核没有。
// 宁可退回 56432 走隧道，也不要让「装了客户端却连不上」这种最难自查的失败发生。

// agentCoreIsLoopbackBase 判断 base URL 是否指向本机回环。
func agentCoreIsLoopbackBase(base string) bool {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

// agentCoreModel 解析本轮模型名：唯一来源是手机下发的值。
//
// 这里刻意没有兜底链了。旧行为是「手机没传 → ANTHROPIC_MODEL →
// ANTHROPIC_DEFAULT_SONNET_MODEL → 硬编码 glm-5.3」，代价是用户以为在 A 模型
// 上对话、实际跑在 B 上：账单对不上、能力对不上（视觉、上下文窗口、effort 支持
// 全都按模型而异），而错配在日志里一个字都不留。
//
// 新的约定：参数由下发方（手机）补全；补全不了就返回空串，调用方明确拒绝开跑，
// 让用户回手机把模型选上。宁可拒绝，也不要静默换模型。
//
// effort 走第三条通道：请求体的 output_config.effort（Claude Messages API
// 语义）。模型名后缀是 codex 专用约定——applyCodexEffortSuffix 的注释写明
// 网关不解析带后缀的 claude 模型名；`--effort` 是 claude CLI 的 flag，进程内
// 内核没有 argv。而 output_config.effort 正是 claude CLI 收到 --effort 后往
// 上游发的同一个字段，claude_code 路径已验证网关/GLM 接受，内核复用同一
// 通道即可。档位归一在内核侧 NormalizeEffortLevel（无法识别的静默丢弃）。
func agentCoreModel(run agentAIRun) string {
	m := strings.TrimSpace(run.model)
	if agentCoreModelUnusable(m) {
		return ""
	}
	return m
}

// agentCoreModelUnusable 挡掉不能当模型名用的值。
//
// "<synthetic>" 是 claude CLI 自己造出来的占位名，网关不认识；空串会被网关
// 以 "model is required" 拒绝（agent_ai.go 也把 synthetic 当失败吞掉）。
// 这两种值一律视作「没给模型」，由调用方拒绝开跑。
func agentCoreModelUnusable(model string) bool {
	m := strings.TrimSpace(model)
	return m == "" || strings.EqualFold(m, "<synthetic>")
}

// agentCoreDialHost 返回拨测目标 host:port。URL 无显式端口时按 scheme 补
// 默认值——u.Host 对 "https://gw.example.com" 是裸域名,直接 dial 会报
// "missing port in address"。80 兜底仅 http/https 可达（上游 Validate 白名单），
// 勿当通用 helper 复用到任意 scheme。
func agentCoreDialHost(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	port := "80"
	if u.Scheme == "https" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// agentCoreEnsureUpstreamForRow 探测并必要时自愈上游（行参形态，§5.0：探测读
// 已解析的行，不再各自 Select）。
//
// 刻意不复用 ensureAIUpstreamReachableForRun：那个入口只读**子进程 env** 里的
// ANTHROPIC_BASE_URL，而内核的 56432 是代码里的兜底默认值（env/settings 都没
// 配时才生效）。用 ...ForRun 会在「什么都没配」这个最常见的场景下探测空地址、
// 直接放行，于是 56432 没起时用户看到的仍是裸的 Connection refused。
func agentCoreEnsureUpstreamForRow(ctx context.Context, row *config.LLMEndpoint) error {
	// endpoint registry(旧字段已退役,spec 二期 §9:出网只认 registry 出口解析):
	// 已解析 BYO 行做 HTTP 探测(GET /v1/models;200/401/403 都算可达——链路通,
	// key 问题留给请求本身报),没有「自愈」概念(不是我们的进程,POST
	// /api/run/start 拉不活它),失败给可自查的文案;builtin 行(空 base_url =
	// 平台隧道)与 row == nil(registry 不可用/解析失败降级)落下方
	// MeshDelegateActive 跳过 + 自愈链(原样不动)。
	if row != nil && !row.Builtin {
		base := strings.TrimSpace(row.BaseURL)
		logger.Info("agentcore: 使用 endpoint registry 自定义端点 " + row.ID + " " + base)
		if base == "" {
			return nil // 形态已被 Validate 挡住;探测逻辑自身不挂 run
		}
		u, err := url.Parse(base)
		if err != nil || u.Host == "" {
			return nil // 同上:非法形态不在探测层报
		}
		// 同款 host:port 解析(agentCoreDialHost):URL 无显式端口时补 scheme 默认值。
		d := net.Dialer{Timeout: 2 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", agentCoreDialHost(u))
		if err != nil {
			return fmt.Errorf("自定义 LLM 端点不可达(%s: %v)——请检查地址与服务状态后重试", base, err)
		}
		conn.Close()
		// HTTP smoke:GET /v1/models(带 Bearer key),2s 封顶。200/401/403 都算
		// 可达(401/403 = 链路通、key 被拒,口径同 EndpointService.Test)。
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/v1/models", nil)
		if err != nil {
			return nil // 构造失败不挂 run(形态已被上面 url.Parse 卡过)
		}
		if key := strings.TrimSpace(row.APIKey); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		// 10s 对齐 endpoint 层 endpointModelsTimeout:慢网关拉 /v1/models 实测
		// 5-6s(maids.ink),2s 会把可用端点误判不可达。TCP 拨测仍 2s 快速失败。
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("自定义 LLM 端点不可达(%s: %v)——请检查地址与服务状态后重试", base, err)
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK, http.StatusUnauthorized, http.StatusForbidden:
			return nil
		default:
			return fmt.Errorf("自定义 LLM 端点探测失败(%s: /v1/models 返回 %d)——请检查地址与服务状态后重试", base, resp.StatusCode)
		}
	}
	// 探针降级:出口链路委托激活时跳过上游可达性探针。该探针拨回环
	// 56432 并在失败时自愈拉起本机 run service——委托激活时 AI 流量的真实
	// 出网路径是链上下一跳,本机探针结果不再反映实际路径:要么误报
	// upstream 不可达拒跑 AI(链路可达性与本地代理在不在是两回事),要么
	// 拉起一个没有平台出口的本地代理。判定与数据面改道同源同真假:直接调
	// processor/tcp MeshDelegateActive(同一函数,非第二份逻辑);链路自身
	// 的可达性由数据面拨号失败语义天然兜底,不需要前置探针。
	if tcp.MeshDelegateActive() {
		logger.Info("agentcore: 出口链路委托激活,跳过上游可达性探针(AI 流量经链上下一跳出网)")
		return nil
	}
	return ensureAIUpstreamReachable(ctx, agentCoreBaseURLFromRow(row), aiProxyGuardDeps{
		dial: func(ctx context.Context, hostPort string) error {
			d := net.Dialer{Timeout: 2 * time.Second}
			conn, err := d.DialContext(ctx, "tcp", hostPort)
			if err != nil {
				return err
			}
			return conn.Close()
		},
		heal: func() error {
			client := &http.Client{Timeout: 5 * time.Second}
			resp, err := client.Post("http://"+config.DefaultManagementAddr+"/api/run/start", "application/json", nil)
			if err != nil {
				return err
			}
			resp.Body.Close()
			return nil
		},
		sleep: time.Sleep,
	})
}

// agentCoreEnsureUpstream 探测并必要时自愈平台 AI 代理（兼容壳，一期签名）。
// run 路径必须用 agentCoreRunEgress 的单次解析结果。
func agentCoreEnsureUpstream(ctx context.Context) error {
	return agentCoreEnsureUpstreamForRow(ctx, agentCoreResolveEndpointRow("", ""))
}

// scanEnvValue 从 env 键值对里取变量（存在且非空才算命中）。
// 与 agentChildProcessEnvValue 不同：后者空值也算命中且每次重建 env；
// 判 TERM/LANG 这类兜底必须用本函数（TERM= 会被后者误判为已配置）。
func scanEnvValue(env []string, key string) (string, bool) {
	for _, kv := range env {
		if index := strings.IndexByte(kv, '='); index > 0 && kv[:index] == key {
			if value := kv[index+1:]; value != "" {
				return value, true
			}
		}
	}
	return "", false
}

// agentCoreToolEnv 组装内核工具（Bash/PowerShell）子进程环境：登录 shell
// PATH 快照 + TERM/LANG 兜底。GUI/systemd 启动的 agent 进程没有这两样，
// 不兜底则子进程里部分 CLI 降级、locale 失真（对照 agent_terminal.go 手机
// 终端已补 TERM 的先例）。
func agentCoreToolEnv() []string {
	env := agentChildProcessEnv()
	if _, ok := scanEnvValue(env, "TERM"); !ok {
		env = append(env, "TERM=xterm-256color")
	}
	if _, ok := scanEnvValue(env, "LANG"); !ok {
		if _, ok := scanEnvValue(env, "LC_ALL"); !ok {
			env = append(env, "LANG=en_US.UTF-8")
		}
	}
	return env
}

// cachedOSVersion 取一次 "Darwin 25.2.0" 式内核版本，缓存进程生命周期。
// uname 失败（如 windows）退回 runtime.GOOS，不阻塞会话。
var (
	osVersionOnce sync.Once
	osVersionStr  string
)

func cachedOSVersion() string {
	osVersionOnce.Do(func() {
		out, err := exec.Command("uname", "-sr").Output()
		if err != nil {
			osVersionStr = runtime.GOOS
			return
		}
		osVersionStr = strings.TrimSpace(string(out))
	})
	return osVersionStr
}

func agentCoreIsGitRepo(projectPath string) bool {
	if strings.TrimSpace(projectPath) == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(projectPath, ".git"))
	// .git 是目录（普通仓库）或文件（worktree）都算。
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}

// agentCoreSystemPrompt 组装 system prompt。
//
// 必须带上 agentAIOptionSystemPrompt：手机端的「方案选择」卡片靠 assistant
// 文本里的 aliang-options 围栏块触发（extractAgentAIOptionBlocks），CLI
// provider 是通过 --append-system-prompt 注入的，内核没有 CLI 可注入，只能
// 拼进 system。
//
// 首期不接 goal 的 task-report prompt（withGoalTaskReportSystemPrompt 只能
// 改 agentAITool，不适用于进程内内核）；goal 任务请继续用 CLI provider。
func agentCoreSystemPrompt(projectPath string) string {
	return agentCoreSystemPromptWithContext(projectPath, "")
}

// agentCoreSystemPromptWithContext 组装基础 system prompt,并在其后追加会话级上下文
// （system 角色历史，如 initial_context）。子 agent 调 agentCoreSystemPrompt：
// 它继承主 run 的身份与环境说明，但不该继承会话初始上下文。
//
// 产品知识库身份块(spec 2026-12-06 §5.3)紧跟第一段身份句、<env> 之前:主 run 与
// 子 agent 都经过本函数,行为一致。内容确定、不依赖开关(护 prompt cache)。
func agentCoreSystemPromptWithContext(projectPath, sessionContext string) string {
	var b strings.Builder
	b.WriteString("You are Aliang Agent, a coding assistant running inside the Aliang remote agent. ")
	b.WriteString("You work directly in the user's project directory and can read, write and edit files, ")
	b.WriteString("search the codebase, and run shell commands through the provided tools. ")
	b.WriteString("Prefer doing the work over describing it: inspect the relevant files first, then make ")
	b.WriteString("the smallest change that solves the problem. Reply in the user's language. ")
	b.WriteString(productKnowledgeIdentityPrompt())
	b.WriteString("\n\n")

	// 环境块：CLI provider 场景由 claude CLI 自动注入（cwd/git/平台/OS 版本/
	// 日期），内核没有 CLI，没人注入 → 模型对环境全盲，只能靠可能失真的 Bash
	// 探测猜环境（曾误报「没有 nodejs」）。这里对齐 CLI 的注入行为。
	gitMark := "no"
	if agentCoreIsGitRepo(projectPath) {
		gitMark = "yes"
	}
	b.WriteString("\n<env>\n")
	if strings.TrimSpace(projectPath) == "" {
		b.WriteString("Working directory: (not provided)\n")
	} else {
		fmt.Fprintf(&b, "Working directory: %s\n", projectPath)
	}
	fmt.Fprintf(&b, "Is a git repository: %s\n", gitMark)
	fmt.Fprintf(&b, "Platform: %s\n", runtime.GOOS)
	fmt.Fprintf(&b, "OS Version: %s\n", cachedOSVersion())
	fmt.Fprintf(&b, "Today's date: %s\n", time.Now().Format("2006-01-02"))
	b.WriteString("</env>\n\n")

	// 项目记忆(spec §6):全量注入既有长期事实;空记忆=空串,prompt 逐字节
	// 与从前一致。主 run 与子 agent 同享(同一函数链)。
	b.WriteString(agentCoreMemoryPromptBlock(projectPath))

	// 会话初始上下文（fork 快照 / goal 上下文 / 其它 system 角色历史）。
	// CLI 通道由 buildAgentAIPrompt 以 "System: ..." 留在对话里；内核的
	// messages 收不了 system 角色，只能挂到 system prompt 上，否则这一通道
	// 上初始上下文等于不存在。
	if ctx := strings.TrimSpace(sessionContext); ctx != "" {
		b.WriteString("<session-context>\n")
		b.WriteString(ctx)
		b.WriteString("\n</session-context>\n\n")
	}

	b.WriteString(agentAIOptionSystemPrompt)
	return b.String()
}

// ---------------------------------------------------------------------------
// 会话历史 → 内核消息
// ---------------------------------------------------------------------------

// agentCoreMessages 把会话历史快照成内核的 messages。
//
// 为什么不用 run.prompt / run.freshPrompt：那两个是给 CLI 用的**扁平化转录**
// （buildAgentAIPrompt 把历史压成一段 "Conversation:\nUser: ..." 文本）。内核
// 自己维护多轮 messages，再喂一份扁平转录会把历史包两层，模型看到「历史里
// 又有一段历史」。
//
// 快照必须在 m.mu 内完成并校验 runSeq：run 是异步跑的，期间用户可能又发了
// 新消息（session.history 变了），拿脏历史会让这一轮凭空多出后续对话。
//
// 附件分两类落位：
//   - 图片 → 真正的 image 内容块（与 Claude 走同一条 buildClaudeImageBlocks，
//     形状完全一致），附在最后一条 user 消息上；
//   - 文本/其它 → 位置清单 + 内联正文（agentAIAttachmentPromptSuffix）。
//
// 图片为什么不能只靠清单里的路径：内核的 read 工具是**文本**工具，模型照着
// 路径读回来的是「看起来是二进制文件，拒绝读取」。清单对图片等于没给。
func (m *agentAIManager) agentCoreMessages(run agentAIRun) ([]agentcore.Message, string) {
	m.mu.Lock()
	session := m.sessions[run.sessionID]
	var history []agentAIMessage
	initialContext := ""
	if session != nil && session.runSeq == run.runSeq {
		history = append(history, session.history...)
		initialContext = session.initialContext
	}
	m.mu.Unlock()

	msgs, texts := agentCoreMessagesFromHistory(history)
	// 与 messages 用同一份快照：system 角色历史（initial_context）走 System
	// 字段，见 agentCoreSystemContextFromHistory。历史里已无 system 条目时
	// （如旧版本落库已把它冲掉、或尾部裁剪把它裁掉）回落 session.initialContext
	// ——立身上下文宁可重复兜底，也不能在内核通道上凭空消失。
	sessionContext := agentCoreSystemContextFromHistory(history, initialContext)

	// 图片附件 → image 块。这里的 run.attachments 在 runCLI 里已经下载过
	// （downloadAgentAIAttachments 设了 Path 并清掉 URL），所以不再下载一次。
	//
	// 上限沿用 buildClaudeImageBlocks 的 7.5MiB（而非内核 Read 工具的 5MiB）：
	// 上游是网关后面的任意 Messages 兼容模型，真实限制本地无法验证。这里选宽
	// 闸的理由是失败形态——超限会被上游明确拒绝（ai.error 可见），而本地先挡
	// 会把它降级成「路径清单」，模型还得自己 Read，而 Read 同样有 5MiB 闸，
	// 等于彻底看不到。宁可让上游判，也不要静默丢掉。
	//
	// 编码失败不能把整轮 run 拖死：附件是辅助信息，模型至少该拿到文字。降级
	// 成清单里的一行路径 + 一句说明，并把原因写进日志（用户看不到这个错误，
	// 只有日志能还原）。
	imageBlocks, err := buildClaudeImageBlocks(run.attachments)
	if err != nil {
		logger.Warn(fmt.Sprintf("agentcore: 图片附件编码失败，本轮退化为文本清单 session=%s: %v", run.sessionID, err))
		imageBlocks = nil
	}

	// 文本类附件（含内联正文）照旧走清单。
	//
	// 图片是否进清单取决于上一步编码成不成功：成功时 includeImages=false，
	// 图片已由 image 块承载，清单里再列一遍路径只会诱导模型去 read 它；失败
	// 时 includeImages=true，让模型至少知道「有一张图，在这个路径」，还能自己
	// 用 Read 工具去取（Read 已支持图片），而不是彻底看不见。
	includeImages := len(imageBlocks) == 0
	if suffix := agentAIAttachmentPromptSuffix(run.attachments, includeImages); suffix != "" {
		if n := len(msgs); n > 0 && msgs[n-1].Role == "user" {
			texts[n-1] += suffix
			msgs[n-1] = agentcore.TextMessage("user", texts[n-1])
		} else {
			msgs = append(msgs, agentcore.TextMessage("user", strings.TrimSpace(suffix)))
		}
	}

	if len(imageBlocks) > 0 {
		msgs = attachAgentCoreImageBlocks(msgs, imageBlocks)
	}
	return msgs, sessionContext
}

// agentCoreMessagesFromHistory 把宿主历史条目转成内核消息。
//
// texts 与 msgs 同下标，保存纯文本原文——Message.Content 是 interface{}，
// 追加附件清单时没法从它里面把字符串取回来。
//
// 手动 /compact 也走这条转换：压缩的必须是「如果现在开一轮 run 会发给上游的
// 东西」，两处各写一份迟早漂移。
func agentCoreMessagesFromHistory(history []agentAIMessage) ([]agentcore.Message, []string) {
	msgs := make([]agentcore.Message, 0, len(history))
	texts := make([]string, 0, len(history))
	for _, item := range history {
		role := strings.ToLower(strings.TrimSpace(item.Role))
		if role != "user" && role != "assistant" {
			// 内核只认 user/assistant；其它角色（system 之类）由 System 字段
			// 承载（见 agentCoreSystemContextFromHistory）。
			continue
		}
		// 剥掉回灌进来的手机契约块：它只该在注入帧里出现一次，跟着历史进
		// messages 会变成模型自己给自己重复下指令。
		content := stripAgentAIPhoneContract(item.Content)
		if strings.TrimSpace(content) == "" {
			continue
		}
		msgs = append(msgs, agentcore.TextMessage(role, content))
		texts = append(texts, content)
	}
	return msgs, texts
}

// agentCoreSystemContextFromHistory 收集 system 角色的历史内容，交给内核的
// Config.System 承载；历史里没有 system 条目时回落 fallback（会话的
// initialContext 字段）。
//
// 内核的 messages 只收 user/assistant（上游会拒绝 system 角色），但 system
// 角色的历史不是噪音：ai.session.create / ai.run.start 的 initial_context
// （fork 快照、goal 重规划上下文）就以 role=system 存在历史首部。CLI 通道
// 靠 buildAgentAIPrompt 把它渲染成 "System: ..." 留在对话里，内核通道此前
// 直接丢弃 —— 手机新建会话的初始上下文在 AgentCore 上等于不存在。
//
// fallback 是纵深防御的第二层：session.initialContext 与历史首部的 system
// 条目本就同源（create/lazy-create 两处同时写入），历史条目丢失（尾部裁剪、
// 旧版本压缩落库冲掉）时它仍能兜住；两者都在时以历史为准，不重复拼接。
func agentCoreSystemContextFromHistory(history []agentAIMessage, fallback string) string {
	var parts []string
	for _, item := range history {
		if strings.ToLower(strings.TrimSpace(item.Role)) != "system" {
			continue
		}
		content := stripAgentAIPhoneContract(item.Content)
		if strings.TrimSpace(content) == "" {
			continue
		}
		parts = append(parts, content)
	}
	if ctx := strings.Join(parts, "\n\n"); strings.TrimSpace(ctx) != "" {
		return ctx
	}
	return strings.TrimSpace(fallback)
}

// agentCoreHistoryFromMessages 是 agentCoreMessagesFromHistory 的逆变换：
// 把压缩后的内核消息落回宿主历史。
//
// 只保留有文字的块：tool_use / tool_result 离开 run 之后没有配对对象，
// 落进历史会在下一轮被当成孤立的 user/assistant 文本，反而污染上下文。
// 摘要消息是普通字符串，会原样保留。
func agentCoreHistoryFromMessages(messages []agentcore.Message) []agentAIMessage {
	now := time.Now().UTC()
	out := make([]agentAIMessage, 0, len(messages))
	for _, msg := range messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		text := strings.TrimSpace(agentCoreMessagePlainText(msg.Content))
		if text == "" {
			continue
		}
		out = append(out, agentAIMessage{Role: role, Content: text, CreatedAt: now})
	}
	return out
}

// agentCoreMessagePlainText 抽取一条消息里进历史用的纯文本。
func agentCoreMessagePlainText(content interface{}) string {
	switch c := content.(type) {
	case nil:
		return ""
	case string:
		return c
	case []agentcore.ContentBlock:
		parts := make([]string, 0, len(c))
		for _, block := range c {
			if block.Type != agentcore.BlockTypeText {
				continue
			}
			if text := strings.TrimSpace(block.Text); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	default:
		raw, err := json.Marshal(content)
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

// replaceAgentCoreHistory 用压缩后的消息替换会话 history（自动压缩落库）。
//
// runSeq 守卫与 appendAssistantHistory 一致：run 进行中用户又发了新消息时
// session 的 runSeq 已经前进，此时不能拿本 run 的快照覆盖——新消息会丢。
// 跳过即可，下一轮 run 会用自己的快照重新压缩。
func (m *agentAIManager) replaceAgentCoreHistory(sessionID string, runSeq int, messages []agentcore.Message) {
	history := agentCoreHistoryFromMessages(messages)
	if len(history) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[sessionID]
	if session == nil || session.runSeq != runSeq {
		return
	}
	// 压缩产物只含 user/assistant（内核 messages 不收其它角色），若原样落库，
	// 旧历史里的 system 条目（历史首部的 initial_context：fork 快照 / goal
	// 上下文）会被永久抹掉——而摘要请求的 messages 同样不含 system（它由内核
	// Config.System 承载，从历史派生），摘要补不回来。落库前把旧历史里的
	// 非 user/assistant 条目按原相对顺序拼回新历史头部。
	if preserved := agentCorePreservedSystemHistory(session.history); len(preserved) > 0 {
		history = append(preserved, history...)
	}
	session.history = trimAgentAIHistoryForSession(session, history)
	session.lastActiveAt = time.Now().UTC()
}

// agentCorePreservedSystemHistory 摘出历史里所有非 user/assistant 条目
// （initial_context 等 system 条目），保持原相对顺序。返回独立切片，不与
// 入参共享底层数组——调用方要在 m.mu 内把它拼进新历史，别名会写坏旧历史。
func agentCorePreservedSystemHistory(history []agentAIMessage) []agentAIMessage {
	out := make([]agentAIMessage, 0, len(history))
	for _, item := range history {
		role := strings.ToLower(strings.TrimSpace(item.Role))
		if role == "user" || role == "assistant" || role == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// clearAgentCoreSession 是 agentcore 的 /clear 真实清空（/clear 语义对齐
// claude/codex 分支的「下一轮从零开始」，但内核通道多一个权威源：journal）。
//
// 必须清三处，缺一处都会让历史复活：
//  1. 内存 history/initialContext/运行序号——与 claude/codex 分支同款字段纪律
//     （resume 语义不适用，内核通道没有 resumeSessionID 绑定，runSeq 归零让
//     agentCoreMessages 的 runSeq 匹配门自然失效）；
//  2. journal 磁盘文件——只清内存的话，下一帧 create（网页端每条消息前都会
//     重发）或 message 懒建分支会从 journal 读回全部历史，「清空」形同虚设。
//     重写为「仅头行」而非删文件：保留会话在磁盘上的存在性（三源扫描清单/
//     跨端快照仍能看到这个会话，只是历史为空），头行的开关/模型/审批配置
//     原样保留——清的是对话，不是配置；
//  3. journal 去重集合的会话内游标（written 是全局 messageID 集合无需清理，
//     但 unfinishedScan 游标指向旧文件偏移，必须失效，否则装配期增量扫描会
//     从错误位置读）。
//
// reset 成功后必须重落一条 user 命令行垫在应答之前：调用方在命令生效后还会
// appendAssistant 落应答行，若 journal 终态只有「头行+assistant 应答」，重启/
// 逐出后的懒建读回会把 assistant 装成首条历史，上游 Messages 契约按角色序
// 拒收，清空过的会话整轮 400（2026-11-15 评审实锤）。同 id 重落会被 written
// 去重键抑制（reset 不清 written），且同 id 重发的幂等重试会二次 reset——
// 派生 id 加纳秒后缀，任何一次重放都必然真正落盘。
//
// journal 不可用时降级为仅清内存（尽力而为口径，与 journal 写失败只 Warn 的
// 既有纪律一致），返回文案如实区分「无历史可清」与「reset 失败有残留风险」。
func (m *agentAIManager) clearAgentCoreSession(session *agentAISession, userMessageID, userContent string) string {
	m.mu.Lock()
	session.history = nil
	session.initialContext = ""
	session.runSeq = 0
	session.finalizedRunSeq = 0
	m.mu.Unlock()

	if m.coreJournal == nil {
		// journal 未启用：磁盘上没有可读回的历史，内存清空即彻底清空。
		return "✓ /clear 已清空内存上下文。"
	}
	if err := m.coreJournal.resetSessionHistory(session.id); err != nil {
		logger.Warn(fmt.Sprintf("agentcore-journal: /clear 重置失败 session=%s err=%v", session.id, err))
		return "✓ /clear 已清空内存上下文；历史记录清理失败，下一轮可能读回旧上下文。"
	}
	m.coreJournal.appendUser(session.id,
		fmt.Sprintf("%s-clear-%d", userMessageID, time.Now().UnixNano()),
		userContent, time.Now().UTC().Format(time.RFC3339))
	return "✓ /clear 已清空（会话上下文与历史记录均已重置，配置保留）。"
}

// handleAgentCoreCompactCommand 对内核对会话历史做一次真实压缩（/compact）。
//
// 与 codex 的原生线程压缩同构：命令不落成模型回合，而是宿主侧直接调内核的
// Compact()，用一次摘要请求把较早的历史折叠掉，然后把压缩后的历史写回会话。
// 之后再开 run 时 agentCoreMessages 送进内核的就是压缩后的上下文。
func (m *agentAIManager) handleAgentCoreCompactCommand(session *agentAISession, messageID string, writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	m.mu.Lock()
	runSeq := session.runSeq
	projectPath := session.projectPath
	mode := session.mode
	model := session.model
	effort := session.effort
	// 与 run 路径同源:[1m] 后缀自动推导(显式滑杆恒优先)。
	contextWindow := agentCoreContextWindowFor(model, session.contextWindow)
	originSocket := session.originSocket
	surface := session.surface
	history := append([]agentAIMessage(nil), session.history...)
	m.mu.Unlock()

	assistantID := agentAssistantMessageID(messageID)

	// 斜杠命令留痕（spec §4.5）：/compact 不落成模型回合（上层 agentcore 分支
	// 提前 return），journal 是这条命令唯一的历史痕迹。命令行与本地应答各落
	// 一行，读回时才有始有终；写失败只 Warn（尽力而为口径）。
	journal := m.coreJournal
	now := time.Now().UTC().Format(time.RFC3339)
	journal.ensureSessionHeader(session.id, projectPath, model, effort, now, agentCoreJournalOriginFor(originSocket, surface), session.disabledMCPServers, session.disabledSkills, session.approvalMode)
	journal.appendUser(session.id, messageID, "/compact", now)

	_ = writeJSON(map[string]interface{}{
		"type":         models.AgentEventAIRunStarted,
		"session_id":   session.id,
		"message_id":   assistantID,
		"provider":     "agentcore",
		"mode":         mode,
		"project_path": projectPath,
		"state":        "running",
	})
	reply := func(line string) {
		_ = writeJSON(map[string]interface{}{
			"type":       models.AgentEventAIDelta,
			"session_id": session.id,
			"message_id": assistantID,
			"channel":    "stdout",
			"delta":      line + "\n",
		})
	}
	done := func() {
		_ = writeJSON(map[string]interface{}{
			"type":       models.AgentEventAIDone,
			"session_id": session.id,
			"message_id": assistantID,
		})
	}

	messages, _ := agentCoreMessagesFromHistory(history)
	if len(messages) == 0 {
		const nothing = "当前会话还没有可压缩的上下文。先对话几轮，再发送 /compact。"
		reply(nothing)
		journal.appendAssistant(session.id, assistantID, nothing, time.Now().UTC().Format(time.RFC3339))
		done()
		return
	}

	// 摘要是一次普通 Messages 调用，大窗口下要读几十万 token，给足时间；
	// 但也必须有上限，否则上游挂住会让手机一直停在「压缩中」。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// /compact 也要模型（摘要得由模型写）。取模与 run 路径同源（agentCoreModel）：
	// 会话显式模型优先，未带则回落本机 env/settings，最终兜底 glm-5.3——与对话
	// 回合完全一致，绝不偷偷换档。agentCoreModel 不返回空值；Compact() 对空
	// Model 自有兜底校验，这里不再重复死分支。
	compactModel := agentCoreModel(agentAIRun{model: model})

	// 第四调用点（spec 二期 §5.0）：粘性键 = session.id——摘要与对话 run 黏
	// 同一行，摘要的账记在对话实际用的 endpoint 上。解析失败/出口限流降级
	// nil → 继承链（见 agentCoreResolveEndpointRow）。无 Acquire：单次 Messages
	// 调用没有 run 级生命周期，并发占用即调用本身，不长期持槽。
	compactRow := agentCoreResolveEndpointRow(session.id, compactModel)
	if err := agentCoreEnsureUpstreamForRow(ctx, compactRow); err != nil {
		journal.appendAssistant(session.id, assistantID, "/compact 失败："+err.Error(), time.Now().UTC().Format(time.RFC3339))
		_ = writeJSON(agentAIErrorPayload(session.id, messageID, err))
		return
	}

	cfg := &agentcore.Config{
		Client:        agentcore.NewClient(agentCoreBaseURLFromRow(compactRow)).WithAPIKey(agentCoreAuthTokenFromRow(compactRow)),
		Model:         compactModel,
		ContextWindow: contextWindow,
	}
	// 刻意不接 CompactOption/WithCompactProgress（2026-10-28 复核定谳「确认
	// 无害，无需接」）：手动压缩不在 run 内——不建 guard、无 run.activity，
	// 也没有 stream decoder，内核的 compact_progress 帧在这个路径根本没有
	// 接收方。误杀面逐项排除：
	//   - stale 扫描器（agent_ai_run_guard.go scanStaleRuns）只判
	//     session.guard != nil 的在跑回合，本路径从不挂 guard，扫不到；
	//   - 看门狗/工具钟同挂在 run.activity 上，同样不适用；
	//   - 本路径自带兜底：上面 3 分钟 ctx 超时把挂住的上游收掉。
	// 就算要接帧，decoder 分支的 run.activity.markProgress() 在这里也无处
	// 安放（markProgress 接收者虽 nil 安全，但没有可刷活性的对象），而把进度
	// 转发手机需要新增「压缩中」契约字段——上一批已按最小改动否掉。压缩完成
	// 时 reply() 的 ai.delta + done() 就是这条路径的全部可见反馈。
	// 若将来给手动压缩挂 guard，必须同时接进度帧并重评本裁决
	// （见 TestAgentCoreManualCompactHasNoStaleKillSurface）。
	compacted, info, err := agentcore.Compact(ctx, cfg, messages, "manual")
	if err != nil {
		if errors.Is(err, agentcore.ErrNothingToCompact) {
			const short = "上下文还比较短，无需压缩。"
			reply(short)
			journal.appendAssistant(session.id, assistantID, short, time.Now().UTC().Format(time.RFC3339))
			done()
			return
		}
		logger.Warn(fmt.Sprintf("agentcore: /compact 失败 session=%s: %v", session.id, err))
		journal.appendAssistant(session.id, assistantID, "/compact 失败："+err.Error(), time.Now().UTC().Format(time.RFC3339))
		_ = writeJSON(agentAIErrorPayload(session.id, messageID, err))
		return
	}
	m.replaceAgentCoreHistory(session.id, runSeq, compacted)
	line := fmt.Sprintf("✓ 上下文已压缩：约 %s → %s tokens（%d 条早期消息已折叠为摘要）。",
		agentAITokenCountLabel(info.PreTokens), agentAITokenCountLabel(info.PostTokens), info.Removed)
	reply(line)
	journal.appendAssistant(session.id, assistantID, line, time.Now().UTC().Format(time.RFC3339))
	done()
}

// agentAITokenCountLabel 把 token 数渲染成 12.3k / 1.0m 这样的短标签。
func agentAITokenCountLabel(tokens int) string {
	if tokens < 1000 {
		return fmt.Sprintf("%d", tokens)
	}
	if tokens < 1_000_000 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1000), ".0") + "k"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", float64(tokens)/1_000_000), "0"), ".") + "m"
}

// attachAgentCoreImageBlocks 把 image 块挂到最后一条 user 消息上。
//
// 为什么必须是最后一条 user：图片描述的是「这一轮用户说了什么」。挂到别的
// 位置，模型会把图当成历史上下文的一部分，答非所问。
//
// 最后一条是 assistant（历史以 assistant 收尾，用户还没说话）时不能硬塞进
// assistant 消息——Anthropic 不接受 assistant 消息里的 image 块。此时补一条
// 只含图片的 user 消息。
func attachAgentCoreImageBlocks(msgs []agentcore.Message, blocks []map[string]interface{}) []agentcore.Message {
	converted := make([]agentcore.ContentBlock, 0, len(blocks))
	for _, block := range blocks {
		source, _ := block["source"].(map[string]interface{})
		if source == nil {
			continue
		}
		src := &agentcore.ImageSource{}
		src.Type, _ = source["type"].(string)
		src.MediaType, _ = source["media_type"].(string)
		src.Data, _ = source["data"].(string)
		src.URL, _ = source["url"].(string)
		if src.Data == "" && src.URL == "" {
			continue
		}
		converted = append(converted, agentcore.ContentBlock{Type: agentcore.BlockTypeImage, Source: src})
	}
	if len(converted) == 0 {
		return msgs
	}

	if n := len(msgs); n > 0 && msgs[n-1].Role == "user" {
		// 把纯文本 user 消息升级成块消息：文字块在前，图片在后（与 Claude 的
		// 排列一致，模型先读指令再看图）。
		blocksOut := make([]agentcore.ContentBlock, 0, len(converted)+1)
		if text, ok := msgs[n-1].Content.(string); ok && strings.TrimSpace(text) != "" {
			blocksOut = append(blocksOut, agentcore.ContentBlock{Type: agentcore.BlockTypeText, Text: text})
		}
		blocksOut = append(blocksOut, converted...)
		msgs[n-1] = agentcore.BlocksMessage("user", blocksOut)
		return msgs
	}
	return append(msgs, agentcore.BlocksMessage("user", converted))
}

// ---------------------------------------------------------------------------
// shell 策略
// ---------------------------------------------------------------------------

// agentCoreShellPolicy 把 services 里现成的 shell 解析/白名单逻辑包成内核的
// ShellPolicy。内核不许 import services，所以只能由这里注入。
type agentCoreShellPolicy struct {
	run agentAIRun
}

// firstExistingExecutable 返回候选里第一个存在的普通文件路径,全不命中返回空串。
func firstExistingExecutable(candidates []string) string {
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}

// windowsGitBashCandidates 是 Git for Windows 的固定 bash 安装路径。
func windowsGitBashCandidates() []string {
	return []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	}
}

// agentCoreShellArgs 返回某个 shell 执行「一条命令串」所需的固定参数。
// 内核会把 baseArgs 原样拼在命令前面，所以这里必须给对。
func agentCoreShellArgs(path string) []string {
	switch strings.ToLower(filepath.Base(path)) {
	case "powershell", "powershell.exe", "pwsh", "pwsh.exe":
		return []string{"-NoProfile", "-Command"}
	case "cmd", "cmd.exe":
		return []string{"/C"}
	default:
		return []string{"-c"}
	}
}

// Resolve 解析出可信的 shell 可执行文件。
func (p *agentCoreShellPolicy) Resolve(kind string) (string, []string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "bash":
		if runtime.GOOS == "windows" {
			// Windows 上 defaultAgentShell() 会退到 cmd/powershell，那会让
			// 「Bash」工具跑出完全不同的语法。宁可直接失败，让模型改用
			// PowerShell 工具，也不要静默换壳。
			if _, err := exec.LookPath("bash"); err != nil {
				// PATH 快照过期兜底(2026-11-25 线上事故):会话中途装 Git
				// for Windows 不会刷新运行中 agent 的 PATH,LookPath 探不到
				// bash,模型的备用 shell 被堵死。按 Git 固定安装路径补一轮
				// 探测,再不行才报「没有可用的 bash」。
				if fixed := firstExistingExecutable(windowsGitBashCandidates()); fixed != "" {
					return fixed, agentCoreShellArgs(fixed), nil
				}
				return "", nil, fmt.Errorf("当前系统没有可用的 bash，请改用 PowerShell 工具")
			}
			path, err := resolveAgentShell("bash")
			if err != nil {
				return "", nil, err
			}
			return path, agentCoreShellArgs(path), nil
		}
		path, err := resolveAgentShell(defaultAgentShell())
		if err != nil {
			return "", nil, err
		}
		return path, agentCoreShellArgs(path), nil

	case "powershell":
		// Windows 优先内置 5.1，其余平台优先跨平台的 pwsh 7。
		candidates := []string{"pwsh", "powershell"}
		if runtime.GOOS == "windows" {
			candidates = []string{"powershell", "pwsh"}
		}
		for _, candidate := range candidates {
			if _, err := exec.LookPath(candidate); err != nil {
				continue
			}
			path, err := resolveAgentShell(candidate)
			if err != nil {
				return "", nil, err
			}
			return path, agentCoreShellArgs(path), nil
		}
		return "", nil, fmt.Errorf("当前系统没有可用的 PowerShell")

	default:
		return "", nil, fmt.Errorf("不支持的 shell 类型: %s", kind)
	}
}

// Allow 判定命令是否在 goal 的 allowed_commands 白名单内。
// 白名单为空 = 不强制（与 goalScopeAllowsToolCall 的语义一致）。
//
// 白名单之前先过「家目录根遍历」硬拦：这类命令（find ~、ls ~/*/*x）会扫进
// macOS 隐私库、弹无人应答的授权框并把工具卡死（2026-11-01 事故）。与其先让
// 用户批一张卡、批准后再撞墙，不如直接回一句可执行的改道建议。
func (p *agentCoreShellPolicy) Allow(command string) (bool, string) {
	if reason := homeRootTraversalReason(command); reason != "" {
		return false, reason
	}
	return agentCoreCommandAllowed(p.run.goalAllowedCommands, command)
}

// agentCoreCommandAllowed 逐段解析命令并按首 token 前缀匹配白名单。
// 与 goalScopeAllowsToolCall 里 bash 分支的判定完全一致，只是抽出来给
// PowerShell 复用。
func agentCoreCommandAllowed(allowed []string, command string) (bool, string) {
	if len(allowed) == 0 {
		return true, ""
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return true, ""
	}
	segments, ok := splitShellCommandSegments(command)
	if !ok {
		segments = []string{command}
	}
	for _, seg := range segments {
		tokens, err := shlex.Split(seg)
		if err != nil || len(tokens) == 0 {
			return false, "命令无法解析: " + seg
		}
		if !commandAllowed(tokens[0], allowed) {
			return false, "命令不在允许范围内: " + seg
		}
	}
	return true, ""
}

// ---------------------------------------------------------------------------
// 只读围栏
// ---------------------------------------------------------------------------

// agentCoreScopeCheck 是内核的 ToolEnv.ScopeCheck。
//
// 内核的 8 个工具类型全部未导出，宿主无法「摘掉」写工具，所以只读模式只能
// 在围栏这一层挡。这同时覆盖 goal fork 的只读 run（run.readOnly）和 goal 的
// allowed_scope（roots / commands）。
func agentCoreScopeCheck(run agentAIRun) func(string, map[string]interface{}) (bool, string) {
	return func(tool string, input map[string]interface{}) (bool, string) {
		lower := strings.ToLower(strings.TrimSpace(tool))

		if run.readOnly {
			switch lower {
			case "write", "edit", "multiedit", "notebookedit", "bash", "powershell":
				return false, "只读模式不允许修改文件或执行命令"
			}
			// 纵深保险：readOnly run 的 MCP 注入已在 runAgentCore 接入点剥离
			//（raws=nil），这里再挡一道 mcp__ 前缀，防将来注入条件与围栏
			// 条件漂移时露出执行面。
			if strings.HasPrefix(lower, "mcp__") {
				return false, "只读模式不允许调用 MCP 工具"
			}
		}

		// PowerShell 与 Bash 同语义，但 goalScopeAllowsToolCall 只对 "bash"
		// 做命令白名单，不补这一步就等于给了一条绕过 allowed_commands 的路。
		if lower == "powershell" {
			command, _ := input["command"].(string)
			if allowed, reason := agentCoreCommandAllowed(run.goalAllowedCommands, command); !allowed {
				return false, reason
			}
		}

		// 包装成 handleClaudeApprovalHook 的顶层形状：goalScopeAllowsToolCall
		// 从 tool_input 里读 command / file_path。
		raw := map[string]interface{}{
			"tool_name":  tool,
			"tool_input": input,
		}
		return goalScopeAllowsToolCall(tool, raw, run.projectPath, run.goalAllowedRoots, run.goalAllowedCommands)
	}
}

// ---------------------------------------------------------------------------
// run 入口
// ---------------------------------------------------------------------------

// newAgentCoreEmit 返回一个可被 ctx 解除的 Emit 函数。
//
// 内核的每一帧都经 io.Pipe 交给流式管线；pipeWriter.Write 会一直阻塞到读端
// 消费（读端还有限流器与网络写出）。若读端卡住，写侧就永久阻塞，agentcore.Run
// 再也返回不了——看门狗的 cancel 也就形同虚设（2026-10-27 事故的候选卡点）。
//
// 这里用一条守护 goroutine 把 ctx.Done 翻译成 pipe 关闭，让阻塞中的 Write
// 立刻返回 io.ErrClosedPipe（读端侧收到的才是 ctx 的取消错误），Run 得以退出。
// stop 必须 defer 调用，否则 ctx 永不取消的路径（正常完成）会泄漏这条 goroutine。
func newAgentCoreEmit(ctx context.Context, writer *io.PipeWriter) (emit func([]byte) error, stop func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = writer.CloseWithError(ctx.Err())
		case <-done:
		}
	}()
	var once sync.Once
	stop = func() { once.Do(func() { close(done) }) }
	emit = func(frame []byte) error {
		_, err := writer.Write(frame)
		return err
	}
	return emit, stop
}

// bindAgentCoreNativeSession 把内核发来的 native session id 落成绑定并发
// ai.session.bound。返回的 bool 为 true 表示本回合已被判死或被新回合顶替，
// 这次绑定是僵尸迟到的产物，必须整帧丢弃（既不落库也不发帧）。
//
// 围栏必须在写入之前：一个忽略取消、卡住很久的僵尸完全可能在强拆撤销之后才
// 吐出 system/init，把 m.bindings 与 session.resumeSessionID 重新写回去——
// runStart 下一回合正是从 confirmed 绑定取 resumeID，污染照样成立。
//
// 单次语义由调用方的 bindingOnce 保证：一个回合只确认一次。
func (m *agentAIManager) bindAgentCoreNativeSession(run agentAIRun, writeJSON agentTerminalWriter, nativeSessionID string) (agentAIBindingRecord, bool, error) {
	if !m.agentAIRunSideEffectsAllowed(run.sessionID, run.runSeq, run.guard) {
		logger.Warn(fmt.Sprintf(
			"[ai.run.zombie_bind] session=%s runSeq=%d run=%s native=%s reason=stale_side_effects",
			run.sessionID, run.runSeq, run.runID, strings.TrimSpace(nativeSessionID),
		))
		return agentAIBindingRecord{}, true, nil
	}
	record, err := m.confirmBinding(run.sessionID, run.provider, nativeSessionID, run.bindingVersion)
	if err != nil {
		return agentAIBindingRecord{}, false, err
	}
	_ = writeJSON(map[string]interface{}{
		"type":              models.AgentEventAISessionBound,
		"session_id":        run.sessionID,
		"message_id":        run.messageID,
		"provider":          run.provider,
		"native_session_id": record.NativeSessionID,
		"source_session_id": record.NativeSessionID,
		"binding_version":   record.BindingVersion,
		"binding_state":     record.State,
	})
	return record, false, nil
}

// journalPartialAssistant 落失败回合的半截输出（spec §4.5）：停止/中途报错
// 的回合若已流出一截文本，journal 留一条 -partial assistant 行——否则跨端/
// 重启回放看到「这轮从未存在」，用户停之前读到一半的内容凭空消失。尽力而为：
// 空输出不落行；僵尸回合不打（agentAIRunSideEffectsAllowed 围栏，与成功出口
// 同款）——finalized 后迟返回的僵尸不许写任何 journal。messageID 加 -partial
// 后缀防与成功行撞 appendMsg 去重键。
func (m *agentAIManager) journalPartialAssistant(journal *agentCoreJournal, diag *agentCoreDiagnostics, run agentAIRun, output *strings.Builder, outMu *sync.Mutex) {
	if journal == nil || output == nil || outMu == nil {
		return
	}
	if !m.agentAIRunSideEffectsAllowed(run.sessionID, run.runSeq, run.guard) {
		return
	}
	// 单一真源门(2026-10-31 健康会话重复气泡防御):run 已有带正文回合完成
	// 时,turn 行已覆盖 assistant 内容,半截输出与 turn 行内容重叠——再落
	// -partial 只会在 detail 回放时成为重复表示。零带正文回合的在途半截文本
	// 仍由 -partial 独家保留(见 test:KeptWithoutTextTurn)。
	if diag.hasTextTurns() {
		return
	}
	outMu.Lock()
	partial := strings.TrimSpace(output.String())
	outMu.Unlock()
	if partial == "" {
		return
	}
	journal.appendAssistant(run.sessionID, agentAssistantMessageID(run.messageID)+"-partial", partial, time.Now().UTC().Format(time.RFC3339))
}

// runAgentCore 跑一次内置内核的 run。
//
// 与 runCLIPass 的关系：spawn 换成了进程内调用，但**对外的事件契约完全一样**
// —— ai.run.started → (ai.session.bound) → ai.delta* → ai.done / ai.error。
// 手机端、服务端、审计都不需要知道这一轮是内核跑的。
//
// 帧的产出路径：内核 Emit 写 io.Pipe 写入端，读端交给 streamAgentAIStdout
// （format=claude_stream_json）。delta 去重、工具活动追踪、session_id 捕获、
// ai.command 配对全部由那条既有管线免费提供。
func (m *agentAIManager) runAgentCore(ctx context.Context, run agentAIRun, writeJSON agentTerminalWriter) {
	defer m.clearRunning(run.sessionID, run.runSeq, writeJSON, run.guard)
	// LIFO：本行后注册，先于 clearRunning 执行——guard 必须在会话复位前把自己
	// 标记为「已正常返回」，否则宽限计时器会误判成僵尸。
	//
	// 两处都必须带 guard：/clear 会把 runSeq 归零、下一回合复用同一个值，僵尸
	// 迟返回时若只比 runSeq，会把新回合的 cancel/activity/guard/done 一并清掉。
	defer m.markRunGuardDone(run.sessionID, run.runSeq, run.guard)

	// 逐回合诊断快照的落点：内核 OnTurn 写，进度心跳与 journal 终态行读。
	// 必须先于 ticker 和 cfg 构造创建——两处都引用它。
	diag := &agentCoreDiagnostics{}
	// 调用记录落盘（AliangCode 留痕，spec §6）：门禁全过后写头行 + 首条 user
	// 行（见下方 journal 落盘段），成功出口写 assistant 行，所有出口经 defer
	// 落 end 行。写失败只 Warn。
	//
	// journalStarted 是幽灵卡闸（2026-11-05）：校验失败回合（上游未起/未指定
	// 模型/会话无消息）连 end 行也不许落——appendLineLocked 会 MkdirAll+
	// O_CREATE 建文件，放行 defer 就会在没有任何对话内容的目录里凭空造出一张
	// 只有失败记录的幽灵会话卡（仪表盘侧边栏出现打不开/没内容的卡）。
	journal := m.coreJournal
	journalStarted := false
	endStatus, endErrMsg := "error", ""
	defer func() {
		if !journalStarted {
			return
		}
		// 内核终态快照的真因优先：IsError 分支在这里只有笼统的
		// 「agentcore run failed」，而终止帧带给手机真因的那段文案经 OnTurn
		// 终态快照回到了宿主——落进 end 行，重开旧会话才能还原「为什么死」。
		if reason := diag.endReason(); reason != "" && endErrMsg == "agentcore run failed" {
			endErrMsg = reason
		}
		journal.appendEndDiagnostics(run.sessionID, endStatus, endErrMsg, diag)
	}()

	if run.cancel != nil {
		defer run.cancel()
	}

	_ = writeJSON(map[string]interface{}{
		"type":         models.AgentEventAIRunStarted,
		"session_id":   run.sessionID,
		"message_id":   agentAssistantMessageID(run.messageID),
		"provider":     run.provider,
		"mode":         run.mode,
		"project_path": run.projectPath,
		"state":        "running",
	})

	// 内核出口解析（spec 二期 §5.0）：每 run 单次解析 + Acquire 一个 run 级槽位。
	// 在模型抽取之前（model 空合法 = 跳过模型过滤，评审修正⑪——探测语义不受
	// 影响）。release 挂 run 终结 defer 全路径（成功/失败/取消/panic 都经这里
	// 释放），必须先于任何提前 return 注册。
	row, releaseEndpoint, egressErr := agentCoreRunEgress(run.sessionID, "")
	if releaseEndpoint != nil {
		defer releaseEndpoint()
	}
	if egressErr != nil {
		// 出口限流（§5.4：不发请求，本地错误含恢复时刻）或候选并发全满（§5.2
		// 重选耗尽）：终止 run，错误透传给用户。
		endErrMsg = egressErr.Error()
		_ = writeJSON(agentAIErrorPayload(run.sessionID, run.messageID, egressErr))
		return
	}

	// 平台代理没起时先自愈一次，否则用户看到的是裸的 Connection refused。
	if err := agentCoreEnsureUpstreamForRow(ctx, row); err != nil {
		endErrMsg = err.Error()
		_ = writeJSON(agentAIErrorPayload(run.sessionID, run.messageID, err))
		return
	}

	// 模型只认手机下发的值。没有就拒绝开跑，不做任何本机兜底——静默换模型
	// 会让账单、上下文窗口、视觉能力全部与用户的选择错配，而且事后无从追查。
	// 参数补全的责任在下发方（手机 / PhoneServer），不在这里。
	model := agentCoreModel(run)
	if model == "" {
		err := fmt.Errorf("未指定模型：本次运行没有收到模型名（收到的是 %q）。请在手机的会话设置里选择模型后重新发送", strings.TrimSpace(run.model))
		endErrMsg = err.Error()
		_ = writeJSON(agentAIErrorPayload(run.sessionID, run.messageID, err))
		return
	}

	messages, sessionContext := m.agentCoreMessages(run)
	if len(messages) == 0 {
		endErrMsg = "会话没有可发送的消息"
		_ = writeJSON(agentAIErrorPayload(run.sessionID, run.messageID, fmt.Errorf("会话没有可发送的消息")))
		return
	}

	// 调用记录落盘（AliangCode 留痕，spec §6）：头行 + 首条 user 行在入口门禁
	// 全过后才写——上游未起/未指定模型这类失败回合必须零痕迹（幽灵卡修复，
	// 2026-11-05）。会话级开关的持久化写点在 create()/message() 的显式改键处
	// （2026-10-31 评审修正）：这里**不**做每 run 进门同步——run 的内存名单
	// 可能还没从 journal 头行水合（手机 v3 恒带 transcript、懒建恢复被历史门
	// 挡住、恢复读失败等），拿未水合的 nil 当权威会把头行里持久化的名单删掉。
	now := time.Now().UTC().Format(time.RFC3339)
	journal.ensureSessionHeader(run.sessionID, run.projectPath, model, run.effort, now, agentCoreJournalOrigin(run), run.disabledMCPServers, run.disabledSkills, run.approvalMode)
	if lastUser, ok := m.lastUserHistoryMessage(run.sessionID); ok {
		ts := now
		if !lastUser.CreatedAt.IsZero() {
			ts = lastUser.CreatedAt.UTC().Format(time.RFC3339)
		}
		journal.appendUser(run.sessionID, run.messageID, lastUser.Content, ts, agentAIJournalAttachmentsFrom(run.attachments))
	}
	journalStarted = true

	// 进度上报：与 CLI 路径同一套节拍与字段，手机端的「已改 N 个文件」直接复用。
	var filesMu sync.Mutex
	filesTouched := make(map[string]struct{})
	fileSink := func(fp string) {
		if fp = strings.TrimSpace(fp); fp == "" {
			return
		}
		filesMu.Lock()
		filesTouched[fp] = struct{}{}
		filesMu.Unlock()
		run.activity.markProgress()
	}
	progressStop := make(chan struct{})
	defer close(progressStop)
	go func() {
		ticker := time.NewTicker(agentAIRunProgressInterval)
		defer ticker.Stop()
		emit := func() {
			filesMu.Lock()
			touched := len(filesTouched)
			filesMu.Unlock()
			_ = writeJSON(map[string]interface{}{
				"type":                models.AgentEventAIRunProgress,
				"session_id":          run.sessionID,
				"message_id":          agentAssistantMessageID(run.messageID),
				"files_touched_count": touched,
				"git_changed_count":   countGitChanged(run.projectPath),
				// 内核逐回合诊断快照（回合数/上下文用量/守卫连击），诊断面板的
				// 实时数据源。尚无回合时为 nil，键不下发。
				"diagnostics": diag.payload(),
			})
		}
		for {
			select {
			case <-progressStop:
				return
			case <-ticker.C:
				emit()
			}
		}
	}()

	limiter := &agentAIOutputLimiter{
		meter: newOutputMeter(agentAIOutputRateWindow, agentAIOutputRateBytes, int64(agentAIOutputCapBytes)),
	}

	// 流式管线：内核写 → 管道 → streamStructuredAIDelta。
	pipeReader, pipeWriter := io.Pipe()
	var output strings.Builder
	var outMu sync.Mutex
	var lastRetry claudeRetryInfo
	var capturedResumeSessionID string

	// 会话绑定：内核的 session id 由我们自己发（system/init 就带），第一次拿到
	// 时落库并发 ai.session.bound。与 CLI 路径同一个 confirmBinding 口径。
	// 围栏与落库整段收在 bindAgentCoreNativeSession 里，便于单独覆盖僵尸形态。
	var bindingOnce sync.Once
	var bindingErr error
	onNativeSessionID := func(nativeSessionID string) {
		bindingOnce.Do(func() {
			if _, _, err := m.bindAgentCoreNativeSession(run, writeJSON, nativeSessionID); err != nil {
				bindingErr = err
				_ = writeJSON(agentAIErrorPayload(run.sessionID, run.messageID, err))
				if run.cancel != nil {
					run.cancel()
				}
			}
		})
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		streamAgentAIStdout(pipeReader, agentAIOutputClaudeStreamJSON, run, writeJSON, limiter, func(text string) {
			outMu.Lock()
			appendAgentAIHistoryCapture(&output, text)
			outMu.Unlock()
		}, fileSink, &lastRetry, &capturedResumeSessionID, onNativeSessionID)
	}()

	// 内核的 session id：优先沿用上一轮的（resume 语义），没有就自己发一个。
	kernelSessionID := strings.TrimSpace(run.resumeSessionID)

	// steer 通道必须在 agentcore.Run 之前挂上：用户可能在第一帧之前就插话，
	// 那批消息要能排进队列被第一次 GetSteeringMessages 取走。
	coreSteer := newAgentAICoreSteerControl(run, writeJSON)
	// activity 必须在 attachCoreSteer 之前赋值：attach 之后其他 goroutine 就能
	// 通过 coreSteerFor 拿到 control 并使用它，晚赋值会有「已挂载但 activity
	// 还是 nil」的窗口（nil 安全但丢活性信号）。
	coreSteer.activity = run.activity
	coreSteer.onStalled = func(reason string) {
		if guard := m.runGuardForActivity(run.activity); guard != nil {
			guard.kill(reason)
			return
		}
		if run.cancel != nil {
			run.activity.setKillReason(reason)
			run.cancel()
		}
	}
	m.attachCoreSteer(run.sessionID, run.runSeq, coreSteer)

	// 子 agent 控制表（L3，2026-11-09）：per-task 停止 + 追加指令。本回合所有
	// 在跑子 agent 登记于此，外部端点按 session_id+task_id 下发控制；回合收尾
	// 由 clearRunning 摘除（与外层 coreSteer 同生命周期）。nil-safe：以下所有
	// 使用点都容忍 nil。
	// 并发闸（2026-11-10 vm130 事故）：主 LLM 自己占一个上游并发槽，N 个并行
	// 子 agent 全部直打上游——账号并发限额直接 429 判死子 run，且重试者自身
	// 也是并发源、退避窗口内兄弟还在打，结构性无解。闸在 LLM 请求之前排队
	// （排队者零上游占用），容量配置化 customer.agentcore.subagent_max_parallel
	// （默认 2，保守宁慢勿死）。
	// SUB-12:闸是设备级的——所有 run 共享 agentCoreSubagentDeviceGateShared,
	// 上限每次 acquire 现读(此前每个 run 各建一份 sem,三个会话各派两个 = 3×上限)。
	subagentControl := newAgentCoreSubagentControlDeviceGated(
		agentCoreSubagentDeviceGateShared,
		func() int { return config.GetGlobalConfig().EffectiveAgentCoreSubagentMaxParallel() },
	)
	m.attachCoreSubagentControl(run.sessionID, run.runSeq, subagentControl)

	// MCP 工具注入（spec §3）：采集→建连→包桥→注册。全部失败也只是空桥，
	// run 照常（纯内置 8 工具）。内核 Registry 后注册者胜，桥与内置工具
	// 名空间不重叠（mcp__ 前缀），互不遮蔽。建连并发度 agentCoreMCPDialConcurrency
	// （8）、每个 server 独立 10s 超时、条目上限 24——全超时时墙钟按批算而非
	// 逐个相加（见 agent_ai_agentcore_mcp.go 常量注释）。关停已解耦。
	raws := agentCoreMCPRawServersIn(agentHome())
	// 全局开关（仪表盘「能力接入 › MCP 全局开关」）：显式关闭时一个 server 都
	// 不连。默认开启——MCP 是既有能力，不能让没配过的人被这个开关误关。
	if !config.GetGlobalConfig().EffectiveAgentCoreMCPEnabled() {
		raws = nil
	}
	if run.readOnly {
		// readOnly run 不注入任何 MCP 工具，对齐 claude 路径同一判据
		// （agent_ai.go runCLIPass 的 readOnly 分支，withAgentReadOnlyPolicy
		// 的 --strict-mcp-config {}）。判据唯一是 run.readOnly：非 fork 的
		// goal run（readOnly=false）保留 MCP；fork 会话的执行 run 也因
		// readOnly=true 被剥离（其 goalIdentity 非 nil，但 goalIdentity 不
		// 参与判定）。
		// 只 gate raws 不 gate 整个调用：closeMCP 恒非 nil，下面 defer 的
		// go closeMCP() 不会因 nil func panic。
		raws = nil
	}
	// 会话级 MCP 开关（聊天页「更多 › MCP」）：按配置原始键过滤。nil = 全部
	// 启用；空切片同样是全部启用（显式「重新打开」）。过滤放在建连之前，
	// 被关掉的 server 连 dial 都不做——省掉子进程与 10s 超时预算。
	if len(run.disabledMCPServers) > 0 {
		disabled := make(map[string]struct{}, len(run.disabledMCPServers))
		for _, name := range run.disabledMCPServers {
			disabled[strings.TrimSpace(name)] = struct{}{}
		}
		kept := raws[:0]
		for _, raw := range raws {
			if _, off := disabled[raw.Name]; off {
				continue
			}
			kept = append(kept, raw)
		}
		raws = kept
	}
	mcpTools, closeMCP := m.agentCoreMCPServerToolDefs(ctx, raws, func(tool, summary string, isErr bool, result string) {
		m.coreJournal.appendTool(run.sessionID, tool, summary, isErr, result)
	})
	registry := agentcore.DefaultRegistry()
	for _, tool := range mcpTools {
		registry.Register(tool)
	}
	defer func() {
		// 慢关停与 run 收尾解耦（Task 2 评审挂账决策）：stdio 关停最坏
		// 10-15s/个（关 stdin→5s 等退出→SIGTERM→再 5s→SIGKILL），串行会
		// 拖住 clearRunning 与下一轮 run。SDK ClientSession.Close 幂等、
		// 进程退出兜底，堆积面受人类 run 节奏约束——fire-and-forget 是
		// v1 的合理取舍。安全前提还有一条：agentcore.Run 同步返回后已无
		// Execute 在飞、桥 per-run 不复用，关停不会撕正在调用的 session。
		go closeMCP()
	}()

	// client/env/approve/logf 构造一次、主 run cfg 与子 agent 桥两处共用：
	// 子 run 必须与主 run 用同一份出网凭据、同一道围栏/shell 策略、同一个
	// 审批闭包（审批贯穿，spec §7）——构造两份就会出两套语义。
	// 带上用户自己的 API key：网关靠它走 user-api-key 通道，不做分组门禁。
	// 不带的话，不在 anthropic-duration 组里的账号会被 403 挡下（见
	// agentCoreAuthToken 注释）。拿不到 key 时 WithAPIKey("") 等价于不带，
	// 行为退回「由代理按分组兜底」。
	// emit 管道提前到子 agent 注入之前：ai.subagent 状态镜像（agentCoreSubagentMirror）
	// 需要把桥的 started/progress/终态写进同一条 ai 帧流（2026-11-07：此前
	// agentcore 派发的子 agent 手机端全程无感知，ai.subagent 通道为 claude 专属）。
	emitFrame, stopEmit := newAgentCoreEmit(ctx, pipeWriter)
	defer stopEmit()
	// 镜像复用 claude 侧同一套基座：run.subagents registry+activity
	// begin/endSubagent（idle 暂停+watchdog subagent ceiling）+同款 payload。
	// run.subagents 为 nil 的防御（直构 run 的测试路径）：mirror 退化为 no-op。
	subagentMirror := &agentCoreSubagentMirror{
		registry:        run.subagents,
		activity:        run.activity,
		emit:            emitFrame,
		sessionID:       run.sessionID,
		messageID:       run.messageID,
		journal:         m.coreJournal,
		worktreeTaskIDs: map[string]bool{},
	}
	if run.subagents == nil {
		subagentMirror = nil
	}
	// 出网客户端读 run 开始时已解析的行（§5.0：单次解析，三解析点看到同一行；
	// row 为 nil/builtin 时 FromRow 落继承链，与一期行为一致）。
	kernelClient := agentcore.NewClient(agentCoreBaseURLFromRow(row)).WithAPIKey(agentCoreAuthTokenFromRow(row))
	kernelEnv := &agentcore.ToolEnv{
		ProjectPath: run.projectPath,
		Env:         agentCoreToolEnv(),
		ScopeCheck:  agentCoreScopeCheck(run),
		ShellPolicy: &agentCoreShellPolicy{run: run},
	}
	// 后台 shell 登记（2026-11-28 后台 shell 批）：登记处 manager 级（跨 run
	// 存活），经 sessionView 绑定本 run 会话（裸 registry 只活在测试）。readOnly
	// run 不注入（与 peer/子 agent 同判据——启动后台进程是写动作；Bash 的
	// run_in_background 参数亦无登记处可用，内核层自报「不支持（请去掉
	// run_in_background 改前台执行）」）。必须在 mainToolEnv 拷贝之前：子
	// agent 桥拿的是拷贝，赋值晚于拷贝则子 run 的后台任务无登记处可落。
	if !run.readOnly {
		kernelEnv.BackgroundShells = m.ensureBackgroundShells().sessionView(run.sessionID)
	}
	// 审批串行门（agentCoreApprovalGate）：单卡语义要求同一时刻只有一张手机
	// 审批卡在等。并行子 agent（内核 Parallelizable 批）会让多个 goroutine
	// 并发进入审批闭包——不互斥既弹多张卡打架，也让 agentCoreApprove 闭包
	// 内的 run 字段（matchedRuleID/policyVersion 等）产生数据竞争。一个门
	// 罩住主层（含对子 agent 桥工具本身的审批）与子 run 内部工具审批两条
	// 链——agentCoreSubagentTools 收到的就是这份已互斥化的闭包。
	var progressTool *agentProgressTool
	if run.allowsOperationProgress() && m.service != nil {
		progressTool = newAgentProgressTool(m.service, run.sessionID, firstNonEmpty(run.runID, run.messageID))
		registry.Register(progressTool)
		defer progressTool.close()
	}
	// 主 run 与子 agent run 共用这份环境（SYNC-16 首片，2026-11-27）：shell
	// 观察者必须随 env 进入子 run——子 agent 里的长命令（构建/测试/下载）此前
	// 对操作进度通道完全静默，用户在手机上看到的是「派完子 agent 就没动静」。
	mainToolEnv := *kernelEnv
	if progressTool != nil {
		mainToolEnv.OnShellStart = progressTool.shellObserver()
	}
	approvalGate := newAgentCoreApprovalGate()
	kernelApprove := approvalGate.wrap(m.agentCoreApprove(run, writeJSON))
	// 内核不 import 日志包，这里把宿主 logger 包一层递进去（签名不同：
	// logger.Warn 是 variadic interface{}）。目前只承载截断这类无事件帧的
	// 内部决策。
	kernelLogf := func(format string, args ...interface{}) {
		logger.Warn(fmt.Sprintf(format, args...))
	}

	// 子 agent 注入（spec：docs/superpowers/specs/2026-10-27-agentcore-subagents-design.md；
	// 原生派发面 2026-11-09：统一 task 路由器，claude Task 同款形态）：
	// readOnly run 不注入（mirror MCP 只读决策——上方 raws=nil 同一判据）。
	// 定义集为空回落内置默认（agentCoreSubagentMergedDefs）——装机即有可用
	// 子 agent（vm459/vm22「没定义=没法派发」事故根治）。router 递归子 run
	// （depth=1），MCP 桥/审批/journal/围栏全部复用主 run 的这一份。注入时
	// 给主 run system prompt 追加机制说明块：模型可见面上必须有「这是
	// 子agent + 可并行 + 生命周期归属 + 上下文隔离 + 写冲突警告」的宣告，
	// 否则自我报告错位且不主动派发（vm459 实测 2026-11-08）。
	subagentPrompt := ""
	if !run.readOnly {
		if router := m.agentCoreSubagentTaskTool(run, kernelClient, &mainToolEnv, kernelApprove, kernelLogf, mcpTools, subagentMirror, subagentControl, writeJSON, row); router != nil {
			registry.Register(router)
			subagentPrompt = agentCoreSubagentMechanismSuffix(router)
		}
		// 中断注入（L1，feat/subagent-interrupted-injection）：上一回合未终态
		// 子 agent 对账进 system prompt——主 LLM 感知中断并可智能重派。装配期
		// 一次求值，本 run 后续派发不受影响；journal=nil 容忍既有测试路径。
		// 先算后补（healInterruptedSubagents）：崩溃僵尸此刻补落 interrupted
		// 终态行，读侧面板不再永卡「运行中」（复核 2026-11-10 ⑤ CONFIRMED P2
		// ——降级收紧后崩溃僵尸失去文件级 end 误降级的「意外覆盖」，须写侧
		// 主动闭合）。只对可写 run 补记：readOnly 不派发子 agent，下一写 run
		// 自会闭合。
		if journal != nil {
			unfinished := journal.unfinishedSubagents(run.sessionID)
			journal.healInterruptedSubagents(run.sessionID, unfinished)
			subagentPrompt += agentCoreSubagentInterruptedSuffix(unfinished)
		}
		// 设备互访工具注入（spec 2026-10-29 §7.2 阶段 1 四件）：与 MCP/子 agent
		// 桥同款宿主注入。桥内共享注册表 handler 实现（POST 编排），自带
		// journal 落行。审批取舍（v1）：写工具免逐次审批，不挂 kernelApprove。
		// 各工具真实门禁不同（agent_peer_tools.go 文件头）：peer_exec=服务端
		// peer ACL + 设备级 peer_exec_enabled 开关（默认开,显式关才拒）+ 审计；peer_fetch_
		// file=同账号 + 目标 file_transfer_v1（无 ACL/开关）；device_note=同账号
		// 即可写（无开关无 ACL，审计靠 metadata updated_by）。readOnly run
		// 剥离（与 MCP 同判据）。
		for _, tool := range m.agentCorePeerTools(run) {
			registry.Register(tool)
		}
	}

	// 监听器工具注入(specs/005-event-listener §5/FR-9,Task 12):四件桥与
	// peer 工具同款宿主注入(agentCorePeerToolBridge,journal 自带)。刻意在
	// readOnly 块外:readOnly run 仍保 listener_list 读面供模型感知既有监听器
	// (create/update/delete 在 agentCoreListenerTools 内按 run.readOnly 剥离,
	// 任务拍板的细粒度门控,宽于 peer 族全剥惯例);config 总闸
	// EffectiveEventListenersEnabled 默认开,显式 false = 零注入。
	for _, tool := range m.agentCoreListenerTools(run) {
		registry.Register(tool)
	}

	// 后台 shell 查询/终止工具（BashOutput/KillShell，2026-11-28 后台 shell
	// 批）：共享构造 agentCoreBackgroundTools（子 agent 桥 bgTools 同一消费
	// 面，主/子两处注入不漂移）；journal 落行与 peer 桥同约定（appendTool nil
	// 接收者安全，coreJournal 为空的既有测试路径经闭包直达兜底，工具照常注
	// 册）。readOnly run 不注入（kernelEnv.BackgroundShells 为 nil 的同一判
	// 定）。桥侧用裸登记处指针即可：read/kill/list 以显式 sessionID
	// （run.sessionID）判定归属，登记处内部强制会话校验；sessionView 适配器
	// 只服务于内核 Begin 无会话参数的注入面（上方 kernelEnv）。
	if !run.readOnly && kernelEnv.BackgroundShells != nil {
		for _, tool := range m.agentCoreBackgroundTools(run) {
			registry.Register(tool)
		}
	}

	hooks := agentCoreLoopHooks(m, run, diag, writeJSON)
	// 失败上报缝（spec 二期 §5.3a）：内核最终失败按选中行 id 落 ReportFailure
	// （401/402 锁存、429 用响应头解析冷却截止 §5.5、5xx/连接失败进摘除计数）。
	// row 为 nil/builtin 时缝不接——builtin/继承链流量经 56432 回环代理，失败由
	// 路由层上报，宿主再报会双计数。
	hooks.OnRequestError = agentCoreRequestErrorReporter(row)
	cfg := &agentcore.Config{
		Client: kernelClient,
		Model:  model,
		// 技能清单注入（渐进披露：名称+描述+路径，正文由模型按需 Read）。
		// 全局关闭或无技能时返回空串，拼接无副作用。子 agent 机制块同理：
		// 无桥时空串，有桥时宣告并行/生命周期语义。
		System:    agentCoreSystemPromptWithContext(run.projectPath, sessionContext) + m.agentCoreSkillsPromptBlock(run) + subagentPrompt,
		Tools:     registry,
		SessionID: kernelSessionID,
		// 会话的 effort 档位（手机选档 → server 透传 → 这里进请求体）。
		// 空串/无法识别的档位在内核侧被丢弃，不下发。
		Effort: run.effort,
		// 手机选定的上下文窗口驱动内核的自动压缩阈值；0 时内核用 200k 兜底。
		ContextWindow: run.contextWindow,
		// 会话级输出上限（聊天页「最大输出 token」）。0 = 未设置 → 内核用
		// defaultMaxTokens（64000，遇 400 逐次减半到 8192）。此前宿主从不设置，
		// 用户以为能调的「max token」在 web 上完全不存在。
		MaxTokens: run.maxTokens,
		// 打转守卫阈值（仪表盘 customer.agentcore.max_identical_tool_turns）；
		// 0 时内核用默认值。子 agent 同参（见 agentCoreSubagentRunner）。
		MaxIdenticalToolTurns: config.GetGlobalConfig().EffectiveAgentCoreMaxIdenticalToolTurns(),
		Env:                   &mainToolEnv,
		Approve: func(ctx context.Context, req agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
			if progressTool != nil && req.ToolName == progressTool.Name() {
				return agentcore.ApprovalResponse{Approved: true}, nil
			}
			return kernelApprove(ctx, req)
		},
		Logf: kernelLogf,
		// 经 newAgentCoreEmit 包装：ctx 取消时关写端解除阻塞，僵尸写侧不再
		// 挂死消费侧（AI run 韧性 L2）。
		Emit:  emitFrame,
		Hooks: hooks,
	}

	result, runErr := agentcore.Run(ctx, cfg, messages)

	// 先关写入端让读端自然收尾，再等它把最后一帧消费完。
	_ = pipeWriter.Close()
	wg.Wait()

	if bindingErr != nil {
		endErrMsg = bindingErr.Error()
		return
	}

	if ctx.Err() != nil {
		// 被停止：内核可能已发过 interrupted 终止帧；若 pipe 已随 cancel 关闭，
		// 该帧会被丢弃（内核忽略这处写错误）。这里统一收敛状态。
		m.journalPartialAssistant(journal, diag, run, &output, &outMu)
		status, errMsg := agentAIRunStoppedStatus(run.activity, limiter)
		finalizeRunSubagents(run, writeJSON)
		statusPayload := map[string]interface{}{
			"type":       models.AgentEventAIStatus,
			"session_id": run.sessionID,
			"status":     status,
		}
		if errMsg != "" {
			statusPayload["error"] = errMsg
		}
		_ = writeJSON(statusPayload)
		endStatus = "stopped"
		if errMsg != "" {
			endErrMsg = errMsg
		}
		return
	}

	// 内核的终止帧已经以 is_error=true 发过 → 流式管线已转成 ai.error，不再补。
	// runErr 非空但 IsError 为 false 的情形（理论上只有「内核内部报错但没走到
	// 终止帧」）才需要宿主兜底。
	if result != nil && result.IsError {
		// 真因不再吞掉：优先取内核结构化 ErrMessage，其次 runErr。写进 journal
		// 的 end 记录 + 日志，否则线上只剩笼统的「agentcore run failed」无法复盘
		// （2026-10-28 ai_3p18eg1aYQvE 事故）。
		reason := strings.TrimSpace(result.ErrMessage)
		if reason == "" && runErr != nil {
			reason = runErr.Error()
		}
		if reason == "" {
			reason = "agentcore run failed"
		}
		endErrMsg = reason
		logger.Warn(fmt.Sprintf("[agentcore] run failed session=%s msg=%s err=%s",
			run.sessionID, run.messageID, reason))
		m.journalPartialAssistant(journal, diag, run, &output, &outMu)
		finalizeRunSubagents(run, writeJSON)
		return
	}
	if runErr != nil {
		endErrMsg = runErr.Error()
		m.journalPartialAssistant(journal, diag, run, &output, &outMu)
		finalizeRunSubagents(run, writeJSON)
		_ = writeJSON(agentAIErrorPayload(run.sessionID, run.messageID, runErr))
		return
	}

	outMu.Lock()
	assistantOutput := output.String()
	outMu.Unlock()
	filesMu.Lock()
	filesTouchedCount := len(filesTouched)
	filesMu.Unlock()

	if m.agentAIRunSideEffectsAllowed(run.sessionID, run.runSeq, run.guard) {
		m.appendAssistantHistory(run.sessionID, run.runSeq, run.messageID, assistantOutput)
		// 单一真源门:带正文回合已完成时 turn 行已覆盖 assistant 内容,run 级
		// 累计行(内容=各回合拼接,与任何单行都不等,server 内容去重接不住)
		// 不再落 journal——否则 detail 回放出现重复大气泡。零带正文回合时
		// assistantOutput 为空,appendMsg 空文本守卫本就不落行。
		if !diag.hasTextTurns() {
			journal.appendAssistant(run.sessionID, agentAssistantMessageID(run.messageID), assistantOutput, time.Now().UTC().Format(time.RFC3339))
		}
		endStatus = "success"
		m.setAgentAIResumeSessionIDIfEmpty(run.sessionID, run.runSeq, capturedResumeSessionID)
		// 记忆提取(spec §5):正常成功回合收尾后异步小提取;中断/stopped/
		// 失败/僵尸迟返回不提取(被丢弃的输出没有记忆价值)。detached,
		// 任何失败只 Warn 绝不影响 run(与 journal 同族纪律)。
		m.agentCoreMemoryExtractAsync(run.projectPath, agentCoreModel(run), run.effort,
			agentCoreLastUserText(messages), assistantOutput)
		// OpenViking capture(spec Phase2 §7.3):同门控旁路,把本回合用户消息
		// 与助手正文沉淀到 OpenViking(remember 受理,服务端后台抽取)。
		// detached+60s+全兜底,失败只 Warn 绝不影响 run。
		openvikingCaptureAsync(run.sessionID,
			agentCoreLastUserText(messages), assistantOutput)
		// 刻意跳过 ccPeerSessionJSONL / appendLineageMarker：那是 Claude CLI 的
		// transcript 谱系修补，内核没有对应的 JSONL 文件。
		//
		// 方案请求必须一起关在围栏内：emitOptionRequest 只看 runSeq，而 /clear
		// 归零后新回合复用同一个值。僵尸迟返回若照样写 session.pendingOption，
		// 新回合正在等用户选择的那张卡会被顶掉，用户点下去 option_id 对不上，
		// 选择被静默丢弃。
		if blocks := extractAgentAIOptionBlocks(assistantOutput); len(blocks) > 0 {
			m.emitOptionRequest(run, writeJSON, blocks)
		}
	} else {
		// 僵尸迟返回：强拆之后 runSeq 未变但已打 finalizedRunSeq 标记（或该回合
		// 早已被新回合顶替），这些非帧副作用会污染 Retry 新回合的历史/恢复点，
		// 必须丢弃（spec §2.4 / §3.2.2）。
		// endStatus 保持默认 "error"：deferred journal.appendEnd 必须体现
		// 「这一轮没有落库的成功结果」，否则 journal 会出现 end(success) 却查无
		// assistant 行的自相矛盾记录。
		//
		// 恢复点与绑定的撤销**不在这里**：判死路径必先 kill() → cancel()，僵尸
		// 迟返回一定先在上面 ctx.Err() != nil 的 stopped 早退处 return，走不到本段
		// （本段只在取消被忽略、run 正常返回等边缘形态才可达）。撤销已经由
		// finalizeStalledGuard 在身份校验的同一临界区内做掉，这里只兜历史/日志
		// 这类非帧写入。
		guardMounted := run.guard != nil
		m.mu.Lock()
		session := m.sessions[run.sessionID]
		runSeqSame := session != nil && session.runSeq == run.runSeq
		finalized := session != nil && session.finalizedRunSeq == run.runSeq
		m.mu.Unlock()
		logger.Warn(fmt.Sprintf("[ai.run.zombie_discard] session=%s runSeq=%d run=%s guard_mounted=%t runseq_same=%t finalized=%t reason=stale_side_effects",
			run.sessionID, run.runSeq, run.runID, guardMounted, runSeqSame, finalized))
	}

	done := map[string]interface{}{
		"type":                models.AgentEventAIDone,
		"session_id":          run.sessionID,
		"message_id":          agentAssistantMessageID(run.messageID),
		"files_touched_count": filesTouchedCount,
		"git_changed_count":   countGitChanged(run.projectPath),
	}
	if sid := strings.TrimSpace(capturedResumeSessionID); sid != "" {
		// 字段名沿用 claude_session_id：服务端按这个键持久化 sourceSessionId
		// 并在下一轮回填 resume_session_id，与 provider 无关。
		done["claude_session_id"] = sid
	}
	finalizeRunSubagents(run, writeJSON)
	_ = writeJSON(done)
}

// agentCoreDiagnostics 聚合内核逐回合快照（LoopHooks.OnTurn 的落点），供
// 进度心跳与 journal 终态行消费——诊断面板的数据源。写侧是内核 OnTurn 回调
// （内核单 goroutine 串行触发），读侧是进度 ticker goroutine，跨 goroutine
// 用互斥锁保护。
type agentCoreDiagnostics struct {
	mu   sync.Mutex
	snap agentcore.TurnSnapshot
	// textTurns:本 run 已完成且带正文的回合数(OnTurnEnd 且 text 非空)。
	// journal 单一真源门的依据——有带正文回合即意味着 turn 行已覆盖该 run
	// 的 assistant 内容,-partial/run 级累计行都只会成为重复表示。
	textTurns int
	// toolTimeoutNotified 是本 run 已提示过超时的工具名集合。模型超时后重试
	// 同一命令很常见，每条都发一次 ai.run.notice 会把提示条刷成噪音、淹没真正
	// 的信号；同一工具每 run 只提示一次。nil 接收者安全。
	toolTimeoutNotified map[string]struct{}
}

// markToolTimeoutNotified 报告「这个工具的超时提示是否该发」：首次返回 true，
// 之后同 run 同工具返回 false。nil 接收者按「不提示」处理（测试路径）。
func (d *agentCoreDiagnostics) markToolTimeoutNotified(tool string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.toolTimeoutNotified == nil {
		d.toolTimeoutNotified = make(map[string]struct{}, 4)
	}
	if _, seen := d.toolTimeoutNotified[tool]; seen {
		return false
	}
	d.toolTimeoutNotified[tool] = struct{}{}
	return true
}

// noteTextTurn 记录一个带正文回合完成(OnTurnEnd 且 text 非空)。
func (d *agentCoreDiagnostics) noteTextTurn() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.textTurns++
	d.mu.Unlock()
}

// hasTextTurns 报告本 run 是否已有带正文回合完成。
func (d *agentCoreDiagnostics) hasTextTurns() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.textTurns > 0
}

func (d *agentCoreDiagnostics) set(s agentcore.TurnSnapshot) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.snap = s
	d.mu.Unlock()
}

// payload 返回进 ai.run.progress 的扁平 diagnostics 字段。尚无任何回合时
// 返回 nil——不下发空壳字段，心跳负载保持最小。JSON 键与
// models.AgentVibeDiagnostics 的 json tag 一一对应，手机端两路（实时心跳 /
// 详情回放）按同一套字段消费。
func (d *agentCoreDiagnostics) payload() map[string]interface{} {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.snap
	if s.Turns == 0 {
		return nil
	}
	out := map[string]interface{}{
		"turns":          s.Turns,
		"context_tokens": s.ContextTokens,
		"context_window": s.ContextWindow,
		"dup_streak":     s.DupStreak,
		"err_streak":     s.ErrStreak,
		"trunc_streak":   s.TruncStreak,
		"elapsed_ms":     s.ElapsedMs,
	}
	if s.StopReason != "" {
		out["stop_reason"] = s.StopReason
	}
	if s.Terminal {
		out["terminal"] = true
		if s.Reason != "" {
			out["reason"] = s.Reason
		}
	}
	return out
}

// endReason 返回终态真因（终态快照的 Reason）。journal end 行用它把
// 「agentcore run failed」这类笼统文案升级成内核给出的真因。
func (d *agentCoreDiagnostics) endReason() string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.snap.Terminal {
		return ""
	}
	return strings.TrimSpace(d.snap.Reason)
}

// agentCoreLoopHooks 组装内核的循环钩子。
//
// steering 与收尾追补共用同一个 drain：前者在**每次** LLM 调用前取走运行中
// 插话（这正是插话生效的时机）；后者兜住「插话在最后一轮流式尾声才排进队列、
// 已经没有下一次调用」的情形——不追补的话插话会悬在队列里没有回复，直到用户
// 下一条消息才被看到（2026-10-26 实测）。两个钩子先到先得，drain 排空队列，
// 不会重复投递。PrepareRequest / FinishTurn 留空——前者的诉求（改 system /
// max_tokens）已在 Config 里静态给定，后者没有消费方。
//
// 子 run（子 agent 桥递归）的 Config 显式 Hooks=nil，OnToolCall 只在主 run
// 生效——子 run 内置工具的轨迹由 agentCoreJournalToolDecorator 装饰器落行，
// 不经这里。
// diag 可为 nil（测试路径）：OnTurn 的 set 对 nil 接收者直接短路。
// emitAgentCoreToolTimeoutNotice 把「工具超时」这件事送到用户眼前。
//
// 为什么需要它：工具超时后内核只回模型一句错误，模型通常自己重试下一轮——
// 用户那边看到的只是「半天没动静」。2026-11-01 事故里那条命令卡了 1 小时 58
// 分，用户全程在手机上等，没有任何提示。这里补一条 ai.run.notice（信息性帧，
// 不终止回合），网页/手机渲染成系统提示条。
//
// 去重：同一 run 内同一工具只提示一次。模型重试同一命令很常见，每条都弹一遍
// 会把提示条刷成噪音，反而淹没真正的信号。
func emitAgentCoreToolTimeoutNotice(writeJSON agentTerminalWriter, run agentAIRun, diag *agentCoreDiagnostics, toolName string) {
	if writeJSON == nil {
		return
	}
	if !diag.markToolTimeoutNotified(toolName) {
		return
	}
	_ = writeJSON(map[string]interface{}{
		"type":       models.AgentEventAIRunNotice,
		"session_id": run.sessionID,
		"message_id": agentAssistantMessageID(run.messageID),
		"code":       "tool_timeout",
		"detail":     toolName,
	})
}

func agentCoreLoopHooks(m *agentAIManager, run agentAIRun, diag *agentCoreDiagnostics, writeJSON agentTerminalWriter) agentcore.LoopHooks {
	// 本回合自动压缩序号（journal 去重键用；每回合独立计数）。
	autoCompactSeq := 0
	// 逐回合 transcript 落 journal 的回合序号（run 内 1 起）。
	turnN := 0
	return agentcore.LoopHooks{
		GetSteeringMessages: func() []agentcore.Message {
			return m.drainAgentCoreSteering(run)
		},
		GetFollowUpMessages: func() []agentcore.Message {
			return m.drainAgentCoreSteering(run)
		},
		// 每回合把 assistant 完整文本 + thinking + 工具名落 journal（kind=turn），
		// 补齐 run 末单条 assistant 丢失的中间叙述与 thinking。围栏与收尾
		// assistant 行同款：僵尸回合（guard 被换/runSeq 顶替）的 transcript 同样
		// 不得落盘，否则 journal 会出现 turn 行却查无 assistant 行的自相矛盾。
		OnTurnEnd: func(tr agentcore.TurnResult) {
			if !m.agentAIRunSideEffectsAllowed(run.sessionID, run.runSeq, run.guard) {
				return
			}
			turnN++
			tools := make([]string, 0, len(tr.ToolCalls))
			for _, tc := range tr.ToolCalls {
				if tc.Name != "" {
					tools = append(tools, tc.Name)
				}
			}
			m.coreJournal.appendAssistantTurn(run.sessionID, run.messageID, turnN, tr.Text, tr.Thinking, tr.StopReason, tools)
			if strings.TrimSpace(tr.Text) != "" {
				diag.noteTextTurn()
			}
		},
		// 自动压缩替换了历史 → 同步落回会话 history。不落的话 next run 又从
		// 旧历史重建，压缩白做（而且每轮 run 都会重新烧一次摘要请求）。
		// 自动压缩也落 journal（spec §4.5）：手动 /compact 由
		// handleAgentCoreCompactCommand 落账（不经本钩子），此处只覆盖内核
		// 自动路径（窗口触发/上下文溢出触发）。user 行用合成命令名 "/compact(auto)"
		// 与手动命令区分；同回合多次自动压缩靠 runSeq+序号去重键区分
		//（appendMsg 按 messageID 去重，固定 id 会让第二次压缩不落行）。
		OnCompact: func(messages []agentcore.Message, info agentcore.CompactInfo) {
			m.replaceAgentCoreHistory(run.sessionID, run.runSeq, messages)
			autoCompactSeq++
			ts := time.Now().UTC().Format(time.RFC3339)
			compactID := fmt.Sprintf("compact-auto-%d-%d", run.runSeq, autoCompactSeq)
			m.coreJournal.ensureSessionHeader(run.sessionID, run.projectPath, agentCoreModel(run), run.effort, ts, agentCoreJournalOrigin(run), run.disabledMCPServers, run.disabledSkills, run.approvalMode)
			m.coreJournal.appendUser(run.sessionID, compactID, "/compact(auto)", ts)
			m.coreJournal.appendAssistant(run.sessionID, agentAssistantMessageID(compactID),
				fmt.Sprintf("✓ 上下文已自动压缩：约 %s → %s tokens（%d 条早期消息已折叠为摘要）。",
					agentAITokenCountLabel(info.PreTokens), agentAITokenCountLabel(info.PostTokens), info.Removed), ts)
		},
		// 内置工具的 journal 轨迹（spec §4.5 的缺口修复）：内核钩子在主循环
		// 同步路径上触发，appendTool 自带锁、失败只 Warn，不阻塞不 panic。
		// 桥接工具（MCP mcp__* / 子 agent 桥）各自已带 onCall 落行——而桥名
		// 恒不在内置名集里（MCP 恒 mcp__ 前缀、子 agent 桥名消解时避开
		// reserved），所以按内置名集过滤恰好不重不漏：内置工具记一次，
		// 桥接工具保持各自原有一行，不会双记。
		OnToolCall: func(name string, input map[string]interface{}, res agentcore.ToolResult) {
			// 超时是**用户需要知道**的事件，不只是模型需要知道：用户可能正
			// 在手机上干等，而工具超时后模型只会自己看到一句错误然后继续重试。
			// 走 ai.run.notice（信息性帧，不终止回合），手机/网页会渲染成一条
			// 系统提示条。放在内置工具判定之前——MCP/子 agent 桥工具超时同样
			// 值得让用户看到。
			if res.TimedOut {
				emitAgentCoreToolTimeoutNotice(writeJSON, run, diag, name)
			}
			if !agentCoreKernelBuiltinTools[name] {
				return
			}
			m.coreJournal.appendTool(run.sessionID, name, summarizeAgentCoreKernelTool(name, input), res.IsError, res.Content)
		},
		// 逐回合诊断快照：内核每回合发起请求前、以及终止时把运行状态交给宿主，
		// 存进 diag 供进度心跳与 journal 终态行消费（诊断面板数据源）。
		OnTurn: func(snap agentcore.TurnSnapshot) {
			diag.set(snap)
		},
	}
}

// agentCoreKernelBuiltinTools 是内核内置工具名集，从 DefaultRegistry 派生
// （内核加第 9 个工具自动跟进，不留手抄清单漂移缺口）。与子 agent 桥的
// agentCoreSubagentReservedNames 同源派生但各留各的：两者语义不同（journal
// 过滤 vs 桥名回避），合并会让两处修改互相牵连。
var agentCoreKernelBuiltinTools = func() map[string]bool {
	names := map[string]bool{}
	for _, def := range agentcore.DefaultRegistry().Defs() {
		names[def.Name] = true
	}
	return names
}()

// agentCoreKernelToolSummaryCapRune 是 journal 摘要的 rune 上限。journal 每次工具
// 调用一行，Read/Bash 的输入动辄几千字符，不截会撑爆文件（spec §4.5）。
const agentCoreKernelToolSummaryCapRune = 4096

// summarizeAgentCoreKernelTool 拼内核内置工具的 journal 摘要：
// "name key=value…"（value 简单 fmt，map/slice 走 %v）。键序 sort 保证确定性
// （map 遍历随机，不排则同行输入每次落盘形状都不同）。整体超
// agentCoreKernelToolSummaryCapRune 按 []rune 截断加 "…(truncated)"——不按字节
// 切，防在切点劈开多字节 rune（36bcc43 教训；本包 desc/summary 的字节级截断
// 已知有此观感限制，新代码不再引入）。
func summarizeAgentCoreKernelTool(name string, input map[string]interface{}) string {
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(name)
	for _, k := range keys {
		b.WriteString(" " + k + "=" + fmt.Sprintf("%v", input[k]))
	}
	out := b.String()
	runes := []rune(out)
	if len(runes) <= agentCoreKernelToolSummaryCapRune {
		return out
	}
	return string(runes[:agentCoreKernelToolSummaryCapRune]) + "…(truncated)"
}

// ---------------------------------------------------------------------------
// steering（回合中插话）
// ---------------------------------------------------------------------------

// agentAICoreSteerControl 是内置内核 run 的 steer 通道。
//
// 与 claude 的 stdin 通道不同，内核没有可写的管道：插话只能排队，由
// LoopHooks.GetSteeringMessages 在**下一次 LLM 调用前**取走并折进上下文。
// 因此这里的 deliver 永远返回 "queued"（不是 "applied"）——真正「已进入
// 上下文」的时刻只有 drain 那一刻，那时才发 applied ack。把 deliver 直接
// 报成 applied 会撒谎：消息可能还在队列里 run 就结束了。
//
// 三个结果口径与 codex/claude 通道一致：queued / applied / not_running。
type agentAICoreSteerControl struct {
	mu        sync.Mutex
	sessionID string
	runSeq    int
	write     agentTerminalWriter
	closed    bool
	queue     []agentAISteerMessage
	// activity 用于把「插话被取走」计入 run 活性（spec §3.3.1）：内核 drain 发生
	// 在下一次 LLM 调用前，那一瞬间说明回合确实活着。
	activity *agentAIActivity
	// onStalled 在活性窗到期且判定回合无响应时回调（生产接线 = guardian kill）。
	// nil = 完全不起活性窗（既不发失败 ack 也不判死），仅供测试使用。
	onStalled func(reason string)
	// pending 记每条排队插话的活性窗计时器，drain/close 时停掉。
	pending map[string]*time.Timer
}

func newAgentAICoreSteerControl(run agentAIRun, write agentTerminalWriter) *agentAICoreSteerControl {
	return &agentAICoreSteerControl{
		sessionID: run.sessionID,
		runSeq:    run.runSeq,
		write:     write,
	}
}

// deliver 把一条 steer 排进队列。closed 之后拒绝（run 已结束）。
//
// ImageBlocks 与 Content 一起入队，由 drain 转成「text 块 + image 块」。
// 注意 ImageBlocks 在 ai.steer 入口就已经是 base64（见 agentAISteerMessage
// 的注释），排队期间不依赖任何临时文件。
func (c *agentAICoreSteerControl) deliver(msg agentAISteerMessage) (string, error) {
	if c == nil {
		return "not_running", errors.New("agentcore steer control is unavailable")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "not_running", errors.New("agentcore turn ended before steer was applied")
	}
	c.queue = append(c.queue, msg)
	c.armLivenessLocked(msg.MessageID)
	return "queued", nil
}

// armLivenessLocked 给一条刚入队的插话起活性窗。调用方必须持有 c.mu。
//
// activity 为 nil 时直接不起窗（fail-safe）：没有活性就分不清「死」和「在等
// 审批」，宁可不判死也不误杀合法等待。生产路径在 attachCoreSteer 之前一定
// 赋好 activity，所以这只在接线错误时退化。
//
// onStalled 为 nil 时同样不起窗（同义 fail-safe）：没有收尾回调就只剩一条
// 失败 ack，判死也无从收敛，不如不判。仅供测试使用。
func (c *agentAICoreSteerControl) armLivenessLocked(messageID string) {
	if steerLivenessWindow <= 0 || c.onStalled == nil || c.activity == nil {
		return
	}
	if c.pending == nil {
		c.pending = make(map[string]*time.Timer)
	}
	if timer := c.pending[messageID]; timer != nil {
		timer.Stop()
	}
	c.pending[messageID] = time.AfterFunc(steerLivenessWindow, func() { c.expire(messageID) })
}

// expire 在活性窗到期时检查插话是否仍未被取走。
//
// 仍在队列且回合处于非等待态、且已静默满一个完整窗口 → 判死：给手机一条失败
// ack（code=turn_stalled），再触发 guardian 收尾。等待态（工具/子代理/审批）
// 与仍在出字的回合都是合法静默，插话继续排队，由各自天花板 + stale 扫描器
// 收敛，这里不误报（spec §3.3.4）。
func (c *agentAICoreSteerControl) expire(messageID string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	// 合法静默有两种，都不能判死：
	//   1) 等待态（审批/工具/子代理）——各自有天花板兜底；
	//   2) 回合仍在出字——delta 会 bump lastActivityAt，距今还没满一个窗口。
	// 只有「非等待态 且 已静默 ≥ 一个完整窗口」才判死（与 stale 扫描器同一口径）。
	// 到期即作废本窗、不动队列：不重置，避免静默等待被无限续期。
	if c.activity != nil && (c.activity.idlePaused() || c.activity.idleFor() < steerLivenessWindow) {
		delete(c.pending, messageID)
		c.mu.Unlock()
		return
	}
	// 判死即消费：在持锁段把它从队列里摘掉，否则解锁后 drain 可能同一瞬间
	// 取走它并发一条 applied ack，造成同一 messageID 先 applied 后 error 双帧。
	stillQueued := false
	kept := c.queue[:0]
	for _, item := range c.queue {
		if item.MessageID == messageID {
			stillQueued = true
			continue
		}
		kept = append(kept, item)
	}
	c.queue = kept
	delete(c.pending, messageID)
	write := c.write
	sessionID := c.sessionID
	runSeq := c.runSeq
	onStalled := c.onStalled
	var idle time.Duration
	if c.activity != nil {
		idle = c.activity.idleFor()
	}
	c.mu.Unlock()

	if !stillQueued {
		return
	}
	logger.Warn(fmt.Sprintf("[ai.steer.stalled] session=%s runSeq=%d message_id=%s idle=%s stall_cb_wired=%t",
		sessionID, runSeq, messageID, idle, onStalled != nil))
	emitAgentAISteerAck(write, sessionID, messageID, "error", "回合无响应已判死，请重试", "turn_stalled")
	if onStalled != nil {
		onStalled("steer_stalled")
	}
}

// stopLivenessLocked 停掉若干条插话的活性窗。调用方必须持有 c.mu。
func (c *agentAICoreSteerControl) stopLivenessLocked(ids []string) {
	for _, id := range ids {
		if timer := c.pending[id]; timer != nil {
			timer.Stop()
			delete(c.pending, id)
		}
	}
}

// drain 取走全部排队插话，转成内核消息，并逐条发 applied ack。
//
// 由内核在每次 LLM 调用前调用（run goroutine）。取走即视为「已进入上下文」：
// 返回的消息会被 loop.go 立刻 append 进 history，紧接着就是请求组装。
//
// 带图插话发成块消息（text 块 + image 块），纯文字仍发纯字符串——单块文本
// 用字符串能让上游少一层解析，也更贴近真实 claude-code 的请求形状。
func (c *agentAICoreSteerControl) drain() []agentcore.Message {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	queued := c.queue
	c.queue = nil
	write := c.write
	sessionID := c.sessionID
	ids := make([]string, 0, len(queued))
	for _, item := range queued {
		ids = append(ids, item.MessageID)
	}
	c.stopLivenessLocked(ids)
	c.mu.Unlock()

	out := make([]agentcore.Message, 0, len(queued))
	for _, item := range queued {
		out = append(out, agentCoreSteerMessage(item))
		// drain 发生在下一次 LLM 调用前，是回合活着的直接证据；bump 是原子的，
		// 不需要持锁（此处已在锁外）。
		if c.activity != nil {
			c.activity.bump()
		}
		emitAgentAISteerAck(write, sessionID, item.MessageID, "applied", "", "")
	}
	return out
}

// agentCoreSteerMessage 把一条排队插话转成内核消息。
//
// item.ImageBlocks 是 ai.steer 入口就编好的 base64（不是路径）：插话可能排队
// 很久才被 drain，路径指向的临时文件早被清理了。这里只做形状转换。
func agentCoreSteerMessage(item agentAISteerMessage) agentcore.Message {
	images := make([]agentcore.ContentBlock, 0, len(item.ImageBlocks))
	for _, block := range item.ImageBlocks {
		source, _ := block["source"].(map[string]interface{})
		if source == nil {
			continue
		}
		src := &agentcore.ImageSource{}
		src.Type, _ = source["type"].(string)
		src.MediaType, _ = source["media_type"].(string)
		src.Data, _ = source["data"].(string)
		src.URL, _ = source["url"].(string)
		if src.Data == "" && src.URL == "" {
			continue
		}
		images = append(images, agentcore.ContentBlock{Type: agentcore.BlockTypeImage, Source: src})
	}
	if len(images) == 0 {
		return agentcore.TextMessage("user", item.Content)
	}
	blocks := make([]agentcore.ContentBlock, 0, len(images)+1)
	if strings.TrimSpace(item.Content) != "" {
		blocks = append(blocks, agentcore.ContentBlock{Type: agentcore.BlockTypeText, Text: item.Content})
	}
	blocks = append(blocks, images...)
	return agentcore.BlocksMessage("user", blocks)
}

// close 是 run 结束时的兜底：把仍未取走的插话逐个 ack 成 not_running，
// 否则手机上的气泡会永远停在 pending。
func (c *agentAICoreSteerControl) close(result, errMsg, code string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	queued := c.queue
	c.queue = nil
	c.closed = true
	// 关通道时把所有未到期的活性窗一并停掉：否则已 close 的通道上还会有
	// AfterFunc 在活性窗到期后醒来读 c.activity，造成无谓的判定与日志。
	for id, timer := range c.pending {
		timer.Stop()
		delete(c.pending, id)
	}
	c.mu.Unlock()
	for _, item := range queued {
		emitAgentAISteerAck(c.write, c.sessionID, item.MessageID, result, errMsg, code)
	}
}

// drainAgentCoreSteering 是 LoopHooks.GetSteeringMessages 的实现。
//
// runSeq 必须校验：run 是异步的，会话上挂的通道可能已经属于下一轮了，
// 拿错通道会把别人的插话折进这一轮的上下文。
func (m *agentAIManager) drainAgentCoreSteering(run agentAIRun) []agentcore.Message {
	m.mu.Lock()
	session := m.sessions[run.sessionID]
	var control *agentAICoreSteerControl
	if session != nil && session.runSeq == run.runSeq {
		control = session.coreSteer
	}
	m.mu.Unlock()
	if control == nil {
		return nil
	}
	return control.drain()
}

// attachCoreSteer 把内核 steer 通道挂到会话上，供 ai.steer 路由查找。
// 与 attachClaudeSteer 同口径：只在 runSeq 仍匹配时挂载。
func (m *agentAIManager) attachCoreSteer(sessionID string, runSeq int, control *agentAICoreSteerControl) {
	if control == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if session := m.sessions[sessionID]; session != nil && session.runSeq == runSeq {
		session.coreSteer = control
	}
}

// attachCoreSubagentControl 把子 agent 控制表挂到会话上（L3）。与 attachCoreSteer
// 同口径：只在 runSeq 仍匹配时挂载——迟到的 run 不得覆盖当前回合的控制面
// （覆盖等于把外部控制接到已死的 goroutine 表上，子 agent 看着在跑却停不掉）。
func (m *agentAIManager) attachCoreSubagentControl(sessionID string, runSeq int, control *agentCoreSubagentControl) {
	if control == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if session := m.sessions[sessionID]; session != nil && session.runSeq == runSeq {
		session.subagentControl = control
	}
}

// coreSubagentControlFor 取当前回合的子 agent 控制表。sessionID+runSeq 双校验：
// 控制面绑回合，不是绑会话——会话上可能已经换了下一轮（子 agent 早已收工）。
// 返回 nil 表示「没有在跑的 agentcore 回合」，调用方按 not_running 回。
func (m *agentAIManager) coreSubagentControlFor(sessionID string, runSeq int) *agentCoreSubagentControl {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[sessionID]
	if session == nil || session.subagentControl == nil {
		return nil
	}
	if runSeq > 0 && session.runSeq != runSeq {
		return nil
	}
	return session.subagentControl
}

// subagentControl 是子 agent 控制入口（L3）：per-task 停止 / 追加指令 /
// 在跑清单。
//
// 语义边界（必须先说清，否则调用方会误判）：
//   - 它**只**管 agentcore 内核派发的子 agent。claude/codex 的子 agent 由各自
//     CLI 托管，本进程拿不到句柄——那里返回 unsupported，不假装成功。
//   - 停止是「让这个子 run 走 interrupted 收尾」，不是杀进程：子 run 与主 run
//     同进程，内核在回合边界轮询 ctx，停止最多等到当前这个 LLM 调用/工具执行
//     协作式结束。
//   - 追加指令是排队语义：真正进入上下文发生在子 run 下一次 LLM 调用前。若
//     子 run 在那之前就收工了，指令不会生效（与主 run 的 steer 同款诚实口径）。
func (m *agentAIManager) subagentControl(msg map[string]interface{}, writeJSON agentTerminalWriter) {
	if writeJSON == nil {
		return
	}
	reply := func(payload map[string]interface{}) {
		payload["type"] = models.AgentEventAISubagentControlAck
		payload["acked_at"] = time.Now().UTC().Format(time.RFC3339Nano)
		_ = writeJSON(payload)
	}
	sessionID := strings.TrimSpace(remoteString(msg, "session_id"))
	if sessionID == "" {
		reply(map[string]interface{}{"result": "error", "error": "ai.subagent.control missing session_id", "code": "bad_request"})
		return
	}
	action := strings.ToLower(strings.TrimSpace(remoteString(msg, "action")))
	taskID := strings.TrimSpace(remoteString(msg, "task_id"))
	runSeq := 0
	if raw, ok := msg["run_seq"].(float64); ok {
		runSeq = int(raw)
	}
	runID := strings.TrimSpace(remoteString(msg, "run_id"))
	// run_id 与 run_seq 二选一即可（服务端两种口径都下发过）；都给时以 run_id
	// 为准做一次额外核对，防止把控制下到别的回合上。
	if runID != "" {
		m.mu.Lock()
		session := m.sessions[sessionID]
		if session != nil && session.activeRunID != "" && session.activeRunID != runID {
			activeRunID := session.activeRunID
			m.mu.Unlock()
			logger.Info(fmt.Sprintf("ai.subagent.control: ignored stale run session=%s requested=%s active=%s", sessionID, runID, activeRunID))
			reply(map[string]interface{}{"result": "not_running", "task_id": taskID, "error": "run already finished", "code": "stale_run"})
			return
		}
		m.mu.Unlock()
	}
	control := m.coreSubagentControlFor(sessionID, runSeq)
	if control == nil {
		reply(map[string]interface{}{"result": "not_running", "task_id": taskID, "error": "no agentcore turn is running for this session", "code": "turn_ended"})
		return
	}
	switch action {
	case "list":
		reply(map[string]interface{}{"result": "ok", "subagents": control.active()})
	case "stop":
		if n := control.stop(taskID); n == 0 {
			reply(map[string]interface{}{"result": "not_found", "task_id": taskID, "error": "no such live subagent (already finished?)", "code": "task_not_found"})
			return
		}
		reply(map[string]interface{}{"result": "stopping", "task_id": taskID})
	case "steer", "message":
		content := remoteString(msg, "content")
		if strings.TrimSpace(content) == "" {
			reply(map[string]interface{}{"result": "error", "task_id": taskID, "error": "content is empty", "code": "bad_request"})
			return
		}
		if !control.steerTo(taskID, content) {
			reply(map[string]interface{}{"result": "not_found", "task_id": taskID, "error": "no such live subagent, or it already finished before the message could be queued", "code": "task_not_found"})
			return
		}
		reply(map[string]interface{}{"result": "queued", "task_id": taskID})
	case "":
		reply(map[string]interface{}{"result": "error", "error": "action is required (list|stop|steer)", "code": "bad_request"})
	default:
		reply(map[string]interface{}{"result": "unsupported", "error": fmt.Sprintf("unknown action %q", action), "code": "unsupported_action"})
	}
}

// ---------------------------------------------------------------------------
// 审批
// ---------------------------------------------------------------------------

// boundaryApprovalReason 把边界守卫的规则 ID 翻译成审批卡上的人话原因。
// 三个内核（agentcore/claude CLI/codex）的审批卡共用：规则命中时边界原因
// 优先于各自上游自带的原因；未命中返回空串，卡片保持原样。
func boundaryApprovalReason(ruleID string) string {
	switch ruleID {
	case "outside-project-path":
		return "目标路径在项目目录之外，需要您确认是否放行"
	case "outside-project-bash":
		return "命令引用了项目目录之外的路径，需要您确认是否放行"
	}
	return ""
}

// agentCoreApprovalGate 把审批闭包串行化到「同一时刻只有一张手机审批卡在
// 等」。并行子 agent（内核 Parallelizable 批）会让多个 goroutine 并发进入
// 审批闭包——不互斥既并发弹卡（单卡语义破坏），也让 agentCoreApprove 闭包
// 内的 run 字段读写产生数据竞争。
//
// 等待用带缓冲 chan 信号量实现且 ctx 可感知（2026-11-06 评审 C2/C6）：排队
// 中的调用者被取消/超时可立即退出，不在锁上盲等。信号量持有期=整个审批
// 往返，**含手机端人的等待（SLA 24h）**——这是单卡语义的必然代价：并行排
// 队者的有效审批窗口 = min(自身工具窗口, 前序审批等待时长)，工具窗口
// （TimeoutHint ceiling）在排队期持续计时。已有到期 ctx 的调用者进闸复核
// 快速失败，绝不空等后死。
type agentCoreApprovalGate struct {
	sem chan struct{}
}

func newAgentCoreApprovalGate() *agentCoreApprovalGate {
	return &agentCoreApprovalGate{sem: make(chan struct{}, 1)}
}

// wrap 把一份审批闭包串行化。
func (g *agentCoreApprovalGate) wrap(approve func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error)) func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
	return func(ctx context.Context, req agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
		select {
		case g.sem <- struct{}{}:
		case <-ctx.Done():
			return agentcore.ApprovalResponse{}, fmt.Errorf("审批排队被取消: %w", ctx.Err())
		}
		defer func() { <-g.sem }()
		// 进闸复核：排队期间本调用的窗口可能已被前序审批耗尽。
		if err := ctx.Err(); err != nil {
			return agentcore.ApprovalResponse{}, fmt.Errorf("审批窗口已过期: %w", err)
		}
		return approve(ctx, req)
	}
}

// agentCoreApprove 是内核的 Config.Approve。策略短路与 codex/claude 一致：
// auto_approve / auto_deny 本地直接判（不走云端往返），只有 require_approval
// 才真的问用户。
func (m *agentAIManager) agentCoreApprove(run agentAIRun, writeJSON agentTerminalWriter) func(context.Context, agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
	return func(ctx context.Context, call agentcore.ApprovalRequest) (agentcore.ApprovalResponse, error) {
		toolInput := marshalAgentAIRaw(call.Input)
		svc := m.approvalService()
		// bypass_all 快路径(仅策略服务缺失):此时 auto_deny 无从谈起,用户
		// 显式放过就直接放行,绝不落进无人应答的审批等待(卡死链路)。服务
		// 在场时 deny 规则照拒,由块内 override 处理。
		if run.approvalMode == agentAIApprovalModeBypassAll && svc == nil {
			logger.Info(fmt.Sprintf("approval-hook: BYPASS-ALL fast path (policy service unavailable) tool=%s session=%s (agentcore)", call.ToolName, run.sessionID))
			return agentcore.ApprovalResponse{Approved: true}, nil
		}
		if svc != nil {
			decision, matchedID := svc.evaluateApprovalDecision(call.ToolName, toolInput, run.projectPath)
			// MCP 默认门（spec §7；RUN-07 抽成三内核共用判定，Claude hook /
			// Codex 同口径）：没有显式设备规则命中的 mcp__* 一律要求手机审批。
			// 已知例外：服务端若下发空 id 规则（现无生产方），显式放行会被
			// 本门改判 require（fail-safe 方向，宁可多问一次手机）。
			if gated := mcpDefaultGateDecision(matchedID, call.ToolName, decision); gated != decision {
				logger.Info(fmt.Sprintf("approval-hook: MCP default gate require_approval tool=%s session=%s matched=none", call.ToolName, run.sessionID))
				decision = gated
			}
			// 会话级审批模式覆盖(spec 2026-11-05;2026-11-15 read_only 并入):
			// bypass_all 降 require 为放行(跳手机);ask_all 降 auto_approve 为
			// require(每次问);read_only 降写/执行族 auto_approve 为 require;
			// auto_deny 恒拒。
			overridden := applyApprovalModeOverride(run.approvalMode, decision, call.ToolName)
			if overridden != decision {
				logger.Info(fmt.Sprintf("approval-hook: MODE-OVERRIDE mode=%s %s→%s tool=%s session=%s", run.approvalMode, decision, overridden, call.ToolName, run.sessionID))
			}
			decision = overridden
			switch decision {
			case decisionAutoApprove:
				logger.Info(fmt.Sprintf("approval-hook: AUTO-APPROVE by policy rule=%s tool=%s session=%s (agentcore, no cloud round-trip)", matchedID, call.ToolName, run.sessionID))
				return agentcore.ApprovalResponse{Approved: true}, nil
			case decisionAutoDeny:
				logger.Info(fmt.Sprintf("approval-hook: AUTO-DENY by policy rule=%s tool=%s session=%s (agentcore)", matchedID, call.ToolName, run.sessionID))
				return agentcore.ApprovalResponse{Approved: false, Reason: "该操作被设备策略拒绝"}, nil
			case decisionRequireApproval:
				run.matchedRuleID = matchedID
				run.policyVersion = svc.effectiveApprovalPolicyForPath(run.projectPath).Version
			}
		}

		// 会话级批准记忆检查点（policy 之后、云端往返之前）：本会话用户对同键
		// 选过 accept_for_session 的直接放行（agent_ai_session_approvals.go）。
		// provider 取请求对象自身，与 approval() 记录点存的 waiter.request.Provider
		// 对齐（buildAgentCoreApprovalRequest 用 run.provider，两侧一致）。
		// ask_all/bypass_all 下跳过:用户显式要求每次问/反正全放,记忆免问无意义。
		// read_only 只对写/执行族跳过——记忆免问不能复活被压制的写权限。
		if approvalModeSkipsSessionMemoryForTool(run.approvalMode, call.ToolName) {
			logger.Info(fmt.Sprintf("approval-hook: SESSION-MEMORY-SKIPPED mode=%s tool=%s session=%s (agentcore)", run.approvalMode, call.ToolName, run.sessionID))
		} else if pre := buildAgentCoreApprovalRequest(ctx, run, call); m.sessionApprovalAllows(run.sessionID, pre.Provider, pre.Kind, pre.ToolName, pre.Command) {
			logger.Info(fmt.Sprintf("approval-hook: SESSION-APPROVED (memory) tool=%s kind=%s session=%s (agentcore)", pre.ToolName, pre.Kind, run.sessionID))
			m.journalSessionApprovalHit(run.sessionID, run.runSeq, pre.Kind, pre.ToolName, pre.Command)
			return agentcore.ApprovalResponse{Approved: true}, nil
		}

		approvalCtx, cancel := context.WithTimeout(ctx, agentAIApprovalTimeout)
		defer cancel()
		response, err := m.requestApproval(approvalCtx, run, writeJSON, buildAgentCoreApprovalRequest(ctx, run, call))
		if err != nil {
			return agentcore.ApprovalResponse{}, err
		}
		switch response.Decision {
		case models.AgentAIApprovalDecisionAccept, models.AgentAIApprovalDecisionAcceptForSession:
			return agentcore.ApprovalResponse{Approved: true}, nil
		case models.AgentAIApprovalDecisionDecline:
			return agentcore.ApprovalResponse{Approved: false, Reason: "用户拒绝了这次操作"}, nil
		default:
			return agentcore.ApprovalResponse{Approved: false, Reason: "审批被取消，操作未执行"}, nil
		}
	}
}

// agentCoreSubagentApprovalOrigin 子 run 内工具审批的任务身份(SUB-04:工具审批卡
// 显示子 agent 和任务)。经 ctx 传递:子 run 与父 run 共用同一道审批门(决策沿用
// 父任务的允许/拒绝/需审批,派发不扩权),只在构造审批请求时把身份带上卡片。
// 桥在 per-task 的 approve 包装里写入(agentCoreSubagentBridge.taskApprove)。
type agentCoreSubagentApprovalOrigin struct {
	TaskID      string
	Type        string
	Description string
}

type agentCoreSubagentApprovalOriginKey struct{}

func withAgentCoreSubagentApprovalOrigin(ctx context.Context, origin agentCoreSubagentApprovalOrigin) context.Context {
	return context.WithValue(ctx, agentCoreSubagentApprovalOriginKey{}, origin)
}

func agentCoreSubagentApprovalOriginFromContext(ctx context.Context) (agentCoreSubagentApprovalOrigin, bool) {
	v, ok := ctx.Value(agentCoreSubagentApprovalOriginKey{}).(agentCoreSubagentApprovalOrigin)
	return v, ok
}

// buildAgentCoreApprovalRequest 把内核的审批请求翻成宿主的审批请求。
// ID / session / message / provider / 可选项由 requestApproval 自己补。
// ctx 里的子 agent 任务身份(有则)一并带上:主层对桥工具本身的审批没有身份。
func buildAgentCoreApprovalRequest(ctx context.Context, run agentAIRun, call agentcore.ApprovalRequest) agentAIApprovalRequest {
	command, _ := call.Input["command"].(string)
	command = strings.TrimSpace(command)

	kind := models.AgentAIApprovalKindTool
	if strings.EqualFold(call.ToolName, "bash") || strings.EqualFold(call.ToolName, "powershell") || command != "" {
		kind = models.AgentAIApprovalKindCommand
	}
	title := "Approve Aliang Agent tool use"
	if kind == models.AgentAIApprovalKindCommand {
		title = "Approve Aliang Agent command"
	}
	// 边界守卫升级为审批后，卡片必须说清「为什么问您」——否则用户看到的
	// 只有一个 rule id，无从判断点同意意味着什么。
	reason := boundaryApprovalReason(run.matchedRuleID)

	req := agentAIApprovalRequest{
		Provider:  run.provider,
		Kind:      kind,
		Title:     title,
		Reason:    reason,
		Command:   command,
		CWD:       run.projectPath,
		ToolName:  call.ToolName,
		ToolInput: marshalAgentAIRaw(call.Input),
		Raw: marshalAgentAIRaw(map[string]interface{}{
			"tool_name":  call.ToolName,
			"tool_input": call.Input,
		}),
		MatchedRuleID: run.matchedRuleID,
		PolicyVersion: run.policyVersion,
	}
	if origin, ok := agentCoreSubagentApprovalOriginFromContext(ctx); ok {
		req.SubagentTaskID = origin.TaskID
		req.SubagentType = origin.Type
		req.SubagentDescription = origin.Description
	}
	return req
}
