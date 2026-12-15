package services

// OpenViking 跨设备记忆面接线(批次 1 spec §5.1/§5.5)。
//
// 一次接线尝试分两段:
//   - 准备(不持锁):记配置快照、取凭据与目标端点(managed 调 credential 端点,
//     最长 10 秒)。准备阶段的任何错误都没有动过文件。
//   - 落盘(持注册表进程内锁):复核配置段(变了=被取代,放弃本次)→ 所有权判定
//     → 写注册表 → 写 claude 条目(需要时,成功后推进指纹)→ codex 块同步。
//
// 把 credential 调用移出注册表锁的原因:此前持锁期间做最长 10 秒的 HTTP,自愈循环
// 每次失败尝试都占锁约 10 秒,期间 MCP 注册表页的保存只能排队。
//
// 三处对齐:统一 MCP 注册表条目(http + Bearer + 管理面 excludeTools + 归属标记)、
// ~/.claude.json 顶层 mcpServers 条目、codex 托管块(经注册表同步器)。
//
// 纪律:注册表是 capture 与 AliangCode 工具面的真值——claude 条目或 codex 块写
// 失败都不回滚注册表,记「部分完成」;归属判定阶段读不到 claude 条目而 reg 不
// 存在时不写任何文件(先写注册表等于静默接管)。绝不阻断 boot / 登录 / run。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

// openVikingLogHost 日志用:只取 URL 的 host(解析不出或没有 host 记
// "<invalid>")。路径与查询串绝不进日志——自带入口的 key 可能就在查询串里。
func openVikingLogHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "<invalid>"
	}
	return u.Host
}

const (
	// openVikingManagedServerName 注册表与 claude.json 的条目名。非 aliang-
	// 前缀:同套注册表同步器落 codex 托管块时自动冠 aliang-mcp- 前缀。
	openVikingManagedServerName = "openviking"
	// openVikingCredentialTimeout managed 铸 key 端点单次超时;apply 的同步段
	// 最坏耗时=它加本地文件写,须低于 core→runtime 代理的 12 秒。
	openVikingCredentialTimeout = 10 * time.Second
)

// openVikingExcludeTools 管理面裁剪清单(spec §5.9):USER 角色 key 服务端本
// 就调不动 manage 类动作,注册表再裁一层=双保险防误触。privacy_resolve 把
// {{ov_privacy:…}} 占位符解析成真实 API key 或 token,不应暴露给模型。
var openVikingExcludeTools = []string{
	"list_users", "list_groups", "get_acl", "set_acl", "privacy_tree", "privacy_upsert",
	"privacy_resolve",
}

// ---------------------------------------------------------------------------
// 可注入依赖
// ---------------------------------------------------------------------------

// openVikingWiringDeps 一次接线尝试的可注入依赖(spec §5.1「可注入依赖」)。
// 生产用 openVikingDefaultDeps();测试按需替换。做成注入点的原因:磁盘回落最终
// 会读真实会话库(~/.aliang/aliang.data),登录过 agent 的开发机上凭据非空,
// 「无凭据不发请求」的用例在那类机器上无法把两个来源同时置空;managed 路径的
// 用例则要显式注入哑凭据。
type openVikingWiringDeps struct {
	// forwardedAuth 转发凭据槽(user-agent 内存里最新鲜):返回 Authorization
	// 头值,空=无。
	forwardedAuth func() string
	// diskAuth 磁盘态 auth store 回落:返回 Authorization 头值,空=无。
	diskAuth func() string
	// deviceID credential 端点必带的设备身份(X-Aliang-Device-ID)。
	deviceID func() string
	// fetchCredential managed 铸 key 端点调用(测试换桩)。
	fetchCredential func(cfg *config.Config, authHeader, deviceID string) (apiKey, endpoint string, err error)
	// registryPath / claudePath 注册表与 claude.json 的落盘路径(测试指向故障形态)。
	registryPath func(home string) string
	claudePath   func(home string) string
	// writeClaudeEntryFn / advanceFingerprintFn 可选覆盖(nil=生产实现):测试
	// 用来制造「注册表已写之后」的失败形态——目录权限在 root 下失效,靠权限造
	// 不出确定的写失败。
	writeClaudeEntryFn   func(path string, desired map[string]interface{}) error
	advanceFingerprintFn func(regPath, fingerprint string) error
	// info / warn 日志出口(测试捕获,断言「其余保留并有日志」一类契约)。
	info func(msg string)
	warn func(msg string)
	now  func() time.Time
}

// writeClaude 条目写入(默认实现可被 deps 覆盖)。
func (d openVikingWiringDeps) writeClaude(path string, desired map[string]interface{}) error {
	if d.writeClaudeEntryFn != nil {
		return d.writeClaudeEntryFn(path, desired)
	}
	return writeOpenVikingClaudeEntryAt(path, desired)
}

// advanceFingerprint 指纹推进(默认实现可被 deps 覆盖)。
func (d openVikingWiringDeps) advanceFingerprint(regPath, fingerprint string) error {
	if d.advanceFingerprintFn != nil {
		return d.advanceFingerprintFn(regPath, fingerprint)
	}
	return openVikingAdvanceFingerprint(regPath, fingerprint)
}

