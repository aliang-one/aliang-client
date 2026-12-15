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
