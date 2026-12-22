# OpenViking 删除后重铸(PhoneServer 配套)Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让「删除云端记忆」之后账号能自动重新接线——purge 把凭据行置为「待重铸」并换新一代 user id,credential 路由对该行重铸新 key(spec `2026-12-06-openviking-batch1-wiring-visibility-design.md` §5.8 的 PhoneServer 部分,对应目标 G6)。

**Architecture:** 存储层加三条带条件的语句(置待重铸 / 条件写回 / 排除本用户的占用查询),sqlite 与 postgres 两个驱动各实现一份,`Store` 类型由 sqlite 方法面自动派生。purge 路由在 Admin DELETE 被接受后做条件更新,影响 0 行时重读分辨「已是待重铸 → 幂等成功 / 期间已被重铸 → 409」。credential 路由对「有行但 key 为空」的行先逐个候选查占用、在内存里推进候选 id,再铸 key 并做一次带条件的 UPDATE;影响 0 行则丢弃本次 key 重走主流程,至多 3 次,超出 409。

**Tech Stack:** TypeScript(ESM / NodeNext)+ Express(AliangPhoneServer)、DAO 双驱动(better-sqlite3 同步 / pg 异步)、vitest 4(内存 SQLite 真驱动 + mock `pg.Pool`)。

---

## 执行记录(2026-12-13)

**执行结果**:分支 `feat/openviking-purge-remint`(基线 `a0abcf5`),终态 `c2c9c5f`,4 个提交,每个任务各一个检查点,均通过规格符合性评审与代码质量评审,零修订。全量回归全绿(`npm run typecheck`、`npm test` 439 passed / 3925 passed、`npm run build`、`npm run contract:agent` 38 samples),未触发已知 flake;整体终审通过。**2026-12-22 经站长明示(「先提交+本地合并」)已合入本地 `main`**:合并提交 `f4afee6`(`--no-ff`,基点 `a0abcf5`,与 `main` 零冲突);**未 push、未部署**。合并后复跑:`npm run typecheck`、`npm run build`、`npm run contract:agent` 通过;`npm test` 449 文件 / 4005 用例全过——另两次整包运行各出现过 1–2 条顺序相关偶发(`server/test/transfer/service.test.ts` 的 uploader_busy 时钟偶发;`server/test/tool-registry-service-users.test.ts` 的 401 用例在整包负载下偶发),单独复跑均过,与本分支无关。

**执行方式与下文不同之处**:子代理按授权提交了检查点;之后的 alianggate 两批改为「子代理不提交、主会话提交」。

**部署提醒**:`main` 已前进到 `576f98f`(已发 `v1.0.118`),与本分支 11 个文件零重叠;发布时 tag 顺延到 `v1.0.119`,且必须先于 OpenViking 批次 1 的 agent 出包(线上的 purge 路由仍是会打死账号的那版)。

## 0. 执行前置(开工前逐条核对)

1. **仓库与基线。** 本计划只动 **AliangPhoneServer**:`/Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer`(TypeScript / express;与 alianggate 是两个仓,计划文件放在 alianggate 只是跨仓计划的存放惯例)。该仓默认分支叫 `main`(不是 master)。**本计划全部行号 = `main` HEAD `a0abcf5`(2026-12-06 核对,当时工作树干净);执行时一律以函数名 / 方法名定位,行号只用来快速跳转。**

2. **在独立 git worktree 里做**(不碰主工作树——站长与并行会话都在主工作树上工作):

   ```bash
   cd /Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer
   git status --short            # 期望:空(主工作树干净;非空也不影响 worktree,但在汇报里提一句)
   git rev-parse --short main    # 期望:a0abcf5;若 main 已前进,行号按函数名重新定位
   git worktree add -b feat/openviking-purge-remint .worktrees/openviking-remint main
   ln -s /Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer/node_modules .worktrees/openviking-remint/node_modules
   cd .worktrees/openviking-remint
   ```

   `.worktrees/` 与软链形态的 `node_modules` 都已在仓内 `.gitignore` 里。**不要 `npm install`**——主工作树的依赖直接复用(含已编译的 better-sqlite3 原生模块)。建 worktree、建分支不产生提交,可直接执行;此后的 **commit / merge / push / tag 一律等站长明示**(每个任务末尾的「提交检查点」)。

3. **基线核对**(在 worktree 根目录):

   ```bash
   npx vitest run server/test/openvikingPurgeRoutes.wire.test.ts server/test/openvikingCredentialRoute.wire.test.ts server/test/openvikingCredentialRoutes.test.ts
   npm run typecheck
   ```

   期望:前者 `Test Files  3 passed (3)` / `Tests  19 passed (19)`;后者只打印 npm 脚本头、无报错、退出码 0。基线不绿先停下汇报,不要带着红基线开工。

4. **命令约定。** 单文件测试用 `npx vitest run <路径>`(在 worktree 根目录执行;`package.json` 的 `"test"` 是 `vitest run`,`vitest.config.ts` 的 include 是 `server/test/**/*.test.ts`,node 环境)。**vitest 4 默认不打印通过用例的 console 输出,只有失败用例才打印日志**——所以下文的「预期输出」只看汇总行与断言消息,不要以日志行为准。

5. **typecheck 的盲区。** `server/tsconfig.json` 的 include 只有 `src/**`,`server/test/` 不在 `npm run typecheck` 的范围内——测试文件的类型错误不会被发现,测试是否正确以 vitest 通过为准(写测试时仍按严格类型写)。

6. **范围红线。**
   - 不动 `server/src/store.ts`:`Store` 类型是 `keyof SQLiteDatabase` 的映射类型(HEAD L1160-1172),sqlite 驱动加了方法它自动跟上;L1183-1186 的 `_assertPostgresSatisfiesStore` 是编译期漂移守卫,逼 pg 驱动同步实现。
   - **不新建任何 import `store.js` 的生产文件**:仓内有 ratchet 测试 `server/test/architecture/storeImport.boundary.test.ts`,新增 importer 会让全量测试变红(两个 openviking 路由文件已在债务清单 `storeImport.debt.list` L226-227)。本计划的新代码全部落在既有文件里。
   - 日志里不出现 api key(既有纪律;本计划的日志只带 ov id 与平台用户 id)。
   - `.alianggate` 侧(agent 的接线、purge 客户端、前端)由另一份计划负责,本计划不涉及。
   - 首铸路径(无存量行)的现有逻辑不动:slug 碰撞防护与 `upsertOpenVikingCredential` 原样保留(spec §5.8 只改「有行但 key 为空」这条路径;见 §4 待确认第 9 条)。

7. **提交纪律(仓库铁律)。** 未经站长明示绝不执行 `git commit`;merge / push / tag 同样要站长确认。每个任务以「提交检查点」收尾:文件齐、测试绿、给出拟用的提交信息,然后停下等明示。

## 1. 文件结构清单

| 文件 | 动作 | 职责 |
|---|---|---|
| `server/src/db/openvikingCredentials.ts` | Modify(整文件重写) | DAO:三条带条件的语句常量 + sqlite / postgres 两个驱动对象各加方法 |
| `server/src/database.ts` | Modify(HEAD L2107-2109 之后插入) | sqlite 驱动三个方法:`getOpenVikingCredentialByOvUserIdExcludingPlatformUser`、`markOpenVikingCredentialPendingRemint`、`remintOpenVikingCredential` |
| `server/src/postgresDatabase.ts` | Modify(HEAD L1882-1887 替换) | pg 驱动同上三个方法;`getOpenVikingCredential` 改走 strict 读 |
| `server/src/modules/openviking/credentialRoutes.ts` | Modify | `nextOvUserIdGeneration`(换下一代 id);占用检查、候选推进、一轮重铸三个助手;handler 改为「主流程 + 至多 3 次重走」 |
| `server/src/modules/openviking/purgeRoutes.ts` | Modify(整文件重写) | Admin DELETE 被接受后置待重铸;影响 0 行的重读分支 |
| `server/test/db/openvikingCredentials.db.test.ts` | Create | DAO 条件写语义(真 SQLite,11 例) |
| `server/test/openvikingCredentials.postgres.test.ts` | Create | pg 驱动面:占位符改写、行数如实返回、故障必须抛出(9 例) |
| `server/test/openvikingCredentialRoutes.test.ts` | Modify | `nextOvUserIdGeneration` 纯函数 5 例 |
| `server/test/openvikingPurgeRoutes.wire.test.ts` | Modify(整文件重写) | purge 路由 17 例(mock 补新方法并如实执行 WHERE) |
| `server/test/openvikingCredentialRoute.wire.test.ts` | Modify | mock 补两个新方法;+1 例「有行无 key 走条件写回」 |
| `server/test/openvikingCredentialRemint.wire.test.ts` | Create | credential 重铸路径的路由级用例(真 SQLite 驱动,10 例,含并发两例) |
| `server/src/store.ts` | **不改** | 只读确认:`Store` 自动派生 |

## 2. 任务总览表

| 任务 | 内容 | 依赖 | 用例变化 | 任务内验证命令 |
|---|---|---|---|---|
| Task 1 | 存储层:置待重铸、条件写回、排除本用户的占用查询(DAO + 两个驱动) | — | 新增 20 例 | `npx vitest run server/test/db/openvikingCredentials.db.test.ts server/test/openvikingCredentials.postgres.test.ts` |
| Task 2 | `nextOvUserIdGeneration`:删除身份后的下一代 user id | — | +5 例 | `npx vitest run server/test/openvikingCredentialRoutes.test.ts` |
| Task 3 | purge 路由:删完置待重铸 + 影响 0 行的两种分支 | Task 1、2 | 7 → 17 例 | `npx vitest run server/test/openvikingPurgeRoutes.wire.test.ts` |
| Task 4 | credential 路由:占用检查、内存推进、条件写回、至多 3 次重走 | Task 1、2 | +11 例 | `npx vitest run server/test/openvikingCredentialRoute.wire.test.ts server/test/openvikingCredentialRemint.wire.test.ts` |

任务按 1 → 2 → 3 → 4 顺序执行(Task 2 独立于 Task 1,但 Task 3、4 都用到它)。

## 3. 需求追溯(spec → 任务)

| spec 条目 | 落点 |
|---|---|
| §5.8 purge:Admin DELETE 被接受(2xx 或 404)后,以 `platform_user_id` + 旧 `ov_user_id` 为条件把 `api_key` 置空、`ov_user_id` 换新一代;无存量行维持现状 | Task 1(DAO `markPendingRemint`)、Task 2(换 id)、Task 3 |
| §5.8 purge 条件更新影响 0 行:已是待重铸 → 幂等成功 | Task 3 |
| §5.8 purge 条件更新影响 0 行:期间已被重铸 → 409,不按成功返回 | Task 3 |
| §5.8 新一代 user id:`<基形>-g<N+1>`,否则 `<旧 id>-g2`;总长不超过 64,截基形保后缀 | Task 2 |
| §5.8 存储层:`db/openvikingCredentials.ts` 加条件更新方法,`database.ts` 与 `postgresDatabase.ts` 各实现;`Store` 自动派生;`api_key TEXT NOT NULL` 写空串免迁移 | Task 1(含 Step 7 的派生确认) |
| §5.8 credential 占用检查谓词「`ov_user_id` = 候选 且 `platform_user_id` ≠ 本用户」;存储层新增排除本用户的查询 | Task 1(`getByOvUserIdExcluding`)、Task 4 |
| §5.8 credential 候选 id 在内存里推进(最多 5 次,仍冲突回落带哈希后缀的 slug),对最终 id 铸 key | Task 4 |
| §5.8 credential 写回是一次带条件的 UPDATE(WHERE 取读到的行上的 id 与空 key,SET 带最终 id 与新 key) | Task 1(DAO `remint`)、Task 4 |
| §5.8 credential 影响 0 行:丢弃本次 key、重走主流程至多 3 次,超出 409 | Task 4 |
| §7 凭据行「标记已删除」失败 → 500 与明确错误码,不清空任何东西 | Task 3 |
| §8 PhoneServer vitest 清单(逐条) | 见各任务步骤标题;Task 3 Step 1 覆盖 purge 各条,Task 4 Step 1 / Step 3 覆盖 credential 各条 |
| §9 发布顺序:PhoneServer 先部署;缺 `OPENVIKING_ROOT_KEY` 才 503 | §6 装机验收的「部署前置与顺序」 |

**目标侧**:本计划只承接 **G6** 里「删除后账号能自动重新接线」的云端一半(spec §5.8 开头的设备侧恢复路径——自愈循环唤醒、capture 401 唤醒、周期 ticker——全部在 alianggate 侧)。G1–G5 不涉及 PhoneServer,由另一份计划承接。

**非目标(不要顺手做)**:account 注销路径清除 OpenViking 身份(spec §11)、首铸路径占用查询的改造、agent 侧与前端(另一份计划)、`getOpenVikingCredentialByOvUserId` 与 `upsertOpenVikingCredential` 的原语口径(见 §4 第 7、9 条)。

### Task 1: 存储层——置待重铸、条件写回、排除本用户的占用查询

背景(为什么要这三条语句):purge 与 credential 两条路由都靠「受影响行数」分辨并发——条件更新的 WHERE 走样,路由的所有分支都会失真,所以 DAO 先行,并且用真 SQLite 钉住 WHERE 如实生效。生产 Deployment 跑的是 `PERSISTENCE_DRIVER=postgres`(`deploy/k8s/deployment.yaml` L43),而 pg 驱动的 `exec` / `one` / `run` 会自吞异常(降级成「0 行 / 没查到」),所以这三条新语句在 pg 侧必须走 strict 原语(`execStrict` / `oneStrict`,先例:`db/verificationChallenges.ts` 头注释)。**spec §7 的「标记失败 → 500」在生产上能否成立,取决于这一条。**

**Files:**
- Create: `server/test/db/openvikingCredentials.db.test.ts`
- Create: `server/test/openvikingCredentials.postgres.test.ts`
- Modify: `server/src/db/openvikingCredentials.ts`(整文件;HEAD 共 81 行:头注释 L1-5、`openvikingCredentialsSqlite` L28-50、`openvikingCredentialsPostgres` L52-81)
- Modify: `server/src/database.ts`(`SQLiteDatabase` 类,`getOpenVikingCredentialByOvUserId`,HEAD L2107-2109;在它之后、`upsertOpenVikingCredential` L2110 之前插入)
- Modify: `server/src/postgresDatabase.ts`(`PostgresDatabase` 类,`getOpenVikingCredential` HEAD L1882-1884 与 `getOpenVikingCredentialByOvUserId` L1885-1887)
- Test: 上面两个 Create 文件

> **待确认第 1 条**(详见 §4):本任务的条件写回同时刷新 `account_id`(SET 比 spec 字面多一列),以保持既有 upsert 的语义。

- [ ] **Step 1: 写 DAO 的失败测试。** 新建 `server/test/db/openvikingCredentials.db.test.ts`,内容如下(真 SQLite 内存库,不 mock SQL):

