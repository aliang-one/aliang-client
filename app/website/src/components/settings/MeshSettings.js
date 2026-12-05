// mesh 组网卡片纯逻辑模块（与 MeshSettings.vue 同名分层：.js=可纯测的归一化/
// 解析逻辑，.vue=卡片骨架；import 一律带显式扩展名避免同名解析歧义）。
// 线格式 customer.mesh 与后端 processor/config types.go MeshConfig 对齐：
// {enable, forward_enable, punch_enable, public_listen, max_hops, stun_servers,
//  peers:[{device_id,lan_addrs,relay,host_key?}],
//  fallback:{enable,next_hop}, private_key?, key_passphrase?}
// ——带 ? 的密钥字段只透传不默认（空串/缺键不落键,见各函数内注释）。
// 出口链路(2026-11-12):旧 fallback 字段(classes/addr/host_key)不再读取,
// 保存时字面量整体替换为一并清除。
//
// 三态布尔语义（定死，与后端 Effective* 同源）：
//   enable          nil → true   （mesh 是直连之上的增量出口，升级不许静默关）
//   forward_enable  nil → false  （被转发是让渡型能力，默认关）
//   punch_enable    nil → true   （2026-11-24 默认开：mesh 已配置即打洞直连，
//                                 显式 false 才关——与后端 EffectivePunchEnabled
//                                 翻转同步；读侧仍恒产出显式布尔防 deep-merge 吞键）
//   public_listen   nil → false  （公网直连声明,让渡型,仅公网直挂/EIP 1:1 NAT 服务器勾选）
//   peer.relay      nil → true   （LAN 不可达时允许走中继载体）
//   fallback.enable nil → false  （出口链路默认关）
// 读侧恒产出显式布尔（ssh_ingress「恒产出显式」先例）：保存 patch 才不会
// 因缺键被后端 deep-merge 静默吞掉——⚠️ 不要把这里「改回」三态透传，那会
// 重现 peer_mcp「保存 200 但永不落盘」缺陷族。

// 与后端 meshproto DefaultHops=5 / MaxHopsCap=8 对齐,语义=后端
// EffectiveMaxHops 读侧同款收口：≤0/非数归 0（=用后端默认 5）；>8 钳到 8
// （后端读侧对越界值的运行表现就是 8——归 0 会把 9 错读成默认 5）。钳制是
// 有意选择：越界值不透传给后端 Validate（错误框呈现留给 addr 这类用户
// 手输字段）；Task 3 若加 max_hops 手输框,输入校验在表单层自行拦截。
function normalizeMaxHops(raw) {
  if (typeof raw !== 'number' || !Number.isFinite(raw) || raw <= 0) {
    return 0;
  }
  if (raw > 8) {
    return 8;
  }
  return Math.floor(raw);
}

function normalizeMeshPeers(raw) {
  if (!Array.isArray(raw)) {
    return [];
  }
  const peers = [];
  for (const entry of raw) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) {
      continue;
    }
    const deviceId = String(entry.device_id ?? '').trim();
    if (!deviceId) {
      continue; // 空白 device_id 是读侧垃圾（后端保存校验必拒），剔除
    }
    peers.push({
      device_id: deviceId,
      lan_addrs: Array.isArray(entry.lan_addrs)
        ? entry.lan_addrs.map((addr) => String(addr ?? '').trim()).filter(Boolean)
        : [],
      relay: typeof entry.relay === 'boolean' ? entry.relay : true,
      // 密钥透传（SPEC §13.3.1）：host_key 手改配置文件配置,归一化不抹——
      // 抹掉 = 用户点一次保存密钥就没了。空串不落键 = 「该 peer 没有
      // host_key」,后端 deep-merge 语义一致（可选键省缺口径同 enable/classes）。
      ...(entry.host_key ? { host_key: String(entry.host_key) } : {})
    });
  }
  return peers;
}

function normalizeMeshFallback(raw) {
  const source = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {};
  return {
    enable: typeof source.enable === 'boolean' ? source.enable : false,
    // 出口链路下一跳(2026-11-12):须为 peers 中已钉扎节点,后端保存期校验;
    // 旧版字段(classes/addr/host_key)不再读取,保存字面量整体替换即清除。
    next_hop: typeof source.next_hop === 'string' ? source.next_hop.trim() : ''
  };
}

