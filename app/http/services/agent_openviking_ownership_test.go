package services

// OpenViking 所有权判定的纯函数单测(批次 1 spec §5.5「归属判定」「非 force 时的
// 规则」、§8「指纹与轮换」的纯函数部分)。

import (
	"errors"
	"testing"

	"aliang.one/nursorgate/processor/config"
)

// openVikingTestReg 测试用注册表条目。
func openVikingTestReg(url, bearer, managedBy, fingerprint string) *aliangMCPServerEntry {
	return &aliangMCPServerEntry{
		Type: "http", URL: url, ManagedBy: managedBy, ClaudeKeySha256: fingerprint,
		Headers: map[string]string{"Authorization": bearer},
	}
}

// openVikingTestClaude 测试用 claude.json 条目(bearer 可空=无 Authorization 头)。
func openVikingTestClaude(url, bearer string) map[string]interface{} {
	e := map[string]interface{}{"type": "http", "url": url}
	if bearer != "" {
		e["headers"] = map[string]interface{}{"Authorization": bearer}
	}
	return e
}

// bearer(x):头名不区分大小写、去首尾空白;非字符串值按空处理;claude 与注册表同口径;
// 大小写不同的重名键确定性消歧(优先精确键非空值,其次按头名字典序取非空值)。
func TestOpenVikingBearerExtraction(t *testing.T) {
	if got := openVikingBearerOfHeaders(map[string]string{"authorization": "  Bearer k1  "}); got != "Bearer k1" {
		t.Fatalf("头名不区分大小写且去空白: %q", got)
	}
	if got := openVikingBearerOfHeaders(map[string]string{"X-Other": "v"}); got != "" {
		t.Fatalf("无 Authorization 头必须是空: %q", got)
	}
	if got := openVikingClaudeBearer(map[string]interface{}{"headers": map[string]interface{}{"AUTHORIZATION": "Bearer c1"}}); got != "Bearer c1" {
		t.Fatalf("claude 条目同口径: %q", got)
	}
	if got := openVikingClaudeBearer(map[string]interface{}{"headers": map[string]interface{}{"Authorization": 42}}); got != "" {
		t.Fatalf("非字符串头值按空: %q", got)
	}
	if got := openVikingClaudeBearer(map[string]interface{}{"type": "http"}); got != "" {
		t.Fatalf("无 headers 必须是空: %q", got)
	}
	if got := openVikingClaudeBearer(nil); got != "" {
		t.Fatalf("nil 条目必须是空: %q", got)
	}
	// 重名键确定性(重复多次防 Go map 随机顺序蒙混过关)
	for i := 0; i < 20; i++ {
		if got := openVikingBearerOfHeaders(map[string]string{"authorization": "", "Authorization": "Bearer k1"}); got != "Bearer k1" {
			t.Fatalf("重名空键不得掩盖精确键非空值: %q", got)
		}
		if got := openVikingBearerOfHeaders(map[string]string{"Authorization": "  ", "authorization": "Bearer k2"}); got != "Bearer k2" {
			t.Fatalf("精确键为空时应回落其余非空键: %q", got)
		}
		if got := openVikingBearerOfHeaders(map[string]string{"AUTHORIZATION": "Bearer A", "authorization": "Bearer a"}); got != "Bearer A" {
			t.Fatalf("多个非精确重名键应按字典序确定性取值: %q", got)
		}
		if got := openVikingClaudeBearer(map[string]interface{}{"headers": map[string]interface{}{"Authorization": 42, "authorization": "Bearer c2"}}); got != "Bearer c2" {
			t.Fatalf("精确键非字符串时应回落其余字符串键: %q", got)
		}
		if got := openVikingClaudeBearer(map[string]interface{}{"headers": map[string]interface{}{"authorization": "", "Authorization": "Bearer c3"}}); got != "Bearer c3" {
			t.Fatalf("claude 重名空键不得掩盖精确键非空值: %q", got)
		}
	}
}

// sha256hex 已知向量(与命令行 shasum 对齐)。
func TestOpenVikingSHA256Hex(t *testing.T) {
	if got := openVikingSHA256Hex("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256hex(abc) 不符: %s", got)
	}
}