// openVikingDefaultDeps 生产依赖。
func openVikingDefaultDeps() openVikingWiringDeps {
	return openVikingWiringDeps{
		forwardedAuth: func() string {
			tok := strings.TrimSpace(GetSharedAgentService().UserAccessToken())
			if tok == "" {
				return ""
			}
			return "Bearer " + tok
		},
		diskAuth:        func() string { return strings.TrimSpace(effectiveAgentRegisterAuthHeader("")) },
		deviceID:        func() string { return strings.TrimSpace(GetSharedAgentService().currentDeviceID()) },
		fetchCredential: fetchOpenVikingCredential,
		registryPath:    aliangMCPRegistryPath,
		claudePath:      func(home string) string { return filepath.Join(home, ".claude.json") },
		info:            func(msg string) { logger.Info(msg) },
		warn:            func(msg string) { logger.Warn(msg) },
		now:             time.Now,
	}
}

// ---------------------------------------------------------------------------
// 两段式接线尝试
// ---------------------------------------------------------------------------

// openVikingAttemptOutcome 一次接线尝试的结论。
type openVikingAttemptOutcome struct {
	// Superseded:准备与落盘之间 OpenViking 配置段已变,放弃本次——不计结果、
	// 不打日志(spec §5.1 落盘段第 1 条)。
	Superseded bool
	Result     openVikingAttemptResult
	ByoSurface string
	// Err:结果为 failed / partial 时的原因(不含 api_key)。
	Err string
}

// openVikingPrepared 准备段产物。
type openVikingPrepared struct {
	// snapshot 准备时刻的 OpenViking 配置段深拷贝(nil=段缺省),落盘段据此复核。
	snapshot *config.OpenVikingConfig
	enabled  bool
	mode     string
	// endpoint 目标端点:managed 取 credential 响应里的(空则配置回落),卡片自带
	// 取卡片配置里的。
	endpoint string
	apiKey   string
}

// openVikingAttempt 一次接线尝试(两段式)。home 为 agent 家目录;takeOver 仅
// apply 入口可带(boot、登录路径永不带)。
func openVikingAttempt(home string, d openVikingWiringDeps, takeOver bool) openVikingAttemptOutcome {
	p, err := openVikingPrepare(home, d)
	// 注册表写 API 同款互斥:落盘段是注册表的第三个写入口(HTTP PUT/DELETE/本
	// 接线),读-改-写重叠会丢更新(原子写只防撕裂不防丢失)。credential 调用已在锁外。
	// 准备失败也在持锁后复核配置快照:慢网下 fetchCredential 超时期间用户若已切
	// 换配置(如关闭或改 BYO)并 apply 成功,过期的准备失败属于被取代,不得覆写新记录。
	aliangMCPRegistryMu.Lock()
	defer aliangMCPRegistryMu.Unlock()
	if !openVikingConfigUnchanged(p.snapshot) {
		return openVikingAttemptOutcome{Superseded: true}
	}
	if err != nil {
		out := openVikingAttemptOutcome{Result: openVikingResultFailed, Err: err.Error()}
		openVikingRecordAttempt(openVikingResultFailed, "", out.Err, d.now())
		return out
	}
	if p.enabled {
		// 目标端点=最近一次成功拿到的端点(spec §3):wiring_state 的对齐判定要用。
		// 放在被取代判定之后:被取代的尝试不计结果,端点也不算数。
		openVikingRecordEndpoint(p.endpoint)
	}
	out := openVikingCommit(home, d, p, takeOver)
	openVikingRecordAttempt(out.Result, out.ByoSurface, out.Err, d.now())
	return out
}

// openVikingPrepare 准备段(不持锁)。返回的 error 一律意味着「准备失败,没有
// 文件被改动」。
func openVikingPrepare(home string, d openVikingWiringDeps) (openVikingPrepared, error) {
	cfg := config.GetGlobalConfig()
	p := openVikingPrepared{snapshot: deepCopyOpenVikingConfig(openVikingConfigSection(cfg))}
	if home == "" {
		return p, errors.New("agent home unavailable")
	}
	if !cfg.EffectiveOpenVikingEnabled() {
		return p, nil // 关闭:落盘段走清理
	}
	p.enabled = true
	p.mode = cfg.EffectiveOpenVikingMode()
	p.endpoint = cfg.EffectiveOpenVikingEndpoint()
	switch p.mode {
	case config.OpenVikingModeBYO:
		p.apiKey = strings.TrimSpace(openVikingConfigSection(cfg).APIKey)
		if p.apiKey == "" {
			return p, errors.New("byo 模式 api_key 为空:补齐后重试")
		}
	default:
		// 两个凭据来源都为空时不发请求:未登录的设备每次 boot/登录都会走到这里,
		// 空手拨号只会在服务端留下 401。错误前缀沿用既有口径(测试据此断言)。
		authHeader := strings.TrimSpace(d.forwardedAuth())
		if authHeader == "" {
			authHeader = strings.TrimSpace(d.diskAuth())
		}
		if authHeader == "" {
			return p, errors.New("managed 铸 key 未就绪:未登录,等待登录后重试")
		}
		key, endpoint, err := d.fetchCredential(cfg, authHeader, strings.TrimSpace(d.deviceID()))
		if err != nil {
			return p, fmt.Errorf("managed 铸 key 未就绪:%w", err)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return p, errors.New("managed 铸 key 未就绪:credential endpoint returned empty api_key")
		}
		p.apiKey = key
		if ep := strings.TrimSpace(endpoint); ep != "" {
			p.endpoint = ep
		}
	}
	return p, nil
}

