import { syncUnauthenticatedAuthState } from '../stores/auth';
import { handleAuthenticationFailure } from './authFailure';
import { assistPrefix } from './assistPrefix';

function extractEnvelope(json) {
  const payload = json && typeof json === 'object' ? json : {};
  return {
    code: typeof payload.code === 'number' ? payload.code : 0,
    msg: typeof payload.msg === 'string' ? payload.msg : '',
    data: typeof payload.data !== 'undefined' ? payload.data : null,
  };
}

async function request(path, options = {}) {
  // 远程协助 P2:任意前缀挂载(/assist/service/ 镜像)下 API 调用统一过前缀。
  const response = await fetch(assistPrefix() + path, {
    credentials: 'same-origin',
    ...options,
    headers: {
      'Content-Type': 'application/json',
      ...(options.headers || {}),
    },
  });

  const json = await response.json().catch(() => ({}));
  const envelope = extractEnvelope(json);

  handleAuthenticationFailure(response.status, envelope, syncUnauthenticatedAuthState);

  if (!response.ok || envelope.code !== 0) {
    throw new Error(envelope.msg || `Request failed with HTTP ${response.status}`);
  }

  return envelope.data;
}

export async function getAgentStatus() {
  return request('/api/agent/status', { method: 'GET' });
}

export async function enableAgent() {
  return request('/api/agent/enable', { method: 'POST' });
}

// NET-01 验收②:换绑到不同账号须经本机属主确认。confirm 放行,reject 保持原绑定。
export async function resolveAgentRebind(action) {
  const path = action === 'confirm' ? '/api/agent/confirm-rebind' : '/api/agent/reject-rebind';
  return request(path, { method: 'POST' });
}

export async function disableAgent(reason = 'manual') {
  return request('/api/agent/disable', {
    method: 'POST',
    body: JSON.stringify({ reason }),
  });
}

export async function launchAgentTool(payload) {
  return request('/api/agent/tools/launch', {
    method: 'POST',
    body: JSON.stringify(payload || {}),
  });
}

export async function getAgentSessions() {
  return request('/api/agent/sessions', { method: 'GET' });
}

export async function getAgentRuntimeSessions() {
  return request('/api/agent/runtime-sessions', { method: 'GET' });
}

// RUN-08 内核能力矩阵:不传 provider 给全内核;传 provider(别名可)给单内核。
export async function getAgentCapabilities(provider) {
  const q = provider ? '?provider=' + encodeURIComponent(provider) : '';
  return request('/api/agent/capabilities' + q, { method: 'GET' });
}

// MCP 与技能只读报告：设备侧 MCP server / skill 清单 + 每项对 AliangCode
// 内核的生效状态（injected / skipped_headers / not_collected）。
export async function getAgentIntegrations() {
  return request('/api/agent/integrations', { method: 'GET' });
}

// 统一 MCP 注册表管理（第一方资产，三内核消费）。
export async function getAliangMCPRegistry() {
  return request('/api/agent/mcp', { method: 'GET' });
}

export async function putAliangMCPServer(name, entry) {
  return request(`/api/agent/mcp/servers/${encodeURIComponent(name)}`, {
    method: 'PUT',
    body: JSON.stringify(entry),
  });
}