<!-- file: server/test/db/openvikingCredentials.db.test.ts -->
```ts
// OpenViking 凭据 DAO 的条件写语义(批次 1 spec §5.8)。用真 SQLite(内存)跑
// DAO,不 mock SQL:purge 的「置待重铸」与 credential 的「条件写回」都靠受影响
// 行数分辨并发,WHERE 走样会让路由的分支全部失真——「已是待重铸 / 期间被重铸 /
// 期间被 purge 推进」的区别全在这三条语句的 WHERE 上。

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { SQLiteDatabase } from '../../src/database.js';
import type { OpenVikingCredential } from '../../src/db/openvikingCredentials.js';

let db: SQLiteDatabase;

const row = (overrides: Partial<OpenVikingCredential> = {}): OpenVikingCredential => ({
  platformUserId: 'u1',
  ovUserId: 'u1-g2',
  accountId: 'aliang',
  apiKey: 'sk-old',
  createdAt: '2026-11-21T00:00:00Z',
  ...overrides,
});

beforeEach(() => {
  db = new SQLiteDatabase(':memory:');
});

afterEach(() => {
  db.close();
});

describe('markOpenVikingCredentialPendingRemint(purge 置待重铸)', () => {
  it('命中:api_key 置空、ov_user_id 换成新一代,返回 1', () => {
    db.upsertOpenVikingCredential(row());
    expect(db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3')).toBe(1);
    expect(db.getOpenVikingCredential('u1')).toMatchObject({ ovUserId: 'u1-g3', apiKey: '' });
  });

  it('ov_user_id 不是期望值(读写之间被别的请求改过)→ 0 行,行原样不动', () => {
    db.upsertOpenVikingCredential(row({ ovUserId: 'u1-g9', apiKey: 'sk-reminted' }));
    expect(db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3')).toBe(0);
    expect(db.getOpenVikingCredential('u1')).toMatchObject({
      ovUserId: 'u1-g9',
      apiKey: 'sk-reminted',
    });
  });

  it('别的平台用户不受益:条件带 platform_user_id,不会改到同 ov_user_id 的他人行', () => {
    db.upsertOpenVikingCredential(row({ platformUserId: 'someone-else' }));
    expect(db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3')).toBe(0);
    expect(db.getOpenVikingCredential('someone-else')?.apiKey).toBe('sk-old');
  });

  it('无存量行 → 0 行,且不插入', () => {
    expect(db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3')).toBe(0);
    expect(db.getOpenVikingCredential('u1')).toBeUndefined();
  });
});

describe('remintOpenVikingCredential(待重铸行写回新 key)', () => {
  it('待重铸行:一次 UPDATE 写入最终 id 与新 key,返回 1;created_at 不被改写', () => {
    db.upsertOpenVikingCredential(row({ apiKey: '' }));
    // 最终 id 可以与行上的 id 不同(候选在内存里推进过):WHERE 取行上的 id,SET 带最终 id
    expect(db.remintOpenVikingCredential('u1', 'u1-g2', 'u1-g7', 'sk-new', 'aliang')).toBe(1);
    expect(db.getOpenVikingCredential('u1')).toEqual({
      platformUserId: 'u1',
      ovUserId: 'u1-g7',
      accountId: 'aliang',
      apiKey: 'sk-new',
      createdAt: '2026-11-21T00:00:00Z',
    });
  });

  it('api_key 已非空(同账号先到者已写回)→ 0 行,既有 key 不被覆盖', () => {
    db.upsertOpenVikingCredential(row({ apiKey: 'sk-winner' }));
    expect(db.remintOpenVikingCredential('u1', 'u1-g2', 'u1-g2', 'sk-loser', 'aliang')).toBe(0);
    expect(db.getOpenVikingCredential('u1')?.apiKey).toBe('sk-winner');
  });

  it('ov_user_id 已换代(期间被 purge 推进代数)→ 0 行,新代数不被写回去', () => {
    db.upsertOpenVikingCredential(row({ ovUserId: 'u1-g3', apiKey: '' }));
    expect(db.remintOpenVikingCredential('u1', 'u1-g2', 'u1-g2', 'sk-stale', 'aliang')).toBe(0);
    expect(db.getOpenVikingCredential('u1')).toMatchObject({ ovUserId: 'u1-g3', apiKey: '' });
  });

  it('别的平台用户不受益:条件带 platform_user_id', () => {
    db.upsertOpenVikingCredential(row({ platformUserId: 'someone-else', apiKey: '' }));
    expect(db.remintOpenVikingCredential('u1', 'u1-g2', 'u1-g2', 'sk-new', 'aliang')).toBe(0);
    expect(db.getOpenVikingCredential('someone-else')?.apiKey).toBe('');
  });
});

describe('getOpenVikingCredentialByOvUserIdExcludingPlatformUser(占用检查)', () => {
  it('只有本用户的行占着该 id → 不算占用(待重铸行的候选 id 就是本行的 id)', () => {
    db.upsertOpenVikingCredential(row({ apiKey: '' }));
    expect(db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser('u1-g2', 'u1')).toBeUndefined();
  });

  it('别的平台用户占着该 id → 查到那一行', () => {
    db.upsertOpenVikingCredential(row({ apiKey: '' }));
    db.upsertOpenVikingCredential(
      row({ platformUserId: 'someone-else', apiKey: 'sk-theirs' }),
    );
    expect(
      db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser('u1-g2', 'u1'),
    ).toMatchObject({ platformUserId: 'someone-else', apiKey: 'sk-theirs' });
  });

  it('无人占用 → undefined', () => {
    expect(db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser('u1-g2', 'u1')).toBeUndefined();
  });
});
```

- [ ] **Step 2: 跑一遍确认失败。**

  ```bash
  npx vitest run server/test/db/openvikingCredentials.db.test.ts
  ```

  预期:`Test Files  1 failed (1)`、`Tests  11 failed (11)`;失败原因都是方法尚不存在——`TypeError: db.markOpenVikingCredentialPendingRemint is not a function`(4 例)、`TypeError: db.remintOpenVikingCredential is not a function`(4 例)、`TypeError: db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser is not a function`(3 例)。如果是别的报错(import 失败、库打不开),先修环境再继续。

- [ ] **Step 3: 写 pg 驱动面的失败测试。** 新建 `server/test/openvikingCredentials.postgres.test.ts`。它 mock 掉 `pg.Pool`(与既有 `server/test/postgresDatabase.test.ts` 同款形态,不需要真的 Postgres),钉住三件事:`?` 占位符被改写成 `$N`、受影响行数如实返回、存储层故障必须抛给调用方。

<!-- file: server/test/openvikingCredentials.postgres.test.ts -->
```ts
// OpenViking 凭据 DAO 的 Postgres 驱动面(批次 1 spec §5.8)。生产跑在
// PERSISTENCE_DRIVER=postgres 上,而 vitest 套件默认只碰 SQLite——这里用 mock 掉
// 的 pg.Pool 钉住三件事:占位符改写成 $N、受影响行数如实返回、存储层故障必须
// 抛给调用方(自吞降级成「0 行 / 没查到」会被路由误读成并发结果)。
// 与 postgresDatabase.test.ts 同款 mock 形态;不需要真的 Postgres。

import { beforeEach, describe, expect, it, vi } from 'vitest';

const pgMocks = vi.hoisted(() => {
  const query = vi.fn(async (): Promise<{ rows: unknown[]; rowCount: number | null }> => ({
    rows: [],
    rowCount: 0,
  }));
  const connect = vi.fn();
  const end = vi.fn(async () => undefined);
  const Pool = vi.fn(function MockPool() {
    return { query, connect, end };
  });
  return { query, Pool };
});

vi.mock('pg', () => ({
  default: { Pool: pgMocks.Pool },
}));

import { PostgresDatabase } from '../src/postgresDatabase.js';

const db = new PostgresDatabase('postgres://user:pass@localhost:5432/test');

const occupantRow = {
  platform_user_id: 'someone-else',
  ov_user_id: 'u1-g2',
  account_id: 'aliang',
  api_key: 'sk-theirs',
  created_at: '2026-11-21T00:00:00Z',
};

// 把多行 SQL 压成单行再比对:DAO 常量为了可读性折了行,断言只关心结构与顺序。
const oneLine = (sql: string): string => sql.replace(/\s+/g, ' ').trim();

function lastCall(): [string, unknown[]] {
  const call = pgMocks.query.mock.calls[pgMocks.query.mock.calls.length - 1] as [string, unknown[]];
  return call;
}

beforeEach(() => {
  pgMocks.query.mockReset();
  pgMocks.query.mockResolvedValue({ rows: [], rowCount: 0 });
});

describe('markOpenVikingCredentialPendingRemint(Postgres)', () => {
  it('占位符改写为 $N,参数顺序 = 空key / 新id / 本用户 / 旧id;受影响行数如实返回', async () => {
    pgMocks.query.mockResolvedValueOnce({ rows: [], rowCount: 1 });
    const changed = await db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3');
    expect(changed).toBe(1);
    const [sql, params] = lastCall();
    expect(oneLine(sql)).toBe(
      'UPDATE openviking_credentials SET api_key = $1, ov_user_id = $2 WHERE platform_user_id = $3 AND ov_user_id = $4',
    );
    expect(params).toEqual(['', 'u1-g3', 'u1', 'u1-g2']);
  });

  it('0 行 → 返回 0(不是抛错,也不是 1)', async () => {
    pgMocks.query.mockResolvedValueOnce({ rows: [], rowCount: 0 });
    expect(await db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3')).toBe(0);
  });

  it('存储层故障必须抛给调用方——降级成 0 行会被 purge 路由当成「期间被改过」', async () => {
    pgMocks.query.mockRejectedValueOnce(new Error('pg connection reset'));
    await expect(
      db.markOpenVikingCredentialPendingRemint('u1', 'u1-g2', 'u1-g3'),
    ).rejects.toThrow('pg connection reset');
  });
});

describe('remintOpenVikingCredential(Postgres)', () => {
  it('占位符改写为 $N,参数顺序 = 最终id / 新key / 账户 / 本用户 / 读到的id;受影响行数如实返回', async () => {
    pgMocks.query.mockResolvedValueOnce({ rows: [], rowCount: 1 });
    const changed = await db.remintOpenVikingCredential('u1', 'u1-g2', 'u1-g7', 'sk-new', 'aliang');
    expect(changed).toBe(1);
    const [sql, params] = lastCall();
    expect(oneLine(sql)).toBe(
      "UPDATE openviking_credentials SET ov_user_id = $1, api_key = $2, account_id = $3 WHERE platform_user_id = $4 AND ov_user_id = $5 AND api_key = ''",
    );
    expect(params).toEqual(['u1-g7', 'sk-new', 'aliang', 'u1', 'u1-g2']);
  });

  it('存储层故障必须抛给调用方', async () => {
    pgMocks.query.mockRejectedValueOnce(new Error('pg connection reset'));
    await expect(
      db.remintOpenVikingCredential('u1', 'u1-g2', 'u1-g2', 'sk-new', 'aliang'),
    ).rejects.toThrow('pg connection reset');
  });
});

describe('getOpenVikingCredentialByOvUserIdExcludingPlatformUser(Postgres)', () => {
  it('谓词 = ov_user_id = $1 AND platform_user_id <> $2;查到则映射为凭据对象', async () => {
    pgMocks.query.mockResolvedValueOnce({ rows: [occupantRow], rowCount: 1 });
    const occupant = await db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser('u1-g2', 'u1');
    expect(occupant).toEqual({
      platformUserId: 'someone-else',
      ovUserId: 'u1-g2',
      accountId: 'aliang',
      apiKey: 'sk-theirs',
      createdAt: '2026-11-21T00:00:00Z',
    });
    const [sql, params] = lastCall();
    expect(oneLine(sql)).toBe(
      'SELECT * FROM openviking_credentials WHERE ov_user_id = $1 AND platform_user_id <> $2',
    );
    expect(params).toEqual(['u1-g2', 'u1']);
  });

  it('存储层故障必须抛给调用方——读失败若降级成「无人占用」,可能对别人的 id 铸 key', async () => {
    pgMocks.query.mockRejectedValueOnce(new Error('pg connection reset'));
    await expect(
      db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser('u1-g2', 'u1'),
    ).rejects.toThrow('pg connection reset');
  });
});

describe('getOpenVikingCredential(Postgres,请求路径读)', () => {
  it('存储层故障必须抛给调用方——读失败若降级成「没有存量行」,purge 会不删任何东西就报成功', async () => {
    pgMocks.query.mockRejectedValueOnce(new Error('pg connection reset'));
    await expect(db.getOpenVikingCredential('u1')).rejects.toThrow('pg connection reset');
  });

  it('正常读仍映射为凭据对象', async () => {
    pgMocks.query.mockResolvedValueOnce({
      rows: [{ ...occupantRow, platform_user_id: 'u1', api_key: '' }],
      rowCount: 1,
    });
    expect(await db.getOpenVikingCredential('u1')).toMatchObject({
      platformUserId: 'u1',
      apiKey: '',
    });
  });
});
```

- [ ] **Step 4: 跑一遍确认失败。**

  ```bash
  npx vitest run server/test/openvikingCredentials.postgres.test.ts
  ```

  预期:`Test Files  1 failed (1)`、`Tests  8 failed | 1 passed (9)`。通过的那 1 例是「正常读仍映射为凭据对象」(既有行为);失败的 8 例里 7 例是 `TypeError: db.xxx is not a function`(三个新方法),另 1 例是 `getOpenVikingCredential` 的 `AssertionError: promise resolved "undefined" instead of rejecting`——这一例正是既有 pg 读自吞异常的证据。

- [ ] **Step 5: 写 DAO(最小实现的第一半)。** 用下面的内容**整文件覆盖** `server/src/db/openvikingCredentials.ts`。相对 HEAD 的变化:头注释补「删除后重铸」一段;新增三个 SQL 常量;`openvikingCredentialsSqlite` 加 `getByOvUserIdExcluding` / `markPendingRemint` / `remint`;`openvikingCredentialsPostgres` 加同名三个方法(参数名 `oneStrict` / `execStrict` 表明绑定的是 strict 原语);import 多引入 `PgRun`。既有的 `get` / `getByOvUserId` / `upsert` 一行未动。

<!-- file: server/src/db/openvikingCredentials.ts -->
```ts
// OpenViking per-user credential persistence (Phase2 spec §7.1) — same pattern
// as the other db/*.ts modules: SQLite sync, Postgres async, primitives
// injected (bound) so they stay private on the classes. One row per platform
// user; minted via the OpenViking Admin API. account_id 留痕(spec §8):记录铸造
// 时的 OV 账户,换账户后存量可溯源。
//
// 删除后重铸(批次 1 spec §5.8):「删除云端记忆」之后凭据行不再沿用——purge 把行
// 置为「待重铸」(api_key 空、ov_user_id 换新一代),credential 路由再对这一行重铸
// 新 key。两条写路径都是带条件的 UPDATE 并返回受影响行数:行在读写之间被别的
// 请求改过(同账号两台设备并发 purge / 并发请求)时落 0 行,由路由重读分辨。
// 这三条语句用 STRICT 原语(pg 侧 execStrict / oneStrict):存储层故障必须抛给
// 调用方——降级成「0 行」或「没查到」会让路由把故障误读成并发结果。

import type { SqlitePrepare, PgOne, PgExec, PgRun } from './primitives.js';

export interface OpenVikingCredential {
  platformUserId: string;
  ovUserId: string;
  accountId: string;
  apiKey: string;
  createdAt: string;
}

export function rowToOpenVikingCredential(raw: unknown): OpenVikingCredential {
  const row = raw as Record<string, unknown>;
  return {
    platformUserId: row.platform_user_id as string,
    ovUserId: row.ov_user_id as string,
    accountId: (row.account_id as string) || '',
    apiKey: row.api_key as string,
    createdAt: row.created_at as string,
  };
}

// purge 置「待重铸」:WHERE 带上本次读到的旧 ov_user_id——同账号两台设备并发
// purge 时,后到者的 UPDATE 落 0 行,由路由重读分辨(已是待重铸 / 期间已被重铸)。
const MARK_PENDING_REMINT_SQL = `
  UPDATE openviking_credentials
  SET api_key = ?, ov_user_id = ?
  WHERE platform_user_id = ? AND ov_user_id = ?
`;

// 待重铸行写回新 key:WHERE 带上本次读到的行上的 id 与空 key。既有的 upsert 是
// 无条件覆盖,会把并发 purge 刚推进的代数写回去。account_id 同步为本次铸造所用
// 账户(与 upsert 同口径;purge 按它决定去哪个账户删)。
const REMINT_SQL = `
  UPDATE openviking_credentials
  SET ov_user_id = ?, api_key = ?, account_id = ?
  WHERE platform_user_id = ? AND ov_user_id = ? AND api_key = ''
`;

// 占用检查:ov_user_id 上没有唯一约束,必须排除本用户自己的行——待重铸行的候选
// id 就是本行的 id,不排除会把本行自己当成占用;只按 ov_user_id 查又会漏判别人。
const GET_BY_OV_USER_ID_EXCLUDING_SQL = `
  SELECT * FROM openviking_credentials
  WHERE ov_user_id = ? AND platform_user_id <> ?
