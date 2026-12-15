package services

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"aliang.one/nursorgate/app"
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

// ---------------------------------------------------------------------------
// 落盘编排
// ---------------------------------------------------------------------------

func TestEnsureCodexAgentDocsCreatesFileWithBlock(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	productCodexDocsSeed(t, home, "", false)
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if got := productCodexDocsRead(t, home); got != productCodexDocsBlock(home, productCodexDocsSkills()) {
		t.Fatalf("文件不存在时应创建且仅含托管块:\n%s", got)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(productCodexDocsPath(home))
		if err != nil || info.Mode().Perm() != codexAgentDocsFilePerm {
			t.Fatalf("新建 AGENTS.md 权限应为 %o err=%v perm=%v", codexAgentDocsFilePerm, err, info)
		}
	}
}

func TestEnsureCodexAgentDocsAppendThenRemoveRestoresBytes(t *testing.T) {
	skills := productCodexDocsSkills()
	for _, c := range []struct{ name, orig string }{
		{"原内容带尾换行", "# 用户笔记\nline2\n"},
		{"原内容是 CRLF", "# 用户笔记\r\nline2\r\n"},
		{"原内容不带尾换行", "# 用户笔记"},
	} {
		t.Run(c.name, func(t *testing.T) {
			productSkillsGateOn(t)
			home := t.TempDir()
			productCodexDocsSeed(t, home, c.orig, true)
			ensureCodexAgentDocsFor(home, skills)
			if got := productCodexDocsRead(t, home); got != c.orig+"\n"+productCodexDocsBlock(home, skills) {
				t.Fatalf("追加后字节应为「原内容 + 换行 + 块」:\n%s", got)
			}
			productSkillsGateOff(t)
			ensureCodexAgentDocsFor(home, skills)
			if got := productCodexDocsRead(t, home); got != c.orig {
				t.Fatalf("关闸摘除后应逐字节还原 got=%q want=%q", got, c.orig)
			}
		})
	}
}

// 组合用例(spec §8):原内容为空 → 文件即块 → 关闸摘除 → 留 0 字节文件(不删文件)。
func TestEnsureCodexAgentDocsEmptyOriginalEndsAsZeroByteFile(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	productCodexDocsSeed(t, home, "", true)
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if got := productCodexDocsRead(t, home); got != productCodexDocsBlock(home, productCodexDocsSkills()) {
		t.Fatalf("原内容为空时文件应即托管块: %q", got)
	}
	productSkillsGateOff(t)
	ensureCodexAgentDocsFor(home, nil)
	info, err := os.Stat(productCodexDocsPath(home))
	if err != nil || info.Size() != 0 {
		t.Fatalf("摘除后应留 0 字节文件 err=%v size=%v", err, info)
	}
}

// 与其它工具的托管块共存:只换自己那一段,原有字节前缀不变。
func TestEnsureCodexAgentDocsReplacesOnlyOwnSegment(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	// 本机 AGENTS.md 里已有一段其它工具(CodeGraph)的托管块。
	other := "<!-- codegraph:begin -->\nCodeGraph instructions\n<!-- codegraph:end -->\n"
	productCodexDocsSeed(t, home, other, true)
	skills := productCodexDocsSkills()
	ensureCodexAgentDocsFor(home, skills)
	if got := productCodexDocsRead(t, home); got != other+"\n"+productCodexDocsBlock(home, skills) {
		t.Fatalf("原有字节前缀应保持不变:\n%s", got)
	}
	skills2 := append(append([]productSkill(nil), skills...), productSkill{dir: "aliang-x", description: "d"})
	ensureCodexAgentDocsFor(home, skills2)
	got := productCodexDocsRead(t, home)
	if got != other+"\n"+productCodexDocsBlock(home, skills2) {
		t.Fatalf("技能清单变化时应只替换托管块整段:\n%s", got)
	}
	if strings.Count(got, "<!-- codegraph:begin -->") != 1 || !strings.Contains(got, "CodeGraph instructions") {
		t.Fatalf("其它工具的托管块不得被覆盖:\n%s", got)
	}
}

func TestEnsureCodexAgentDocsIdempotentKeepsMtime(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	productCodexDocsSeed(t, home, "", false)
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	pinned := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(productCodexDocsPath(home), pinned, pinned); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	info, err := os.Stat(productCodexDocsPath(home))
	if err != nil || !info.ModTime().Equal(pinned) {
		t.Fatalf("整段内容未变时应跳写 err=%v mtime=%v", err, info)
	}
}