export async function deleteAliangMCPServer(name) {
  return request(`/api/agent/mcp/servers/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
}

export async function getAgentSessionDetail(sessionId, { limit, before } = {}) {
  const params = new URLSearchParams();
  if (limit) params.set('limit', String(limit));
  if (before) params.set('before', before);
  const query = params.toString();
  return request(
    `/api/agent/session?id=${encodeURIComponent(sessionId)}${query ? `&${query}` : ''}`,
    { method: 'GET' }
  );
}

export async function getAgentScanDirectories() {
  return request('/api/agent/scan-directories', { method: 'GET' });
}

export async function setAgentScanDirectories({ enabled, directories }) {
  return request('/api/agent/scan-directories', {
    method: 'POST',
    body: JSON.stringify({ enabled, directories }),
  });
}

// aliang-peer 跨设备 MCP:GET 注册状态 / POST 应用注册(runtime 执行)。
export async function getPeerMCPStatus() {
  return request('/api/agent/peer/mcp', { method: 'GET' });
}

// 载荷=完整 peer_mcp 配置对象(载荷即真相):runtime 内存配置是启动快照,
// 显式载荷保证两段式保存的立即性;nil 子键=跟随总开关(由归一层三态契约保证)。
export async function setPeerMCPRegistration(peerMcp) {
  return request('/api/agent/peer/mcp', {
    method: 'POST',
    body: JSON.stringify({ peer_mcp: peerMcp }),
  });
}

// OpenViking 跨设备记忆卡(spec Phase2 §7.5/§7.7):拨测读点 + 显式 apply。
export async function getOpenVikingStatus() {
  return request('/api/agent/openviking/status', { method: 'GET' });
}

// 显式 apply(批次 1 spec §5.3),payload 可选:
//   - 不传:不带请求体,runtime 读自己的内存配置(「重试」;旧前端/混版兼容);
//   - { openviking: {...} }:载荷即真相,runtime 同步进内存后接线(保存);
//   - { take_over: true }:跳过 BYO 判定,按已保存配置对齐三处(接管自带配置),
//     可与 openviking 段同时出现。
// 空段不发送:{"openviking": {}} 在 Go 侧等价于不带载荷,留着只会误导读代码的人。
// failed → HTTP 500(抛错,状态已记录,调用方照常刷新把原因渲染出来);partial /
// byo → 200,卡片用琥珀色呈现。
export async function applyOpenVikingNow(payload) {
  const section = payload && typeof payload.openviking === 'object' && payload.openviking !== null
    ? payload.openviking
    : null;
  const hasSection = !!section && Object.keys(section).length > 0;
  const hasTakeOver = !!payload && payload.take_over === true;
  if (!hasSection && !hasTakeOver) {
    return request('/api/agent/openviking/apply', { method: 'POST' });
  }
  const body = {};
  if (hasSection) body.openviking = section;
  if (hasTakeOver) body.take_over = true;
  return request('/api/agent/openviking/apply', {
    method: 'POST',
    body: JSON.stringify(body),
  });
}

// 「记忆」总开关 apply(批次 1 spec §5.3(b)):经 core 代理到 runtime 同步内存
// (capture 在 runtime)。只有选「开启」或「关闭」时才调;null / 缺省不改内存值。
export async function applyAgentMemorySettings({ memory_enabled: memoryEnabled } = {}) {
  return request('/api/agent/memory/apply', {
    method: 'POST',
    body: JSON.stringify({ memory_enabled: memoryEnabled }),
  });
}

// OpenViking 云端记忆全量删除(spec 2026-11-27 §6.3):400/502/504 由后端映射。
export async function purgeOpenViking() {
  return request('/api/agent/openviking/purge', { method: 'POST' });
}

// 设备门禁开关(2026-11-07):GET 读本机两枚 peer 门禁现值(真值源=服务端设备
// 注册表,经 agent 过滤本机),POST 部分更新落库(至少一个显式布尔键)。
export async function getPeerDeviceGates() {
  return request('/api/agent/peer/gates', { method: 'GET' });
}

export async function setPeerDeviceGates(payload) {
  return request('/api/agent/peer/gates', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

// --- 按调用方授权管理面(Phase 2 互传语义统一,2026-11-29) ---
// 透传 agent 本地路由 /api/agent/peer/grants(GET 列表 / PUT 授予 /
// DELETE 撤销),服务端真值=云端 /api/devices/{target}/peer-grants 三端点。
// target 一律缺省=本机(管理的是「本机允许谁对我做什么」)。
export async function getPeerGrants() {
  return request('/api/agent/peer/grants', { method: 'GET' });
}

export async function putPeerGrant(callerDeviceId, scopes) {
  if (!Array.isArray(scopes) || scopes.length === 0) {
    throw new Error('peerGrants_emptyScopes');
  }
  return request('/api/agent/peer/grants', {
    method: 'PUT',
    body: JSON.stringify({ caller_device_id: callerDeviceId, scopes }),
  });
}

export async function revokePeerGrant(callerDeviceId) {
  return request(`/api/agent/peer/grants?caller_device_id=${encodeURIComponent(callerDeviceId)}`, {
    method: 'DELETE',
  });
}

// grants 管理区的 caller 候选列表:同账号设备(排除本机)。
export async function getPeerDevices() {
  return request('/api/agent/peer/devices', { method: 'GET' });
}

// --- mesh 节点转发网（仪表盘组网卡只读数据源；design §9）---
// 配置写不走这两个端点——mesh 配置经既有 /api/config/customer 的
// customer.mesh 段提交（Task 14 后端决策，避免 peer_mcp 两段式复杂度）。

// GET /api/mesh/status：本机 device_id、开关现值、LAN 监听口、已配 peers
// 与 beacon 候选的只读聚合。拉取失败由调用方降级处理（组网卡状态条降级态）。
export async function getMeshStatus() {
  return request('/api/mesh/status', { method: 'GET' });
}

// GET /api/mesh/lan_peers：LAN beacon 候选（离线可用），供兜底卡 Addr 点选。
export async function getMeshLanPeers() {
  return request('/api/mesh/lan_peers', { method: 'GET' });
}

// GET /api/mesh/diag：组网诊断聚合（roster/beacon/carriers/last_dial/
// relay_wired/delegate），只读。NET-09「为什么没用这条路径」的数据面：
// last_dial 逐载体给出 used/failed/skipped/not_reached/absent 与原因。
export async function getMeshDiag() {
  return request('/api/mesh/diag', { method: 'GET' });
}

// --- 搭桥（NET-02 优化 A）---
// POST /api/mesh/bridge/apply：本机（C）向候选里的出口设备（B）发起搭桥。
// approved 时服务端已自动把 B 钉进 peers + next_hop，前端只需刷新状态；
// pending 表示等 B 在它的仪表盘批准。请求体 = beacon 候选里的目标三元组。
export async function applyMeshBridge(target) {
  return request('/api/mesh/bridge/apply', {
    method: 'POST',
    body: JSON.stringify({
      device_id: String(target?.device_id ?? ''),
      addr: String(target?.addr ?? ''),
      host_key_fp: String(target?.cert_fingerprint ?? ''),
      name: String(target?.name ?? ''),
      scopes: Array.isArray(target?.scopes) ? target.scopes : ['egress'],
      // 对端管理面口(beacon 新字段;0=对端旧版未广播,服务端按 addr 原样打)
      mgmt_port: Number(target?.mgmt_port ?? 0) || 0,
      // 对端 SSH 入口实际口(peers.lan_addrs 用;0=对端未开 ssh_ingress)
      ssh_port: Number(target?.ssh_port ?? 0) || 0
    })
  });
}

// GET /api/mesh/bridge/requests：本机作为出口设备（B）收到的搭桥请求
// （pending 待批准 / approved / rejected）。
export async function getMeshBridgeRequests() {
  return request('/api/mesh/bridge/requests', { method: 'GET' });
}

// POST /api/mesh/bridge/enroll-apply：入号流程 C 侧——未登录的本机经已搭桥的
// 出口设备完成登录（C init → scan_code 交 B → B 代确认 → C 轮询拿 token）。
// B 无官网 session 时后端回 409，前端回落到二维码扫码。
export async function enrollViaMeshBridge(target) {
  return request('/api/mesh/bridge/enroll-apply', {
    method: 'POST',
    body: JSON.stringify({
      device_id: String(target?.device_id ?? ''),
      addr: String(target?.addr ?? ''),
      host_key_fp: String(target?.cert_fingerprint ?? ''),
      name: String(target?.name ?? ''),
      scopes: ['egress'],
      mgmt_port: Number(target?.mgmt_port) || 0,
      ssh_port: Number(target?.ssh_port) || 0
    })
  });
}

// POST /api/mesh/bridge/revoke：B 侧撤销已批准的搭桥（公钥从 mesh_authorized_keys 删除）。
export async function revokeMeshBridge(deviceId) {
  return request('/api/mesh/bridge/revoke', {
    method: 'POST',
    body: JSON.stringify({ device_id: String(deviceId ?? '') })
  });
}

// POST /api/mesh/bridge/decide：B 侧对 pending 请求表态。
export async function decideMeshBridge(deviceId, approve) {
  return request('/api/mesh/bridge/decide', {
    method: 'POST',
    body: JSON.stringify({ device_id: String(deviceId ?? ''), approve: Boolean(approve) })
  });
}

// --- 文件访问授权（一次性预先授权 macOS 隐私目录） ---

export async function getAgentFileAccess() {
  return request('/api/agent/file-access', { method: 'GET' });
}

export async function requestAgentFileAccess() {
  return request('/api/agent/file-access/request', { method: 'POST' });
}

// pane: 'files'（文件与文件夹）| 'allfiles'（完全磁盘访问权限）
export async function openAgentFileAccessSettings(pane = 'files') {
  return request('/api/agent/file-access/settings', {
    method: 'POST',
    body: JSON.stringify({ pane }),
  });
}

export async function getAgentTerminalScrollback(sessionId, { limit } = {}) {
  const params = new URLSearchParams();
  if (limit) params.set('limit', String(limit));
  const query = params.toString();
  return request(
    `/api/agent/terminal/${encodeURIComponent(sessionId)}/scrollback${query ? `?${query}` : ''}`,
    { method: 'GET' }
  );
}

// 聊天图片上传（spec 2026-11-05-chat-image-pipeline §3.4）：multipart 直传
// 本机 agent（不能用 request()——它强制 JSON Content-Type，会破坏 multipart
// boundary）。信封/鉴权处理与 request() 同构；data.attachment 形状
// {ref,path,name,mime,bytes}，ref 供渲染 URL，path 供 ai.message 载荷。
export async function uploadChatAttachment(sessionId, file) {
  const form = new FormData();
  form.append('session_id', sessionId);
  form.append('file', file);
  const response = await fetch(assistPrefix() + '/api/agent/ai/attachment/upload', {
    method: 'POST',
    credentials: 'same-origin',
    body: form,
  });
  const json = await response.json().catch(() => ({}));
  const envelope = extractEnvelope(json);
  handleAuthenticationFailure(response.status, envelope, syncUnauthenticatedAuthState);
  if (!response.ok || envelope.code !== 0) {
    throw new Error(envelope.msg || `Upload failed with HTTP ${response.status}`);
  }
  const attachment = envelope.data && envelope.data.attachment;
  if (!attachment || !attachment.ref || !attachment.path) {
    throw new Error('Malformed upload response');
  }
  return attachment;
}

// —— 路由 canonical(apply store)读写:唯一事实源为 GET/POST /api/config/routing。
// 消费方=EgressTargetSettings 卡(规则分流实际出口);载荷必须是 GET 回的整份
// canonical 原样修改,后端 DisallowUnknownFields 多键即 400,绝不可与 customer
// 配置对象混入。── (2026-11-16 深度模式 toSocks 孤儿开关事故的 UI 救生通道)
export async function getRoutingConfig() {
  return request('/api/config/routing', { method: 'GET' });
}

export async function saveRoutingConfig(payload) {
  return request('/api/config/routing', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

// —— LLM endpoint registry 管理面(spec 2026-11-25 §11,Task 4 REST 契约)——
// GET 永不回显完整 api_key(服务端已掩码);PUT 的 api_key 空值=不改;builtin
// 行禁删(409)/禁改 base_url 与 auto_group(400)。载荷形状由
// utils/endpointSettings.js 的 endpointToPayload 统一产出。
export async function getEndpoints() {
  const data = await request('/api/endpoints', { method: 'GET' });
  return Array.isArray(data?.endpoints) ? data.endpoints : [];
}

export async function createEndpoint(payload) {
  return request('/api/endpoints', {
    method: 'POST',
    body: JSON.stringify(payload || {}),
  });
}

export async function updateEndpoint(id, payload) {
  return request(`/api/endpoints/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(payload || {}),
  });
}

