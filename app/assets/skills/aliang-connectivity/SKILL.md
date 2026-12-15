---
name: aliang-connectivity
description: 本 agent 的设备间能力(Aliang Agent,用户也称 aliangcode)：组网、设备互访、SSH 入口、文件传输、远程协助与手机端各自怎么配置、受哪些开关与门禁约束。用户问到跨设备执行、传输文件、远程协助或组网时先读本文。
---
<!-- managed-by: aliang-agent-docs -->

# aliang-connectivity:设备间能力地图

> 本文档由 Aliang Agent 随版本安装,手工修改会在下次启动被覆盖。
> 代码锚点:`app/http/services/agent_peer_tools.go`(peer 工具门面与各工具门禁)、`app/http/services/agent_peer_mcp.go`(aliang-peer 托管注册)、`app/http/services/agent_remote_assist.go`(远程协助状态机)、`processor/config/types.go`(`PeerMCPConfig`、`MeshConfig`、`SSHIngressConfig`)、`cmd/mcp.go`(`aliang mcp` stdio 面)。
> 组网故障的取证流程不在本文:读同级的 `mesh-runbook` 技能(与本技能同目录安装,claude 面在 `~/.claude/skills/mesh-runbook/SKILL.md`,codex 面经 AGENTS.md 托管块索引)。

## 1. 全景

| 能力 | 一句话 | 开关 / 门禁 |
|---|---|---|
| 设备互访 | 同账号设备之间执行命令、读写设备备注、查设备信息 | `customer.peer_mcp` + 设备级门禁 + 按设备授权 |
| 文件传输 | 设备之间推送或拉取文件 | 设备级门禁 + 按设备授权(推送默认拒绝) |
| 组网(mesh) | 节点间经 LAN / UDP 打洞 / 中继互联 | `customer.mesh` |
| SSH 入口 | 以 SSH 进入本机的统一入口(56432) | `customer.ssh_ingress`,默认关 |
| 远程协助 | 本机用户向平台方发起协助,对方远程观看或操作终端 | 协助总开关 |
| 手机端 | 手机经服务端远程驱动本机的 AI 会话 | 服务端下发;随 Agent 模式总开关(Agent 关闭即断开远程通道),无手机专用开关 |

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

调用前先用 `peer.device_list` 拿 `device_id`——工具只认 `device_id`,不认设备名。peer 调用是串行的:同一时刻只允许一条 peer 命令在飞,并发调用会被 `rate_limited` 拒绝,务必一条接一条。目标设备的门禁关着时工具会带回明确的拒绝原因:如实转述,不要绕路。

**开关与门禁**(三层,不要笼统说成「一个开关」):

1. peer MCP 总开关 `customer.peer_mcp.enable`(默认开),下设三个子键 `agentcore_enabled`、`claude_enabled`、`codex_enabled`(不填 = 跟随总开关)。仪表盘位置:设置 → Agent → 设备互访。保存即生效(apply 携带配置段)。现值可查:`GET http://127.0.0.1:56433/api/agent/peer/mcp`。
2. 设备级门禁(真值在服务端的设备注册表,本机生效、换设备不同步):「跨设备执行」与「文件传输」,2026-11-26 起默认开启;重新配对(换绑)后回落为关闭。读写接口:`GET http://127.0.0.1:56433/api/agent/peer/gates`、`POST http://127.0.0.1:56433/api/agent/peer/gates`。
3. 按设备授权(逐台设备授权 exec / fetch / transfer):`GET http://127.0.0.1:56433/api/agent/peer/grants`、`PUT http://127.0.0.1:56433/api/agent/peer/grants`、`DELETE http://127.0.0.1:56433/api/agent/peer/grants`。未单独授权的设备跟随上方设备级开关;「推送文件」默认拒绝,勾选后对方才能写入本机收件箱;撤销立即生效,含撤回在途传输。

**底层 HTTP 面**(工具的后端,一般不需要直接调):`POST http://127.0.0.1:56433/api/agent/peer/exec`、`POST http://127.0.0.1:56433/api/agent/peer/transfer-file`、`POST http://127.0.0.1:56433/api/agent/peer/fetch-file`、`POST http://127.0.0.1:56433/api/agent/peer/note`(`peer.device_note` 的后端)、`GET http://127.0.0.1:56433/api/agent/peer/devices`、`GET http://127.0.0.1:56433/api/agent/peer/device-info`。

## 3. 文件传输

- 双向统一入口:`peer.transfer_file`(stdio 面 `peer_transfer_file`),支持从他机拉取到本机或从本机推送到他机——提供 `source_device_id` 或 `target_device_id` 恰好其一,省略的一侧是本机(不支持两台他机之间互传);旧的 `peer.fetch_file` / `peer_fetch_file` 已标注 deprecated,仅作拉取兼容别名。
- 载体优先直连:先试 LAN 直连,再试 UDP 打洞,都不通才落云端对象存储兜底;打洞默认开启(`customer.mesh.punch_enable`),跨网直连受 NAT 类型限制。
- 接收的文件落进本机的传输收件箱(`<agent 家目录>/AliangInbox/`),不会直接写进项目目录。
- 对端拒绝时会给出具体原因(门禁未开 / 未授权 / 对端离线):如实转述,并说明需要在**目标设备**的哪张卡上打开。

