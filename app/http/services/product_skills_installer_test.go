package services

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"aliang.one/nursorgate/app"
	"aliang.one/nursorgate/processor/config"
)

// 目录嵌入是安装器的源真值:mesh-runbook 必须仍是 ProductSkillsFS 里的一个
// 顶层目录(SKILL.md 可读),否则 Task 3 起的安装器与既有 8 个 runbook 测试全断。
func TestProductSkillsFSCarriesMeshRunbook(t *testing.T) {
	entry, err := fs.ReadFile(app.ProductSkillsFS, "assets/skills/mesh-runbook/SKILL.md")
	if err != nil {
		t.Fatalf("嵌入集缺 mesh-runbook/SKILL.md: %v", err)
	}
	got, err := MeshRunbookSkillContent()
	if err != nil || string(got) != string(entry) {
		t.Fatalf("MeshRunbookSkillContent 应从 ProductSkillsFS 读到同一份字节 err=%v", err)
	}
}

// ---------------------------------------------------------------------------
// 安装器测试的夹具与工具
// ---------------------------------------------------------------------------

const (
	productTestSkillEntry = "---\nname: aliang-mcp\ndescription: 在本 agent 上安装与管理 MCP 服务器。\n---\n" + productMarkerLine + "\n\n# aliang-mcp\n\n正文。\n"
	productTestSkillRef   = productMarkerLine + "\n# 注册表 API\n\n正文。\n"
)

// productSkillsTestFS 用内存 FS 造一份产品技能嵌入集(键为相对 assets/skills/ 的路径)。
func productSkillsTestFS(files map[string]string) fs.FS {
	fsys := fstest.MapFS{}
	for rel, content := range files {
		fsys[productSkillsEmbedRoot+"/"+rel] = &fstest.MapFile{Data: []byte(content)}
	}
	return fsys
}

// productSkillsLoadForTest 加载并断言零告警。
func productSkillsLoadForTest(t *testing.T, fsys fs.FS) []productSkill {
	t.Helper()
	skills, warnings, err := loadProductSkills(fsys)
	if err != nil {
		t.Fatalf("loadProductSkills: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("loadProductSkills 意外告警: %v", warnings)
	}
	return skills
}

// productSkillsTwoFileSkill 最常用的夹具:一个带参考子目录的技能。
func productSkillsTwoFileSkill(t *testing.T) []productSkill {
	t.Helper()
	return productSkillsLoadForTest(t, productSkillsTestFS(map[string]string{
		"aliang-mcp/SKILL.md":                  productTestSkillEntry,
		"aliang-mcp/reference/registry-api.md": productTestSkillRef,
	}))
}

// productSkillsGateOn / GateOff 置技能总闸。关闭时全局配置里只有 skills_enabled,
// 其余键走默认——与既有 TestMeshRunbookInstallerGateOffSkips 同款写法。
func productSkillsGateOn(t *testing.T) {
	t.Helper()
	old := config.GetGlobalConfig()
	t.Cleanup(func() { config.SetGlobalConfig(old) })
	config.SetGlobalConfig(&config.Config{})
}

func productSkillsGateOff(t *testing.T) {
	t.Helper()
	fals := false
	old := config.GetGlobalConfig()
	t.Cleanup(func() { config.SetGlobalConfig(old) })
	config.SetGlobalConfig(&config.Config{Customer: &config.CustomerConfig{
		AgentCore: &config.AgentCoreTuningConfig{SkillsEnabled: &fals},
	}})
}

func productSkillsSkillsRoot(home string) string {
	return filepath.Join(home, ".claude", "skills")
}

func productSkillsReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// productSkillsSeedFile 在 home 下落一个文件(自动建父目录),模拟已存在的现场文件。
func productSkillsSeedFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("seed %s: %v", path, err)
	}
}

// ---------------------------------------------------------------------------
// 加载:范围、点文件、深度、顺序
// ---------------------------------------------------------------------------

