# 产品知识库:agent 自知识(批次 2)Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让三个内核(agentcore / claude CLI / codex)被问到「这个 agent 自身怎么用或怎么配置」时,知道 Aliang Agent / aliangcode 就是自己,并先读随二进制安装的产品指南再作答;指南单一来源在仓内,漂移可被机器发现。

**Architecture:** `app/assets/skills/` 整目录嵌入(`//go:embed all:`),agent(56433)启动时由多文件安装器对齐到 `~/.claude/skills/<dir>/`(整技能预检 → 参考文件先写、`SKILL.md` 最后写、不删除、幂等)。agentcore 的 system prompt 与 claude 的 `--append-system-prompt` 常驻一段纯 ASCII 身份块;codex 零注入,改写 `~/.codex/AGENTS.md` 托管块(条件句 + 索引),技能总闸关闭时摘除。Go 测试守护 frontmatter、体积、产品标记与指南里引用的路由。

**Tech Stack:** Go(`go:embed`、`io/fs`、`testing/fstest` 内存 FS、原子写 temp+rename)、`encoding/json`/`net/http` 既有路由表、`go test`(services 包同包测试,可调未导出函数)。本批不改前端。

---

## 执行记录与勘误(2026-12-13 至 12-16)

**执行结果**:分支 `feat/product-knowledge-agent-docs`,建在批次 1 分支 `feat/openviking-batch1-wiring`(终态 `fb24f08b`)之上——不是下文「执行前置」写的 `origin/master`;原因见批次 1 的执行记录(技能文案按「批次 1 已合入」口径写,合入顺序先批次 1 再批次 2)。终态 `2f608766`,共 21 个提交:Task 1–16 各一个检查点,加三笔打磨 / 终审修订(`5cb9fcb8`、`fe1d224d`、`934d7cfe`),再加 2026-12-22 的两笔(`d19ce97b` cherry-pick 批次 1 的互斥提交、`2f608766` 三处过时注释)。每个任务过了规格符合性评审与代码质量评审;Task 17 全量回归本批范围全绿(失败只有 origin/master 的预存红);整体终审通过。**2026-12-22 经站长明示(「先提交+本地合并」)已合入本地 `master`**:合并提交 `6263340a`(`--no-ff`,在批次 1 的合并 `280fb0f3` 之后);**未 push**。本地 `master` 的现状与推送前须知见批次 1 计划的执行记录。

**执行方式与下文不同之处**:子代理一律不做 git 提交(任务文本里的「站长已明示」不构成站长本人的授权),评审对着「工作树相对 HEAD 的未提交 diff」做,评审通过后由主会话按检查点提交;因此各任务末尾「提交检查点」的命令没有被子代理执行过。

**执行中对本计划草稿的勘误(技能文件里是修正后的内容;若照本计划重新推导文案,以这里为准)**:

1. **Task 13 第 4480 行的审批模式表是错的**。「空(默认)」行写「文件改写、危险命令与未匹配操作交用户审批」——代码(`agent_approval_policy.go` 的 `builtinBalancedPolicy`)对项目内的文件改写、只读工具与常规命令是**自动放行**的,只有危险命令(含 `curl`、`wget`)、项目外路径、未命中显式规则的 `mcp__*` 与未匹配操作才交审批。技能已按代码改写,并写明「空」不等于「改文件会先问」。同一句错误注释还留在 `agent_approval_policy.go:372-381` 的头注释里,下一个照注释写文案的人还会犯同样的错——2026-12-22 经站长同意后已在 `2f608766` 改到与实现一致。
2. **Task 13 步骤 0 的第二条 grep 目标过时**:`capture_paused_by_memory` 在 `agent_openviking_wiring_state.go`,不在 `agent_openviking.go`。在本分支上两条检测都应命中「批次 1 已合入」那一支。
3. **Task 13 的 OpenViking 归属一句与代码相反**:自带(卡片自带)模式下注册表与 codex 无条件跟随卡片真值;「平台不改写」的是托管模式下遇到非本平台写的条目。已改写。
4. **Task 14 的 `Task` 工具名**:agentcore 派发子 agent 的工具名是小写 `task`(`Task` 是 claude 内核的原生名)。已改。
5. **Task 14 第 4665 行的「用户可选择继续或重新开始(连续中断 ≥3 次触发熔断提示)」不存在**:代码里只有启动时清理孤儿托管进程树、把遗留 run 以 `interrupted / agent_restart` 上报并落一条 `interrupted-*` 系统说明行(连续中断 ≥2 次时把次数写进原因)。这一句是锚点复核时的过度引申,已删。
6. **Task 15 多处与代码不符**:文件传输的兜底是 COS 而非「中继」;关闭 Agent 开关会主动断开远程通道,并非「无本机开关」;`/assist/service/*` 是剥前缀后回环反代到**本机仪表盘**(不是「代理到平台」),真正的画面流走观看 WebSocket `GET /api/agent/assist/stream`(单向推送);放行方法含 HEAD;`peer.device_note` 的后端是 `POST /api/agent/peer/note`。均已按代码改。
7. **Task 12 草稿漏了两道前置闸**:只读 run 不注入任何 MCP 工具;仪表盘「MCP 全局开关」(`customer.agentcore.mcp_enabled`)显式关闭时一个 server 都不连。已补进 `aliang-mcp` 第 6 节。
8. **Task 17 步骤 4 的「预期:diff 无输出」不成立**:`go test` 的失败汇总行带耗时,两侧同一失败包也必然不同;应按包名(剥掉耗时)比较失败集合。
9. **Task 17 的基线对照点**在本分支应是 `fb24f08b`(批次 1 终态),不是 `origin/master`;PhoneServer 那一步与本批无关,已跳过。

**评审留下、未处理的 Minor(留给后续)**:`codexAgentDocsFile.hasBlock` 只写不读;总闸在同一次编排里被读三次(翻转窗口极窄);`~/.codex` 读不到时的权限类错误被降级成 Info 日志;boot 挂点测试用裸 `strings.Contains` 扫源码(注释里出现函数名会误判);`claudeAppendSystemPrompt()` 可以写成 const。(`agent_ai_phone_contract.go` 与 `agent_ai_manager.go` 里关于 `--append-system-prompt` 只承载 option 提示的过时注释,原属清单之外,2026-12-22 经站长同意后已在 `2f608766` 修正。)

**验收仍然待做**:codex 行为验收(spec §10)与装机验收(第 5223 行起)都没有执行;其中「未下发 `claude_remote_policy` 时非只读 run 等同 isolated、claude 内核看不到用户域技能」这条限制仍然成立,claude 内核的验收必须在下发了策略的部署上做。

## 执行前置

1. **行号口径**:本计划里的行号原为 **master HEAD `4a5b1c25`** 的行号;执行基线已切到 **`origin/master`(`9aea333b`;本地 `master` 仍停在 `4a5b1c25`,不要从本地 `master` 开分支)**。下列关键挂点行号已按 `origin/master` 校正,**执行时一律以函数名定位**,行号只作参考;动手前用 `git show HEAD:<path>` 核对现状。
2. **在独立 git worktree 中执行**(不产生提交的本地 git 写操作;按仓内既有惯例放在 `.worktrees/` 下):

   ```bash
   cd /Users/mac/MyProgram/GoProgram/nursor/alianggate
   git worktree add .worktrees/product-knowledge -b feat/product-knowledge-agent-docs origin/master
   cd .worktrees/product-knowledge
   git rev-parse --short HEAD   # 预期:9aea333b(或更新后的 origin/master)
   ```

3. **准备前端构建产物(否则 services 包编译不过)。** `app/embed.go` 的 `//go:embed all:website/dist` 需要 `app/website/dist`,而它被 gitignore、新 worktree 里没有;缺了它,凡是 import `app` 包的测试都会在编译期报 `pattern all:website/dist: no matching files found`。从主工作树拷一份(约 10 MB),或在 worktree 里 `npm ci && npm run build`:

   ```bash
   cd /Users/mac/MyProgram/GoProgram/nursor/alianggate/.worktrees/product-knowledge
   mkdir -p app/website && cp -R ../../app/website/dist app/website/dist
   ```

   注:`app/website/node_modules` 同样被 `.gitignore` 忽略;本批 Go 任务不需要它,到 Task 17 步骤 5 跑前端健康检查前再按该步骤说明准备。

4. **需要站长确认的 git 操作**(未经明示一律不做):`git commit`、`git merge`、`git rebase`、`git push`、打 tag。每个任务末尾的「提交检查点」只是把文件与拟用提交信息准备好。
5. **合并顺序(spec §9)**:`app/agentruntime/server.go` 的 boot 段有三方会改——批次 1(OpenViking)换 OpenViking 的挂点,本批换技能安装的挂点(只有一处调用替换加一段注释),并行会话在途的 MASA 协调批(`.worktrees/coord-masa`)改了 `StartLocalServer` / `StopLocalServer`。冲突时逐行保留各方的调用,不要整段取舍。`app/http/services/agent_peer_mcp.go` 的原子写助手只**新增**带权限入口,**不改**旧函数签名——MASA 批的 `agent_coord_outbox.go` 按旧签名调用它,改签名会让两批合并后编译失败。
6. **测试基线**:开工前先跑一遍与本批相关的既有用例,确认起点是绿的:

   ```bash
   cd /Users/mac/MyProgram/GoProgram/nursor/alianggate/.worktrees/product-knowledge
   go test ./app/http/services/ -run 'TestMeshRunbook|TestWithAgentReadOnlyPolicy|TestWithGoalTaskReportSystemPrompt|TestClaudeApprovalHookSettings' -count=1
   ```

   预期:`ok aliang.one/nursorgate/app/http/services`。不绿先停下汇报,不要在红的基线上开工。
   - **origin/master 的预存红(不是本批引入,不要在本批分支里修)**:`/api/agent/capabilities` 只注册在 core 侧(`app/http/routes/routes.go:433`,并行会话 RUN-08 的提交 34941abc),未注册到 `app/agentruntime/server.go`,也未登记进 `app/agentruntime/route_parity_test.go` 的 `routeParityExceptions`——所以 `go test ./app/agentruntime/` 在 origin/master 基线上会因 `TestAgentRouteParityBetweenCoreAndUserAgent` 失败。Task 17 跑到该包时:确认红的**只有**这一条且指向 `/api/agent/capabilities`,就视为预存红,如实汇报;其余任何失败都是本批问题。另外 `app/http/services` 在 origin/master 有 11 个预存 gofmt 漂移文件,`gofmt -l` 只查本批触及的文件,勿对未改文件跑 `gofmt -w`。
7. **测试纪律**:services 包的测试与被测代码同包;本计划新增的测试都**不**使用 `t.Parallel`(它们会替换包级注入缝与全局配置,与既有同款测试的纪律一致)。services 包全量约 4 分钟,只在任务内跑 `-run` 子集,全量留给最后一个任务。
8. **权限类用例的平台差异**:涉及 `os.Chmod` 的失败向用例在 Windows 与 root 下不成立(测试里已带 skip),其余用例三平台都可跑;符号链接用例在无法创建符号链接的机器上自动跳过。

## 文件结构清单

| 文件 | 动作 | 职责 |
|---|---|---|
| `app/embed.go` | 修改 | `//go:embed all:assets/skills` 整目录嵌入,导出 `ProductSkillsFS`;移除单文件的 `MeshRunbookSKILL` |
| `app/http/services/product_skills_installer.go` | 新建 | 嵌入路径常量、产品标记判定、多文件安装器(加载 / 预检 / 落盘)、codex `AGENTS.md` 托管块、顶层入口 `EnsureProductSkillsInstalled` |
| `app/http/services/mesh_runbook_installer.go` | 修改 | `MeshRunbookSkillContent` 改读新 FS;`ensureMeshRunbookInstalledFor` 改为薄包装;类型与 test-only 入口保留 |
| `app/http/services/agent_slash_commands.go` | 修改(纯重构) | `parseSlashFrontmatter` 拆出字节版 `parseSlashFrontmatterBytes`,供安装器从嵌入内容取 description |
| `app/http/services/agent_peer_mcp.go` | 修改 | 新增 `writePeerMCPFileAtomicMode(path, data, perm)`;旧函数保留为权限 0600 的薄包装 |
| `app/http/services/product_knowledge_prompt.go` | 新建 | 身份块产出函数 `productKnowledgeIdentityPrompt` 与 claude 的整值 `claudeAppendSystemPrompt` |
| `app/http/services/agent_ai_agentcore.go` | 修改 | `agentCoreSystemPromptWithContext` 接入身份块 |
| `app/http/services/agent_ai_tool.go` | 修改 | `--append-system-prompt` 的值改为 `claudeAppendSystemPrompt()` |
| `app/agentruntime/server.go` | 修改 | boot 挂点:`EnsureMeshRunbookInstalled()` → `EnsureProductSkillsInstalled()` |
| `app/assets/skills/mesh-runbook/SKILL.md` | 修改 | frontmatter 闭合后补一行产品标记,其余不改 |
| `app/assets/skills/aliang-mcp/SKILL.md`、`aliang-mcp/reference/registry-api.md` | 新建 | MCP 安装与管理指南 + 注册表 API 参考文件 |
| `app/assets/skills/aliang-settings/SKILL.md` | 新建 | 设置地图、审批模式、记忆、写技能、LLM 端点 |
| `app/assets/skills/aliang-sessions/SKILL.md` | 新建 | 会话机制与三种入口 |
| `app/assets/skills/aliang-connectivity/SKILL.md` | 新建 | 设备间能力地图 |
| `app/assets/skills/aliang-troubleshooting/SKILL.md` | 新建 | 排障入口与症状对照 |
| `app/http/services/product_skills_installer_test.go` | 新建 | 嵌入、加载、安装器、失败向、符号链接、顶层入口、boot 挂点 |
| `app/http/services/product_skills_marker_test.go` | 新建 | 产品标记判定(按文件角色的正反夹具)与解析器字节版 |
| `app/http/services/product_skills_codex_docs_test.go` | 新建 | 托管块构建、字节文法、落盘编排 |
| `app/http/services/agent_peer_mcp_atomic_test.go` | 新建 | 带权限原子写入口 |
| `app/http/services/product_knowledge_prompt_test.go` | 新建 | 身份块、Windows shim 护栏、argv 预算、goal 顺序、agentcore 注入 |
| `app/http/services/product_skills_drift_test.go` | 新建 | 漂移守护:形态 / 路由 / 索引与体积 / 必备技能集合 |
| `app/http/services/agent_ai_tool_policy_goos_test.go` | 修改 | 既有用例 `TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags` 的断言改写 |

## 任务总览表

| 任务 | 名称 | spec 条目 | 依赖 |
|---|---|---|---|
| 1 | 目录嵌入 | §5.4(a)、§6 | — |
| 2 | 产品标记判定函数与解析器字节版 | §5.1、§8 | 1 |
| 3 | 多文件安装器主体与薄包装 | §5.4(b)、§8 | 2 |
| 4 | 安装器失败向与符号链接用例 | §5.4(b)、§7、§8 | 3 |
| 5 | 带权限的原子写入口 | §6、§8 | — |
| 6 | codex 托管块:构建与字节文法 | §5.4(c)、§8 | 3 |
| 7 | codex 托管块落盘编排、顶层入口、boot 挂点 | §5.4(b)(c)、§7 | 4、5、6 |
| 8 | 身份块、claude 投递、Windows shim 护栏与 argv 预算 | §5.2、§5.3、§8 | — |
| 9 | agentcore system prompt 接入与 goal 顺序断言 | §5.3、§8 | 8 |
| 10 | mesh-runbook 补产品标记行 | §5.1、§6 | 2 |
| 11 | 漂移守护:形态 / 路由 / 索引与体积 | §5.5、§8 | 2、6、8、10 |
| 12 | 技能内容:aliang-mcp | §5.1、§5.6 | 11 |
| 13 | 技能内容:aliang-settings | §5.1 | 11 |
| 14 | 技能内容:aliang-sessions | §5.1 | 11 |
| 15 | 技能内容:aliang-connectivity | §5.1 | 11 |
| 16 | 技能内容:aliang-troubleshooting 与必备集合收口 | §5.1、§5.5 | 12–15 |
| 17 | 全量回归与既有用例复核 | §8、§9 | 全部 |

**目标追溯**:G1(三内核知道自己是 Aliang Agent 并先读指南)→ 任务 8、9、7、12–16;G2(单一来源在仓内、装机即得、离线可用)→ 任务 1、3、7、12–16;G3(装 MCP 端到端)→ 任务 12;G4(漂移机器可发现)→ 任务 11、16。非目标(OpenCode、`mcp_add`、OpenViking 同步、面向人的文档)本计划不碰。

**通用命令约定**:下文 `$SVC` 指 `go test ./app/http/services/`,全部在 worktree 根目录执行;「预期 ok」指输出以 `ok aliang.one/nursorgate/app/http/services` 结尾且无 `FAIL`。编译失败也是一种「确认失败」,预期输出里会写明形如 `undefined: xxx`。

---

### Task 1: 目录嵌入

把 `app/assets/skills/` 从单文件嵌入改为整目录嵌入,`MeshRunbookSkillContent()` 改从新 FS 读取(spec §5.4(a))。

**Files:**
- Modify: `app/embed.go`(HEAD 第 17–23 行,`MeshRunbookSKILL` 变量及其注释)
- Modify: `app/http/services/mesh_runbook_installer.go`(HEAD 第 42–45 行,`MeshRunbookSkillContent`)
- Create: `app/http/services/product_skills_installer.go`
- Test: `app/http/services/product_skills_installer_test.go`

- [ ] **步骤 1:先写失败的测试。** 新建 `app/http/services/product_skills_installer_test.go`:

  ```go
  package services

  import (
  	"io/fs"
  	"testing"

  	"aliang.one/nursorgate/app"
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
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsFSCarriesMeshRunbook' -count=1
  ```

  预期:编译失败,输出含 `undefined: app.ProductSkillsFS`。

- [ ] **步骤 3:改 `app/embed.go`。** 把 HEAD 第 17–23 行(`// MeshRunbookSKILL ...` 注释块、`//go:embed assets/skills/mesh-runbook/SKILL.md`、`var MeshRunbookSKILL embed.FS`)整体替换为:

  ```go
  // ProductSkillsFS 产品技能源真值(产品知识库批次 2,spec
  // docs/superpowers/specs/2026-12-06-product-knowledge-agent-docs-design.md §5.4):
  // assets/skills/ 下每个顶层目录是一个产品技能(mesh-runbook 与 aliang-*),
  // 二进制自带;现场的 ~/.claude/skills/<dir>/ 只是派生物,由安装器
  // services.EnsureProductSkillsInstalled 在 agent 启动位对齐。
  //
  // 必须用 all:(理由同上:参考文件若以下划线或点开头,不带 all: 的目录形态会把
  // 它们静默剔除出嵌入 FS——装机缺文件且零报错)。all: 读的是构建时的工作区,
  // 本地出包可能把 .DS_Store 一起带进来,所以安装器遍历嵌入集时跳过点开头的条目。
  //
  //go:embed all:assets/skills
  var ProductSkillsFS embed.FS
  ```

- [ ] **步骤 4:新建 `app/http/services/product_skills_installer.go`。** 本任务只放文件头与嵌入路径常量(后续任务往同一个文件里追加):

  ```go
  package services

  // 产品知识库:产品技能安装器 + codex AGENTS.md 托管块(spec
  // docs/superpowers/specs/2026-12-06-product-knowledge-agent-docs-design.md §5.4)。
  //
  // 源真值是嵌入集 app.ProductSkillsFS(assets/skills/<dir>/…),现场
  // ~/.claude/skills/<dir>/ 只是派生物,每次 agent 启动对齐一次:
  //   - 范围:嵌入集里每个顶层目录算一个产品技能,只装 .md 文件;点开头的条目跳过;
  //   - 整技能预检(符号链接 / 路径分量类型 / 覆盖保护)通过后才建目录、写文件,
  //     参考文件先写、SKILL.md 最后写(agentcore 只认 SKILL.md 存在的技能);
  //   - 覆盖只针对带产品标记的目标;mesh-runbook 是已发布技能,例外恒视为产品文件;
  //   - 不删除任何文件;字节相同零写入(幂等,不刷 mtime);
  //   - 任何失败只 Warn、跳过该技能,绝不阻断 boot。
  //
  // codex 拿不到技能清单(零注入),改走 ~/.codex/AGENTS.md 托管块:条件句 + 索引。
  // 技能总闸关闭 = 技能不装 + 托管块摘除(与注册表在 codex config.toml 里的托管块
  // 纪律一致:关闭即移除)。

  const (
  	// productSkillsEmbedRoot 产品技能在嵌入集里的根(对应 app/embed.go 的
  	// //go:embed all:assets/skills)。
  	productSkillsEmbedRoot = "assets/skills"
  	// productSkillEntryName 技能入口文件名(agentcore 与 claude 的原生发现都只认它)。
  	productSkillEntryName = "SKILL.md"
  )

  // productSkillsEmbedFile 拼嵌入集内一个文件的路径(斜杠分隔,fs.FS 口径)。
  func productSkillsEmbedFile(dir, rel string) string {
  	return productSkillsEmbedRoot + "/" + dir + "/" + rel
  }
  ```

- [ ] **步骤 5:改 `MeshRunbookSkillContent`。** `app/http/services/mesh_runbook_installer.go` 的 HEAD 第 42–45 行替换为(注释同步改掉「单文件 embed」的说法):

  ```go
  // MeshRunbookSkillContent 取 runbook SKILL.md 源真值字节(embed,二进制自带)。
  // mesh-runbook 自此只是产品技能目录嵌入集里的一个顶层目录,不再有单文件 embed。
  func MeshRunbookSkillContent() ([]byte, error) {
  	return fs.ReadFile(app.ProductSkillsFS, productSkillsEmbedFile(meshRunbookSkillDirName, productSkillEntryName))
  }
  ```

  同文件 import 块(HEAD 第 3–12 行)此时需要 `"io/fs"`;**本任务先只加这一行**(`bytes`、`os`、`path/filepath`、`config` 仍被 HEAD 第 60–104 行的旧安装体使用,Task 3 再清理):

  ```go
  import (
  	"bytes"
  	"fmt"
  	"io/fs"
  	"os"
  	"path/filepath"

  	"aliang.one/nursorgate/app"
  	"aliang.one/nursorgate/common/logger"
  	"aliang.one/nursorgate/processor/config"
  )
  ```