// 线格式归一（customer.mesh）。SettingsPage 的 createDefaultCustomerConfig/
// normalizeCustomerConfig 链与 MeshSettings.vue 保存路径共用——⚠️ 漏挂
// normalizeCustomerConfig = 保存 200 但永不落盘（peer_mcp 验收缺陷①同族）。
export function normalizeMeshConfig(payload) {
  const source = payload && typeof payload === 'object' && !Array.isArray(payload) ? payload : {};
  return {
    enable: typeof source.enable === 'boolean' ? source.enable : true,
    forward_enable: typeof source.forward_enable === 'boolean' ? source.forward_enable : false,
    // punch_enable（2026-11-24 默认开 nil=true，与后端 EffectivePunchEnabled 翻转
    // 同步）：读侧恒产出显式布尔——不透传 = 已配置的值会被卡片保存整块重写时
    // 静默丢掉（「保存 200 但永不落盘」缺陷族）；缺键归 true 是新默认语义。
    punch_enable: typeof source.punch_enable === 'boolean' ? source.punch_enable : true,
    // public_listen(punch-public-peer):公网直连声明三态 nil=false。勾选后
    // B 侧打洞 result 帧声明 public,A 侧跳过 STUN classify 直拨——透传口径
    // 与 punch_enable 同族(漏透传=卡片整块重写时丢已勾选值)。
    public_listen: typeof source.public_listen === 'boolean' ? source.public_listen : false,
    max_hops: normalizeMaxHops(source.max_hops),
    peers: normalizeMeshPeers(source.peers),
    fallback: normalizeMeshFallback(source.fallback),
    // stun_servers(transfer-punch-stun)：TrimSpace/剔空；非数组（老配置/脏
    // 数据）归空数组=回落后端默认档。读侧恒产出数组，保存 patch 不缺键。
    stun_servers: Array.isArray(source.stun_servers)
      ? source.stun_servers.map((v) => String(v ?? '').trim()).filter(Boolean)
      : [],
    // 密钥透传（SPEC §13.3.1）：private_key/key_passphrase 空串不落键
    // （省缺 = 「未配置密钥」,后端 deep-merge 语义一致）
    ...(source.private_key ? { private_key: String(source.private_key) } : {}),
    ...(source.key_passphrase ? { key_passphrase: String(source.key_passphrase) } : {})
  };
}

// —— mesh:<id> 尾段解析（Task 3 画布连线徽标消费；客户端与后端
// processor/routing splitMeshTail 语义对齐）——
const MESH_TAIL_PREFIX = 'mesh:';
const MESH_FALLBACK_KEYWORD = 'fallback';

// 策略段归一（后端 normalizeMeshPolicySegment 同语义）：direct|deny 关键字
// 大小写不敏感、归一小写；fallback:<id2> 关键字等值忽略大小写、目标
// TrimSpace 保留原大小写且非空。未知/空段 → null（非法）。
function normalizeMeshPolicySegment(segment) {
  const value = String(segment ?? '').trim();
  if (!value) {
    return null;
  }
  const lower = value.toLowerCase();
  if (lower === 'direct' || lower === 'deny') {
    return lower;
  }
  const keywordLength = MESH_FALLBACK_KEYWORD.length; // 'fallback'
  if (
    value.length > keywordLength + 1 &&
    value[keywordLength] === ':' &&
    value.slice(0, keywordLength).toLowerCase() === MESH_FALLBACK_KEYWORD
  ) {
    const target = value.slice(keywordLength + 1).trim();
    if (target) {
      return `${MESH_FALLBACK_KEYWORD}:${target}`;
    }
  }
  return null;
}

// splitMeshTail 客户端复刻：任一逗号段（TrimSpace+小写）以 mesh: 开头即
// mesh 条目；mesh: 段后至多一个策略段；deviceID（原大小写）与 base 均
// TrimSpace 非空。非法 → null（后端整条静默跳过，此处不计入）。
function splitMeshTail(raw) {
  const parts = String(raw).split(',');
  let meshIndex = -1;
  for (let i = 0; i < parts.length; i += 1) {
    if (parts[i].trim().toLowerCase().startsWith(MESH_TAIL_PREFIX)) {
      meshIndex = i;
      break;
    }
  }
  if (meshIndex < 0) {
    return null; // 非 mesh 条目（后端 meshTailNone，交回常规分类）
  }
  const tailParts = parts.slice(meshIndex + 1);
  if (tailParts.length > 1) {
    return null;
  }
  if (tailParts.length === 1 && normalizeMeshPolicySegment(tailParts[0]) === null) {
    return null;
  }
  const tail = parts[meshIndex].trim();
  const deviceId = tail.slice(MESH_TAIL_PREFIX.length).trim();
  if (!deviceId) {
    return null;
  }
  const base = parts.slice(0, meshIndex).join(',').trim();
  if (!base) {
    return null;
  }
  return { base, deviceId };
}

// proxy_rules 条目 → 各 mesh 目标节点的规则计数。Task 3 连线徽标（节点对
// 规则数）数据源；非法 mesh 条目与后端同口径不计入（不虚增徽标数字）。
export function parseMeshRuleTargetCount(rules) {
  if (!Array.isArray(rules)) {
    return {};
  }
  const counts = {};
  for (const rule of rules) {
    if (typeof rule !== 'string') {
      continue;
    }
    const parsed = splitMeshTail(rule);
    if (!parsed) {
      continue;
    }
    counts[parsed.deviceId] = (counts[parsed.deviceId] || 0) + 1;
  }
  return counts;
}