func TestLoadProductSkillsSkipsDotEntriesAndOrdersEntryLast(t *testing.T) {
	fsys := productSkillsTestFS(map[string]string{
		"mesh-runbook/SKILL.md":                "---\nname: mesh-runbook\ndescription: 组网取证流程。\n---\n正文\n",
		"aliang-mcp/SKILL.md":                  productTestSkillEntry,
		"aliang-mcp/reference/registry-api.md": productTestSkillRef,
		"aliang-mcp/reference/examples.md":     productMarkerLine + "\n示例\n",
		"aliang-mcp/reference/_draft.md":       productMarkerLine + "\n下划线开头的参考文件要装\n",
		"aliang-mcp/.DS_Store":                 "junk",
		".DS_Store":                            "junk",
		"aliang-mcp/reference/.hidden.md":      productMarkerLine + "\n点文件不装\n",
		"aliang-mcp/notes.txt":                 "非 md 不装",
	})
	skills := productSkillsLoadForTest(t, fsys)
	if len(skills) != 2 || skills[0].dir != "aliang-mcp" || skills[1].dir != "mesh-runbook" {
		t.Fatalf("技能清单或排序不符(应按目录名排序): %d 个技能", len(skills))
	}
	var order []string
	for _, f := range skills[0].files {
		order = append(order, f.rel)
	}
	want := []string{"reference/_draft.md", "reference/examples.md", "reference/registry-api.md", productSkillEntryName}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("文件清单不符(参考文件按路径在前、SKILL.md 最后;点文件与非 md 不计): %v", order)
	}
	if skills[0].description != "在本 agent 上安装与管理 MCP 服务器。" {
		t.Fatalf("description 取值不符: %q", skills[0].description)
	}
}

// 装不了的条目如实告警(顶层只 Warn、不中断其余技能):缺 SKILL.md 的目录、过深文件、
// 顶层非目录条目。
func TestLoadProductSkillsReportsUninstallableEntries(t *testing.T) {
	fsys := productSkillsTestFS(map[string]string{
		"aliang-empty/reference/only.md": productMarkerLine + "\n没有 SKILL.md 的目录不算技能\n",
		"aliang-deep/SKILL.md":           productTestSkillEntry,
		"aliang-deep/reference/a/b.md":   productMarkerLine + "\n过深\n",
		"README.txt":                     "顶层非目录条目",
	})
	skills, warnings, err := loadProductSkills(fsys)
	if err != nil {
		t.Fatalf("loadProductSkills: %v", err)
	}
	if len(skills) != 1 || skills[0].dir != "aliang-deep" || len(skills[0].files) != 1 || skills[0].files[0].rel != productSkillEntryName {
		t.Fatalf("过深文件应被忽略、缺 SKILL.md 的目录应整体跳过: %+v", skills)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{"aliang-empty", "aliang-deep/reference/a/b.md", "README.txt"} {
		if !strings.Contains(joined, want) {
			t.Errorf("告警里缺 %q: %v", want, warnings)
		}
	}
}

// 嵌入资源读不出来(spec §7):整体报错,由顶层入口 Warn 一条、不阻断 boot。
type productSkillsFailingFS struct{}

func (productSkillsFailingFS) Open(string) (fs.File, error) { return nil, errors.New("boom") }

func TestLoadProductSkillsReadFailure(t *testing.T) {
	if _, _, err := loadProductSkills(productSkillsFailingFS{}); err == nil {
		t.Fatal("读嵌入集失败应返回错误")
	}
}

// ---------------------------------------------------------------------------
// 安装:全新安装 / 升级 / 幂等 / 不删除 / 覆盖保护 / 总闸
// ---------------------------------------------------------------------------

func TestProductSkillsInstallerFreshInstallWritesEntryLast(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	skills := productSkillsTwoFileSkill(t)

	var order []string
	realWrite := productSkillWriteFile
	productSkillWriteFile = func(path string, data []byte) error {
		order = append(order, filepath.Base(path))
		return realWrite(path, data)
	}
	t.Cleanup(func() { productSkillWriteFile = realWrite })

	res := ensureProductSkillsInstalledFor(home, skills)
	if !res.Installed || res.Skipped != "" || res.Error != "" {
		t.Fatalf("首次安装应落盘: %+v", res)
	}
	if res.FilesAdded != 2 || res.FilesUpdated != 0 || res.SkillsChanged != 1 || res.SkillsSkipped != 0 {
		t.Fatalf("计数不符: %+v", res)
	}
	if !reflect.DeepEqual(order, []string{"registry-api.md", productSkillEntryName}) {
		t.Fatalf("参考文件先写、SKILL.md 最后写,实际顺序 %v", order)
	}
	for _, f := range skills[0].files {
		if got := productSkillsReadFile(t, productSkillTargetPath(home, skills[0].dir, f.rel)); got != string(f.data) {
			t.Fatalf("落盘内容与嵌入内容不一致: %s", f.rel)
		}
	}
	entries, err := os.ReadDir(filepath.Join(productSkillsSkillsRoot(home), skills[0].dir))
	if err != nil {
		t.Fatalf("read skill dir: %v", err)
	}
	if len(entries) != 2 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("技能目录应只有 reference/ 与 SKILL.md(无临时文件残骸): %v", names)
	}
}

