# NET-06 手机局域网直连——Nitro TLS 拨号腿设计（2026-12-17）

需求:同一 Wi-Fi 下手机下载文件不经过云端;传输内容在局域网上不可被嗅探。
验收口径(需求清单):手机在局域网内直连设备(文件下载上传、局域网开仪表盘)。

## 0. 决策:自写 Nitro TLS 模块(不选 react-native-tcp-socket)

| 维度 | react-native-tcp-socket | 自写 Nitro TLS |
|---|---|---|
| 新架构 | legacy Bridge,Bridgeless 下有 NativeEventEmitter 噪声先例(仓内 patch-package 通道已备) | NitroModules 0.35.9 在用,`react-native-nitro-image` 已验证路径 |
| TLS 指纹钉扎 | **未证实**——NET-06 的安全模型(短票 + 指纹钉扎,宁拒不连)不能建在未证实能力上 | 原生实现,钉扎逻辑自己写,可测 |
| 协议契合 | 通用 socket API,协议要在 JS 拼 | 原生只做 TLS connect/send/read,协议留 JS |
| 工作量 | 低但带未知(钉扎) | 8–10 人日(两端原生 + nitrogen + RN 接线 + 真机) |

**选 Nitro**。核心理由:NET-06 的验收「不可被嗅探」依赖指纹钉扎,legacy 库的钉扎
能力未证实,未证实前不得接线(§9.68 的既定判断)。

## 1. 协议事实(agent 侧已就绪,读码 agent_peer_lan.go)

- 服务端(PhoneServer)在 fileDownload ready 时向源设备要一次性 listener,候选
  `{type:'lan_direct', addr:'ip:port', token, transfer_id, expires_at, fingerprint}`
  随 status GET 下发(60s memo + 负向 memo);
- agent 侧 `agentLanServeOnce`:自签证书 TLS,**恰好一条连接**,握手后读一行
  JSON `{token, transfer_id}`(常量时间比对,不符静默断),回首行元数据,流文件;
  TTL 到点自动收摊。
- 手机侧要做:TLS connect(addr)→ 校验证书 SHA256 == fingerprint(钉扎,宁拒
  不同)→ 发 `{token, transfer_id}\n` → 读元数据行 → 流到文件 → 落盘。

## 2. 模块边界

**原生(Nitro Hybrid `TlsPinnedClient`)** 只做四件事,不含任何协议语义:
- `connect(host, port, expectedFingerprint) → connectionId`:TCP + TLS 握手,
  握手完成后取 leaf 证书 DER 算 SHA256,与 expectedFingerprint 比对(常量时间),
  不符立即关闭并抛 `fingerprint_mismatch`——**钉扎在原生,JS 拿不到绕过口**;
- `send(connectionId, base64) → void`;
- `readAll(connectionId) → base64`:读到 EOF 为止(文件流场景,一次性读完整
  响应;内存上限由调用方的 maxBytes 控制);
- `close(connectionId) → void`。

iOS:`Network.framework` `NWConnection` + `SecTrust` 取 leaf 证书;Android:
`SSLSocket` + 自定义 `X509TrustManager`(只做钉扎,不做系统信任——自签证书
本来就过不了系统信任,钉扎是唯一判据)。

**JS 侧(lanDirectDownload.ts 改造)**:现有 `parseLanCandidate` + `shouldAttemptLanDirect`
保留;`lanDirectDialAvailable()` 改为探测 Nitro 模块存在;新增 `dialAndFetch`:
connect → send hello → readAll → 解析元数据行(首行 JSON,含 size)→ 剩余字节
即文件内容 → 走既有 blob-util 落盘。失败(含钉扎不符)一律回落 COS。

## 3. 分片交付

1. **原生模块骨架**(iOS Swift + Android Kotlin + nitro.json + nitrogen 生成):
   connect/send/readAll/close 四方法 + 钉扎;单测在原生层(Swift 测试钉「指纹
   不符必须拒」)。
2. **RN 接线**:`lanDirectDownload.ts` 接 `dialAndFetch`,失败回落 COS;
   单测 mock Nitro 模块(钉扎不符 → 回落;正常 → 落盘)。
3. **真机验证**:手机与 222.1 同 Wi-Fi,下载一个文件,PhoneServer 日志确认
   `lan_direct` 候选下发、222.1 日志确认 `agentLanServeOnce` 服务了一条连接;
   故意改错指纹验证「宁拒不同」。

## 4. 明确不做

- 局域网上传(需求括号里的「上传」):listener 协议是下载方向的,上传需反向
  listener——另立项。
- 局域网开仪表盘:需求括号里的第三项,走代理/隧道另一条腿,不在本批。
- Android 真机:本轮只验 iOS(222.1 + iPhone 同 Wi-Fi);Android 代码同批
  落地但不验,记为未验。