// 总闸关闭:没有托管块时不建、不动文件。
func TestEnsureCodexAgentDocsGateOffLeavesForeignFileAlone(t *testing.T) {
	productSkillsGateOff(t)
	home := t.TempDir()
	productCodexDocsSeed(t, home, "", false)
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if _, err := os.Stat(productCodexDocsPath(home)); !os.IsNotExist(err) {
		t.Fatalf("关闸且无托管块时不得建文件, stat err=%v", err)
	}
	orig := "# 用户自己的说明\n"
	if err := os.WriteFile(productCodexDocsPath(home), []byte(orig), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if got := productCodexDocsRead(t, home); got != orig {
		t.Fatalf("没有托管块的文件不得被改动: %q", got)
	}
}

// <home>/.codex 不存在或不是目录:不凭空创建,跳过(spec §7)。
func TestEnsureCodexAgentDocsCodexHomeMissingOrNotDir(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("不得凭空创建 .codex, stat err=%v", err)
	}

	notDir := t.TempDir()
	productSkillsSeedFile(t, filepath.Join(notDir, ".codex"), "占位\n")
	ensureCodexAgentDocsFor(notDir, productCodexDocsSkills())
	if got := productSkillsReadFile(t, filepath.Join(notDir, ".codex")); got != "占位\n" {
		t.Fatalf(".codex 不是目录时应跳过: %q", got)
	}
}

// .codex 本身是目录软链:跟随(dotfiles 用户把 .codex 指到别处是常见做法)。
func TestEnsureCodexAgentDocsCodexHomeSymlinkFollowed(t *testing.T) {
	productSkillsGateOn(t)
	home, real := t.TempDir(), t.TempDir()
	productSkillsSymlink(t, real, filepath.Join(home, ".codex"))
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if _, err := os.Stat(filepath.Join(real, codexAgentDocsFileName)); err != nil {
		t.Fatalf("目录软链应跟随写入: %v", err)
	}
}

// AGENTS.md 本身是符号链接:开闸不写、关闸不摘——不能用 rename 把链接换成普通文件。
// 关闸分支须预置含合法托管块的内容:若摘除路径漏掉符号链接预检,会走到写回并把软链
// rename 成普通文件;不含块会让 applyCodexAgentDocs 直接返回 changed=false 导致空过。
func TestEnsureCodexAgentDocsSymlinkFileSkipped(t *testing.T) {
	skills := productCodexDocsSkills()
	for _, g := range []struct {
		name string
		on   bool
	}{{"开闸", true}, {"关闸", false}} {
		t.Run(g.name, func(t *testing.T) {
			if g.on {
				productSkillsGateOn(t)
			} else {
				productSkillsGateOff(t)
			}
			home, elsewhere := t.TempDir(), t.TempDir()
			productCodexDocsSeed(t, home, "", false)
			seed := "user bytes\n"
			if !g.on {
				seed = "user bytes\n\n" + productCodexDocsBlock(home, skills)
			}
			productSkillsSeedFile(t, filepath.Join(elsewhere, "real.md"), seed)
			productSkillsSymlink(t, filepath.Join(elsewhere, "real.md"), productCodexDocsPath(home))
			ensureCodexAgentDocsFor(home, skills)
			if got := productSkillsReadFile(t, filepath.Join(elsewhere, "real.md")); got != seed {
				t.Fatalf("不得写穿符号链接: %q", got)
			}
			if info, err := os.Lstat(productCodexDocsPath(home)); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("符号链接不得被换成普通文件 err=%v", err)
			}
		})
	}
}

