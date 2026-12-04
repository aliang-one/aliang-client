# 远程协助本地联调演示环境

不碰已安装正式 agent(56431/56433)的前提下,本机并跑第二实例 + 假云端,
完整走通远程协助全链(申请→批准→终端 PTY→rrweb 页面镜像→终态上行)。

## 组件

| 文件 | 作用 |
|---|---|
| `mockcloud/main.go` | 假云端(默认 127.0.0.1:56499):设备 WS `/ws/agent` + 控制面(approve/rr 注入/帧账本)。rr 帧出站自动重戳 timestamp=now(mock 语义:采集时钟=当下) |
| `run-dev-agent.sh` | 起 dev agent(56493,隔离 HOME=~/assist-dev/home,注册到 mock 并开远端 WS)+ mock;端口占用一律拒绝,绝不杀进程 |
| `stop-dev.sh` | 只停上述两进程(按 pidfile+进程名双校验) |
| `inject-demo-frames.sh` | 向会话注入 rrweb 底座(Meta+FullSnapshot)+鼠标+ViewportResize+计数器 mutation。**树序列化铁律:元素=`{type:2,tagName,id,attributes,childNodes}`(type:1 是 DOCTYPE!);快照载荷=`data` 为事件数组的 JSON 字符串** |
| `inject-live-loop.sh` | 每 3s 推 counter 文本节点(id=231,与底座树耦合)mutation,保画面活性 |

## 一键流程

```bash
scripts/assist-demo/run-dev-agent.sh          # 起 harness(build+register+gates on)
SID=$(curl -fsS -X POST http://127.0.0.1:56493/api/agent/assist/request \
  -H 'Content-Type: application/json' -d '{"message":"demo"}' | jq -r .data.session_id)
curl -fsS -X POST http://127.0.0.1:56499/approve \
  -H 'Content-Type: application/json' -d "{\"session_id\":\"$SID\"}"
curl -fsS -X POST http://127.0.0.1:56499/term-in \
  -H 'Content-Type: application/json' -d "{\"session_id\":\"$SID\",\"data\":\"echo hi\n\"}"
scripts/assist-demo/inject-demo-frames.sh "$SID"    # 底座一次(设备侧 S7 缓存并回放)
scripts/assist-demo/inject-live-loop.sh "$SID"      # 持续增量(可选)
```

观看端:`ws://127.0.0.1:56493/api/agent/assist/stream?session_id=$SID`(同源闸:
带 `Origin` 头且 host:port 与 Host 一致;dev vite 场景代理必须 `changeOrigin:false`
保 Host 透传,否则观看 WS 握手 403、前端只显示「等待画面同步」)。

## 契约备忘(踩过的坑,勿重踩)

- **快照载荷**:观看端 `handleRrSnapshot` 只认「JSON 字符串→事件数组」或
  「裸对象=单事件(type:number)」;`{"events":[...]}` 包装对象被静默丢。
- **rrweb 序列化**:元素节点 type=2+tagName;type=1 是 DOCTYPE,写错整树
  不渲染(iframe 空 body 白屏,零报错)。
- **S7 底座缓存+注册即回放**(设备侧,已合 master):底座注入一次进缓存,
  之后任何时点注册的观看端立即收到回放——不需要周期性重播。
- **60s 冷却**:会话终态后 60s 内再申请 429(ErrAssistCooldown)。
- **gates 翻关**:立即终态 active 会话(杀 PTY+上行 assist.cancel+观看端
  收 end),60s 冷却同上。
- 时间终态(pending 5min 过期/duration 2h cap)由周期 Sweep 驱动并上行
  assist.end,云端房间不重发也收得到。

## 观察面

- 帧账本:`curl "http://127.0.0.1:56499/log?type=assist.end&limit=5"`
- 设备表:`curl http://127.0.0.1:56499/devices`
- 会话态:`curl http://127.0.0.1:56493/api/agent/assist/session`
- dev agent 日志:`~/assist-dev/logs/agent-dev.log`

## 配套 spec

`docs/superpowers/specs/2026-11-26-remote-assist-design.md`
