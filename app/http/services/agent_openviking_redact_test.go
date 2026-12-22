package services

// OpenViking capture 上云前处理(批次 1 spec §5.4(d)):剥 UI 产物与脱敏规则表。

import (
	"strings"
	"testing"
)

// 剥离三项:带属性/大小写任意的 context 块(含未闭合)、闭合与未闭合的 options
// 围栏、附件位置清单;截断与去空白照旧。
func TestOpenVikingCaptureContentSanitize(t *testing.T) {
	// 完整标记块剥离
	got, _ := openvikingCaptureContent("前文\n<openviking-context>注入内容</openviking-context>\n后文")
	if got != "前文\n\n后文" {
		t.Fatalf("标记块剥离不符: %q", got)
	}
	// 带属性、大小写任意的 context 块
	got, _ = openvikingCaptureContent("前<OPENVIKING-CONTEXT session=\"s1\" limit=\"5\">注入</openviking-context>后")
	if got != "前后" {
		t.Fatalf("带属性的标记块必须剥: %q", got)
	}
	// 未闭合首段(拼接截断形态)也要剥干净
	if got, _ = openvikingCaptureContent("<openviking-context>泄漏尾"); got != "" {
		t.Fatalf("未闭合标记块必须剥空: %q", got)
	}
	// 纯空白 → 空
	if got, _ = openvikingCaptureContent("  \n\t "); got != "" {
		t.Fatalf("纯空白必须归空: %q", got)
	}
	// 截断带标记
	long := strings.Repeat("x", openVikingCaptureMaxContent+100)
	got, _ = openvikingCaptureContent(long)
	if len(got) != openVikingCaptureMaxContent+len("\n…[截断]") {
		t.Fatalf("截断长度不符: %d", len(got))
	}
	if !strings.HasSuffix(got, "…[截断]") {
		t.Fatal("截断必须带标记")
	}
}

func TestOpenVikingCaptureContentStripsUIArtifacts(t *testing.T) {
	// 闭合的 aliang-options 围栏(给手机的方案卡片)
	closed := "先给结论\n```aliang-options\n{\"options\":[{\"id\":\"a\",\"label\":\"A\"}]}\n```\n完了"
	if got, _ := openvikingCaptureContent(closed); got != "先给结论\n\n完了" {
		t.Fatalf("闭合围栏必须剥: %q", got)
	}
	// 未闭合的围栏:从开标签起到文末整段剥除
	unclosed := "先给结论\n```aliang-options\n{\"options\":[{\"id\":\"a\",\"label\":\"A\"}]}"
	if got, _ := openvikingCaptureContent(unclosed); got != "先给结论" {
		t.Fatalf("未闭合围栏必须剥到文末: %q", got)
	}
	// 有闭合行的围栏后面的普通代码块不误伤
	mixed := "```aliang-options\n{}\n```\n说明\n```go\nfmt.Println(1)\n```"
	if got, _ := openvikingCaptureContent(mixed); !strings.Contains(got, "fmt.Println(1)") {
		t.Fatalf("普通代码块不得被剥: %q", got)
	}
	// 附件位置清单:标记行起到下一个空行;之后的内联文本附件正文保留
	withAtt := "请看附件\n\nAttachments available for this request:\n- a.pdf: /Users/me/a.pdf\n- b.png: https://x/b.png\n\nAttachment \"c.txt\" (text):\n```正文保留```"
	got, _ := openvikingCaptureContent(withAtt)
	if strings.Contains(got, "Attachments available") || strings.Contains(got, "/Users/me/a.pdf") || strings.Contains(got, "https://x/b.png") {
		t.Fatalf("附件位置清单必须剥: %q", got)
	}
	if !strings.Contains(got, "请看附件") || !strings.Contains(got, "正文保留") {
		t.Fatalf("清单前后的用户内容必须保留: %q", got)
	}
}