// 升级时只有内容变了的文件被重写;未变文件不刷 mtime。
func TestProductSkillsInstallerUpgradeOnlyChangedFile(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	if res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t)); !res.Installed {
		t.Fatalf("首次安装应落盘: %+v", res)
	}
	entryPath := productSkillTargetPath(home, "aliang-mcp", productSkillEntryName)
	pinned := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(entryPath, pinned, pinned); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	v2 := productSkillsLoadForTest(t, productSkillsTestFS(map[string]string{
		"aliang-mcp/SKILL.md":                  productTestSkillEntry,
		"aliang-mcp/reference/registry-api.md": productTestSkillRef + "\n新增一段。\n",
	}))
	res := ensureProductSkillsInstalledFor(home, v2)
	if res.FilesUpdated != 1 || res.FilesAdded != 0 || res.SkillsChanged != 1 || res.SkillsSkipped != 0 {
		t.Fatalf("只应更新一个参考文件: %+v", res)
	}
	if got := productSkillsReadFile(t, productSkillTargetPath(home, "aliang-mcp", "reference/registry-api.md")); got != productTestSkillRef+"\n新增一段。\n" {
		t.Fatalf("参考文件未更新: %q", got)
	}
	info, err := os.Stat(entryPath)
	if err != nil || !info.ModTime().Equal(pinned) {
		t.Fatalf("内容未变的 SKILL.md 不得重写 err=%v mtime=%v", err, info)
	}
}

func TestProductSkillsInstallerIdempotentZeroWrites(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	skills := productSkillsTwoFileSkill(t)
	if res := ensureProductSkillsInstalledFor(home, skills); !res.Installed {
		t.Fatalf("首次安装应落盘: %+v", res)
	}
	pinned := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, f := range skills[0].files {
		if err := os.Chtimes(productSkillTargetPath(home, skills[0].dir, f.rel), pinned, pinned); err != nil {
			t.Fatalf("Chtimes: %v", err)
		}
	}
	var order []string
	realWrite := productSkillWriteFile
	productSkillWriteFile = func(path string, data []byte) error {
		order = append(order, path)
		return realWrite(path, data)
	}
	t.Cleanup(func() { productSkillWriteFile = realWrite })

	res := ensureProductSkillsInstalledFor(home, skills)
	if res.Installed || res.Skipped != "" || res.Error != "" || res.FilesAdded+res.FilesUpdated != 0 {
		t.Fatalf("内容未变时应幂等零写入: %+v", res)
	}
	if len(order) != 0 {
		t.Fatalf("幂等安装不得调用写文件: %v", order)
	}
	for _, f := range skills[0].files {
		info, err := os.Stat(productSkillTargetPath(home, skills[0].dir, f.rel))
		if err != nil || !info.ModTime().Equal(pinned) {
			t.Fatalf("幂等安装动了 %s 的 mtime err=%v", f.rel, err)
		}
	}
}