// 不是合法 UTF-8(PowerShell 5.1 写出的 UTF-16 追加后会变成混合编码):开闸不写、关闸不摘。
// 关闸分支须在非法字节旁混入合法托管块,否则漏掉 utf8.Valid 预检时 applyCodexAgentDocs
// 会因找不到块返回 changed=false 而让用例空过。
func TestEnsureCodexAgentDocsInvalidUTF8Skipped(t *testing.T) {
	skills := productCodexDocsSkills()
	for _, g := range []struct {
		name string
		on   bool
	}{{"开闸", true}, {"关闸", false}} {
		t.Run(g.name, func(t *testing.T) {
			if g.on {
				productSkillsGateOn(t)
			} else {
				productSkillsGateOff(t)
			}
			home := t.TempDir()
			productCodexDocsSeed(t, home, "", false)
			orig := []byte("PowerShell 写出的内容 \xff\xfe\n")
			if !g.on {
				orig = append(orig, []byte("\n"+productCodexDocsBlock(home, skills))...)
			}
			if err := os.WriteFile(productCodexDocsPath(home), orig, 0o644); err != nil {
				t.Fatalf("seed: %v", err)
			}
			ensureCodexAgentDocsFor(home, skills)
			if got, err := os.ReadFile(productCodexDocsPath(home)); err != nil || !bytes.Equal(got, orig) {
				t.Fatalf("非 UTF-8 文件字节不得改动 err=%v", err)
			}
		})
	}
}

// 标记重复、只有开始、只有结束、顺序颠倒:写入与摘除都不执行。
func TestEnsureCodexAgentDocsMalformedMarkersSkipped(t *testing.T) {
	mid := "正文\n"
	shapes := map[string]string{
		"重复开始": codexAgentDocsStartMarker + "\n" + codexAgentDocsStartMarker + "\n" + codexAgentDocsEndMarker + "\n",
		"只有开始": mid + codexAgentDocsStartMarker + "\n",
		"只有结束": mid + codexAgentDocsEndMarker + "\n",
		"顺序颠倒": mid + codexAgentDocsEndMarker + "\n" + codexAgentDocsStartMarker + "\n",
	}
	for name, orig := range shapes {
		for _, on := range []bool{true, false} {
			gate := "关闸"
			if on {
				gate = "开闸"
			}
			t.Run(name+"/"+gate, func(t *testing.T) {
				if on {
					productSkillsGateOn(t)
				} else {
					productSkillsGateOff(t)
				}
				home := t.TempDir()
				productCodexDocsSeed(t, home, orig, true)
				ensureCodexAgentDocsFor(home, productCodexDocsSkills())
				if got := productCodexDocsRead(t, home); got != orig {
					t.Fatalf("标记异常时文件字节不得改动:\n got=%q\nwant=%q", got, orig)
				}
			})
		}
	}
}

// 同目录存在非空的 AGENTS.override.md:照常写入托管块(codex 会忽略 AGENTS.md,
// 安装器只负责告警)。
func TestEnsureCodexAgentDocsOverrideFileStillWrites(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	productCodexDocsSeed(t, home, "", false)
	productSkillsSeedFile(t, filepath.Join(home, ".codex", codexAgentDocsOverrideName), "# 覆盖文件\n")
	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if got := productCodexDocsRead(t, home); got != productCodexDocsBlock(home, productCodexDocsSkills()) {
		t.Fatalf("存在 override 文件时仍应照常写入托管块:\n%s", got)
	}
}

// 写前自检未通过:拒写。
func TestEnsureCodexAgentDocsSelfCheckRefusesWrite(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	productCodexDocsSeed(t, home, "", false)
	forged := []productSkill{{dir: codexAgentDocsStartMarker, description: "d"}}
	ensureCodexAgentDocsFor(home, forged)
	if _, err := os.Stat(productCodexDocsPath(home)); !os.IsNotExist(err) {
		t.Fatalf("自检未过应拒写, stat err=%v", err)
	}
}

// 临时文件写失败:原文件字节不动。
func TestEnsureCodexAgentDocsTempWriteFailureKeepsOriginal(t *testing.T) {
	productSkillsGateOn(t)
	skipWhenPermissionBitsIgnored(t)
	home := t.TempDir()
	orig := "# 用户笔记\n"
	productCodexDocsSeed(t, home, orig, true)
	codexDir := filepath.Join(home, ".codex")
	if err := os.Chmod(codexDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(codexDir, 0o755) }) // 须先于 TempDir 清理执行

	ensureCodexAgentDocsFor(home, productCodexDocsSkills())
	if got := productCodexDocsRead(t, home); got != orig {
		t.Fatalf("写失败时原文件字节不得改动: %q", got)
	}
}

// ---------------------------------------------------------------------------
// 顶层入口与 boot 挂点
// ---------------------------------------------------------------------------