// oursClaude 的 ①② 两路:① regOurs 且 bearer 相等;② 哈希等于指纹(即使 !regOurs 也
// 成立,因为 PUT 清零 managed_by 但保留仅由本平台写入的指纹);bearer 为空 / reg
// 不存在 / 指纹为空一律不成立。
func TestOpenVikingClaudeOwnedStrict(t *testing.T) {
	reg := openVikingTestReg("https://p.example/mcp", "Bearer new-key", openVikingManagedBy, openVikingSHA256Hex("Bearer old-key"))
	if !openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer new-key"), reg, true) {
		t.Fatal("① regOurs 且注册表与 claude 同 key 必须成立")
	}
	if !openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer old-key"), reg, true) {
		t.Fatal("② claude 还停在旧 key(哈希等于指纹)必须成立")
	}
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer other"), reg, true) {
		t.Fatal("既不同 key 又不匹配指纹不是本平台的")
	}
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", ""), reg, true) {
		t.Fatal("bearer 为空不得成立")
	}
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer x"), nil, true) {
		t.Fatal("reg 不存在不得成立")
	}
	noFp := openVikingTestReg("https://p.example/mcp", "Bearer new-key", openVikingManagedBy, "")
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://p.example/mcp", "Bearer old-key"), noFp, true) {
		t.Fatal("指纹为空时 ② 不得成立")
	}
	// !regOurs 时 ① 不得成立(用户两处手配同一外来服务不能判成本平台写入)
	foreignNoFp := openVikingTestReg("https://mine.example/mcp", "Bearer mine-key", "", "")
	if openVikingClaudeOwnedStrict(openVikingTestClaude("https://mine.example/mcp", "Bearer mine-key"), foreignNoFp, false) {
		t.Fatal("!regOurs 且无指纹时 ① 路不得成立")
	}
	// !regOurs 但保留了本平台指纹(如经 MCP 页 PUT 清零 managed_by)→ ② 路仍成立
	putCleared := openVikingTestReg("https://card.example/mcp", "Bearer new-key", "", openVikingSHA256Hex("Bearer old-key"))
	if !openVikingClaudeOwnedStrict(openVikingTestClaude("https://card.example/mcp", "Bearer old-key"), putCleared, false) {
		t.Fatal("!regOurs 但指纹匹配时 ② 路仍必须成立")
	}
}

// 关闭态清理的 claude 归属:①② 两路各一例;不带 Authorization 头的用户条目在
// 对照值为空时绝不被判成本平台的;reg 非本平台时即使带指纹也不删。
func TestOpenVikingClaudeOwnedForCleanup(t *testing.T) {
	ours := openVikingTestReg("https://p.example/mcp", "Bearer k1", openVikingManagedBy, "")
	if !openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://p.example/mcp", "Bearer k1"), ours, "https://p.example/mcp") {
		t.Fatal("① 同 key 必须成立")
	}
	withFp := openVikingTestReg("https://p.example/mcp", "Bearer new", openVikingManagedBy, openVikingSHA256Hex("Bearer old"))
	if !openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://p.example/mcp", "Bearer old"), withFp, "https://p.example/mcp") {
		t.Fatal("② 指纹匹配必须成立")
	}
	// 不带 Authorization 头的用户条目 + 注册表也无对照值:"" == "" 不得成立
	noAuth := openVikingTestReg("https://p.example/mcp", "", openVikingManagedBy, "")
	if openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://mine.example/mcp", ""), noAuth, "https://p.example/mcp") {
		t.Fatal("空 bearer 不得被判成本平台写入")
	}
	// 注册表外来:即使 bearer 相同或带指纹也不是关闭态清理的归属证据
	foreign := openVikingTestReg("https://mine.example/mcp", "Bearer k1", "", "")
	if openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://mine.example/mcp", "Bearer k1"), foreign, "https://p.example/mcp") {
		t.Fatal("注册表条目非本平台时不得成立")
	}
	foreignWithFp := openVikingTestReg("https://mine.example/mcp", "Bearer k1", "", openVikingSHA256Hex("Bearer k1"))
	if openVikingClaudeOwnedForCleanup(openVikingTestClaude("https://mine.example/mcp", "Bearer k1"), foreignWithFp, "https://p.example/mcp") {
		t.Fatal("注册表条目非本平台时即使指纹匹配关闭态也不得删")
	}
	if openVikingClaudeOwnedForCleanup(nil, ours, "https://p.example/mcp") {
		t.Fatal("claude 不存在不得成立")
	}
}

