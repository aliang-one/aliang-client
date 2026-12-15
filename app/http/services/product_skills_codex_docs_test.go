package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// 夹具
// ---------------------------------------------------------------------------

// productCodexDocsFixedHome 断言体积用的固定 home:取 Windows 的现实长度
// (C:\Users\<name>,约 60 个字符),不依赖本机路径。
var productCodexDocsFixedHome = `C:\Users\` + strings.Repeat("x", 51)

// productCodexDocsSkills 索引输入的三条技能(第一条描述超长,用来验证截断)。
func productCodexDocsSkills() []productSkill {
	return []productSkill{
		{dir: "mesh-runbook", description: strings.Repeat("组", 60)},
		{dir: "aliang-mcp", description: "在本 agent 上安装与管理 MCP 服务器"},
		{dir: "aliang-settings", description: "回答 agent 自身的设置问题"},
	}
}

func productCodexDocsBlock(home string, skills []productSkill) string {
	return buildCodexAgentDocsBlock(home, productSkillsAsCodexDocs(skills))
}

func productCodexDocsPath(home string) string {
	return filepath.Join(home, ".codex", codexAgentDocsFileName)
}

// productCodexDocsSeed 造 ~/.codex 目录;createFile 为 true 时再写 AGENTS.md 初值。
func productCodexDocsSeed(t *testing.T, home, agentsMD string, createFile bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatalf("mkdir .codex: %v", err)
	}
	if !createFile {
		return
	}
	if err := os.WriteFile(productCodexDocsPath(home), []byte(agentsMD), 0o644); err != nil {
		t.Fatalf("seed AGENTS.md: %v", err)
	}
}

func productCodexDocsRead(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(productCodexDocsPath(home))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	return string(b)
}

// ---------------------------------------------------------------------------
// 构建与自检
// ---------------------------------------------------------------------------

func TestCodexAgentDocsIndexDescriptionTruncates(t *testing.T) {
	exact := strings.Repeat("描", 40)
	if got := codexAgentDocsIndexDescription(exact); got != exact {
		t.Errorf("恰好 40 个 rune 不加省略号: %q", got)
	}
	if got := codexAgentDocsIndexDescription(strings.Repeat("描", 41)); got != strings.Repeat("描", 40)+"…" {
		t.Errorf("超出应截到 40 个 rune 加省略号: %q", got)
	}
	// 索引是一行一条:描述里的换行与连续空白必须压掉,否则一条描述能伪造出多行。
	if got := codexAgentDocsIndexDescription("  多个   空白\n换行\t都被压成一个  "); got != "多个 空白 换行 都被压成一个" {
		t.Errorf("空白未归一: %q", got)
	}
	if got := codexAgentDocsIndexDescription(""); got != "" {
		t.Errorf("空描述应为空: %q", got)
	}
}

func TestBuildCodexAgentDocsBlockShape(t *testing.T) {
	block := productCodexDocsBlock(productCodexDocsFixedHome, productCodexDocsSkills())
	if !strings.HasPrefix(block, codexAgentDocsStartMarker+"\n") {
		t.Fatalf("块应以开始标记起头:\n%s", block)
	}
	if !strings.HasSuffix(block, codexAgentDocsEndMarker+"\n") {
		t.Fatalf("块应以结束标记加一个换行收尾:\n%s", block)
	}
	if strings.HasSuffix(block, "\n\n") {
		t.Fatal("块以恰好一个换行结尾")
	}
	for _, want := range []string{
		"You are continuing an Aliang remote agent AI chat session",
		"aliangcode / AliangCode",
		"read the matching guide's SKILL.md with your file-reading tool",
		"If a guide cannot be read, say so instead of guessing",
		"- mesh-runbook — ",
		"- aliang-mcp — ",
		"- aliang-settings — ",
		strings.Repeat("组", 40) + "… — ",
		filepath.Join(productCodexDocsFixedHome, ".claude", "skills", "aliang-mcp", productSkillEntryName),
	} {
		if !strings.Contains(block, want) {
			t.Errorf("托管块缺 %q:\n%s", want, block)
		}
	}
	if got := strings.Count(block, "\n- "); got != 3 {
		t.Errorf("索引应每个技能恰好一行(保持输入顺序), got %d 行", got)
	}
	if err := codexAgentDocsSelfCheck(block); err != nil {
		t.Errorf("正常产出的块应通过自检: %v", err)
	}
	if len(block) > codexAgentDocsMaxBytes {
		t.Errorf("固定 home 下托管块 %d 字节,超过 %d", len(block), codexAgentDocsMaxBytes)
	}
	if !utf8.ValidString(block) {
		t.Error("托管块必须是合法 UTF-8")
	}
}

func TestCodexAgentDocsSelfCheck(t *testing.T) {
	// 索引输入里混进了标记文本 → 产出的块里标记不成对 → 拒写。用名称而不是描述来
	// 造:描述在索引里截到 40 个 rune,放不下一整条标记;名称不截断、原样进索引行。
	forged := productCodexDocsBlock(productCodexDocsFixedHome, []productSkill{
		{dir: codexAgentDocsStartMarker, description: "d"},
	})
	if err := codexAgentDocsSelfCheck(forged); err == nil {
		t.Error("开始标记出现两次应拒写")
	}
	if err := codexAgentDocsSelfCheck(codexAgentDocsEndMarker + "\n" + codexAgentDocsStartMarker + "\n"); err == nil {
		t.Error("标记顺序颠倒应拒写")
	}
	if err := codexAgentDocsSelfCheck("没有标记的文本\n"); err == nil {
		t.Error("没有标记应拒写")
	}
}

// ---------------------------------------------------------------------------
// 标记定位与字节文法
// ---------------------------------------------------------------------------

func TestCodexAgentDocsSegmentToleratesLineEndings(t *testing.T) {
	block := codexAgentDocsStartMarker + "\nbody\n" + codexAgentDocsEndMarker + "\n"
	crlfBlock := codexAgentDocsStartMarker + "\r\nbody\r\n" + codexAgentDocsEndMarker + "\r\n"
	cases := []struct {
		name    string
		content string
		ok      bool
		seg     string
	}{
		{"块在文件开头", block + "尾部\n", true, block},
		{"块在文件中间", "前缀\n" + block + "尾部\n", true, block},
		{"块缺尾换行", strings.TrimSuffix(block, "\n"), true, strings.TrimSuffix(block, "\n")},
		{"CRLF 块", crlfBlock, true, crlfBlock},
		{"无标记", "plain\n", false, ""},
		{"只有开始", codexAgentDocsStartMarker + "\n", false, ""},
		{"只有结束", codexAgentDocsEndMarker + "\n", false, ""},
		{"重复开始", codexAgentDocsStartMarker + "\n" + codexAgentDocsStartMarker + "\n" + codexAgentDocsEndMarker + "\n", false, ""},
		{"顺序颠倒", codexAgentDocsEndMarker + "\n" + codexAgentDocsStartMarker + "\n", false, ""},
	}
	for _, c := range cases {
		start, end, ok := codexAgentDocsSegment(c.content)
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if got := c.content[start:end]; got != c.seg {
			t.Errorf("%s: 区间内容不符\n got=%q\nwant=%q", c.name, got, c.seg)
		}
	}
}

// 追加恒为「原内容 + 一个换行 + 块」;摘除恒移除「块及其紧邻前的一个换行」——
// 三种原文件形态都能逐字节还原(spec §5.4 字节文法)。
func TestApplyCodexAgentDocsAppendAndRemove(t *testing.T) {
	home := productCodexDocsFixedHome
	skills := productCodexDocsSkills()
	block := productCodexDocsBlock(home, skills)
	for _, c := range []struct{ name, orig string }{
		{"原内容带尾换行", "# 用户笔记\nline2\n"},
		{"原内容是 CRLF", "# 用户笔记\r\nline2\r\n"},
		{"原内容不带尾换行", "# 用户笔记"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, changed := applyCodexAgentDocs(c.orig, block, false)
			if !changed || got != c.orig+"\n"+block {
				t.Fatalf("追加文法不符 changed=%v\n got=%q\nwant=%q", changed, got, c.orig+"\n"+block)
			}
			// 整段内容未变 → 不写。
			if again, changed := applyCodexAgentDocs(got, block, false); changed || again != got {
				t.Fatalf("未变化时应跳写 changed=%v", changed)
			}
			// 有标记 → 只替换托管块整段,块外的字节不动。
			skills2 := append(append([]productSkill(nil), skills...), productSkill{dir: "aliang-x", description: "d"})
			block2 := productCodexDocsBlock(home, skills2)
			replaced, changed := applyCodexAgentDocs(got, block2, false)
			if !changed || replaced != c.orig+"\n"+block2 {
				t.Fatalf("应只替换托管块整段 changed=%v", changed)
			}
			// 摘除后逐字节还原。
			restored, changed := applyCodexAgentDocs(replaced, "", true)
			if !changed || restored != c.orig {
				t.Fatalf("摘除后应逐字节还原 changed=%v got=%q want=%q", changed, restored, c.orig)
			}
			// 没有托管块时摘除是 no-op。
			if same, changed := applyCodexAgentDocs(c.orig, "", true); changed || same != c.orig {
				t.Fatalf("无块时摘除应为 no-op changed=%v", changed)
			}
		})
	}
}

func TestApplyCodexAgentDocsEdgePositions(t *testing.T) {
	home := productCodexDocsFixedHome
	block := productCodexDocsBlock(home, productCodexDocsSkills())

	// 原内容为空:文件即块;摘除后是空内容。
	got, changed := applyCodexAgentDocs("", block, false)
	if !changed || got != block {
		t.Fatalf("原内容为空时文件即块 changed=%v", changed)
	}
	if restored, changed := applyCodexAgentDocs(got, "", true); !changed || restored != "" {
		t.Fatalf("块在文件开头时只移除块本身 changed=%v got=%q", changed, restored)
	}

	// 块首前一个字节不是换行(被外部编辑器粘在文字后面):只移除块本身。
	glued := "text" + block
	if restored, _ := applyCodexAgentDocs(glued, "", true); restored != "text" {
		t.Fatalf("块前不是换行时只移除块本身 got=%q", restored)
	}

	// 块尾换行被外部编辑器去掉 → 按「有变化」处理,整段补回同一字节串。
	full := "前缀\n" + block + "后缀\n"
	stripped := "前缀\n" + strings.TrimSuffix(block, "\n") + "后缀\n"
	fixed, changed := applyCodexAgentDocs(stripped, block, false)
	if !changed || fixed != full {
		t.Fatalf("缺尾换行的旧块应整段补回 changed=%v\n got=%q\nwant=%q", changed, fixed, full)
	}

	// 标记异常(重复、只有开始、只有结束、顺序颠倒):纯函数自身也守住「写入与摘除一律不变」,
	// 不只依赖外层 precheckCodexAgentDocs 拦截。
	for name, bad := range map[string]string{
		"重复开始": codexAgentDocsStartMarker + "\n" + codexAgentDocsStartMarker + "\n" + codexAgentDocsEndMarker + "\n",
		"只有开始": "正文\n" + codexAgentDocsStartMarker + "\n",
		"只有结束": "正文\n" + codexAgentDocsEndMarker + "\n",
		"顺序颠倒": "正文\n" + codexAgentDocsEndMarker + "\n" + codexAgentDocsStartMarker + "\n",
	} {
		if got, changed := applyCodexAgentDocs(bad, block, false); changed || got != bad {
			t.Errorf("%s(写入): 标记异常应保持原样 changed=%v", name, changed)
		}
		if got, changed := applyCodexAgentDocs(bad, "", true); changed || got != bad {
			t.Errorf("%s(摘除): 标记异常应保持原样 changed=%v", name, changed)
		}
	}
}

// 外部编辑器把整个文件(含我们追加的那个换行)转成 CRLF:摘除时 CRLF 是「紧邻前
// 的一个换行」,整体剥掉,不在原内容末尾留悬空 \r。
func TestApplyCodexAgentDocsRemoveTreatsCRLFAsOneNewline(t *testing.T) {
	block := productCodexDocsBlock(productCodexDocsFixedHome, productCodexDocsSkills())
	crlfBlock := strings.ReplaceAll(block, "\n", "\r\n")
	cases := []struct{ name, content, want string }{
		{"块前是 CRLF", "abc\r\n" + crlfBlock, "abc"},
		{"原内容带尾 CRLF、追加的换行也被转成 CRLF", "abc\r\n\r\n" + crlfBlock, "abc\r\n"},
		{"孤立的 \\r 不算换行的一部分", "abc\r" + crlfBlock, "abc\r"},
		{"本安装器追加在 LF 原内容后的形态仍逐字节还原", "abc\n" + block, "abc"},
	}
	for _, c := range cases {
		got, changed := applyCodexAgentDocs(c.content, "", true)
		if !changed || got != c.want {
			t.Errorf("%s: 摘除 changed=%v got=%q want=%q", c.name, changed, got, c.want)
		}
	}
}