`;

export const openvikingCredentialsSqlite = {
  get(prepare: SqlitePrepare, platformUserId: string): OpenVikingCredential | undefined {
    const row = prepare('SELECT * FROM openviking_credentials WHERE platform_user_id = ?').get(platformUserId);
    return row ? rowToOpenVikingCredential(row) : undefined;
  },
  getByOvUserId(prepare: SqlitePrepare, ovUserId: string): OpenVikingCredential | undefined {
    const row = prepare('SELECT * FROM openviking_credentials WHERE ov_user_id = ?').get(ovUserId);
    return row ? rowToOpenVikingCredential(row) : undefined;
  },
  getByOvUserIdExcluding(
    prepare: SqlitePrepare,
    ovUserId: string,
    platformUserId: string,
  ): OpenVikingCredential | undefined {
    const row = prepare(GET_BY_OV_USER_ID_EXCLUDING_SQL).get(ovUserId, platformUserId);
    return row ? rowToOpenVikingCredential(row) : undefined;
  },
  upsert(prepare: SqlitePrepare, credential: OpenVikingCredential): void {
    prepare(
      `INSERT INTO openviking_credentials (platform_user_id, ov_user_id, account_id, api_key, created_at)
       VALUES (?, ?, ?, ?, ?)
       ON CONFLICT(platform_user_id) DO UPDATE SET ov_user_id=excluded.ov_user_id, account_id=excluded.account_id, api_key=excluded.api_key`,
    ).run(
      credential.platformUserId,
      credential.ovUserId,
      credential.accountId,
      credential.apiKey,
      credential.createdAt,
    );
  },
  /** 返回受影响行数(0 = 行上的 ov_user_id 已不是期望值)。 */
  markPendingRemint(
    prepare: SqlitePrepare,
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
  ): number {
    return prepare(MARK_PENDING_REMINT_SQL)
      .run('', nextOvUserId, platformUserId, expectedOvUserId).changes;
  },
  /** 返回受影响行数(0 = 行上的 id 或空 key 已不是读到的样子)。 */
  remint(
    prepare: SqlitePrepare,
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
    apiKey: string,
    accountId: string,
  ): number {
    return prepare(REMINT_SQL)
      .run(nextOvUserId, apiKey, accountId, platformUserId, expectedOvUserId).changes;
  },
};

export const openvikingCredentialsPostgres = {
  get(one: PgOne, platformUserId: string): Promise<OpenVikingCredential | undefined> {
    return one(
      rowToOpenVikingCredential,
      'SELECT * FROM openviking_credentials WHERE platform_user_id = $1',
      [platformUserId],
    );
  },
  getByOvUserId(one: PgOne, ovUserId: string): Promise<OpenVikingCredential | undefined> {
    return one(
      rowToOpenVikingCredential,
      'SELECT * FROM openviking_credentials WHERE ov_user_id = $1',
      [ovUserId],
    );
  },
  // 占用检查走 STRICT 读:读失败若降级成「没人占用」,可能对一个已被别的平台用户
  // 占用的 id 铸 key——铸失败后的 reconcile 回落会把别人的 key 取回来。
  getByOvUserIdExcluding(
    oneStrict: PgOne,
    ovUserId: string,
    platformUserId: string,
  ): Promise<OpenVikingCredential | undefined> {
    return oneStrict(
      rowToOpenVikingCredential,
      GET_BY_OV_USER_ID_EXCLUDING_SQL,
      [ovUserId, platformUserId],
    );
  },
  upsert(exec: PgExec, credential: OpenVikingCredential): Promise<void> {
    return exec(
      `INSERT INTO openviking_credentials (platform_user_id, ov_user_id, account_id, api_key, created_at)
       VALUES ($1, $2, $3, $4, $5)
       ON CONFLICT(platform_user_id) DO UPDATE SET ov_user_id=excluded.ov_user_id, account_id=excluded.account_id, api_key=excluded.api_key`,
      [
        credential.platformUserId,
        credential.ovUserId,
        credential.accountId,
        credential.apiKey,
        credential.createdAt,
      ],
    );
  },
  /** 返回受影响行数(0 = 行上的 ov_user_id 已不是期望值)。 */
  markPendingRemint(
    execStrict: PgRun,
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
  ): Promise<number> {
    return execStrict(MARK_PENDING_REMINT_SQL, [
      '',
      nextOvUserId,
      platformUserId,
      expectedOvUserId,
    ]);
  },
  /** 返回受影响行数(0 = 行上的 id 或空 key 已不是读到的样子)。 */
  remint(
    execStrict: PgRun,
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
    apiKey: string,
    accountId: string,
  ): Promise<number> {
    return execStrict(REMINT_SQL, [
      nextOvUserId,
      apiKey,
      accountId,
      platformUserId,
      expectedOvUserId,
    ]);
  },
};
```

- [ ] **Step 6: sqlite 驱动加三个方法。** 在 `server/src/database.ts` 的 `SQLiteDatabase` 类里,找到 `getOpenVikingCredentialByOvUserId`(HEAD L2107-2109),在它的闭合 `}` 之后、`upsertOpenVikingCredential`(HEAD L2110)**之前**插入下面这段(类成员,2 空格缩进):

<!-- part: server/src/database.ts -->
```ts
  /** 占用检查:ov_user_id 相同且 platform_user_id 不是本用户的行(没有则 undefined)。 */
  getOpenVikingCredentialByOvUserIdExcludingPlatformUser(
    ovUserId: string,
    platformUserId: string,
  ): OpenVikingCredential | undefined {
    return openvikingCredentialsSqlite.getByOvUserIdExcluding(
      this.prepare.bind(this),
      ovUserId,
      platformUserId,
    );
  }
  /** purge 置「待重铸」。返回受影响行数(0 = 行上的 ov_user_id 已不是期望值)。 */
  markOpenVikingCredentialPendingRemint(
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
  ): number {
    return openvikingCredentialsSqlite.markPendingRemint(
      this.prepare.bind(this),
      platformUserId,
      expectedOvUserId,
      nextOvUserId,
    );
  }
  /** 待重铸行写回新 key。返回受影响行数(0 = 行上的 id 或空 key 已不是读到的样子)。 */
  remintOpenVikingCredential(
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
    apiKey: string,
    accountId: string,
  ): number {
    return openvikingCredentialsSqlite.remint(
      this.prepare.bind(this),
      platformUserId,
      expectedOvUserId,
      nextOvUserId,
      apiKey,
      accountId,
    );
  }
```

- [ ] **Step 7: 跑 DAO 测试,确认转绿。**

  ```bash
  npx vitest run server/test/db/openvikingCredentials.db.test.ts
  ```

  预期:`Test Files  1 passed (1)`、`Tests  11 passed (11)`。此时 pg 驱动还没加方法,先不要跑 pg 测试。

- [ ] **Step 8: 确认 `Store` 类型自动派生(spec 要求「计划阶段确认」的那条,这里用编译器实证一次)。**

  ```bash
  npx tsc -p server/tsconfig.json
  ```

  预期:**恰好两行报错,且都指向 `store.ts`**——sqlite 驱动多了三个方法,`Store`(由 `keyof SQLiteDatabase` 映射而来)自动把它们带了进来,漂移守卫 `_assertPostgresSatisfiesStore` 立刻报 pg 驱动没实现:

  ```
  server/src/store.ts(1184,3): error TS2739: Type 'PostgresDatabase' is missing the following properties from type 'DerivedStore': getOpenVikingCredentialByOvUserIdExcludingPlatformUser, markOpenVikingCredentialPendingRemint, remintOpenVikingCredential
  server/src/store.ts(1190,3): error TS2322: Type 'SQLiteDatabase | PostgresDatabase | undefined' is not assignable to type 'DerivedStore | undefined'.
  ```

  这一步的目的只是看清「不用手工同步 `store.ts`」;**不要去改 `store.ts`**,下一步补上 pg 驱动后报错自然消失。如果这里没有报错,说明 sqlite 方法没加对(例如加到了类外或拼错方法名),回到 Step 6。

- [ ] **Step 9: pg 驱动加三个方法,并把请求路径上的读改成 strict。** 在 `server/src/postgresDatabase.ts` 的 `PostgresDatabase` 类里,把 `getOpenVikingCredential`(HEAD L1882-1884)与 `getOpenVikingCredentialByOvUserId`(HEAD L1885-1887)这两个方法**整段替换**为下面这段(`upsertOpenVikingCredential` L1888-1890 保持不动)。两处变化:`getOpenVikingCredential` 的绑定从 `this.one` 换成 `this.oneStrict`;新增三个方法,分别绑定 `this.oneStrict` / `this.execStrict`。

<!-- part: server/src/postgresDatabase.ts -->
```ts
  // STRICT 读:purge / credential 两条路由都在请求路径上按「有没有行、key 是否
  // 为空」分支。自吞降级成 undefined 会让 purge 不删任何东西就报「已删除」。
  getOpenVikingCredential(platformUserId: string): Promise<OpenVikingCredential | undefined> {
    return openvikingCredentialsPostgres.get(this.oneStrict.bind(this), platformUserId);
  }
  getOpenVikingCredentialByOvUserId(ovUserId: string): Promise<OpenVikingCredential | undefined> {
    return openvikingCredentialsPostgres.getByOvUserId(this.one.bind(this), ovUserId);
  }
  /** 占用检查:ov_user_id 相同且 platform_user_id 不是本用户的行(没有则 undefined)。 */
  getOpenVikingCredentialByOvUserIdExcludingPlatformUser(
    ovUserId: string,
    platformUserId: string,
  ): Promise<OpenVikingCredential | undefined> {
    return openvikingCredentialsPostgres.getByOvUserIdExcluding(
      this.oneStrict.bind(this),
      ovUserId,
      platformUserId,
    );
  }
  /** purge 置「待重铸」。返回受影响行数(0 = 行上的 ov_user_id 已不是期望值)。 */
  markOpenVikingCredentialPendingRemint(
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
  ): Promise<number> {
    return openvikingCredentialsPostgres.markPendingRemint(
      this.execStrict.bind(this),
      platformUserId,
      expectedOvUserId,
      nextOvUserId,
    );
  }
  /** 待重铸行写回新 key。返回受影响行数(0 = 行上的 id 或空 key 已不是读到的样子)。 */
  remintOpenVikingCredential(
    platformUserId: string,
    expectedOvUserId: string,
    nextOvUserId: string,
    apiKey: string,
    accountId: string,
  ): Promise<number> {
    return openvikingCredentialsPostgres.remint(
      this.execStrict.bind(this),
      platformUserId,
      expectedOvUserId,
      nextOvUserId,
      apiKey,
      accountId,
    );
  }
```

  为什么 `getOpenVikingCredential` 也改 strict(待确认第 7 条):它的调用方只有 purge 与 credential 两条路由(全仓 grep 可证),都在请求路径上按「有没有行、key 是否为空」分支;自吞降级成 `undefined` 时 purge 会不删任何东西就回「已删除」,Task 3 新增的 0 行分支也会走错。

- [ ] **Step 10: 两个测试文件一起跑,确认全绿。**

  ```bash
  npx vitest run server/test/db/openvikingCredentials.db.test.ts server/test/openvikingCredentials.postgres.test.ts
  npx tsc -p server/tsconfig.json; echo "exit=$?"
  ```

  预期:`Test Files  2 passed (2)`、`Tests  20 passed (20)`;tsc 无任何输出、`exit=0`(Step 8 的两行报错消失 = pg 驱动已与 Store 对齐)。若 pg 测试里有「promise resolved "undefined" instead of rejecting」,说明某个方法还绑在自吞原语(`one` / `exec` / `run`)上,回 Step 9 核对绑定。

- [ ] **Step 11: 提交检查点。** 本任务涉及的文件:
  - `server/src/db/openvikingCredentials.ts`
  - `server/src/database.ts`
  - `server/src/postgresDatabase.ts`
  - `server/test/db/openvikingCredentials.db.test.ts`
  - `server/test/openvikingCredentials.postgres.test.ts`

  先 `git status --short` 确认只多出 / 改动了上面 5 个文件,然后拟用提交信息如下(仓内风格:`<中文动词>:<主题>` + 正文 + Co-Authored-By):
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add -- server/src/db/openvikingCredentials.ts server/src/database.ts server/src/postgresDatabase.ts server/test/db/openvikingCredentials.db.test.ts server/test/openvikingCredentials.postgres.test.ts
git commit -m "$(cat <<'EOF'
新增:OpenViking 凭据存储层——置待重铸、条件写回、排除本用户的占用查询

OpenViking 批次 1 spec §5.8(删除后能重新接线)。purge 此后要把凭据行置为
「待重铸」,credential 要对该行重铸新 key;两条写路径都靠「受影响行数」分辨
并发,所以存储层先备好带条件的语句(两条路由的改动在后续提交)。

- db/openvikingCredentials.ts 新增三条语句:markPendingRemint(WHERE 带旧
  ov_user_id)、remint(WHERE 带读到的行上的 id 与空 key)、getByOvUserIdExcluding
  (占用检查排除本用户自己的行);database.ts 与 postgresDatabase.ts 各实现一份,
  Store 类型由 sqlite 方法面自动派生,typecheck 的漂移守卫逼 pg 同步
- pg 侧三条新方法与 getOpenVikingCredential 改走 strict 原语:生产跑在
  Postgres 上,自吞降级成「0 行 / 没查到」会让路由把存储故障误读成并发结果

测试:openvikingCredentials.db.test.ts(真 SQLite,11 例)与
openvikingCredentials.postgres.test.ts(mock pg.Pool,9 例)新增;tsc 净。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Code <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。** 注意不要在这一步执行 `git commit`。

### Task 2: `nextOvUserIdGeneration`——删除身份后的下一代 user id

背景:purge 之后不复用被删的 id——上游删除是异步任务,同一个 id 在删除完成前被重建,可能被稍后执行的删除任务一并删掉(spec §5.8)。规则:旧 id 形如 `<基形>-g<N>` 则取 `<基形>-g<N+1>`,否则取 `<旧 id>-g2`;总长不超过 64,必要时截基形、保后缀。它是纯函数,放在 `credentialRoutes.ts`(`ovUserSlug` 旁边,同为 slug 形态函数),purge 路由与 Task 4 的占用推进都从这里 import。

**Files:**
- Modify: `server/src/modules/openviking/credentialRoutes.ts`(`ovUserSlug`,HEAD L44-57;在它之后、`interface OvAdminUserRow` L59 之前插入)
- Modify: `server/test/openvikingCredentialRoutes.test.ts`(import 在 HEAD L5;文件尾追加一个 `describe`)
- Test: `server/test/openvikingCredentialRoutes.test.ts`

- [ ] **Step 1: 写失败测试。** 在 `server/test/openvikingCredentialRoutes.test.ts` 里做两处改动。先把 HEAD L5 的 import 改为:

<!-- part: server/test/openvikingCredentialRoutes.test.ts -->
```ts
import { nextOvUserIdGeneration, ovUserSlug } from '../src/modules/openviking/credentialRoutes.js';
```

  再在文件末尾(现有 `describe('ovUserSlug', …)` 的闭合 `});` 之后)追加:

<!-- part: server/test/openvikingCredentialRoutes.test.ts -->
```ts

describe('nextOvUserIdGeneration(删除身份后的新一代 user id)', () => {
  it('首代 id(没有 -gN 后缀)→ <旧 id>-g2', () => {
    expect(nextOvUserIdGeneration('u1')).toBe('u1-g2');
    expect(nextOvUserIdGeneration('alice-doe-1a2b3c4d')).toBe('alice-doe-1a2b3c4d-g2');
  });

  it('已是 <基形>-g<N> → <基形>-g<N+1>;多段时取最后一段 -gN', () => {
    expect(nextOvUserIdGeneration('u1-g2')).toBe('u1-g3');
    expect(nextOvUserIdGeneration('u1-g9')).toBe('u1-g10');
    expect(nextOvUserIdGeneration('u1-g2-g3')).toBe('u1-g2-g4');
  });

  it('形似但不是代数后缀的 id 不被误判(哈希后缀是十六进制,不含 g)', () => {
    expect(nextOvUserIdGeneration('u1-gx')).toBe('u1-gx-g2');
    expect(nextOvUserIdGeneration('u1-g2x')).toBe('u1-g2x-g2');
  });

  it('总长不超过 64:超长时截基形、保后缀', () => {
    // 64 位的干净 id:基形截到 61 位给 -g2 让位
    const long64 = 'x'.repeat(64);
    expect(nextOvUserIdGeneration(long64)).toBe(`${'x'.repeat(61)}-g2`);
    expect(nextOvUserIdGeneration(long64)).toHaveLength(64);
    // 63 位:基形 + -g10 仍是 64,不用截
    expect(nextOvUserIdGeneration(`${'x'.repeat(60)}-g9`)).toBe(`${'x'.repeat(60)}-g10`);
    // 64 位:后缀多了一位,基形截一位
    expect(nextOvUserIdGeneration(`${'x'.repeat(61)}-g9`)).toBe(`${'x'.repeat(60)}-g10`);
  });

  it('不超过 64 的 id 原样保留基形,不截', () => {
    expect(nextOvUserIdGeneration(`${'x'.repeat(61)}`)).toBe(`${'x'.repeat(61)}-g2`);
  });
});
```

- [ ] **Step 2: 跑一遍确认失败。**

  ```bash
  npx vitest run server/test/openvikingCredentialRoutes.test.ts
  ```

  预期:`Tests  5 failed | 5 passed (10)`;5 例失败原因都是 `TypeError: nextOvUserIdGeneration is not a function`,原有 5 例 `ovUserSlug` 仍通过。