## 4. 组网(mesh)

- 配置段 `customer.mesh`:`enable`、`forward_enable`(转发)、`punch_enable`(打洞,默认开)、`auto_peers`(同 LAN 同账号自动准入,默认关)、`peers[]`(`device_id`、`lan_addrs`、`host_key`、`relay`)、`stun_servers`、`fallback`。
- 状态与诊断(只读):`GET http://127.0.0.1:56431/api/mesh/status`、`GET http://127.0.0.1:56431/api/mesh/diag`(同时返回每节点最近一次成功拨号的载体与延迟 `dial_by_peer` 及五类流量当前链路 `traffic`)、`GET http://127.0.0.1:56431/api/mesh/identity`;仪表盘组网页可在「流量策略」段直接切换设备互访链路(`cloud` ↔ `direct`,需至少配置一个节点,改动随整体保存)。诊断读工具同样可用:AliangCode 面 `mesh.readiness` / `mesh.identity` / `mesh.stun_probe` / `mesh.lan_candidates`,stdio 面同名下划线版(`mesh_readiness` 等)。
- 任何组网故障(LAN 发现、打洞、STUN、出口链路、身份不一致、组网页不通):先按 `mesh-runbook` 第 ① 节顺序取证,再对号入座症状族。不要凭猜测改 mesh 配置。
- mesh 与通用 SSH 入口开关已解耦:可以只开 `customer.mesh.enable` 而不开 `customer.ssh_ingress.enable`——统一入口 56432 仍会为组网启动并监听 LAN,但关闭通用 SSH 认证(只允许 `mesh_authorized_keys` / `auto_peers`,仍需主机密钥与对端公钥);保存期校验只拦截「关闭 mesh 总开关却显式开启 `punch_enable`」的矛盾配置。

## 5. SSH 入口

- 统一入口端口 56432;配置段 `customer.ssh_ingress`:`enable` 默认关;`port` 不填、0 或旧默认 56442 都表示跟随统一入口 56432(代理没开时 56432 不监听,回退到专用口 56442),填其它值则单开专用口;另有 `authorized_keys`、`mesh_authorized_keys`、`blocked_fingerprints`、`blocked_device_ids`。
- 管理接口:`GET http://127.0.0.1:56431/api/proxy/ssh-ingress/hostkey`(取主机公钥)、`POST http://127.0.0.1:56431/api/proxy/ssh-ingress/keygen`(生成主机密钥)、`GET http://127.0.0.1:56431/api/proxy/ssh/known-hosts`(已知主机)、`POST http://127.0.0.1:56431/api/proxy/ssh/test`(连通测试)。
- 凭据面操作(加 key、keygen、删 known_hosts)属于安全敏感动作:先向用户确认,再执行。

## 6. 远程协助

- 流程:本机用户在仪表盘发起协助申请 → 平台方的审批队列受理 → 对方经平台中继观看或操作本机终端 → 任一方结束。
- 总开关:设置 → Agent → 远程协助;关闭后不再接受新的协助申请,进行中的协助立即结束。接口:`GET http://127.0.0.1:56433/api/agent/assist/gates`、`POST http://127.0.0.1:56433/api/agent/assist/gates`。
- 会话接口:`POST http://127.0.0.1:56433/api/agent/assist/request`(发起)、`GET http://127.0.0.1:56433/api/agent/assist/session`(查询当前会话)、`POST http://127.0.0.1:56433/api/agent/assist/end`(结束)、`POST http://127.0.0.1:56433/api/agent/assist/cancel`(取消申请)、`GET http://127.0.0.1:56433/api/agent/assist/stream`(观看 WS:状态流,并单向推送页面镜像(rrweb 快照)与终端 PTY 输出,经平台中继到观看端,入站帧一律不进任何通道)。`/assist/service/...` 不是媒体面:它是本机仪表盘(56431)的同构镜像代理——剥掉前缀后回环反代到本机 dashboard,放行 GET/HEAD/POST/PUT/PATCH/DELETE,供平台侧镜像操作页解析资产与发起操作。
- 时限:申请 5 分钟内无人受理即过期;单次协助最长 2 小时;两次发起间隔至少 60 秒;同一时刻只允许一个进行中或待受理的协助。
- 协助必须由本机用户主动发起。不要替用户发起协助,除非用户明确要求。

## 7. 手机端

- 手机不直连本机:经服务端下发的远程通道驱动本机 user-agent 进程,会话、审批卡、状态跨端同步。
- 会话机制的细节见 `aliang-sessions` 技能。
- 需要用户在手机上操作的事(新开会话、切换会话、处理审批)如实说明入口,不要在本机绕行。

## 8. 红线

- 不外发凭据与密钥原文(私钥、口令、token)。
- 不绕过门禁:目标设备拒绝就是拒绝,改门禁只能由用户在目标设备上操作。
- 组网配置的修改属于人工审批动作:取证并给出结论,不自行改写 `customer.mesh`。