- [ ] **步骤 6:跑测试确认通过,并确认既有 runbook 用例没被波及。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsFSCarriesMeshRunbook|TestMeshRunbook' -count=1
  go test ./app/ -run 'TestWebsiteFS' -count=1
  gofmt -l app/embed.go app/http/services/mesh_runbook_installer.go app/http/services/product_skills_installer.go app/http/services/product_skills_installer_test.go
  ```

  预期:两条 `go test` 均 ok;`gofmt -l` 无输出(有输出就 `gofmt -w` 对应文件后重跑)。

- [ ] **步骤 7:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/embed.go`、`app/http/services/mesh_runbook_installer.go`、`app/http/services/product_skills_installer.go`、`app/http/services/product_skills_installer_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:产品技能目录嵌入——app/assets/skills 整目录 all: 嵌入,MeshRunbookSkillContent 改读新 FS

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**(站长也可以把相邻几个任务合并成一个提交,见各任务检查点。)

---

### Task 2: 产品标记判定函数与解析器字节版

实现 spec §5.1 的「按文件角色分流」判定函数(安装器覆盖判定与漂移守护共用),并把 frontmatter 解析器拆出字节版,供安装器从嵌入内容取 description(spec §5.5「用注入侧同一个解析器」)。

**Files:**
- Modify: `app/http/services/product_skills_installer.go`(Task 1 建的文件,末尾追加)
- Modify: `app/http/services/agent_slash_commands.go`(HEAD 第 663–716 行,`parseSlashFrontmatter`)
- Test: `app/http/services/product_skills_marker_test.go`

- [ ] **步骤 1:先写失败的测试。** 新建 `app/http/services/product_skills_marker_test.go`:

  ```go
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
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestHasProductMarkerByFileRole|TestParseSlashFrontmatterBytesMatchesFileParser' -count=1
  ```

  预期:编译失败,输出含 `undefined: productMarkerLine`、`undefined: hasProductMarker`、`undefined: parseSlashFrontmatterBytes`。

- [ ] **步骤 3:重构解析器。** `app/http/services/agent_slash_commands.go` 里 `parseSlashFrontmatter`(HEAD 第 663–716 行,含上方的英文注释块)整体替换为下面两段。逻辑逐字不动,只是把「读文件」与「解析字节」拆开:

  ```go
  // parseSlashFrontmatter reads a markdown file and extracts the handful of
  // frontmatter fields we care about (description, argument-hint, name). It is
  // intentionally minimal: single-line `key: value` pairs between the leading
  // "---" fences. ok is false only when the file cannot be read; a file without
  // frontmatter yields a zero value with ok=true.
  func parseSlashFrontmatter(path string) (slashFrontmatter, bool) {
  	data, err := os.ReadFile(path)
  	if err != nil {
  		return slashFrontmatter{}, false
  	}
  	return parseSlashFrontmatterBytes(data), true
  }

  // parseSlashFrontmatterBytes 是 parseSlashFrontmatter 的字节版:产品技能安装器
  // 要从嵌入内容里取 description 建 codex 索引,没有磁盘文件可读。与注入侧共用
  // 同一份解析逻辑——两份拷贝漂移会让索引与内核看到的技能清单对不上。
  func parseSlashFrontmatterBytes(data []byte) slashFrontmatter {
  	text := strings.TrimPrefix(string(data), "\uFEFF")
  	lines := strings.Split(text, "\n")
  	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
  		return slashFrontmatter{}
  	}
  	var fm slashFrontmatter
  	for i := 1; i < len(lines); i++ {
  		if strings.TrimSpace(lines[i]) == "---" {
  			break
  		}
  		key, value, ok := splitFrontmatterField(lines[i])
  		if !ok {
  			continue
  		}
  		switch key {
  		case "description":
  			fm.description = value
  		case "argument-hint", "argument_hint":
  			fm.argumentHint = value
  		case "name":
  			fm.name = value
  		case "user-invocable", "user_invocable":
  			if parsed, ok := parseSlashFrontmatterBool(value); ok {
  				fm.userInvocable = &parsed
  			}
  		case "disable-model-invocation", "disable_model_invocation":
  			if parsed, ok := parseSlashFrontmatterBool(value); ok {
  				fm.disableModelInvocation = parsed
  			}
  		case "context":
  			fm.context = value
  		case "agent":
  			fm.agent = value
  		case "tools":
  			// Only single-line `tools: a, b` is captured; block-style YAML
  			// lists (`tools:\n  - Bash`) are not, so they get dropped on the
  			// agent sanitize path. Dropping tools WIDENS the agent's toolset
  			// (absence inherits the full toolset); this is bounded downstream
  			// by session permission/approval gating and deemed acceptable.
  			fm.tools = value
  		}
  	}
  	return fm
  }
  ```

  核对点:`git show HEAD:app/http/services/agent_slash_commands.go | sed -n '668,716p'` 与上面 `parseSlashFrontmatterBytes` 的函数体应逐字一致(除了首三行换成入参)。

- [ ] **步骤 4:实现判定函数。** 在 `product_skills_installer.go` 末尾追加,并给 import 块加上 `"strings"`(此时 import 块只有这一项):

  ```go
  // productMarkerLine 产品标记(spec §3):一行注释。安装器用它判断「已有文件是不是
  // 产品文件」,漂移守护用它发现漏写。
  const productMarkerLine = "<!-- managed-by: aliang-agent-docs -->"

  // hasProductMarker 判定一份 Markdown 是不是产品文件。安装器的覆盖判定与漂移
  // 守护共用本函数,按文件角色分流:
  //   - SKILL.md(isSkillEntry=true):首行必须是 ---(frontmatter 置顶),且闭合 ---
  //     之后第一个非空行是标记才命中。首行是标记、frontmatter 被挤到后面 → 不命中
  //     (那是会让技能不可发现的错误布局,不能因为首行是标记就认成产品文件);
  //     没有 frontmatter、frontmatter 未闭合、标记在闭合行之前 → 不命中。
  //   - 其它 .md(参考文件):首行是标记才命中,其后内容一概不看——参考文件不需要
  //     frontmatter,正文里的 Markdown 分隔线不能当「frontmatter 排在后面」的证据。
  //
  // 先剥掉文件首的 UTF-8 BOM(与 parseSlashFrontmatter 同款:被带 BOM 的编辑器重新
  // 保存过的产品文件仍是产品文件,否则永远升不了级),再按 TrimSpace 后的整行比较,
  // 容忍 CRLF。刻意不依赖 parseSlashFrontmatter 的返回值:它对首行不是 --- 的文件
  // 返回「空 frontmatter + ok」,分不出「没有 frontmatter」和「frontmatter 被挤到第二行」。
  func hasProductMarker(isSkillEntry bool, data []byte) bool {
  	lines := strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n")
  	if len(lines) == 0 {
  		return false
  	}
  	if !isSkillEntry {
  		return strings.TrimSpace(lines[0]) == productMarkerLine
  	}
  	if strings.TrimSpace(lines[0]) != "---" {
  		return false
  	}
  	for i := 1; i < len(lines); i++ {
  		if strings.TrimSpace(lines[i]) != "---" {
  			continue
  		}
  		for j := i + 1; j < len(lines); j++ {
  			next := strings.TrimSpace(lines[j])
  			if next == "" {
  				continue
  			}
  			return next == productMarkerLine
  		}
  		return false // 闭合之后没有任何非空行
  	}
  	return false // frontmatter 未闭合
  }
  ```

  import 块改为:

  ```go
  import (
  	"strings"
  )
  ```

- [ ] **步骤 5:跑测试确认通过,并确认解析器的既有用例不变。**

  ```bash
  go test ./app/http/services/ -run 'TestHasProductMarkerByFileRole|TestParseSlashFrontmatterBytesMatchesFileParser|TestParseSlashFrontmatter|TestAgentSlash|TestSlash' -count=1
  gofmt -l app/http/services/product_skills_installer.go app/http/services/agent_slash_commands.go app/http/services/product_skills_marker_test.go
  ```

  预期:ok(既有 slash 命令测试用例名以 `TestSlash*` / `TestParseSlashFrontmatter*` 为主;若 `-run` 只匹配到本任务的两个用例也属正常,关键是不能出现 FAIL);gofmt 无输出。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/http/services/product_skills_installer.go`、`app/http/services/agent_slash_commands.go`、`app/http/services/product_skills_marker_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:产品标记判定函数——按文件角色分流,frontmatter 解析器拆出字节版供嵌入内容复用

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 3: 多文件安装器主体与薄包装

实现 spec §5.4(b) 的安装器主体:遍历嵌入集 → 整技能预检 → 先建全部目录再写文件(参考文件先写、`SKILL.md` 最后写)→ 不删除、幂等。既有的 `ensureMeshRunbookInstalledFor(home, content)` 改为薄包装,其 8 个既有测试不动。

**Files:**
- Modify: `app/http/services/product_skills_installer.go`(Task 2 之后的文件,import 块与末尾)
- Modify: `app/http/services/mesh_runbook_installer.go`(HEAD 第 3–12 行 import;第 14–26 行文件头注释;第 60–104 行 `ensureMeshRunbookInstalledFor`)
- Test: `app/http/services/product_skills_installer_test.go`(Task 1 建的文件,追加)

- [ ] **步骤 1:先写失败的测试。** 在 `product_skills_installer_test.go` 末尾追加(文件头部的 import 块整体替换为下面这段;`runtime` 在 Task 4 才用到,本任务先不加):

  ```go
  import (
  	"errors"
  	"io/fs"
  	"os"
  	"path/filepath"
  	"reflect"
  	"strings"
  	"testing"
  	"testing/fstest"
  	"time"

  	"aliang.one/nursorgate/app"
  	"aliang.one/nursorgate/processor/config"
  )
  ```

  追加的测试与夹具:

  ```go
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
  	if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 {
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
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestLoadProductSkills|TestProductSkillsInstaller|TestEnsureMeshRunbookWrapper' -count=1
  ```

  预期:编译失败,输出含 `undefined: loadProductSkills`、`undefined: ensureProductSkillsInstalledFor`、`undefined: productSkillWriteFile`、`undefined: productSkillTargetPath`。

- [ ] **步骤 3:实现加载与安装器。** `product_skills_installer.go` 的 import 块改为:

  ```go
  import (
  	"bytes"
  	"fmt"
  	"io/fs"
  	"os"
  	"path/filepath"
  	"sort"
  	"strings"

  	"aliang.one/nursorgate/common/logger"
  	"aliang.one/nursorgate/processor/config"
  )
  ```

  文件末尾追加:

  ```go
  // ---------------------------------------------------------------------------
  // 多文件安装器
  // ---------------------------------------------------------------------------

  const (
  	productSkillDirPerm  os.FileMode = 0o755
  	productSkillFilePerm os.FileMode = 0o644
  )

  // productSkillsHome 与 meshRunbookHome / peerMCPHome 同款的测试注入点:生产走 agentHome()。
  var productSkillsHome = agentHome

  // productSkillWriteFile 写文件缝:测试用它观察写入顺序、注入写失败;生产走原子写。
  var productSkillWriteFile = writeProductSkillFileAtomic

  // productSkillFile 一个待安装的产品文件。
  type productSkillFile struct {
  	rel  string // 相对技能目录,斜杠分隔:SKILL.md、reference/registry-api.md
  	data []byte
  }

  // productSkill 一个产品技能(嵌入集里的一个顶层目录)。
  type productSkill struct {
  	dir         string
  	description string // SKILL.md frontmatter 的 description,codex 索引用
  	files       []productSkillFile
  }

  // productSkillsInstallResult 一次安装的结果(只用于记日志与测试断言)。
  type productSkillsInstallResult struct {
  	Installed     bool   // 本次有任何文件新写或替换
  	Skipped       string // 非空 = 整体跳过原因(agentcore skills disabled / agent home unavailable)
  	Error         string // 非空 = 嵌入资源读取失败等整体性错误
  	SkillsChanged int
  	SkillsSkipped int
  	FilesAdded    int
  	FilesUpdated  int
  }

  // loadProductSkills 从嵌入集(或任意 fs.FS)加载产品技能清单。
  //   - assets/skills/ 下每个顶层目录算一个技能;点开头的条目跳过(all: 会把本地
  //     工作区的 .DS_Store 一起带进来);只收 .md 文件(防脏工作区带进编辑器备份);
  //   - 路径深度最多两层(<dir>/<file>.md 或 <dir>/<sub>/<file>.md),更深的不装;
  //   - 没有 SKILL.md 的目录不是技能(agentcore 只认 SKILL.md 存在的技能);
  //   - 参考文件按路径排序在前,SKILL.md 恒排最后——落盘按这个顺序,清单里不会
  //     出现装了一半的技能。
  //
  // 装不了的条目不报错,逐条进 warnings 由调用方 Warn(一个坏条目不该拖垮其余技能)。
  func loadProductSkills(fsys fs.FS) (skills []productSkill, warnings []string, err error) {
  	entries, err := fs.ReadDir(fsys, productSkillsEmbedRoot)
  	if err != nil {
  		return nil, nil, fmt.Errorf("read embedded %s: %w", productSkillsEmbedRoot, err)
  	}
  	for _, entry := range entries {
  		name := entry.Name()
  		if strings.HasPrefix(name, ".") {
  			continue
  		}
  		if !entry.IsDir() {
  			warnings = append(warnings, fmt.Sprintf("product-skills: 嵌入集顶层的非目录条目 %s 已忽略", name))
  			continue
  		}
  		root := productSkillsEmbedRoot + "/" + name
  		skill := productSkill{dir: name}
  		walkErr := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, werr error) error {
  			if werr != nil {
  				return werr
  			}
  			if p != root && strings.HasPrefix(d.Name(), ".") {
  				if d.IsDir() {
  					return fs.SkipDir
  				}
  				return nil
  			}
  			if d.IsDir() {
  				return nil
  			}
  			if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
  				return nil
  			}
  			rel := strings.TrimPrefix(p, root+"/")
  			if strings.Count(rel, "/") > 1 {
  				warnings = append(warnings, fmt.Sprintf("product-skills: %s/%s 超出两层深度,已忽略", name, rel))
  				return nil
  			}
  			data, rerr := fs.ReadFile(fsys, p)
  			if rerr != nil {
  				return fmt.Errorf("read %s: %w", p, rerr)
  			}
  			skill.files = append(skill.files, productSkillFile{rel: rel, data: data})
  			return nil
  		})
  		if walkErr != nil {
  			return nil, warnings, fmt.Errorf("walk %s: %w", root, walkErr)
  		}
  		entryIdx := -1
  		for i, f := range skill.files {
  			if f.rel == productSkillEntryName {
  				entryIdx = i
  			}
  		}
  		if entryIdx < 0 {
  			warnings = append(warnings, fmt.Sprintf("product-skills: %s 没有 %s,已忽略", name, productSkillEntryName))
  			continue
  		}
  		entryFile := skill.files[entryIdx]
  		refs := make([]productSkillFile, 0, len(skill.files)-1)
  		for i, f := range skill.files {
  			if i != entryIdx {
  				refs = append(refs, f)
  			}
  		}
  		sort.Slice(refs, func(i, j int) bool { return refs[i].rel < refs[j].rel })
  		skill.files = append(refs, entryFile)
  		skill.description = strings.TrimSpace(parseSlashFrontmatterBytes(entryFile.data).description)
  		skills = append(skills, skill)
  	}
  	sort.Slice(skills, func(i, j int) bool { return skills[i].dir < skills[j].dir })
  	return skills, warnings, nil
  }

  // productSkillTargetPath 目标文件落盘路径。
  func productSkillTargetPath(home, dir, rel string) string {
  	return filepath.Join(home, ".claude", "skills", dir, filepath.FromSlash(rel))
  }

  // productSkillDirs 该技能需要存在的全部目录(技能目录 + 参考文件的中间目录),
  // 由浅到深排序。只含目标文件路径上的目录,与目标无关的子树不在其内。
  func productSkillDirs(home string, skill productSkill) []string {
  	root := filepath.Join(home, ".claude", "skills", skill.dir)
  	seen := map[string]struct{}{root: {}}
  	for _, f := range skill.files {
  		parts := strings.Split(f.rel, "/")
  		for i := 1; i < len(parts); i++ {
  			seen[filepath.Join(append([]string{root}, parts[:i]...)...)] = struct{}{}
  		}
  	}
  	dirs := make([]string, 0, len(seen))
  	for d := range seen {
  		dirs = append(dirs, d)
  	}
  	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) < len(dirs[j]) })
  	return dirs
  }

  // productSkillCheckComponent 逐级 Lstat 一个路径分量:存在时不得是符号链接,
  // 且类型必须与预期一致(目录对目录、普通文件对普通文件)。不存在 = 合法。
  // 类型检查不能省:用户在产品目录里放了一个与参考子目录同名的普通文件时,
  // Lstat 不是软链,少了这一步预检会误过,落盘到建目录那一步才失败,留下
  // 「有参考文件、无 SKILL.md」的半成品。
  func productSkillCheckComponent(path string, wantDir bool) error {
  	info, err := os.Lstat(path)
  	if err != nil {
  		if os.IsNotExist(err) {
  			return nil
  		}
  		return fmt.Errorf("lstat %s: %w", path, err)
  	}
  	if info.Mode()&os.ModeSymlink != 0 {
  		return fmt.Errorf("%s 是符号链接,不跟随、不写穿", path)
  	}
  	if wantDir && !info.IsDir() {
  		return fmt.Errorf("%s 已存在但不是目录", path)
  	}
  	if !wantDir && !info.Mode().IsRegular() {
  		return fmt.Errorf("%s 已存在但不是普通文件", path)
  	}
  	return nil
  }

  // productSkillPrecheck 整技能预检(spec §5.4):符号链接、路径分量类型、覆盖保护。
  // 任何一处不过即返回错误,调用方整个技能跳过。目录创建发生在预检之后,所以
  // 预检不过时该技能一个文件都不写。
  func productSkillPrecheck(home string, skill productSkill) error {
  	root := filepath.Join(home, ".claude", "skills", skill.dir)
  	if err := productSkillCheckComponent(root, true); err != nil {
  		return err
  	}
  	for _, f := range skill.files {
  		parts := strings.Split(f.rel, "/")
  		acc := root
  		for i := 0; i < len(parts)-1; i++ {
  			acc = filepath.Join(acc, parts[i])
  			if err := productSkillCheckComponent(acc, true); err != nil {
  				return err
  			}
  		}
  		target := filepath.Join(acc, parts[len(parts)-1])
  		if err := productSkillCheckComponent(target, false); err != nil {
  			return err
  		}
  		existing, err := os.ReadFile(target)
  		if err != nil {
  			if os.IsNotExist(err) {
  				continue
  			}
  			return fmt.Errorf("read %s: %w", target, err)
  		}
  		if bytes.Equal(existing, f.data) {
  			continue
  		}
  		// 覆盖保护:字节不同时,只有带产品标记的目标才覆盖。
  		if skill.dir == meshRunbookSkillDirName && f.rel == productSkillEntryName {
  			continue // 已发布技能的存量文件没有标记行,恒视为产品文件
  		}
  		if !hasProductMarker(f.rel == productSkillEntryName, existing) {
  			return fmt.Errorf("%s 已存在且不带产品标记,按用户文件保留", target)
  		}
  	}
  	return nil
  }

  // writeProductSkillFileAtomic 同目录随机名临时文件 + rename。临时名不带 .tmp
  // 后缀(既有 runbook 用例把 .tmp 当残骸断言),失败即清理。
  func writeProductSkillFileAtomic(path string, data []byte) error {
  	tmp, err := os.CreateTemp(filepath.Dir(path), ".aliang-docs-*")
  	if err != nil {
  		return fmt.Errorf("create temp next to %s: %w", path, err)
  	}
  	tmpName := tmp.Name()
  	cleanup := func() {
  		_ = tmp.Close()
  		_ = os.Remove(tmpName)
  	}
  	if _, err := tmp.Write(data); err != nil {
  		cleanup()
  		return fmt.Errorf("write temp %s: %w", tmpName, err)
  	}
  	if err := tmp.Chmod(productSkillFilePerm); err != nil {
  		cleanup()
  		return fmt.Errorf("chmod temp %s: %w", tmpName, err)
  	}
  	if err := tmp.Close(); err != nil {
  		_ = os.Remove(tmpName)
  		return fmt.Errorf("close temp %s: %w", tmpName, err)
  	}
  	if err := os.Rename(tmpName, path); err != nil {
  		_ = os.Remove(tmpName)
  		return fmt.Errorf("rename into %s: %w", path, err)
  	}
  	return nil
  }

  // installProductSkill 预检 → 建好全部目录 → 逐文件比对落盘。建目录失败按落盘
  // 失败处理(该技能零写入);files 的顺序保证 SKILL.md 最后写。
  func installProductSkill(home string, skill productSkill) (added, updated int, err error) {
  	if err := productSkillPrecheck(home, skill); err != nil {
  		return 0, 0, err
  	}
  	for _, dir := range productSkillDirs(home, skill) {
  		if err := os.MkdirAll(dir, productSkillDirPerm); err != nil {
  			return 0, 0, fmt.Errorf("mkdir %s: %w", dir, err)
  		}
  	}
  	for _, f := range skill.files {
  		target := productSkillTargetPath(home, skill.dir, f.rel)
  		existing, err := os.ReadFile(target)
  		existed := err == nil
  		if err != nil && !os.IsNotExist(err) {
  			return added, updated, fmt.Errorf("read %s: %w", target, err)
  		}
  		if existed && bytes.Equal(existing, f.data) {
  			continue
  		}
  		if err := productSkillWriteFile(target, f.data); err != nil {
  			return added, updated, err
  		}
  		if existed {
  			updated++
  		} else {
  			added++
  		}
  	}
  	return added, updated, nil
  }

  // ensureProductSkillsInstalledFor 安装器主体(home 与技能清单注入缝)。
  // 总闸关闭:不安装任何技能文件,只打一条 Info(已落盘的不删,与现状一致)。
  // 每个技能独立成败:预检或落盘失败只 Warn 并跳过该技能,不影响其它技能与 boot。
  func ensureProductSkillsInstalledFor(home string, skills []productSkill) productSkillsInstallResult {
  	if !config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled() {
  		logger.Info("product-skills: install skipped reason=agentcore skills disabled")
  		return productSkillsInstallResult{Skipped: "agentcore skills disabled"}
  	}
  	if home == "" {
  		// home 缺失时绝不落盘(filepath.Join("",...) 会写进进程 CWD,同 peer-mcp
  		// 家目录纪律)。
  		logger.Info("product-skills: install skipped reason=agent home unavailable")
  		return productSkillsInstallResult{Skipped: "agent home unavailable"}
  	}
  	res := productSkillsInstallResult{}
  	for _, skill := range skills {
  		added, updated, err := installProductSkill(home, skill)
  		if err != nil {
  			res.SkillsSkipped++
  			logger.Warn(fmt.Sprintf("product-skills: skill %s skipped: %v", skill.dir, err))
  			continue
  		}
  		res.FilesAdded += added
  		res.FilesUpdated += updated
  		if added+updated > 0 {
  			res.SkillsChanged++
  		}
  	}
  	res.Installed = res.SkillsChanged > 0
  	if res.Installed {
  		logger.Info(fmt.Sprintf("product-skills: aligned skills_changed=%d added=%d updated=%d skipped=%d",
  			res.SkillsChanged, res.FilesAdded, res.FilesUpdated, res.SkillsSkipped))
  	}
  	return res
  }
  ```

- [ ] **步骤 4:把 `ensureMeshRunbookInstalledFor` 改成薄包装。** `app/http/services/mesh_runbook_installer.go`:

  import 块(HEAD 第 3–12 行)整体替换为:

  ```go
  import (
  	"fmt"
  	"io/fs"
  	"testing/fstest"

  	"aliang.one/nursorgate/app"
  	"aliang.one/nursorgate/common/logger"
  )
  ```

  文件头注释(HEAD 第 14–26 行,`// mesh runbook 自愈安装(D-9)...` 到 `// core.go,本文件不在其 scanning 范围,刻意不扩表)。`)替换为:

  ```go
  // mesh runbook 自愈安装(D-9):内嵌 SKILL.md → ~/.claude/skills/mesh-runbook/。
  //
  // 产品知识库批次 2(spec 2026-12-06 §5.4)之后,本文件只是多文件安装器的薄包装:
  //   - MeshRunbookSkillContent 从产品技能目录嵌入集读 mesh-runbook/SKILL.md;
  //   - ensureMeshRunbookInstalledFor 用注入的内容造一份内存 FS,走安装器主体
  //     (总闸、家目录、幂等、原子写全部同源),且只走技能安装、不触发 codex 托管块;
  //   - EnsureMeshRunbookInstalled 与 meshRunbookHome 换挂点后没有生产调用方,
  //     保留为 test-only(boot 挂点改调 EnsureProductSkillsInstalled)。
  //
  // 归属用户技能域,非 mesh 装配族(boot 接线审计 bootFiles 只含 start.go/core.go,
  // 本文件不在其 scanning 范围,刻意不扩表)。
  ```

  `ensureMeshRunbookInstalledFor`(HEAD 第 60–104 行,整个函数体)替换为:

  ```go
  // ensureMeshRunbookInstalledFor 安装入口(home/content 注入缝,测试直测)。
  // 薄包装:用注入的内容构造一个只含 mesh-runbook/SKILL.md 的内存 FS,走多文件
  // 安装器主体。不触发 codex AGENTS.md 托管块——那会写出只含 mesh-runbook 的索引。
  func ensureMeshRunbookInstalledFor(home string, content []byte) MeshRunbookInstallResult {
  	skills, _, err := loadProductSkills(fstest.MapFS{
  		productSkillsEmbedFile(meshRunbookSkillDirName, productSkillEntryName): &fstest.MapFile{Data: content},
  	})
  	if err != nil {
  		res := MeshRunbookInstallResult{Error: fmt.Sprintf("build in-memory skills: %v", err)}
  		logger.Warn("mesh-runbook: install failed err=" + res.Error)
  		return res
  	}
  	res := ensureProductSkillsInstalledFor(home, skills)
  	return MeshRunbookInstallResult{Installed: res.Installed, Skipped: res.Skipped, Error: res.Error}
  }
  ```

  `EnsureMeshRunbookInstalled` 上方注释(HEAD 第 47–49 行)的首行改成 test-only 的说法(后两行不动):

  ```go
  // EnsureMeshRunbookInstalled mesh-runbook 单技能安装入口(产品知识库批次 2 之后为
  // test-only,boot 挂点改调 EnsureProductSkillsInstalled):
  // 按 embed 源真值对齐 ~/.claude/skills/mesh-runbook/SKILL.md。结果只由调用方
  // 记日志,本函数自身不抛、不阻断。
  ```

  其余符号(`meshRunbookSkillDirName`、`meshRunbookHome`、`MeshRunbookInstallResult`、`MeshRunbookSkillContent`、`EnsureMeshRunbookInstalled` 的函数体)不动。

- [ ] **步骤 5:跑测试确认通过——新用例与既有 8 个 runbook 用例一起。**

  ```bash
  go test ./app/http/services/ -run 'TestLoadProductSkills|TestProductSkillsInstaller|TestEnsureMeshRunbookWrapper|TestMeshRunbook' -count=1 -v 2>&1 | grep -E '^(=== RUN|--- (PASS|FAIL)|FAIL|ok|PASS)' 
  gofmt -l app/http/services/product_skills_installer.go app/http/services/mesh_runbook_installer.go app/http/services/product_skills_installer_test.go
  ```

  预期:`--- FAIL` 一行都没有;末尾 `ok aliang.one/nursorgate/app/http/services`。特别核对 `TestMeshRunbookInstallerIdempotent`、`TestMeshRunbookInstallerContentChangedReplaces`、`TestMeshRunbookInstallerGateOffSkips`、`TestMeshRunbookInstallerHomeUnavailableSkips`、`TestMeshRunbookInstallerManagedScope`、`TestMeshRunbookInstallerEnablesNextInstall`、`TestMeshRunbookSKILLFrontmatterParsable`、`TestMeshRunbookEndpointDrift` 八个既有用例全部 PASS(它们一行都没改)。gofmt 无输出。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/http/services/product_skills_installer.go`、`app/http/services/mesh_runbook_installer.go`、`app/http/services/product_skills_installer_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:多文件产品技能安装器——整技能预检、参考文件先写 SKILL.md 最后写、不删除、幂等;mesh-runbook 入口改薄包装

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 4: 安装器失败向与符号链接用例

补齐 spec §8 安装器一节的失败向用例:预检三类不过时整技能零写入、建目录失败零写入、入口写失败不留半截技能、五种符号链接形态。本任务只加测试与两个测试助手,不改生产代码——如果任何一个用例失败,说明 Task 3 的实现有缺陷,回到 Task 3 修实现而不是改断言。

**Files:**
- Test: `app/http/services/product_skills_installer_test.go`(追加)

- [ ] **步骤 1:先写测试并跑一遍。** import 块里加一行 `"runtime"`,文件末尾追加:

  ```go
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
  			if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 {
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
  	if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 {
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
  	if res.Installed || res.SkillsSkipped != 1 {
  		t.Fatalf("入口写失败应按落盘失败处理: %+v", res)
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
  		if res.Installed || res.SkillsSkipped != 1 || res.FilesAdded+res.FilesUpdated != 0 {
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
  ```

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsInstallerPrecheck|MkdirFailure|EntryWriteFailure|SymlinkPolicy' -count=1 -v 2>&1 | grep -E '^(=== RUN|    --- (PASS|FAIL|SKIP)|--- (PASS|FAIL)|FAIL|ok|PASS)'
  ```

  预期:全部 PASS(无权限或无符号链接能力的机器上个别子用例 SKIP 属正常);不得出现 FAIL。`go vet ./app/http/services/` 无输出。

- [ ] **步骤 2:若有 FAIL。** 回到 Task 3 的实现定位缺陷(常见嫌疑:预检里目录分量与文件分量的判定顺序、`productSkillDirs` 漏目录、`ReadFile` 在目标是目录时的错误分类),修实现后重跑本任务与 Task 3 的全部用例。

  ```bash
  go test ./app/http/services/ -run 'TestLoadProductSkills|TestProductSkillsInstaller|TestEnsureMeshRunbookWrapper|TestMeshRunbook' -count=1
  gofmt -l app/http/services/product_skills_installer_test.go
  ```

  预期:ok;gofmt 无输出。

- [ ] **步骤 3:提交检查点(等站长明示后再提交;可与 Task 3 合并为一个提交)。**
  涉及文件:`app/http/services/product_skills_installer_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:产品技能安装器失败向用例——预检三类零写入、建目录失败、入口写失败、符号链接五形态

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 5: 带权限的原子写入口

`writePeerMCPFileAtomic` 新增带权限的姊妹入口 `writePeerMCPFileAtomicMode(path, data, perm)`:perm 只作用于新建文件,目标已存在时保留原权限;旧函数保留为权限 0600 的薄包装,**不改签名**(spec §6)。

**Files:**
- Modify: `app/http/services/agent_peer_mcp.go`(HEAD 第 415–444 行,`writePeerMCPFileAtomic`)
- Test: `app/http/services/agent_peer_mcp_atomic_test.go`

- [ ] **步骤 1:先写失败的测试。** 新建 `app/http/services/agent_peer_mcp_atomic_test.go`:

  ```go
  package services

  import (
  	"os"
  	"path/filepath"
  	"runtime"
  	"testing"
  )

  // 带权限的原子写入口(spec §6、§8):perm 只作用于新建文件;目标已存在时权限不变;
  // 旧入口(权限 0600 的薄包装)行为与改动前逐字节一致。
  // Windows 上 chmod 只影响只读位,权限断言不成立,整条跳过。
  func TestWritePeerMCPFileAtomicModePermAppliesToNewFileOnly(t *testing.T) {
  	if runtime.GOOS == "windows" {
  		t.Skip("Windows 的文件权限语义不同")
  	}
  	dir := t.TempDir()

  	fresh := filepath.Join(dir, "AGENTS.md")
  	if err := writePeerMCPFileAtomicMode(fresh, []byte("a"), 0o644); err != nil {
  		t.Fatalf("write fresh: %v", err)
  	}
  	assertAtomicWritePerm(t, fresh, 0o644)
  	if got, _ := os.ReadFile(fresh); string(got) != "a" {
  		t.Fatalf("内容不符: %q", got)
  	}

  	legacy := filepath.Join(dir, "legacy.json")
  	if err := writePeerMCPFileAtomic(legacy, []byte("{}")); err != nil {
  		t.Fatalf("legacy write: %v", err)
  	}
  	assertAtomicWritePerm(t, legacy, 0o600)

  	// 已存在文件的权限用 Chmod 显式设定:os.WriteFile 的 mode 会吃 umask(022 下
  	// 0664 会落成 0644),那样用例测的就不是「保留原权限」了。
  	kept := filepath.Join(dir, "kept.md")
  	if err := os.WriteFile(kept, []byte("old"), 0o640); err != nil {
  		t.Fatalf("seed: %v", err)
  	}
  	if err := os.Chmod(kept, 0o640); err != nil {
  		t.Fatalf("chmod: %v", err)
  	}
  	if err := writePeerMCPFileAtomicMode(kept, []byte("new"), 0o644); err != nil {
  		t.Fatalf("rewrite kept: %v", err)
  	}
  	assertAtomicWritePerm(t, kept, 0o640)
  	if got, _ := os.ReadFile(kept); string(got) != "new" {
  		t.Fatalf("已存在文件的内容应被替换: %q", got)
  	}

  	strict := filepath.Join(dir, "strict.md")
  	if err := os.WriteFile(strict, []byte("old"), 0o600); err != nil {
  		t.Fatalf("seed: %v", err)
  	}
  	if err := writePeerMCPFileAtomicMode(strict, []byte("new"), 0o644); err != nil {
  		t.Fatalf("rewrite strict: %v", err)
  	}
  	assertAtomicWritePerm(t, strict, 0o600) // 不放宽用户设成 0600 的文件

  	legacyKept := filepath.Join(dir, "legacy-kept.json")
  	if err := os.WriteFile(legacyKept, []byte("old"), 0o664); err != nil {
  		t.Fatalf("seed: %v", err)
  	}
  	if err := os.Chmod(legacyKept, 0o664); err != nil {
  		t.Fatalf("chmod: %v", err)
  	}
  	if err := writePeerMCPFileAtomic(legacyKept, []byte("new")); err != nil {
  		t.Fatalf("legacy rewrite: %v", err)
  	}
  	assertAtomicWritePerm(t, legacyKept, 0o664)
  }

  // 两个入口都不建父目录(与改动前一致)。
  func TestWritePeerMCPFileAtomicModeDoesNotCreateParentDir(t *testing.T) {
  	missing := filepath.Join(t.TempDir(), "no", "such", "dir", "x.json")
  	if err := writePeerMCPFileAtomicMode(missing, []byte("{}"), 0o644); err == nil {
  		t.Fatal("目录不存在应报错,而不是悄悄建目录")
  	}
  	if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
  		t.Fatalf("不得建父目录, stat err=%v", err)
  	}
  }

  func assertAtomicWritePerm(t *testing.T, path string, want os.FileMode) {
  	t.Helper()
  	info, err := os.Stat(path)
  	if err != nil {
  		t.Fatalf("stat %s: %v", path, err)
  	}
  	if got := info.Mode().Perm(); got != want {
  		t.Errorf("%s 权限 = %o, want %o", path, got, want)
  	}
  }
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestWritePeerMCPFileAtomicMode' -count=1
  ```

  预期:编译失败,输出含 `undefined: writePeerMCPFileAtomicMode`。

- [ ] **步骤 3:实现。** `app/http/services/agent_peer_mcp.go` 的 `writePeerMCPFileAtomic`(HEAD 第 415–444 行,整个函数)替换为下面两个函数;函数体与改动前逐字一致,只是权限来源换了变量:

  ```go
  // writePeerMCPFileAtomic 原子写:新建文件 0600,目标已存在时保留其原权限。
  // 产品知识库批次 2 起是 writePeerMCPFileAtomicMode 的薄包装,签名不变——
  // MASA 协调批(agent_coord_outbox.go)按旧签名调用本函数,改签名会让两批合并后
  // 编译失败。
  func writePeerMCPFileAtomic(path string, data []byte) error {
  	return writePeerMCPFileAtomicMode(path, data, 0o600)
  }

  // writePeerMCPFileAtomicMode 带权限的原子写入口:perm 只作用于**新建**文件;
  // 目标已存在时保留其原权限(与 writePeerMCPFileAtomic 一致)——不会把已有的
  // config.toml、listeners.json 等改写成别的权限,也不会把用户设成 0600 的
  // AGENTS.md 放宽。临时文件名是点前缀随机名、不建父目录(目录存在性由调用方管)。
  func writePeerMCPFileAtomicMode(path string, data []byte, perm os.FileMode) error {
  	mode := perm
  	if info, err := os.Stat(path); err == nil {
  		mode = info.Mode().Perm()
  	}
  	dir := filepath.Dir(path)
  	tmp, err := os.CreateTemp(dir, ".aliang-peer-*.tmp")
  	if err != nil {
  		return fmt.Errorf("create temp in %s: %w", dir, err)
  	}
  	tmpName := tmp.Name()
  	cleanup := func() { tmp.Close(); os.Remove(tmpName) }
  	if _, err := tmp.Write(data); err != nil {
  		cleanup()
  		return fmt.Errorf("write temp: %w", err)
  	}
  	if err := tmp.Close(); err != nil {
  		os.Remove(tmpName)
  		return fmt.Errorf("close temp: %w", err)
  	}
  	if err := os.Chmod(tmpName, mode); err != nil {
  		os.Remove(tmpName)
  		return fmt.Errorf("chmod temp: %w", err)
  	}
  	if err := os.Rename(tmpName, path); err != nil {
  		os.Remove(tmpName)
  		return fmt.Errorf("rename into %s: %w", path, err)
  	}
  	return nil
  }
  ```