- [ ] **Step 3: 写最小实现。** 在 `server/src/modules/openviking/credentialRoutes.ts` 的 `ovUserSlug` 函数(以 HEAD L57 的 `}` 结束)之后、`interface OvAdminUserRow` 之前插入(与 `ovUserSlug` 的闭合 `}` 之间空一行;它与 `interface` 之间原有的空行保持不变):

<!-- part: server/src/modules/openviking/credentialRoutes.ts -->
```ts
const OV_USER_ID_MAX = 64;
// 代数后缀「-g<N>」:取最后一段(N 为纯数字),前面的全部内容是基形。
const OV_GEN_SUFFIX_RE = /^(.*)-g(\d+)$/;

/**
 * 删除身份后的下一代 user id:「<基形>-g<N>」→「<基形>-g<N+1>」,其它形态 →
 * 「<旧 id>-g2」。purge 后不复用被删的 id——上游删除是异步任务,同一个 id 在
 * 删除完成前被重建,可能被稍后执行的删除任务一并删掉(批次 1 spec §5.8)。
 * 总长不超过 64:超长时截基形、保后缀。
 */
export function nextOvUserIdGeneration(ovUserId: string): string {
  const match = OV_GEN_SUFFIX_RE.exec(ovUserId);
  const base = match ? match[1] : ovUserId;
  // BigInt:代数只是单调递增的序号,不参与运算,不必为理论上的溢出设兜底分支。
  const generation = match ? BigInt(match[2]) + 1n : 2n;
  const suffix = `-g${generation}`;
  if (base.length + suffix.length <= OV_USER_ID_MAX) return `${base}${suffix}`;
  return `${base.slice(0, OV_USER_ID_MAX - suffix.length)}${suffix}`;
}
```

  实现要点:正则的 `(.*)` 贪婪,所以多段 `-gN` 取最后一段;`-g` 后必须全是数字到结尾才算代数后缀(`u1-gx`、`u1-g2x` 都不算)。按 spec 字面做纯截断(截断点落在 `-` 上会得到 `--gN`,见 §4 待确认第 8 条)。

- [ ] **Step 4: 跑测试确认通过,并过一遍类型检查。**

  ```bash
  npx vitest run server/test/openvikingCredentialRoutes.test.ts
  npx tsc -p server/tsconfig.json; echo "exit=$?"
  ```

  预期:`Tests  10 passed (10)`;tsc 无输出、`exit=0`(target 是 ES2022,`1n` / `2n` 字面量可用)。

- [ ] **Step 5: 提交检查点。** 本任务涉及的文件:
  - `server/src/modules/openviking/credentialRoutes.ts`
  - `server/test/openvikingCredentialRoutes.test.ts`

  拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add -- server/src/modules/openviking/credentialRoutes.ts server/test/openvikingCredentialRoutes.test.ts
git commit -m "$(cat <<'EOF'
新增:OpenViking 删除身份后的下一代 user id——基形-gN+1,总长不超过 64

purge 之后不复用被删的 id:上游删除是异步任务,同一个 id 在删除完成前被重建,
可能被稍后执行的删除任务一并删掉(批次 1 spec §5.8)。

测试:openvikingCredentialRoutes.test.ts +5 例。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Code <noreply@anthropic.com>
EOF
)"
```

  **等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 3: purge 路由——删完置待重铸,影响 0 行时重读分辨

背景(spec §5.8、§7):此前 `handleOpenVikingPurge` 调 Admin DELETE 之后不动 `openviking_credentials`;`handleOpenVikingCredential` 见表里有 key 就原样返回——点一次删除,本机与同账号所有设备的 capture 与工具面持续 401。现在 Admin DELETE 被接受(2xx,或 404 表示已不存在)之后,以 `WHERE platform_user_id = <本用户> AND ov_user_id = <旧值>` 为条件把 `api_key` 置空、`ov_user_id` 换成下一代。条件更新影响 0 行(同账号两台设备并发 purge,后到的那台读到的是旧行)时重读该行,**两种分支是 spec 明文要求**:已是待重铸 → 幂等成功;期间已被重铸 → 409(本次 DELETE 删掉的是旧身份,刚重建的新身份还在,按成功返回会让用户误以为云端记忆已清空;重试会走正常路径删掉新身份)。标记本身失败 → 500(spec §7:不清空任何东西,用户可重试,Admin DELETE 幂等)。

**Files:**
- Modify: `server/src/modules/openviking/purgeRoutes.ts`(整文件;HEAD 共 53 行:头注释 L1-6、import L7-12、`purgeOvUser` L14-33、`handleOpenVikingPurge` L35-53)
- Modify(整文件重写): `server/test/openvikingPurgeRoutes.wire.test.ts`(HEAD 共 191 行,7 例)
- Test: `server/test/openvikingPurgeRoutes.wire.test.ts`

- [ ] **Step 1: 改写 purge 的 wire 测试(mock 补新方法 + 新用例),先让它失败。** 用下面的内容**整文件覆盖** `server/test/openvikingPurgeRoutes.wire.test.ts`。相对 HEAD:mock db 补 `markOpenVikingCredentialPendingRemint`(**如实执行 WHERE** 并返回受影响行数,否则路由分辨并发用的「0 行」测不出来);`getOpenVikingCredential` 改为**返回快照(拷贝)**——真驱动每次读都产出新对象,返回活引用会让并发用例里后到者「读到」先到者写入之后的值(写这条测试时踩过:并发用例因此误判为「行被换代两次」);既有 7 例保留,其中 3 例补了「有没有置待重铸」的断言;新增 10 例。

<!-- file: server/test/openvikingPurgeRoutes.wire.test.ts -->
```ts
// OpenViking 云端记忆删除端点 wire 测试(数据与隐私 spec §6.4;批次 1 spec §5.8
// 的「删除后能重新接线」)。
// 与 openvikingCredentialRoute.wire.test.ts 同款薄契约:mock
// requireAgentIdentity(400 缺 device_id / 401 缺 JWT)、getDatabase(内存行,
// 条件更新如实执行 WHERE)、global fetch(Admin API)。断言 WIRING 与幂等契约:
//   · 从未铸 key(无存量行)→ 200 purged:true,零 fetch
//   · OV Admin DELETE → 202(异步任务式删除)= 成功;404 = 已不存在 = 幂等成功
//   · 其余非 ok / OV 不可达 → 502 openviking_purge_failed
//   · DELETE 被接受后把凭据行置为「待重铸」(api_key 清空、ov_user_id 换新一代);
//     条件更新影响 0 行时重读分辨:已是待重铸 → 幂等成功;期间已被重铸 → 409
import { beforeEach, describe, expect, it, vi, afterEach } from 'vitest';
import type { Request, Response, NextFunction } from 'express';
import { ApiError } from '../src/errors.js';
import { handleOpenVikingPurge } from '../src/modules/openviking/purgeRoutes.js';
import type { OpenVikingCredential } from '../src/db/openvikingCredentials.js';

const jwtState = { valid: false, userId: 'u1' };
interface MarkCall {
  platformUserId: string;
  expectedOvUserId: string;
  nextOvUserId: string;
}
const dbState: {
  rows: OpenVikingCredential[];
  available: boolean;
  marks: MarkCall[];
  /** 置 true:存储层的条件更新抛错(模拟 PG 连接被重置)。 */
  markThrows: boolean;
  /** 置 true:条件更新不抛错但影响 0 行且不改任何东西(模拟标记没落上)。 */
  markAffectsNothing: boolean;
} = {
  rows: [],
  available: true,
  marks: [],
  markThrows: false,
  markAffectsNothing: false,
};

vi.mock('../src/modules/agent/routes.js', () => ({
  requestDeviceId: vi.fn((req: { header?: (n: string) => string | undefined }) =>
    req?.header?.('x-aliang-device-id'),
  ),
  requireAgentIdentity: vi.fn(async (req: { header?: (n: string) => string | undefined }, deviceId: string) => {
    if (!deviceId) throw new ApiError(400, 'device_id_required');
    if (!jwtState.valid) throw new ApiError(401, 'authentication_required');
    return { userId: jwtState.userId, deviceId };
  }),
}));

vi.mock('../src/store.js', () => ({
  getDatabase: vi.fn(() =>
    dbState.available
      ? {
          // 返回快照(拷贝)而不是行对象本身:真驱动每次读都产出新对象,
          // 返回活引用会让并发用例里后到者「读到」先到者写入之后的值。
          getOpenVikingCredential: async (pid: string) => {
            const found = dbState.rows.find(r => r.platformUserId === pid);
            return found ? { ...found } : undefined;
          },
          // 如实执行 WHERE:平台用户与旧 ov_user_id 都对上才改,返回受影响行数。
          // 不如实执行(WHERE 走样)的话,路由分辨并发用的「0 行」就测不出来。
          markOpenVikingCredentialPendingRemint: async (
            pid: string,
            expectedOv: string,
            nextOv: string,
          ): Promise<number> => {
            dbState.marks.push({
              platformUserId: pid,
              expectedOvUserId: expectedOv,
              nextOvUserId: nextOv,
            });
            if (dbState.markThrows) throw new Error('pg connection reset');
            if (dbState.markAffectsNothing) return 0;
            const target = dbState.rows.find(
              r => r.platformUserId === pid && r.ovUserId === expectedOv,
            );
            if (!target) return 0;
            target.apiKey = '';
            target.ovUserId = nextOv;
            return 1;
          },
        }
      : null,
  ),
}));

const fetchMock = vi.fn();

function stubFetchOnce(status: number, body: unknown) {
  fetchMock.mockImplementationOnce(async () => ({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
    text: async () => JSON.stringify(body),
  }));
}

/**
 * Admin DELETE 在途期间,同账号另一台设备把行改掉了(先完成的那台 purge,或
 * purge 之后某台设备的重铸)。路由在「读行」与「置待重铸」之间唯一的让出点
 * 就是这次 DELETE 的 await——在这里改行,后到的条件更新必然落 0 行。
 */
function stubDeleteThenRowBecomes(status: number, nextRow: OpenVikingCredential) {
  fetchMock.mockImplementationOnce(async () => {
    dbState.rows = [nextRow];
    return {
      ok: status >= 200 && status < 300,
      status,
      json: async () => ({}),
      text: async () => '{}',
    };
  });
}

type JsonRes = { status: (c: number) => JsonRes; json: (b: unknown) => JsonRes; _code?: number; _json?: unknown };

function runHandler(req: { header?: (n: string) => string | undefined }) {
  let captured: unknown;
  const next = (e: unknown) => {
    captured = e;
  };
  const res = {
    status(code: number) {
      this._code = code;
      return this;
    },
    json(body: unknown) {
      this._json = body;
      return this;
    },
  } as unknown as Response;
  const out = handleOpenVikingPurge(
    req as unknown as Request,
    res,
    next as unknown as NextFunction,
  );
  // handler 是 async:等它落定后再读捕获结果
  return (out as unknown as Promise<void>).then(() => ({
    json: (res as unknown as JsonRes)._json as Record<string, unknown> | undefined,
    code: (res as unknown as JsonRes)._code as number | undefined,
    err: captured as ApiError | undefined,
  }));
}

const reqWith = (deviceId?: string) => ({
  header: (n: string) =>
    n.toLowerCase() === 'x-aliang-device-id' ? deviceId : undefined,
});

const row = (ovUserId: string, accountId: string, apiKey = 'sk-stored'): OpenVikingCredential => ({
  platformUserId: 'u1',
  ovUserId,
  accountId,
  apiKey,
  createdAt: '2026-11-21T00:00:00Z',
});