// 存量无标记条目的识别:无标记且指向平台默认入口/目标端点。
func TestOpenVikingRegistryAdoptLegacy(t *testing.T) {
	if !openVikingRegistryAdoptLegacy(openVikingTestReg(config.OpenVikingDefaultEndpoint, "Bearer k", "", ""), "") {
		t.Fatal("无标记指向平台默认入口 = 存量条目")
	}
	if !openVikingRegistryAdoptLegacy(openVikingTestReg("https://minted.example/mcp", "Bearer k", "", ""), "https://minted.example/mcp") {
		t.Fatal("无标记匹配自定义 targetEndpoint = 存量条目")
	}
	if openVikingRegistryAdoptLegacy(openVikingTestReg("https://mine.example/mcp", "Bearer k", "", ""), "https://minted.example/mcp") {
		t.Fatal("无标记指向外来 URL 不是存量待认领条目")
	}
	if openVikingRegistryAdoptLegacy(openVikingTestReg("https://p.example/mcp", "Bearer k", openVikingManagedBy, ""), "https://p.example/mcp") {
		t.Fatal("带标记的不是存量待认领条目")
	}
	if openVikingRegistryAdoptLegacy(nil, "") {
		t.Fatal("条目不存在")
	}
}

// 规则表逐行(纯函数形态)。
func TestOpenVikingDecideTable(t *testing.T) {
	platform := "https://p.example/mcp"
	desired := openVikingClaudeEntry(platform, "Bearer new")
	readErr := errors.New("parse /x/.claude.json: invalid character")
	cases := []struct {
		name string
		in   openVikingDecideInput
		want openVikingWritePlan
	}{
		// —— 托管 ——
		{"托管/全新(无条目)→ 三处都写,尚无 claude 故指纹未确认", openVikingDecideInput{mode: "managed", desired: desired},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"托管/reg 已有指纹 + claude 不存在 → 三处都写,指纹未确认(保留 reg 现值)", openVikingDecideInput{mode: "managed", desired: desired,
			reg: openVikingTestReg(platform, "Bearer old", openVikingManagedBy, openVikingSHA256Hex("Bearer old"))},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"托管/reg 外来(stdio 形态)→ BYO(registry),三处都不写", openVikingDecideInput{mode: "managed", desired: desired,
			reg: &aliangMCPServerEntry{Command: "npx"}},
			openVikingWritePlan{byoSurface: openVikingBYORegistry}},
		{"托管/reg 外来且 claude 读不到 → 仍是 BYO(registry)", openVikingDecideInput{mode: "managed", desired: desired,
			reg: openVikingTestReg("https://mine.example/mcp", "Bearer m", "", ""), claudeReadErr: readErr},
			openVikingWritePlan{byoSurface: openVikingBYORegistry}},
		{"托管/只在 claude.json 自建、reg 不存在 → 三处都不写,置 claude 提示", openVikingDecideInput{mode: "managed", desired: desired,
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{byoSurface: openVikingBYOClaude}},
		{"托管/claude 读不到且 reg 不存在 → 不写任何文件,记失败", openVikingDecideInput{mode: "managed", desired: desired,
			claudeReadErr: readErr},
			openVikingWritePlan{failed: "x"}},
		{"托管/claude 读不到、reg 是本平台 → 注册表照写,claude 记部分完成", openVikingDecideInput{mode: "managed", desired: desired,
			reg: openVikingTestReg(platform, "Bearer new", openVikingManagedBy, ""), claudeReadErr: readErr},
			openVikingWritePlan{writeReg: true, claudeReadErr: readErr}},
		{"托管/存量设备(reg 本平台 + claude 手工 key)→ claude 不动置提示,注册表照写", openVikingDecideInput{mode: "managed", desired: desired,
			reg:    openVikingTestReg(platform, "Bearer old", openVikingManagedBy, ""),
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer hand")},
			openVikingWritePlan{writeReg: true, byoSurface: openVikingBYOClaude}},
		{"托管/存量无标记 reg(匹配 targetEndpoint)+ 同 key claude(①)→ 认领并改写,归属已确认", openVikingDecideInput{mode: "managed", targetEndpoint: platform, desired: desired,
			reg:    openVikingTestReg(platform, "Bearer old", "", ""),
			claude: openVikingTestClaude(platform, "Bearer old")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"托管/claude 与期望逐字节相同 → 幂等路径,归属已确认", openVikingDecideInput{mode: "managed", desired: desired,
			claude: openVikingClaudeEntry(platform, "Bearer new")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"托管/claude 停在旧 key(②)→ 改写,归属已确认", openVikingDecideInput{mode: "managed", desired: desired,
			reg:    openVikingTestReg(platform, "Bearer new", openVikingManagedBy, openVikingSHA256Hex("Bearer old")),
			claude: openVikingTestClaude(platform, "Bearer old")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		// —— 卡片自带 ——
		{"自带/reg 外来 + claude 不存在 → 无条件覆盖注册表并写 claude,指纹未确认", openVikingDecideInput{mode: "byo", desired: desired,
			reg: openVikingTestReg("https://mine.example/mcp", "Bearer m", "", "")},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"自带/reg 已有指纹 + claude 不存在 → 写三处,指纹未确认(保留 reg 现值)", openVikingDecideInput{mode: "byo", desired: desired,
			reg: openVikingTestReg("https://card.example/mcp", "Bearer old", openVikingManagedBy, openVikingSHA256Hex("Bearer old"))},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"自带/外来 reg + 同 key 外来 claude → 写 reg、保留 claude 置提示", openVikingDecideInput{mode: "byo", desired: desired,
			reg:    openVikingTestReg("https://mine.example/mcp", "Bearer mine", "", ""),
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{writeReg: true, byoSurface: openVikingBYOClaude}},
		{"自带/claude 与期望逐字节相同 → 幂等、归属已确认", openVikingDecideInput{mode: "byo", desired: desired,
			claude: openVikingClaudeEntry(platform, "Bearer new")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"自带/reg 本平台 + claude 同 key(①)换新 key → 改写、归属已确认", openVikingDecideInput{mode: "byo", desired: desired,
			reg:    openVikingTestReg("https://card.example/mcp", "Bearer old", openVikingManagedBy, ""),
			claude: openVikingTestClaude("https://card.example/mcp", "Bearer old")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"自带/无标记 reg 保留指纹(PUT 清零 managed_by)+ claude 匹配指纹(②)→ 改写、归属已确认", openVikingDecideInput{mode: "byo", desired: desired,
			reg:    openVikingTestReg("https://card.example/mcp", "Bearer mid", "", openVikingSHA256Hex("Bearer old")),
			claude: openVikingTestClaude("https://card.example/mcp", "Bearer old")},
			openVikingWritePlan{writeReg: true, writeClaude: true, fingerprintConfirmed: true}},
		{"自带/claude 用户自有且与卡片不一致 → 不动置提示,注册表照写", openVikingDecideInput{mode: "byo", desired: desired,
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{writeReg: true, byoSurface: openVikingBYOClaude}},
		{"自带/claude 读不到 → 注册表照写,claude 记部分完成", openVikingDecideInput{mode: "byo", desired: desired,
			claudeReadErr: readErr},
			openVikingWritePlan{writeReg: true, claudeReadErr: readErr}},
		// —— 接管 ——
		{"接管/claude 用户自有 → 跳过 BYO,三处都写", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"接管/reg 外来 → 跳过 BYO(registry)", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			reg: openVikingTestReg("https://mine.example/mcp", "Bearer m", "", "")},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"接管/外来 reg + 同 key 外来 claude → 写三处但 fingerprintConfirmed 为 false", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			reg:    openVikingTestReg("https://mine.example/mcp", "Bearer mine", "", ""),
			claude: openVikingTestClaude("https://mine.example/mcp", "Bearer mine")},
			openVikingWritePlan{writeReg: true, writeClaude: true}},
		{"接管/claude 读不到 → 注册表照写,记部分完成", openVikingDecideInput{mode: "managed", takeOver: true, desired: desired,
			claudeReadErr: readErr},
			openVikingWritePlan{writeReg: true, claudeReadErr: readErr}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := openVikingDecide(tc.in)
			if tc.want.failed != "" {
				if got.failed == "" || got.writeReg || got.writeClaude || got.byoSurface != "" || got.fingerprintConfirmed {
					t.Fatalf("必须不写任何文件且无 BYO/指纹确认标记并记失败: %+v", got)
				}
				return
			}
			if got.writeReg != tc.want.writeReg || got.writeClaude != tc.want.writeClaude ||
				got.byoSurface != tc.want.byoSurface || got.fingerprintConfirmed != tc.want.fingerprintConfirmed ||
				(got.claudeReadErr == nil) != (tc.want.claudeReadErr == nil) || got.failed != "" {
				t.Fatalf("计划不符:\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}