// openVikingConfigSection 当前配置的 OpenViking 段(nil 安全)。
func openVikingConfigSection(cfg *config.Config) *config.OpenVikingConfig {
	if cfg == nil || cfg.Customer == nil {
		return nil
	}
	return cfg.Customer.OpenViking
}

// deepCopyOpenVikingConfig 配置段深拷贝(快照不与后续换指针的配置共享内存)。
func deepCopyOpenVikingConfig(ov *config.OpenVikingConfig) *config.OpenVikingConfig {
	if ov == nil {
		return nil
	}
	out := *ov
	if ov.Enabled != nil {
		v := *ov.Enabled
		out.Enabled = &v
	}
	return &out
}

// openVikingConfigUnchanged 落盘段复核:当前配置段与准备段快照深比较。只比
// OpenViking 段——记忆开关 apply 等无关配置段的指针交换不算被取代。
func openVikingConfigUnchanged(snapshot *config.OpenVikingConfig) bool {
	return openVikingConfigEqual(snapshot, openVikingConfigSection(config.GetGlobalConfig()))
}

// openVikingConfigEqual 两段配置是否相同(nil 与零值段等价:全是默认)。
func openVikingConfigEqual(a, b *config.OpenVikingConfig) bool {
	norm := func(ov *config.OpenVikingConfig) config.OpenVikingConfig {
		if ov == nil {
			return config.OpenVikingConfig{}
		}
		return *ov
	}
	x, y := norm(a), norm(b)
	x.Enabled, y.Enabled = nil, nil
	if x != y { // Enabled 之外都是值类型字符串
		return false
	}
	switch {
	case (a == nil || a.Enabled == nil) && (b == nil || b.Enabled == nil):
		return true
	case a == nil || a.Enabled == nil || b == nil || b.Enabled == nil:
		return false
	}
	return *a.Enabled == *b.Enabled
}

// openVikingCommit 落盘段(调用方必须已持 aliangMCPRegistryMu)。
func openVikingCommit(home string, d openVikingWiringDeps, p openVikingPrepared, takeOver bool) openVikingAttemptOutcome {
	failed := func(msg string) openVikingAttemptOutcome {
		return openVikingAttemptOutcome{Result: openVikingResultFailed, Err: msg}
	}
	if !p.enabled {
		if err := openVikingCleanup(home, d); err != nil {
			return failed("清理未完成: " + err.Error())
		}
		return openVikingAttemptOutcome{Result: openVikingResultOff}
	}

	regPath := d.registryPath(home)
	claudePath := d.claudePath(home)
	reg, _, err := aliangMCPRawEntryAt(regPath, openVikingManagedServerName)
	if err != nil {
		return failed("读取 MCP 注册表失败: " + err.Error())
	}
	claude, claudeErr := readOpenVikingClaudeEntryAt(claudePath)
	desired := openVikingClaudeEntry(p.endpoint, p.apiKey)
	plan := openVikingDecide(openVikingDecideInput{
		mode: p.mode, takeOver: takeOver, reg: reg, targetEndpoint: p.endpoint,
		claude: claude, claudeReadErr: claudeErr, desired: desired,
	})
	if plan.failed != "" {
		if claudeErr != nil {
			return failed(plan.failed + ": " + claudeErr.Error())
		}
		return failed(plan.failed)
	}
	if plan.byoSurface == openVikingBYORegistry {
		// 只记 host:用户自建入口的 key 可能就在 URL 的查询串里,整条 URL 落日志
		// 等于落密钥。
		d.info(fmt.Sprintf("openviking: 检测到注册表自带条目(host=%s),平台未接管;可在 OpenViking 卡接管", openVikingLogHost(reg.URL)))
		return openVikingAttemptOutcome{Result: openVikingResultBYO, ByoSurface: openVikingBYORegistry}
	}
	if !plan.writeReg {
		// 托管 + claude 冲突 + 注册表无本平台条目:只在 ~/.claude.json 自建的用户不被接管。
		d.info("openviking: 检测到 ~/.claude.json 自带条目且注册表无本平台条目,平台未接管;可在 OpenViking 卡接管")
		return openVikingAttemptOutcome{Result: openVikingResultBYO, ByoSurface: openVikingBYOClaude}
	}
	openVikingLogAdoptions(d, p, reg, claude, plan, takeOver)

	// 注册表:整条替换。指纹按对齐规则取值——归属已确认就对齐到 bearer(claude)
	// (缺失或不等都写,陈旧指纹最迟在下一次尝试被纠正);归属未获确认(claude 读
	// 不到、判定为外来、不存在)而注册表仍要写时,保留 reg 既有条目上的现值。
	entry := openVikingRegistryEntry(p.endpoint, p.apiKey)
	switch {
	case plan.fingerprintConfirmed:
		entry.ClaudeKeySha256 = openVikingSHA256Hex(openVikingClaudeBearer(claude))
	case reg != nil:
		entry.ClaudeKeySha256 = reg.ClaudeKeySha256
	}
	if err := upsertAliangMCPServerAt(regPath, openVikingManagedServerName, entry); err != nil {
		return failed("写 MCP 注册表失败: " + err.Error())
	}

	// 注册表已处理:之后任何失败都不回滚它,记「部分完成」。BYO 命中不算失败。
	var partial []string
	if plan.claudeReadErr != nil {
		partial = append(partial, "claude 条目未能处理("+plan.claudeReadErr.Error()+")")
	} else if plan.writeClaude {
		if err := d.writeClaude(claudePath, desired); err != nil {
			partial = append(partial, "claude 条目写入失败("+err.Error()+")")
		} else if desiredFP := openVikingSHA256Hex("Bearer " + p.apiKey); entry.ClaudeKeySha256 != desiredFP {
			if err := d.advanceFingerprint(regPath, desiredFP); err != nil {
				// 指纹未推进:不回滚 claude,codex 照常同步;下一次尝试 ① 成立时补正后转 ok。
				partial = append(partial, "注册表指纹推进失败("+err.Error()+")")
			}
		}
	}
	if err := applyAliangMCPCodexSyncForTest(home); err != nil {
		partial = append(partial, "codex 块同步失败("+err.Error()+")")
	}
	if len(partial) > 0 {
		return openVikingAttemptOutcome{Result: openVikingResultPartial, ByoSurface: plan.byoSurface, Err: strings.Join(partial, "; ")}
	}
	return openVikingAttemptOutcome{Result: openVikingResultOK, ByoSurface: plan.byoSurface}
}