describe('POST /api/agent/openviking/purge', () => {
  beforeEach(() => {
    jwtState.valid = false;
    jwtState.userId = 'u1';
    dbState.rows = [];
    dbState.available = true;
    dbState.marks = [];
    dbState.markThrows = false;
    dbState.markAffectsNothing = false;
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    vi.stubEnv('OPENVIKING_ROOT_KEY', 'test-root-key');
    vi.stubEnv('OPENVIKING_ADMIN_BASE', 'http://ov-admin.example');
    delete process.env.OPENVIKING_ACCOUNT;
  });
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('无存量行(从未铸 key)→ 200 {status:"ok",purged:true},不发起任何 fetch、不动表(幂等)', async () => {
    jwtState.valid = true;
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    expect(json).toEqual({ status: 'ok', purged: true });
    expect(fetchMock).not.toHaveBeenCalled();
    expect(dbState.marks).toHaveLength(0);
  });

  it('有行 + DELETE 202 → 200 purged:true;fetch 打 Admin users/{ovUserId},Bearer ROOT key,方法 DELETE', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    stubFetchOnce(202, {
      status: 'ok',
      result: { account_id: 'aliang', user_id: 'u1', status: 'deleting', task_id: 't-1' },
    });
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    expect(json).toEqual({ status: 'ok', purged: true });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://ov-admin.example/api/v1/admin/accounts/aliang/users/u1');
    expect(init.method).toBe('DELETE');
    expect((init.headers as Record<string, string>).Authorization).toBe(
      'Bearer test-root-key',
    );
  });

  it('DELETE 404 → 仍 200 purged:true(幂等:已不存在=删成);accountId 空 → 回落默认账户', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', '')]; // accountId 留痕为空(历史行)→ 回落 ovAccount() 默认
    stubFetchOnce(404, { status: 'error', error: { code: 'NOT_FOUND' } });
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    expect(json).toEqual({ status: 'ok', purged: true });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://ov-admin.example/api/v1/admin/accounts/aliang/users/u1');
    expect(init.method).toBe('DELETE');
    // 404 也算「删除被接受」:行照样置为待重铸(新 agent + 旧 PhoneServer 窗口里
    // 被删过身份的账号,靠这一次把作废的 key 换掉——spec §9 的恢复步骤)
    expect(dbState.marks).toEqual([
      { platformUserId: 'u1', expectedOvUserId: 'u1', nextOvUserId: 'u1-g2' },
    ]);
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'u1-g2', apiKey: '' });
  });

  it('DELETE 接受后把行置为待重铸:api_key 清空、首代 id → <旧 id>-g2', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    stubFetchOnce(202, { status: 'ok', result: { status: 'deleting', task_id: 't-1' } });
    const { err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    expect(dbState.marks).toEqual([
      { platformUserId: 'u1', expectedOvUserId: 'u1', nextOvUserId: 'u1-g2' },
    ]);
    expect(dbState.rows[0]).toEqual({
      platformUserId: 'u1',
      ovUserId: 'u1-g2',
      accountId: 'aliang',
      apiKey: '',
      createdAt: '2026-11-21T00:00:00Z',
    });
  });

  it('已是 -gN 的 id → -gN+1;DELETE 打的仍是读到的旧 id', async () => {
    jwtState.valid = true;
    dbState.rows = [row('alice-doe-1a2b3c4d-g5', 'aliang')];
    stubFetchOnce(202, { status: 'ok', result: { status: 'deleting', task_id: 't-2' } });
    const { err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    const [url] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe(
      'http://ov-admin.example/api/v1/admin/accounts/aliang/users/alice-doe-1a2b3c4d-g5',
    );
    expect(dbState.marks).toEqual([
      {
        platformUserId: 'u1',
        expectedOvUserId: 'alice-doe-1a2b3c4d-g5',
        nextOvUserId: 'alice-doe-1a2b3c4d-g6',
      },
    ]);
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'alice-doe-1a2b3c4d-g6', apiKey: '' });
  });

  it('超长 id:新一代总长不超过 64(截基形、保后缀)', async () => {
    jwtState.valid = true;
    const long64 = 'x'.repeat(64);
    dbState.rows = [row(long64, 'aliang')];
    stubFetchOnce(202, { status: 'ok', result: { status: 'deleting', task_id: 't-3' } });
    const { err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    expect(dbState.marks[0]?.nextOvUserId).toBe(`${'x'.repeat(61)}-g2`);
    expect(dbState.marks[0]?.nextOvUserId).toHaveLength(64);
  });

  it('条件更新影响 0 行且行已是待重铸态(同账号另一台设备先完成 purge)→ 按幂等成功,不报错', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    stubDeleteThenRowBecomes(202, row('u1-g2', 'aliang', ''));
    const { json, err } = await runHandler(reqWith('dev-2'));
    expect(err).toBeUndefined();
    expect(json).toEqual({ status: 'ok', purged: true });
    expect(dbState.marks).toEqual([
      { platformUserId: 'u1', expectedOvUserId: 'u1', nextOvUserId: 'u1-g2' },
    ]);
    // 行没被二次推进(仍是先到者置下的那一带)
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'u1-g2', apiKey: '' });
  });

  it('条件更新影响 0 行且期间已被重铸 → 409 openviking_purge_reminted,不按成功返回', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    // DELETE 在途期间:另一台设备 purge 完成并把行置为待重铸,随后某台设备已重铸出 new-key
    stubDeleteThenRowBecomes(202, row('u1-g2', 'aliang', 'sk-reminted'));
    const { json, err } = await runHandler(reqWith('dev-2'));
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(409);
    expect((err as ApiError).code).toBe('openviking_purge_reminted');
    // 新身份原样保留:409 之后用户重试,重试会走正常路径删掉它
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'u1-g2', apiKey: 'sk-reminted' });
  });

  it('条件更新落 0 行后行已不在 → 没有可标记的行,按幂等成功返回', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    fetchMock.mockImplementationOnce(async () => {
      dbState.rows = [];
      return { ok: true, status: 202, json: async () => ({}), text: async () => '{}' };
    });
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(err).toBeUndefined();
    expect(json).toEqual({ status: 'ok', purged: true });
  });

  it('标记失败(存储层抛错)→ 500 openviking_purge_mark_failed,不返回成功;行里的旧 key 不被动', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    stubFetchOnce(202, { status: 'ok', result: { status: 'deleting', task_id: 't-4' } });
    dbState.markThrows = true;
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(500);
    expect((err as ApiError).code).toBe('openviking_purge_mark_failed');
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'u1', apiKey: 'sk-stored' });
  });

  it('条件更新落 0 行而行上的 id 仍是旧值(标记没落上)→ 500 openviking_purge_mark_failed,不按成功返回', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    stubFetchOnce(202, { status: 'ok', result: { status: 'deleting', task_id: 't-5' } });
    dbState.markAffectsNothing = true;
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(500);
    expect((err as ApiError).code).toBe('openviking_purge_mark_failed');
  });

  it('DELETE 500 → ApiError 502 openviking_purge_failed(next 透传);不置待重铸', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    stubFetchOnce(500, { status: 'error' });
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(502);
    expect((err as ApiError).code).toBe('openviking_purge_failed');
    expect(dbState.marks).toHaveLength(0);
  });

  it('fetch 抛错(OV 不可达)→ ApiError 502 openviking_purge_failed;不置待重铸', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    fetchMock.mockImplementationOnce(async () => {
      throw new Error('ECONNREFUSED');
    });
    const { json, err } = await runHandler(reqWith('dev-1'));
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(502);
    expect((err as ApiError).code).toBe('openviking_purge_failed');
    expect(dbState.marks).toHaveLength(0);
  });

  it('并发:同账号两台设备同时 purge → 都 200,行只换代一次', async () => {
    jwtState.valid = true;
    dbState.rows = [row('u1', 'aliang')];
    // DELETE 让出一个宏任务:两台设备都停在「已读旧行、等 DELETE」上再一起往下走
    fetchMock.mockImplementation(async () => {
      await new Promise(resolve => setTimeout(resolve, 5));
      return { ok: true, status: 202, json: async () => ({}), text: async () => '{}' };
    });
    const [first, second] = await Promise.all([runHandler(reqWith('dev-1')), runHandler(reqWith('dev-2'))]);
    expect(first.err).toBeUndefined();
    expect(second.err).toBeUndefined();
    expect(first.json).toEqual({ status: 'ok', purged: true });
    expect(second.json).toEqual({ status: 'ok', purged: true });
    // 两台读到的是同一旧行 → 都带着旧 id 去标记;先到者改 1 行,后到者 0 行后重读认出待重铸态
    expect(dbState.marks).toEqual([
      { platformUserId: 'u1', expectedOvUserId: 'u1', nextOvUserId: 'u1-g2' },
      { platformUserId: 'u1', expectedOvUserId: 'u1', nextOvUserId: 'u1-g2' },
    ]);
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'u1-g2', apiKey: '' });
  });

  it('缺 device_id → 400 device_id_required;JWT 无效 → 401 authentication_required(照 credential wire 同款薄契约)', async () => {
    const noDevice = await runHandler(reqWith(undefined));
    expect((noDevice.err as ApiError).status).toBe(400);
    expect((noDevice.err as ApiError).code).toBe('device_id_required');

    const noJwt = await runHandler(reqWith('dev-1')); // jwtState.valid 默认 false
    expect((noJwt.err as ApiError).status).toBe(401);
    expect((noJwt.err as ApiError).code).toBe('authentication_required');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('DB 不可用 → 503 database_unavailable', async () => {
    jwtState.valid = true;
    dbState.available = false;
    const { err } = await runHandler(reqWith('dev-1'));
    expect((err as ApiError).status).toBe(503);
    expect((err as ApiError).code).toBe('database_unavailable');
  });

  it('ROOT key 未配置 → 503 openviking_root_key_unconfigured(环境前置里唯一会 503 的项:ADMIN_BASE 有缺省值)', async () => {
    jwtState.valid = true;
    vi.stubEnv('OPENVIKING_ROOT_KEY', '');
    dbState.rows = [row('u1', 'aliang')];
    const { err } = await runHandler(reqWith('dev-1'));
    expect((err as ApiError).status).toBe(503);
    expect((err as ApiError).code).toBe('openviking_root_key_unconfigured');
    expect(fetchMock).not.toHaveBeenCalled();
    expect(dbState.marks).toHaveLength(0);
  });
});
```

- [ ] **Step 2: 跑一遍确认失败。**

  ```bash
  npx vitest run server/test/openvikingPurgeRoutes.wire.test.ts
  ```

  预期:`Test Files  1 failed (1)`、`Tests  9 failed | 8 passed (17)`。失败的 9 例:404 置待重铸、首代换 id、`-gN+1`、超长截断、0 行已是待重铸、0 行已被重铸、标记抛错、标记没落上、并发两台设备。典型断言消息:`expected [] to deeply equal [ { platformUserId: 'u1', …(2) } ]`(路由还没去标记)、`expected { status: 'ok', purged: true } to be undefined`(本该 409 / 500 的却按成功返回——这正是要修的缺陷)、`expected undefined to be 'xxxxxxxx…'`。通过的 8 例是不依赖新行为的既有用例与「行已不在」。

- [ ] **Step 3: 改 purge 路由。** 用下面的内容**整文件覆盖** `server/src/modules/openviking/purgeRoutes.ts`。相对 HEAD:`purgeOvUser` 一行未动;import 增加 `nextOvUserIdGeneration` 与 `type Store`;新增 `markPendingRemint`(置待重铸 + 影响 0 行的重读分支);handler 在 DELETE 成功后调用它。

<!-- file: server/src/modules/openviking/purgeRoutes.ts -->
```ts
// OpenViking 云端记忆删除端点(spec 2026-11-27 数据与隐私 §6.4;批次 1 spec §5.8):
// POST /api/agent/openviking/purge。幂等:从未铸 key(无存量行)→ 200
// purged:true;DELETE 404(已不存在)→ 200 幂等成功。OV Admin 删除契约
// (2026-11-27 集群实测):DELETE → 202 {status:"ok",result:{status:"deleting",
// task_id}}(异步任务式,即刻从列表消失);重复 DELETE → 202 同 task_id。
// ROOT key 只在本服务 env(OPENVIKING_ROOT_KEY),与 credential 同源。
//
// 删除被接受之后把凭据行置为「待重铸」(api_key 清空、ov_user_id 换新一代):
// 此前 purge 不动 openviking_credentials,而 credential 路由见表里有 key 就原样
// 返回——点一次删除,本机与同账号所有设备的 capture 与工具面持续 401。置为
// 待重铸后,设备的下一次 credential 请求会对新 id 重铸 key(credentialRoutes.ts)。
import type { Request, Response, NextFunction } from 'express';
import { ApiError } from '../../errors.js';
import { getDatabase, type Store } from '../../store.js';
import { logger } from '../../shared/logging.js';
import { requireAgentIdentity, requestDeviceId } from '../agent/routes.js';
import { nextOvUserIdGeneration, ovAccount, ovAdminFetch, ovRootKey } from './credentialRoutes.js';

// 删除调用:成功=202(resp.ok 覆盖);404=已不存在=幂等成功;其余非 ok /
// OV 不可达(连接失败、超时)→ 502 openviking_purge_failed。
async function purgeOvUser(account: string, ovUserId: string): Promise<void> {
  const rootKey = ovRootKey();
  let resp: Awaited<ReturnType<typeof ovAdminFetch>>;
  try {
    resp = await ovAdminFetch(
      `/api/v1/admin/accounts/${encodeURIComponent(account)}/users/${encodeURIComponent(ovUserId)}`,
      { method: 'DELETE', headers: { Authorization: `Bearer ${rootKey}` } },
    );
  } catch (error) {
    logger.warn(`openviking-purge: admin delete unreachable user=${ovUserId} err=${String(error)}`);
    throw new ApiError(502, 'openviking_purge_failed');
  }
  if (resp.status === 404) return; // 幂等:目标已不存在
  if (!resp.ok) {
    logger.warn(`openviking-purge: admin delete failed user=${ovUserId} status=${resp.status}`);
    throw new ApiError(502, 'openviking_purge_failed');
  }
}

const PURGED = { status: 'ok', purged: true } as const;

/**
 * Admin DELETE 已被接受之后,把本用户的凭据行置为「待重铸」。
 * 条件更新带旧 ov_user_id:同账号两台设备并发 purge 时,后到者读到的是旧行,
 * 它的 UPDATE 落 0 行——此时重读该行分辨:
 *   · 已是待重铸态(key 为空且 id 已换代)→ 幂等成功;
 *   · 期间已被重铸(key 非空且 id 已换代)→ 409:本次 DELETE 删的是旧身份,
 *     刚重建的新身份还在,按成功返回会让用户误以为云端记忆已清空。重试会走
 *     正常路径删掉新身份。
 */
async function markPendingRemint(
  db: Store,
  platformUserId: string,
  oldOvUserId: string,
): Promise<{ status: 'ok'; purged: true }> {
  let changed: number;
  try {
    changed = await db.markOpenVikingCredentialPendingRemint(
      platformUserId,
      oldOvUserId,
      nextOvUserIdGeneration(oldOvUserId),
    );
  } catch (error) {
    // 标记失败不得按成功返回(spec §7):行里仍是旧 key,设备会带着作废 key 空转
    // 而用户以为已删干净。不清空任何东西——Admin DELETE 幂等,用户可重试 purge。
    logger.warn(
      `openviking-purge: mark pending-remint failed ov=${oldOvUserId} err=${String(error)}`,
    );
    throw new ApiError(500, 'openviking_purge_mark_failed');
  }
  if (changed > 0) return { ...PURGED };
  const current = await db.getOpenVikingCredential(platformUserId);
  // 行已不在:没有可标记的凭据,设备下次会走首铸。
  if (!current || (current.apiKey === '' && current.ovUserId !== oldOvUserId)) {
    logger.info(
      `openviking-purge: pending-remint already in place ov=${oldOvUserId} current=${current?.ovUserId ?? '<gone>'}`,
    );
    return { ...PURGED };
  }
  if (current.apiKey !== '' && current.ovUserId !== oldOvUserId) {
    logger.warn(
      `openviking-purge: identity reminted during purge ov=${oldOvUserId} current=${current.ovUserId}`,
    );
    throw new ApiError(
      409,
      'openviking_purge_reminted',
      '云端记忆在删除期间已重新建立,请再点一次「删除云端记忆」',
    );
  }
  // 走到这里的只剩「行上的 id 仍是旧值」:标记没有落上,同样不得按成功返回。
  throw new ApiError(500, 'openviking_purge_mark_failed');
}

export async function handleOpenVikingPurge(req: Request, res: Response, next: NextFunction): Promise<void> {
  try {
    const deviceId = requestDeviceId(req);
    const identity = await requireAgentIdentity(req, deviceId);
    const db = getDatabase();
    if (!db) throw new ApiError(503, 'database_unavailable');
    const existing = await db.getOpenVikingCredential(identity.userId);
    if (!existing) {
      // 从未铸 key:平台云端无该账户任何数据,幂等成功(spec §6.4)。
      res.json({ ...PURGED });
      return;
    }
    await purgeOvUser(existing.accountId || ovAccount(), existing.ovUserId);
    res.json(await markPendingRemint(db, identity.userId, existing.ovUserId));
  } catch (error) {
    logger.warn(`openviking-purge: request failed err=${String(error)}`);
    next(error);
  }
}
```

  实现要点(逐条对应测试):
  - **顺序不能反**:先 Admin DELETE,被接受之后才标记。DELETE 失败(502)或 ROOT key 未配置(503,由 `purgeOvUser` 里的 `ovRootKey()` 抛出)直接走 `next(error)`,不碰凭据行。
  - **404 也算被接受**:「新 agent + 旧 PhoneServer」窗口里被删过身份的账号,升级后点一次 purge 就能把作废的 key 换掉(spec §9 的恢复步骤),靠的就是这一条。
  - **标记抛错 → 500**:条件更新在 pg 侧是 strict 原语(Task 1 Step 9),存储层故障会 reject,在这里接住转成明确错误码。
  - **影响 0 行后的三分支**:重读的行 (a) 已不在,或 key 为空且 id 已换代 → 幂等成功;(b) key 非空且 id 已换代 → 409;(c) id 仍是旧值 → 标记没落上 → 500。spec 只定义了 (a) 的后半与 (b);(a) 的前半与 (c) 是为让分支完备而补的(§4 待确认第 2 条)。
  - 409 带 `detail`(ApiError 第三个参数,进响应 body):agent 侧把非 200 的 body 原文透传给前端,这句「请再点一次」就是给用户看的重试提示(§4 待确认第 6 条)。

- [ ] **Step 4: 跑测试确认通过,并过一遍类型检查。**

  ```bash
  npx vitest run server/test/openvikingPurgeRoutes.wire.test.ts
  npx tsc -p server/tsconfig.json; echo "exit=$?"
  ```

  预期:`Tests  17 passed (17)`;tsc 无输出、`exit=0`。

- [ ] **Step 5: 提交检查点。** 本任务涉及的文件:
  - `server/src/modules/openviking/purgeRoutes.ts`
  - `server/test/openvikingPurgeRoutes.wire.test.ts`

  拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add -- server/src/modules/openviking/purgeRoutes.ts server/test/openvikingPurgeRoutes.wire.test.ts
git commit -m "$(cat <<'EOF'
修复:OpenViking purge 删完把凭据行置为待重铸——不再让账号在删除后持续 401

Admin DELETE 被接受(2xx 或 404)之后,以 platform_user_id + 旧 ov_user_id 为条件
把 api_key 清空、ov_user_id 换下一代。条件更新影响 0 行(同账号两台设备并发
purge,后到者读到旧行)时重读分辨:已是待重铸 → 幂等成功;期间已被重铸 →
409 openviking_purge_reminted(本次删的是旧身份,新身份还在,重试即删);
标记失败 → 500 openviking_purge_mark_failed,不按成功返回。

测试:openvikingPurgeRoutes.wire.test.ts 的 mock 补新方法并如实执行 WHERE,
7 例既有用例随行为同步,新增 10 例(含两台设备并发 purge)。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Code <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

### Task 4: credential 路由——占用检查、内存推进、条件写回、至多 3 次重走

背景(spec §5.8):purge 置下的「待重铸」行(有行、`api_key` 为空)到了 credential 路由,现状是「沿用该行 `ov_user_id` 走 reconcile」加一次**无条件 upsert**——会把并发 purge 刚推进的代数写回去。改为:
1. **占用检查**:铸 key 之前逐个候选查「`ov_user_id` = 候选 且 `platform_user_id` ≠ 本用户」(本行的 id 就是候选,不排除本用户会把自己当成占用;只按 `ov_user_id` 查又会漏判别人)。被占就在**内存里**把候选 id 推进一代(最多 5 代,仍冲突回落带哈希后缀的 slug),每个候选都查到无人占用为止。
2. **条件写回**:一次 UPDATE——`WHERE platform_user_id = <本用户> AND ov_user_id = <本次读到的行上的 id> AND api_key = ''`,`SET ov_user_id = <最终 id>, api_key = <新 key>`(实现里另带 `account_id = <本次铸造账户>`,理由见 §4 第 1 条)。推进与写回一步完成,中途不落库。
3. **影响 0 行**说明期间行被别人动过(另一台设备 purge 推进了代数,或同账号另一台设备并发请求、先到者已写回):丢弃本次铸的 key,重读该行**重新进入主流程**(已有 key 就原样返回;仍为空就对行上的 id 重铸),至多 3 次,超出 409。

**Files:**
- Modify: `server/test/openvikingCredentialRoute.wire.test.ts`(`vi.mock('../src/store.js', …)` 整段,HEAD L28-40;`it('mint 失败 → reconcile …')` HEAD L150 之前插入一例)
- Create: `server/test/openvikingCredentialRemint.wire.test.ts`
- Modify: `server/src/modules/openviking/credentialRoutes.ts`(头注释 HEAD L10-11 与 import L12-16;常量 L22-23;`mintDeduped` L143-149 之后插入三个助手;`handleOpenVikingCredential` L151-193 整个替换)
- Test: 上面两个测试文件

- [ ] **Step 1: 既有 wire 测试的 mock 补新方法,并加一例回归,先让它失败。** 打开 `server/test/openvikingCredentialRoute.wire.test.ts`,把 `vi.mock('../src/store.js', …)` 整段(HEAD L28 的 `vi.mock(` 起,到 L40 的 `}));` 止)替换为下面这段。变化:两个读方法改为返回快照;新增 `getOpenVikingCredentialByOvUserIdExcludingPlatformUser`、`markOpenVikingCredentialPendingRemint`、`remintOpenVikingCredential`,**都如实执行 WHERE 并返回受影响行数**。

<!-- part: server/test/openvikingCredentialRoute.wire.test.ts -->
```ts
// 内存行 mock。读返回快照(拷贝)而不是行对象本身——真驱动每次读都产出新对象,
// 返回活引用会让并发场景里后到者「读到」先到者写入之后的值。条件更新如实执行
// WHERE 并返回受影响行数(删除后重铸路径的路由级用例在
// openvikingCredentialRemint.wire.test.ts 里用真 SQLite 驱动跑,这里只保证
// 既有首铸用例的 mock 面与新 Store 方法对齐)。
vi.mock('../src/store.js', () => ({
  getDatabase: vi.fn(() => ({
    getOpenVikingCredential: async (pid: string) => {
      const found = dbState.rows.find(r => r.platformUserId === pid);
      return found ? { ...found } : undefined;
    },
    getOpenVikingCredentialByOvUserId: async (ov: string) => {
      const found = dbState.rows.find(r => r.ovUserId === ov);
      return found ? { ...found } : undefined;
    },
    getOpenVikingCredentialByOvUserIdExcludingPlatformUser: async (ov: string, pid: string) => {
      const found = dbState.rows.find(r => r.ovUserId === ov && r.platformUserId !== pid);
      return found ? { ...found } : undefined;
    },
    markOpenVikingCredentialPendingRemint: async (pid: string, expectedOv: string, nextOv: string) => {
      const target = dbState.rows.find(r => r.platformUserId === pid && r.ovUserId === expectedOv);
      if (!target) return 0;
      target.apiKey = '';
      target.ovUserId = nextOv;
      return 1;
    },
    remintOpenVikingCredential: async (
      pid: string,
      expectedOv: string,
      nextOv: string,
      apiKey: string,
      accountId: string,
    ) => {
      const target = dbState.rows.find(
        r => r.platformUserId === pid && r.ovUserId === expectedOv && r.apiKey === '',
      );
      if (!target) return 0;
      target.ovUserId = nextOv;
      target.apiKey = apiKey;
      target.accountId = accountId;
      return 1;
    },
    upsertOpenVikingCredential: async (c: OpenVikingCredential) => {
      dbState.upserts.push(c);
      dbState.rows = dbState.rows.filter(r => r.platformUserId !== c.platformUserId);
      dbState.rows.push(c);
    },
  })),
}));
```

  再在 `it('mint 失败 → reconcile 回落取回既有 key(自愈,不再 502 死锁)', …)`(HEAD L150)**之前**插入一例(插入后与 reconcile 用例之间空一行):

<!-- part: server/test/openvikingCredentialRoute.wire.test.ts -->
```ts
  it('有行无 key(purge 后的待重铸行)→ 对行上的 id 铸 key 并条件写回,不走无条件 upsert', async () => {
    jwtState.valid = true;
    dbState.rows = [
      {
        platformUserId: 'u1',
        ovUserId: 'u1-g2',
        accountId: 'aliang',
        apiKey: '',
        createdAt: '2026-11-21T00:00:00Z',
      },
    ];
    stubFetchOnce(200, {
      status: 'ok',
      result: { account_id: 'aliang', user_id: 'u1-g2', user_key: 'sk-reminted' },
    });
    const { json } = await runHandler(reqWith('dev-1'));
    expect(json?.api_key).toBe('sk-reminted');
    expect(json?.user_id).toBe('u1-g2');
    // 无条件 upsert 会把并发 purge 刚推进的代数写回去,这条路径必须走条件写回
    expect(dbState.upserts).toHaveLength(0);
    expect(dbState.rows[0]).toMatchObject({ ovUserId: 'u1-g2', apiKey: 'sk-reminted' });
  });

