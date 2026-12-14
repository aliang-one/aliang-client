package services

// OpenViking 所有权与 BYO 判定的纯函数部分(批次 1 spec §5.5)。不碰文件:输入是
// 注册表条目、claude.json 条目与卡片模式,输出是一张「写计划」。落盘编排在
// agent_openviking.go(openVikingCommit),那里才读文件、持锁、写盘。
//
// 为什么归属要看标记与指纹而不是 URL 形态:URL 形态分不清「用户手写了一条指向
// 平台入口的条目」与「本平台写的条目」——按形态判是此前误删用户条目的根因。

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"aliang.one/nursorgate/processor/config"
)

// openVikingSHA256Hex sha256hex(v):指纹 = 写进 claude.json 条目的 Authorization
// 头值的 SHA-256。
func openVikingSHA256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

// openVikingBearerOfHeaders 从头表取 Authorization 头值:头名不区分大小写、去首尾
// 空白;没有则空串。存在大小写不同的重名键时优先精确键 "Authorization" 的非空值,
// 其余按头名字典序取首个非空值,避免 Go map 遍历顺序导致结果不确定。
func openVikingBearerOfHeaders(headers map[string]string) string {
	if v, ok := headers["Authorization"]; ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	bestKey := ""
	bestVal := ""
	for k, v := range headers {
		if !strings.EqualFold(strings.TrimSpace(k), "Authorization") {
			continue
		}
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if bestVal == "" || k < bestKey {
			bestKey = k
			bestVal = trimmed
		}
	}
	return bestVal
}

// openVikingRegBearer bearer(reg)。
func openVikingRegBearer(reg *aliangMCPServerEntry) string {
	if reg == nil {
		return ""
	}
	return openVikingBearerOfHeaders(reg.Headers)
}