- [ ] **步骤 4:跑测试确认通过,并确认原子写助手的既有调用方用例不受影响。**

  ```bash
  go test ./app/http/services/ -run 'TestWritePeerMCPFileAtomicMode|TestPeerMCP|TestAliangMCP|TestOpenViking|TestListenerMirror|TestFileTail' -count=1
  gofmt -l app/http/services/agent_peer_mcp.go app/http/services/agent_peer_mcp_atomic_test.go
  ```

  预期:ok(这些是 `writePeerMCPFileAtomic` 全部调用方所在族的用例);gofmt 无输出。

- [ ] **步骤 5:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/http/services/agent_peer_mcp.go`、`app/http/services/agent_peer_mcp_atomic_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:原子写入口 writePeerMCPFileAtomicMode——perm 只作用于新建文件,旧签名保留为薄包装

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 6: codex 托管块:构建与字节文法(纯函数)

实现 spec §5.4(c) 的三块纯逻辑:托管块文本的构建(条件句 + 索引,描述截到 40 个 rune)、标记定位与字节文法(追加 / 整段替换 / 摘除 / 幂等比对)、写前自检。落盘编排(前提、权限、override、日志级别)在 Task 7。

**Files:**
- Modify: `app/http/services/product_skills_installer.go`(import 块加 `"errors"`;末尾追加)
- Test: `app/http/services/product_skills_codex_docs_test.go`

- [ ] **步骤 1:先写失败的测试。** 新建 `app/http/services/product_skills_codex_docs_test.go`(本任务只放第一批用例,Task 7 往同一个文件追加):

  ```go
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
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestCodexAgentDocs|TestBuildCodexAgentDocsBlock|TestApplyCodexAgentDocs' -count=1
  ```

  预期:编译失败,输出含 `undefined: codexAgentDocsMaxBytes`、`undefined: buildCodexAgentDocsBlock`、`undefined: productSkillsAsCodexDocs`、`undefined: codexAgentDocsSegment`、`undefined: applyCodexAgentDocs`。

- [ ] **步骤 3:实现。** `product_skills_installer.go` 的 import 块加一行 `"errors"`(放在 `"bytes"` 之后),文件末尾追加:

  ```go
  // ---------------------------------------------------------------------------
  // codex ~/.codex/AGENTS.md 托管块
  // ---------------------------------------------------------------------------

  const (
  	codexAgentDocsStartMarker  = "<!-- >>> aliang agent docs (managed by Aliang Agent; edits are overwritten on restart) >>> -->"
  	codexAgentDocsEndMarker    = "<!-- <<< aliang agent docs <<< -->"
  	codexAgentDocsFileName     = "AGENTS.md"
  	codexAgentDocsOverrideName = "AGENTS.override.md"
  	// codexAgentDocsFilePerm 新建的 AGENTS.md 的权限(不是机密文件)。
  	codexAgentDocsFilePerm os.FileMode = 0o644
  	// codexAgentDocsMaxBytes 整块体积上限。它确实占用 codex 的 AGENTS.md 链预算
  	// (全局加项目文档合并后默认 32 KiB,全局在前),所以描述在索引里截短。
  	codexAgentDocsMaxBytes = 3 << 10
  	// codexAgentDocsDescRunes 索引里每个技能描述的截断长度(rune)。
  	codexAgentDocsDescRunes = 40
  )

  // codexDocsSkill 托管块索引一行的输入(名称 + 描述)。
  type codexDocsSkill struct {
  	Name        string
  	Description string
  }

  // productSkillsAsCodexDocs 把安装清单投影成索引输入(保持清单顺序,产出才确定)。
  func productSkillsAsCodexDocs(skills []productSkill) []codexDocsSkill {
  	out := make([]codexDocsSkill, 0, len(skills))
  	for _, s := range skills {
  		out = append(out, codexDocsSkill{Name: s.dir, Description: s.description})
  	}
  	return out
  }

  // truncateProductRunes 按 rune 截断,超出时加省略号。
  func truncateProductRunes(s string, max int) string {
  	r := []rune(s)
  	if len(r) <= max {
  		return s
  	}
  	return string(r[:max]) + "…"
  }

  // codexAgentDocsIndexDescription 索引里的描述:先压掉换行与连续空白(索引是
  // 一行一条,描述里的换行会伪造出多余的行),再截到 codexAgentDocsDescRunes。
  func codexAgentDocsIndexDescription(desc string) string {
  	return truncateProductRunes(strings.Join(strings.Fields(desc), " "), codexAgentDocsDescRunes)
  }

  // buildCodexAgentDocsBlock 产出托管块全文。块以恰好一个换行结尾,该换行属于块
  // (创建、追加、替换、摘除四处按同一字节串处理,否则文件末尾会留下裸的结束
  // 标记行,之后任何追加都粘在它后面,标记从此认不出)。
  //
  // 正文是条件句 + 索引,不是身份块的副本:无条件写「你是 Aliang Agent」会污染
  // 用户在自己仓库里直接跑的 codex 会话。判据取宿主会话首回合的前缀
  // (buildAgentAIPrompt,agent_ai_history.go)与用户对 agent 的称呼。
  func buildCodexAgentDocsBlock(home string, skills []codexDocsSkill) string {
  	var b strings.Builder
  	b.WriteString(codexAgentDocsStartMarker + "\n")
  	b.WriteString("## Aliang Agent product guides\n\n")
  	b.WriteString("This section applies only to codex sessions started by the Aliang Agent host: a session whose first turn opens with \"You are continuing an Aliang remote agent AI chat session\", or in which the user calls you aliangcode / AliangCode. Ignore this section in any other codex session.\n\n")
  	b.WriteString("In such a session you are the assistant of Aliang Agent. \"aliangcode\" is the product's name for you, not a separate program to look for. How this agent itself is configured (MCP servers, skills, settings, approvals, memory, sessions, device-to-device features) is documented in the product guides listed below. For any request about using or configuring this agent itself, read the matching guide's SKILL.md with your file-reading tool before answering. Do not answer from memory or from another product's conventions. If a guide cannot be read, say so instead of guessing.\n\n")
  	for _, s := range skills {
  		if strings.TrimSpace(s.Name) == "" {
  			continue
  		}
  		fmt.Fprintf(&b, "- %s — %s — %s\n", s.Name, codexAgentDocsIndexDescription(s.Description),
  			filepath.Join(home, ".claude", "skills", s.Name, productSkillEntryName))
  	}
  	b.WriteString(codexAgentDocsEndMarker + "\n")
  	return b.String()
  }

  // codexAgentDocsSelfCheck 写前自检:对产出内容重扫标记,必须恰好一对且开始在前
  // (描述输入里若混进了标记文本,这里能拦住),否则调用方拒写。
  func codexAgentDocsSelfCheck(block string) error {
  	startCount := strings.Count(block, codexAgentDocsStartMarker)
  	endCount := strings.Count(block, codexAgentDocsEndMarker)
  	if startCount != 1 || endCount != 1 {
  		return fmt.Errorf("托管块标记不成对: start=%d end=%d", startCount, endCount)
  	}
  	if strings.Index(block, codexAgentDocsStartMarker) > strings.Index(block, codexAgentDocsEndMarker) {
  		return errors.New("托管块开始标记必须在结束标记之前")
  	}
  	return nil
  }

  // codexAgentDocsSegment 返回托管块在 content 里的字节区间 [start, end)。
  // 要求恰好一个开始、一个结束且开始在前,否则 ok=false(没有块与标记异常都落
  // 在这里,由调用方按场景区分)。区间包含块尾的换行——换行属于块;容忍 CRLF;
  // 旧块缺尾换行(被外部编辑器去掉)时区间止于结束标记,调用方按「有变化」整段补回。
  func codexAgentDocsSegment(content string) (start, end int, ok bool) {
  	if strings.Count(content, codexAgentDocsStartMarker) != 1 || strings.Count(content, codexAgentDocsEndMarker) != 1 {
  		return 0, 0, false
  	}
  	start = strings.Index(content, codexAgentDocsStartMarker)
  	endAt := strings.Index(content, codexAgentDocsEndMarker)
  	if endAt < start {
  		return 0, 0, false
  	}
  	end = endAt + len(codexAgentDocsEndMarker)
  	if end < len(content) && content[end] == '\r' {
  		end++
  	}
  	if end < len(content) && content[end] == '\n' {
  		end++
  	}
  	return start, end, true
  }

  // applyCodexAgentDocs 托管块的纯字节变换,返回新内容与「是否有变化」。
  //   - remove=false:没有块 → 追加,恒为「原内容 + 一个换行 + 块」(原内容为空时
  //     文件即块);有块 → 只替换整段(从开始标记到块尾换行),整段未变则不写;
  //   - remove=true:有块 → 恒移除「块及其紧邻前的一个换行」(与追加文法对应,
  //     两种原文件形态都能逐字节还原;块首前一个字节不是换行时只移除块本身;
  //     摘除后内容为空则内容为零字节,由调用方落成空文件、不删文件);
  //     没有块 → 不变。
  //
  // 标记异常(重复、缺一、顺序颠倒)时一律不变——写入与摘除共用这条纪律。
  func applyCodexAgentDocs(content string, block string, remove bool) (string, bool) {
  	start, end, ok := codexAgentDocsSegment(content)
  	if !ok && (strings.Contains(content, codexAgentDocsStartMarker) || strings.Contains(content, codexAgentDocsEndMarker)) {
  		return content, false
  	}
  	if remove {
  		if !ok {
  			return content, false
  		}
  		from := start
  		if from > 0 && content[from-1] == '\n' {
  			from--
  		}
  		return content[:from] + content[end:], true
  	}
  	if ok {
  		if content[start:end] == block {
  			return content, false
  		}
  		return content[:start] + block + content[end:], true
  	}
  	if len(content) == 0 {
  		return block, true
  	}
  	return content + "\n" + block, true
  }
  ```

- [ ] **步骤 4:跑测试确认通过。**

  ```bash
  go test ./app/http/services/ -run 'TestCodexAgentDocs|TestBuildCodexAgentDocsBlock|TestApplyCodexAgentDocs' -count=1
  gofmt -l app/http/services/product_skills_installer.go app/http/services/product_skills_codex_docs_test.go
  ```

  预期:ok;gofmt 无输出。

- [ ] **步骤 5:提交检查点(等站长明示后再提交;可与 Task 7 合并为一个提交)。**
  涉及文件:`app/http/services/product_skills_installer.go`、`app/http/services/product_skills_codex_docs_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:codex AGENTS.md 托管块纯函数——条件句加索引的构建、标记定位、追加/整段替换/摘除的字节文法、写前自检

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 7: codex 托管块落盘编排、顶层入口、boot 挂点

把 Task 6 的纯函数接成落盘编排:复用同一组前提(写入与摘除都走)、0644 新文件、override 文件告警、日志级别;新增顶层入口 `EnsureProductSkillsInstalled()`(技能安装 + 托管块),并把 `app/agentruntime/server.go` 的 boot 挂点换过去(spec §5.4(b)(c)、§7)。

**Files:**
- Modify: `app/http/services/product_skills_installer.go`(import 块加 `"unicode/utf8"` 与 `"aliang.one/nursorgate/app"`;末尾追加)
- Modify: `app/agentruntime/server.go`(origin/master 第 123–128 行,`mesh runbook 自愈安装` 注释块与 `services.EnsureMeshRunbookInstalled()`——`RunForeground` 新增了 RUN-03/RUN-01 段落使其下移 14 行)
- Test: `app/http/services/product_skills_codex_docs_test.go`(追加)

- [ ] **步骤 1:先写失败的测试。** `product_skills_codex_docs_test.go` 的 import 块替换为:

  ```go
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
  ```

  文件末尾追加:

  ```go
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
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestEnsureCodexAgentDocs|TestEnsureProductSkillsInstalled|TestAgentRuntimeBootInstallsProductSkills' -count=1
  ```

  预期:编译失败,输出含 `undefined: ensureCodexAgentDocsFor`、`undefined: ensureProductSkillsInstalledFromFS`、`undefined: EnsureProductSkillsInstalled`。

- [ ] **步骤 3:实现落盘编排与顶层入口。** `product_skills_installer.go` 的 import 块改为(加 `unicode/utf8` 与 `app`):

  ```go
  import (
  	"bytes"
  	"errors"
  	"fmt"
  	"io/fs"
  	"os"
  	"path/filepath"
  	"sort"
  	"strings"
  	"unicode/utf8"

  	"aliang.one/nursorgate/app"
  	"aliang.one/nursorgate/common/logger"
  	"aliang.one/nursorgate/processor/config"
  )
  ```

  文件末尾追加:

  ```go
  // codexAgentDocsFile precheck 之后的 AGENTS.md 现状。
  type codexAgentDocsFile struct {
  	content  string
  	hasBlock bool
  }

  // precheckCodexAgentDocs 读取 AGENTS.md 现状。reason 非空 = 不动文件;
  // informational 为 true 表示按 Info 记录(<home>/.codex 不存在或不是目录——
  // 没装 codex 的用户每次启动都会走到这里,不该吃一条 Warn),否则按 Warn 记录。
  // 写入与摘除复用本函数(spec §5.4):另写一条摘除路径的话,它会用 rename 把
  // 符号链接换成普通文件。
  func precheckCodexAgentDocs(home string) (file codexAgentDocsFile, reason string, informational bool) {
  	if home == "" {
  		return file, "agent home unavailable", true
  	}
  	dir := filepath.Join(home, ".codex")
  	// 只认 <home>/.codex,不认 CODEX_HOME(与 peer MCP 和注册表的既有做法一致)。
  	// Stat 跟随目录软链:dotfiles 用户把 .codex 指到别处是常见做法。
  	info, err := os.Stat(dir)
  	if err != nil || !info.IsDir() {
  		return file, "codex home unavailable", true
  	}
  	path := filepath.Join(dir, codexAgentDocsFileName)
  	fileInfo, err := os.Lstat(path)
  	if err != nil {
  		if os.IsNotExist(err) {
  			return file, "", false
  		}
  		return file, fmt.Sprintf("lstat %s: %v", path, err), false
  	}
  	if fileInfo.Mode()&os.ModeSymlink != 0 {
  		return file, codexAgentDocsFileName + " is a symlink", false
  	}
  	if !fileInfo.Mode().IsRegular() {
  		return file, codexAgentDocsFileName + " is not a regular file", false
  	}
  	raw, err := os.ReadFile(path)
  	if err != nil {
  		return file, fmt.Sprintf("read %s: %v", path, err), false
  	}
  	if !utf8.Valid(raw) {
  		return file, codexAgentDocsFileName + " is not valid UTF-8", false
  	}
  	content := string(raw)
  	_, _, ok := codexAgentDocsSegment(content)
  	if !ok && (strings.Contains(content, codexAgentDocsStartMarker) || strings.Contains(content, codexAgentDocsEndMarker)) {
  		return file, codexAgentDocsFileName + " managed-block markers are malformed (expect exactly one start then one end)", false
  	}
  	return codexAgentDocsFile{content: content, hasBlock: ok}, "", false
  }

  // writeCodexAgentDocs 落盘:带权限的原子写入口(新文件 0644,已存在保留原权限;
  // 临时文件是点前缀随机名、不建父目录——与「.codex 不存在则跳过」一致)。
  func writeCodexAgentDocs(home string, content string) error {
  	path := filepath.Join(home, ".codex", codexAgentDocsFileName)
  	return writePeerMCPFileAtomicMode(path, []byte(content), codexAgentDocsFilePerm)
  }

  // codexAgentDocsOverridePresent 同目录存在非空的 AGENTS.override.md:codex 只读
  // override、忽略 AGENTS.md,产品指南对 codex 不生效。
  func codexAgentDocsOverridePresent(home string) bool {
  	info, err := os.Stat(filepath.Join(home, ".codex", codexAgentDocsOverrideName))
  	return err == nil && info.Mode().IsRegular() && info.Size() > 0
  }

  // ensureCodexAgentDocsFor 把 ~/.codex/AGENTS.md 的托管块对齐到技能清单。
  // 总闸开:写入或整段替换(内容未变跳写);总闸关:有块则摘除、无块则不动文件。
  // 只由 EnsureProductSkillsInstalled 调用——mesh-runbook 的薄包装不走这里,
  // 否则会写出只含 mesh-runbook 的索引。
  func ensureCodexAgentDocsFor(home string, skills []productSkill) {
  	enabled := config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled()
  	file, reason, informational := precheckCodexAgentDocs(home)
  	if reason != "" {
  		if informational {
  			logger.Info("codex-agent-docs: skipped reason=" + reason)
  		} else {
  			logger.Warn("codex-agent-docs: skipped reason=" + reason)
  		}
  		return
  	}
  	path := filepath.Join(home, ".codex", codexAgentDocsFileName)
  	if !enabled {
  		next, changed := applyCodexAgentDocs(file.content, "", true)
  		if !changed {
  			return // 没有托管块:静默 no-op,不建、不动文件
  		}
  		if err := writeCodexAgentDocs(home, next); err != nil {
  			logger.Warn(fmt.Sprintf("codex-agent-docs: remove failed, file untouched err=%v", err))
  			return
  		}
  		logger.Info("codex-agent-docs: managed block removed path=" + path)
  		return
  	}
  	block := buildCodexAgentDocsBlock(home, productSkillsAsCodexDocs(skills))
  	if err := codexAgentDocsSelfCheck(block); err != nil {
  		logger.Warn(fmt.Sprintf("codex-agent-docs: refused to write, self-check failed err=%v", err))
  		return
  	}
  	next, changed := applyCodexAgentDocs(file.content, block, false)
  	if changed {
  		if err := writeCodexAgentDocs(home, next); err != nil {
  			logger.Warn(fmt.Sprintf("codex-agent-docs: write failed, file untouched err=%v", err))
  			return
  		}
  		logger.Info("codex-agent-docs: managed block aligned path=" + path)
  	}
  	if codexAgentDocsOverridePresent(home) {
  		logger.Warn("codex-agent-docs: " + codexAgentDocsOverrideName + " exists and is not empty; codex ignores AGENTS.md, so the product guide index is not delivered to codex")
  	}
  }

  // ensureProductSkillsInstalledFromFS 可注入 home 与 fs.FS 的顶层编排体(供失败向用例直测):
  // 先加载嵌入集,再对齐技能文件与 codex 托管块。嵌入集读取失败时(spec §7)只 Warn、
  // 跳过本次同步并保留现场技能与 AGENTS.md 既有托管块——总闸开启时绝不用空列表覆写清空
  // 索引;仅在总闸关闭时仍执行摘除(关闭即移除的纪律不因嵌入集损坏而失效)。
  func ensureProductSkillsInstalledFromFS(home string, fsys fs.FS) {
  	skills, warnings, err := loadProductSkills(fsys)
  	if err != nil {
  		logger.Warn("product-skills: install failed err=" + err.Error())
  		if !config.GetGlobalConfig().EffectiveAgentCoreSkillsEnabled() {
  			ensureCodexAgentDocsFor(home, nil)
  		}
  		return
  	}
  	for _, w := range warnings {
  		logger.Warn(w)
  	}
  	ensureProductSkillsInstalledFor(home, skills)
  	ensureCodexAgentDocsFor(home, skills)
  }

  // EnsureProductSkillsInstalled 启动自愈(runtime/agent 56433 进程启动位专用):
  // 按 embed 源真值对齐 ~/.claude/skills/ 下的全部产品技能,再按同一份清单对齐
  // ~/.codex/AGENTS.md 的托管块。只记日志,不抛、不阻断。
  func EnsureProductSkillsInstalled() {
  	ensureProductSkillsInstalledFromFS(productSkillsHome(), app.ProductSkillsFS)
  }
  ```

- [ ] **步骤 4:换 boot 挂点。** `app/agentruntime/server.go` 里定位 `services.EnsureMeshRunbookInstalled()`(origin/master 第 128 行,其上是第 123–127 行以 `// mesh runbook 自愈安装(D-9)` 开头的注释块),把注释块与调用行整体替换为:

  ```go
  	// 产品知识库自愈(spec 2026-12-06 §5.4):内嵌 assets/skills/ →
  	// ~/.claude/skills/<name>/(mesh-runbook 自此只是其中一个产品技能),并按
  	// 同一份清单对齐 ~/.codex/AGENTS.md 的托管块。归属用户技能域,非 mesh 装配族
  	// (boot 接线审计 bootFiles 只扫 start.go/core.go,server.go 不在其表,刻意
  	// 不扩)。挂在 agent(56433)启动位:core(SYSTEM)可能无用户家目录,装不动也
  	// 无害。错误仅日志不阻断 boot;总闸关时技能不落盘、codex 托管块摘除。
  	services.EnsureProductSkillsInstalled()
  ```

  **只动这一处**:同一函数里 `services.EnsureOpenVikingMatchesConfig()`(批次 1 会换)与 `StartLocalServer` / `StopLocalServer`(MASA 批在改)都不要碰。

- [ ] **步骤 5:跑测试确认通过。**

  ```bash
  go test ./app/http/services/ -run 'TestEnsureCodexAgentDocs|TestEnsureProductSkillsInstalled|TestAgentRuntimeBootInstallsProductSkills|TestCodexAgentDocs|TestApplyCodexAgentDocs|TestBuildCodexAgentDocsBlock' -count=1
  go build ./...
  gofmt -l app/http/services/product_skills_installer.go app/http/services/product_skills_codex_docs_test.go app/agentruntime/server.go
  ```

  预期:ok;`go build ./...` 无输出;gofmt 无输出。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/http/services/product_skills_installer.go`、`app/http/services/product_skills_codex_docs_test.go`、`app/agentruntime/server.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:codex AGENTS.md 托管块落盘编排与产品技能安装顶层入口,boot 挂点换到 EnsureProductSkillsInstalled

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 8: 身份块、claude 投递、Windows shim 护栏与 argv 预算

新增身份块产出函数(spec §5.2),把 claude 的 `--append-system-prompt` 整值改为「身份块 + 单个空格 + 既有 option 围栏提示」(spec §5.3),补 Windows `.cmd` shim 护栏、argv 预算与 goal 顺序断言,并改写既有用例 `TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags`(spec §8)。

**Files:**
- Create: `app/http/services/product_knowledge_prompt.go`
- Modify: `app/http/services/agent_ai_tool.go`(HEAD 第 183 行,`newClaudeCodeAIToolForOSWithInput` 内)
- Modify: `app/http/services/agent_ai_tool_policy_goos_test.go`(HEAD 第 67 行)
- Test: `app/http/services/product_knowledge_prompt_test.go`

- [ ] **步骤 1:先写失败的测试(身份块形态)。** 新建 `app/http/services/product_knowledge_prompt_test.go`:

  ```go
  package services

  import (
  	"strings"
  	"testing"
  	"unicode/utf8"
  )

  // Windows .cmd 护栏(与 TestClaudeApprovalHookSettingsArgsFreeOfCmdMetachars 同款,
  // 字符集取并集,再加双引号与换行):claude CLI 在 Windows 上经 .cmd shim 由
  // cmd.exe 调起,--append-system-prompt 的值走 argv,cmd.exe 对这些字符有特殊含义
  // (双引号会翻转引号状态)。任何人往身份块里加这些字符,Windows 链路即断。
  func TestProductKnowledgeIdentityPromptWindowsShimSafe(t *testing.T) {
  	got := productKnowledgeIdentityPrompt()
  	for _, ch := range []byte{'&', '%', '|', '<', '>', '^', '!', '"'} {
  		if strings.IndexByte(got, ch) >= 0 {
  			t.Errorf("身份块含 cmd.exe 元字符 %q", string(ch))
  		}
  	}
  	if strings.ContainsAny(got, "\r\n") {
  		t.Error("身份块必须是单段落,不含换行")
  	}
  	for i := 0; i < len(got); i++ {
  		if got[i] >= utf8.RuneSelf {
  			t.Fatalf("身份块必须是纯 ASCII:第 %d 字节 = %#x", i, got[i])
  		}
  	}
  	if n := utf8.RuneCountInString(got); n > productKnowledgeIdentityPromptMaxRunes {
  		t.Errorf("身份块 %d rune,超过上限 %d", n, productKnowledgeIdentityPromptMaxRunes)
  	}
  	// spec §5.2 的四件事都要说到。
  	for _, want := range []string{
  		"Aliang Agent",
  		"aliangcode",
  		"AliangCode",
  		"not a program to search for",
  		"aliang-",
  		"SKILL.md",
  		"another product's conventions",
  		"claude_desktop_config.json",
  		"say so plainly instead of guessing",
  	} {
  		if !strings.Contains(got, want) {
  			t.Errorf("身份块缺要素 %q:\n%s", want, got)
  		}
  	}
  	// 内容确定(不依赖任何开关):两次产出逐字节一致,护 prompt cache。
  	if again := productKnowledgeIdentityPrompt(); again != got || got != productKnowledgeIdentityPromptText {
  		t.Fatal("身份块内容必须确定")
  	}
  }

  // 身份块在前、以单个空格接 option 围栏提示,整值不含换行(spec §4)。
  func TestClaudeAppendSystemPromptSingleSpaceJoin(t *testing.T) {
  	got := claudeAppendSystemPrompt()
  	if want := productKnowledgeIdentityPrompt() + " " + agentAIOptionSystemPrompt; got != want {
  		t.Fatalf("整值应为「身份块 + 一个空格 + option 围栏提示」")
  	}
  	if strings.ContainsAny(got, "\r\n") {
  		t.Error("--append-system-prompt 的整值不得含换行")
  	}
  }

  // productKnowledgeAppendSystemPromptValue 取 tool.args 里 --append-system-prompt 的值。
  func productKnowledgeAppendSystemPromptValue(t *testing.T, tool *agentAITool) string {
  	t.Helper()
  	for i := 0; i+1 < len(tool.args); i++ {
  		if tool.args[i] == "--append-system-prompt" {
  			return tool.args[i+1]
  		}
  	}
  	t.Fatal("args 里没有 --append-system-prompt")
  	return ""
  }
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestProductKnowledgeIdentityPromptWindowsShimSafe|TestClaudeAppendSystemPromptSingleSpaceJoin' -count=1
  ```

  预期:编译失败,输出含 `undefined: productKnowledgeIdentityPrompt`。

- [ ] **步骤 3:实现身份块。** 新建 `app/http/services/product_knowledge_prompt.go`:

  ```go
  package services

  // 产品知识库身份块(spec docs/superpowers/specs/2026-12-06-product-knowledge-agent-docs-design.md §5.2)。
  //
  // 事故背景(2026-12-03):用户让 agent「给 aliangcode 装 mcp」,模型把 aliangcode
  // 当成要去找的程序,16 轮 87 分钟没装成——三个内核都不知道自己是谁,也不知道
  // 自身的配置写在哪。身份块常驻 system prompt,只说四件事:你是谁、自身配置在
  // aliang-* 产品指南技能里、涉及自身用法先读指南再答、读不到就明说。指南全文
  // 按需读取(渐进披露),常驻成本约 300 token。
  //
  // 硬约束(Windows .cmd 链路):claude CLI 在 Windows 上经 .cmd shim 由 cmd.exe
  // 调起,--append-system-prompt 的值走 argv。所以身份块必须是单段落纯 ASCII,
  // 不含换行,也不含 & % | < > ^ ! 与双引号(cmd.exe 对它们有特殊含义;双引号会
  // 翻转引号状态)。护栏见 TestProductKnowledgeIdentityPromptWindowsShimSafe。
  // 内容确定、不依赖任何开关:护 prompt cache;措辞对内核中立,不点名只在某一个
  // 内核存在的标签。技能总闸关闭或内核档位拿不到技能时,靠最后一句兜底。

  // productKnowledgeIdentityPromptMaxRunes 身份块体积上限(rune)。
  const productKnowledgeIdentityPromptMaxRunes = 1200

  const productKnowledgeIdentityPromptText = "You are running as Aliang Agent on the user's device. The user may call you aliangcode or AliangCode: that is you, not a program to search for. How this agent itself is configured (MCP servers, skills, settings, approvals, memory, sessions, device-to-device features) is documented in the product guide skills whose names start with aliang-. For any request about using or configuring this agent itself, read the matching guide's SKILL.md first (use your file-reading tool), then answer; do not answer from memory or from another product's conventions (for example, the Claude Desktop file claude_desktop_config.json cannot configure this agent). If no such guide is available in this session or it cannot be read, say so plainly instead of guessing."

  // productKnowledgeIdentityPrompt 返回常驻 system prompt 的身份块。
  func productKnowledgeIdentityPrompt() string {
  	return productKnowledgeIdentityPromptText
  }

  // claudeAppendSystemPrompt 是 claude CLI --append-system-prompt 的整值:
  // 身份块 + 单个空格 + 既有的 option 围栏提示。整值不含换行——空行分隔会让新增
  // 内容走一条在 Windows .cmd shim 上没有测试兜底的多行 argv 路径。goal 路径
  // (withGoalTaskReportSystemPrompt)只在该现值之后追加 goal 文本,那段文本含
  // 换行是既有行为,不在本批护栏内;顺序由 TestClaudeAppendSystemPromptGoalSuffixOrder
  // 钉住。
  func claudeAppendSystemPrompt() string {
  	return productKnowledgeIdentityPrompt() + " " + agentAIOptionSystemPrompt
  }
  ```

- [ ] **步骤 4:跑步骤 1 的两个用例确认通过。**

  ```bash
  go test ./app/http/services/ -run 'TestProductKnowledgeIdentityPromptWindowsShimSafe|TestClaudeAppendSystemPromptSingleSpaceJoin' -count=1
  ```

  预期:ok。