```

- [ ] **Step 2: 跑一遍确认失败(只多出的那一例失败)。**

  ```bash
  npx vitest run server/test/openvikingCredentialRoute.wire.test.ts
  ```

  预期:`Tests  1 failed | 7 passed (8)`;失败的是新加的一例,断言消息 `AssertionError: expected [ { platformUserId: 'u1', …(4) } ] to have a length of +0 but got 1`——现状对待重铸行走的是无条件 upsert。既有 7 例必须仍然通过(首铸、存量命中、reconcile、ROOT key、slug 碰撞、400 / 401 的行为都没变)。

- [ ] **Step 3: 写重铸路径的路由级失败测试(真 SQLite 驱动)。** 新建 `server/test/openvikingCredentialRemint.wire.test.ts`,内容如下。它把 `getDatabase()` 指向内存 SQLite 真驱动(`SQLiteDatabase` 的公有方法面就是 `Store` 类型的来源)——条件写回的 WHERE 必须如实生效,mock 出来的「影响行数」证明不了并发分支。并发用例的交错手法:路由在「读行」与「写回」之间唯一的异步让出点是铸 key 的 `await`,所以 purge 的写入安排在 fetch 桩里发生。

<!-- file: server/test/openvikingCredentialRemint.wire.test.ts -->
```ts
// OpenViking 凭据端点「删除后重铸」路径(批次 1 spec §5.8)。用真 SQLite 驱动
// (内存库)跑路由:条件写回的 WHERE 必须如实生效,mock 出来的「影响行数」证明
// 不了并发分支。并发用例靠 fetch 桩在「铸 key」这个 await 点上插入另一方的
// 写入来制造交错——那是路由在「读行」与「写回」之间唯一的异步让出点。
// 首铸、存量命中、reconcile 回落等既有路径见 openvikingCredentialRoute.wire.test.ts。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Request, Response, NextFunction } from 'express';
import { ApiError } from '../src/errors.js';
import { SQLiteDatabase } from '../src/database.js';
import type { OpenVikingCredential } from '../src/db/openvikingCredentials.js';
import {
  handleOpenVikingCredential,
  nextOvUserIdGeneration,
} from '../src/modules/openviking/credentialRoutes.js';

let db: SQLiteDatabase;

const jwtState = { valid: false, userId: 'u1' };

vi.mock('../src/modules/agent/routes.js', () => ({
  requestDeviceId: vi.fn((req: { header?: (n: string) => string | undefined }) =>
    req?.header?.('x-aliang-device-id'),
  ),
  requireAgentIdentity: vi.fn(async (req: { header?: (n: string) => string | undefined }, deviceId: string) => {
    if (!deviceId) throw new ApiError(400, 'device_id_required');
    if (!jwtState.valid) throw new ApiError(401, 'authentication_required');
    return { userId: jwtState.userId, deviceId };
  }),
}));

// getDatabase 返回真驱动(SQLiteDatabase 的公有方法面就是 Store 类型的来源)。
vi.mock('../src/store.js', () => ({
  getDatabase: () => db,
}));

const fetchMock = vi.fn();

// Admin API「铸 key」的成功响应(2026-11-20 实测契约:POST users → {status, result:{user_key}})。
function mintResponse(userKey: string) {
  const body = { status: 'ok', result: { account_id: 'aliang', user_id: 'x', user_key: userKey } };
  return {
    ok: true,
    status: 200,
    json: async () => body,
    text: async () => JSON.stringify(body),
  };
}

/** 每次铸 key 依次返回 keys 里的一把。 */
function stubMintKeys(...keys: string[]) {
  for (const key of keys) fetchMock.mockImplementationOnce(async () => mintResponse(key));
}

/** 取第 n 次(n 从 0 起)铸 key 请求体里的 user_id。 */
function mintedUserId(n: number): string {
  const [, init] = fetchMock.mock.calls[n] as [string, RequestInit];
  return (JSON.parse(String(init.body)) as { user_id: string }).user_id;
}

type JsonRes = { status: (c: number) => JsonRes; json: (b: unknown) => JsonRes; _code?: number; _json?: unknown };

function runHandler(deviceId: string) {
  let captured: unknown;
  const next = (e: unknown) => {
    captured = e;
  };
  const res = {
    status(code: number) {
      this._code = code;
      return this;
    },
    json(body: unknown) {
      this._json = body;
      return this;
    },
  } as unknown as Response;
  const req = {
    header: (n: string) => (n.toLowerCase() === 'x-aliang-device-id' ? deviceId : undefined),
  };
  const out = handleOpenVikingCredential(
    req as unknown as Request,
    res,
    next as unknown as NextFunction,
  );
  return (out as unknown as Promise<void>).then(() => ({
    json: (res as unknown as JsonRes)._json as Record<string, unknown> | undefined,
    err: captured as ApiError | undefined,
  }));
}

const row = (overrides: Partial<OpenVikingCredential> = {}): OpenVikingCredential => ({
  platformUserId: 'u1',
  ovUserId: 'u1-g2',
  accountId: 'aliang',
  apiKey: '',
  createdAt: '2026-11-21T00:00:00Z',
  ...overrides,
});

/**
 * 同账号另一台设备的 purge 在此期间落地:置待重铸的那条条件更新 + 换下一代 id
 * (与 purgeRoutes.ts 同一套做法)。并发用例在铸 key 的 await 点上调用它制造交错。
 */
function purgeNow() {
  const current = db.getOpenVikingCredential('u1');
  if (!current) throw new Error('no row to purge');
  db.markOpenVikingCredentialPendingRemint(
    'u1',
    current.ovUserId,
    nextOvUserIdGeneration(current.ovUserId),
  );
}

beforeEach(() => {
  db = new SQLiteDatabase(':memory:');
  jwtState.valid = false;
  jwtState.userId = 'u1';
  fetchMock.mockReset();
  vi.stubGlobal('fetch', fetchMock);
  vi.stubEnv('OPENVIKING_ROOT_KEY', 'root-test');
  vi.stubEnv('OPENVIKING_MCP_ENDPOINT', 'https://ov.example/mcp');
  vi.stubEnv('OPENVIKING_ACCOUNT', 'aliang');
});

afterEach(() => {
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
  db.close();
});

describe('POST /api/agent/openviking/credential:有行无 key(purge 后的待重铸行)', () => {
  it('对行上的 id 铸 key,一次条件 UPDATE 写回;不走无条件 upsert', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    const upsertSpy = vi.spyOn(db, 'upsertOpenVikingCredential');
    const remintSpy = vi.spyOn(db, 'remintOpenVikingCredential');
    stubMintKeys('sk-new');

    const { json, err } = await runHandler('dev-1');
    expect(err).toBeUndefined();
    expect(json).toEqual({
      status: 'ok',
      endpoint: 'https://ov.example/mcp',
      api_key: 'sk-new',
      user_id: 'u1-g2',
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(mintedUserId(0)).toBe('u1-g2');
    // WHERE 取本次读到的行上的 id,SET 带最终 id 与新 key
    expect(remintSpy).toHaveBeenCalledWith('u1', 'u1-g2', 'u1-g2', 'sk-new', 'aliang');
    expect(upsertSpy).not.toHaveBeenCalled();
    expect(db.getOpenVikingCredential('u1')).toEqual({
      platformUserId: 'u1',
      ovUserId: 'u1-g2',
      accountId: 'aliang',
      apiKey: 'sk-new',
      createdAt: '2026-11-21T00:00:00Z',
    });
  });

  it('存量 key 非空时照旧直接返回,不查占用、不打 Admin API', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row({ apiKey: 'sk-live' }));
    const { json } = await runHandler('dev-1');
    expect(json?.api_key).toBe('sk-live');
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe('占用检查(候选 id 是否被别的平台用户占用)', () => {
  it('本行不构成占用:只有本用户的行占着该 id → 不推进,对行上的 id 铸 key', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row()); // 本行:ov_user_id = u1-g2,key 为空
    stubMintKeys('sk-new');
    const { json } = await runHandler('dev-1');
    expect(json?.user_id).toBe('u1-g2');
    expect(mintedUserId(0)).toBe('u1-g2');
  });

  it('他人行必被查到:别的平台用户占着该 id → 内存里推进一代,一次 UPDATE 写回最终 id', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    db.upsertOpenVikingCredential(
      row({ platformUserId: 'someone-else', apiKey: 'sk-theirs' }),
    );
    const remintSpy = vi.spyOn(db, 'remintOpenVikingCredential');
    const markSpy = vi.spyOn(db, 'markOpenVikingCredentialPendingRemint');
    stubMintKeys('sk-new');

    const { json } = await runHandler('dev-1');
    expect(json?.user_id).toBe('u1-g3');
    expect(json?.api_key).toBe('sk-new');
    expect(mintedUserId(0)).toBe('u1-g3'); // 对推进后的 id 铸
    expect(fetchMock).toHaveBeenCalledTimes(1);
    // 推进与写回一步完成:WHERE 取行上的 id,SET 带最终 id;中途没有落库
    expect(remintSpy).toHaveBeenCalledTimes(1);
    expect(remintSpy).toHaveBeenCalledWith('u1', 'u1-g2', 'u1-g3', 'sk-new', 'aliang');
    expect(markSpy).not.toHaveBeenCalled();
    expect(db.getOpenVikingCredential('u1')).toMatchObject({ ovUserId: 'u1-g3', apiKey: 'sk-new' });
    // 别人的行原样不动
    expect(db.getOpenVikingCredential('someone-else')?.apiKey).toBe('sk-theirs');
  });

  it('本代起连续 5 代被占 → 用第 5 代(推进到上限,还没轮到回落)', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    // 行上的 id u1-g2 到 u1-g6 都被别人占着(5 代),第 5 代 u1-g7 空着
    for (const gen of [2, 3, 4, 5, 6]) {
      db.upsertOpenVikingCredential(
        row({ platformUserId: `x-${gen}`, ovUserId: `u1-g${gen}`, apiKey: 'sk-theirs' }),
      );
    }
    stubMintKeys('sk-new');
    const { json } = await runHandler('dev-1');
    expect(json?.user_id).toBe('u1-g7');
  });

  it('推进 5 代仍冲突(本代到第 5 代全被占)→ 回落带哈希后缀的 slug,仍只铸一次', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    for (const gen of [2, 3, 4, 5, 6, 7]) {
      db.upsertOpenVikingCredential(
        row({ platformUserId: `x-${gen}`, ovUserId: `u1-g${gen}`, apiKey: 'sk-theirs' }),
      );
    }
    stubMintKeys('sk-new');
    const { json, err } = await runHandler('dev-1');
    expect(err).toBeUndefined();
    // 回落值 = <行上的 id>-<本用户 id 的内容哈希 8 位>,不落在任何一个被占的代数上
    expect(json?.user_id).toMatch(/^u1-g2-[0-9a-f]{8}$/);
    expect(['u1-g2', 'u1-g3', 'u1-g4', 'u1-g5', 'u1-g6', 'u1-g7']).not.toContain(json?.user_id);
    expect(mintedUserId(0)).toBe(json?.user_id);
    expect(db.getOpenVikingCredential('u1')?.ovUserId).toBe(json?.user_id);
  });

  it('两段候选全被占用 → 409 openviking_user_id_exhausted;不铸 key、行不动', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    // 真库里凑不出「每一代都被占」,这里只把占用查询桩成恒占用,钉住上界与出口
    vi.spyOn(db, 'getOpenVikingCredentialByOvUserIdExcludingPlatformUser').mockResolvedValue(
      row({ platformUserId: 'someone-else', apiKey: 'sk-theirs' }),
    );
    const { json, err } = await runHandler('dev-1');
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(409);
    expect((err as ApiError).code).toBe('openviking_user_id_exhausted');
    expect(fetchMock).not.toHaveBeenCalled();
    expect(db.getOpenVikingCredential('u1')?.apiKey).toBe('');
  });
});