export async function deleteEndpoint(id) {
  return request(`/api/endpoints/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// → {ok, model_count, error}(探测结果是数据不是错误:200 信封携带)。
export async function testEndpoint(id) {
  return request(`/api/endpoints/${encodeURIComponent(id)}/test`, { method: 'POST' });
}

// → {models:[...]};不自动写库,前端展示确认后走 PUT(spec §10)。
export async function fetchEndpointModels(id) {
  const data = await request(`/api/endpoints/${encodeURIComponent(id)}/fetch-models`, { method: 'POST' });
  return Array.isArray(data?.models) ? data.models : [];
}

// 按裸 base_url+key 探测模型列表(新建表单自动获取:行未落库没有 id)。
// 同款不写库语义,结果回填表单由用户确认后保存。
export async function probeEndpointModels(baseUrl, apiKey) {
  const data = await request('/api/endpoints/probe-models', {
    method: 'POST',
    body: JSON.stringify({ base_url: baseUrl || '', api_key: apiKey || '' }),
  });
  return Array.isArray(data?.models) ? data.models : [];
}

export async function resetEndpointHealth(id) {
  return request(`/api/endpoints/${encodeURIComponent(id)}/reset-health`, { method: 'POST' });
}

// 出口指定换绑(spec 二期 §8):POST set-egress-kernel {set}。set=true 经
// 服务端事务换绑全局唯一出口行(非 anthropic 400/builtin 行允许),false 取消
// 回 auto 调度。换绑即事务生效,前端不落任何本地状态。
export async function setEndpointEgressKernel(id, set) {
  return request(`/api/endpoints/${encodeURIComponent(id)}/set-egress-kernel`, {
    method: 'POST',
    body: JSON.stringify({ set: set === true }),
  });
}

// 组策略(auto 组单行;GET/PUT /api/endpoint-groups/auto/policy)。
export async function getEndpointPolicy() {
  return request('/api/endpoint-groups/auto/policy', { method: 'GET' });
}

export async function setEndpointPolicy(payload) {
  return request('/api/endpoint-groups/auto/policy', {
    method: 'PUT',
    body: JSON.stringify(payload || {}),
  });
}

// —— 事件监听器(specs/005-event-listener):agent 本地 REST 代理 /api/listeners,
// C1 评审定案=代理信封化转发——2xx 走 common.Success 重裹 {code:0,msg,data}
// (data=云端对象,201/204 拍平 200),非 2xx 保留云端状态码且 msg 携带云端
// error/detail 文案(I1:业务错误在浏览器是可读的 thrown Error),离线=502
// {code:"listener_cloud_offline"}(msg 带哨兵前缀)。request() 抛出的 Error
// 只带 envelope.msg(不带 code)——离线判定用 utils/listenerFormat 的
// isListenerCloudOffline,勿在此做错误映射。返回值在此处解包到消费面直取
// 的形状(list/listener/events),调用方不再碰信封。──
export { LISTENER_CLOUD_OFFLINE } from '../utils/listenerFormat';

// → listeners 数组(云端 {listeners:[…]} 经代理落进 data;FR-11 归一后
//   缺键/非数组在此兜 [])。
export async function getListeners() {
  const data = await request('/api/listeners', { method: 'GET' });
  return Array.isArray(data?.listeners) ? data.listeners : [];
}

// → 云端回传的 listener 对象(缺省 null)。
export async function listenerCreate(payload) {
  const data = await request('/api/listeners', {
    method: 'POST',
    body: JSON.stringify(payload || {}),
  });
  return data?.listener ?? null;
}

// → 云端回传的 listener 对象(缺省 null;复活撞 LWW 时这里 throw 可读错误)。
export async function listenerPatch(id, payload) {
  const data = await request(`/api/listeners/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(payload || {}),
  });
  return data?.listener ?? null;
}