// openVikingLogAdoptions 改写时必须留痕的四种情形(spec §5.5):接管、卡片自带
// 覆盖外来条目、存量无标记条目补标记、手工接线条目被改写为托管 key;外加恢复
// 一条被用户在 MCP 注册表页停用的条目(Warn——想停用请走 OpenViking 卡)。
func openVikingLogAdoptions(d openVikingWiringDeps, p openVikingPrepared, reg *aliangMCPServerEntry, claude map[string]interface{}, plan openVikingWritePlan, takeOver bool) {
	if takeOver {
		d.info("openviking: 已按接管意图改写三处(跳过 BYO 判定)")
	}
	regOurs := openVikingRegistryEntryOurs(reg, p.endpoint)
	if p.mode == config.OpenVikingModeBYO && reg != nil && !regOurs {
		d.info("openviking: 卡片自带模式按卡片真值覆盖注册表既有条目")
	}
	if openVikingRegistryAdoptLegacy(reg, p.endpoint) {
		if plan.writeClaude && openVikingClaudeOwnedStrict(claude, reg, regOurs) && openVikingClaudeBearer(claude) != "Bearer "+p.apiKey {
			d.info("openviking: 已接管手工条目(注册表与 ~/.claude.json 同一把手工 key):三处改写为平台托管 key")
		} else {
			d.info("openviking: 注册表存量条目无归属标记,按本平台处理,已补归属标记")
		}
	}
	if reg != nil && regOurs && !reg.enabled() {
		d.warn("openviking: 注册表中的 openviking 条目已被停用,按配置恢复(想停用请在 OpenViking 卡选择关闭)")
	}
}

// openVikingAdvanceFingerprint 把注册表条目的指纹推进为所写 key 的哈希——每次
// 成功写入 claude 条目(首次创建、换 key、接管)之后,同一把锁内的第二次小写。
// 推进放在 claude 写成功之后而不是写注册表时:对齐规则取的是当前 claude 条目
// 的哈希,② 靠它认出还停在旧 key 的 claude 条目。
func openVikingAdvanceFingerprint(regPath, fingerprint string) error {
	root, existed, err := loadAliangMCPRegistryRootAt(regPath)
	if err != nil {
		return err
	}
	if !existed {
		return fmt.Errorf("注册表文件不存在")
	}
	servers, _ := root["servers"].(map[string]interface{})
	raw, ok := servers[openVikingManagedServerName].(map[string]interface{})
	if !ok {
		return fmt.Errorf("注册表条目 %s 不存在", openVikingManagedServerName)
	}
	raw["claude_key_sha256"] = fingerprint
	return saveAliangMCPRegistryRootAt(regPath, root)
}

// ---------------------------------------------------------------------------
// 关闭态清理
// ---------------------------------------------------------------------------