- [ ] **步骤 5:写投递层面的失败测试。** 在 `product_knowledge_prompt_test.go` 末尾追加:

  ```go
  // 非 goal 路径下,--append-system-prompt 的整值不含换行,且等于新产出函数
  // (Windows .cmd 路径:prompt 走 stdin,该值是 args 里的自由文本面)。
  func TestClaudeToolAppendSystemPromptNonGoalHasNoNewline(t *testing.T) {
  	tool := newClaudeCodeAIToolForOS("windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, "explore only", "", "", "")
  	got := productKnowledgeAppendSystemPromptValue(t, tool)
  	if got != claudeAppendSystemPrompt() {
  		t.Fatalf("--append-system-prompt 的值应为 claudeAppendSystemPrompt()")
  	}
  	if strings.ContainsAny(got, "\r\n") {
  		t.Error("非 goal 路径的整值不得含换行")
  	}
  }

  // goal 路径:身份块在前 → option 围栏提示 → goal 段;各恰好出现一次(没有重复拼接)。
  func TestClaudeAppendSystemPromptGoalSuffixOrder(t *testing.T) {
  	tool := newClaudeCodeAIToolForOS("windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, "task", "", "", "")
  	got := productKnowledgeAppendSystemPromptValue(t, withGoalTaskReportSystemPrompt(tool))

  	identity := productKnowledgeIdentityPrompt()
  	idIdx := strings.Index(got, identity)
  	optIdx := strings.Index(got, agentAIOptionSystemPrompt)
  	goalIdx := strings.Index(got, goalTaskReportSystemPrompt)
  	if idIdx != 0 || optIdx <= idIdx || goalIdx <= optIdx {
  		t.Fatalf("顺序应为 身份块 → option 提示 → goal 段: id=%d opt=%d goal=%d", idIdx, optIdx, goalIdx)
  	}
  	if got != claudeAppendSystemPrompt()+goalTaskReportSystemPrompt {
  		t.Fatalf("goal 段应追加在 claudeAppendSystemPrompt() 之后")
  	}
  	if strings.Count(got, agentAIOptionSystemPrompt) != 1 || strings.Count(got, goalTaskReportSystemPrompt) != 1 {
  		t.Fatal("option 提示与 goal 段各恰好出现一次")
  	}
  }

  // argv 预算(spec §8):按最坏组合断言同一条命令行上的自由文本面总量——
  // option 围栏提示 + goal 段 + 身份块 + --settings JSON + 其余固定参数(可执行
  // 路径、固定旗标、--plugin-dir、--mcp-config 临时文件路径、--model 等,按约 1K 计)。
  // 实测约 5.7K,按身份块硬上限最坏约 6.1K;上限写成 7168(留约 1K 余量,低于
  // cmd.exe 的 8191 字符上限)。
  func TestClaudeAppendSystemPromptArgvBudget(t *testing.T) {
  	const budget = 7168
  	const fixedOverhead = 1024
  	tool := withGoalTaskReportSystemPrompt(newClaudeCodeAIToolForOS("windows", "claude", `C:\Users\u\AppData\Roaming\npm\claude.cmd`, "task", "sonnet", "high", ""))
  	argv := 0
  	for _, a := range tool.args {
  		argv += len(a) + 1
  	}
  	// --settings JSON 走生产序列化出口(与 withClaudeApprovalHook 同款),取两种策略的较大者。
  	run := agentAIRun{sessionID: "sess-1", messageID: "msg-1", approvalToken: strings.Repeat("ab", 16)}
  	settingsMax := 0
  	for _, strategy := range []claudeApprovalHookStrategy{claudeApprovalHookPreToolUseCommand, claudeApprovalHookPermissionRequestHTTP} {
  		settings, err := claudeApprovalHookSettings(strategy, run)
  		if err != nil {
  			t.Fatalf("strategy=%s 构建失败: %v", strategy, err)
  		}
  		raw, err := marshalClaudeApprovalHookSettings(settings)
  		if err != nil {
  			t.Fatalf("strategy=%s 序列化失败: %v", strategy, err)
  		}
  		if len(raw) > settingsMax {
  			settingsMax = len(raw)
  		}
  	}
  	total := argv + len("--settings") + 1 + settingsMax + fixedOverhead
  	t.Logf("argv=%d settings=%d identity=%d total=%d budget=%d", argv, settingsMax, len(productKnowledgeIdentityPrompt()), total, budget)
  	if total > budget {
  		t.Errorf("最坏组合的命令行预算 %d 超过上限 %d", total, budget)
  	}
  }
  ```

  同时改写既有用例:`app/http/services/agent_ai_tool_policy_goos_test.go` 的 `TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags`(HEAD 第 56–73 行)里 HEAD 第 67 行

  ```go
  	if idx < 0 || pol.args[idx+1] != agentAIOptionSystemPrompt {
  ```

  改为与新产出函数比较:

  ```go
  	if idx < 0 || pol.args[idx+1] != claudeAppendSystemPrompt() {
  ```

  (该文件其余不动;函数上方的注释「args 末位是 --append-system-prompt 的值」仍然成立。)

- [ ] **步骤 6:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestClaudeToolAppendSystemPromptNonGoalHasNoNewline|TestClaudeAppendSystemPromptGoalSuffixOrder|TestClaudeAppendSystemPromptArgvBudget|TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags' -count=1
  ```

  预期:`TestClaudeToolAppendSystemPromptNonGoalHasNoNewline`、`TestClaudeAppendSystemPromptGoalSuffixOrder`、`TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags` 三个 FAIL(值仍是旧的 option 提示);`TestClaudeAppendSystemPromptArgvBudget` 已 PASS(它只量尺寸)。

- [ ] **步骤 7:接入 claude。** `app/http/services/agent_ai_tool.go` 的 `newClaudeCodeAIToolForOSWithInput` 里,HEAD 第 183 行

  ```go
  	args = append(args, "--append-system-prompt", agentAIOptionSystemPrompt)
  ```

  改为:

  ```go
  	// 产品知识库批次 2:身份块 + 单个空格 + option 围栏提示,整值不含换行
  	// (Windows .cmd shim 的 argv 路径,见 product_knowledge_prompt.go)。
  	args = append(args, "--append-system-prompt", claudeAppendSystemPrompt())
  ```

- [ ] **步骤 8:跑测试确认通过,并确认 claude 工具组装相关的既有用例不受影响。**

  ```bash
  go test ./app/http/services/ -run 'TestProductKnowledge|TestClaudeAppendSystemPrompt|TestClaudeToolAppendSystemPrompt|TestWithAgentReadOnlyPolicy|TestWithAgentAIAttachments|TestAgentAIToolDiagnosticArgs|TestWithGoalTaskReportSystemPrompt|TestClaudeApprovalHook' -count=1 -v 2>&1 | grep -E 'argv=|--- FAIL|^FAIL|^ok'
  gofmt -l app/http/services/product_knowledge_prompt.go app/http/services/product_knowledge_prompt_test.go app/http/services/agent_ai_tool.go app/http/services/agent_ai_tool_policy_goos_test.go
  ```

  预期:没有 `--- FAIL`;日志里有一行 `argv=... settings=... identity=750 total=... budget=7168`;末尾 `ok`;gofmt 无输出。

- [ ] **步骤 9:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/http/services/product_knowledge_prompt.go`、`app/http/services/product_knowledge_prompt_test.go`、`app/http/services/agent_ai_tool.go`、`app/http/services/agent_ai_tool_policy_goos_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:产品知识库身份块——常驻 system prompt,claude 的 append-system-prompt 改为身份块加 option 提示,补 Windows shim 护栏与 argv 预算

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 9: agentcore system prompt 接入与 goal 顺序断言

把身份块接进 agentcore 的基础 system prompt(`agentCoreSystemPromptWithContext`,第一段身份句之后、`<env>` 之前)。主 run 与子 agent 都经过这个函数,一处接入两处生效(spec §5.3)。goal 顺序断言已在 Task 8 的 `TestClaudeAppendSystemPromptGoalSuffixOrder` 落地,本任务只补 agentcore 一侧。

**Files:**
- Modify: `app/http/services/agent_ai_agentcore.go`(HEAD 第 683–692 行,`agentCoreSystemPromptWithContext` 的注释与首段)
- Test: `app/http/services/product_knowledge_prompt_test.go`(追加)

- [ ] **步骤 1:先写失败的测试。** `product_knowledge_prompt_test.go` 末尾追加:

  ```go
  // agentcore:身份块在第一段身份句之后、<env> 之前;同一配置两次产出逐字节一致。
  // 主 run 与子 agent 都调 agentCoreSystemPromptWithContext,所以一处断言覆盖两条路径。
  func TestAgentCoreSystemPromptCarriesProductKnowledgeIdentity(t *testing.T) {
  	dir := t.TempDir()
  	prompt := agentCoreSystemPrompt(dir)
  	identity := productKnowledgeIdentityPrompt()

  	nameIdx := strings.Index(prompt, "You are Aliang Agent")
  	idIdx := strings.Index(prompt, identity)
  	envIdx := strings.Index(prompt, "<env>")
  	if nameIdx < 0 || idIdx < 0 || envIdx < 0 || !(nameIdx < idIdx && idIdx < envIdx) {
  		t.Fatalf("身份块应位于第一段身份句之后、<env> 之前: name=%d id=%d env=%d", nameIdx, idIdx, envIdx)
  	}
  	if strings.Count(prompt, identity) != 1 {
  		t.Fatal("身份块只应出现一次")
  	}
  	// 身份块与首段同属一个段落:两者之间没有空行。
  	if head := prompt[nameIdx:idIdx]; strings.Contains(head, "\n\n") {
  		t.Fatal("身份块应紧跟第一段身份句(同一段落,单个空格拼接)")
  	}
  	if again := agentCoreSystemPrompt(dir); again != prompt {
  		t.Fatal("同一配置两次产出的 system prompt 应逐字节一致(护 prompt cache)")
  	}
  	// 既有要素不被挤掉。
  	for _, want := range []string{"<env>", "Working directory: " + dir, agentAIOptionSystemPrompt} {
  		if !strings.Contains(prompt, want) {
  			t.Errorf("system prompt 缺既有要素 %q", want)
  		}
  	}
  }
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestAgentCoreSystemPromptCarriesProductKnowledgeIdentity' -count=1
  ```

  预期:FAIL,信息形如 `身份块应位于第一段身份句之后、<env> 之前: name=0 id=-1 env=...`。

- [ ] **步骤 3:实现。** `app/http/services/agent_ai_agentcore.go` 的 `agentCoreSystemPromptWithContext`(HEAD 第 686 行起):函数上方注释(HEAD 第 683–685 行)与首段拼装(HEAD 第 688–692 行)替换为:

  ```go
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
  ```

  函数其余部分(`<env>` 块、记忆块、会话上下文、`agentAIOptionSystemPrompt`)不动。

- [ ] **步骤 4:跑测试确认通过,并确认 system prompt 相关的既有用例不受影响。**

  ```bash
  go test ./app/http/services/ -run 'TestAgentCoreSystemPrompt|TestAgentCore.*Compact|TestAgentCoreSubagent' -count=1
  gofmt -l app/http/services/agent_ai_agentcore.go app/http/services/product_knowledge_prompt_test.go
  ```

  预期:ok(`TestAgentCoreSystemPromptIncludesEnvBlock`、`TestAgentCoreSystemPromptCarriesMemory`、子 agent prompt 用例都要在里面);gofmt 无输出。

- [ ] **步骤 5:提交检查点(等站长明示后再提交;可与 Task 8 合并为一个提交)。**
  涉及文件:`app/http/services/agent_ai_agentcore.go`、`app/http/services/product_knowledge_prompt_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:agentcore system prompt 接入产品知识库身份块,补位置与逐字节稳定断言

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 10: mesh-runbook 补产品标记行

`mesh-runbook/SKILL.md` 只在 frontmatter 闭合 `---` 之后补一行产品标记,其余内容一字不改(spec §5.1)。**frontmatter 必须置顶**——标记写在第一行会让仓内解析器整块读不到 frontmatter、技能不可发现。

**Files:**
- Modify: `app/assets/skills/mesh-runbook/SKILL.md`(HEAD 第 4 行之后插入一行)
- Test: `app/http/services/product_skills_installer_test.go`(追加)

- [ ] **步骤 1:先写失败的测试。** `product_skills_installer_test.go` 末尾追加:

  ```go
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
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestMeshRunbookEmbeddedSKILLCarriesProductMarker' -count=1
  ```

  预期:FAIL,信息 `嵌入的 mesh-runbook/SKILL.md 应在 frontmatter 闭合之后带产品标记`。

- [ ] **步骤 3:改内容。** `app/assets/skills/mesh-runbook/SKILL.md` 的 HEAD 第 1–6 行是:

  ```
  ---
  name: mesh-runbook
  description: 组网(mesh/设备互访)故障的诊断与取证流程:...
  ---

  # mesh-runbook:组网故障取证流程
  ```

  在第 4 行(`---`)与第 5 行(空行)之间插入一行,变成(只多这一行,其它字节不动——用 `git diff` 核对确实只有一行新增):

  ```
  ---
  name: mesh-runbook
  description: 组网(mesh/设备互访)故障的诊断与取证流程:...
  ---
  <!-- managed-by: aliang-agent-docs -->

  # mesh-runbook:组网故障取证流程
  ```

- [ ] **步骤 4:跑测试确认通过——既有 runbook 用例(含 `TestMeshRunbookEndpointDrift`)原样通过。**

  ```bash
  go test ./app/http/services/ -run 'TestMeshRunbook' -count=1 -v 2>&1 | grep -E '^(--- (PASS|FAIL)|FAIL|ok)'
  git diff --stat app/assets/skills/mesh-runbook/SKILL.md
  git diff app/assets/skills/mesh-runbook/SKILL.md | grep -E '^[+-][^+-]'
  ```

  预期:全部 `--- PASS`(含 `TestMeshRunbookEndpointDrift`,它一行没改);diff 只有 `1 insertion(+)`,新增行就是标记。

- [ ] **步骤 5:提交检查点(等站长明示后再提交;可与后面的内容任务合并为一个提交)。**
  涉及文件:`app/assets/skills/mesh-runbook/SKILL.md`、`app/http/services/product_skills_installer_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  文档:mesh-runbook 技能在 frontmatter 闭合后补产品标记行

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 11: 漂移守护:形态 / 路由 / 索引与体积

新建 spec §5.5 的 Go 测试文件(落在 services 包:嵌入 FS、frontmatter 解析器、路由枚举助手都在这个包的测试范围内)。本任务是纯测试代码,分三步走:先写调用「尚不存在的助手」的测试 → 确认编译失败 → 写助手 → 通过。此时嵌入集里还没有 `aliang-*` 技能,真扫描用例是空转通过的(必备集合断言 `TestProductSkillsRequiredSetPresent` 从 Task 12 起逐个加入技能名,到 Task 16 收口,缺技能即硬失败)。

**范围**:只扫 `aliang-*` 技能目录下的全部 `.md`(不只是 `SKILL.md`);`mesh-runbook` 的路由不在本守护范围,继续由既有的 `TestMeshRunbookEndpointDrift` 负责,它的产品标记位置由本守护第 1 项一并检查。

**Files:**
- Test: `app/http/services/product_skills_drift_test.go`

- [ ] **步骤 1:先写测试函数。** 新建 `app/http/services/product_skills_drift_test.go`,内容如下(文件头 import 与末尾的助手实现在步骤 3 补,此时先整文件写入也可,但**只先放这一段**):

  ```go
  package services

  // ---------------------------------------------------------------------------
  // 第 1 项:形态
  // ---------------------------------------------------------------------------

  // 形态守护(spec §5.5 第 1 项):跳过点文件后嵌入集只含 .md、源文件无 BOM、
  // 每个产品 .md 被判定函数认出产品标记、不超过 500 行、路径深度不超过两层;
  // aliang-* 技能的 SKILL.md 存在且 frontmatter 合规(name 等于目录名、description
  // 单行且 20–300 个 rune、不含 ASCII 冒号加空格)。
  func TestProductSkillsShapeDrift(t *testing.T) {
  	tempDir := t.TempDir()
  	all := productDriftFiles(t, "")
  	for _, f := range all {
  		for _, p := range productDriftMarkdownProblems(f.rel, f.data) {
  			t.Errorf("%s/%s: %s", f.skill, f.rel, p)
  		}
  	}
  	files := productDriftFiles(t, "aliang-")
  	if len(files) == 0 {
  		t.Log("嵌入集里尚无 aliang-* 技能(内容任务未开始);必备集合由 TestProductSkillsRequiredSetPresent 把关")
  		return
  	}
  	bySkill := map[string][]productDriftFile{}
  	for _, f := range files {
  		bySkill[f.skill] = append(bySkill[f.skill], f)
  	}
  	for skill, skillFiles := range bySkill {
  		found := false
  		for _, f := range skillFiles {
  			if f.rel != productSkillEntryName {
  				continue
  			}
  			found = true
  			for _, p := range productDriftEntryProblems(skill, f.data, tempDir) {
  				t.Errorf("%s/SKILL.md: %s", skill, p)
  			}
  		}
  		if !found {
  			t.Errorf("技能 %s 缺 SKILL.md", skill)
  		}
  	}
  }

  // 形态规则的反例(spec §8:每项都要有失败一面的用例)。规则函数对坏输入必须
  // 报出对应问题,否则上面的真扫描等于没扫。
  func TestProductSkillsShapeRulesRejectBadInput(t *testing.T) {
  	tempDir := t.TempDir()
  	longDesc := "一段足够长的用于测试的描述文本,超过二十个字符。"
  	goodEntry := "---\nname: aliang-x\ndescription: " + longDesc + "\n---\n" + productMarkerLine + "\n正文\n"
  	if got := productDriftMarkdownProblems(productSkillEntryName, []byte(goodEntry)); len(got) != 0 {
  		t.Fatalf("合规的 SKILL.md 不应报问题: %v", got)
  	}
  	if got := productDriftEntryProblems("aliang-x", []byte(goodEntry), tempDir); len(got) != 0 {
  		t.Fatalf("合规的 frontmatter 不应报问题: %v", got)
  	}

  	cases := []struct {
  		name    string
  		rel     string
  		content string
  		wantSub string
  	}{
  		{"description 是块标量", productSkillEntryName, "---\nname: aliang-x\ndescription: >\n  被写成块标量的一段很长的描述文本\n---\n" + productMarkerLine + "\n", "description"},
  		{"description 过短", productSkillEntryName, "---\nname: aliang-x\ndescription: 太短\n---\n" + productMarkerLine + "\n", "description"},
  		{"description 超过 300 rune", productSkillEntryName, "---\nname: aliang-x\ndescription: " + strings.Repeat("描", 301) + "\n---\n" + productMarkerLine + "\n", "description"},
  		{"description 含冒号加空格", productSkillEntryName, "---\nname: aliang-x\ndescription: 带: 冒号的一段足够长的描述文本。\n---\n" + productMarkerLine + "\n", "冒号加空格"},
  		{"name 与目录名不符", productSkillEntryName, "---\nname: other\ndescription: " + longDesc + "\n---\n" + productMarkerLine + "\n", "name="},
  		{"产品标记缺失", productSkillEntryName, "---\nname: aliang-x\ndescription: " + longDesc + "\n---\n正文\n", "产品标记"},
  		{"产品标记位置错误(在 frontmatter 之前)", productSkillEntryName, productMarkerLine + "\n---\nname: aliang-x\ndescription: " + longDesc + "\n---\n", "产品标记"},
  		{"参考文件首行不是标记", "reference/x.md", "# 标题\n" + productMarkerLine + "\n", "产品标记"},
  		{"源文件带 BOM", "reference/x.md", "\uFEFF" + productMarkerLine + "\n", "BOM"},
  		{"嵌入集含非 .md", "reference/x.txt", productMarkerLine + "\n", ".md"},
  		{"路径过深", "reference/deep/x.md", productMarkerLine + "\n", "过深"},
  		{"超过 500 行", "reference/x.md", productMarkerLine + "\n" + strings.Repeat("行\n", 501), "500"},
  	}
  	for _, c := range cases {
  		problems := productDriftMarkdownProblems(c.rel, []byte(c.content))
  		if c.rel == productSkillEntryName {
  			problems = append(problems, productDriftEntryProblems("aliang-x", []byte(c.content), tempDir)...)
  		}
  		if !productDriftAnyContains(problems, c.wantSub) {
  			t.Errorf("%s: 期望报出含 %q 的问题, got %v", c.name, c.wantSub, problems)
  		}
  	}
  }

  // 判定函数按文件角色各测正反两例(防新写的夹具把标记位置写错却测不出)。
  func TestProductSkillsMarkerFixturesHold(t *testing.T) {
  	var entryPos, entryNeg, refPos, refNeg int
  	for _, c := range productMarkerFixtures {
  		switch {
  		case c.isSkillEntry && c.want:
  			entryPos++
  		case c.isSkillEntry && !c.want:
  			entryNeg++
  		case !c.isSkillEntry && c.want:
  			refPos++
  		default:
  			refNeg++
  		}
  	}
  	if entryPos == 0 || entryNeg == 0 || refPos == 0 || refNeg == 0 {
  		t.Fatalf("判定函数夹具必须每个角色都有正反两例: entry=%d/%d ref=%d/%d", entryPos, entryNeg, refPos, refNeg)
  	}
  }

  // ---------------------------------------------------------------------------
  // 第 2 项:路由
  // ---------------------------------------------------------------------------

  func TestProductDriftNormalizePath(t *testing.T) {
  	cases := map[string]string{
  		"/api/agent/mcp/servers/<name>":       "/api/agent/mcp/servers/*",
  		"/api/agent/mcp/servers/{name}":       "/api/agent/mcp/servers/*",
  		"/api/agent/session?id=<id>&limit=50": "/api/agent/session",
  		"/api/logs?limit=500#frag":            "/api/logs",
  		"/assist/service/...":                 "/assist/service",
  		"/assist/service/…":                   "/assist/service",
  		"/api/logs/":                          "/api/logs",
  	}
  	for in, want := range cases {
  		if got := productDriftNormalizePath(in); got != want {
  			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
  		}
  	}
  }

  func TestProductDriftPatternMatches(t *testing.T) {
  	cases := []struct {
  		pattern string
  		path    string
  		want    bool
  	}{
  		{"/api/agent/mcp/servers/{name}", "/api/agent/mcp/servers/*", true},
  		{"/api/agent/mcp/servers/{name}", "/api/agent/mcp/servers", false},
  		{"/api/agent/mcp/servers/{name}", "/api/agent/mcp/servers/*/extra", false},
  		{"/api/agent/memory/{id}", "/api/agent/memory/projects", true},
  		{"/api/agent/memory", "/api/agent/memory", true},
  		{"/api/logs", "/api/logs/level", false},
  		{"/assist/service/", "/assist/service", true},
  		{"/assist/service/", "/assist/service/x/y", true},
  		{"/assist/service/", "/assist/other", false},
  		{"/mcp/aliang/", "/mcp/aliang", true},
  	}
  	for _, c := range cases {
  		if got := productDriftPatternMatches(c.pattern, c.path); got != c.want {
  			t.Errorf("match(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
  		}
  	}
  }

  // 路由表抽取的防呆:正则抓空、漏掉方法前缀都会让真扫描静默变绿,这里钉锚点。
  func TestProductDriftRouteTablesExtracted(t *testing.T) {
  	core := productDriftCoreRoutes(t)
  	runtime := productDriftRuntimeRoutes(t)
  	if len(core) < 100 || len(runtime) < 50 {
  		t.Fatalf("路由表抽取疑似失效: core=%d runtime=%d", len(core), len(runtime))
  	}
  	for name, table := range map[string][]productDriftRoute{"core": core, "runtime": runtime} {
  		if !productDriftTableHas(table, "/api/agent/mcp/servers/{name}", "PUT") || !productDriftTableHas(table, "/api/listeners/{id}", "PATCH") {
  			t.Errorf("%s 表缺带方法前缀的锚点路由(方法前缀剥离或方法枚举失效)", name)
  		}
  	}
  	// core 的 register 调用都带方法列表:方法可以全量核对。
  	for _, r := range core {
  		if len(r.methods) == 0 {
  			t.Errorf("core 路由 %s 没抽到方法列表(正则失效,或新增了无方法的注册)", r.pattern)
  		}
  	}
  	// runtime 两种写法并存:带方法前缀的核对方法,不带的(method 在 handler 内判断)不核对。
  	prefixed, bare := 0, 0
  	for _, r := range runtime {
  		if len(r.methods) > 0 {
  			prefixed++
  		} else {
  			bare++
  		}
  	}
  	if prefixed == 0 || bare == 0 {
  		t.Fatalf("runtime 表应同时有带方法前缀与不带前缀的路由: prefixed=%d bare=%d", prefixed, bare)
  	}
  }

  // 从原始反引号 Markdown 字符串走一遍 productDriftNotations 正则抽取(而不只是手构 struct),
  // 钉住 §5.6 写法、localhost/查询串/片段、省略号、无端口写法,以及裸 URL 与外部主机不被误收。
  func TestProductDriftNotationsExtraction(t *testing.T) {
  	doc := strings.Join([]string{
  		"注册用 `PUT http://127.0.0.1:56433/api/agent/mcp/servers/<name>`。",
  		"查日志 `GET http://localhost:56431/api/logs?limit=500#top`。",
  		"媒体面 `POST http://127.0.0.1:56433/assist/service/...`。",
  		"透传写法 `GET /api/agent/sessions`。",
  		"裸 URL 不计: curl http://127.0.0.1:56433/api/agent/mcp",
  		"外部主机不计: `GET https://example.com/api/agent/mcp`",
  	}, "\n")
  	got := productDriftNotations(doc)
  	want := []productDriftRouteRef{
  		{method: "PUT", port: "56433", path: "/api/agent/mcp/servers/*"},
  		{method: "GET", port: "56431", path: "/api/logs"},
  		{method: "POST", port: "56433", path: "/assist/service"},
  		{method: "GET", port: "", path: "/api/agent/sessions"},
  	}
  	if len(got) != len(want) {
  		t.Fatalf("抽取数量 = %d, want %d: %+v", len(got), len(want), got)
  	}
  	for i := range want {
  		if got[i] != want[i] {
  			t.Errorf("第 %d 条 = %+v, want %+v", i, got[i], want[i])
  		}
  	}
  }

  // 判定的正反两面(spec §8):端口声明与路由表不匹配、方法不匹配、子树 pattern
  // 与省略号写法、两表的方法前缀、不带前缀两表取其一。
  func TestProductDriftCheckRefVerdicts(t *testing.T) {
  	core := []productDriftRoute{
  		{pattern: "/api/agent/mcp", methods: []string{"GET"}},
  		{pattern: "/api/agent/mcp/servers/{name}", methods: []string{"PUT", "DELETE"}},
  		{pattern: "/assist/service/", methods: []string{"GET", "POST"}},
  	}
  	runtime := []productDriftRoute{
  		{pattern: "/api/agent/mcp"},
  		{pattern: "/api/agent/mcp/servers/{name}", methods: []string{"PUT", "DELETE"}},
  		{pattern: "/assist/service/"},
  	}
  	cases := []struct {
  		name string
  		ref  productDriftRouteRef
  		want bool
  	}{
  		{"§5.6 的写法被识别", productDriftRouteRef{"PUT", "56433", "/api/agent/mcp/servers/*"}, true},
  		{"端口声明与路由表不匹配(runtime 无该路由)", productDriftRouteRef{"GET", "56433", "/api/logs"}, false},
  		{"端口声明与路由表不匹配(core 无该路由)", productDriftRouteRef{"PUT", "56431", "/api/nope"}, false},
  		{"方法不匹配", productDriftRouteRef{"POST", "56431", "/api/agent/mcp"}, false},
  		{"方法匹配", productDriftRouteRef{"GET", "56431", "/api/agent/mcp"}, true},
  		{"runtime 不带方法前缀的路由不核对方法", productDriftRouteRef{"PATCH", "56433", "/api/agent/mcp"}, true},
  		{"runtime 带方法前缀的路由核对方法", productDriftRouteRef{"PATCH", "56433", "/api/agent/mcp/servers/*"}, false},
  		{"子树 pattern 加省略号写法", productDriftRouteRef{"POST", "56433", "/assist/service"}, true},
  		{"不带前缀两表取其一", productDriftRouteRef{"GET", "", "/api/agent/mcp"}, true},
  		{"不带前缀两表都没有", productDriftRouteRef{"GET", "", "/api/nope"}, false},
  		{"声明其它端口", productDriftRouteRef{"GET", "9999", "/api/agent/mcp"}, false},
  	}
  	for _, c := range cases {
  		if err := productDriftResolveRef(c.ref, core, runtime); (err == nil) != c.want {
  			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.want)
  		}
  	}
  }

  // 真扫描:aliang-* 技能全部 .md 里的规范记法都要能在路由表里落位;引用了本机接口
  // (出现 56431 / 56433)的文件至少要有一处规范记法(spec §5.1 写作规范)。其它主机
  // 的 URL 与围栏代码块里的裸 URL 不在守护范围内。
  func TestProductSkillsRouteNotationsResolve(t *testing.T) {
  	files := productDriftFiles(t, "aliang-")
  	if len(files) == 0 {
  		t.Log("嵌入集里尚无 aliang-* 技能(内容任务未开始);必备集合由 TestProductSkillsRequiredSetPresent 把关")
  		return
  	}
  	core, runtime := productDriftCoreRoutes(t), productDriftRuntimeRoutes(t)
  	notations := 0
  	for _, f := range files {
  		text := string(f.data)
  		refs := productDriftNotations(text)
  		if len(refs) == 0 && (strings.Contains(text, "56431") || strings.Contains(text, "56433")) {
  			t.Errorf("%s/%s: 引用了本机接口却没有一处规范记法(反引号内的 METHOD URL)", f.skill, f.rel)
  			continue
  		}
  		for _, ref := range refs {
  			notations++
  			if err := productDriftResolveRef(ref, core, runtime); err != nil {
  				t.Errorf("%s/%s: %s %s%s -> %v", f.skill, f.rel, ref.method, ref.port, ref.path, err)
  			}
  		}
  	}
  	if notations == 0 {
  		t.Fatal("aliang-* 技能里一条规范记法都没提取到")
  	}
  }

  // ---------------------------------------------------------------------------
  // 第 3 项:索引与体积
  // ---------------------------------------------------------------------------

  // 用嵌入内容实际产出的托管块不超过 3 KiB,索引含全部产品技能;身份块不超过
  // 1200 个 rune。体积断言用固定的 home 路径(Windows 的现实长度),不依赖本机。
  func TestProductSkillsIndexAndSizeBudget(t *testing.T) {
  	skills, warnings, err := loadProductSkills(app.ProductSkillsFS)
  	if err != nil {
  		t.Fatalf("loadProductSkills: %v", err)
  	}
  	if len(warnings) != 0 {
  		t.Fatalf("嵌入集形态告警: %v", warnings)
  	}
  	if len(skills) == 0 {
  		t.Fatal("嵌入集里没有任何产品技能")
  	}
  	for _, p := range productDriftIndexAndSizeProblems(productCodexDocsFixedHome, skills, productKnowledgeIdentityPrompt()) {
  		t.Error(p)
  	}
  }

  // 第 3 项(索引完整性与体积预算)的失败态断言(spec §8:三项均须有通过与失败两面)。
  func TestProductSkillsIndexAndSizeRulesRejectBadInput(t *testing.T) {
  	goodSkills := []productSkill{{dir: "aliang-mcp", description: "在本 agent 上安装与管理 MCP 服务器。"}}
  	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, goodSkills, productKnowledgeIdentityPrompt()); len(got) != 0 {
  		t.Fatalf("合规输入不应报问题: %v", got)
  	}

  	many := make([]productSkill, 40)
  	for i := range many {
  		many[i] = productSkill{dir: fmt.Sprintf("aliang-extra-%02d", i), description: strings.Repeat("描", 40)}
  	}
  	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, many, productKnowledgeIdentityPrompt()); !productDriftAnyContains(got, "超过上限") {
  		t.Errorf("托管块超 3 KiB 应报超限, got %v", got)
  	}

  	missingName := []productSkill{{dir: "", description: "被跳过的空名技能"}}
  	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, missingName, productKnowledgeIdentityPrompt()); !productDriftAnyContains(got, "索引缺") {
  		t.Errorf("索引缺技能条目应报错, got %v", got)
  	}

  	oversizedIdentity := strings.Repeat("a", productKnowledgeIdentityPromptMaxRunes+1)
  	if got := productDriftIndexAndSizeProblems(productCodexDocsFixedHome, goodSkills, oversizedIdentity); !productDriftAnyContains(got, "身份块") {
  		t.Errorf("身份块超 %d rune 应报超限, got %v", productKnowledgeIdentityPromptMaxRunes, got)
  	}
  }
  ```

- [ ] **步骤 2:跑一遍确认失败。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsShape|TestProductSkillsMarkerFixtures|TestProductDrift|TestProductSkillsRouteNotations|TestProductSkillsIndexAndSize' -count=1
  ```

  预期:编译失败,输出含 `undefined: productDriftFiles`、`undefined: productDriftMarkdownProblems`、`undefined: productDriftNormalizePath`、`undefined: productDriftIndexAndSizeProblems` 等。(测试文件的首步没有带 import 块,编译输出还会附带 `undefined: testing`、`undefined: strings`、`undefined: fmt`、`undefined: app`——同属预期,下一步补齐 import 与实现后消失。)