// 不删除(spec §5.4):嵌入集里已不存在的陈旧文件与用户放进产品目录的文件都留着。
func TestProductSkillsInstallerNeverDeletesStaleOrUserFiles(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	skills := productSkillsTwoFileSkill(t)
	if res := ensureProductSkillsInstalledFor(home, skills); !res.Installed {
		t.Fatalf("首次安装应落盘: %+v", res)
	}
	stale := productSkillTargetPath(home, "aliang-mcp", "old-reference.md")
	user := productSkillTargetPath(home, "aliang-mcp", "notes.txt")
	productSkillsSeedFile(t, stale, productMarkerLine+"\n旧版本留下的参考文件\n")
	productSkillsSeedFile(t, user, "用户自己放进产品目录的文件\n")

	if res := ensureProductSkillsInstalledFor(home, skills); res.Installed {
		t.Fatalf("同内容再装应幂等: %+v", res)
	}
	for path, want := range map[string]string{
		stale: productMarkerLine + "\n旧版本留下的参考文件\n",
		user:  "用户自己放进产品目录的文件\n",
	} {
		if got := productSkillsReadFile(t, path); got != want {
			t.Fatalf("安装器不得删除现场文件 %s", path)
		}
	}
}

// 带产品标记的旧版产品文件会被覆盖(升级)。
func TestProductSkillsInstallerOverwritesMarkedProductFile(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	entryPath := productSkillTargetPath(home, "aliang-mcp", productSkillEntryName)
	productSkillsSeedFile(t, entryPath, "---\nname: aliang-mcp\ndescription: 旧版描述,写得足够长以便通过形态检查。\n---\n"+productMarkerLine+"\n\n# 旧版正文\n")

	res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t))
	if res.FilesUpdated != 1 || res.FilesAdded != 1 || res.SkillsSkipped != 0 {
		t.Fatalf("带标记的旧文件应被覆盖、参考文件新增: %+v", res)
	}
	if got := productSkillsReadFile(t, entryPath); got != productTestSkillEntry {
		t.Fatalf("旧版产品文件未被覆盖: %q", got)
	}
}

// mesh-runbook 是已发布技能:存量文件没有标记行,恒视为产品文件(spec §5.4 覆盖保护例外)。
func TestProductSkillsInstallerMeshRunbookLegacyFileOverwritten(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	entryPath := productSkillTargetPath(home, "mesh-runbook", productSkillEntryName)
	productSkillsSeedFile(t, entryPath, "---\nname: mesh-runbook\n---\n已发布的存量文件,没有标记行\n")
	skills := productSkillsLoadForTest(t, productSkillsTestFS(map[string]string{
		"mesh-runbook/SKILL.md": "---\nname: mesh-runbook\n---\n" + productMarkerLine + "\n新版\n",
	}))

	res := ensureProductSkillsInstalledFor(home, skills)
	if res.FilesUpdated != 1 || res.SkillsSkipped != 0 {
		t.Fatalf("mesh-runbook 存量文件应被覆盖: %+v", res)
	}
	if got := productSkillsReadFile(t, entryPath); got != "---\nname: mesh-runbook\n---\n"+productMarkerLine+"\n新版\n" {
		t.Fatalf("mesh-runbook 未升级: %q", got)
	}
}