// openVikingCleanup 未启用时的清理(spec §5.5 伪码)。先 claude 后注册表——判断
// claude 归属时指纹还在;只删本平台的。任何一步出错都不中断后续步骤:已完成的
// 清理步骤不回滚,重试按幂等清理补齐;返回第一个错误。
// 已知边界:若 claude 条目读/删临时失败(例如文件锁),本函数仍继续删除本平台的
// 注册表条目与 codex 托管块以优先解除工具面接线;此时注册表上的归属证据
// (bearer/指纹)随之移除,后续重试会保守保留 claude 条目并 Warn(同 spec §5.5
// 「注册表缺失」局限)。
// 例外:注册表读取或删除失败时跳过 codex 块同步,以免 aliangMCPEnabledEntries 退回
// 空集误删 ~/.codex/config.toml 里用户其它的 aliang-mcp-* 托管块。
func openVikingCleanup(home string, d openVikingWiringDeps) error {
	regPath := d.registryPath(home)
	claudePath := d.claudePath(home)
	var firstErr error
	note := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}

	reg, _, regErr := aliangMCPRawEntryAt(regPath, openVikingManagedServerName)
	if regErr != nil {
		note(fmt.Errorf("读取 MCP 注册表失败: %w", regErr))
	}
	target := openVikingTargetEndpoint(config.GetGlobalConfig(), openVikingRecordLoad().lastEndpoint)
	claude, claudeErr := readOpenVikingClaudeEntryAt(claudePath)
	switch {
	case claudeErr != nil:
		note(fmt.Errorf("读取 claude 条目失败,已保留: %w", claudeErr))
	case claude != nil && regErr != nil:
		d.warn("openviking: 注册表不可读,无法判定 ~/.claude.json 的 openviking 条目归属,已保留")
	case claude != nil:
		if openVikingClaudeOwnedForCleanup(claude, reg, target) {
			if _, err := removeOpenVikingClaudeEntryAt(claudePath); err != nil {
				note(fmt.Errorf("移除 claude 条目失败: %w", err))
			} else {
				d.info("openviking: 已移除本平台写入的 ~/.claude.json 条目(未启用)")
			}
		} else {
			// 含 bearer 为空、对照值为空的情形:不带 Authorization 头的用户条目不能被
			// "" == "" 误删。
			d.warn("openviking: ~/.claude.json 的 openviking 条目非本平台写入,已保留")
		}
	}
	var regDelErr error
	if reg != nil {
		if openVikingRegistryEntryOurs(reg, target) {
			if _, err := deleteAliangMCPServerAt(regPath, openVikingManagedServerName); err != nil {
				regDelErr = err
				note(fmt.Errorf("移除注册表条目失败: %w", err))
			} else {
				d.info("openviking: 已移除本平台接线的注册表条目(未启用)")
			}
		} else {
			d.warn("openviking: 注册表中的 openviking 条目非平台接线,已保留")
		}
	}
	// codex 块重算(幂等):仅在注册表可读且删除未出错时同步;mcp.json 不存在时
	// regErr == nil,仍照常摘除遗留的托管块。
	if regErr == nil && regDelErr == nil {
		if err := applyAliangMCPCodexSyncForTest(home); err != nil {
			note(fmt.Errorf("codex 块同步失败: %w", err))
		}
	}
	return firstErr
}

// ---------------------------------------------------------------------------
// 条目形态与 claude.json 读写
// ---------------------------------------------------------------------------

// openVikingRegistryEntry 注册表条目形态:http + Bearer + 管理面裁剪 + 归属标记。
// ExcludeTools 消费侧(agentcore)过滤,claude 载荷剥除。
func openVikingRegistryEntry(endpoint, apiKey string) aliangMCPServerEntry {
	return aliangMCPServerEntry{
		Type:         "http",
		URL:          endpoint,
		Headers:      map[string]string{"Authorization": "Bearer " + apiKey},
		ExcludeTools: append([]string(nil), openVikingExcludeTools...),
		ManagedBy:    openVikingManagedBy,
	}
}

// openVikingClaudeEntry claude.json 条目形态(http 型,与注册表同源)。
func openVikingClaudeEntry(endpoint, apiKey string) map[string]interface{} {
	return map[string]interface{}{
		"type": "http",
		"url":  endpoint,
		"headers": map[string]interface{}{
			"Authorization": "Bearer " + apiKey,
		},
	}
}

// readOpenVikingClaudeRoot 读 ~/.claude.json 整文件(UseNumber 保数字字面量,未知
// 顶层键全量保留供往返)。文件缺失返回 (nil, nil);文档字面 null 归一为空对象。
func readOpenVikingClaudeRoot(path string) (map[string]interface{}, error) {
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		root := map[string]interface{}{}
		if err := dec.Decode(&root); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if root == nil {
			root = map[string]interface{}{}
		}
		return root, nil
	case os.IsNotExist(err):
		return nil, nil
	default:
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
}

// readOpenVikingClaudeEntryAt 读 ~/.claude.json 的 openviking 条目。文件缺失或
// 条目不存在都返回 (nil, nil);读取或解析失败返回 error。
func readOpenVikingClaudeEntryAt(path string) (map[string]interface{}, error) {
	root, err := readOpenVikingClaudeRoot(path)
	if err != nil || root == nil {
		return nil, err
	}
	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		return nil, nil
	}
	m, _ := servers[openVikingManagedServerName].(map[string]interface{})
	return m, nil
}

// writeOpenVikingClaudeEntryAt 写 claude 条目;与现值逐字节相同=幂等跳写。
func writeOpenVikingClaudeEntryAt(path string, desired map[string]interface{}) error {
	root, err := readOpenVikingClaudeRoot(path)
	if err != nil {
		return err
	}
	if root == nil {
		root = map[string]interface{}{}
	}
	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		servers = map[string]interface{}{}
		root["mcpServers"] = servers
	}
	if cur, ok := servers[openVikingManagedServerName]; ok && claudeEntryEqual(cur, desired) {
		return nil // 幂等
	}
	servers[openVikingManagedServerName] = desired
	return writeOpenVikingClaudeConfig(path, root)
}