describe('条件写回影响 0 行(期间行被别人动过)', () => {
  it('期间被 purge 推进代数 → 丢弃本次铸的 key,重读行后对新一代 id 重铸', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    // 第 1 次铸 key 在途时,同账号另一台设备 purge:行被置为待重铸的下一代
    fetchMock.mockImplementationOnce(async () => {
      purgeNow(); // u1-g2 → u1-g3
      return mintResponse('sk-orphan');
    });
    stubMintKeys('sk-final');

    const { json, err } = await runHandler('dev-1');
    expect(err).toBeUndefined();
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(mintedUserId(0)).toBe('u1-g2');
    expect(mintedUserId(1)).toBe('u1-g3');
    expect(json).toMatchObject({ api_key: 'sk-final', user_id: 'u1-g3' });
    expect(db.getOpenVikingCredential('u1')).toMatchObject({
      ovUserId: 'u1-g3',
      apiKey: 'sk-final',
    });
  });

  it('写回持续 0 行:重走至多 3 次,第 4 轮仍 0 行 → 409 openviking_credential_remint_conflict', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    // 每次铸 key 在途时都被 purge 推进一代:行上的 key 始终为空,永远写不上
    fetchMock.mockImplementation(async () => {
      purgeNow();
      return mintResponse('sk-orphan');
    });

    const { json, err } = await runHandler('dev-1');
    expect(json).toBeUndefined();
    expect((err as ApiError).status).toBe(409);
    expect((err as ApiError).code).toBe('openviking_credential_remint_conflict');
    expect(fetchMock).toHaveBeenCalledTimes(4); // 首次 + 3 次重走
    // 4 轮各被推进一代:u1-g2 → g3 → g4 → g5 → g6,key 始终没写上
    expect(db.getOpenVikingCredential('u1')).toMatchObject({ ovUserId: 'u1-g6', apiKey: '' });
  });
});

describe('并发', () => {
  it('同账号两台设备同时请求 → 只铸一次,后到者拿到先到者写回的 key', async () => {
    jwtState.valid = true;
    db.upsertOpenVikingCredential(row());
    const remintSpy = vi.spyOn(db, 'remintOpenVikingCredential');
    // 铸 key 让出一个宏任务:两台设备都停在「已读待重铸行、等同一次铸 key」上
    fetchMock.mockImplementation(async () => {
      await new Promise(resolve => setTimeout(resolve, 5));
      return mintResponse('sk-shared');
    });

    const [first, second] = await Promise.all([runHandler('dev-1'), runHandler('dev-2')]);
    expect(first.err).toBeUndefined();
    expect(second.err).toBeUndefined();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(first.json?.api_key).toBe('sk-shared');
    expect(second.json?.api_key).toBe('sk-shared');
    // 两台都尝试写回:先到者 1 行,后到者 0 行 → 丢弃 → 重读拿到先到者写回的 key
    expect(remintSpy).toHaveBeenCalledTimes(2);
    expect(db.getOpenVikingCredential('u1')?.apiKey).toBe('sk-shared');
  });
});
```

- [ ] **Step 4: 跑一遍确认失败。**

  ```bash
  npx vitest run server/test/openvikingCredentialRemint.wire.test.ts
  ```

  预期:`Test Files  1 failed (1)`、`Tests  8 failed | 2 passed (10)`。通过的两例不依赖新行为(存量 key 非空直接返回;本行不构成占用时现状也恰好对行上的 id 铸 key)。失败的 8 例的典型消息:`expected "remintOpenVikingCredential" to be called with arguments: [ 'u1', 'u1-g2', 'u1-g2', …(2) ]`(现状不调条件写回)、`expected 'u1-g2' to be 'u1-g3'`(现状不查占用)、`expected 'u1-g2' to match /^u1-g2-[0-9a-f]{8}$/`(现状不回落)、`expected undefined to be 409`(现状没有 409 出口)、`expected "vi.fn()" to be called 2 times, but got 1 times`(现状丢不了「竞争」——直接 upsert 成功)、`expected "remintOpenVikingCredential" to be called 2 times, but got 0 times`。

- [ ] **Step 5: 改 credential 路由。** `server/src/modules/openviking/credentialRoutes.ts` 做 5 处改动,全部是「插入或整段替换」,中间的 `ovUserSlugBase` / `ovUserSlug` / `nextOvUserIdGeneration` / `ovAdminFetch` / `ovRootKey` / `ovAccount` / `mintOvUserKey` / `lookupOvUserKey` / `mintDeduped` 都不动。

  **5a. 头注释。** 文件头注释的最后一段(HEAD L10-11:`// slug 防碰撞:…` 两行)之后、`import type { Request, … }` 之前,追加「删除后重铸」一段。改完后从 `// slug 防碰撞` 到最后一个 import 是:

<!-- part: server/src/modules/openviking/credentialRoutes.ts -->
```ts
// slug 防碰撞:slug 命中存量行但 platform_user_id 不同 → 追加内容短哈希后缀,
// 杜绝跨用户共享 key。失败路径全量 logger(服务端可观测)。
//
// 删除后重铸(批次 1 spec §5.8):purge 把凭据行置为「待重铸」(api_key 空、
// ov_user_id 换新一代)之后,本端点对这一行重铸新 key。与首铸的两点不同:
//   · 铸之前逐个候选查占用(谓词:ov_user_id = 候选 且 platform_user_id ≠ 本用户),
//     被别的平台用户占用就在内存里把候选 id 推进一代;
//   · 写回是一次带条件的 UPDATE(WHERE 取本次读到的行上的 id 与空 key),不是
//     无条件 upsert——后者会把并发 purge 刚推进的代数写回去。影响 0 行即丢弃
//     本次铸的 key、重走主流程,至多 3 次,超出 409。
import type { Request, Response, NextFunction } from 'express';
import { ApiError } from '../../errors.js';
import type { OpenVikingCredential } from '../../db/openvikingCredentials.js';
import { getDatabase, type Store } from '../../store.js';
import { logger } from '../../shared/logging.js';
import { requireAgentIdentity, requestDeviceId } from '../agent/routes.js';
```

  **5b. 常量。** 把「并发首铸去重」那两行(HEAD L22-23)替换为下面六行(前两行原样保留,后接两个新常量):

<!-- part: server/src/modules/openviking/credentialRoutes.ts -->
```ts
// 并发首铸去重:同平台用户的首铸 promise 复用(进程内;单实例部署下足够)。
const mintInFlight = new Map<string, Promise<string>>();
// 占用推进上限:候选 id 被别的平台用户占用时,最多推进这么多代再回落(见
// resolveUnoccupiedOvUserId)。
const OV_ID_ADVANCE_LIMIT = 5;
// 条件写回影响 0 行时的重走上限:主流程最多走 1 + 3 轮,第 4 轮仍写不上即 409。
// 持续 0 行说明有并发方在与本请求对抗性地改同一行,无限重走只会白铸 key。
const REMINT_MAX_RETRIES = 3;
```

  **5c. 三个助手函数。** 在 `mintDeduped`(HEAD L143-149)的闭合 `}` 之后、`export async function handleOpenVikingCredential` 之前插入(与 `mintDeduped` 的闭合 `}` 之间空一行;它与 handler 之间原有的空行保持不变):

<!-- part: server/src/modules/openviking/credentialRoutes.ts -->
```ts
// 占用检查:ov_user_id = 候选 且 platform_user_id ≠ 本用户。待重铸行的候选 id 就是
// 本行的 id,用不排除本用户的查询会把自己当成占用。
async function ovUserIdOccupiedByOther(
  db: Store,
  ovUserId: string,
  platformUserId: string,
): Promise<boolean> {
  return Boolean(
    await db.getOpenVikingCredentialByOvUserIdExcludingPlatformUser(ovUserId, platformUserId),
  );
}

/**
 * 从待重铸行上的 id 出发,找一个没被别的平台用户占用的 OV user id。
 * 每一段候选 = 起点 + 最多 OV_ID_ADVANCE_LIMIT 代;第一段全被占 → 回落到带本用户
 * 内容哈希后缀的 slug(与首铸碰撞防护同形)再走一段。推进只发生在内存里,
 * 查到无人占用为止,才拿最终 id 去铸 key。
 */
async function resolveUnoccupiedOvUserId(
  db: Store,
  start: string,
  platformUserId: string,
): Promise<string> {
  const fallback = ovUserSlug(`${start}-${ovUserSlugSuffix(platformUserId)}`);
  for (const first of [start, fallback]) {
    let candidate = first;
    for (let advanced = 0; advanced <= OV_ID_ADVANCE_LIMIT; advanced += 1) {
      if (!(await ovUserIdOccupiedByOther(db, candidate, platformUserId))) return candidate;
      candidate = nextOvUserIdGeneration(candidate);
    }
  }
  // 两段候选全被占:只在别的平台用户恰好占满每一代时发生(数据异常)。与其铸出
  // 一个可能与别家撞车的 key,不如报冲突,设备稍后重试。
  logger.warn(
    `openviking-credential: no unoccupied user id start=${start} me=${platformUserId}`,
  );
  throw new ApiError(409, 'openviking_user_id_exhausted');
}

/**
 * 一轮「查占用 → 铸 key → 条件写回」。返回 undefined = 写回影响 0 行:期间行被
 * 别人动过(另一台设备 purge 推进了代数,或同账号另一台设备并发请求、先到者已
 * 写回),本次铸的 key 丢弃,由调用方重读该行重走主流程。
 */
async function remintPendingRow(
  db: Store,
  existing: OpenVikingCredential,
  platformUserId: string,
): Promise<{ ovUserId: string; apiKey: string } | undefined> {
  const ovUserId = await resolveUnoccupiedOvUserId(db, existing.ovUserId, platformUserId);
  const apiKey = await mintDeduped(ovUserId);
  const changed = await db.remintOpenVikingCredential(
    platformUserId,
    existing.ovUserId,
    ovUserId,
    apiKey,
    ovAccount(),
  );
  return changed > 0 ? { ovUserId, apiKey } : undefined;
}
```

  **5d. handler。** 把 `handleOpenVikingCredential`(HEAD L151-193,整个函数到文件末尾的 `}`)**整段替换**为:

<!-- part: server/src/modules/openviking/credentialRoutes.ts -->
```ts
export async function handleOpenVikingCredential(
  req: Request,
  res: Response,
  next: NextFunction,
): Promise<void> {
  try {
    const deviceId = requestDeviceId(req);
    const identity = await requireAgentIdentity(req, deviceId);
    const db = getDatabase();
    if (!db) throw new ApiError(503, 'database_unavailable');
    // 主流程最多走 1 + REMINT_MAX_RETRIES 轮,每轮都从重读该行开始。
    for (let round = 0; ; round += 1) {
      const existing = await db.getOpenVikingCredential(identity.userId);
      let ovUserId = existing?.ovUserId ?? ovUserSlug(identity.userId);
      let apiKey = existing?.apiKey ?? '';
      if (!apiKey) {
        if (!existing) {
          // 首铸的碰撞防护:slug 被其它平台用户占用(多对一形态如 'a.b'/'a-b')→
          // 换防碰撞后缀重算,绝不复用他人 key。
          const occupant = await db.getOpenVikingCredentialByOvUserId(ovUserId);
          if (occupant && occupant.platformUserId !== identity.userId) {
            logger.warn(
              `openviking-credential: slug collision ov=${ovUserId} occupant=${occupant.platformUserId} me=${identity.userId}`,
            );
            ovUserId = ovUserSlug(`${ovUserSlugBase(identity.userId)}-${ovUserSlugSuffix(identity.userId)}`);
          }
          apiKey = await mintDeduped(ovUserId);
          await db.upsertOpenVikingCredential({
            platformUserId: identity.userId,
            ovUserId,
            accountId: ovAccount(),
            apiKey,
            createdAt: new Date().toISOString(),
          });
        } else {
          // 有行但 key 为空 = purge 之后置下的待重铸行。
          const reminted = await remintPendingRow(db, existing, identity.userId);
          if (!reminted) {
            logger.warn(
              `openviking-credential: remint write-back lost the race ov=${existing.ovUserId} me=${identity.userId} round=${round}`,
            );
            if (round >= REMINT_MAX_RETRIES) {
              throw new ApiError(409, 'openviking_credential_remint_conflict');
            }
            continue;
          }
          ovUserId = reminted.ovUserId;
          apiKey = reminted.apiKey;
        }
      }
      const endpoint = process.env.OPENVIKING_MCP_ENDPOINT || DEFAULT_OV_MCP_ENDPOINT;
      res.json({ status: 'ok', endpoint, api_key: apiKey, user_id: ovUserId });
      return;
    }
  } catch (error) {
    // 失败路径全量日志(spec 审计批:服务端可观测,不再只靠客户端状态码反推)
    logger.warn(`openviking-credential: request failed err=${String(error)}`);
    next(error);
  }
}
```

  **5e. 自检改动面。** `git diff --stat` 应只有本任务列的三个文件;`git diff server/src/modules/openviking/credentialRoutes.ts` 里首铸分支的语句应与改前逐字相同,只是多了一层 `if (!existing) { … } else { … }` 的嵌套;原注释里「有行无 key(异常态)沿用该行 ov_user_id 走 reconcile 取回」一句已随替换消失(它描述的正是被改掉的旧行为)。

  实现要点(逐条对应测试):
  - `resolveUnoccupiedOvUserId`:候选序列的构造是纯函数,查库只发生在循环里。「最多 5 次」按「本代 + 最多推进 5 代」实现(每段 6 个候选;§4 待确认第 4 条)。回落值 = `ovUserSlug('<行上的 id>-<本用户 id 的哈希 8 位>')`,与首铸碰撞防护同一个现成形态(§4 待确认第 5 条);回落段同样逐个查,两段全被占 → 409 `openviking_user_id_exhausted`,不铸 key(§4 待确认第 3 条)。
  - `remintPendingRow`:WHERE 的期望值取 `existing.ovUserId`(**本次读到的行上的 id**,不是内存里推进过的候选),SET 带 `ovUserId`(最终 id)——第三轮定向核查抓过的坑:WHERE 取了铸 key 时的 id 就永远匹配不到行,会无限重走。`account_id` 同步为本次铸造账户(§4 待确认第 1 条)。
  - handler 的循环:`round` 从 0 起;写回 0 行且 `round >= 3` 才 409——即首次 + 3 次重走。重走**从重读该行开始**,所以「已有 key 就原样返回;仍为空就对行上的 id 重铸」自动成立。丢弃的 key 不回收:上游会留下一个没有设备在用的空身份,无害。
  - `mintDeduped` 的去重键是候选 id,所以同账号两台设备并发请求只会铸一次。

- [ ] **Step 6: 两个测试文件一起跑,确认全绿;再过类型检查。**

  ```bash
  npx vitest run server/test/openvikingCredentialRoute.wire.test.ts server/test/openvikingCredentialRemint.wire.test.ts
  npx tsc -p server/tsconfig.json; echo "exit=$?"
  ```

  预期:`Test Files  2 passed (2)`、`Tests  18 passed (18)`(8 + 10);tsc 无输出、`exit=0`。并发两例依赖 fetch 桩里的 5ms 让出,不是靠时序碰运气;写这份计划时连跑 15 遍零抖动,若偶发失败先确认 fetch 桩里保留了 `await new Promise(resolve => setTimeout(resolve, 5))`。

- [ ] **Step 7: 提交检查点。** 本任务涉及的文件:
  - `server/src/modules/openviking/credentialRoutes.ts`
  - `server/test/openvikingCredentialRoute.wire.test.ts`
  - `server/test/openvikingCredentialRemint.wire.test.ts`

  拟用提交信息:
**等站长明示后再提交;未获明示则停下,不要执行下面的命令。**

```bash
git add -- server/src/modules/openviking/credentialRoutes.ts server/test/openvikingCredentialRoute.wire.test.ts server/test/openvikingCredentialRemint.wire.test.ts
git commit -m "$(cat <<'EOF'
修复:OpenViking credential 对待重铸行重铸新 key——占用检查、条件写回、至多 3 次重走

有行但 key 为空(purge 之后)不再走无条件 upsert:铸 key 之前按「ov_user_id =
候选 且 platform_user_id ≠ 本用户」逐个候选查占用,被占则在内存里推进一代
(最多 5 代,仍冲突回落带哈希后缀的 slug);写回是一次带条件的 UPDATE
(WHERE 取本次读到的行上的 id 与空 key,SET 带最终 id 与新 key)。影响 0 行
说明期间行被别人动过,丢弃本次铸的 key 重走主流程,至多 3 次,超出
409 openviking_credential_remint_conflict。

测试:新增 openvikingCredentialRemint.wire.test.ts(真 SQLite 驱动跑路由,
10 例,含「期间被 purge 推进代数」与「两台设备同时请求只铸一次」);
openvikingCredentialRoute.wire.test.ts 的 mock 补新方法并 +1 例。

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Co-Authored-By: Claude Code <noreply@anthropic.com>
EOF
)"
```