// §5.4 脱敏表每条规则的应命中与不应命中(含 JSON 形态与连字符头名)。
func TestOpenVikingRedactRules(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string // 期望输出("!" 前缀=只断言不含该子串)
		hits int
	}{
		// 1 PEM 私钥块
		{"PEM 私钥块", "key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----\nend", "key:\n" + openVikingRedactPlaceholder + "\nend", 1},
		{"CERTIFICATE 不剥", "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----", "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----", 0},
		{"未闭合的 PEM 不剥", "-----BEGIN PRIVATE KEY-----\nabc", "-----BEGIN PRIVATE KEY-----\nabc", 0},
		// 2 已知前缀 token
		{"sk- token", "用 sk-abcdefghijklmnopqrstuvwxyz0123 调用", "用 " + openVikingRedactPlaceholder + " 调用", 1},
		{"ghp token", "ghp_" + strings.Repeat("a", 24), openVikingRedactPlaceholder, 1},
		{"github_pat", "github_pat_" + strings.Repeat("A", 22), openVikingRedactPlaceholder, 1},
		{"AKIA", "AKIAIOSFODNN7EXAMPLE", openVikingRedactPlaceholder, 1},
		{"LTAI", "LTAI5tABCDEFGHIJ12", openVikingRedactPlaceholder, 1},
		{"AKID", "AKIDABCDEFGHIJKLM", openVikingRedactPlaceholder, 1},
		{"xox", "xoxb-123456789012-abcdefgh", openVikingRedactPlaceholder, 1},
		{"AIza", "AIza" + strings.Repeat("0", 35), openVikingRedactPlaceholder, 1},
		{"glpat", "glpat-" + strings.Repeat("x", 20), openVikingRedactPlaceholder, 1},
		{"sk-learn 不命中", "用 sk-learn 建模", "用 sk-learn 建模", 0},
		{"前面没有词界不命中", "task-12345678901234567890", "task-12345678901234567890", 0},
		// 3 JWT 三段式
		{"JWT", "Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "Bearer " + openVikingRedactPlaceholder, 1},
		{"只有前两段不命中", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0", 0},
		// 4 Bearer / Basic(只替换值,保留名称;值不少于 16 字符)
		{"Bearer 值", "Authorization: Bearer abcdefghijklmnop1234", "Authorization: Bearer " + openVikingRedactPlaceholder, 1},
		{"Basic 值", "Authorization: Basic dXNlcjpwYXNzd29yZA==", "Authorization: Basic " + openVikingRedactPlaceholder, 1},
		{"Bearer 占位符不命中", "请求头形如 Bearer <token>", "请求头形如 Bearer <token>", 0},
		{"Bearer 短值不命中", "Bearer abc", "Bearer abc", 0},
		// 5 URL 内嵌口令
		{"URL 口令", "postgres://user:secretpw@host:5432/db", "postgres://user:" + openVikingRedactPlaceholder + "@host:5432/db", 1},
		{"URL 无口令不命中", "postgres://u@h/db", "postgres://u@h/db", 0},
		{"URL 带端口不命中", "http://example.com:8080/path", "http://example.com:8080/path", 0},
		// 6 赋值形态
		{"API_KEY=", "API_KEY=abcdefgh12345678", "API_KEY=" + openVikingRedactPlaceholder, 1},
		{"JSON 形态", `{"api_key": "abcdefgh12345678", "n": 1}`, `{"api_key": "` + openVikingRedactPlaceholder + `", "n": 1}`, 1},
		{"连字符头名", "X-Api-Key: abcdefgh12345678", "X-Api-Key: " + openVikingRedactPlaceholder, 1},
		{"password: 带空格", "password: abcdefgh12345678", "password: " + openVikingRedactPlaceholder, 1},
		{"tokenizer 不命中", "tokenizer=cl100k_base", "tokenizer=cl100k_base", 0},
		{"MAX_TOKENS 值不足 8 且 tokens 不属于集合", "MAX_TOKENS=4096", "MAX_TOKENS=4096", 0},
		{"token_count 值不足 8", "token_count=1234", "token_count=1234", 0},
		{"password 无数字且不足 20 rune", "password: 请从环境变量读取后再登录", "password: 请从环境变量读取后再登录", 0},
		{"长值无数字也命中(不少于 20 rune)", "secret=" + strings.Repeat("a", 22), "secret=" + openVikingRedactPlaceholder, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, hits := openVikingRedactSecrets(tc.in)
			if got != tc.want {
				t.Fatalf("输出不符:\n in=%q\ngot=%q\nwant=%q", tc.in, got, tc.want)
			}
			if hits != tc.hits {
				t.Fatalf("命中数不符: got %d want %d", hits, tc.hits)
			}
		})
	}
}

// 多处命中累加;整备函数的第二个返回值是脱敏命中数。
func TestOpenVikingRedactCount(t *testing.T) {
	in := "key sk-abcdefghijklmnopqrstuvwxyz01 and API_KEY=abcdefgh12345678 and a JWT eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk end"
	got, hits := openVikingRedactSecrets(in)
	if hits != 3 || strings.Count(got, openVikingRedactPlaceholder) != 3 {
		t.Fatalf("应命中 3 处: hits=%d got=%q", hits, got)
	}
	content, redacted := openvikingCaptureContent("说明 API_KEY=abcdefgh12345678 完")
	if redacted != 1 || strings.Contains(content, "abcdefgh12345678") {
		t.Fatalf("整备函数应返回脱敏命中数: redacted=%d content=%q", redacted, content)
	}
}