// removeOpenVikingClaudeEntryAt 移除 claude 条目;返回是否真的移除。
func removeOpenVikingClaudeEntryAt(path string) (bool, error) {
	root, err := readOpenVikingClaudeRoot(path)
	if err != nil || root == nil {
		return false, err
	}
	servers, _ := root["mcpServers"].(map[string]interface{})
	if servers == nil {
		return false, nil
	}
	if _, ok := servers[openVikingManagedServerName]; !ok {
		return false, nil
	}
	delete(servers, openVikingManagedServerName)
	return true, writeOpenVikingClaudeConfig(path, root)
}

// writeOpenVikingClaudeConfig 全量往返原子写(SetEscapeHTML(false) 防转义改写
// 用户字节;内容未变幂等跳写)。
func writeOpenVikingClaudeConfig(path string, root map[string]interface{}) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, buf.Bytes()) {
		return nil // 幂等跳写
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	return writePeerMCPFileAtomic(path, buf.Bytes())
}

// claudeEntryEqual 深比较:统一走 JSON 字节(UseNumber 数字字面量原样保留,
// map 键序由 encoding/json 确定性排序),序列化形态差异不构成差异。
func claudeEntryEqual(a interface{}, b map[string]interface{}) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ab) == string(bb)
}

// openVikingProdDeps 生产依赖(自愈循环与 apply 共用)。变量形态仅供测试换成
// 不出网的假依赖——默认依赖的磁盘回落会读真实会话库,测试里真跑会拨真端点。
var openVikingProdDeps = openVikingDefaultDeps()

// openVikingAttemptOnce 生产入口:生产依赖 + 注册表 home(自愈循环与 apply 共用)。
// home 取 mcpRegistryHome()(生产=agentHome,与 MCP 注册表 API 同一个家目录;
// 测试 swap 它,避免写开发者真实家目录)。
func openVikingAttemptOnce(takeOver bool) openVikingAttemptOutcome {
	return openVikingAttempt(mcpRegistryHome(), openVikingProdDeps, takeOver)
}

// OpenVikingApplyMaxBytes apply 请求体上限(载荷只有一个配置段,防呆)。
const OpenVikingApplyMaxBytes = 1 << 20

// OpenVikingApplyRequest POST /api/agent/openviking/apply 的请求体(spec §5.3)。
type OpenVikingApplyRequest struct {
	OpenViking *config.OpenVikingConfig `json:"openviking"`
	TakeOver   bool                     `json:"take_over"`
}

// OpenVikingApplyError apply 的错误分类,handler 据此定 HTTP 状态:StatusBadRequest
// = 载荷非法或 take_over 配未启用;StatusInternalServerError = 接线结果 failed。
type OpenVikingApplyError struct {
	Status int
	Text   string
}

func (e *OpenVikingApplyError) Error() string { return e.Text }

// DecodeOpenVikingApplyBody 请求体分类(spec §5.3 表):
//   - 缺失、空、EOF、{}、{"openviking": null}、{"openviking": {}} → 无载荷
//     (OpenViking == nil):旧行为,读 runtime 内存配置。不得 400——core 与 agent
//     可能混版,旧前端不带载荷;空对象也归这一类,免得把卡片自带用户的 runtime
//     意外切成默认托管;
//   - {"openviking": {...}}(至少一个字段)→ 载荷即真相:mode 去空白、不区分大小写
//     归一为 managed / byo,空串按 managed,其它值 400;enabled 缺省按「默认开」
//     (与持久化语义一致,nil 即是);
//   - 非法 JSON → 400。
func DecodeOpenVikingApplyBody(body []byte) (OpenVikingApplyRequest, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return OpenVikingApplyRequest{}, nil
	}
	var req OpenVikingApplyRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return OpenVikingApplyRequest{}, &OpenVikingApplyError{Status: http.StatusBadRequest, Text: "Invalid request body: " + err.Error()}
	}
	if req.OpenViking == nil || *req.OpenViking == (config.OpenVikingConfig{}) {
		req.OpenViking = nil // 无载荷:空对象等价于不带
		return req, nil
	}
	mode := strings.ToLower(strings.TrimSpace(req.OpenViking.Mode))
	if mode == "" {
		mode = config.OpenVikingModeManaged
	}
	if mode != config.OpenVikingModeManaged && mode != config.OpenVikingModeBYO {
		return OpenVikingApplyRequest{}, &OpenVikingApplyError{
			Status: http.StatusBadRequest,
			Text:   fmt.Sprintf("Invalid openviking.mode: %q (须为 managed 或 byo)", req.OpenViking.Mode),
		}
	}
	req.OpenViking.Mode = mode
	return req, nil
}

// runtimeConfigSwapMu 串行化 runtime 侧的写时复制配置同步:「读快照 → 改一段 →
// 换指针」。openviking 段与记忆开关两条同步并发时,交叠的读-写会让后写者拿旧
// 快照覆盖掉先写者改的那一段(内存与磁盘从此不一致,要等下一次 apply 才恢复)。
// 只包住「读快照到换指针」这一小段;读取方仍无锁读指针。既有的 peer MCP 同步
// (syncPeerMCPConfigInMemory)不属本批改动,目前不在这把锁里。
var runtimeConfigSwapMu sync.Mutex