**等站长明示后再提交;未获明示则停在已验证状态并汇报。**

## 4. 给站长的待确认事项

下面每条都是 spec 没写明、或与代码事实有出入的地方。**计划没有自行发明——每条都写明了计划默认怎么落、站长否决时改哪里。** 未经站长答复时执行者按「计划的默认处理」实施,并在汇报里逐条带出。

1. **条件写回的 SET 是否同时刷新 `account_id`(与既有行为有关,建议保留)。**
   - 事实:spec §5.8 的写回只列了 `SET ov_user_id = <最终 id>, api_key = <新 key>`。但既有实现在同一条路径(有行无 key)用的是 `upsertOpenVikingCredential`,它的 `ON CONFLICT … DO UPDATE` 会**刷新 `account_id`**;而 purge 用 `existing.accountId || ovAccount()` 决定去哪个账户删身份。
   - 按 spec 字面实现的后果:凭据行不会记下「这次重铸铸在了哪个账户」。`OPENVIKING_ACCOUNT` 从 A 切到 B 之后,行上仍是 A;purge 把行置为待重铸,设备重铸出的 key 其实在 B,但行上还是 A——下一次 purge 仍去 A 删,404 被当成「已不存在」,于是报成功。**B 里的身份永远删不到,却每次都报成功。**(既有的 upsert 因为会刷新 `account_id`,没有这个问题。)
   - 计划的默认处理:`REMINT_SQL` 的 SET 多一列 `account_id = ?`,值为本次铸造所用账户(`remintOpenVikingCredential` 的末参 `accountId`,路由传 `ovAccount()`)。
   - 否决时:删掉 `REMINT_SQL` 里的 `, account_id = ?` 与 `remint` 两个驱动方法的 `accountId` 形参/实参,再同步删掉 Task 1 两个测试文件与 Task 4 两个测试文件里对 `remint*` 的入参断言中的 `'aliang'`(以及 pg 测试里的 SQL 字符串断言)。

2. **purge 条件更新影响 0 行之后,spec 只定义了两种分支;代码需要完备。**
   - spec:「已是待重铸 → 幂等成功;期间已被重铸 → 409」。
   - 代码事实:全仓没有任何路径会删除 `openviking_credentials` 的行(连 admin 删用户也不清,spec §11 已列为后续),所以「重读时行已不在」今天到不了。
   - 计划的默认处理(`markPendingRemint`):重读的行 **(a)** 已不在 → 200 幂等成功(Admin DELETE 已被接受、云端身份已删,没有可标记的行,设备下次走首铸);**(b)** key 非空且 id 已换代 → 409 `openviking_purge_reminted`;**(c)** 行上的 id 仍是旧值(更新没落上)→ 500 `openviking_purge_mark_failed`(与 §7「标记失败不按成功返回」一致)。(a) 与 (c) 各有一条用例。
   - 否决 (a) 时:把 `!current ||` 从幂等分支里去掉,让它落到最后的 500,并删掉用例「条件更新落 0 行后行已不在 …」。

3. **「每个候选(含回落值)都查到无人占用为止」没有上界。**
   - 代码不能是无界循环。计划的默认处理:两段候选——第一段 = 行上的 id + 最多 5 代(6 个),第二段 = 回落 slug + 最多 5 代(6 个);两段全被占 → 409 `openviking_user_id_exhausted`,不铸 key、不动行。真实数据里要别的平台用户恰好占满每一代才会触发。
   - 否决时:改 `resolveUnoccupiedOvUserId` 的出口(换成别的状态码,或在第二段之后继续推进),同步改用例「两段候选全被占用 …」。

4. **「最多试 5 次」的计数口径。**
   - 计划按「最多**推进** 5 代」理解:候选 = 本代 + 第 1…5 代,共查 6 个;第 5 代空着就用第 5 代,第 5 代也被占才回落。
   - 若站长的意思是「共查 5 个候选」:把 `resolveUnoccupiedOvUserId` 内层循环的 `advanced <= OV_ID_ADVANCE_LIMIT` 改成 `advanced < OV_ID_ADVANCE_LIMIT`,并把用例「本代起连续 5 代被占 → 用第 5 代」的夹具改成只占 `u1-g2`…`u1-g5`、期望 `u1-g6`(「推进 5 代仍冲突」用例的夹具改成占 `u1-g2`…`u1-g6`)。

5. **回落用的「带哈希后缀的 slug」具体是什么形态。**
   - spec 未定。计划的默认处理:沿用首铸碰撞防护的现成形态——`ovUserSlug('<行上的 id>-<本用户 id 的 FNV-1a 哈希 8 位>')`,例如行上的 id 是 `u1-g7`、本用户是 `u1` 时回落值为 `u1-g7-<hash8>`。确定性、带本用户的内容哈希,不会与被占的各代撞车。

6. **新增的错误码命名,以及 409 的 `detail` 文案。**
   - spec 只说「明确错误码」「提示重试」。计划取的名字:`openviking_purge_reminted`(409)、`openviking_purge_mark_failed`(500)、`openviking_credential_remint_conflict`(409)、`openviking_user_id_exhausted`(409)。
   - purge 的 409 带了 `detail`(ApiError 第三个参数,进响应 body):「云端记忆在删除期间已重新建立,请再点一次「删除云端记忆」」。理由:agent 侧(Go,`openvikingPurgeCall`,在未合并的 `feat/data-privacy-disclosure` 分支上)把非 200 的 body 原文透传给前端,这句就是用户能看到的重试提示。仓里此前没有带中文 `detail` 的先例,如不想要,删掉 `new ApiError(409, 'openviking_purge_reminted', …)` 的第三个实参即可(测试只断言 `status` 与 `code`)。
   - **alianggate 侧需要对齐的契约变化**(不在本计划实施,供另一份计划取用):
     - `POST /api/agent/openviking/purge`:200 的 body 不变(`{status:'ok', purged:true}`);新增两种非 200——409 `openviking_purge_reminted`(重试即可,重试会删掉新身份)、500 `openviking_purge_mark_failed`(重试安全,Admin DELETE 幂等);既有 502 / 503 不变。
     - `POST /api/agent/openviking/credential`:200 的结构不变,`user_id` 现在可能是 `<基形>-g<N>` 形态;新增非 200——409 `openviking_credential_remint_conflict` / `openviking_user_id_exhausted`(对设备而言等同于「本次接线失败」,自愈循环按退避重试即可,无需专门处理)。

7. **请求路径上的 pg 读改走 strict(spec 未提,但不改的话 spec 的分支在生产上不成立)。**
   - 代码事实:生产 Deployment 是 `PERSISTENCE_DRIVER=postgres`;pg 驱动的 `exec` / `run` / `one` 会自吞异常并降级(`exec` 吞、`run` 返回 0、`one` 返回 `undefined`,`postgresDatabase.ts` HEAD L1464-1521)。若条件更新与占用查询走这些原语,存储层故障会被路由读成「影响 0 行」或「无人占用」,§7 的「标记失败 → 500」失效,还可能对别人的 id 铸 key。
   - 计划的默认处理:三条新方法在 pg 侧绑定 `execStrict` / `oneStrict`(先例:`db/verificationChallenges.ts`);另外把既有的 `getOpenVikingCredential` 从 `one` 改成 `oneStrict`——它的调用方只有 purge 与 credential 两条路由,都在请求路径上按「有没有行、key 是否为空」分支,读失败若降级成 `undefined`,purge 会不删任何东西就回「已删除」。
   - 副作用(如实声明):credential 路由在 DB 读故障时,行为从「当作没有存量行、去首铸再 upsert(写也可能被吞)」变成「500,设备稍后重试」。
   - 否决时:把 `postgresDatabase.ts` 里 `getOpenVikingCredential` 的绑定改回 `this.one.bind(this)`,并删掉 pg 测试 `getOpenVikingCredential(Postgres,请求路径读)` 下的两例。

8. **新一代 id 超长截断可能落在连字符上。**
   - 按 spec 字面做纯截断:基形第 61 位若是 `-`,结果会是 `…--g2`(仍在 `[a-z0-9_-]` 字符集内)。只影响长度在 62 以上的 id。
   - 如需与 `ovUserSlugBase` 的「去尾杠」口径一致:在 `nextOvUserIdGeneration` 截断分支的 `base.slice(…)` 之后加 `.replace(/-+$/, '')`,并补一条用例。

9. **首铸路径(无存量行)的占用检查保持原样,不在本批改。**
   - spec §5.8 的占用检查只针对「有行但 key 为空」这条路径;首铸路径的 `getOpenVikingCredentialByOvUserId` + `occupant.platformUserId !== identity.userId` 逻辑等价,未动。
   - 顺带指出一个既有隐患(不是本批引入):`getOpenVikingCredentialByOvUserId` 在 pg 侧是自吞读,读失败会变成「无人占用」;若此时 slug 在上游已被别的平台用户占用,铸 key 失败后的 reconcile 回落会把那个用户的 key 取回来。想一并收口的话,把首铸分支的两行占用判断换成 `if (await ovUserIdOccupiedByOther(db, ovUserId, identity.userId)) { … }` 即可(新助手已在同一文件);本计划默认不做。

## 5. 全量回归

四个任务的提交检查点都过了之后,在 worktree 根目录(`/Users/mac/MyProgram/AiProgram/vibe_on_phone/AliangPhoneServer/.worktrees/openviking-remint`)依次执行:

```bash
npm run typecheck
```

预期:只打印 npm 脚本头,三段 tsc(`server` / `web` / `terminal-web`)均无报错,退出码 0(约 8 秒)。本计划只改 `server/`,后两段是顺带确认。

```bash
npm test
```

预期:`Test Files  439 passed | 5 skipped (444)`、`Tests  3925 passed | 24 skipped (3949)`(约 25 秒)。对照基线 `441` 文件 / `3903` 例:多出的 3 个文件与 46 例 = Task 1 的 11 + 9、Task 2 的 5、Task 3 的 10、Task 4 的 11。5 个 skipped 文件 / 24 例是需要真 Postgres / 真设备的既有门控用例,不是失败。

已知偶发(与本计划改动无关):`server/test/transfer/service.test.ts` 的「uploader_busy 指数退避:连续 busy 两次 → attempt 2 且 next_attempt_at 严格递增」是时钟精度 flake(断言 60000 实得 60001;在干净 HEAD a0abcf5 上单独循环约 1/12 概率出现)。全量跑出 `438 passed | 1 failed | 5 skipped` 且红的是这一例时,单独重跑该文件(`npx vitest run server/test/transfer/service.test.ts`);仍红再停下汇报,不要当成本计划引入的回归。

```bash
npm run build
npm run contract:agent
```

预期:前者三段 tsc + `vite build` 成功(末尾 `✓ built in …`,退出码 0;这是镜像构建用的同一条命令);后者输出 `Agent contract verified (38 samples).`。

```bash
git status --short
git diff --stat main...HEAD
```

预期:`git status --short` 为空(没有漏提交的文件,也没有多出来的文件);`git diff --stat main...HEAD` 恰好列出 §1 的 11 个文件(5 个生产文件 + 6 个测试文件),不含 `store.ts`。

仓内没有 lint 脚本(`package.json` 无 `lint`),格式以既有文件风格为准(单引号、2 空格缩进、行尾逗号)。

**合入 main 需站长确认**:以上全绿之后不要自行 `git merge` / `git push`。汇报「4 个任务已验证 + 全量回归绿 + 等待合入指示」。站长明示后再做合入,合入后清理 worktree(`git worktree remove .worktrees/openviking-remint` 与删除分支 `feat/openviking-purge-remint`)同样等站长确认。

## 6. 装机验收(手工,不在本计划内自动执行)

### 6.1 部署前置与顺序(手工)

- **顺序铁律(spec §5.8、§9):PhoneServer 必须先于 agent 版本部署。** 当前线上(v1.0.117 及以前)的 purge 路由就是「删身份但不置待重铸」的那版。顺序被违反时(新 agent + 旧 PhoneServer 的窗口里点过删除的账号,key 会一直 401)不是不可恢复:PhoneServer 升级之后**再点一次「删除云端记忆」**即可——本计划的路由把 Admin DELETE 的 404 也视为成功并置为待重铸(Task 3 用例「DELETE 404 → …」钉的就是这条恢复路径),下一次自愈拿到新 key。
- **环境前置**:需要 `OPENVIKING_ROOT_KEY`(缺了 purge 与 credential 铸 key 都返回 503 `openviking_root_key_unconfigured`;这是环境前置里唯一会 503 的项);`OPENVIKING_ADMIN_BASE` 有缺省值(`http://openviking.nursor.svc:1933`)。`deploy/k8s/deployment.yaml` 已带齐:`OPENVIKING_ROOT_KEY` 走 secret `openviking-root-key`,另三项(`OPENVIKING_ADMIN_BASE` / `OPENVIKING_ACCOUNT` / `OPENVIKING_MCP_ENDPOINT`)显式配置(L55-65)。部署前只读核对线上 Deployment 这四项 env 仍在(该文件头注释记过 env 被面板重置的事故)。
- **本批不迁移表、不新增列**:`api_key` 列是 `TEXT NOT NULL`,写空串不需要迁移。
- **发布动作**(均需站长确认或由站长执行):合入 `main` → 打 tag(仓内最新 `v1.0.117`,下一个按惯例 `v1.0.118`)并推 GitLab → 出镜像(据既往发布记录:本机 `docker buildx --platform linux/amd64` 构建后推 `register.liang.home`,镜像名形如 `aliang-<yyyymmdd>-<slug>-<短 sha>`)→ 把 `nursor/aliang-phone-agent-server` 切到新镜像 → 确认 rollout 完成 → 按仓惯例补一笔「运维:deployment.yaml 镜像锚点同步到 …」。**发布说明必须写明顺序:PhoneServer 须先于携带批次 1 spec §5.8 改动的 agent 版本出包部署**(当前线上的 purge 路由就是会打死账号的那版)。
- **部署后冒烟(只读、无副作用)**:`GET /health` 返回 200;pod 内执行 `node -e "console.log(!!process.env.OPENVIKING_ROOT_KEY)"` 输出 `true`(只看有无,不打印值)。真正的功能验证靠下面验收清单的第 6 步。
- **可选的查库观察点**(非 spec 原文;只读,且只把 `api_key` 当布尔看):验收第 6 步做完后 `SELECT platform_user_id, ov_user_id, account_id, (api_key = '') AS pending FROM openviking_credentials WHERE platform_user_id = '<站长 id>'` → 期望 `ov_user_id` 已是 `<原 id>-g2` 形态且 `pending` 为假(重铸完成);purge 之后、下一次接线之前短暂为真。

### 6.2 spec §8 装机验收清单(原样搬录)

> **装机验收**(站长 Mac,整包,时机由站长定;PhoneServer 先行部署)
>
> 1. 卡片由「未探测 / 未注册」变为绿「已接线」,日志有一条状态翻转的 Info。
> 2. 在仪表盘用 aliangcode 跑一轮对话 → 卡片「已沉淀 1 次」,服务端对应用户新增一条 mcp-store 会话。
> 3. 卡片切「关闭」保存 → 注册表条目与 `~/.claude.json` 条目消失(无需重启);切回「托管」→ 恢复。
> 4. 「记忆」卡选「关闭」→ OpenViking 卡随即显示「已暂停」;再跑一轮 → `capture_ok` 不增、服务端无新会话;选回「开启」→ 恢复。
> 5. 只让 OpenViking 入口不可达(例如临时把 `openviking.aliang.xin` 解析到黑洞地址;LLM 通道保持可用)→ 期间一轮对话 `capture_failed` 加一、卡片显示原因;恢复后下一轮重新受理。
> 6. 「删除云端记忆」→ 服务端原用户身份进入删除;随后再跑一轮对话 → capture 以新身份重新受理(`capture_ok` 加一),服务端出现新一代用户 id;**同账号另一台已升级到本版的设备**在其下一次 capture 后自动恢复。

说明:这份清单验收的是整批(G1–G6),第 1–5 步依赖 alianggate 侧那份计划;**第 6 步是 PhoneServer 这部分的验收点**——「服务端出现新一代用户 id」即本计划的 purge 置待重铸 + credential 重铸在真机上的表现。