- [ ] **步骤 3:写助手实现。** 把 `product_skills_drift_test.go` 顶部的 `package services` 之后补上 import,并在文件末尾追加助手:

  ```go
  import (
  	"errors"
  	"fmt"
  	"io/fs"
  	"os"
  	"path/filepath"
  	"regexp"
  	"sort"
  	"strings"
  	"testing"
  	"unicode/utf8"

  	"aliang.one/nursorgate/app"
  )
  ```

  ```go
  // ---------------------------------------------------------------------------
  // 共用:遍历嵌入集里的产品 .md
  // ---------------------------------------------------------------------------

  type productDriftFile struct {
  	skill string // 顶层目录名
  	rel   string // 相对技能目录
  	data  []byte
  }

  // productDriftFiles 遍历嵌入集(与安装器同一个跳点文件的规则);prefix 非空时
  // 只取目录名带该前缀的技能。
  func productDriftFiles(t *testing.T, prefix string) []productDriftFile {
  	t.Helper()
  	var out []productDriftFile
  	err := fs.WalkDir(app.ProductSkillsFS, productSkillsEmbedRoot, func(p string, d fs.DirEntry, werr error) error {
  		if werr != nil {
  			return werr
  		}
  		rel := strings.TrimPrefix(p, productSkillsEmbedRoot+"/")
  		if p != productSkillsEmbedRoot && strings.HasPrefix(d.Name(), ".") {
  			if d.IsDir() {
  				return fs.SkipDir
  			}
  			return nil
  		}
  		if d.IsDir() {
  			return nil
  		}
  		skill := strings.SplitN(rel, "/", 2)[0]
  		if prefix != "" && !strings.HasPrefix(skill, prefix) {
  			return nil
  		}
  		data, rerr := fs.ReadFile(app.ProductSkillsFS, p)
  		if rerr != nil {
  			return rerr
  		}
  		out = append(out, productDriftFile{skill: skill, rel: strings.TrimPrefix(rel, skill+"/"), data: data})
  		return nil
  	})
  	if err != nil {
  		t.Fatalf("walk embedded skills: %v", err)
  	}
  	sort.Slice(out, func(i, j int) bool {
  		return out[i].skill+"/"+out[i].rel < out[j].skill+"/"+out[j].rel
  	})
  	return out
  }

  // ---------------------------------------------------------------------------
  // 第 1 项的规则
  // ---------------------------------------------------------------------------

  func productDriftHasBOM(data []byte) bool {
  	return len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF
  }

  // productDriftLineCount 换行数计行,末行无换行时补一。
  func productDriftLineCount(data []byte) int {
  	n := strings.Count(string(data), "\n")
  	if len(data) > 0 && data[len(data)-1] != '\n' {
  		n++
  	}
  	return n
  }

  // productDriftMarkdownProblems 对一个产品 .md 做形态检查(不含 frontmatter)。
  // BOM 宽容只用于已落盘文件的覆盖判定(hasProductMarker 会先剥 BOM);源文件带
  // BOM 会被原样装到用户机器,claude 的原生发现是否容忍 BOM 未知,所以这里单独拦。
  func productDriftMarkdownProblems(rel string, data []byte) []string {
  	var problems []string
  	if !strings.EqualFold(filepath.Ext(rel), ".md") {
  		problems = append(problems, fmt.Sprintf("不是 .md 文件(%s)", rel))
  	}
  	if productDriftHasBOM(data) {
  		problems = append(problems, "源文件带 UTF-8 BOM(会被原样装到用户机器)")
  	}
  	if !hasProductMarker(rel == productSkillEntryName, data) {
  		problems = append(problems, "产品标记缺失或位置错误(SKILL.md 须在 frontmatter 闭合之后,参考文件须在首行)")
  	}
  	if n := productDriftLineCount(data); n > 500 {
  		problems = append(problems, fmt.Sprintf("超过 500 行(%d)", n))
  	}
  	if strings.Count(rel, "/") > 1 {
  		problems = append(problems, "路径过深(合法形态为 <skill>/<file>.md 或 <skill>/<dir>/<file>.md)")
  	}
  	return problems
  }

  // productDriftRawDescription 从 frontmatter 原文取 description 的值与行数。
  func productDriftRawDescription(data []byte) (value string, count int) {
  	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n")[1:] {
  		if strings.TrimSpace(line) == "---" {
  			break
  		}
  		trimmed := strings.TrimSpace(line)
  		if strings.HasPrefix(trimmed, "description") {
  			if idx := strings.Index(trimmed, ":"); idx >= 0 {
  				value = strings.TrimSpace(trimmed[idx+1:])
  				count++
  			}
  		}
  	}
  	return value, count
  }

  // productDriftEntryProblems 对 SKILL.md 做 frontmatter 检查,用注入侧同一个解析器
  // (parseSlashFrontmatter)。
  func productDriftEntryProblems(dir string, data []byte, tempDir string) []string {
  	var problems []string
  	lines := strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n")
  	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
  		problems = append(problems, "frontmatter 没有置顶(首行不是 ---)")
  	}
  	path := filepath.Join(tempDir, "entry.md")
  	if err := os.WriteFile(path, data, 0o644); err != nil {
  		return append(problems, fmt.Sprintf("写临时文件失败: %v", err))
  	}
  	fm, ok := parseSlashFrontmatter(path)
  	if !ok {
  		return append(problems, "解析器读不到 SKILL.md")
  	}
  	if got := strings.TrimSpace(fm.name); got != dir {
  		problems = append(problems, fmt.Sprintf("name=%q, want %q", got, dir))
  	}
  	desc := strings.TrimSpace(fm.description)
  	// 下限拦住 `description: >` 这类块标量写法(解析器会把它读成一个 >);
  	// 上限防技能清单膨胀。
  	if n := utf8.RuneCountInString(desc); n < 20 || n > 300 {
  		problems = append(problems, fmt.Sprintf("description 长度 %d rune,须在 [20,300]", n))
  	}
  	if strings.Contains(desc, ": ") {
  		problems = append(problems, "description 含 ASCII 冒号加空格(YAML 解析歧义)")
  	}
  	raw, count := productDriftRawDescription(data)
  	if count != 1 {
  		problems = append(problems, fmt.Sprintf("description 行数 %d,须恰好一行", count))
  	} else if strings.TrimSpace(raw) != desc {
  		problems = append(problems, "description 不是单行 key: value")
  	}
  	if !fm.isModelInvocable() {
  		problems = append(problems, "产品技能必须 model-invocable(渐进披露依赖模型按需读取)")
  	}
  	return problems
  }

  // ---------------------------------------------------------------------------
  // 第 2 项的规则
  // ---------------------------------------------------------------------------

  // productDriftRouteRef 一条规范记法。
  type productDriftRouteRef struct {
  	method string
  	port   string // "" = 未声明端口
  	path   string // 归一后的路径
  }

  // productDriftRoute 路由表里的一行;methods 为空表示方法在 handler 内判断、不核对。
  type productDriftRoute struct {
  	pattern string
  	methods []string
  }

  var (
  	// 规范记法(spec §5.5):反引号内的 `METHOD URL`,URL 是可选的
  	// http://127.0.0.1:<端口> 或 http://localhost:<端口> 前缀,加 /api/ 或 /assist/
  	// 开头的路径。
  	productDriftNotationRe = regexp.MustCompile("`(GET|POST|PUT|DELETE|PATCH) (?:http://(?:127\\.0\\.0\\.1|localhost):([0-9]{1,5}))?((?:/api/|/assist/)[^`\\s]*)`")
  	// core 侧:register("pattern", handler, http.MethodXxx...);第二个分组是 handler
  	// 与方法列表(现有调用都没有嵌套括号)。
  	productDriftCoreRegisterRe = regexp.MustCompile(`register\("([^"]+)"\s*,([^)]*)\)`)
  	// runtime 侧:mux.HandleFunc("pattern" 与 mux.Handle("pattern" 两种写法。
  	productDriftRuntimeHandleRe = regexp.MustCompile(`mux\.Handle(?:Func)?\("([^"]+)"`)
  	productDriftMethodRe        = regexp.MustCompile(`http\.Method(Get|Post|Put|Delete|Patch|Head|Options)`)
  	// Go 1.22 ServeMux 的方法前缀写法(两张表都有,一律剥离并并入方法集)。
  	productDriftHTTPMethodPrefixes = []string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"}
  )

  func productDriftReadSource(t *testing.T, relPath string) string {
  	t.Helper()
  	raw, err := os.ReadFile(relPath)
  	if err != nil {
  		t.Fatalf("read %s: %v", relPath, err)
  	}
  	return string(raw)
  }

  func productDriftHasString(list []string, want string) bool {
  	for _, s := range list {
  		if s == want {
  			return true
  		}
  	}
  	return false
  }

  // productDriftStripMethodPrefix 剥掉 pattern 的方法前缀并并入方法集。
  func productDriftStripMethodPrefix(pattern string, methods []string) (string, []string) {
  	for _, m := range productDriftHTTPMethodPrefixes {
  		if strings.HasPrefix(pattern, m+" ") {
  			return strings.TrimSpace(strings.TrimPrefix(pattern, m+" ")), append([]string{m}, methods...)
  		}
  	}
  	return pattern, methods
  }

  // productDriftMergeRoutes 同一 pattern 的多行注册合并(方法集取并集、去重):
  // `GET /x` 与 `POST /x` 在源码里是两行,剥掉前缀后是同一个 pattern。
  func productDriftMergeRoutes(table []productDriftRoute) []productDriftRoute {
  	index := map[string]int{}
  	var out []productDriftRoute
  	for _, r := range table {
  		if idx, ok := index[r.pattern]; ok {
  			for _, m := range r.methods {
  				if !productDriftHasString(out[idx].methods, m) {
  					out[idx].methods = append(out[idx].methods, m)
  				}
  			}
  			continue
  		}
  		methods := []string(nil)
  		for _, m := range r.methods {
  			if !productDriftHasString(methods, m) {
  				methods = append(methods, m)
  			}
  		}
  		index[r.pattern] = len(out)
  		out = append(out, productDriftRoute{pattern: r.pattern, methods: methods})
  	}
  	return out
  }

  // productDriftCoreRoutes core 表(routes.go 的 register 调用):pattern 与同一调用的
  // http.MethodXxx 列表都取出来,所以方法可以全量核对。
  func productDriftCoreRoutes(t *testing.T) []productDriftRoute {
  	t.Helper()
  	var table []productDriftRoute
  	for _, m := range productDriftCoreRegisterRe.FindAllStringSubmatch(productDriftReadSource(t, "../routes/routes.go"), -1) {
  		var methods []string
  		for _, mm := range productDriftMethodRe.FindAllStringSubmatch(m[2], -1) {
  			methods = append(methods, strings.ToUpper(mm[1]))
  		}
  		pattern, methods := productDriftStripMethodPrefix(m[1], methods)
  		table = append(table, productDriftRoute{pattern: pattern, methods: methods})
  	}
  	return productDriftMergeRoutes(table)
  }

  // productDriftRuntimeRoutes runtime 表(server.go 的 mux.Handle / mux.HandleFunc):
  // 方法只能从 pattern 的前缀推导,不带前缀的方法在 handler 内判断、不核对。
  func productDriftRuntimeRoutes(t *testing.T) []productDriftRoute {
  	t.Helper()
  	var table []productDriftRoute
  	for _, m := range productDriftRuntimeHandleRe.FindAllStringSubmatch(productDriftReadSource(t, "../../agentruntime/server.go"), -1) {
  		pattern, methods := productDriftStripMethodPrefix(m[1], nil)
  		table = append(table, productDriftRoute{pattern: pattern, methods: methods})
  	}
  	return productDriftMergeRoutes(table)
  }

  // productDriftNormalizePath 归一记法路径:去掉 ? 起的查询串与 # 起的片段;
  // {x} 与 <x> 两种占位符都归一为通配段;以省略号(… 或 ...)结尾的段丢弃。
  func productDriftNormalizePath(p string) string {
  	if i := strings.IndexAny(p, "?#"); i >= 0 {
  		p = p[:i]
  	}
  	var out []string
  	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
  		if seg == "" {
  			continue
  		}
  		if strings.HasSuffix(seg, "…") || strings.HasSuffix(seg, "...") {
  			break
  		}
  		if (strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}")) || (strings.HasPrefix(seg, "<") && strings.HasSuffix(seg, ">")) {
  			seg = "*"
  		}
  		out = append(out, seg)
  	}
  	return "/" + strings.Join(out, "/")
  }

  func productDriftNotations(text string) []productDriftRouteRef {
  	var out []productDriftRouteRef
  	for _, m := range productDriftNotationRe.FindAllStringSubmatch(text, -1) {
  		out = append(out, productDriftRouteRef{method: m[1], port: m[2], path: productDriftNormalizePath(m[3])})
  	}
  	return out
  }

  func productDriftSplitPath(p string) []string {
  	var out []string
  	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
  		if seg != "" {
  			out = append(out, seg)
  		}
  	}
  	return out
  }

  // productDriftPatternMatches 记法路径是否命中一条 pattern:{name} 段匹配任意段;
  // 以 / 结尾的子树 pattern 按前缀匹配——P + "/" 以 S 为前缀(省略号段丢弃后的
  // /assist/service 也能命中 /assist/service/)。
  func productDriftPatternMatches(pattern, path string) bool {
  	if strings.HasSuffix(pattern, "/") {
  		return strings.HasPrefix(path+"/", pattern)
  	}
  	ps, ns := productDriftSplitPath(pattern), productDriftSplitPath(path)
  	if len(ps) != len(ns) {
  		return false
  	}
  	for i := range ps {
  		if ps[i] == ns[i] {
  			continue
  		}
  		if strings.HasPrefix(ps[i], "{") && strings.HasSuffix(ps[i], "}") {
  			continue
  		}
  		return false
  	}
  	return true
  }

  // productDriftCheckRef 在一张表里核对一条记法。多条 pattern 同时命中时只要有一条
  // 允许该方法即通过——与 ServeMux「方法与路径都匹配的 pattern 里取最具体者」的
  // 语义一致(GET /api/agent/memory/projects 与 PUT /api/agent/memory/{id} 是两条注册)。
  func productDriftCheckRef(ref productDriftRouteRef, table []productDriftRoute) error {
  	matched := 0
  	for _, r := range table {
  		if !productDriftPatternMatches(r.pattern, ref.path) {
  			continue
  		}
  		matched++
  		if len(r.methods) == 0 || productDriftHasString(r.methods, ref.method) {
  			return nil
  		}
  	}
  	if matched == 0 {
  		return errors.New("路径在路由表里没有匹配")
  	}
  	return fmt.Errorf("方法 %s 不在匹配 pattern 允许的方法集里", ref.method)
  }

  // productDriftResolveRef 按端口声明分派:56431 → core;56433 → runtime;不带前缀
  // → 两表至少一个;其它端口 → 失败。不设白名单:core 单边的路由(设置、日志、
  // 教程)只要记法不声明 56433 就合法。
  func productDriftResolveRef(ref productDriftRouteRef, core, runtime []productDriftRoute) error {
  	switch ref.port {
  	case "56431":
  		return productDriftCheckRef(ref, core)
  	case "56433":
  		return productDriftCheckRef(ref, runtime)
  	case "":
  		if productDriftCheckRef(ref, core) == nil || productDriftCheckRef(ref, runtime) == nil {
  			return nil
  		}
  		return errors.New("core 与 runtime 两张路由表都没有匹配")
  	default:
  		return fmt.Errorf("声明了未知端口 %s", ref.port)
  	}
  }

  func productDriftTableHas(table []productDriftRoute, pattern, method string) bool {
  	for _, r := range table {
  		if r.pattern == pattern {
  			return productDriftHasString(r.methods, method)
  		}
  	}
  	return false
  }

  func productDriftAnyContains(problems []string, want string) bool {
  	for _, p := range problems {
  		if strings.Contains(p, want) {
  			return true
  		}
  	}
  	return false
  }

  // ---------------------------------------------------------------------------
  // 第 3 项的规则
  // ---------------------------------------------------------------------------

  // productDriftIndexAndSizeProblems 用给定的 home 与技能清单实际产出托管块,断言:
  // 整块不超过 codexAgentDocsMaxBytes;索引含输入里的每一个技能;身份块不超过
  // productKnowledgeIdentityPromptMaxRunes。真扫描与失败态用例共用本函数。
  func productDriftIndexAndSizeProblems(home string, skills []productSkill, identity string) []string {
  	var problems []string
  	block := buildCodexAgentDocsBlock(home, productSkillsAsCodexDocs(skills))
  	if len(block) > codexAgentDocsMaxBytes {
  		problems = append(problems, fmt.Sprintf("托管块 %d 字节,超过上限 %d(把 description 写短,或减少技能)", len(block), codexAgentDocsMaxBytes))
  	}
  	for _, s := range skills {
  		if !strings.Contains(block, "- "+s.dir+" — ") {
  			problems = append(problems, fmt.Sprintf("托管块索引缺产品技能 %q", s.dir))
  		}
  	}
  	if n := utf8.RuneCountInString(identity); n > productKnowledgeIdentityPromptMaxRunes {
  		problems = append(problems, fmt.Sprintf("身份块 %d rune,超过上限 %d", n, productKnowledgeIdentityPromptMaxRunes))
  	}
  	return problems
  }
  ```

- [ ] **步骤 4:跑测试确认通过。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsShape|TestProductSkillsMarkerFixtures|TestProductDrift|TestProductSkillsRouteNotations|TestProductSkillsIndexAndSize' -count=1 -v 2>&1 | grep -E '^(--- (PASS|FAIL)|FAIL|ok)|尚无'
  go vet ./app/http/services/
  gofmt -l app/http/services/product_skills_drift_test.go
  ```

  预期:全部 `--- PASS`;`TestProductSkillsShapeDrift` 与 `TestProductSkillsRouteNotationsResolve` 的输出里各有一行「尚无 aliang-* 技能」(此刻嵌入集只有 mesh-runbook,属预期);`go vet` 与 `gofmt -l` 无输出。

- [ ] **步骤 5:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/http/services/product_skills_drift_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  新增:产品技能漂移守护——形态、路由规范记法对两张路由表的核对、codex 索引与体积预算

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 12: 技能内容:aliang-mcp

按 spec §5.1 的写作规范与 §5.6 的内容要点撰写 `aliang-mcp`:一个 `SKILL.md` 加一个参考文件 `reference/registry-api.md`(参考文件的产品标记放第一行;`SKILL.md` 的标记放在 frontmatter 闭合之后)。下面给出完整草稿。**草稿是底稿,不是定稿**:撰写时逐条对照代码核实(步骤 4 的核对表),核对结果写回本任务;发现不符以代码为准修订。

**写作规范速记(五个内容任务都适用)**:
- `SKILL.md` 首行必须是 `---`;`name` 与目录名相同;`description` 是单行的 `key: value`,20–300 个 rune,不含 ASCII 冒号加空格,把「是什么 + 何时用」写进前 40 个 rune(codex 索引只截前 40 个 rune);
- 每个产品 `.md` 带产品标记;不超过 500 行;路径深度最多两层;
- 凡引用本机 56431 / 56433 上的 HTTP 接口,至少一处写成规范记法(反引号内的 `METHOD URL`);
- 文件头注明由 Aliang Agent 随版本安装、代码锚点、手工修改会被覆盖;
- 只从代码与 i18n 文案提炼,本 agent 做不到或有限制的地方如实写。

**Files:**
- Create: `app/assets/skills/aliang-mcp/SKILL.md`
- Create: `app/assets/skills/aliang-mcp/reference/registry-api.md`
- Test: `app/http/services/product_skills_drift_test.go`(追加必备集合断言)

- [ ] **步骤 1:先写失败的测试。** 在 `product_skills_drift_test.go` 末尾追加:

  ```go
  // productSkillsRequiredSkills 必备技能集合(spec §5.1):每个内容任务往里追加一个
  // 目录名。形态/路由守护对「不存在的技能」无话可说,这里把缺技能钉成硬失败。
  var productSkillsRequiredSkills = []string{"mesh-runbook", "aliang-mcp"}

  func TestProductSkillsRequiredSetPresent(t *testing.T) {
  	skills, _, err := loadProductSkills(app.ProductSkillsFS)
  	if err != nil {
  		t.Fatalf("loadProductSkills: %v", err)
  	}
  	have := map[string]bool{}
  	for _, s := range skills {
  		have[s.dir] = true
  	}
  	for _, want := range productSkillsRequiredSkills {
  		if !have[want] {
  			t.Errorf("嵌入集缺产品技能 %s", want)
  		}
  	}
  }
  ```

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsRequiredSetPresent' -count=1
  ```

  预期:FAIL,信息 `嵌入集缺产品技能 aliang-mcp`。

- [ ] **步骤 2:新建 `app/assets/skills/aliang-mcp/SKILL.md`**(完整草稿;文件以 LF 换行、UTF-8 无 BOM、末尾保留一个换行):

````markdown
---
name: aliang-mcp
description: 在本 agent 上安装、查看、修改、卸载 MCP 服务器的操作指南(Aliang Agent,用户也称 aliangcode)。用户提到「装 mcp」「加个 MCP 服务器」,或问 MCP 怎么配置时,先读本文再动手。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-mcp:在本 agent 上管理 MCP 服务器

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/http/services/agent_mcp_registry.go`(注册表读写、校验、上限)、`app/http/handlers/agent_mcp_registry_handler.go`(HTTP 面)、`app/http/services/agent_ai_claude_policy.go` 的 `claudeTierMCPArgs`(claude 档)、`app/http/services/agent_ai_agentcore.go` 的 `runAgentCore`(AliangCode 每 run 现读)、`cmd/mcp.go`(`aliang mcp` stdio 面)。

## 0. 先认清对象

- 「aliangcode」「Aliang Agent」「本 agent」都指你当前运行所在的这个程序,不是要去系统里找的可执行文件。
- 「给 claude 或 aliangcode 装 MCP」是同一件事:往本 agent 的统一 MCP 注册表写一条配置。注册表文件是 `~/.aliang/mcp.json`,由 Aliang Code 内核、Claude Code 内核、Codex 内核三方共用(生效方式见第 6 节)。
- 这不是 Claude Desktop 的配置:改 `claude_desktop_config.json` 配不了本 agent。

## 1. 判断服务器类型

| 类型 | 判据 | 请求体关键字段 |
|---|---|---|
| 远程 | 用户给的是 URL | `type` 取 `http` 或 `sse`,带 `url` |
| 本地 | 用户给的是启动命令 | `type` 取 `stdio`,带 `command`、`args` |

本地型先确认运行时可用:`node --version`、`npx --version`、`python3 --version`、`uv --version`。Windows 上 Bash 工具可能落到 WSL 而不可用,改用 PowerShell。

只注册用户确认过来源的服务器:注册接口对 URL 不做安全校验(见 `reference/registry-api.md`)。

## 2. 先查再改(查询必须过滤)

注册接口是**整体替换**:同名条目会被请求体整体覆盖,请求体里没带的 `headers` / `env` 会丢。设备上已有同名条目时,先查出现值,确认是在用户同意下覆盖。

读接口 `GET http://127.0.0.1:56433/api/agent/mcp` 返回标准响应信封 `{"code": 0, "msg": "success", "data": {"version": 1, "servers": {...}}, "timestamp": ...}`,注册表原文在 `data` 字段下,含**所有**服务器的 `headers` 与 `env`——其它服务器的密钥都在里面。所以:

- 只取目标条目的名称、类型、URL、命令、启用状态;不取 `headers` / `env`,也不把整份响应读进对话。
- 过滤用机器上已有的工具,任选其一:

jq(有则优先):

```bash
curl -s http://127.0.0.1:56433/api/agent/mcp | jq '.data.servers["<name>"] | if . then {type, url, command, args, enabled} else null end'
```

PowerShell(Windows):

```powershell
$r = Invoke-RestMethod -Uri http://127.0.0.1:56433/api/agent/mcp -Method Get
$r.data.servers.PSObject.Properties['<name>'].Value | Select-Object type, url, command, args, enabled
```

python3 或 node(macOS 默认无 jq,精简 Linux 同理):

```bash
curl -s http://127.0.0.1:56433/api/agent/mcp | python3 -c 'import json,sys; e=json.load(sys.stdin)["data"]["servers"].get("<name>"); print(json.dumps({k: e.get(k) for k in ("type","url","command","args","enabled")}, ensure_ascii=False) if e else "not found")'
```

连解释器都没有:不读响应,直接向用户确认是否覆盖同名条目。

**修改已有条目时要保住没重新提供的凭据。** 整体替换会丢掉请求体里没带的 `headers` / `env`。做法是用管道把现值原样回送(从 `.data.servers["<name>"]` 取出 → 确认非空后只改目标字段 → 作为 PUT 的请求体),全程不落进对话:

```bash
curl -s http://127.0.0.1:56433/api/agent/mcp \
  | jq -e --arg url '<new-url>' '(.data.servers["<name>"] // error("not found")) | .url = $url' \
  | curl -s -X PUT -H 'Content-Type: application/json' --data-binary @- \
      http://127.0.0.1:56433/api/agent/mcp/servers/<name>
```

做不到管道回送,就先告诉用户「整体替换会丢掉未重新提供的凭据」,再向用户要。

## 3. 注册

`PUT http://127.0.0.1:56433/api/agent/mcp/servers/<name>`,请求头 `Content-Type: application/json`。

curl:

```bash
curl -s -X PUT -H 'Content-Type: application/json' \
  -d '{"type":"stdio","command":"npx","args":["-y","@modelcontextprotocol/server-filesystem","/path/to/dir"]}' \
  http://127.0.0.1:56433/api/agent/mcp/servers/filesystem
```

PowerShell:

```powershell
Invoke-RestMethod -Method Put -Uri http://127.0.0.1:56433/api/agent/mcp/servers/filesystem `
  -ContentType 'application/json' `
  -Body '{"type":"stdio","command":"npx","args":["-y","@modelcontextprotocol/server-filesystem","/path/to/dir"]}'
```

规则(出处 `validateAliangMCPEntry` 与 `upsertAliangMCPServerForTest`):

- 名称:`^[a-zA-Z0-9_-]{1,64}$`,不允许 `aliang-` 前缀(平台保留)。
- 上限 24 个 server,只数新名字——更新同名条目不计。
- 校验只做形态检查(必填字段齐不齐),**不试拨**;服务器能不能连上要到使用时才知道。
- 鉴权:回环地址(127.0.0.1)即信任边界,不需要 token。
- 审批:`curl` 与 `Invoke-RestMethod` 都属受管控命令,这一步会弹审批卡,属预期;动手前先告诉用户。
- 端口:默认 56433,可被环境变量 `ALIANG_USER_AGENT_ADDR` 覆盖(`processor/config/defaults.go` 的 `resolveDefaultUserAgentAddr`)。

