package services

import (
	"os"
	"path/filepath"
	"testing"
)

// 产品标记判定(spec §5.1 按文件角色分流;安装器的覆盖判定与漂移守护共用)。
// 夹具同时被漂移守护(product_skills_drift_test.go)复用,防新夹具把标记位置
// 写错却测不出。每个角色各含正反两例,并成对给出「带 \r / 带 BOM」的变体。
var productMarkerFixtures = []struct {
	name         string
	isSkillEntry bool
	content      string
	want         bool
}{
	{"SKILL.md:置顶 frontmatter 且闭合后第一个非空行是标记", true, "---\nname: x\ndescription: y\n---\n" + productMarkerLine + "\n\n# 标题\n", true},
	{"SKILL.md:闭合与标记之间夹空行", true, "---\nname: x\n---\n\n" + productMarkerLine + "\n正文\n", true},
	{"SKILL.md:CRLF 版同样命中", true, "---\r\nname: x\r\n---\r\n" + productMarkerLine + "\r\n正文\r\n", true},
	{"SKILL.md:带 BOM 同样命中", true, "\uFEFF---\nname: x\n---\n" + productMarkerLine + "\n", true},
	{"SKILL.md:闭合后第一个非空行不是标记", true, "---\nname: x\n---\n# 用户改过的正文\n" + productMarkerLine + "\n", false},
	{"SKILL.md:首行是标记、其后才是 frontmatter(错误布局)", true, productMarkerLine + "\n---\nname: x\n---\n", false},
	{"SKILL.md:首行既非 --- 也非标记,正文分隔线之后才有标记", true, "# 用户写的技能说明\n\n---\n" + productMarkerLine + "\n正文\n", false},
	{"SKILL.md:标记在闭合行之前", true, "---\nname: x\n" + productMarkerLine + "\n---\n", false},
	{"SKILL.md:无 frontmatter", true, productMarkerLine + "\n正文\n", false},
	{"SKILL.md:frontmatter 未闭合", true, "---\nname: x\n" + productMarkerLine + "\n", false},
	{"参考文件:首行是标记(正文后面有分隔线也算)", false, productMarkerLine + "\n# 标题\n\n---\n\n更多正文\n", true},
	{"参考文件:首行不是标记", false, "# 标题\n" + productMarkerLine + "\n", false},
	{"参考文件:行尾带 \\r 命中", false, productMarkerLine + "\r\n正文\r\n", true},
	{"参考文件:行尾带 \\r 不命中", false, "正文\r\n" + productMarkerLine + "\r\n", false},
	{"参考文件:带 BOM 命中", false, "\uFEFF" + productMarkerLine + "\n", true},
	{"参考文件:带 BOM 不命中", false, "\uFEFF正文\n" + productMarkerLine + "\n", false},
}

func TestHasProductMarkerByFileRole(t *testing.T) {
	for _, c := range productMarkerFixtures {
		if got := hasProductMarker(c.isSkillEntry, []byte(c.content)); got != c.want {
			t.Errorf("%s: hasProductMarker = %v, want %v", c.name, got, c.want)
		}
	}
}

// 解析器字节版与文件版同源:同一份内容两条入口结论必须一致(注入侧零变化)。
func TestParseSlashFrontmatterBytesMatchesFileParser(t *testing.T) {
	content := "---\nname: aliang-mcp\ndescription: 在本 agent 上安装与管理 MCP 服务器。\n---\n" + productMarkerLine + "\n正文\n"
	path := filepath.Join(t.TempDir(), productSkillEntryName)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp SKILL.md: %v", err)
	}
	fromFile, ok := parseSlashFrontmatter(path)
	if !ok {
		t.Fatal("parseSlashFrontmatter 读不到刚写的文件")
	}
	fromBytes := parseSlashFrontmatterBytes([]byte(content))
	if fromFile != fromBytes {
		t.Fatalf("字节版与文件版解析结果不一致:\nfile=%+v\nbytes=%+v", fromFile, fromBytes)
	}
	if fromBytes.name != "aliang-mcp" || fromBytes.description == "" {
		t.Fatalf("字节版解析字段错误: %+v", fromBytes)
	}
	// 没有 frontmatter 的内容:文件版返回零值 + ok,字节版返回零值。
	plain := []byte("没有 frontmatter 的正文\n")
	if err := os.WriteFile(path, plain, 0o644); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	fm, ok := parseSlashFrontmatter(path)
	if !ok || fm != (slashFrontmatter{}) || parseSlashFrontmatterBytes(plain) != (slashFrontmatter{}) {
		t.Fatalf("无 frontmatter 形态结论不一致: fm=%+v ok=%v", fm, ok)
	}
}