// 同名用户技能(无产品标记)不被吞掉:整个技能跳过,参考文件也不写。
func TestProductSkillsInstallerSkipsUserSkillWithSameName(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	userSkill := "---\nname: aliang-mcp\ndescription: 用户自己起的同名技能。\n---\n用户内容,没有产品标记\n"
	entryPath := productSkillTargetPath(home, "aliang-mcp", productSkillEntryName)
	productSkillsSeedFile(t, entryPath, userSkill)

	res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t))
	if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 || res.Error == "" {
		t.Fatalf("同名用户技能应整技能跳过: %+v", res)
	}
	if got := productSkillsReadFile(t, entryPath); got != userSkill {
		t.Fatalf("用户技能被改写: %q", got)
	}
	if _, err := os.Stat(productSkillTargetPath(home, "aliang-mcp", "reference/registry-api.md")); !os.IsNotExist(err) {
		t.Fatalf("跳过的技能不得写参考文件, stat err=%v", err)
	}
}

func TestProductSkillsInstallerGateOffSkips(t *testing.T) {
	productSkillsGateOff(t)
	home := t.TempDir()
	res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t))
	if res.Skipped == "" || res.Installed || res.Error != "" {
		t.Fatalf("总闸关应 skipped 跳过: %+v", res)
	}
	if _, err := os.Stat(productSkillsSkillsRoot(home)); !os.IsNotExist(err) {
		t.Fatalf("总闸关时不得落盘, stat err=%v", err)
	}
}

// 薄包装只走技能安装主体,不触发 codex 托管块(否则会写出只含 mesh-runbook 的索引)。
// 必须先建好 .codex 目录再断言 AGENTS.md 不存在:ensureCodexAgentDocsFor 本身绝不
// 凭空创建 .codex,空 home 下断言 .codex 不存在会空过、抓不到误调用。
func TestEnsureMeshRunbookWrapperLeavesCodexDocsAlone(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatalf("mkdir .codex: %v", err)
	}
	content := "---\nname: mesh-runbook\n---\nbody\n"
	got := ensureMeshRunbookInstalledFor(home, []byte(content))
	if !got.Installed || got.Error != "" {
		t.Fatalf("薄包装应落盘: %+v", got)
	}
	if got := productSkillsReadFile(t, productSkillTargetPath(home, "mesh-runbook", productSkillEntryName)); got != content {
		t.Fatalf("薄包装落盘内容不符: %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("薄包装不得触发 codex 托管块, stat err=%v", err)
	}
}

// 薄包装把安装器主体回填的 Error 原样带出:写失败时 Error 非空,与幂等零写
// (Installed=false、Skipped 空、Error 空)在结果结构体上可区分——薄包装改走
// 多文件安装器之后,这条旧版「写失败 → Error 非空」的语义不能丢。
func TestEnsureMeshRunbookWrapperSurfacesWriteFailure(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	realWrite := productSkillWriteFile
	productSkillWriteFile = func(path string, data []byte) error { return errors.New("disk full") }
	t.Cleanup(func() { productSkillWriteFile = realWrite })

	got := ensureMeshRunbookInstalledFor(home, []byte("---\nname: mesh-runbook\n---\nbody\n"))
	if got.Installed || got.Skipped != "" || !strings.Contains(got.Error, "disk full") {
		t.Fatalf("写失败应 Installed=false 且 Error 带原因, got %+v", got)
	}
}

// ---------------------------------------------------------------------------
// 失败向与符号链接
// ---------------------------------------------------------------------------

// skipWhenPermissionBitsIgnored 权限位类的失败注入在 Windows(目录 chmod 只影响
// 只读属性)与 root(无视权限位)下不成立。
func skipWhenPermissionBitsIgnored(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限位在 Windows / root 下不按预期生效")
	}
}

// productSkillsSymlink 造符号链接;本机不允许创建时跳过用例。
func productSkillsSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机无法创建符号链接: %v", err)
	}
}