// openVikingClaudeBearer bearer(claude):claude.json 条目的 headers.Authorization。
// 非字符串头值按空处理;重名键消歧口径同 openVikingBearerOfHeaders。
func openVikingClaudeBearer(claude map[string]interface{}) string {
	if claude == nil {
		return ""
	}
	headers, _ := claude["headers"].(map[string]interface{})
	if v, ok := headers["Authorization"]; ok {
		if s, ok := v.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	bestKey := ""
	bestVal := ""
	for k, v := range headers {
		if !strings.EqualFold(strings.TrimSpace(k), "Authorization") {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		if bestVal == "" || k < bestKey {
			bestKey = k
			bestVal = trimmed
		}
	}
	return bestVal
}

// openVikingClaudeOwnedStrict oursClaude 的 ①② 两路(spec §5.5):claude 条目存在、
// bearer 非空,且
//   - ① regOurs && bearer(claude) == bearer(reg):注册表属于本平台且与 claude 同 key
//     的稳态(含存量无标记但指向平台入口/目标端点的条目)。限定 regOurs 避免把「用户在
//     注册表与 claude.json 手工配了同一套外来服务」误判为本平台写入;
//   - ② sha256hex(bearer(claude)) == reg.claude_key_sha256:注册表已换新 key、
//     claude 还停在旧 key 的窗口(跨重启成立;即使 PUT 清零了 managed_by 导致 !regOurs,
//     指纹仍仅由本平台写入并被 PUT 保留,故 ② 路不要求 regOurs)。
//
// 与期望条目逐字节相同(sameClaude)不算在这里——它是「无冲突」,由调用方单独判。
func openVikingClaudeOwnedStrict(claude map[string]interface{}, reg *aliangMCPServerEntry, regOurs bool) bool {
	if claude == nil || reg == nil {
		return false
	}
	b := openVikingClaudeBearer(claude)
	if b == "" {
		return false
	}
	if regOurs {
		if rb := openVikingRegBearer(reg); rb != "" && b == rb {
			return true
		}
	}
	return reg.ClaudeKeySha256 != "" && openVikingSHA256Hex(b) == reg.ClaudeKeySha256
}

// openVikingClaudeOwnedForCleanup 关闭态清理用的 claude 归属(spec §5.5 清理伪码):
// reg 存在且 oursReg、bearer(claude) 非空、对照值非空,并且(① 或 ②)。两个子句
// 都带非空条件——不带 Authorization 头的用户条目不能被 "" == "" 误判成本平台的。
func openVikingClaudeOwnedForCleanup(claude map[string]interface{}, reg *aliangMCPServerEntry, targetEndpoint string) bool {
	if !openVikingRegistryEntryOurs(reg, targetEndpoint) {
		return false
	}
	return openVikingClaudeOwnedStrict(claude, reg, true)
}

// openVikingRegistryAdoptLegacy 存量无标记条目是否按本平台处理(改写时打 Info):
// 无标记但 URL 等于平台默认入口或目标端点。
func openVikingRegistryAdoptLegacy(reg *aliangMCPServerEntry, targetEndpoint string) bool {
	return reg != nil && strings.TrimSpace(reg.ManagedBy) == "" && openVikingRegistryEntryOurs(reg, targetEndpoint)
}

// openVikingDecideInput 写计划的输入。
type openVikingDecideInput struct {
	mode           string                 // config.OpenVikingModeManaged | config.OpenVikingModeBYO(卡片模式)
	takeOver       bool                   // 接管:跳过全部 BYO 判定(只有 apply 入口可带)
	reg            *aliangMCPServerEntry  // 注册表当前条目(含已停用);nil = 不存在
	targetEndpoint string                 // 目标端点(oursReg 的无标记兜底要用)
	claude         map[string]interface{} // claude.json 当前条目;nil = 不存在
	claudeReadErr  error                  // 非 nil = 读取或解析失败(此时 claude 不可信)
	desired        map[string]interface{} // 期望的 claude 条目
}

// openVikingWritePlan 一次落盘的写计划(spec §5.5 两张规则表的产物)。
type openVikingWritePlan struct {
	// writeReg 整条替换注册表条目(含归属标记)。
	writeReg bool
	// writeClaude 写 claude 条目。
	writeClaude bool
	// byoSurface:""=无;"registry"=BYO(registry)(三处都不写);"claude"=claude 侧
	// 留给用户的提示态。
	byoSurface string
	// claudeReadErr 非空 = claude 条目读不到:注册表照写,claude 侧记「部分完成」。
	claudeReadErr error
	// fingerprintConfirmed = claude 归属已确认(①② 或与期望逐字节相同):写注册表
	// 时指纹对齐到 sha256hex(bearer(claude));否则保留 reg 既有条目上的指纹现值
	// (reg 不存在则为空)——整条替换的写入口必须显式带上现值,否则一次换 key 撞上
	// claude.json 不可读,指纹就丢了。
	fingerprintConfirmed bool
	// failed 非空 = 不写任何文件、记失败。
	failed string
}

// openVikingDecide 所有权判定(spec §5.5「非 force 时的规则」+ 接管)。纯函数。
//
// 规则速查(mode × reg × claude):
//   - 接管:跳过全部 BYO 判定,三处按当前已保存的卡片配置写。
//   - 卡片自带:注册表与 codex 无条件跟随卡片真值;claude 不存在→写、与期望相同→
//     幂等、ours→改写,否则(用户自有且与卡片不一致)不动并置 claude 提示。
//   - 托管①:reg 存在且非 oursReg → BYO(registry),停下,三处都不写。
//   - 托管②:claude 冲突且 reg 不存在 → 注册表也不写(保住自建用户不被接管);
//     reg 是 oursReg → 注册表与 codex 照写(刷新 key,不是劫持),claude 置提示。
//   - 托管③:其余按真值写(带归属标记)。
//   - 读不到 claude 条目:托管非接管按 reg 分三种(不存在→不写任何文件记失败 /
//     非本平台→byo / 本平台→注册表照写、claude 记部分完成);卡片自带与接管照写
//     注册表,claude 侧记部分完成。
func openVikingDecide(in openVikingDecideInput) openVikingWritePlan {
	regOurs := openVikingRegistryEntryOurs(in.reg, in.targetEndpoint)
	claudeReadable := in.claudeReadErr == nil
	same := claudeReadable && in.claude != nil && claudeEntryEqual(in.claude, in.desired)
	confirmed := same || (claudeReadable && openVikingClaudeOwnedStrict(in.claude, in.reg, regOurs))

	// 接管:跳过全部 BYO 判定,三处按当前已保存的卡片配置写。
	if in.takeOver {
		return openVikingWritePlan{
			writeReg:             true,
			writeClaude:          claudeReadable,
			claudeReadErr:        in.claudeReadErr,
			fingerprintConfirmed: confirmed,
		}
	}

	if in.mode == config.OpenVikingModeBYO {
		// 卡片自带:注册表与 codex 无条件跟随卡片真值;claude 冲突只留提示,不算失败。
		plan := openVikingWritePlan{writeReg: true}
		switch {
		case !claudeReadable:
			plan.claudeReadErr = in.claudeReadErr
		case in.claude == nil || confirmed:
			plan.writeClaude = true
			plan.fingerprintConfirmed = confirmed
		default:
			plan.byoSurface = openVikingBYOClaude
		}
		return plan
	}

	// 托管 ①:外来注册表条目 = BYO(registry),停下,三处都不写。
	if in.reg != nil && !regOurs {
		return openVikingWritePlan{byoSurface: openVikingBYORegistry}
	}
	if !claudeReadable {
		// 所有权判定阶段读不到 claude 条目:reg 不存在时无法判断用户是否自建,
		// 先写注册表等于静默接管——不写任何文件,记失败。reg 是本平台的(非本平台
		// 的已在上面返回)则注册表与 codex 照写,claude 侧记部分完成。
		if in.reg == nil {
			return openVikingWritePlan{failed: "读取 ~/.claude.json 的 openviking 条目失败,无法判断是否已有自带配置;为避免静默接管,本次未写入任何文件"}
		}
		return openVikingWritePlan{writeReg: true, claudeReadErr: in.claudeReadErr}
	}
	plan := openVikingWritePlan{writeReg: true}
	switch {
	case in.claude == nil || confirmed:
		plan.writeClaude = true
		plan.fingerprintConfirmed = confirmed
	case in.reg == nil:
		// 托管 ②:只在 ~/.claude.json 自建、注册表无条目 → 注册表也不写(保住自建用户不被接管)。
		return openVikingWritePlan{byoSurface: openVikingBYOClaude}
	default:
		// reg 是 oursReg:claude 冲突只拦 claude.json 一处,注册表与 codex 照写(刷新 key)。
		plan.byoSurface = openVikingBYOClaude
	}
	return plan
}