// syncOpenVikingConfigInMemory 把载荷同步进本进程内存全局配置(载荷即真相):
// runtime 的配置快照只在启动时加载,不同步则切模式或关闭要等 agent 重启。
// GetGlobalConfig 返回共享裸指针且读取方无锁读——不能就地改字段,必须浅拷贝
// Config、浅拷贝 CustomerConfig、在拷贝上设深拷贝后的 OpenViking(含 Enabled
// 指针),再 SetGlobalConfig 换指针(与 syncPeerMCPConfigInMemory 同纪律)。
func syncOpenVikingConfigInMemory(ov *config.OpenVikingConfig) {
	runtimeConfigSwapMu.Lock() // 与记忆开关的同步互斥,防交叠的读-写丢段
	defer runtimeConfigSwapMu.Unlock()
	old := config.GetGlobalConfig()
	if old == nil {
		return
	}
	next := *old
	next.Customer = &config.CustomerConfig{}
	if old.Customer != nil {
		*next.Customer = *old.Customer
	}
	next.Customer.OpenViking = deepCopyOpenVikingConfig(ov)
	config.SetGlobalConfig(&next)
}

// openVikingApplyAsyncProbe apply 之后的异步拨测出口(生产=起 goroutine 跑一次
// 只更新状态的拨测;测试换成同步记录,避免后台 goroutine 与家目录替换并发)。
var openVikingApplyAsyncProbe = func() { go openvikingProbeTick() }

// ApplyOpenVikingNow 显式 apply(spec §5.3):body 为请求体原文(可为空)。处理
// 顺序:同步内存(有载荷时)→ 同步执行一次接线尝试并记录结果 → 发出唤醒(按
// §5.1 的去重规则只归零退避)→ 异步拨测一次(只更新状态,不发唤醒)→ 返回与
// GET status 相同的结构。结果为 failed 时返回 StatusInternalServerError 的错误
// (配置已持久化,不回滚);partial / byo 仍算成功,由卡片用琥珀色呈现。
func (s *AgentService) ApplyOpenVikingNow(body []byte) (OpenVikingStatus, error) {
	req, err := DecodeOpenVikingApplyBody(body)
	if err != nil {
		return OpenVikingStatus{}, err
	}
	if req.TakeOver {
		// 先判「未启用」:按载荷(若有)与内存配置合成后的有效值;未启用则 400,
		// 且此时还没动内存(不留半应用状态)。
		next := req.OpenViking
		if next == nil {
			next = openVikingConfigSection(config.GetGlobalConfig())
		}
		enabled := next == nil || next.Enabled == nil || *next.Enabled
		if !enabled {
			return OpenVikingStatus{}, &OpenVikingApplyError{
				Status: http.StatusBadRequest,
				Text:   "take_over 要求 OpenViking 已启用:请先在卡片选择托管或自带并保存",
			}
		}
	}
	if req.OpenViking != nil {
		syncOpenVikingConfigInMemory(req.OpenViking)
	}
	out := openVikingAttemptOnce(req.TakeOver)
	// 唤醒自愈循环:apply 自己刚做过尝试(全局序号已前进),循环按去重规则只
	// 归零退避、不重复尝试。被取代的尝试没有结果,循环会照常补做。
	wakeOpenVikingHeal(openVikingWakeExternal)
	openVikingApplyAsyncProbe()
	st := openVikingBuildStatus(mcpRegistryHome())
	if !out.Superseded && out.Result == openVikingResultFailed {
		return st, &OpenVikingApplyError{Status: http.StatusInternalServerError, Text: out.Err}
	}
	return st, nil
}

// ---------------------------------------------------------------------------
// managed 凭据
// ---------------------------------------------------------------------------