// proxy_rules 条目 → Map<deviceID, 规则原文[]>（Task 3 详情面板 chips 数据源）。
// 与 parseMeshRuleTargetCount 同一 splitMeshTail 口径:合法 mesh 条目才归入,
// 原文按输入顺序保序（chips 展示顺序 = 规则顺序）。
export function listMeshRulesByPeer(rules) {
  const grouped = new Map();
  if (!Array.isArray(rules)) {
    return grouped;
  }
  for (const rule of rules) {
    if (typeof rule !== 'string') {
      continue;
    }
    const parsed = splitMeshTail(rule);
    if (!parsed) {
      continue;
    }
    const bucket = grouped.get(parsed.deviceId);
    if (bucket) {
      bucket.push(rule);
    } else {
      grouped.set(parsed.deviceId, [rule]);
    }
  }
  return grouped;
}

// peerMeshCatchAll 单个 peer 的 catch-all mesh 规则（策略页切换专用标记）。
export function peerMeshCatchAll(deviceId) {
  return `ip-cidr,0.0.0.0/0,mesh:${deviceId}`;
}

// togglePeerMeshLink 在「设备互访」链路 cloud ↔ direct 之间切换（NET-04
// 可配：策略页内联编辑）。direct = 为指定 peer 补一条 catch-all mesh 规则
//（`ip-cidr,0.0.0.0/0,mesh:<id>`，命中全部 IPv4 目标）；cloud = **只删
// 该 peer 的 catch-all**，用户手填的精确 mesh 规则（如 `ip-cidr,
// 172.16.222.1/32,mesh:<id>`）保留——那是用户的显式意图，不该被类别级
// 开关抹掉。返回新的 proxy_rules 数组（不改入参）。
//
// 为什么用 0.0.0.0/0 而不是逐条域名：设备互访的目标是任意内网地址，
// 逐条枚举不现实；catch-all 与「mesh 优先直连」的产品语义一致。用户
// 仍可在代理规则里追加更细的 mesh 规则（同一 peer 多条按首条命中）。
export function togglePeerMeshLink(rules, deviceId, link) {
  const list = Array.isArray(rules) ? rules.filter((r) => typeof r === 'string') : [];
  const catchAll = peerMeshCatchAll(deviceId);
  const withoutCatchAll = list.filter((r) => r !== catchAll);
  if (link !== 'direct') {
    return withoutCatchAll;
  }
  return [...withoutCatchAll, catchAll];
}

// —— authorized_keys 尾注释解析（G4/SPEC §10.3 身份不一致提示的数据源）——
// 后端 parseSSHIngressMeshKeys（app/http/services/customer_config_service.go）
// 用 gossh.ParseAuthorizedKey 取 Comment 充当 device_id（TrimSpace）。前端无
// 该解析器,按同形启发取注释:公钥体（base64）是锚点——各类型公钥线格式首
// 四字节恒 00 00 00 xx → base64 恒 AAAA 开头;体前段=选项/算法名（ssh-ed25519
// 等算法段与 AAAA 公钥体不是 comment,锚点法天然排除）,体后整段=注释
// （含内部空格取整段其余部分）。解析不出锚点（空行/坏行/纯注释行）→ 返回
// ''（对端可省注释,调用方不提示）。
export function parseAuthorizedKeyComment(line) {
  const tokens = String(line ?? '').trim().split(/\s+/);
  if (!tokens[0]) {
    return '';
  }
  const bodyIndex = tokens.findIndex((token) => token.startsWith('AAAA'));
  if (bodyIndex < 0) {
    return '';
  }
  return tokens.slice(bodyIndex + 1).join(' ');
}

// peers[].device_id 与 ssh_ingress.mesh_authorized_keys 尾注释比对
// （G4/SPEC §10.3）:表内存在注释==device_id 的行即一致;全表解析不出任何
// 注释（对端可省注释/坏行）→ 无从比对,一律不提示。返回不一致的 device_id
// 数组（按 peers 顺序;空白/垃圾条目不参与）。
export function listMeshDeviceIdMismatches(peers, meshAuthorizedKeys) {
  const known = new Set();
  for (const line of Array.isArray(meshAuthorizedKeys) ? meshAuthorizedKeys : []) {
    const comment = parseAuthorizedKeyComment(line);
    if (comment) {
      known.add(comment);
    }
  }
  if (!known.size) {
    return [];
  }
  const mismatches = [];
  for (const peer of Array.isArray(peers) ? peers : []) {
    const deviceId = String(peer?.device_id ?? '').trim();
    if (deviceId && !known.has(deviceId)) {
      mismatches.push(deviceId);
    }
  }
  return mismatches;
}
