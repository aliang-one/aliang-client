package services

// OpenViking capture 上云前处理的密钥脱敏(批次 1 spec §5.4(d) 规则表)。
//
// 范围刻意收窄:只做高精度密钥形态,不做广义 PII 识别——误杀率高,且 capture 的
// 内容形态将在批次 4 重做。规则表驱动,易增删;单测对每条规则的「应命中 / 不应
// 命中」各至少一例(agent_openviking_redact_test.go)。
//
// 实现约束:RE2 没有前瞻,「含数字或不少于 20 个 rune」这类条件在 Go 侧作后谓词
// (pred)实现;长度一律按 rune 计;规则 4、6 只替换值段、保留名称。

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// openVikingRedactPlaceholder 脱敏替换串(不含任何可被后续规则再次命中的形态)。
const openVikingRedactPlaceholder = "[REDACTED]"

// openVikingSecretNameSegments 规则 6 的名称段集合(小写比较)。
var openVikingSecretNameSegments = map[string]bool{
	"secret": true, "token": true, "password": true, "passwd": true, "key": true,
}

// openVikingRedactRule 一条脱敏规则。
type openVikingRedactRule struct {
	name string
	re   *regexp.Regexp
	// valueGroup 作为「值」被替换的捕获组(1 起;0=整个匹配)。
	valueGroup int
	// pred 后谓词:入参是全部捕获组(0=整个匹配),返回 false = 本次匹配不算命中。
	pred func(groups []string) bool
}

// openVikingHasDigitOrLong 规则 6 的值条件:含数字,或不少于 20 个 rune。
func openVikingHasDigitOrLong(v string) bool {
	if utf8.RuneCountInString(v) >= 20 {
		return true
	}
	return strings.ContainsFunc(v, func(r rune) bool { return r >= '0' && r <= '9' })
}

// openVikingSecretName 名称按 `_` 与 `-` 分段后是否有属于集合的段。
func openVikingSecretName(name string) bool {
	for _, seg := range strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' }) {
		if openVikingSecretNameSegments[strings.ToLower(seg)] {
			return true
		}
	}
	return false
}

// openVikingRedactRules 规则表(按序执行,spec §5.4(d)):
//  1. PEM 私钥块(闭合的;未闭合的不剥);
//  2. 已知前缀 token(左词界 + 最小长度);
//  3. JWT 三段式;
//  4. Bearer <值> 与 Authorization: Basic <值>(值不少于 16 字符,只替换值);
//  5. URL 内嵌口令(scheme://用户:口令@ 的口令段);
//  6. 赋值形态(名称段属于集合、值无空白且不少于 8 个 rune 并满足「含数字或
//     不少于 20 个 rune」,只替换值)。同时覆盖 API_KEY=…、"api_key": "…"(JSON)
//     与 X-Api-Key: …(连字符头名)。
var openVikingRedactRules = []openVikingRedactRule{
	{
		name: "pem_private_key",
		re:   regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
	},
	{
		name: "known_token",
		re: regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{20,}|(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|` +
			`AKIA[0-9A-Z]{16}|LTAI[A-Za-z0-9]{12,}|AKID[A-Za-z0-9]{13,}|xox[abprs]-[A-Za-z0-9-]{10,}|` +
			`AIza[0-9A-Za-z_-]{35}|glpat-[A-Za-z0-9_-]{20,})`),
	},
	{
		name: "jwt",
		re:   regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
	},
	{
		name:       "bearer_basic",
		re:         regexp.MustCompile(`(?i)(Bearer|Authorization[ \t]*:[ \t]*Basic)[ \t]+([A-Za-z0-9._~+/-]+=*)`),
		valueGroup: 2,
		pred:       func(groups []string) bool { return utf8.RuneCountInString(groups[2]) >= 16 },
	},
	{
		name:       "url_password",
		re:         regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s:@/]+:)([^\s@/]+)@`),
		valueGroup: 2,
	},
	{
		name:       "assignment",
		re:         regexp.MustCompile(`([A-Za-z0-9][A-Za-z0-9_-]*)("?[ \t]*[=:][ \t]*"?)([^\s"']+)`),
		valueGroup: 3,
		pred: func(groups []string) bool {
			value := groups[3]
			if utf8.RuneCountInString(value) < 8 {
				return false
			}
			return openVikingSecretName(groups[1]) && openVikingHasDigitOrLong(value)
		},
	},
}

// openVikingApplyRedactRule 应用一条规则,返回处理后的文本与命中数。
func openVikingApplyRedactRule(s string, rule openVikingRedactRule) (string, int) {
	matches := rule.re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s, 0
	}
	var b strings.Builder
	last, hits := 0, 0
	for _, m := range matches {
		vs, ve := m[0], m[1]
		groups := make([]string, len(m)/2)
		for i := range groups {
			if m[2*i] < 0 {
				groups[i] = ""
				continue
			}
			groups[i] = s[m[2*i]:m[2*i+1]]
		}
		if rule.valueGroup > 0 {
			if len(m) < 2*rule.valueGroup+2 || m[2*rule.valueGroup] < 0 {
				continue
			}
			vs, ve = m[2*rule.valueGroup], m[2*rule.valueGroup+1]
		}
		if rule.pred != nil && !rule.pred(groups) {
			continue
		}
		b.WriteString(s[last:vs])
		b.WriteString(openVikingRedactPlaceholder)
		last = ve
		hits++
	}
	if hits == 0 {
		return s, 0
	}
	b.WriteString(s[last:])
	return b.String(), hits
}

// openVikingRedactSecrets 按规则表顺序脱敏,返回处理后的文本与总命中数。
func openVikingRedactSecrets(s string) (string, int) {
	total := 0
	for _, rule := range openVikingRedactRules {
		var n int
		s, n = openVikingApplyRedactRule(s, rule)
		total += n
	}
	return s, total
}