// 预检不过时整个技能不落盘、零写入(spec §8 三例)。
func TestProductSkillsInstallerPrecheckSkipsWholeSkill(t *testing.T) {
	productSkillsGateOn(t)
	cases := []struct {
		name string
		seed func(t *testing.T, home string)
	}{
		{"参考文件级的无标记用户文件", func(t *testing.T, home string) {
			productSkillsSeedFile(t, productSkillTargetPath(home, "aliang-mcp", "reference/registry-api.md"), "用户自己的参考笔记\n")
		}},
		{"参考子目录的位置上是一个普通文件", func(t *testing.T, home string) {
			productSkillsSeedFile(t, productSkillTargetPath(home, "aliang-mcp", "reference"), "占位\n")
		}},
		{"目标文件的位置上是一个目录", func(t *testing.T, home string) {
			if err := os.MkdirAll(productSkillTargetPath(home, "aliang-mcp", "reference/registry-api.md"), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			c.seed(t, home)
			res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t))
			if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 || res.Error == "" {
				t.Fatalf("预检不过应整技能跳过、零写入: %+v", res)
			}
			if _, err := os.Stat(productSkillTargetPath(home, "aliang-mcp", productSkillEntryName)); !os.IsNotExist(err) {
				t.Fatalf("预检不过时 SKILL.md 不得落盘, stat err=%v", err)
			}
		})
	}
}

// 建目录失败(预检已过):该技能零写入——目录全部建好才开始写文件。
func TestProductSkillsInstallerMkdirFailureWritesNothing(t *testing.T) {
	productSkillsGateOn(t)
	skipWhenPermissionBitsIgnored(t)
	home := t.TempDir()
	skillDir := filepath.Join(productSkillsSkillsRoot(home), "aliang-mcp")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(skillDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillDir, 0o755) }) // 须先于 TempDir 清理执行

	res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t))
	if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 || res.Error == "" {
		t.Fatalf("建目录失败应整技能零写入: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(skillDir, productSkillEntryName)); !os.IsNotExist(err) {
		t.Fatalf("参考子目录建不出来时 SKILL.md 不得先写, stat err=%v", err)
	}
}

// SKILL.md 写失败:参考文件已落、入口缺席——agentcore 只认 SKILL.md 存在的技能,
// 所以清单里不会出现装了一半的技能。
func TestProductSkillsInstallerEntryWriteFailureLeavesReferencesOnly(t *testing.T) {
	productSkillsGateOn(t)
	home := t.TempDir()
	realWrite := productSkillWriteFile
	productSkillWriteFile = func(path string, data []byte) error {
		if filepath.Base(path) == productSkillEntryName {
			return errors.New("disk full")
		}
		return realWrite(path, data)
	}
	t.Cleanup(func() { productSkillWriteFile = realWrite })

	res := ensureProductSkillsInstalledFor(home, productSkillsTwoFileSkill(t))
	if res.Installed || res.SkillsSkipped != 1 || res.Error == "" {
		t.Fatalf("入口写失败应按落盘失败处理: %+v", res)
	}
	// Error 回填的是真实原因(与幂等零写——Installed=false、Error 为空——可区分)。
	if !strings.Contains(res.Error, "aliang-mcp") || !strings.Contains(res.Error, "disk full") {
		t.Fatalf("Error 应回填技能名与底层原因, got %q", res.Error)
	}
	if got := productSkillsReadFile(t, productSkillTargetPath(home, "aliang-mcp", "reference/registry-api.md")); got != productTestSkillRef {
		t.Fatalf("先写的参考文件应已落盘: %q", got)
	}
	if _, err := os.Stat(productSkillTargetPath(home, "aliang-mcp", productSkillEntryName)); !os.IsNotExist(err) {
		t.Fatalf("写失败的 SKILL.md 不得存在, stat err=%v", err)
	}
}