// → 直通 data(云端 DELETE 回空对象,无消费字段)。
export async function listenerDelete(id) {
  return request(`/api/listeners/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// → events 数组(最近 20 条由面板再截;缺键/非数组兜 [])。
export async function getListenerEvents(id) {
  const data = await request(`/api/listeners/${encodeURIComponent(id)}/events`, { method: 'GET' });
  return Array.isArray(data?.events) ? data.events : [];
}

// ——— 网页终端(spec docs/superpowers/specs/2026-11-21-web-terminal-design.md)———

export async function getWebTerminalState() {
  return request('/api/agent/web-terminal', { method: 'GET' });
}

// token 由调用方(useWebTerminal)注入 header——plain HTTP proxy 全量转发。
// 业务失败不走 throw:{ok:false, reason,...} 结构化返回(前端要读锁定秒数)。
export async function webTerminalCommand(payload, token = '') {
  const headers = {};
  if (token) headers['X-Web-Terminal-Token'] = token;
  return request('/api/agent/web-terminal', {
    method: 'POST',
    body: JSON.stringify(payload),
    headers,
  });
}

// ——— 网页终端文件浏览(spec §6.3;阶段3 四端点)———
// 四端点同门同治:runtime 腿主开关+令牌头(X-Web-Terminal-Token);业务拒绝
// 走 HTTP 错误码(403 越界/关停/令牌无效、404 不存在、400 坏文件名)。list/
// read 经 request() 即抛 envelope.msg;download/upload 是 binary/multipart,
// 绕开 request() 的 JSON Content-Type 假设,信封/鉴权失败处理与
// uploadChatAttachment 同构(extractEnvelope + handleAuthenticationFailure)。

export async function fsList(path, token) {
  return request(`/api/agent/fs/list?path=${encodeURIComponent(path)}`, {
    method: 'GET',
    headers: { 'X-Web-Terminal-Token': token },
  });
}

export async function fsRead(path, token) {
  return request(`/api/agent/fs/read?path=${encodeURIComponent(path)}`, {
    method: 'GET',
    headers: { 'X-Web-Terminal-Token': token },
  });
}

// 下载:binary 流(ServeContent),不走 request()(它假定 JSON envelope)。
// 失败体仍是 JSON 信封(403/404/400),读出 msg 让 UI 文案可读。
export async function fsDownload(path, token) {
  const response = await fetch(`${assistPrefix()}/api/agent/fs/download?path=${encodeURIComponent(path)}`, {
    method: 'GET',
    credentials: 'same-origin',
    headers: { 'X-Web-Terminal-Token': token },
  });
  if (!response.ok) {
    const json = await response.json().catch(() => ({}));
    const envelope = extractEnvelope(json);
    handleAuthenticationFailure(response.status, envelope, syncUnauthenticatedAuthState);
    throw new Error(envelope.msg || `Download failed: HTTP ${response.status}`);
  }
  return await response.blob();
}

// 上传:multipart FormData(Content-Type 由浏览器带 boundary,不能手设)。
// data 形状 {path(冲突加时间戳后缀的终名), bytes}。
export async function fsUpload(dir, file, token) {
  const form = new FormData();
  form.append('dir', dir);
  form.append('file', file);
  const response = await fetch(assistPrefix() + '/api/agent/fs/upload', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-Web-Terminal-Token': token },
    body: form,
  });
  const json = await response.json().catch(() => ({}));
  const envelope = extractEnvelope(json);
  handleAuthenticationFailure(response.status, envelope, syncUnauthenticatedAuthState);
  if (!response.ok || envelope.code !== 0) {
    throw new Error(envelope.msg || `Upload failed: HTTP ${response.status}`);
  }
  return envelope.data;
}

// ——— 文件管理批(Task C:mkdir/rename/delete 写操作三端点)———
// 与 list/read 同门同治(X-Web-Terminal-Token 令牌头);小 JSON POST 走
// request() 即抛 envelope.msg——服务端错误文案用户可读直显(104 重名/100 非
// 法名/103 不存在/102 权限或越根)。dir 缺省 "." 由服务端兜,前端始终传规范
// currentDir(空串时传 '.');rename 载荷按计划契约 snake_case(old_name/new_name,
// handler 双拼宽容);delete 的 recursive 仅供审计溯源(服务端目录恒 RemoveAll)。
export async function fsMkdir(dir, name, token) {
  return request('/api/agent/fs/mkdir', {
    method: 'POST',
    body: JSON.stringify({ dir, name }),
    headers: { 'X-Web-Terminal-Token': token },
  });
}

export async function fsRename(dir, oldName, newName, token) {
  return request('/api/agent/fs/rename', {
    method: 'POST',
    body: JSON.stringify({ dir, old_name: oldName, new_name: newName }),
    headers: { 'X-Web-Terminal-Token': token },
  });
}

export async function fsDelete(path, recursive, token) {
  return request('/api/agent/fs/delete', {
    method: 'POST',
    body: JSON.stringify({ path, recursive }),
    headers: { 'X-Web-Terminal-Token': token },
  });
}

// ---- 远程协助 P1(Task 9):客户端会话端点 ----------------
// 与通用 request() 的区别:协助族错误语义靠信封 code 区分(105 冷却/104 忙碌
// 或前置不满足/201 信令离线),前端 composable 需要拿到 code 与 HTTP 状态做
// 文案映射。通用 request() 只抛 Error(msg),这里在抛错前把 code/status 挂到
// Error 上(仅协助族,不改动既有调用面)。
async function assistRequest(path, options = {}) {
  const response = await fetch(assistPrefix() + path, {
    credentials: 'same-origin',
    ...options,
    headers: {
      'Content-Type': 'application/json',
      ...(options.headers || {}),
    },
  });
  const json = await response.json().catch(() => ({}));
  const envelope = extractEnvelope(json);
  handleAuthenticationFailure(response.status, envelope, syncUnauthenticatedAuthState);
  if (!response.ok || envelope.code !== 0) {
    const err = new Error(envelope.msg || `Request failed with HTTP ${response.status}`);
    err.status = response.status;
    err.code = envelope.code;
    throw err;
  }
  return envelope.data;
}

export async function getAssistGates() {
  return assistRequest('/api/agent/assist/gates', { method: 'GET' });
}

// 翻转远程协助总开关(F3,设置页卡;对照 getPeerDeviceGates/setPeerDeviceGates
// 成对先例)。单键契约:POST 载荷必须恒带显式布尔键 enabled(缺键 400,
// 见 HandleAssistGates),Boolean() 归一保证 false 也序列化成显式键。
export async function setAssistGates(enabled) {
  return assistRequest('/api/agent/assist/gates', {
    method: 'POST',
    body: JSON.stringify({ enabled: Boolean(enabled) }),
  });
}

export async function getAssistSession() {
  return assistRequest('/api/agent/assist/session', { method: 'GET' });
}

export async function requestAssist(message = '') {
  return assistRequest('/api/agent/assist/request', {
    method: 'POST',
    body: JSON.stringify({ message }),
  });
}

export async function cancelAssist() {
  return assistRequest('/api/agent/assist/cancel', { method: 'POST' });
}

export async function endAssist() {
  return assistRequest('/api/agent/assist/end', { method: 'POST' });
}