// 生产路径整条走一遍:真实嵌入集 → 技能落盘 + codex 托管块;再跑一次零写入。
func TestEnsureProductSkillsInstalledEndToEnd(t *testing.T) {
	productSkillsGateOn(t)
	oldHome := productSkillsHome
	home := t.TempDir()
	productSkillsHome = func() string { return home }
	t.Cleanup(func() { productSkillsHome = oldHome })
	// 安装器不凭空创建 ~/.codex(spec §5.4),端到端用例自己把它造出来。
	productCodexDocsSeed(t, home, "", false)

	EnsureProductSkillsInstalled()

	skills, _, err := loadProductSkills(app.ProductSkillsFS)
	if err != nil || len(skills) == 0 {
		t.Fatalf("load embedded skills: %v(%d 个)", err, len(skills))
	}
	pinned := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, s := range skills {
		for _, f := range s.files {
			path := productSkillTargetPath(home, s.dir, f.rel)
			if got := productSkillsReadFile(t, path); got != string(f.data) {
				t.Fatalf("%s/%s 落盘内容与嵌入内容不一致", s.dir, f.rel)
			}
			if err := os.Chtimes(path, pinned, pinned); err != nil {
				t.Fatalf("Chtimes: %v", err)
			}
		}
	}
	if got := productCodexDocsRead(t, home); got != productCodexDocsBlock(home, skills) {
		t.Fatalf("codex 托管块与嵌入清单产出的不一致:\n%s", got)
	}
	if err := os.Chtimes(productCodexDocsPath(home), pinned, pinned); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	EnsureProductSkillsInstalled()

	for _, s := range skills {
		for _, f := range s.files {
			info, err := os.Stat(productSkillTargetPath(home, s.dir, f.rel))
			if err != nil || !info.ModTime().Equal(pinned) {
				t.Fatalf("第二次安装动了 %s/%s err=%v", s.dir, f.rel, err)
			}
		}
	}
	if info, err := os.Stat(productCodexDocsPath(home)); err != nil || !info.ModTime().Equal(pinned) {
		t.Fatalf("第二次安装动了 AGENTS.md err=%v", err)
	}
}

// 嵌入资源读失败(spec §7):总闸开启时跳过同步、保留现场既有的有效托管块(绝不用空技能
// 列表把索引覆写清空);总闸关闭时仍执行摘除(关闭即移除的纪律不因嵌入集损坏而失效)。
func TestEnsureProductSkillsInstalledFromFSReadFailure(t *testing.T) {
	skills := productCodexDocsSkills()
	origPrefix := "# 用户笔记\n"

	t.Run("总闸开启时保留现场托管块", func(t *testing.T) {
		productSkillsGateOn(t)
		home := t.TempDir()
		existing := origPrefix + "\n" + productCodexDocsBlock(home, skills)
		productCodexDocsSeed(t, home, existing, true)

		ensureProductSkillsInstalledFromFS(home, productSkillsFailingFS{})

		if got := productCodexDocsRead(t, home); got != existing {
			t.Fatalf("嵌入集读失败且总闸开启时不得覆写清空已有托管块:\n got=%q\nwant=%q", got, existing)
		}
	})

	t.Run("总闸关闭时仍摘除旧托管块", func(t *testing.T) {
		productSkillsGateOff(t)
		home := t.TempDir()
		existing := origPrefix + "\n" + productCodexDocsBlock(home, skills)
		productCodexDocsSeed(t, home, existing, true)

		ensureProductSkillsInstalledFromFS(home, productSkillsFailingFS{})

		if got := productCodexDocsRead(t, home); got != origPrefix {
			t.Fatalf("嵌入集读失败但总闸关闭时仍应摘除旧托管块:\n got=%q\nwant=%q", got, origPrefix)
		}
	})
}

// boot 挂点:调的必须是新入口;旧入口换挂点后是 test-only,不得再有生产调用。
func TestAgentRuntimeBootInstallsProductSkills(t *testing.T) {
	raw, err := os.ReadFile("../../agentruntime/server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	src := string(raw)
	if !strings.Contains(src, "services.EnsureProductSkillsInstalled()") {
		t.Fatal("boot 挂点应调用 services.EnsureProductSkillsInstalled()")
	}
	if strings.Contains(src, "services.EnsureMeshRunbookInstalled()") {
		t.Fatal("boot 挂点不得再调用 test-only 的 services.EnsureMeshRunbookInstalled()")
	}
}