// 符号链接策略(spec §5.4):产品技能目录、目标路径上的各级目录、目标文件本身,
// 任一级是符号链接就跳过(不跟随、不写穿);技能用户根是符号链接则照常写入
// (dotfiles 用户,今天 mesh-runbook 就是写穿的);与目标文件无关的子目录不受影响。
func TestProductSkillsInstallerSymlinkPolicy(t *testing.T) {
	productSkillsGateOn(t)
	skills := productSkillsTwoFileSkill(t)
	skillDir := func(home string) string { return filepath.Join(productSkillsSkillsRoot(home), "aliang-mcp") }
	assertNothingWritten := func(t *testing.T, home string) {
		t.Helper()
		res := ensureProductSkillsInstalledFor(home, skills)
		if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 || res.Error == "" {
			t.Fatalf("命中符号链接应整技能跳过: %+v", res)
		}
	}

	t.Run("产品技能目录是符号链接", func(t *testing.T) {
		home, elsewhere := t.TempDir(), t.TempDir()
		if err := os.MkdirAll(productSkillsSkillsRoot(home), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		productSkillsSymlink(t, elsewhere, skillDir(home))
		assertNothingWritten(t, home)
		entries, _ := os.ReadDir(elsewhere)
		if len(entries) != 0 {
			t.Fatalf("没有写穿链接,也没有在链接目标里留下目录: %v", entries)
		}
	})

	t.Run("参考子目录是符号链接", func(t *testing.T) {
		home, elsewhere := t.TempDir(), t.TempDir()
		if err := os.MkdirAll(skillDir(home), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		productSkillsSymlink(t, elsewhere, filepath.Join(skillDir(home), "reference"))
		assertNothingWritten(t, home)
		if _, err := os.Stat(filepath.Join(elsewhere, "registry-api.md")); !os.IsNotExist(err) {
			t.Fatalf("写穿了参考子目录链接, stat err=%v", err)
		}
	})

	t.Run("目标文件是符号链接", func(t *testing.T) {
		home, elsewhere := t.TempDir(), t.TempDir()
		if err := os.MkdirAll(skillDir(home), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		productSkillsSeedFile(t, filepath.Join(elsewhere, "real.md"), "用户文件\n")
		productSkillsSymlink(t, filepath.Join(elsewhere, "real.md"), filepath.Join(skillDir(home), productSkillEntryName))
		assertNothingWritten(t, home)
		if got := productSkillsReadFile(t, filepath.Join(elsewhere, "real.md")); got != "用户文件\n" {
			t.Fatalf("写穿了目标文件链接: %q", got)
		}
	})

	t.Run("技能用户根是符号链接照常写入", func(t *testing.T) {
		home, dotfiles := t.TempDir(), t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		productSkillsSymlink(t, dotfiles, productSkillsSkillsRoot(home))
		res := ensureProductSkillsInstalledFor(home, skills)
		if !res.Installed || res.SkillsSkipped != 0 {
			t.Fatalf("技能用户根是软链不得拦截: %+v", res)
		}
		if _, err := os.Stat(filepath.Join(dotfiles, "aliang-mcp", productSkillEntryName)); err != nil {
			t.Fatalf("应写进软链目标: %v", err)
		}
	})

	t.Run("与目标文件无关的子目录软链不影响", func(t *testing.T) {
		home, elsewhere := t.TempDir(), t.TempDir()
		if err := os.MkdirAll(skillDir(home), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		productSkillsSymlink(t, elsewhere, filepath.Join(skillDir(home), "other"))
		res := ensureProductSkillsInstalledFor(home, skills)
		if !res.Installed || res.SkillsSkipped != 0 {
			t.Fatalf("无关子树的软链不得拦截: %+v", res)
		}
		entries, _ := os.ReadDir(elsewhere)
		if len(entries) != 0 {
			t.Fatalf("无关子树不得被触碰: %v", entries)
		}
	})
}

// mesh-runbook 是产品技能:嵌入内容在 frontmatter 闭合之后带产品标记(安装器的
// 覆盖判定对它有例外,但漂移守护仍要求标记在位)。
func TestMeshRunbookEmbeddedSKILLCarriesProductMarker(t *testing.T) {
	embedded, err := MeshRunbookSkillContent()
	if err != nil {
		t.Fatalf("MeshRunbookSkillContent: %v", err)
	}
	if !hasProductMarker(true, embedded) {
		t.Fatal("嵌入的 mesh-runbook/SKILL.md 应在 frontmatter 闭合之后带产品标记")
	}
}