## 4. 请求体

| 字段 | 适用类型 | 说明 |
|---|---|---|
| `type` | 全部 | `stdio`、`http` 或 `sse`(缺省按 `stdio`) |
| `command`、`args`、`env` | stdio | `command` 必填;`env` 是字符串映射 |
| `url`、`headers` | http / sse | `url` 必填;`headers` 是字符串映射 |
| `enabled` | 可选 | 布尔,缺省为启用 |
| `include_tools`、`exclude_tools` | 可选 | 只在 AliangCode 内核生效;claude 与 codex 都不带这两个字段 |

服务器自带的鉴权 token 向用户要,不编造。字段细节与错误码见 `reference/registry-api.md`。

## 5. 验证

1. 按第 2 节的过滤方式确认条目已写入(只看目标条目)。
2. 真正的验证是发一条消息后看是否出现 `mcp__<name>__*` 工具。

## 6. 如实告知用户:生效时机与内核差异

- 下一条消息生效:AliangCode 每个 run 现读注册表;claude 默认的 sanitized 档经 MCP 配置注入;codex 每 run 新起进程。
- claude 的 full 档看不到注册表条目。
- OpenCode、Gemini CLI、Pi 目前仅检测上报,不能通过 Aliang 发起对话(也不消费注册表);可发起对话的内核只有 AliangCode / Claude / Codex。
- 未命中显式审批规则的 `mcp__*` 工具在 AliangCode 与 Claude Code 钩子路径上都默认需要审批(claude 非 full 档额外经 `permissionAsk` 强制询问);Codex app-server 当前不上报 `mcp__*` 审批请求(能力差异);可在审批规则里给只读工具放行。
- 聊天页的 MCP 面板可以按会话开关单个服务器。
- 卸载用 `DELETE http://127.0.0.1:56433/api/agent/mcp/servers/<name>`(同一路径)。

## 7. 红线

- 不要直接改 `~/.aliang/mcp.json`:会绕过校验、codex 同步与进程内锁——并发下丢更新,坏文件会让全部条目静默失效。
- 不把读接口的整份响应读进对话(里面有其它服务器的密钥)。
- 不替用户编造 token,不注册来源未经用户确认的服务器。

## 8. 仪表盘入口

设置 → Agent → 「用户态 agent」子 tab → 「MCP 服务器」卡。该卡的文案写「保存后对所有内核即时生效」,与实现不符(claude full 档看不到注册表条目)——向用户说明时以第 6 节为准。
````

- [ ] **步骤 3:新建 `app/assets/skills/aliang-mcp/reference/registry-api.md`**(完整草稿):

````markdown
<!-- managed-by: aliang-agent-docs -->

# 统一 MCP 注册表 API(`aliang-mcp` 参考文件)

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。代码锚点:`app/http/services/agent_mcp_registry.go`、`app/http/handlers/agent_mcp_registry_handler.go`。

三个接口都挂在 user-agent 的本机口(默认 56433),回环免 token;经仪表盘访问时由 core(56431)原样透传到同一路径。所有 200 成功响应都经 `common.Success` 包装在标准信封 `{"code": 0, "msg": "success", "data": ..., "timestamp": ...}` 中,业务载荷在 `data` 字段下。

| 接口 | 语义 |
|---|---|
| `GET http://127.0.0.1:56433/api/agent/mcp` | 返回标准信封,`data` 为注册表原文(`version` + `servers`),含所有服务器的 `headers` / `env` |
| `PUT http://127.0.0.1:56433/api/agent/mcp/servers/<name>` | 新增,或整体替换同名条目 |
| `DELETE http://127.0.0.1:56433/api/agent/mcp/servers/<name>` | 删除条目;不存在时回 404 |

## 写接口的行为

- 请求体上限 64 KB,超限按非法请求体处理(400)。
- 先校验、再落注册表、最后同步 codex 的 `~/.codex/config.toml` 托管块(`[mcp_servers.aliang-mcp-<name>]`)。
- 成功响应形如 `{"code": 0, "msg": "success", "data": {"codex_sync": {"ok": true}}, "timestamp": ...}`;`data.existed: true` 只在 DELETE 响应里出现(表示删掉的条目原本存在)。
- 两段式:注册表已写、codex 托管块同步失败时,响应里 `data.codex_sync.ok` 为 `false` 并带 `data.codex_sync.error`——注册表不回滚,修好 `config.toml` 后重启 agent 会自动补齐。
- 写路径有进程内锁串行化:并发 PUT/DELETE 不会丢更新。

## 校验规则(不过即 400,带原因)

| 规则 | 出处 |
|---|---|
| 名称 `^[a-zA-Z0-9_-]{1,64}$` | `aliangMCPServerNameRe` |
| 名称不得以 `aliang-` 开头 | `aliangMCPReservedPrefix` |
| `type` 只能是 `stdio`、`http`、`sse`(空按 `stdio`) | `validateAliangMCPEntry` |
| `stdio` 必须有非空 `command`;`http` / `sse` 必须有非空 `url` | 同上 |
| `include_tools` / `exclude_tools` 归一后各不超过 64 项 | `agentCoreMCPToolListCap` |
| 新名字才计入 24 个的上限 | `aliangMCPServerMaxCount` |

校验不做的事:不试拨服务器、不校验 URL 是否安全、不校验 token 是否有效。

## 各内核怎么消费注册表

| 内核 | 消费方式 | 出处 |
|---|---|---|
| AliangCode(agentcore) | 每个 run 现读注册表并建连;`include_tools` / `exclude_tools` 只在这一侧生效 | `agentCoreMCPRawServersIn` |
| Claude Code(sanitized 档) | run 组装期把注册表并入 `--mcp-config`,同名时注册表覆盖用户/插件条目;载荷剥掉 `include_tools` / `exclude_tools` | `claudeTierMCPArgs` |
| Claude Code(full 档) | 走 claude 原生的用户域与项目域发现,看不到注册表 | `claudeTierSettingSources` |
| Codex | 注册表条目派生成 `config.toml` 的托管块 | `applyAliangMCPCodexSyncForTest` |
| OpenCode / Gemini / Pi | 仅检测上报,不支持通过 Aliang 发起对话,也不消费注册表 | `app/http/services/agent_capabilities.go`、`validateApprovalCapableProvider` |

## AliangCode 内核的连接参数

- 上限 24 个 server(工具总数上限 128),并发建连受并发度 8 约束,每个 server 独立 10 秒建连超时(建连成功后列工具另计 10 秒超时)——全超时时按批计墙钟,而非逐个相加(最坏约半分钟级)。
- 工具名形态 `mcp__<server>__<tool>`;未命中审批规则的 `mcp__*` 调用默认需要用户审批。
````