// fetchOpenVikingCredential managed 模式凭据获取:POST
// <AgentBaseURL>/api/agent/openviking/credential,携带设备 agent JWT(与
// /api/agent/status 同契约)→ {endpoint, api_key}(spec §7.1 lazy-mint)。
// 基址=AgentBaseURL(2026-12-04 缺陷修复):credential/purge 端点实现在
// PhoneServer(modules/routes/auth.ts,requireAgentIdentity 与 /api/agent/
// status 同族),与 mesh-identity/roster 同一批 agent 面路由;APIBaseURL 是
// 官网 Go 后端,没有这族路由——拨错基址恒 404(客户机 172.16.0.112 实锤:
// core log 「credential endpoint status 404」自 11-29 起每次 boot)。响应
// endpoint 非空时优先(凭据签发方是真值);任何失败都返回 error,由调用
// 方记一次失败,绝不阻断启动。
func fetchOpenVikingCredential(cfg *config.Config, authHeader, deviceID string) (apiKey, endpoint string, err error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.AgentBaseURL()), "/")
	if base == "" {
		return "", "", fmt.Errorf("agent_server 未配置")
	}
	url := base + "/api/agent/openviking/credential"
	client := &http.Client{Timeout: openVikingCredentialTimeout}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, nil)
	if err != nil {
		return "", "", err
	}
	// 凭据与身份头必须与注册路径同源(2026-11-26 默认开翻转对抗评审两个
	// critical 的修复):①转发凭据槽优先(user-agent 内存里最新鲜),回落磁盘态
	// auth store——boot 时刻转发槽尚空(owner 就绪后才推送),只读转发槽=首装/
	// 首登周期铸 key 必 401;②credential 端点走 requireAgentIdentity
	// (requestDeviceId),裸 Authorization 缺 X-Aliang-Device-ID 必 400
	// device_id_required。来源选取在 openVikingPrepare(两个来源都为空时不发请求)。
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if deviceID != "" {
		req.Header.Set("X-Aliang-Device-ID", deviceID)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("call %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("credential endpoint status %d", resp.StatusCode)
	}
	var body struct {
		Endpoint string `json:"endpoint"`
		APIKey   string `json:"api_key"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return "", "", fmt.Errorf("decode credential response: %w", err)
	}
	apiKey = strings.TrimSpace(body.APIKey)
	if apiKey == "" {
		return "", "", fmt.Errorf("credential endpoint returned empty api_key")
	}
	if ep := strings.TrimSpace(body.Endpoint); ep != "" {
		endpoint = ep
	} else {
		endpoint = cfg.EffectiveOpenVikingEndpoint()
	}
	return apiKey, endpoint, nil
}

// ---------------------------------------------------------------------------
// 云端记忆全量删除(spec 2026-11-27 数据与隐私 §6.3)。评审修定的门禁语义:
// 仅 BYO 激活态拒绝;关闭态/托管态一律放行——关闭后 OV 注册条目已被 cleanup
// 清除,若按 registered 门禁会把按钮锁死在唯一需要它的时刻。purge 触碰的
// 永远只是平台托管数据,byo_surface 非空(managed 配置但某处留有用户自有条目)
// 不构成拒绝理由。
// ---------------------------------------------------------------------------

// openvikingPurgeTimeout 云端 purge 单次超时。var 非 const:测试注入短超时。
var openvikingPurgeTimeout = 10 * time.Second

// openvikingPurgeRemoteImpl 远端调用注入点(测试换桩)。
var openvikingPurgeRemoteImpl = openvikingPurgeRemote

// OpenVikingPurgeStatusError 携带 HTTP 状态码的 purge 失败(handler 据此用
// common.SendError 直写状态码响应;common.Error 会把 code 经
// ErrorCodeToHTTPStatus 映射,default 分支全落 500,破坏透传契约)。
type OpenVikingPurgeStatusError struct {
	Status int
	Text   string
}

func (e *OpenVikingPurgeStatusError) Error() string { return e.Text }

// OpenVikingPurge 门禁 + 远端调用。
func (s *AgentService) OpenVikingPurge() error {
	cfg := config.GetGlobalConfig()
	if cfg.EffectiveOpenVikingEnabled() && cfg.EffectiveOpenVikingMode() == config.OpenVikingModeBYO {
		return &OpenVikingPurgeStatusError{Status: http.StatusBadRequest, Text: "byo_not_supported"}
	}
	if err := openvikingPurgeRemoteImpl(); err != nil {
		return err
	}
	// purge 成功后唤醒自愈循环(spec §5.1 外部唤醒之一):托管模式重新取
	// credential 拿到新 key,三处改写。
	wakeOpenVikingHeal(openVikingWakeExternal)
	return nil
}

// openvikingPurgeRemote 云端调用,契约逐字段照 fetchOpenVikingCredential
// (同文件):URL=<AgentBaseURL>/api/agent/openviking/purge;凭据两级回落
// (转发槽 UserAccessToken → effectiveAgentRegisterAuthHeader);必带
// X-Aliang-Device-ID。云端非 200 原样透传状态码与原因;调用超时(无远端
// 状态码)本地合成 504。
func openvikingPurgeRemote() error {
	base := strings.TrimRight(strings.TrimSpace(config.GetGlobalConfig().AgentBaseURL()), "/")
	if base == "" {
		return fmt.Errorf("agent_server 未配置")
	}
	authHeader := ""
	if tok := strings.TrimSpace(GetSharedAgentService().UserAccessToken()); tok != "" {
		authHeader = "Bearer " + tok
	} else if h := effectiveAgentRegisterAuthHeader(""); h != "" {
		authHeader = h
	}
	deviceID := strings.TrimSpace(GetSharedAgentService().currentDeviceID())
	return openvikingPurgeCall(base, authHeader, deviceID)
}

// openvikingPurgeCall purge 传输本体(base 可注入,测试指向 httptest)。
func openvikingPurgeCall(base, authHeader, deviceID string) error {
	url := base + "/api/agent/openviking/purge"
	client := &http.Client{Timeout: openvikingPurgeTimeout}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if deviceID != "" {
		req.Header.Set("X-Aliang-Device-ID", deviceID)
	}
	resp, err := client.Do(req)
	if err != nil {
		// 超时/连不上:无远端状态码 → 本地合成 504(spec §7)。
		return &OpenVikingPurgeStatusError{Status: http.StatusGatewayTimeout, Text: fmt.Sprintf("云端 purge 不可达: %v", err)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		text := strings.TrimSpace(string(body))
		if text == "" {
			text = fmt.Sprintf("云端 purge 失败 status=%d", resp.StatusCode)
		}
		return &OpenVikingPurgeStatusError{Status: resp.StatusCode, Text: text}
	}
	return nil
}
