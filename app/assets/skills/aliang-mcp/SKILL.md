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
- 两道前置闸与注册表无关:只读 run(含 fork 会话的执行 run)不注入任何 MCP 工具;仪表盘的「MCP 全局开关」(`customer.agentcore.mcp_enabled`)显式关闭时 AliangCode 一个 server 都不连。用户问「为什么看不到 `mcp__` 工具」时先排除这两样。
- 卸载用 `DELETE http://127.0.0.1:56433/api/agent/mcp/servers/<name>`(同一路径)。

## 7. 红线

- 不要直接改 `~/.aliang/mcp.json`:会绕过校验、codex 同步与进程内锁——并发下丢更新,坏文件会让全部条目静默失效。
- 不把读接口的整份响应读进对话(里面有其它服务器的密钥)。
- 不替用户编造 token,不注册来源未经用户确认的服务器。

## 8. 仪表盘入口

设置 → Agent → 「用户态 agent」子 tab → 「MCP 服务器」卡。该卡的文案写「保存后对所有内核即时生效」,与实现不符(claude full 档看不到注册表条目)——向用户说明时以第 6 节为准。