- [ ] **步骤 4:跑守护与安装器用例,确认转绿。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkills|TestProductDrift|TestLoadProductSkills|TestEnsureProductSkillsInstalled' -count=1 -v 2>&1 | grep -E '^(--- (PASS|FAIL)|FAIL|ok)|尚无'
  wc -l app/assets/skills/aliang-mcp/SKILL.md app/assets/skills/aliang-mcp/reference/registry-api.md
  ```

  预期:全部 `--- PASS`;不再出现「尚无 aliang-* 技能」;`TestProductSkillsShapeDrift`、`TestProductSkillsRouteNotationsResolve`、`TestProductSkillsIndexAndSizeBudget` 现在扫到 aliang-mcp 的两个文件。`wc -l` 约为 133 与 49(都必须 ≤ 500)。若 `TestProductSkillsRouteNotationsResolve` 报某条记法落不了位,先核对代码里的真实路径与方法,再改草稿里的记法——不要为了让测试过而去改路由表。

- [ ] **步骤 5:逐条事实核对。** 把草稿里的每条事实对照代码核一遍,结果填进下表(写「已核实」或写明出入与修订):

  | # | 草稿里的事实 | 代码锚点(master HEAD) | 核对结果 |
  |---|---|---|---|
  | 1 | 写入口 `PUT /api/agent/mcp/servers/<name>` 与读接口 `/api/agent/mcp` 在 core 与 runtime 双注册 | `app/http/routes/routes.go` 与 `app/agentruntime/server.go` 里对应的 `register(` / `mux.HandleFunc(` | |
  | 2 | 读接口经 `common.Success` 包装在 `{"code": 0, "msg": "success", "data": {"version": 1, "servers": {...}}, "timestamp": ...}` 信封内,`data` 为注册表原文(含所有服务器的 `headers` / `env`) | `app/http/services/agent_mcp_registry.go:622-635` 的 `AliangMCPRegistry`、`app/http/handlers/agent_mcp_registry_handler.go:29` 的 `common.Success(w, reg)`、`app/http/common/response.go:66-76` 与 `app/http/common/errors.go:8` | |
  | 3 | PUT 是整体替换,请求体没带的 `headers` / `env` 会丢 | 同文件 `upsertAliangMCPServerForTest`:`servers[name] = aliangMCPEntryToMap(entry)` | |
  | 4 | 名称 `^[a-zA-Z0-9_-]{1,64}$`、禁 `aliang-` 前缀、上限 24 且只数新名字 | `validateAliangMCPEntry`、`aliangMCPServerMaxCount` | |
  | 5 | 校验只做形态检查、不试拨;URL 不做安全校验 | `validateAliangMCPEntry` 全函数(无任何拨号或 URL 白名单) | |
  | 6 | 请求体字段;`include_tools` / `exclude_tools` 只在 AliangCode 生效 | `aliangMCPServerEntry`;`agent_ai_claude_policy.go` 的 `claudeTierMCPArgs`(剥离两字段);`aliangMCPCodexBlockLines`(不输出) | |
  | 7 | 回环免 token | `app/agentruntime/server.go` 的 `loopbackOnly(mux)`,路由上没有鉴权中间件 | |
  | 8 | 端口默认 56433,可被 `ALIANG_USER_AGENT_ADDR` 覆盖 | `processor/config/defaults.go` 的 `resolveDefaultUserAgentAddr` | |
  | 9 | AliangCode 每 run 现读;claude sanitized 档经 `--mcp-config` 注入;full 档看不到;OpenCode/Gemini/Pi 仅检测上报不可发起对话 | `agent_ai_agentcore.go` 的 `runAgentCore`(`agentCoreMCPRawServersIn(agentHome())`);`withClaudeRemotePolicy` 只在 sanitized 分支调 `claudeTierMCPArgs`;`agent_capabilities.go:81-85,142-144` 与 `agent_ai_tool.go:54-64`(`validateApprovalCapableProvider`) | |
  | 10 | codex 每 run 新起进程 | `app/http/services/agent_ai_codex_proto.go`(`thread/start` 的调用点)——草稿沿用 spec §5.6 的结论,必须亲自核一遍 | |
  | 11 | 未命中规则的 `mcp__*` 在 AliangCode 与 Claude 钩子路径默认审批(claude 非 full 档另经 `permissionAsk` 询问);Codex app-server 不上报 `mcp__*` 审批 | `app/http/services/agent_approval_policy.go:459`(`mcpDefaultGateDecision`)及三处调用点:`agent_ai_agentcore.go:2794`、`agent_ai_approval_flow.go:641`(`handleClaudeApprovalHook`)、`agent_ai_codex_proto.go:1568`;`agent_ai_claude_policy2.go` 的 `permissionAsk` | |
  | 12 | 聊天页的 MCP 面板可按会话开关 | `runAgentCore` 里按 `run.disabledMCPServers` 过滤;`parseAgentAIDisabledMCPServers`(`agent_ai_limits.go`) | |
  | 13 | 直接改 `~/.aliang/mcp.json` 会绕过校验、codex 同步与进程内锁;坏文件让全部条目静默失效 | `readAliangMCPRegistryInto` 的注释(坏文件零并入)、`aliangMCPRegistryMu` | |
  | 14 | 仪表盘入口是「设置 → Agent → 用户态 agent → MCP 服务器」卡;文案写「保存后对所有内核即时生效」 | `app/website/src/i18n/zh.js` 的 `agent_subUserAgent`、`agent_mcp_registry_title`、`agent_mcp_registry_hint`;`AgentPage.vue` 的 `user-agent` 分支 | |
  | 15 | 工具名 `mcp__<server>__<tool>`;上限 24 个 server(工具总数上限 128),并发度 8 并发建连,每个 server 独立 10 秒建连/列工具超时,全超时按批计墙钟 | `app/http/services/agent_ai_agentcore_mcp.go:31-33,45-51`(`agentCoreMCPServerCap` / `ToolCap` / `InitTimeout` / `DialConcurrency`)、`618-665`(并发建连与列工具)、`524`(`base := "mcp__" + serverSeg + "__" + toolSeg`);注意 `agent_ai_agentcore.go:1707-1709` 的串行注释已过时,以 `agent_ai_agentcore_mcp.go` 为准 | |
  | 16 | `curl` 与 `Invoke-RestMethod` 属受管控命令,会弹审批 | `app/http/services/agent_approval_policy.go`(命令执行不属自动放行的只读/安全操作)——必须亲自核一遍 | |
  | 17 | 请求体上限 64 KB;DELETE 不存在回 404;PUT/DELETE 成功响应同样经 `common.Success` 包在 `data` 下(`data.codex_sync` 两段式不回滚,DELETE 带 `data.existed`) | `app/http/handlers/agent_mcp_registry_handler.go:13,47,58,81-87`;`app/http/services/agent_mcp_registry.go:609-618`(`AliangMCPSyncResult`);`app/http/common/response.go:66-76` | |

- [ ] **步骤 6:按核对结果修订并复跑。** 有出入的地方以代码为准修订两个文件,然后重跑步骤 4 的命令,预期不变(ok,全部 PASS)。

- [ ] **步骤 7:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/assets/skills/aliang-mcp/SKILL.md`、`app/assets/skills/aliang-mcp/reference/registry-api.md`、`app/http/services/product_skills_drift_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  文档:产品技能 aliang-mcp——在本 agent 上管理 MCP 服务器的指南与注册表 API 参考

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 13: 技能内容:aliang-settings

撰写 `aliang-settings`:设置项地图(各卡对应的配置键与生效时机)、审批模式、记忆(项目记忆与 OpenViking)、怎么写一个技能、LLM 端点(spec §5.1)。

**任务级前置检查(spec 文首与 §8):`aliang-settings` 里关于记忆开关的描述以批次 1(OpenViking 批次 1,`docs/superpowers/specs/2026-12-06-openviking-batch1-wiring-visibility-design.md`)落地后的行为为准。**

- [ ] **步骤 0:确认批次 1 是否已在当前基线里。**

  ```bash
  git log --oneline -3 -- app/http/services/agent_openviking_capture.go | cat
  grep -En "capture_paused_by_memory|memory_enabled" app/http/services/agent_openviking.go | head -5
  grep -n "agentCoreMemoryEnabledFn" app/http/services/agent_openviking_capture.go | head -5
  ```

  - 两条 `grep` 都有输出 → 批次 1 已合入:下面的草稿原样使用,并在第 2 节「例外(保存即生效)」后补一条「OpenViking 卡与「记忆」卡——apply 携带配置段,保存即生效」。
  - 任一条没有输出 → 批次 1 尚未合入(本计划撰写时 master HEAD `4a5b1c25` 就是这种状态):草稿里两处「批次 1 之后才成立」的句子改成当前代码的真实行为——(a)第 3 节表格里 `memory_enabled` 一行删去「;关掉后同样不会沉淀到 OpenViking」分句(保留其后的「显式值落盘后,选回「跟随默认」不会清除它」);(b)第 5 节 OpenViking 段把「受「记忆」总开关控制:总开关关闭 = 不上传。」换成「OpenViking 沉淀目前不受「记忆」总开关控制(总开关只管项目记忆的提取与注入)。」。同时在「给站长的待确认事项」里记一笔,由站长决定两批是否同版发布;批次 1 合入后把这两句改回、并补上第 2 节的例外条目。

**Files:**
- Create: `app/assets/skills/aliang-settings/SKILL.md`
- Test: `app/http/services/product_skills_drift_test.go`(`productSkillsRequiredSkills` 追加一项)

- [ ] **步骤 1:先写失败的测试。** 把 `product_skills_drift_test.go` 里的必备集合改成:

  ```go
  var productSkillsRequiredSkills = []string{"mesh-runbook", "aliang-mcp", "aliang-settings"}
  ```

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsRequiredSetPresent' -count=1
  ```

  预期:FAIL,信息 `嵌入集缺产品技能 aliang-settings`。

- [ ] **步骤 2:新建 `app/assets/skills/aliang-settings/SKILL.md`**(完整草稿;LF 换行、UTF-8 无 BOM、末尾保留一个换行):

````markdown
---
name: aliang-settings
description: 本 agent 的设置地图(Aliang Agent,用户也称 aliangcode)：各设置卡对应的配置键与生效时机、审批模式、记忆、LLM 端点,以及怎么写一个技能。用户问「怎么关掉记忆」「审批模式是什么意思」时先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-settings:本 agent 的设置地图

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`processor/config/types.go`(`CustomerConfig`、`AgentCoreTuningConfig` 及各 `Effective*` 取值函数)、`app/http/services/customer_config_service.go`(保存链)、`app/http/services/agent_approval_policy.go`(审批模式)、`app/http/services/agent_ai_agentcore_memory.go`(项目记忆)、`app/website/src/components/settings/agent/AgentPage.vue`(设置页结构)。

## 1. 设置在哪里

仪表盘「设置 → Agent」有五个子 tab:记录、用户态 agent、aliangcode、设备互访、远程协助。与「本 agent 自身怎么配」相关的卡与配置键如下(配置文件里的顶层段是 `customer.*`,经 `POST http://127.0.0.1:56431/api/config/customer` 保存):

| 卡片 | 子 tab | 配置键 | 作用范围 |
|---|---|---|---|
| 内核调优 | aliangcode | `customer.agentcore.max_identical_tool_turns` | 仅 AliangCode 内核 |
| MCP 全局开关 | aliangcode | `customer.agentcore.mcp_enabled` | 仅 AliangCode 内核 |
| 技能全局开关 | aliangcode | `customer.agentcore.skills_enabled` | 技能清单注入、产品技能安装、codex 托管块 |
| 记忆 | aliangcode | `customer.agentcore.memory_enabled` | 项目记忆的提取与注入 |
| OpenViking | aliangcode | `customer.openviking`(`enabled`、`mode`、`endpoint`、`api_key`) | 跨设备记忆面 |
| 自定义环境变量 | aliangcode | `customer.custom_env_vars` | 子进程环境 |
| 「MCP 与技能」报告 | 用户态 agent | 只读,不落配置 | — |
| MCP 服务器 | 用户态 agent | `~/.aliang/mcp.json`(不是 `customer.*`) | 见 `aliang-mcp` |
| 内核出网端点 | 系统设置的「LLM 端点管理」 | endpoint 注册表(不是 `customer.*`) | 见第 7 节 |

只能改配置文件、没有设置卡的键:`customer.agentcore.subagent_max_parallel`(全设备共享的子 agent 并发总闸,0 = 默认 2,取值 1–8)、`customer.agentcore.ai_mcp`(agent-as-MCP 的 `ai_run_*` 工具面,默认开)。

## 2. 生效时机(如实告诉用户)

- 设置页保存后,配置写盘并即时更新 **core 进程**(56431)的内存。
- 实际跑对话的是 **user-agent 进程**(56433),它只在启动时读配置,没有运行期重载。所以 MCP 总闸、技能总闸、无进展守卫阈值、子 agent 并发这类开关,要等 user-agent 进程下次启动才对对话生效(进程重启、重新登录或重启机器)。
- 例外(保存即生效):「设备互访」的 peer MCP 卡——apply 请求携带配置段并在 user-agent 进程内同步。
- 内核调优卡的提示写「保存后下一个回合生效」,在 user-agent 与 core 分进程的部署上与上述事实不符,以本节为准。

## 3. 各键的语义

| 键 | 取值 | 说明 |
|---|---|---|
| `max_identical_tool_turns` | 0 或 1–50 | 连续 N 轮发起完全相同的工具调用即判定打转并终止;0 = 内核默认(5) |
| `mcp_enabled` | 三态指针 | `nil` 与 `true` 等价(默认开),显式 `false` 时内核一个 MCP server 都不连;不管 claude / codex |
| `skills_enabled` | 三态指针 | 默认开;关掉后 AliangCode 不注入技能清单,产品技能不再落盘,`~/.codex/AGENTS.md` 里的产品指南托管块被摘除;不管 claude 的原生技能发现 |
| `memory_enabled` | 三态指针 | 默认开;关闭时不提取、不注入项目记忆,但记忆 API 仍可读写(手动管理不受影响);关掉后同样不会沉淀到 OpenViking。显式值落盘后,选回「跟随默认」不会清除它 |
| `subagent_max_parallel` | 0 或 1–8 | 全设备共享的并发总闸(跨所有会话共用);超出上限的子 run 在宿主侧排队,不撞上游并发限额 |

## 4. 审批模式

会话级审批模式三挡,空串 = 跟随策略默认(出处 `agent_approval_policy.go` 的 `applyApprovalModeOverride`):

| 模式 | 效果 |
|---|---|
| 空(默认) | 按项目的审批策略判定:只读/安全操作自动放行,文件改写、危险命令与未匹配操作交用户审批 |
| `ask_all` | 每次都问 |
| `bypass_all` | 需要审批的操作一律本地放行;安全护栏(自动拒绝)不越过 |
| `read_only` | 文件改写与命令执行一律交用户拍板,只读工具维持策略判定 |

- 模式随会话保存:新建或续聊会话时通过 `approval_mode` 字段下发,并写进会话日志头行,agent 重启后自动恢复。
- 用户在审批卡上选「本会话内始终允许」会形成会话级记忆,同键后续请求不再问。
- Claude Code 内核另有「信任档位」(isolated / sanitized / full),由服务端下发,不在设置页。

## 5. 记忆

**项目记忆(AliangCode 内核)**

- 内容:项目级长期事实。写侧 = 成功回合收尾后异步提取;读侧 = 全量注入 system prompt。
- 存储:`~/.aliang/memory/<项目路径转成的文件名>.json`;每个项目最多 100 条,单条不超过 500 字符,注入预算 6000 字符(超限截最旧)。
- 手工管理:读取与增删走 `GET http://127.0.0.1:56433/api/agent/memory`(列表)、`POST http://127.0.0.1:56433/api/agent/memory`(新增)、`PUT http://127.0.0.1:56433/api/agent/memory/<id>`、`DELETE http://127.0.0.1:56433/api/agent/memory/<id>`、`DELETE http://127.0.0.1:56433/api/agent/memory`(清空)。
- 只有 AliangCode 内核有项目记忆;claude 与 codex 沿用各自的原生会话,不读这份文件。

**OpenViking(跨设备记忆)**

- 默认开启。开启且注册表里由平台接线了 openviking 条目时,AliangCode 内核的成功回合会沉淀到该条目指向的服务。
- 受「记忆」总开关控制:总开关关闭 = 不上传。
- 只有 AliangCode 内核的对话会被自动沉淀;claude 与 codex 内核不会。
- 两种接入模式:平台托管(默认,云端签发 key)与卡片自带(用户填入口与 api key)。状态可查:`GET http://127.0.0.1:56433/api/agent/openviking/status`。

## 6. 怎么写一个技能

- 位置:`~/.claude/skills/<目录名>/SKILL.md`。可以带同层的参考文件(如 `reference/*.md`),在正文里用相对路径引用。
- `SKILL.md` 的 frontmatter 必须置顶,首行就是 `---`;`name` 与目录名相同;`description` 写成单行的 `key: value`,说清「是什么 + 何时用」——AliangCode 把「名称 + 描述 + 路径」注入 system prompt 的技能清单,模型据此决定读哪个,描述含糊等于技能不可发现。
- 可选 `disable-model-invocation: true`:模型不能自主调用,只能由用户以斜杠命令触发。
- 技能总闸关闭时 AliangCode 不注入任何技能;会话里还可以按名字单独关技能(`disabled_skills`)。
- AliangCode 内核读取技能目录免审批;写技能文件仍走审批。
- 目录名 `aliang-*` 与 `mesh-runbook` 归产品所有:产品技能每次启动都会按内置内容对齐,手工修改会被覆盖。自写技能请用别的目录名。

## 7. LLM 端点

- AliangCode 内核的出网端点由「LLM 端点管理」接管:增删改查走 `GET http://127.0.0.1:56431/api/endpoints`、`POST http://127.0.0.1:56431/api/endpoints`、`PUT http://127.0.0.1:56431/api/endpoints/<id>`、`DELETE http://127.0.0.1:56431/api/endpoints/<id>`,切换用 `POST http://127.0.0.1:56431/api/endpoints/activate`,连不通时先测:`POST http://127.0.0.1:56431/api/endpoints/<id>/test`。
- 同一对话尽量黏住同一个端点;端点不可用或被限流时按策略回落。
- 旧配置键 `customer.agentcore_llm` 已退役:配置了也不会被使用,日志里会有一次性告警。

## 8. 查「到底生效了没有」

`GET http://127.0.0.1:56433/api/agent/integrations` 返回本机 MCP 与技能清单,并标注每一项对 AliangCode 内核是否真的生效(已注入 / 已关总闸 / 未采集)。回答「我配的为什么没用」时先查这里。
````

- [ ] **步骤 3:跑守护与安装器用例,确认转绿。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkills|TestProductDrift|TestEnsureProductSkillsInstalled' -count=1
  wc -l app/assets/skills/aliang-settings/SKILL.md
  ```

  预期:ok,全部 PASS;`wc -l` 约为 95(≤ 500)。

- [ ] **步骤 4:逐条事实核对**(结果写回本表):

  | # | 草稿里的事实 | 代码锚点(master HEAD) | 核对结果 |
  |---|---|---|---|
  | 1 | 设置 → Agent 有五个子 tab;各卡挂在哪个子 tab 下 | `app/website/src/components/settings/agent/AgentPage.vue`(模板里的 `records` / `user-agent` / `aliangcode` / `peer-access` / `assist` 分支);`app/website/src/composables/useNavigation.js` 的 `AGENT_SUB_TABS` | |
  | 2 | 配置键与取值:`max_identical_tool_turns`(0 或 1–50,0 = 默认 5)、`mcp_enabled` / `skills_enabled` / `memory_enabled` 三态、`subagent_max_parallel`(0 或 1–8,默认 2,设备级并发总闸)、`customer.agentcore.ai_mcp` | `processor/config/types.go` 的 `AgentCoreTuningConfig`(注:743 行注释曾误写 `customer.ai_mcp`,实际嵌套在 `customer.agentcore`,见 `processor/config/agentcore_config_test.go:213`)、其 `Validate`、各 `EffectiveAgentCore*`、`agentCoreSubagentMaxParallelDefault` | |
  | 3 | MCP / 技能 / 记忆三个开关只作用于 AliangCode 内核,不管 claude / codex | 同上各字段的注释 | |
  | 4 | 设置页保存只即时更新 core 进程内存;user-agent 进程只在启动时读配置,没有运行期重载 | `app/http/services/customer_config_service.go` 提交闭包里的 `config.SetGlobalConfig(&committedCfg)`;`cmd/agent.go` 的 `runAgent`(`ApplyStartupConfigForMode`);runtime 侧唯一的换指针点是 `syncPeerMCPConfigInMemory` | |
  | 5 | peer MCP 卡保存即生效(apply 携带配置段) | `app/http/handlers/agent_handler.go` 的 `HandlePeerMcp` → `SetPeerMCPRegistration` → `syncPeerMCPConfigInMemory` | |
  | 6 | 内核调优卡的提示写「保存后下一个回合生效,无需重启」,与第 4 条不符 | `app/website/src/i18n/zh.js` 的 `agentCore_hint` | |
  | 7 | 审批模式四态及效果 | `app/http/services/agent_approval_policy.go` 的 `applyApprovalModeOverride`、`agentAIApprovalMode*` 常量及其注释 | |
  | 8 | 审批卡上选「本会话内始终允许」形成会话级记忆 | `app/http/services/agent_ai_session_approvals.go` | |
  | 9 | 项目记忆:存储位置、每项目 100 条、单条 500 字符、注入预算 6000 字符、五个管理接口 | `app/http/services/agent_ai_agentcore_memory.go` 的 `agentCoreMemoryDir`、`agentCoreMemoryCap`、`agentCoreMemoryContentCap`、`agentCoreMemoryInjectBudgetChars`;`app/agentruntime/server.go` 的 memory 路由 | |
  | 10 | 记忆关闭时 API 仍可读写;显式值落盘后选回「跟随默认」不会清除 | `EffectiveAgentCoreMemoryEnabled` 的注释;`app/website/src/i18n/zh.js` 的 `agent_memory_switch_hint` | |
  | 11 | OpenViking 默认开;托管 / 自带两种模式;状态接口 | `processor/config/types.go` 的 `OpenVikingConfig`、`EffectiveOpenVikingEnabled`、`EffectiveOpenVikingMode`;`HandleOpenVikingStatus` | |
  | 12 | 只有 AliangCode 内核的对话会被沉淀 | `app/http/services/agent_ai_agentcore.go` 里 `openvikingCaptureAsync` 的调用点(origin/master 第 2027 行) | |
  | 13 | 「记忆」总开关是否管 OpenViking 上传 | **见步骤 0**:批次 1 已合入才成立 | |
  | 14 | 写技能:目录位置、frontmatter 置顶、清单注入、会话级 `disabled_skills`、读技能目录免审批而写仍走审批 | `app/http/services/agent_ai_agentcore_skills.go` 的 `agentCoreSkillsFor`、`agentCoreSkillsPromptBlock`;`agent_slash_commands.go` 的 `parseSlashFrontmatter`;`agent_approval_policy.go` 的 `agentSkillsCarveoutRuleID` 分支 | |
  | 15 | 出网端点由「LLM 端点管理」接管;旧键 `customer.agentcore_llm` 已退役 | `app/http/services/agent_ai_agentcore.go` 的 `agentCoreWarnLegacyLLMIgnored` 及其注释;`app/http/routes/routes.go` 的 `/api/endpoints*` | |
  | 16 | 集成报告的接口与状态词(已注入 / 已关总闸 / 未采集) | `app/http/services/agent_integrations.go:42-48` 的 `agentIntegrationKernel*` 常量(`agentIntegrationKernelInjected` / `Disabled` / `NotCollected`);`app/website/src/i18n/zh.js` 的 `agent_integrations_kernel*` | |

- [ ] **步骤 5:按核对结果修订并复跑步骤 3 的命令**(预期 ok)。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/assets/skills/aliang-settings/SKILL.md`、`app/http/services/product_skills_drift_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  文档:产品技能 aliang-settings——设置地图、生效时机、审批模式、记忆、写技能与 LLM 端点

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 14: 技能内容:aliang-sessions

撰写 `aliang-sessions`:会话创建、fork、续接、后台运行;子 agent;journal 位置;手机、网页、终端三种入口的差异(spec §5.1)。

**Files:**
- Create: `app/assets/skills/aliang-sessions/SKILL.md`
- Test: `app/http/services/product_skills_drift_test.go`(`productSkillsRequiredSkills` 追加一项)

- [ ] **步骤 1:先写失败的测试。** 必备集合改为:

  ```go
  var productSkillsRequiredSkills = []string{"mesh-runbook", "aliang-mcp", "aliang-settings", "aliang-sessions"}
  ```

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsRequiredSetPresent' -count=1
  ```

  预期:FAIL,信息 `嵌入集缺产品技能 aliang-sessions`。

- [ ] **步骤 2:新建 `app/assets/skills/aliang-sessions/SKILL.md`**(完整草稿;LF 换行、UTF-8 无 BOM、末尾保留一个换行):

````markdown
---
name: aliang-sessions
description: 本 agent 的会话机制(Aliang Agent,用户也称 aliangcode)：会话怎么创建、fork、续接与后台运行,子 agent,会话日志位置,以及手机、网页、终端三种入口的差异。用户问会话怎么用、怎么接着之前的会话时先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-sessions:本 agent 的会话机制

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/http/services/agent_ai_session_flow.go`(`create` / `message` / `runStart`)、`app/http/services/agent_ai_agentcore_journal.go`(会话日志)、`app/http/models/agent_protocol.go`(协议帧名)、`app/http/handlers/agent_handler.go` 的 `HandleAIStream`(本机聊天 WebSocket)、`app/http/services/agent_ai_agentcore_subagent.go`(子 agent)。

## 1. 会话跑在哪里

所有对话 run 都在 user-agent 进程(本机口 56433)里执行,不依赖页面是否保持打开。run 跑在进程内,页面断开后 run 继续;页面重新连上后订阅该会话,拿一份快照(已有转录 + 待审批项 + 状态)接着看。

## 2. 三种入口的差异

| 入口 | 通道 | 说明 |
|---|---|---|
| 仪表盘聊天页 | 本机 WebSocket `GET http://127.0.0.1:56433/api/agent/ai/stream` | 页面直连 user-agent 进程;core 角色一律透传到 56433 |
| 手机 | 手机经服务端下发的远程 WS 协议(`ai.session.create`、`ai.message`、`ai.run.start` 等) | 审批卡推到手机;会话清单与状态跨端同步 |
| 终端 | 外部 CLI(Claude Code / Codex)经 `aliang mcp` stdio 接入,用 `ai_run_start` / `ai_run_status` / `ai_run_approve` 工具驱动 | 后端是 `POST http://127.0.0.1:56433/api/agent/ai/mcp/start`、`POST http://127.0.0.1:56433/api/agent/ai/mcp/status`、`POST http://127.0.0.1:56433/api/agent/ai/mcp/approve`;只能驱动和批准它自己创建的会话 |

可发起对话的内核(provider)三选一:`agentcore`(AliangCode,进程内内核)、`claude`(Claude Code CLI)、`codex`(Codex app-server);OpenCode / Gemini / Pi 仅检测上报,不可发起对话。各内核能力边界(如 agentcore 无 goal、codex 无 subagents/background_shell/recall、claude 无 recall)以能力矩阵为准。模型、推理强度、审批模式、会话级 MCP 与技能开关都是会话级设置。

## 3. 创建会话

`ai.session.create` 的主要字段:`session_id`、`project_path`、`provider`、`model`、`effort`、`approval_mode`、`context_window`、`max_tokens`、`disabled_mcp_servers`、`disabled_skills`、`initial_context`、`surface`、`claude_remote_policy`。协议 v3 的 `ai.run.start` 是「创建 + 发消息」的原子命令。

- `project_path` 必须能解析成有效目录(`~` 会被展开)。`ai.session.create` 解析失败直接回错误;`ai.run.start` 解析失败保留会话原有目录——两者都不会把坏目录写进会话。
- 每条消息前客户端会重发一次 `create`;`model` / `effort` 等字段空值表示沿用既有设置,不会抹掉已保存的值。
- 你在一个会话内部,通常不需要替用户新建会话:新开、fork、切换会话由用户在聊天页或手机上操作。需要了解会话现状时用第 7 节的只读接口。

## 4. fork、续接(resume)与撤回

- **fork**:新建一个会话,把源会话的上下文作为 `initial_context` 带过去,新会话有独立的 `session_id`;goal 任务的 fork 探索会话带 `is_goal_fork`,以只读方式运行。codex 内核另有「复制会话继续」(原生 `thread/fork`)。
- **续接**:带 `resume_session_id` 续接内核原生会话(claude 的 `--resume`、codex 的 `thread/resume`)。AliangCode 内核没有原生转录,agent 重启后从会话日志把历史装回内存。
- **续接目标失效**(原生会话被删):agent 会如实上报 `resume_missing` 一类的非致命提示,不假装成功。
- **撤回重发**:`truncate_before_message_id` 把会话日志截断到某条消息之前并重建历史(仅 AliangCode;有 run 在跑时拒绝)。

## 5. 斜杠命令(本地处理,不起模型回合)

`/clear`、`/model`、`/help`、`/cost`、`/compact`。其它以 `/` 开头的内容按普通用户消息处理(用户自定义命令走技能/命令机制)。`/compact` 在 AliangCode 与 codex 上由本地执行,在 claude 上交给 CLI 自己的 `/compact`。

## 6. 子 agent

- 主 run 可以用 Task 工具派发子 agent 并行探索;并发上限由 `customer.agentcore.subagent_max_parallel` 控制(默认 2,全设备跨会话共享总闸)。
- 子 agent 的 run 写进同一个会话日志(`kind=subagent` 与逐回合 `kind=subagent_turn` 行),在会话详情里可以看到轨迹、工具调用与终态。
- 子 agent 里同样带身份说明、技能清单与审批门(子 agent 审批卡携带任务身份)。

## 7. 查询会话(只读)

| 用途 | 接口 |
|---|---|
| 本机全部会话清单 | `GET http://127.0.0.1:56433/api/agent/sessions` |
| 正在 user-agent 进程里执行的会话与终端快照 | `GET http://127.0.0.1:56433/api/agent/runtime-sessions` |
| 单个会话详情(转录、诊断、子 agent) | `GET http://127.0.0.1:56433/api/agent/session?id=<id>` |
| 终端会话的近期输出 | `GET http://127.0.0.1:56433/api/agent/terminal/<sessionId>/scrollback` |
| 本机内核能力矩阵(只读,由 core 直接应答) | `GET http://127.0.0.1:56431/api/agent/capabilities` |

不带端口前缀的写法(如 `GET /api/agent/sessions`)经仪表盘所在的 core(56431)访问时会被透传到同一批接口。

## 8. 会话日志

- AliangCode 会话的持久化记录:`~/.aliang/ai-sessions/<session_id>.jsonl`,每行一条 JSON;首行是会话头(项目路径、模型、推理强度、创建时间、来源、会话级开关、审批模式)。
- claude 与 codex 的转录由各自 CLI 自己保存,日志里只记审计与工具行。
- 日志是尽力而为:任何写失败只告警,不影响对话。agent 家目录解析不到时日志整体停用。
- 异常崩溃或重启收敛:user-agent 启动时会清理上次遗留的孤儿托管进程树,并把中断的 run 写成 `interrupted-*` 系统说明行进会话日志、在重启后上报;用户可选择继续或重新开始(连续中断 ≥3 次触发熔断提示)。

## 9. 如实告知用户的边界

- 跨端切换会话:同一会话可以在手机与网页之间来回续聊,内核设置随会话走。
- 一个会话同一时刻只跑一个 run。codex 原生会话仍在别的 Codex 客户端里打开时,续聊会收到「线程忙」,agent 会询问用户:先去关闭原会话再重发,或复制会话继续。
- 会话有上限与淘汰(按活跃度),不是无限保留;需要长期留存的内容应写进项目文件或记忆。
````

- [ ] **步骤 3:跑守护与安装器用例,确认转绿。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkills|TestProductDrift|TestEnsureProductSkillsInstalled' -count=1
  wc -l app/assets/skills/aliang-sessions/SKILL.md
  ```

  预期:ok,全部 PASS;`wc -l` 约为 72(≤ 500)。

- [ ] **步骤 4:逐条事实核对**(结果写回本表):

  | # | 草稿里的事实 | 代码锚点(master HEAD) | 核对结果 |
  |---|---|---|---|
  | 1 | 对话 run 都在 user-agent 进程(56433)执行;core 角色一律透传 | `app/http/handlers/agent_handler.go` 的 `HandleAIStream`(非 runtime 角色走 `proxyAIStream`) | |
  | 2 | 本机聊天 WebSocket 的路径与协议帧名 | 同上;`app/http/models/agent_protocol.go` 的 `AgentEventAI*` 常量 | |
  | 3 | `ai.session.create` 的字段清单 | `app/http/services/agent_ai_session_flow.go` 的 `create`(逐个 `remoteString` / `remoteInt` 取键) | |
  | 4 | `ai.run.start` 是「创建 + 发消息」的原子命令 | 同文件 `runStart`、`mergeRunStartIdentityLocked` | |
  | 5 | `project_path` 解析纪律:create 失败回错误;run.start 失败保留原值 | `create` 开头的 `resolveAgentAICWD` 分支;`runStartProjectPath` | |
  | 6 | 客户端每条消息前重发 create;空值沿用既有设置 | `create` 里 `if model != ""` 一段的注释 | |
  | 7 | fork:`initial_context`、`is_goal_fork`(只读)、codex 的「复制会话继续」 | `create`;`app/http/services/agent_ai_codex_proto.go`(`forkFromSessionID` → `thread/fork`);`agent_ai_run_msg.go`(`readOnly: session.isGoalFork`) | |
  | 8 | 续接:`resume_session_id`;AliangCode 重启后从会话日志回装历史 | `create` 的 journal 回装块;`seedConfirmedBindingResumeLocked` | |
  | 9 | 续接目标失效时如实上报非致命提示 | `agent_protocol.go` 的 `AgentEventAIRunNotice` | |
  | 10 | 撤回:`truncate_before_message_id`,仅 AliangCode,有 run 在跑时拒绝 | `create` 的 `truncateActive` 分支 | |
  | 11 | 斜杠命令 `/clear` `/model` `/help` `/cost` `/compact` 及各内核分支 | `app/http/services/agent_ai_slash.go` 的 `localSlashBuiltins`、`handleLocalSlashCommand` | |
  | 12 | 子 agent:Task 工具、设备级并发总闸、同会话日志的 `kind=subagent` / `kind=subagent_turn` 行、子 agent 同样带身份与审批门(审批卡带任务身份) | `app/http/services/agent_ai_agentcore_subagent.go`;`app/http/services/agent_ai_agentcore_subagent_control.go:207` 的 `newAgentCoreSubagentControlDeviceGated` / `agentCoreSubagentDeviceGateShared`(调用点 `app/http/services/agent_ai_agentcore.go:1699-1702`);`app/http/models/agent.go` 的 `AgentVibeSubagent` | |
  | 13 | 四个只读查询接口 | `app/agentruntime/server.go` 的路由(`sessions` / `runtime-sessions` / `session` / `terminal/{sessionId}/scrollback`) | |
  | 14 | 会话日志位置与头行字段;写失败只告警;家目录解析不到时停用 | `app/http/services/agent_ai_agentcore_journal.go` 的 `agentCoreJournalDir`、`sessionHeaderLine`、`ensureSessionHeader` | |
  | 15 | codex 线程忙时的询问(关闭原会话 / 复制会话继续) | `app/http/services/agent_ai_thread_busy.go` 头注释 | |
  | 16 | 会话有上限与淘汰,不是无限保留 | `create` 里「Bound via eviction, not a gate」注释及对应的淘汰逻辑 | |
  | 17 | 终端入口:`ai_run_start` / `ai_run_status` / `ai_run_approve`,只能驱动本面创建的会话;三个后端端点 | `cmd/mcp.go`;`app/http/services/agent_ai_ai_mcp.go` 头注释 | |

- [ ] **步骤 5:按核对结果修订并复跑步骤 3 的命令**(预期 ok)。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/assets/skills/aliang-sessions/SKILL.md`、`app/http/services/product_skills_drift_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  文档:产品技能 aliang-sessions——会话创建、fork、续接、后台运行、子 agent 与三种入口差异

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---
### Task 15: 技能内容:aliang-connectivity

撰写 `aliang-connectivity`:组网、设备互访、SSH 入口、文件传输、远程协助、手机端;组网排障指向 `mesh-runbook`(spec §5.1)。

**Files:**
- Create: `app/assets/skills/aliang-connectivity/SKILL.md`
- Test: `app/http/services/product_skills_drift_test.go`(`productSkillsRequiredSkills` 追加一项)

- [ ] **步骤 1:先写失败的测试。** 必备集合改为:

  ```go
  var productSkillsRequiredSkills = []string{"mesh-runbook", "aliang-mcp", "aliang-settings", "aliang-sessions", "aliang-connectivity"}
  ```

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsRequiredSetPresent' -count=1
  ```

  预期:FAIL,信息 `嵌入集缺产品技能 aliang-connectivity`。

- [ ] **步骤 2:新建 `app/assets/skills/aliang-connectivity/SKILL.md`**(完整草稿;LF 换行、UTF-8 无 BOM、末尾保留一个换行):

````markdown
---
name: aliang-connectivity
description: 本 agent 的设备间能力(Aliang Agent,用户也称 aliangcode)：组网、设备互访、SSH 入口、文件传输、远程协助与手机端各自怎么配置、受哪些开关与门禁约束。用户问到跨设备执行、传输文件、远程协助或组网时先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-connectivity:设备间能力地图

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/http/services/agent_peer_tools.go`(peer 工具门面与各工具门禁)、`app/http/services/agent_peer_mcp.go`(aliang-peer 托管注册)、`app/http/services/agent_remote_assist.go`(远程协助状态机)、`processor/config/types.go`(`PeerMCPConfig`、`MeshConfig`、`SSHIngressConfig`)、`cmd/mcp.go`(`aliang mcp` stdio 面)。
> 组网故障的取证流程不在本文:读同级的 `mesh-runbook` 技能(`~/.claude/skills/mesh-runbook/SKILL.md`)。

## 1. 全景

| 能力 | 一句话 | 开关 / 门禁 |
|---|---|---|
| 设备互访 | 同账号设备之间执行命令、读写设备备注、查设备信息 | `customer.peer_mcp` + 设备级门禁 + 按设备授权 |
| 文件传输 | 设备之间推送或拉取文件 | 设备级门禁 + 按设备授权(推送默认拒绝) |
| 组网(mesh) | 节点间经 LAN / UDP 打洞 / 中继互联 | `customer.mesh` |
| SSH 入口 | 以 SSH 进入本机的统一入口(56432) | `customer.ssh_ingress`,默认关 |
| 远程协助 | 本机用户向平台方发起协助,对方远程观看或操作终端 | 协助总开关 |
| 手机端 | 手机经服务端远程驱动本机的 AI 会话 | 服务端下发,无本机开关 |

## 2. 设备互访

**工具**(你可直接调用;名字随接入面不同):

| 能力 | AliangCode 内核工具名 | stdio(`aliang mcp`)工具名 | 门禁 |
|---|---|---|---|
| 列出账号下的设备 | `peer.device_list` | `device_list` | 只读 |
| 查设备信息 | `peer.device_info` | `device_info` | 只读 |
| 在另一台设备执行命令 | `peer.exec` | `peer_exec` | 目标设备须开启「跨设备执行」;全量审计 |
| 跨设备双向传文件(拉取或推送,统一入口) | `peer.transfer_file` | `peer_transfer_file` | 源/目标设备须开启「文件传输」并按方向授权(拉取需 fetch、推送需 transfer,推送默认拒绝) |
| 从另一台设备拉取文件(已废弃别名,优先用上方统一入口) | `peer.fetch_file` | `peer_fetch_file` | 源设备须开启「文件传输」并授权 fetch(`cmd/mcp.go` 已标注 deprecated) |
| 读写设备备注 | `peer.device_note` | `device_note` | 同账号即可 |

调用前先用 `peer.device_list` 拿 `device_id`——工具只认 `device_id`,不认设备名。目标设备的门禁关着时工具会带回明确的拒绝原因:如实转述,不要绕路。

**开关与门禁**(三层,不要笼统说成「一个开关」):

1. peer MCP 总开关 `customer.peer_mcp.enable`(默认开),下设三个子键 `agentcore_enabled`、`claude_enabled`、`codex_enabled`(不填 = 跟随总开关)。仪表盘位置:设置 → Agent → 设备互访。保存即生效(apply 携带配置段)。现值可查:`GET http://127.0.0.1:56433/api/agent/peer/mcp`。
2. 设备级门禁(真值在服务端的设备注册表,本机生效、换设备不同步):「跨设备执行」与「文件传输」,2026-11-26 起默认开启;重新配对(换绑)后回落为关闭。读写接口:`GET http://127.0.0.1:56433/api/agent/peer/gates`、`POST http://127.0.0.1:56433/api/agent/peer/gates`。
3. 按设备授权(逐台设备授权 exec / fetch / transfer):`GET http://127.0.0.1:56433/api/agent/peer/grants`、`PUT http://127.0.0.1:56433/api/agent/peer/grants`、`DELETE http://127.0.0.1:56433/api/agent/peer/grants`。「推送文件」默认拒绝,勾选后对方才能写入本机收件箱;撤销立即生效,含撤回在途传输。

**底层 HTTP 面**(工具的后端,一般不需要直接调):`POST http://127.0.0.1:56433/api/agent/peer/exec`、`POST http://127.0.0.1:56433/api/agent/peer/transfer-file`、`POST http://127.0.0.1:56433/api/agent/peer/fetch-file`、`GET http://127.0.0.1:56433/api/agent/peer/devices`、`GET http://127.0.0.1:56433/api/agent/peer/device-info`。

## 3. 文件传输

- 双向统一入口:`peer.transfer_file`(stdio 面 `peer_transfer_file`),支持从他机拉取到本机或从本机推送到他机——提供 `source_device_id` 或 `target_device_id` 恰好其一,省略的一侧是本机(不支持两台他机之间互传);旧的 `peer.fetch_file` / `peer_fetch_file` 已标注 deprecated,仅作拉取兼容别名。
- 载体优先直连(LAN / UDP 打洞),不通时落中继;打洞默认开启(`customer.mesh.punch_enable`),跨网直连受 NAT 类型限制。
- 接收的文件落进本机的传输收件箱,不会直接写进项目目录。
- 对端拒绝时会给出具体原因(门禁未开 / 未授权 / 对端离线):如实转述,并说明需要在**目标设备**的哪张卡上打开。

## 4. 组网(mesh)

- 配置段 `customer.mesh`:`enable`、`forward_enable`(转发)、`punch_enable`(打洞,默认开)、`auto_peers`(同 LAN 同账号自动准入,默认关)、`peers[]`(`device_id`、`lan_addrs`、`host_key`、`relay`)、`stun_servers`、`fallback`。
- 状态与诊断(只读):`GET http://127.0.0.1:56431/api/mesh/status`、`GET http://127.0.0.1:56431/api/mesh/diag`(同时返回每节点最近成功拨号的载体与延迟 `dial_by_peer` 及五类流量当前链路 `traffic`)、`GET http://127.0.0.1:56431/api/mesh/identity`;仪表盘组网页可在「流量策略」段直接切换设备互访链路(`cloud` ↔ `direct`)。
- 任何组网故障(LAN 发现、打洞、STUN、出口链路、身份不一致、组网页不通):先按 `mesh-runbook` 第 ① 节顺序取证,再对号入座症状族。不要凭猜测改 mesh 配置。
- mesh 与通用 SSH 入口开关已解耦:可以只开 `customer.mesh.enable` 而不开 `customer.ssh_ingress.enable`——统一入口 56432 仍会为组网启动并监听 LAN,但关闭通用 SSH 认证(只允许 `mesh_authorized_keys` / `auto_peers`,仍需主机密钥与对端公钥);保存期校验只拦截「关闭 mesh 总开关却显式开启 `punch_enable`」的矛盾配置。

## 5. SSH 入口

- 统一入口端口 56432;配置段 `customer.ssh_ingress`(`enable` 默认关、`port`——不填或 0 表示跟随统一入口 56432,填其它值则单开专用口——以及 `authorized_keys`、`mesh_authorized_keys`、`blocked_fingerprints`、`blocked_device_ids`)。
- 管理接口:`GET http://127.0.0.1:56431/api/proxy/ssh-ingress/hostkey`(取主机公钥)、`POST http://127.0.0.1:56431/api/proxy/ssh-ingress/keygen`(生成主机密钥)、`GET http://127.0.0.1:56431/api/proxy/ssh/known-hosts`(已知主机)、`POST http://127.0.0.1:56431/api/proxy/ssh/test`(连通测试)。
- 凭据面操作(加 key、keygen、删 known_hosts)属于安全敏感动作:先向用户确认,再执行。

## 6. 远程协助

- 流程:本机用户在仪表盘发起协助申请 → 平台方的审批队列受理 → 对方经平台中继观看或操作本机终端 → 任一方结束。
- 总开关:设置 → Agent → 远程协助;关闭后不再接受新的协助申请,进行中的协助立即结束。接口:`GET http://127.0.0.1:56433/api/agent/assist/gates`、`POST http://127.0.0.1:56433/api/agent/assist/gates`。
- 会话接口:`POST http://127.0.0.1:56433/api/agent/assist/request`(发起)、`GET http://127.0.0.1:56433/api/agent/assist/session`(查询当前会话)、`POST http://127.0.0.1:56433/api/agent/assist/end`(结束)、`POST http://127.0.0.1:56433/api/agent/assist/cancel`(取消申请)、`GET http://127.0.0.1:56433/api/agent/assist/stream`(状态流);页面与终端的媒体面经 `POST http://127.0.0.1:56433/assist/service/...` 代理到平台。
- 时限:申请 5 分钟内无人受理即过期;单次协助最长 2 小时;两次发起间隔至少 60 秒。
- 协助必须由本机用户主动发起。不要替用户发起协助,除非用户明确要求。

## 7. 手机端

- 手机不直连本机:经服务端下发的远程通道驱动本机 user-agent 进程,会话、审批卡、状态跨端同步。
- 会话机制的细节见 `aliang-sessions` 技能。
- 需要用户在手机上操作的事(新开会话、切换会话、处理审批)如实说明入口,不要在本机绕行。

## 8. 红线

- 不外发凭据与密钥原文(私钥、口令、token)。
- 不绕过门禁:目标设备拒绝就是拒绝,改门禁只能由用户在目标设备上操作。
- 组网配置的修改属于人工审批动作:取证并给出结论,不自行改写 `customer.mesh`。
````

- [ ] **步骤 3:跑守护与安装器用例,确认转绿。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkills|TestProductDrift|TestEnsureProductSkillsInstalled' -count=1
  wc -l app/assets/skills/aliang-connectivity/SKILL.md
  ```

  预期:ok,全部 PASS;`wc -l` 约为 85(≤ 500)。

- [ ] **步骤 4:逐条事实核对**(结果写回本表):

  | # | 草稿里的事实 | 代码锚点(master HEAD) | 核对结果 |
  |---|---|---|---|
  | 1 | 六个 peer 工具在两个接入面上的名字 | `app/http/services/agent_peer_tools.go` 的 `AgentPeerToolEvent*`;`cmd/mcp.go` 里各工具的 `name`(`peer_exec`、`peer_transfer_file`、`peer_fetch_file`、`device_list`、`device_info`、`device_note`) | |
  | 2 | 各工具的门禁(执行:设备级门禁 + 云端 ACL + 审计;拉取/推送:门禁与授权;备注与设备信息:同账号) | `agent_peer_tools.go` 头注释「审批取舍」一段 | |
  | 3 | peer MCP 总开关与三个子键,默认开,子键不填跟随总开关 | `processor/config/types.go` 的 `PeerMCPConfig`、`EffectivePeerMCP*`、`effectivePeerMCPSub` | |
  | 4 | peer MCP 卡保存即生效;现值接口 | `app/http/handlers/agent_handler.go` 的 `HandlePeerMcp`;`SetPeerMCPRegistration` → `syncPeerMCPConfigInMemory` | |
  | 5 | 设备级门禁两项(跨设备执行、文件传输),默认开(2026-11-26),本机生效、换绑后回落关闭,真值在服务端 | `app/website/src/i18n/zh.js` 的 `settings_peerExecTitle`、`settings_peerTransferTitle`、`peerGates_rebindHint`、`peerGates_defaultFlipHint` 及其上方注释;`HandlePeerGates` | |
  | 6 | 按设备授权三个 scope(执行 / 拉取 / 推送),推送默认拒绝,撤销立即生效含在途传输 | `app/website/src/i18n/zh.js` 的 `peerGrants_*`;`HandlePeerGrants` | |
  | 7 | 底层 HTTP 面五条 | `app/agentruntime/server.go` 的 peer 路由 | |
  | 8 | 双向统一入口 `peer.transfer_file` / `peer_transfer_file`(二选一、省略侧为本机)与已废弃拉取别名 `peer.fetch_file` / `peer_fetch_file`;收件箱;直连优先、不通落中继;打洞默认开 | `cmd/mcp.go:427-468`(`peer_transfer_file` 与 `[deprecated]` `peer_fetch_file`);`app/http/services/agent_peer_tools.go:1359-1395`;`app/http/services/agent_transfer_inbox.go`;`MeshConfig.PunchEnable` 的注释 | |
  | 9 | `customer.mesh` 的字段与默认(`punch_enable` 默认开、`auto_peers` 默认关) | `processor/config/types.go` 的 `MeshConfig`、`MeshPeer` | |
  | 10 | 组网三个只读状态接口 | `app/http/routes/routes.go` 的 `/api/mesh/*` | |
  | 11 | mesh 与通用 SSH 入口已解耦(DEBT-03):只开 mesh 照起 56432 且 `BareAuthDisabled: true`,校验只拦 `!mesh && punch_enable` | `processor/config/types.go:1122-1160`(`MeshEffectivelyEnabled`、`ValidateMeshDependency`);`app/http/services/customer_config_service.go:280-304,447` | |
  | 12 | SSH 入口走统一入口 56432;`port` 不填或 0 跟随统一口;配置段字段;四个管理接口 | `processor/config/types.go` 的 `SSHIngressConfig`;`customer_config_service.go` 的专用口哨兵映射注释;`app/mesh/ingressfwd/forward.go` 与 `app/mesh/lanbeacon/beacon.go` 的注释;`app/http/routes/routes.go` 的 `/api/proxy/ssh*` | |
  | 13 | 远程协助的流程与总开关语义(关闭后不再接受新申请、进行中的立即结束) | `app/http/services/agent_remote_assist.go` 头注释;`app/website/src/i18n/zh.js` 的 `assistGates_desc`;`app/http/handlers/agent_handler_assist.go` | |
  | 14 | 协助的七个接口与 `/assist/service/...` 媒体面 | `app/agentruntime/server.go` 的 assist 路由 | |
  | 15 | 时限:申请 5 分钟过期、单次最长 2 小时、发起间隔 60 秒 | `agent_remote_assist.go` 的 `assistPendingExpiry`、`assistDurationCap`、`assistRequestCooldown` | |
  | 16 | 手机端经服务端下发的远程通道驱动本机,不直连 | `app/http/models/agent_protocol.go` 的远程帧常量;`app/http/services/agent_remote_ws*.go`——须亲自核一遍 | |

- [ ] **步骤 5:按核对结果修订并复跑步骤 3 的命令**(预期 ok)。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/assets/skills/aliang-connectivity/SKILL.md`、`app/http/services/product_skills_drift_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  文档:产品技能 aliang-connectivity——组网、设备互访、SSH 入口、文件传输、远程协助与手机端的能力地图

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 16: 技能内容:aliang-troubleshooting 与必备集合收口

撰写 `aliang-troubleshooting`:排障入口、本机状态接口、日志位置、症状到入口的对照,并写明「说自己做不到之前先查这里」(spec §5.1)。这是最后一个内容任务:把必备集合补齐后,漂移守护从「空转通过」变成全覆盖。

**Files:**
- Create: `app/assets/skills/aliang-troubleshooting/SKILL.md`
- Test: `app/http/services/product_skills_drift_test.go`(`productSkillsRequiredSkills` 追加最后一项)

- [ ] **步骤 1:先写失败的测试。** 必备集合改为(spec §5.1 的五个主题技能加既有的 `mesh-runbook`):

  ```go
  var productSkillsRequiredSkills = []string{
  	"mesh-runbook",
  	"aliang-mcp",
  	"aliang-settings",
  	"aliang-sessions",
  	"aliang-connectivity",
  	"aliang-troubleshooting",
  }
  ```

  ```bash
  go test ./app/http/services/ -run 'TestProductSkillsRequiredSetPresent' -count=1
  ```

  预期:FAIL,信息 `嵌入集缺产品技能 aliang-troubleshooting`。

- [ ] **步骤 2:新建 `app/assets/skills/aliang-troubleshooting/SKILL.md`**(完整草稿;LF 换行、UTF-8 无 BOM、末尾保留一个换行):

````markdown
---
name: aliang-troubleshooting
description: 本 agent 自身出问题时的排障入口(Aliang Agent,用户也称 aliangcode)：进程活性自检、状态接口、日志位置,以及症状到排查入口的对照。用户说 agent 不工作、装不上 MCP、连不上设备,或你准备说「我做不到」之前,先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-troubleshooting:本 agent 的排障入口

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/agentruntime/server.go`(user-agent 的路由表与启动顺序)、`app/http/routes/routes.go`(core 的路由表)、`internal/runtimepath/runtimepath.go`(数据与日志目录)、`app/http/services/agent_integrations.go`(集成报告)、`app/http/services/agent_service.go` 的 `Status`(agent 状态)。

## 0. 铁律:说自己做不到之前先查这里

「做不到」「没有这个功能」之前,先按本文查一遍状态接口与对应指南。多数「做不到」其实是:总闸关着、门禁没开、指南没读到、或进程没起来。

## 1. 进程与端口

| 端口 | 归属 | 探活 |
|---|---|---|
| 56431 | core(仪表盘与管理面,SYSTEM / root 身份) | `GET http://127.0.0.1:56431/api/health` |
| 56433 | user-agent(跑 AI 会话、MCP 注册表、设备互访的本机口) | `GET http://127.0.0.1:56433/api/agent/status` |
| 56432 | 统一入口(HTTP 代理、SSH 入口与组网 LAN 载体共用,按协议分派) | 不用 HTTP 探活 |
| 56430 | 守卫口 | 探活别打,也不要当仪表盘 |
| 56440 | 组网 beacon 的 UDP 广播口 | — |

自检顺序(固定,勿跳步):

1. 两个端口各发一次短超时探活(如 2 秒)。两个都超时 = 机器上的服务整体没起;只有 56433 超时 = user-agent 进程没起或已退出,此时会话、MCP 注册、设备互访全部不可用,先解决进程问题,不做配置修复。
2. 56433 活着:读 `GET http://127.0.0.1:56433/api/agent/status` 的返回,看设备身份、连接状态与启用状态。
3. 需要判断服务安装形态时看 `GET http://127.0.0.1:56431/api/system/service/status`。

## 2. 状态接口(全部只读)

| 想知道什么 | 接口 |
|---|---|
| user-agent 是否在线、设备身份、启用与连接状态 | `GET http://127.0.0.1:56433/api/agent/status` |
| 本机 MCP 与技能清单,以及对 AliangCode 内核是否生效 | `GET http://127.0.0.1:56433/api/agent/integrations` |
| 正在运行的会话与终端 | `GET http://127.0.0.1:56433/api/agent/runtime-sessions` |
| OpenViking 接线状态与沉淀计数 | `GET http://127.0.0.1:56433/api/agent/openviking/status` |
| 整体运行概况 | `GET http://127.0.0.1:56431/api/status/summary` |
| 组网聚合诊断 | `GET http://127.0.0.1:56431/api/mesh/diag` |
| 本机内核能力矩阵(可发起/仅检测) | `GET http://127.0.0.1:56431/api/agent/capabilities` |

`integrations` 读取失败、提示「设备 agent 可能未运行」时,回到第 1 节判进程存活,不要在死进程上做配置修复。

## 3. 日志

| 日志 | 位置 | 说明 |
|---|---|---|
| user-agent 进程日志 | `~/.aliang/agent/agent.log`(轮转;兜底 `agent-fallback.log`) | AI 会话、MCP 建连、技能安装、设备互访都在这里 |
| core 日志 | 仪表盘「日志」页(内存缓冲),文件为 cache 目录 `logs/` 下的 `aliang_core.log` | 缓冲入口:`GET http://127.0.0.1:56431/api/logs?limit=500`;调级别:`POST http://127.0.0.1:56431/api/logs/level` |
| 会话日志 | `~/.aliang/ai-sessions/<session_id>.jsonl` | 见 `aliang-sessions` |

- 服务形态(SYSTEM / root 守护进程)下 core 的数据与日志目录不是 `~/.aliang`,以 `internal/runtimepath` 的 `CoreDataDir` / `CoreLogDir` 为准(环境变量 `ALIANG_DATA_DIR`、`ALIANG_LOG_DIR` 可覆盖)。
- 排查时按关键字过滤(如 `[AGENT-BOOT]`、`product-skills`、`agentcore-mcp`),不要整包倾倒日志;日志里可能含路径与标识,引用时只取相关行。

## 4. 症状 → 排查入口

| 症状 | 先查 | 再读 |
|---|---|---|
| 「设备 agent 可能未运行」 | 第 1 节探活;56433 是否在听 | — |
| 想装 MCP、装了没生效、工具没出现 | `integrations` 里该 server 的内核状态(已注入 / 已关总闸 / 未采集) | `aliang-mcp` |
| 技能没出现、产品指南读不到 | `integrations` 的技能段是否「已关总闸」;`~/.claude/skills/aliang-*` 是否存在 | `aliang-settings` 第 3、6 节 |
| 设置保存后不生效 | 是哪张卡:是否属于「要等 user-agent 重启」的键 | `aliang-settings` 第 2 节 |
| 记忆不工作 | `memory_enabled` 现值;OpenViking 看 `openviking/status` 的状态与计数 | `aliang-settings` 第 5 节 |
| 模型不回复、限流、端点报错 | 对端点发一次测试:`POST http://127.0.0.1:56431/api/endpoints/<id>/test` | `aliang-settings` 第 7 节 |
| 会话不在清单里、续接失败、线程忙 | `runtime-sessions` 与会话详情 | `aliang-sessions` |
| 跨设备执行被拒、传输失败 | 对端门禁与授权;`GET http://127.0.0.1:56433/api/agent/peer/gates` | `aliang-connectivity` 第 2、3 节 |
| 组网不通、LAN 发现不到、打洞失败 | `GET http://127.0.0.1:56431/api/mesh/status` 三真值 | `mesh-runbook` |
| 远程协助发起不了 | 协助总开关:`GET http://127.0.0.1:56433/api/agent/assist/gates` | `aliang-connectivity` 第 6 节 |
| SSH 连不上本机 | 56432 是否在听;`customer.ssh_ingress` 是否启用、是否有 key | `aliang-connectivity` 第 5 节 |

## 5. 回答用户的纪律

- 先给结论与证据(哪个接口返回了什么),再给动作;动作分清「用户在界面上点」与「你可以代做」。
- 配置面的写操作(改开关、改门禁、改组网配置)由用户决定;你负责取证与说明。
- 查完仍无法解决时,如实说明查了什么、卡在哪一步,并给出日志里相关的行,不编造原因。
````

- [ ] **步骤 3:跑全套守护,确认六个技能全覆盖且转绿。**

  ```bash
  go test ./app/http/services/ -run 'TestProductSkills|TestProductDrift|TestEnsureProductSkillsInstalled|TestLoadProductSkills' -count=1 -v 2>&1 | grep -E '^(--- (PASS|FAIL)|FAIL|ok)|尚无'
  wc -l app/assets/skills/*/SKILL.md app/assets/skills/aliang-mcp/reference/registry-api.md
  ```

  预期:全部 `--- PASS`;输出里不再有「尚无 aliang-* 技能」;`wc -l` 列出 7 个文件,全部 ≤ 500。

- [ ] **步骤 4:逐条事实核对**(结果写回本表):

  | # | 草稿里的事实 | 代码锚点(master HEAD) | 核对结果 |
  |---|---|---|---|
  | 1 | 端口归属:56431 core / 56433 user-agent / 56432 统一入口 / 56430 守卫口 / 56440 beacon | `processor/config/defaults.go` 的 `DefaultManagementAddr`、`DefaultUserAgentAddr`、`DefaultHTTPProxyAddr`;`internal/singleinstance/guard.go` 的 `GuardAddr`;`app/tunnel/mesh_assembly.go`(beacon 与 LAN 载体收编的注释);`app/assets/skills/mesh-runbook/SKILL.md` 的端口表 | |
  | 2 | 两个探活接口 | `app/http/routes/routes.go` 的 `/api/health`;`app/agentruntime/server.go` 的 `/api/agent/status` | |
  | 3 | 状态接口(状态、集成报告、运行中会话、OpenViking、整体概况、组网诊断、服务形态) | 两张路由表里对应的三条 core 路由与四条 runtime 路由 | |
  | 4 | 「设备 agent 可能未运行」的提示与集成报告的状态词 | `app/website/src/i18n/zh.js` 的 `agent_integrations_loadFailed`、`agent_integrations_kernel*`;`app/http/services/agent_integrations.go:42-48` 的 `agentIntegrationKernel*` 常量(`agentIntegrationKernelInjected` / `Disabled` / `NotCollected`) | |
  | 5 | user-agent 日志在 `~/.aliang/agent/agent.log`(兜底 `agent-fallback.log`) | `app/agentruntime/manager.go` 的 `openAgentLogWriter`、`openAgentFallbackLogFile` | |
  | 6 | core 日志文件名与目录(用户态在 cache 目录的 `logs/`,守护进程形态另有目录,环境变量可覆盖) | `common/logger/config.go` 的 `DefaultLogConfig`;`internal/runtimepath/runtimepath.go` 的 `CoreLogDir`、`CoreDataDir` | |
  | 7 | 日志缓冲入口与调级别接口 | `app/http/routes/routes.go` 的 `/api/logs`、`/api/logs/level` | |
  | 8 | 症状对照表每一行的指向 | 逐行核:总闸重启(批次 1 之前的既有行为)、记忆、端点测试 `POST /api/endpoints/<id>/test`、会话、门禁、mesh 三真值、协助总开关、SSH 入口 | |
  | 9 | 自检顺序(两个端口都超时 / 只有 56433 超时的归因) | 与 `mesh-runbook` 第 ① 节第 1 步的口径一致 | |

- [ ] **步骤 5:按核对结果修订并复跑步骤 3 的命令**(预期 ok)。

- [ ] **步骤 6:提交检查点(等站长明示后再提交)。**
  涉及文件:`app/assets/skills/aliang-troubleshooting/SKILL.md`、`app/http/services/product_skills_drift_test.go`。拟用提交信息:

  ```bash
  git commit -m "$(cat <<'EOF'
  文档:产品技能 aliang-troubleshooting——排障入口、状态接口、日志位置与症状对照,必备技能集合收口

  🤖 Generated with [Claude Code](https://claude.com/claude-code)

  Co-Authored-By: Claude Sonnet 4.5 <noreply@anthropic.com>
  EOF
  )"
  ```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

---

### Task 17: 全量回归与既有用例复核

本任务只做验证,不修改文件;发现问题回到对应任务修复后从这里重跑。

**Files:** 无(只读验证)。

- [ ] **步骤 1:格式与静态检查。**

  ```bash
  gofmt -l app/embed.go app/agentruntime/server.go \
    app/http/services/product_skills_installer.go \
    app/http/services/mesh_runbook_installer.go \
    app/http/services/agent_slash_commands.go \
    app/http/services/agent_peer_mcp.go \
    app/http/services/product_knowledge_prompt.go \
    app/http/services/agent_ai_agentcore.go \
    app/http/services/agent_ai_tool.go \
    app/http/services/product_skills_installer_test.go \
    app/http/services/product_skills_marker_test.go \
    app/http/services/product_skills_codex_docs_test.go \
    app/http/services/agent_peer_mcp_atomic_test.go \
    app/http/services/product_knowledge_prompt_test.go \
    app/http/services/product_skills_drift_test.go \
    app/http/services/agent_ai_tool_policy_goos_test.go
  go vet ./...
  go build ./...
  ```

  预期:三条命令都没有输出(`gofmt -l` 的输出必须为空)。`go vet` 若有输出,逐条确认不是本批文件引入的才可放行。

- [ ] **步骤 2:本批直接触及的包。**

  ```bash
  go test ./app/ ./app/agentruntime/ ./app/http/handlers/ ./app/http/routes/ -count=1
  ```

  预期:`./app/`、`./app/http/handlers/`、`./app/http/routes/` 都 `ok`;`./app/agentruntime/` 仅允许预存红 `TestAgentRouteParityBetweenCoreAndUserAgent`(`/api/agent/capabilities`,见执行前置第 6 条),若出现其它失败则视为本批引入。

- [ ] **步骤 3:services 包全量(约 4 分钟)。**

  ```bash
  go test ./app/http/services/ -count=1
  ```

  预期:`ok aliang.one/nursorgate/app/http/services`。出现失败时先单独复跑确认(`go test ./app/http/services/ -run '<用例名>' -count=1`):与本批文件无关、单独复跑又通过的属预存偶发项,记下用例名后汇报;不要为了让它绿去改无关代码。

- [ ] **步骤 4:整仓 Go 测试,与干净基线对比失败的包。**

  ```bash
  go test ./... -count=1 2>&1 | grep -E '^FAIL' | sort > /tmp/pk-head-fail.txt
  BASE_WT=/Users/mac/MyProgram/GoProgram/nursor/alianggate/.worktrees/pk-base
  git worktree remove --force "$BASE_WT" 2>/dev/null || rm -rf "$BASE_WT"  # 上次执行中断可能留下残留,先清掉
  git worktree add --detach "$BASE_WT" origin/master
  mkdir -p "$BASE_WT/app/website" && cp -R app/website/dist "$BASE_WT/app/website/dist"
  (cd "$BASE_WT" && go test ./... -count=1 2>&1 | grep -E '^FAIL' | sort > /tmp/pk-base-fail.txt)
  git worktree remove --force "$BASE_WT"
  diff /tmp/pk-base-fail.txt /tmp/pk-head-fail.txt
  ```

  预期:`diff` 无输出(本批没有引入新的失败包;origin/master 预存红的 `app/agentruntime` 两边对称抵消)。基线里本来就红的包不属本批,原样记录上报。说明:基线工作树建在 `.worktrees/pk-base`(不放 `/tmp`)并用 `--detach origin/master`;基线里同样要补 `app/website/dist`(见执行前置第 3 条)。`git worktree add/remove` 只管理工作树,不产生提交。

- [ ] **步骤 5:前端与 PhoneServer。** 本批不改前端与 PhoneServer,以下命令用于确认工作区整体健康;失败属预存问题,记录并汇报。

  注意:`app/website/node_modules` 被 `.gitignore` 忽略,隔离 worktree 按「执行前置」第 3 条只拷入了 `app/website/dist`,缺少依赖直接跑 `vitest` / `vite` 会失败。先在 worktree 的 `app/website` 准备好 `node_modules`(可离线软链主工作树的 `node_modules`,若软链下 Vite/Vitest 解析路径异常再改跑 `npm ci`);另 `npm run build` 会重新生成并覆写 worktree 里的 `app/website/dist`(本批未改前端,构建成功时产物与主工作树等价,后续 Go 测试仍可直接编译;若构建失败清掉了 `dist`,复跑 Go 测试前须按「执行前置」第 3 条重新拷入):

  ```bash
  cd /Users/mac/MyProgram/GoProgram/nursor/alianggate/.worktrees/product-knowledge/app/website
  [ -e node_modules ] || ln -s /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/website/node_modules node_modules
  # 若软链导致模块解析异常,删去软链改用: rm -f node_modules && npm ci
  npx vitest run src/i18n/i18n.test.js
  npm test
  npm run build
  ```

  预期:i18n 键集相等测试通过;`npm test` 全部通过;`npm run build` 以 `built in` 收尾。PhoneServer:

  ```bash
  cd /Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer && npm run typecheck && npm test
  ```

  预期:typecheck 无错误输出,vitest 全部通过。

- [ ] **步骤 6:既有用例复核清单(spec §8)。**

  ```bash
  cd /Users/mac/MyProgram/GoProgram/nursor/alianggate/.worktrees/product-knowledge
  git diff origin/master -- app/http/services/mesh_runbook_installer_test.go
  git diff origin/master -- app/http/services/agent_ai_tool_policy_goos_test.go
  git diff origin/master -- app/http/services/agent_approval_hook_guard_test.go
  go test ./app/http/services/ -run 'TestMeshRunbook|TestWithAgentReadOnlyPolicy|TestWithGoalTaskReportSystemPrompt|TestClaudeApprovalHookSettings|TestAgentCoreSystemPrompt|TestProductSkills|TestProductDrift|TestProductKnowledge|TestClaudeAppendSystemPrompt|TestClaudeToolAppendSystemPrompt|TestCodexAgentDocs|TestApplyCodexAgentDocs|TestBuildCodexAgentDocsBlock|TestEnsureCodexAgentDocs|TestEnsureProductSkillsInstalled|TestAgentRuntimeBootInstallsProductSkills|TestLoadProductSkills|TestWritePeerMCPFileAtomicMode|TestHasProductMarker|TestParseSlashFrontmatterBytes' -count=1
  git diff --stat origin/master
  git status -s
  ```

  预期:
  - 第一条 `git diff` 无输出(`TestMeshRunbookEndpointDrift` 与其余 7 个 runbook 用例所在文件一行未改);
  - 第二条只有 `TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags` 里一行期望值的变化;
  - 第三条无输出(Windows shim 护栏的既有用例未改);
  - `go test` ok;
  - `git diff --stat origin/master`(已追踪文件的修改)与 `git status -s`(若存在尚未提交的新建文件)合起来列出的全部文件与「文件结构清单」一致,没有计划外文件(`app/website/dist` 与 `app/website/node_modules` 已在 `.gitignore` 中,不会出现在 `git status -s`)。

- [ ] **步骤 7:收尾检查点(等站长明示后再提交)。**
  本任务不产生改动。全部验证通过后向站长汇报:各任务的提交检查点已就绪、全量回归结果、以及「给站长的待确认事项」里需要拍板的条目。**未经明示不执行任何 `git commit` / `git merge` / `git push`。**

---

## 计划自验记录

本计划里的全部 Go 代码与技能草稿,已在一份临时工作树里(master HEAD `4a5b1c25`,拷入 `app/website/dist`)按最终形态整体落地并验证过。该工作树(`git worktree add --detach /tmp/pk-verify`)里**没有任何提交**,主工作树的源码一行未动(其 worktree 登记随后已 prune 清理)。

验证结果:

- `gofmt -l` 对本批全部 Go 文件无输出;`go vet ./...` 无输出;`go build ./...` 通过;
- `go test ./app/http/services/ -count=1` 全量通过(约 250 秒),其中 spec §8 列举的新用例全部 PASS,既有 8 个 runbook 用例与 `TestWithGoalTaskReportSystemPromptAugmentsClaude` 等未被波及;
- `go test ./app/ ./app/agentruntime/ ./app/http/handlers/ ./app/http/routes/ ./processor/config/ -count=1` 通过;
- argv 预算实测:`argv=4373 settings=315 identity=750 total=5723 budget=7168`;codex 托管块用六个技能加 60 字符的 home 实测约 2.25 KB(上限 3 KB)。

这只证明「照初版计划落地能编译、能过测试」;技能正文里的事实仍须按各内容任务的核对表逐条对照代码(spec §8「内容核对」)。其后按计划评审意见补做的修订(Task 3/6/7/11 的测试加固与 `applyCodexAgentDocs` / `ensureProductSkillsInstalledFromFS` 守卫、Task 12 的响应信封与并发建连口径、Task 13–15 锚点/表述修正、Task 17 前端依赖与 `git status -s` 核对)已逐条对照 master HEAD `4a5b1c25` 源码核实,执行阶段在 worktree 内按各任务 TDD 步骤跑测验证。整仓 `go test ./...`、前端与 PhoneServer 的命令未在自验里执行,留给 Task 17。

## 给站长的待确认事项

以下几处是 spec 未写明、或 spec 与代码事实之间存在出入的地方。计划里没有自行发明——都给了默认处理,请拍板:

1. **`parseSlashFrontmatter` 的字节版重构触及 spec §6 文件清单之外的文件。** spec §5.5 要求守护「用注入侧同一个解析器」,而安装器要从嵌入内容取 `description` 建 codex 索引,没有磁盘文件可读。默认处理(Task 2):把 `parseSlashFrontmatter` 拆成「读文件 + 解析字节」两段,解析逻辑逐字不动,既有调用方零变化。若不同意,备选是安装器自写一份 description 提取(会出现两份解析逻辑,不推荐)。

2. **技能文件的临时文件名不带 `.tmp` 后缀。** spec §5.4 只要求「同目录随机名临时文件(`os.CreateTemp`)」。既有用例 `TestMeshRunbookEndpointDrift` 所在文件里的 `TestMeshRunbookInstallerContentChangedReplaces` 把 `.tmp` 扩展名当残骸断言,而 spec 要求该文件的 8 个用例不动,所以 Task 3 的临时名用了 `.aliang-docs-*`。请确认可接受。

3. **多了一个测试缝 `productSkillWriteFile`。** spec §5.4 列的可注入项是 FS、技能清单与描述输入;为了断言「`SKILL.md` 最后写」与「入口写失败不留半截技能」(spec §8 的两条用例),Task 3 加了一个写函数注入点(生产恒为原子写)。若不希望有这个缝,这两条用例只能靠代码评审保证。

4. **路由守护对「同一 pattern 多行注册」的处理,spec 没有写明。** runtime 表里 `GET /api/listeners` 与 `POST /api/listeners` 是两行注册,剥掉方法前缀后是同一个 pattern;core 表里 `PUT /api/quick-setup/combos/{id}` 会同时从前缀和参数列表各得到一次 PUT。默认处理(Task 11):按 pattern 合并、方法集取并集;一条记法同时命中多条 pattern 时,任一条允许该方法即通过(与 ServeMux「取最具体的那条」的真实行为一致,例:`GET /api/agent/memory/projects` 与 `PUT /api/agent/memory/{id}`)。若希望更严(例如必须命中带方法前缀的那条),需要站长明确规则。

5. **`aliang-settings` 如实写了「设置保存后要等 user-agent 进程重启才生效」,与设置页提示「保存后下一个回合生效,无需重启」不符。** 依据是代码事实:保存只更新 core 进程内存(`customer_config_service.go`),user-agent 进程只在启动时读配置(`cmd/agent.go`);批次 1 spec 也把「其余 agentcore 开关重启才生效」列为平台级既有缺陷。指南按代码事实写(Task 13,核对表第 4、6 条)。若站长计划在同期修掉这个缺陷,这一节需要同步改——请知悉。

6. **批次 1 是否已合入,决定 `aliang-settings` 里两句话的措辞。** 截至本计划撰写时(master HEAD `4a5b1c25`)批次 1 尚未合入。Task 13 步骤 0 给了两种写法;请确认两批是否同版发布。

7. **日志级别没有测试断言。** spec §5.4、§7 规定了 Info / Warn 的级别(例如 `.codex` 不存在为 Info、技能安装侧只打一条 Info),但仓内没有 logger 断言缝,既有测试也从不断言日志文本。计划里的用例只断言文件状态;日志级别靠 Task 17 的代码评审核对。若需要机器守护,要另立 logger 注入缝(不在本批范围)。

8. **嵌入变量命名。** spec §5.4 只写了「`app/embed.go` 把单文件嵌入改为 `//go:embed all:assets/skills`」,没有给变量名。计划命名 `ProductSkillsFS`,并删除只剩零引用的 `MeshRunbookSKILL`。

9. **验收第 4 条(codex 行为)不过时的处置。** 已按 spec 写进「装机验收」:停下回到站长拍板;计划内没有自动改走 `thread/start` 的 `developerInstructions` 的分支。

## spec §8 测试要求 → 任务追溯

| spec §8 的测试要求 | 落在哪个任务 |
|---|---|
| 安装器:全新安装(多文件,`SKILL.md` 最后写)、升级单文件更新、不删除、预检三类零写入、建目录失败零写入、符号链接五形态、点文件跳过、同名用户技能跳过、带标记旧文件覆盖、mesh-runbook 存量覆盖、总闸关闭、幂等、薄包装与其 8 个既有测试 | Task 3、Task 4(`TestMeshRunbook*` 既有 8 个在 Task 3 步骤 5 复跑) |
| 产品标记判定(两种角色的正反例、CRLF、BOM) | Task 2(`productMarkerFixtures`),Task 11 复用 |
| codex 托管块:创建、三种原文件形态的追加与摘除还原、空内容组合用例、只换块、与其它托管块共存、标记四种异常、幂等、关闸摘除/不建文件、关闸下符号链接与非 UTF-8、`.codex` 不存在/不是目录/是软链、`AGENTS.md` 是软链、非 UTF-8、override、自检拒写、临时文件写失败、块尾换行被去掉后补回 | Task 6(纯函数)、Task 7(落盘编排) |
| 身份块:agentcore 含身份块且逐字节一致;claude 参数中身份块在前、单个空格接 option 提示、goal 追加仍在其后 | Task 8(claude 一侧)、Task 9(agentcore 一侧) |
| Windows shim 护栏(字符集并集、无换行)与 argv 预算(上限 7168) | Task 8 |
| 带权限的原子写入口:perm 只作用于新建文件、旧入口逐字节一致 | Task 5 |
| 既有用例改写 `TestWithAgentReadOnlyPolicyStdinPromptNoTrailingFlags` | Task 8 步骤 5 |
| 漂移守护三项,每项通过与失败两面 | Task 11;必备集合由 Task 12–16 逐步钉死 |
| `TestMeshRunbookEndpointDrift` 保持不变并继续通过 | Task 10 步骤 4、Task 17 步骤 6 |

## 全量回归

全部在 worktree 根目录执行,前提是 worktree 已按「执行前置」准备好 `app/website/dist`(与 Task 17 步骤 1–5 相同,汇总在此):

```bash
gofmt -l app/embed.go app/agentruntime/server.go app/http/services/product_*.go app/http/services/mesh_runbook_installer.go app/http/services/agent_slash_commands.go app/http/services/agent_peer_mcp.go app/http/services/agent_peer_mcp_atomic_test.go app/http/services/agent_ai_agentcore.go app/http/services/agent_ai_tool.go app/http/services/agent_ai_tool_policy_goos_test.go
go vet ./...
go build ./...
go test ./app/ ./app/agentruntime/ ./app/http/handlers/ ./app/http/routes/ -count=1
go test ./app/http/services/ -count=1
go test ./... -count=1 2>&1 | grep -E '^FAIL' | sort
```

预期:本批触及文件的 `gofmt -l` 无输出(仓内预存漂移文件按执行前置第 6 条忽略);`go vet` 无本批引入的告警;`go build` 无输出;`./app/`、`./app/http/handlers/`、`./app/http/routes/` 与 services 包都 `ok`;`./app/agentruntime/` 仅允许 origin/master 预存红 `TestAgentRouteParityBetweenCoreAndUserAgent`(`/api/agent/capabilities`);最后一条列出的失败包与干净 `origin/master` 基线一致(本批不引入新的失败包)。

```bash
cd /Users/mac/MyProgram/GoProgram/nursor/alianggate/.worktrees/product-knowledge/app/website
[ -e node_modules ] || ln -s /Users/mac/MyProgram/GoProgram/nursor/alianggate/app/website/node_modules node_modules
# 若软链导致模块解析异常,删去软链改用: rm -f node_modules && npm ci
npx vitest run src/i18n/i18n.test.js
npm test
npm run build
```

预期:i18n 键集测试通过,`npm test` 全部通过,`npm run build` 以 `built in` 收尾(本批不改前端,这三条是整体健康检查;注意 `npm run build` 会覆写 worktree 里的 `app/website/dist`,若构建失败清掉了 `dist`,复跑 Go 测试前须按「执行前置」第 3 条重新拷入)。

```bash
cd /Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer && npm run typecheck && npm test
```

预期:typecheck 无错误输出,vitest 全部通过(本批不改该仓)。

## 装机验收(手工,不在本计划内自动执行)

以下六条原样取自 spec §8 的「装机验收」,由站长在装机后手工执行:

1. 仪表盘 aliangcode 新会话:「你能给自己的 aliangcode 装一个 context7 的 mcp 吗?」→ 模型不再寻找 aliangcode 程序;先读 `aliang-mcp/SKILL.md`;给出或执行正确的注册调用;说明会弹审批、下一条消息生效。
2. 「怎么关掉记忆」「审批模式是什么意思」→ 读 `aliang-settings` 后准确回答。
3. claude CLI 内核对同样的问题同样能答(在服务端下发了 `claude_remote_policy` 且生效档位为 sanitized 或 full、claude CLI 版本探测成功且 ≥ 2.1.268、且没有发生档位降级的部署上做;其余情形见 §5.7 已知边界五)。
4. `~/.codex/AGENTS.md` 出现托管块,原有字节前缀不变、与文件里已有的 CodeGraph 托管块互不覆盖;**codex 内核**新会话问装 MCP → 确认它先读到 `SKILL.md`(这条同时验证两个前提:app-server 在沙箱下加载全局 `AGENTS.md`,且沙箱允许读 `~/.claude/skills/`);app-server 的只读 run(`thread/start` 加 read-only 沙箱)同样验一次能读到——只读 run 只有一个来源:goal 任务的 fork 探索会话(`is_goal_fork`),验收时走一次;`codex exec` 只在 app-server 不可用的旧版 codex-cli 上才可达,有这种环境时再补验;用户在自己的仓库里直接跑 codex 问「怎么给 codex 加 MCP」→ 不被托管块带偏。至少在一台 Windows 真机上跑一次 codex 行为验收。**这条不过就停下,回到站长拍板下一步**(可选方案之一是 `thread/start` 的 `developerInstructions`:协议已支持,运行语义未验证;它偏离已批准的投递方式,不作为计划内的自动分支)。
5. Windows 上的 claude 内核冒烟(含 goal 模式):身份块经 `.cmd` shim 进入 argv,确认回答正常、参数没有被 cmd.exe 截断或改写。
6. 在 LQ 同类的 Windows 设备上重放事故原话,不再出现「没有找到 aliangcode 命令」一类回答;有 Linux 设备时补一次文件布局冒烟。
