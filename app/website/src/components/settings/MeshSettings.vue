<template>
  <!-- mesh 组网卡（design §9;SettingsPage「入口与组网」子 tab 挂载）。
       顶部状态条 + SVG 拓扑画布 + peers/打洞直连(punch/STUN)/身份密钥编辑;
       出口链路开关已于
       2026-11-15 挪至代理设置子 tab（PlatformProxySettings「平台流量代理」卡,
       fallback 唯一 UI 写者）——本卡只读 configMesh.fallback 驱动状态徽标,
       保存载荷显式省缺 fallback 键（deep-merge preserve,见 save 内注释）。
       线格式 customer.mesh;提交载荷 = 整配置透传 + mesh 覆盖（父层按顶层段
       浅合并,卡片不丢别的段）。补充只读数据两路（agentApi）:runtime 在线态、
       mesh 状态聚合——fetch 内联仅限只读补充（ssh_ingress hostkey 先例）,
       配置只经 props。 -->
  <div class="flex flex-col gap-4 rounded-xl border border-slate-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-background-dark">
    <div class="flex flex-col gap-3 md:flex-row md:items-start md:justify-between">
      <div class="flex items-center gap-2">
        <span class="material-symbols-outlined text-primary">hub</span>
        <div>
          <h3 class="font-semibold text-slate-900 dark:text-white">{{ t('mesh_title') }}</h3>
          <p class="text-xs text-slate-500">{{ t('mesh_description') }}</p>
        </div>
      </div>

      <!-- 状态条（§9.1 全局状态条同款三态+降级）:在线绿/离线琥珀/未配置灰;
           离线数据源=/api/agent/status runtime.online（AgentSettings runtimeOnline
           既有模式）;mesh status 拉取失败=降级琥珀,区别于确认离线。 -->
      <div
        class="inline-flex items-center gap-2 rounded-full border px-3 py-1.5 text-xs font-semibold"
        :class="statusPillClass"
        data-mesh-status-pill
      >
        <span class="material-symbols-outlined text-sm">{{ statusIcon }}</span>
        {{ statusLabel }}
      </div>
    </div>

    <p v-if="meshState === 'degraded'" class="text-xs text-amber-600 dark:text-amber-400">
      {{ t('mesh_statusDegradedHint') }}
    </p>

    <!-- 依赖降级提示（G4/SPEC §10.3）:mesh 有效启用（enable!==false,后端三态
         nil=true）而 SSH 入口未启用 → mesh 出口不会生效（F2 运行期降级同口径）。
         只提示不静默改写:「一并开启」经一层确认（window.confirm 既有形态）落
         意图标志,随下次整体保存提交（不单独发请求）;意图已记后按钮收敛,
         警告条保持到保存生效（警告反映的是配置面真相）。 -->
    <div
      v-if="sshIngressOff"
      class="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200"
      data-mesh-ssh-dependency
    >
      <div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
        <div class="flex items-center gap-2">
          <span class="material-symbols-outlined text-base">warning</span>
          <div>
            <p class="text-sm font-semibold">{{ t('mesh_sshDependencyTitle') }}</p>
            <p class="text-xs">{{ t('mesh_sshDependencyWarning') }}</p>
          </div>
        </div>
        <button
          v-if="!sshIngressEnableIntent"
          class="inline-flex min-h-9 shrink-0 items-center justify-center gap-1.5 rounded-md border border-amber-300 bg-white/60 px-3 text-xs font-medium text-amber-800 transition hover:bg-amber-100 disabled:cursor-not-allowed disabled:opacity-60 dark:border-amber-500/40 dark:bg-transparent dark:text-amber-200 dark:hover:bg-amber-500/20"
          data-mesh-ssh-enable-together
          type="button"
          :disabled="loading || saving"
          @click="confirmEnableSshIngress"
        >
          {{ t('mesh_sshEnableTogether') }}
        </button>
      </div>
    </div>

    <div
      v-if="successMessage"
      class="rounded-lg border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300"
      role="status"
    >
      {{ successMessage }}
    </div>

    <!-- —— 诊断(NET-09「为什么没用这条路径」/NET-11④「界面可核对实际路径」)——
         last_dial 逐载体结果:used=本次承载;failed=尝试后失败;skipped=准入
         拒绝;not_reached=前序载体已打通;absent=未装配。只读,刷新独立于
         状态聚合(诊断是排障面,不参与保存)。 -->
    <section class="space-y-2" data-mesh-diag-section>
      <div class="flex items-center justify-between">
        <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_diagTitle') }}</h4>
        <button
          class="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-md border border-slate-300 bg-white/60 px-3 text-xs font-medium text-slate-700 transition hover:bg-slate-100 disabled:cursor-not-allowed disabled:opacity-60 dark:border-slate-700 dark:bg-transparent dark:text-slate-200 dark:hover:bg-slate-800"
          :disabled="meshDiagLoading"
          data-mesh-diag-refresh
          @click="loadMeshDiag"
        >
          <span class="material-symbols-outlined text-sm">refresh</span>
          {{ t('mesh_diagRefresh') }}
        </button>
      </div>
      <p class="text-xs text-slate-500">{{ t('mesh_diagHint') }}</p>
      <div class="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300" data-mesh-diag-relay>
        <span>{{ t('mesh_diagRelayWired') }}</span>
        <span
          class="rounded-full border px-2 py-0.5 font-semibold"
          :class="meshDiag?.relay_wired ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300' : 'border-slate-200 bg-slate-50 text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400'"
          data-mesh-diag-relay-pill
        >
          {{ meshDiag?.relay_wired ? t('mesh_diagWiredYes') : t('mesh_diagWiredNo') }}
        </span>
      </div>
      <div v-if="meshDiagLoading" class="text-xs text-slate-500">{{ t('mesh_loading') }}</div>
      <div v-else-if="!dialRows.length" class="text-xs text-slate-500" data-mesh-diag-empty>
        {{ t('mesh_diagEmpty') }}
      </div>
      <ul v-else class="divide-y divide-slate-100 rounded-lg border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
        <li
          v-for="row in dialRows"
          :key="row.name"
          class="flex flex-wrap items-center gap-2 px-3 py-2 text-xs"
          :data-mesh-dial-row="row.name"
          :data-mesh-dial-status="row.status"
        >
          <span class="min-w-10 font-mono font-semibold text-slate-700 dark:text-slate-200">{{ row.name }}</span>
          <span class="rounded-full border px-2 py-0.5 font-semibold" :class="dialStatusClass(row.status)">
            {{ t(dialStatusKey(row.status)) }}
          </span>
          <span v-if="row.reason" class="min-w-0 flex-1 truncate text-slate-500 dark:text-slate-400" :title="row.reason">
            {{ row.reason }}
          </span>
        </li>
      </ul>
    </section>

    <!-- —— 流量策略(NET-04/NET-12:五类流量的当前链路,只读视图)——
         链路判据由后端从现有配置推导(proxy_rules 的 mesh: 尾段、
         punch_enable、fallback),改链路仍走既有入口。 -->
    <section class="space-y-2" data-mesh-traffic-section>
      <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_trafficTitle') }}</h4>
      <p class="text-xs text-slate-500">{{ t('mesh_trafficHint') }}</p>
      <div v-if="meshDiagLoading" class="text-xs text-slate-500">{{ t('mesh_loading') }}</div>
      <ul
        v-else
        class="divide-y divide-slate-100 rounded-lg border border-slate-200 dark:divide-slate-800 dark:border-slate-800"
      >
        <li
          v-for="row in trafficRows"
          :key="row.id"
          class="flex flex-wrap items-center gap-2 px-3 py-2 text-xs"
          :data-mesh-traffic-row="row.id"
          :data-mesh-traffic-link="row.link"
        >
          <span class="min-w-20 font-semibold text-slate-700 dark:text-slate-200">{{ row.name }}</span>
          <span class="rounded-full border px-2 py-0.5 font-semibold" :class="trafficLinkClass(row.link)">
            {{ t(trafficLinkKey(row.link)) }}
          </span>
          <span class="min-w-0 flex-1 text-slate-500 dark:text-slate-400">{{ row.detail }}</span>
          <!-- NET-04 可配:设备互访在 cloud/direct 间切换。需要至少一个已配置
               peer;无 peer 时按钮禁用并提示。改链路经整体保存通道(与 mesh
               其他字段同款),不单独发请求。 -->
          <button
            v-if="row.id === 'peer'"
            class="inline-flex min-h-8 shrink-0 items-center justify-center rounded-md border border-slate-300 bg-white/60 px-2.5 text-xs font-medium text-slate-700 transition hover:bg-slate-100 disabled:cursor-not-allowed disabled:opacity-60 dark:border-slate-700 dark:bg-transparent dark:text-slate-200 dark:hover:bg-slate-800"
            :disabled="!configMesh.peers.length"
            :title="configMesh.peers.length ? '' : t('mesh_trafficNeedPeer')"
            data-mesh-traffic-toggle
            @click="togglePeerLink"
          >
            {{ row.link === 'direct' ? t('mesh_trafficSwitchToCloud') : t('mesh_trafficSwitchToDirect') }}
          </button>
        </li>
      </ul>
    </section>

    <!-- —— 拓扑画布（§9.2;零依赖 SVG,本机居中+peers 环形布局）——
         拖拽位置 localStorage 持久（后端无位置字段,属前端视觉状态）;
         连线=节点对容器,徽标数字=该 peer 的 mesh 规则条数（数据源
         customer.proxy_rules 真值,非 status 聚合）;保存期环路错误经
         卡片 error prop 呈现（拖拽红牌不适配——画布无拖拽连线操作）。 -->
    <section class="space-y-3" data-mesh-canvas-section>
      <div class="flex items-center justify-between">
        <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_canvasTitle') }}</h4>
        <p class="text-xs text-slate-500">{{ t('mesh_canvasHint') }}</p>
      </div>

      <div
        v-if="!canvasHasEdges && !canvasPeerIds.length"
        class="rounded-xl border border-dashed border-slate-300 bg-slate-50/60 px-6 py-8 text-center text-sm text-slate-500 dark:border-slate-700 dark:bg-slate-900/40"
        data-mesh-canvas-empty
      >
        {{ t('mesh_unconfiguredHint') }}
      </div>

      <div v-else class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_260px]">
        <svg
          class="w-full rounded-xl border border-slate-200 bg-slate-50/40 dark:border-slate-800 dark:bg-slate-900/40"
          data-mesh-canvas
          role="img"
          viewBox="0 0 640 360"
        >
          <!-- 连线（节点对容器;仅对该 peer 有 mesh 规则时绘制）。
               命中区与可见线分开画:2px 可见线太细点不中,且纯轴向边(peer 在正
               上/正下方)y1==y2 包围盒高度为 0——加一条 14px 透明命中线解决点击
               可达性（SVG 命中测试按 stroke 宽度算,透明描边照样命中）。 -->
          <g data-mesh-edges>
            <line
              v-for="edge in canvasEdges"
              :key="`edge-hit-${edge.peerId}`"
              :x1="edge.x1"
              :x2="edge.x2"
              :y1="edge.y1"
              :y2="edge.y2"
              :data-mesh-edge="edge.peerId"
              class="cursor-pointer"
              stroke="transparent"
              stroke-width="14"
              @click="selectPair(edge.peerId)"
            />
            <line
              v-for="edge in canvasEdges"
              :key="`edge-${edge.peerId}`"
              :x1="edge.x1"
              :x2="edge.x2"
              :y1="edge.y1"
              :y2="edge.y2"
              :class="selectedPair === edge.peerId ? 'stroke-primary' : 'stroke-slate-400 dark:stroke-slate-600'"
              :data-mesh-edge-line="edge.peerId"
              pointer-events="none"
              stroke-width="2"
            />
            <g v-for="edge in canvasEdges" :key="`badge-${edge.peerId}`" :data-mesh-badge="edge.peerId" class="cursor-pointer" @click="selectPair(edge.peerId)">
              <circle
                :cx="edge.badgeX"
                :cy="edge.badgeY"
                fill="#3b82f6"
                r="10"
              />
              <text
                :x="edge.badgeX"
                :y="edge.badgeY + 3.5"
                fill="#ffffff"
                font-size="10"
                font-weight="600"
                text-anchor="middle"
              >{{ edge.count }}</text>
              <!-- 边标载体与延迟(NET-12「边上标载体和延迟」):该 peer 最近
                   一次成功拨号的 carrier + 总耗时(含 SSH 握手)。无记录
                   (从未拨过)不渲染,不占位。 -->
              <text
                v-if="peerDialMap[edge.peerId]"
                :x="edge.badgeX"
                :y="edge.badgeY + 24"
                fill="#64748b"
                font-size="10"
                text-anchor="middle"
                :data-mesh-edge-label="edge.peerId"
              >{{ peerDialMap[edge.peerId].carrier }} · {{ Math.round((peerDialMap[edge.peerId].elapsed_ns || 0) / 1e6) }}ms</text>
            </g>
          </g>

          <!-- 节点卡（2026-11-19 扩容改版：168×60 三行卡——标题/device_id 或
               地址/在线态,再加钉扎·中继徽标行;本机附 LAN 监听口。状态灯同行。
               长文案由 truncateNodeText 数据侧截断,防溢出边框。） -->
          <g
            v-for="node in canvasNodes"
            :key="`node-${node.deviceId}`"
            :data-mesh-node="node.deviceId"
            class="cursor-move"
            @click="selectNode(node.deviceId)"
            @pointerdown="beginDrag(node.deviceId, $event)"
          >
            <rect
              :height="60"
              :width="168"
              :x="node.x - 84"
              :y="node.y - 30"
              :class="selectedNode === node.deviceId
                ? 'fill-white stroke-primary dark:fill-slate-800'
                : 'fill-white stroke-slate-300 dark:fill-slate-800 dark:stroke-slate-600'"
              :stroke-width="selectedNode === node.deviceId ? 2 : 1.5"
              rx="8"
            />
            <circle
              :cx="node.x - 66"
              :cy="node.y - 17"
              :data-mesh-node-light="node.deviceId"
              :fill="node.stateColor"
              r="4"
            />
            <text
              :x="node.x - 56"
              :y="node.y - 13"
              fill="#334155"
              font-size="10"
              font-weight="600"
            >{{ node.title }}</text>
            <text
              v-if="node.subtitle"
              :x="node.x - 56"
              :y="node.y + 1"
              fill="#94a3b8"
              font-size="9"
            >{{ node.subtitle }}{{ node.info }}</text>
            <text
              :x="node.x - 56"
              :y="node.y + 13"
              :fill="node.stateColor"
              font-size="9"
            >{{ node.stateText }}</text>
            <text
              v-if="node.warnText"
              :x="node.x - 56"
              :y="node.y + 23"
              fill="#d97706"
              font-size="8.5"
            >{{ node.warnText }}</text>
          </g>
        </svg>

        <!-- 右栏详情（节点对 / 节点;§9.2 点击连线看规则,点击节点看详情） -->
        <aside class="space-y-2 rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900/60" data-mesh-detail>
          <template v-if="selectedPair">
            <h5 class="text-xs font-semibold uppercase tracking-wide text-slate-500">{{ t('mesh_pairDetailTitle') }}</h5>
            <p class="font-mono text-sm text-slate-800 dark:text-slate-200">{{ t('mesh_nodeSelf') }} → {{ selectedPair }}</p>
            <div class="flex flex-wrap gap-1.5">
              <span
                v-for="rule in selectedPairRules"
                :key="rule"
                class="rounded bg-slate-100 px-2 py-1 font-mono text-[11px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                data-mesh-rule-chip
              >{{ rule }}</span>
              <span v-if="!selectedPairRules.length" class="text-xs text-slate-400">{{ t('mesh_ruleChipsEmpty') }}</span>
            </div>
            <p class="text-[11px] text-slate-400">{{ t('mesh_editInRules') }}</p>
          </template>
          <template v-else-if="selectedNode">
            <h5 class="text-xs font-semibold uppercase tracking-wide text-slate-500">{{ t('mesh_nodeDetailTitle') }}</h5>
            <p class="font-mono text-sm text-slate-800 dark:text-slate-200">{{ selectedNode }}</p>
            <p class="text-xs text-slate-500">{{ t('mesh_dependedBy') }}: {{ selectedNodeDependedBy }}</p>
            <!-- peer 身份行（2026-11-19 节点卡扩容改版）：地址/钉扎/在线态与
                 徽标同源（peerCanvasInfo），节点卡看不全时点节点看这里。 -->
            <template v-if="selectedNodePeer">
              <p class="text-xs text-slate-500">{{ t('mesh_nodeAddr') }}: {{ selectedNodePeer.addr || t('mesh_nodeAddrEmpty') }}</p>
              <p class="text-xs text-slate-500">{{ t('mesh_nodePinnedLabel') }}: {{ selectedNodePeer.pinned ? t('mesh_nodePinnedYes') : t('mesh_nodeUnpinned') }}</p>
              <p class="text-xs text-slate-500">{{ t('mesh_nodeStateLabel') }}: {{ peerReported(selectedNode) ? t('mesh_nodeStateOnline') : t('mesh_nodeStateUnreported') }}{{ selectedNodePeer.relay ? '' : ' · ' + t('mesh_nodeRelayOff') }}</p>
            </template>
            <div class="flex flex-wrap gap-1.5">
              <span
                v-for="rule in selectedNodeRules"
                :key="rule"
                class="rounded bg-slate-100 px-2 py-1 font-mono text-[11px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                data-mesh-rule-chip
              >{{ rule }}</span>
              <span v-if="!selectedNodeRules.length" class="text-xs text-slate-400">{{ t('mesh_ruleChipsEmpty') }}</span>
            </div>
          </template>
          <p v-else class="text-xs text-slate-400">{{ t('mesh_detailPlaceholder') }}</p>
        </aside>
      </div>
    </section>

    <!-- —— 节点对凭据（G3/SPEC §13.3.4）:每个配置 peer 一行,行内 host_key 输入位
         绑定表单行（保存随 peers 数组整体替换带出;清空=省缺,经数组 diff 自然带出,
         G2 注释同口径）。device_id/lan_addrs/relay 仍由配置文件/后端维护,此处只
         暴露凭据编辑;行数据源=归一化后的 config peers（watch config 深度重建表单）。 -->
    <section v-if="form.peerRows.length" class="space-y-3" data-mesh-peers>
      <div class="flex flex-col gap-1 md:flex-row md:items-center md:justify-between">
        <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_peersTitle') }}</h4>
        <p class="text-xs text-slate-500">{{ t('mesh_peerHostKeyHint') }}</p>
      </div>
      <div
        v-for="row in form.peerRows"
        :key="row.device_id"
        class="grid items-center gap-3 md:grid-cols-[220px_minmax(0,1fr)]"
        :data-mesh-peer-row="row.device_id"
      >
        <span class="truncate font-mono text-sm text-slate-800 dark:text-slate-200">{{ row.device_id }}</span>
        <div class="space-y-1">
          <input
            v-model="row.host_key"
            :aria-label="t('mesh_peerHostKey')"
            class="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-sm shadow-sm transition focus:border-primary focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-60 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            data-field="meshPeerHostKey"
            :data-peer-id="row.device_id"
            :disabled="loading || saving"
            :placeholder="t('mesh_peerHostKeyPlaceholder')"
            type="text"
            @keydown.enter.prevent
          />
          <!-- 身份不一致提示（G4/SPEC §10.3）:device_id 与本机准入表
               （ssh_ingress.mesh_authorized_keys）尾注释比对不一致 → 警告级
               （amber）非阻断——保存不拦,后端保存期才是权威;对端可省注释
               （全表无注释=无从比对）不提示。 -->
          <p
            v-if="peerDeviceMismatched(row.device_id)"
            class="text-[11px] text-amber-600 dark:text-amber-400"
            :data-mesh-device-hint="row.device_id"
          >
            {{ t('mesh_deviceIdMismatchHint') }}
          </p>
        </div>
      </div>
    </section>

    <!-- —— LAN 发现(任务 10b 打通):beacon 候选一键入表。离线可用(UDP 广播,
         不经平台);addr=来源 IP+mesh 口,cert_fingerprint=对端 ssh_ingress
         host key 指纹——指纹空=对端未配 SSH 入口,不可钉扎(按钮禁用,诚实
         降级);已配置 device_id 只读展示。添加=push 表单行,随「保存」带出
         (整份 canonical 铁律,不单独发请求)。 -->
    <section class="space-y-3" data-mesh-lan-discovery>
      <div class="flex items-center justify-between">
        <div>
          <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_lanDiscoveryTitle') }}</h4>
          <p class="text-xs text-slate-500">{{ t('mesh_lanDiscoveryHint') }}</p>
        </div>
        <button
          class="inline-flex min-h-9 items-center gap-1 rounded border border-slate-300 px-3 text-xs font-medium text-slate-700 transition hover:bg-slate-50 disabled:opacity-60 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
          data-mesh-lan-refresh
          type="button"
          :disabled="lanPeersLoading"
          @click="loadLanPeers"
        >
          <span class="material-symbols-outlined text-sm">refresh</span>
          {{ t('mesh_lanDiscoveryRefresh') }}
        </button>
      </div>
      <p v-if="!lanPeerRows.length" class="text-xs text-slate-400" data-mesh-lan-empty>{{ t('mesh_lanDiscoveryEmpty') }}</p>
      <div v-else class="space-y-2">
        <div
          v-for="row in lanPeerRows"
          :key="row.device_id"
          class="flex flex-col gap-2 rounded-lg border border-slate-200 px-3 py-2 text-sm dark:border-slate-800 md:flex-row md:items-center md:justify-between"
          :data-mesh-lan-row="row.device_id"
        >
          <div class="min-w-0">
            <p class="truncate font-mono text-xs text-slate-800 dark:text-slate-200">{{ row.device_id }}</p>
            <p class="truncate font-mono text-xs text-slate-500">{{ row.addr || t('mesh_lanDiscoveryNoAddr') }}</p>
            <p class="truncate text-[11px]" :class="row.pinnable ? 'text-emerald-600 dark:text-emerald-400' : 'text-slate-400'">
              {{ row.pinnable ? t('mesh_lanDiscoveryPinnable') : t('mesh_lanDiscoveryUnpinned') }}
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <span v-if="row.configured" class="text-xs font-medium text-slate-400" data-mesh-lan-configured>{{ t('mesh_lanDiscoveryConfigured') }}</span>
            <button
              v-else
              class="inline-flex min-h-9 items-center justify-center rounded border border-primary px-3 text-xs font-medium text-primary transition hover:bg-primary/5 disabled:cursor-not-allowed disabled:opacity-60"
              :data-mesh-lan-add="row.device_id"
              type="button"
              :disabled="!row.pinnable || !row.addr || saving"
              @click="addLanPeer(row)"
            >
              {{ t('mesh_lanDiscoveryAdd') }}
            </button>
            <!-- 搭桥(NET-02 优化 A):向对方发签名请求,批准后服务端自动钉扎
                 + 设 next_hop;与「添加」(本地手填钉扎,需再点保存)并存。 -->
            <button
              class="inline-flex min-h-9 items-center justify-center rounded bg-primary px-3 text-xs font-medium text-white transition hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-60"
              :data-mesh-lan-bridge="row.device_id"
              type="button"
              :disabled="!row.pinnable || !row.addr || saving || bridging === row.device_id"
              @click="bridgeTo(row)"
            >
              {{ bridging === row.device_id ? t('mesh_lanDiscoveryRefresh') : t('mesh_lanDiscoveryBridge') }}
            </button>
            <!-- 入号(NET-02 §4 第三步):未登录时经这台出口设备完成登录。 -->
            <button
              v-if="!authAuthenticated"
              class="inline-flex min-h-9 items-center justify-center rounded border border-emerald-600 px-3 text-xs font-medium text-emerald-700 transition hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-60 dark:border-emerald-900 dark:text-emerald-300 dark:hover:bg-emerald-950"
              :data-mesh-lan-enroll="row.device_id"
              type="button"
              :disabled="!row.pinnable || !row.addr || saving || bridging === row.device_id"
              @click="enrollVia(row)"
            >
              {{ t('mesh_lanDiscoveryEnroll') }}
            </button>
          </div>
        </div>
      </div>
      <p v-if="enrollNotice" class="text-xs text-rose-600" data-mesh-enroll-notice>{{ enrollNotice }}</p>
      <p class="text-[11px] text-slate-400" data-mesh-lan-bridge-hint>{{ t('mesh_lanDiscoveryBridgeHint') }}</p>
      <p
        v-if="bridgeNotice"
        class="rounded border px-3 py-2 text-xs"
        :class="bridgeNoticeKind === 'ok' ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950 dark:text-emerald-300' : 'border-slate-200 bg-slate-50 text-slate-600 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-300'"
        data-mesh-bridge-notice
      >{{ bridgeNotice }}</p>
    </section>

    <!-- 收到的搭桥请求(B 侧,NET-02 优化 A):其他设备请求经本机出网/互访。
         批准走 decide 端点,服务端自动钉扎对方公钥 + 开 forward(申请出网的)。 -->
    <section class="space-y-3" data-mesh-bridge-inbox>
      <div class="flex items-center justify-between">
        <div>
          <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_bridgeInboxTitle') }}</h4>
          <p class="text-xs text-slate-500">{{ t('mesh_bridgeInboxHint') }}</p>
        </div>
        <button
          class="inline-flex min-h-9 items-center gap-1 rounded border border-slate-300 px-3 text-xs font-medium text-slate-700 transition hover:bg-slate-50 disabled:opacity-60 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
          data-mesh-bridge-inbox-refresh
          type="button"
          :disabled="bridgeInboxLoading"
          @click="loadBridgeInbox"
        >
          <span class="material-symbols-outlined text-sm">refresh</span>
          {{ t('mesh_lanDiscoveryRefresh') }}
        </button>
      </div>
      <p v-if="bridgeInboxError" class="text-xs text-rose-600" data-mesh-bridge-inbox-error>{{ t('mesh_bridgeInboxLoadFailed') }}</p>
      <p v-else-if="!bridgeInbox.length" class="text-xs text-slate-400" data-mesh-bridge-inbox-empty>{{ t('mesh_bridgeInboxEmpty') }}</p>
      <div v-else class="space-y-2">
        <div
          v-for="req in bridgeInbox"
          :key="req.device_id"
          class="flex flex-col gap-2 rounded-lg border border-slate-200 px-3 py-2 text-sm dark:border-slate-800 md:flex-row md:items-center md:justify-between"
          :data-mesh-bridge-row="req.device_id"
        >
          <div class="min-w-0">
            <p class="truncate font-mono text-xs text-slate-800 dark:text-slate-200">{{ req.device_id }}</p>
            <p class="truncate text-[11px] text-slate-500">
              {{ (req.scopes || []).map((s) => s === 'egress' ? t('mesh_bridgeScopeEgress') : t('mesh_bridgeScopePeer')).join(' · ') }}
              <span v-if="req.auto"> · {{ t('mesh_bridgeAuto') }}</span>
            </p>
          </div>
          <div class="flex items-center gap-2">
            <span
              class="rounded px-2 py-0.5 text-[11px] font-medium"
              :class="req.state === 'approved' ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300' : req.state === 'rejected' ? 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400' : 'bg-amber-50 text-amber-700 dark:bg-amber-950 dark:text-amber-300'"
              :data-mesh-bridge-state="req.state"
            >{{ req.state === 'approved' ? t('mesh_bridgeStateApproved') : req.state === 'rejected' ? t('mesh_bridgeStateRejected') : t('mesh_bridgeStatePending') }}</span>
            <template v-if="req.state === 'pending'">
              <button
                class="inline-flex min-h-9 items-center justify-center rounded bg-primary px-3 text-xs font-medium text-white transition hover:bg-primary/90 disabled:opacity-60"
                :data-mesh-bridge-approve="req.device_id"
                type="button"
                :disabled="bridgeDeciding === req.device_id"
                @click="decideBridge(req, true)"
              >{{ t('mesh_bridgeApprove') }}</button>
              <button
                class="inline-flex min-h-9 items-center justify-center rounded border border-slate-300 px-3 text-xs font-medium text-slate-700 transition hover:bg-slate-50 disabled:opacity-60 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                :data-mesh-bridge-reject="req.device_id"
                type="button"
                :disabled="bridgeDeciding === req.device_id"
                @click="decideBridge(req, false)"
              >{{ t('mesh_bridgeReject') }}</button>
            </template>
            <button
              v-else-if="req.state === 'approved'"
              class="inline-flex min-h-9 items-center justify-center rounded border border-rose-300 px-3 text-xs font-medium text-rose-700 transition hover:bg-rose-50 disabled:opacity-60 dark:border-rose-900 dark:text-rose-300 dark:hover:bg-rose-950"
              :data-mesh-bridge-revoke="req.device_id"
              type="button"
              :disabled="bridgeDeciding === req.device_id"
              @click="revokeBridge(req)"
            >{{ t('mesh_bridgeRevoke') }}</button>
          </div>
        </div>
      </div>
    </section>

    <!-- —— 打洞直连(transfer-punch-stun):punch 开关 + public_listen 公网直连
         声明开关 + STUN 列表。punch_enable 三态 nil=true(2026-11-24 默认开,
         后端 EffectivePunchEnabled 翻转同源,显式 false 才关);public_listen(punch-public-peer)
         同为三态 nil=false 让渡型,勾选后 B 侧打洞 result 帧声明 public、A 侧跳过
         STUN classify 直拨——仅公网直挂/EIP 1:1 NAT 服务器场景,与 punch 开关
         逐字同形态(checkbox class 栈/disabled 联动同口径);STUN 列表
         编辑源=configMesh(normalizeMeshConfig 出口,空=[]=后端默认档),
         /api/mesh/status 回读的 stun_servers 只是显示参考——⚠️ 绝不把 status
         预填的默认档写回表单/保存载荷(一开卡片就固化显式列表=失去跟随默认档
         演进能力),placeholder(hint)负责说明默认档。开关控件形态取
         AgentCoreSettings 既有开关块(本卡原 mesh 开关已迁代理设置卡,无同卡
         先例),disabled 联动与兄弟控件同口径(保存中/加载中)。 —— -->
    <section class="space-y-3" data-mesh-punch>
      <label class="flex min-h-11 cursor-pointer items-center justify-between gap-3 border-y border-slate-100 py-3 text-sm text-slate-700 dark:border-slate-800 dark:text-slate-200">
        <span class="min-w-0">
          <span class="block text-xs font-semibold">{{ t('mesh_punchEnable') }}</span>
          <span class="mt-0.5 block text-[11px] font-normal leading-4 text-slate-500 dark:text-slate-400">{{ t('mesh_punchEnableHint') }}</span>
        </span>
        <input
          type="checkbox"
          class="h-4 w-4 shrink-0 rounded border-slate-300 text-primary focus:ring-primary/20 dark:border-slate-600 dark:bg-slate-900"
          :checked="form.punchEnable"
          :disabled="loading || saving"
          data-field="meshPunchEnable"
          @change="form.punchEnable = $event.target.checked"
        />
      </label>
      <label class="flex min-h-11 cursor-pointer items-center justify-between gap-3 border-y border-slate-100 py-3 text-sm text-slate-700 dark:border-slate-800 dark:text-slate-200">
        <span class="min-w-0">
          <span class="block text-xs font-semibold">{{ t('mesh_publicListen') }}</span>
          <span class="mt-0.5 block text-[11px] font-normal leading-4 text-slate-500 dark:text-slate-400">{{ t('mesh_publicListenHint') }}</span>
        </span>
        <input
          type="checkbox"
          class="h-4 w-4 shrink-0 rounded border-slate-300 text-primary focus:ring-primary/20 dark:border-slate-600 dark:bg-slate-900"
          :checked="form.publicListen"
          :disabled="loading || saving"
          data-field="meshPublicListen"
          @change="form.publicListen = $event.target.checked"
        />
      </label>
      <label class="block space-y-1">
        <span class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ t('mesh_stunServers') }}</span>
        <textarea
          v-model="form.stunServersText"
          :aria-label="t('mesh_stunServers')"
          class="min-h-20 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs shadow-sm transition focus:border-primary focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-60 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
          data-field="meshStunServers"
          :disabled="loading || saving"
          :placeholder="t('mesh_stunServersHint')"
          spellcheck="false"
        ></textarea>
      </label>
    </section>

    <!-- —— 节点身份密钥（G3/SPEC §13.3.4）:私钥 textarea 容 PEM 多行 + 口令密码框,
         autocomplete off 防浏览器记忆凭据（RulesSettings proxy 私钥同款手法）。
         表单不强校验——后端保存期拒绝（peers 非空时 private_key 必填等）经卡片
         error prop 回显,placeholder/hint 把格式与分发口径写清。 -->
    <section class="space-y-3" data-mesh-identity>
      <div>
        <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('mesh_privateKey') }}</h4>
        <p class="text-xs text-slate-500">{{ t('mesh_privateKeyHint') }}</p>
      </div>
      <div class="grid gap-4 md:grid-cols-[minmax(0,1fr)_240px]">
        <label class="space-y-2">
          <textarea
            v-model="form.privateKey"
            :aria-label="t('mesh_privateKey')"
            autocomplete="off"
            class="min-h-28 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs shadow-sm transition focus:border-primary focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-60 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            data-field="meshPrivateKey"
            :disabled="loading || saving"
            :placeholder="t('mesh_privateKeyPlaceholder')"
            spellcheck="false"
          ></textarea>
        </label>
        <label class="space-y-2">
          <span class="text-xs font-semibold uppercase tracking-wide text-slate-500">{{ t('mesh_keyPassphrase') }}</span>
          <input
            v-model="form.keyPassphrase"
            autocomplete="off"
            class="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm shadow-sm transition focus:border-primary focus:outline-none focus:ring-2 focus:ring-primary/20 disabled:opacity-60 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            data-field="meshKeyPassphrase"
            :disabled="loading || saving"
            type="password"
            @keydown.enter.prevent
          />
        </label>
      </div>
    </section>

    <div class="flex items-center justify-end gap-3">
      <button
        class="inline-flex min-h-11 items-center justify-center gap-2 rounded bg-primary px-4 py-2 text-sm font-medium text-white transition hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-60"
        data-mesh-save
        type="button"
        :disabled="loading || saving"
        @click="save"
      >
        <span class="material-symbols-outlined text-sm">save</span>
        {{ saving ? t('mesh_saving') : t('mesh_save') }}
      </button>
    </div>
  </div>
</template>

<script>
import { getAgentStatus, getMeshStatus, getMeshLanPeers, getMeshDiag, applyMeshBridge, getMeshBridgeRequests, decideMeshBridge, revokeMeshBridge, enrollViaMeshBridge } from '../../services/agentApi';
import { useAuthStore } from '../../stores/auth';
import { useI18n } from '../../i18n';
import { showErrorDialog } from '../../composables/useErrorDialog';
import {
  listMeshDeviceIdMismatches,
  listMeshRulesByPeer,
  normalizeMeshConfig,
  parseMeshRuleTargetCount,
  togglePeerMeshLink
} from './MeshSettings.js';

// 节点坐标画布几何（viewBox 0 0 640 360）。
const CANVAS_WIDTH = 640;
const CANVAS_HEIGHT = 360;
const NODE_HALF_W = 84;
const NODE_HALF_H = 30;
// 状态灯语义色（SVG 属性不吃 Tailwind dark: 变体;取 design §9.2 语义色常量）
const NODE_STATE_COLORS = {
  online: '#22c55e',
  offlineFallback: '#f59e0b',
  offline: '#f59e0b',
  exitOffline: '#ef4444',
  idle: '#94a3b8'
};
// 节点卡文案截断（2026-11-19 节点卡扩容改版）：超长 device_id/地址以 … 收尾，
// 保证不出 168×60 的节点框——SVG text 没有 CSS truncate，须在数据侧截。
function truncateNodeText(value, max) {
  const text = String(value || '').trim();
  if (!text) {
    return '';
  }
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}
const NODE_POSITIONS_STORAGE_KEY = 'meshNodePositions';
// 本机节点在画布上的占位 id（mesh status 未到达/降级时用）与它的位置键——
// 位置按「本机」而非 device_id 存,status 到达前后拖拽结果连续。
const SELF_PLACEHOLDER_ID = '__self__';
const SELF_POSITION_KEY = '__self__';

export default {
  name: 'MeshSettings',
  setup() {
    const { t } = useI18n();
    return { t };
  },
  props: {
    config: { type: Object, default: () => ({}) },
    loading: { type: Boolean, default: false },
    saving: { type: Boolean, default: false },
    error: { type: String, default: '' },
    successMessage: { type: String, default: '' }
  },
  emits: ['save'],
  data() {
    return {
      form: this.formFromConfig(this.config),
      // 离线判定数据源=/api/agent/status runtime.online;默认乐观 true
      // （!status?.runtime → true,useAgentStatus runtimeOnline 同语义）
      runtimeOnline: true,
      meshStatus: null,
      statusLoading: true,
      statusFailed: false,
      // 画布:选中态与节点位置（device_id → {x,y};localStorage 持久）
      selectedPair: '',
      selectedNode: '',
      nodePositions: {},
      dragging: null,
      // 「一并开启 SSH 入口」意图标志（G4/SPEC §10.3）:确认后才落,随下次
      // 整体保存带出 ssh_ingress.enable=true——不静默改写,不单独发请求
      sshIngressEnableIntent: false,
      // LAN 发现候选(任务 10b 打通):getMeshLanPeers 只读拉取,失败静默空表
      // (发现是增益面,失败不打断卡片其余功能)。
      lanPeers: [],
      lanPeersLoading: false,
      // 搭桥(C 侧):正在发起的 device_id / 最近一次结果提示
      bridging: '',
      bridgeNotice: '',
      bridgeNoticeKind: 'info',
      // 收到的搭桥请求(B 侧)
      bridgeInbox: [],
      bridgeInboxLoading: false,
      bridgeInboxError: false,
      bridgeDeciding: '',
      enrollNotice: '',
      // 诊断(NET-09/NET-11④):last_dial 逐载体结果 + relay_wired。
      // 只读拉取,失败静默(诊断是增益面,不打断卡片其余功能)。
      meshDiag: null,
      meshDiagLoading: false,
    };
  },
  computed: {
    authAuthenticated() {
      return Boolean(useAuthStore().isAuthenticated);
    },
    // 保存态 mesh（状态条只认已落盘的兜底,不信表单未保存的编辑值）
    configMesh() {
      return normalizeMeshConfig(this.config?.mesh);
    },
    // LAN 发现候选富化(任务 10b 打通):device_id 命中已配置 peers=已配置;
    // pinnable=指纹在场且形态为 SHA256:…(P3 评审修:零格式闸会把 beacon 上
    // 任意非空串——含攻击者公钥行——钉为 host_key;一键入表只认指纹形态)。
    lanPeerRows() {
      const configured = new Set(this.configMesh.peers.map((peer) => peer.device_id));
      return this.lanPeers.map((peer) => {
        const fingerprint = typeof peer?.cert_fingerprint === 'string' ? peer.cert_fingerprint : '';
        return {
          device_id: peer?.device_id || '',
          addr: peer?.addr || '',
          // 对端管理面口(beacon 新字段):搭桥请求要打到管理面,不是 mesh_port
          mgmt_port: Number(peer?.mgmt_port) || 0,
          // 对端 SSH 入口实际口(mesh-exit 载体;0=未开 ssh_ingress)
          ssh_port: Number(peer?.ssh_port) || 0,
          cert_fingerprint: fingerprint,
          last_seen_unix: peer?.last_seen_unix || 0,
          configured: configured.has(peer?.device_id),
          pinnable: fingerprint.startsWith('SHA256:')
        };
      });
    },
    // 最近一次 mesh 拨号的逐载体结果(NET-09/NET-11④):lan/udp/piko 三行,
    // 每行 name+status+reason。后端 /api/mesh/diag 的 last_dial 只在拨号
    // 成功路径记录(失败轨迹由 [MESH-OUT] Warn 行携带),空=尚无记录。
    dialRows() {
      const raw = this.meshDiag?.last_dial;
      if (!Array.isArray(raw)) return [];
      return raw.map((a) => ({
        name: typeof a?.name === 'string' ? a.name : '?',
        status: typeof a?.status === 'string' ? a.status : '',
        reason: typeof a?.reason === 'string' ? a.reason : ''
      }));
    },
    dialStatusKey() {
      const map = {
        used: 'mesh_diagStatusUsed',
        failed: 'mesh_diagStatusFailed',
        skipped: 'mesh_diagStatusSkipped',
        not_reached: 'mesh_diagStatusNotReached',
        absent: 'mesh_diagStatusAbsent'
      };
      return (status) => map[status] || status;
    },
    // 每个 peer 最近一次成功拨号(载体+耗时),拓扑边标的数据源。
    // elapsed_ns 是后端 time.Duration 的纳秒,展示转 ms。
    peerDialMap() {
      const map = {};
      for (const rec of this.meshDiag?.dial_by_peer || []) {
        if (rec?.device_id) map[rec.device_id] = rec;
      }
      return map;
    },
    // 五类流量的当前链路(NET-04/NET-12 流量策略页,只读视图)。链路判据
    // 由后端从现有配置推导,改链路仍走 proxy_rules/fallback 的既有入口。
    trafficRows() {
      const raw = this.meshDiag?.traffic;
      if (!Array.isArray(raw)) return [];
      return raw.map((c) => ({
        id: typeof c?.id === 'string' ? c.id : '',
        name: typeof c?.name === 'string' ? c.name : '',
        link: typeof c?.link === 'string' ? c.link : '',
        detail: typeof c?.detail === 'string' ? c.detail : ''
      }));
    },
    trafficLinkKey() {
      const map = {
        cloud: 'mesh_trafficLinkCloud',
        direct: 'mesh_trafficLinkDirect',
        next_hop: 'mesh_trafficLinkNextHop',
        off: 'mesh_trafficLinkOff'
      };
      return (link) => map[link] || link;
    },
    // 状态条状态机:降级 > 加载 > 未配置 > 离线(兜底/无兜底) > 在线。
    // 「未装配」优先于离线——peers 空+不转发+无兜底时没有 mesh 可言,
    // 离线琥珀会误导用户去配兜底（§9.4 兜底是 mesh 出口的最后分支）。
    meshState() {
      if (this.statusFailed) {
        return 'degraded';
      }
      if (this.statusLoading || this.meshStatus === null) {
        return 'loading';
      }
      const peers = Array.isArray(this.meshStatus?.peers) ? this.meshStatus.peers : [];
      const fallbackArmed = this.configMesh.fallback.enable && Boolean(this.configMesh.fallback.next_hop);
      // punch 已开也算「已配置」(TODOS ⑤ 收口):peers 空+不转发+无兜底但打洞
      // 直连在跑时,离线/在线判定才反映真相——未配置灰态会误导用户去配兜底。
      const unconfigured = peers.length === 0 && !this.meshStatus.forward_enable
        && !this.meshStatus.punch_enable && !this.configMesh.fallback.enable;
      if (unconfigured) {
        return 'idle';
      }
      if (!this.runtimeOnline) {
        return fallbackArmed ? 'offlineFallback' : 'offline';
      }
      // 验收④(NET-02):兜底已开但下一跳 beacon 过期(>15s,beacon 3s 一次)
      // → 出口设备离线。优先于 online:此时本机 agent 在线,但出口断了,
      // 页面必须明确说出来——否则用户以为「开着兜底」就有网。
      if (fallbackArmed && this.exitDeviceOffline) {
        return 'exitOffline';
      }
      return 'online';
    },
    // 下一跳设备是否离线:按 beacon last_seen 判,不在 lan_peers 里(从未
    // 广播过)也视为离线。
    exitDeviceOffline() {
      const nextHop = String(this.configMesh.fallback?.next_hop || '');
      if (!nextHop) return false;
      const peer = this.lanPeers.find((p) => p?.device_id === nextHop);
      if (!peer) return true;
      const age = Math.floor(Date.now() / 1000) - Number(peer.last_seen_unix || 0);
      return age > 15;
    },
    statusLabel() {
      const map = {
        online: 'mesh_statusOnline',
        exitOffline: 'mesh_statusExitOffline',
        offlineFallback: 'mesh_statusOfflineFallback',
        offline: 'mesh_statusOffline',
        degraded: 'mesh_statusDegraded',
        idle: 'mesh_statusIdle',
        loading: 'mesh_loading'
      };
      return this.t(map[this.meshState] || 'mesh_loading');
    },
    statusIcon() {
      const map = {
        online: 'check_circle',
        exitOffline: 'router',
        offlineFallback: 'cloud_off',
        offline: 'cloud_off',
        degraded: 'error',
        idle: 'radio_button_unchecked',
        loading: 'progress_activity'
      };
      return map[this.meshState] || 'progress_activity';
    },
    statusPillClass() {
      if (this.meshState === 'online') {
        return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300';
      }
      if (this.meshState === 'offlineFallback' || this.meshState === 'offline' || this.meshState === 'degraded') {
        return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300';
      }
      if (this.meshState === 'exitOffline') {
        return 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-300';
      }
      return 'border-slate-200 bg-slate-50 text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400';
    },
    // —— G4/SPEC §10.3 两条仪表盘提示 ——
    // 依赖降级:mesh 有效启用（enable!==false,对齐后端三态 nil=true）而
    // ssh_ingress.enable 非 true → mesh 出口不会生效（F2 运行期降级
    // MeshEffectivelyEnabled 同口径）,卡片内提示。
    sshIngressOff() {
      return this.configMesh.enable !== false && this.config?.ssh_ingress?.enable !== true;
    },
    // 身份比对:与准入表（ssh_ingress.mesh_authorized_keys）尾注释不一致的
    // device_id 集合（数据源=归一化 peers 真值;全表无注释不提示）。
    deviceIdMismatches() {
      return listMeshDeviceIdMismatches(
        this.configMesh.peers,
        this.config?.ssh_ingress?.mesh_authorized_keys
      );
    },
    // —— 画布数据（§9.2）——
    // 连线徽标数据源 = customer.proxy_rules 真值（非 status 聚合）,
    // 与后端 splitMeshTail 同口径解析（MeshSettings.js 复刻）。
    meshRuleCounts() {
      return parseMeshRuleTargetCount(this.config?.proxy_rules);
    },
    meshRulesByPeer() {
      return listMeshRulesByPeer(this.config?.proxy_rules);
    },
    // 本机 device_id:status 聚合值缺失（加载中/降级）时退回占位 id——
    // 中心节点必须渲染,否则离线场景（正是最需要看拓扑的时候）画布只剩
    // 一圈孤立 peer、连线全丢。占位 id 不参与 canvasPeerIds 也不透传后端。
    selfDeviceId() {
      return String(this.meshStatus?.device_id || '').trim() || SELF_PLACEHOLDER_ID;
    },
    // peers:status 聚合（实时可达性）与配置 peers 取并集——配置有但对端未上报
    // 时仍应显示节点（灰灯）,不能因 aggregat 缺项而「配置了却看不见」。
    canvasPeerIds() {
      const ids = [];
      const push = (id) => {
        const value = String(id || '').trim();
        if (value && value !== this.selfDeviceId && !ids.includes(value)) {
          ids.push(value);
        }
      };
      const statusPeers = Array.isArray(this.meshStatus?.peers) ? this.meshStatus.peers : [];
      statusPeers.forEach((peer) => push(peer?.device_id));
      this.configMesh.peers.forEach((peer) => push(peer.device_id));
      return ids;
    },
    // 节点位置:持久化值优先,否则自动布局（本机居中 + peers 环形等分）
    canvasNodes() {
      const nodes = [];
      if (this.selfDeviceId) {
        // 本机位置固定存 SELF_POSITION_KEY:占位 id → 真 device_id 过渡时
        // 用户拖出来的位置不能丢（status 到达前后是同一张卡）。
        const pos = this.nodePositionOf(SELF_POSITION_KEY, CANVAS_WIDTH / 2, CANVAS_HEIGHT / 2);
        // LAN 监听口拼在副行尾部(模板 subtitle+info 同一 text 节点)——截断
        // 预算须扣除端口段,否则长 id + 端口仍溢出节点框(评审实锤)。
        const selfInfo = this.meshStatus?.lan_listen_port ? `:${this.meshStatus.lan_listen_port}` : '';
        nodes.push({
          deviceId: this.selfDeviceId,
          // 标题恒用「本机」文案:真 device_id 放副行截断展示,长 id 不撑破节点框
          title: this.t('mesh_nodeSelf'),
          // 副行=完整 device_id（占位态没有真 id,留空不渲染该行）
          subtitle: this.selfDeviceId === SELF_PLACEHOLDER_ID
            ? ''
            : truncateNodeText(this.selfDeviceId, Math.max(8, 24 - selfInfo.length)),
          info: selfInfo,
          x: pos.x,
          y: pos.y,
          stateColor: NODE_STATE_COLORS[this.meshState] || NODE_STATE_COLORS.idle,
          stateText: this.statusLabel,
          warnText: ''
        });
      }
      const peers = this.canvasPeerIds;
      // 椭圆环 (rx,ry) 按 168×60 节点卡重排（2026-11-19 节点卡扩容,评审后
      // 对 n=1..7 数值复验无压框,安全裕量:斜对角对中心 dy≥65/89,正交邻对
      // dx≥168）:≤4 档正东/西 peer 与中心卡同排,须 rx≥168 才不压框(ry=130
      // 让 n=3 斜对角 dy=65>60,120 会以 59.999 贴线假过);5-6 档 rx=200;
      // 7 档 rx=230（-38.6° peer 与正上 peer 错开同理,230 贴 x 钳位上限
      // 552）。ry 不得超过 146——再大正上/下 peer 会被 y 钳位(34/326)钉死
      // 贴边,反而与斜邻卡贴近。8+ peer 单环压框(旧 120×48 布局首个坏点同为
      // n=8,同病非回归),多环布局留待后续(TODOS 遗留账)。
      const ring = peers.length <= 4
        ? { rx: 190, ry: 130 }
        : peers.length <= 6
          ? { rx: 200, ry: 110 }
          : { rx: 230, ry: 110 };
      peers.forEach((peerId, index) => {
        const angle = -Math.PI / 2 + (2 * Math.PI * index) / Math.max(peers.length, 1);
        const autoX = CANVAS_WIDTH / 2 + ring.rx * Math.cos(angle);
        const autoY = CANVAS_HEIGHT / 2 + ring.ry * Math.sin(angle);
        const pos = this.nodePositionOf(peerId, autoX, autoY);
        // peer 状态:report 了=在线,否则灰（对端未上报）
        const reported = this.peerReported(peerId);
        const info = this.peerCanvasInfo(peerId);
        nodes.push({
          deviceId: peerId,
          title: truncateNodeText(peerId, 20),
          subtitle: info.addr ? truncateNodeText(info.addr, 24) : this.t('mesh_nodeAddrEmpty'),
          info: '',
          x: pos.x,
          y: pos.y,
          stateColor: reported ? NODE_STATE_COLORS.online : NODE_STATE_COLORS.idle,
          stateText: this.t(reported ? 'mesh_nodeStateOnline' : 'mesh_nodeStateUnreported'),
          // 分不清谁是谁的身份徽标:钉扎(host_key 空=fail-closed 不可用)/中继。
          // 徽标串不走 truncateNodeText 的字段级截断,这里统一截断兜底
          // （en 双徽标连串可达 30 字符,超 140px 文本预算;节点详情右栏有全量行）。
          warnText: truncateNodeText([
            !info.pinned ? this.t('mesh_nodeUnpinned') : '',
            !info.relay ? this.t('mesh_nodeRelayOff') : ''
          ].filter(Boolean).join(' · '), 26)
        });
      });
      return nodes;
    },
    // 连线:仅对「有 mesh 规则的 peer」绘制（规则数>0）
    canvasEdges() {
      const self = this.canvasNodes.find((node) => node.deviceId === this.selfDeviceId);
      if (!self) {
        return [];
      }
      const counts = this.meshRuleCounts;
      const edges = [];
      this.canvasNodes.forEach((node) => {
        if (node.deviceId === this.selfDeviceId) {
          return;
        }
        const count = counts[node.deviceId] || 0;
        if (!count) {
          return;
        }
        edges.push({
          peerId: node.deviceId,
          count,
          x1: self.x,
          y1: self.y,
          x2: node.x,
          y2: node.y,
          badgeX: (self.x + node.x) / 2,
          badgeY: (self.y + node.y) / 2
        });
      });
      return edges;
    },
    canvasHasEdges() {
      return this.canvasEdges.length > 0;
    },
    selectedPairRules() {
      if (!this.selectedPair) {
        return [];
      }
      return this.meshRulesByPeer.get(this.selectedPair) || [];
    },
    selectedNodeRules() {
      if (!this.selectedNode) {
        return [];
      }
      return this.meshRulesByPeer.get(this.selectedNode) || [];
    },
    // 节点被依赖计数:自环=入向引用数（规则目标==本机,即对端指回来的数）
    selectedNodeDependedBy() {
      if (!this.selectedNode) {
        return 0;
      }
      return this.meshRuleCounts[this.selectedNode] || 0;
    },
    // 右栏节点详情的 peer 身份行（地址/钉扎/状态;仅 peer,本机详情行不重复）
    selectedNodeIsPeer() {
      return Boolean(this.selectedNode) && this.selectedNode !== this.selfDeviceId;
    },
    selectedNodePeer() {
      return this.selectedNodeIsPeer ? this.peerCanvasInfo(this.selectedNode) : null;
    }
  },
  watch: {
    // 保存失败等动作结果类报错走全局弹窗(2026-11-17 定案);行内红条删除
    error: {
      immediate: true,
      handler(next) {
        if (next) {
          showErrorDialog(next);
        }
      }
    },
    config: {
      deep: true,
      handler(nextConfig) {
        this.form = this.formFromConfig(nextConfig);
        // I1(跨回合安全):配置回读到 ssh_ingress 已开即清「一并开启」意图——
        // 标志只置位不清零的话,「一并开启→保存→经 SSH 卡关掉 ssh→回 mesh 卡」
        // 后,陈旧标志经 save 守卫（enable!==true）会静默把 ssh_ingress.enable=
        // true 带进 patch,复活一个已关闭的 LAN 暴露面;且按钮被陈旧标志隐藏
        // （警告条在而按钮不在的 UI 不一致）。回读即清,两者一并治愈。
        if (nextConfig?.ssh_ingress?.enable === true) {
          this.sshIngressEnableIntent = false;
        }
      }
    },
    // 保存成功后重拉状态(幂等 GET):开关/链路现值随之刷新,
    // 「启用并保存后状态条当场过渡」同 ssh_ingress hostkey 先例。
    successMessage(message) {
      if (message) {
        this.loadMeshStatus();
        // NET-04 可配:链路切换保存后重拉 diag——traffic 字段是从配置推导的,
        // 不重拉徽标会停在切换前的状态(catch-all 已落盘但页面仍显示 cloud)。
        this.loadMeshDiag();
      }
    }
  },
  mounted() {
    this.loadRuntime();
    this.loadMeshStatus();
    this.loadLanPeers();
    this.loadMeshDiag();
    this.loadBridgeInbox();
    this.restoreNodePositions();
    // 全局 pointermove/up:拖拽跨出节点矩形仍跟手;卸载时移除（避免泄漏）
    this.boundPointerMove = (event) => this.onDragMove(event);
    this.boundPointerUp = () => this.endDrag();
    window.addEventListener('pointermove', this.boundPointerMove);
    window.addEventListener('pointerup', this.boundPointerUp);
  },
  beforeUnmount() {
    window.removeEventListener('pointermove', this.boundPointerMove);
    window.removeEventListener('pointerup', this.boundPointerUp);
  },
  methods: {
    // —— 画布位置持久（localStorage:device_id → {x,y}）——
    restoreNodePositions() {
      try {
        const raw = window.localStorage.getItem(NODE_POSITIONS_STORAGE_KEY);
        if (!raw) {
          return;
        }
        const parsed = JSON.parse(raw);
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          this.nodePositions = parsed;
        }
      } catch {
        // 解析失败/存储不可用:退回自动布局（不阻断渲染）
      }
    },
    persistNodePositions() {
      try {
        window.localStorage.setItem(NODE_POSITIONS_STORAGE_KEY, JSON.stringify(this.nodePositions));
      } catch {
        // 存储配额/隐私模式:位置不持久,不影响本次会话内拖拽
      }
    },
    nodePositionOf(deviceId, autoX, autoY) {
      const saved = this.nodePositions[deviceId];
      if (
        saved &&
        typeof saved === 'object' &&
        Number.isFinite(saved.x) &&
        Number.isFinite(saved.y)
      ) {
        return {
          x: this.clampX(saved.x),
          y: this.clampY(saved.y)
        };
      }
      return { x: this.clampX(autoX), y: this.clampY(autoY) };
    },
    // 收口:夹进画布可视区 + 取整（自动布局的三角值会带浮点尾巴,进 DOM 属性
    // 与 localStorage 都该是整数;NaN/非数一律退回左上角边界）
    clampX(x) {
      const value = Number(x);
      const safe = Number.isFinite(value) ? value : NODE_HALF_W + 4;
      return Math.round(Math.min(Math.max(safe, NODE_HALF_W + 4), CANVAS_WIDTH - NODE_HALF_W - 4));
    },
    clampY(y) {
      const value = Number(y);
      const safe = Number.isFinite(value) ? value : NODE_HALF_H + 4;
      return Math.round(Math.min(Math.max(safe, NODE_HALF_H + 4), CANVAS_HEIGHT - NODE_HALF_H - 4));
    },
    // 具名方法供测试直接调用（jsdom 不合成 pointer 事件）
    setNodePosition(deviceId, x, y) {
      const raw = String(deviceId || '').trim();
      if (!raw) {
        return;
      }
      // 本机节点（含占位 id 过渡态）统一落 SELF_POSITION_KEY
      const key = raw === this.selfDeviceId ? SELF_POSITION_KEY : raw;
      this.nodePositions = {
        ...this.nodePositions,
        [key]: { x: this.clampX(Number(x)), y: this.clampY(Number(y)) }
      };
      this.persistNodePositions();
    },
    // —— 拖拽（pointer 事件 → viewBox 坐标）——
    beginDrag(deviceId, event) {
      this.dragging = deviceId;
      // 阻止默认拖拽/文本选择,避免与点击选中撞车
      if (event && typeof event.preventDefault === 'function') {
        event.preventDefault();
      }
    },
    onDragMove(event) {
      if (!this.dragging) {
        return;
      }
      const svg = this.$el?.querySelector('[data-mesh-canvas]');
      if (!svg || typeof svg.getBoundingClientRect !== 'function') {
        return;
      }
      const rect = svg.getBoundingClientRect();
      if (!rect || !rect.width || !rect.height) {
        return; // jsdom 无布局:拖拽在测试外无意义,直接返回
      }
      const x = ((event.clientX - rect.left) / rect.width) * CANVAS_WIDTH;
      const y = ((event.clientY - rect.top) / rect.height) * CANVAS_HEIGHT;
      this.setNodePosition(this.dragging, x, y);
    },
    endDrag() {
      this.dragging = null;
    },
    // —— 选中（点连线=节点对详情;点节点=节点详情;互斥）——
    selectPair(peerId) {
      this.selectedPair = this.selectedPair === peerId ? '' : peerId;
      this.selectedNode = '';
    },
    selectNode(deviceId) {
      this.selectedNode = this.selectedNode === deviceId ? '' : deviceId;
      this.selectedPair = '';
    },
    peerReported(deviceId) {
      const statusPeers = Array.isArray(this.meshStatus?.peers) ? this.meshStatus.peers : [];
      return statusPeers.some((peer) => String(peer?.device_id || '') === deviceId);
    },
    // 节点卡/详情面板的 peer 身份信息（2026-11-19 节点卡扩容改版）：
    // 配置 peers（表单真值）优先，status 聚合兜底；addr 依次取 lan_addrs 首项
    // → beacon 候选（本机 LAN 发现/聚合 lan_peers 按 device_id 匹配）。
    // pinned=host_key 非空（fail-closed：空=该 peer 不可用）；relay 缺省=true。
    peerCanvasInfo(deviceId) {
      const configPeers = Array.isArray(this.configMesh?.peers) ? this.configMesh.peers : [];
      const statusPeers = Array.isArray(this.meshStatus?.peers) ? this.meshStatus.peers : [];
      const record = configPeers.find((peer) => peer.device_id === deviceId)
        || statusPeers.find((peer) => String(peer?.device_id || '') === deviceId);
      const lanAddr = Array.isArray(record?.lan_addrs)
        ? record.lan_addrs.map((addr) => String(addr || '').trim()).find(Boolean)
        : '';
      const beaconAddr = (candidates) => (Array.isArray(candidates) ? candidates : [])
        .filter((peer) => String(peer?.device_id || '') === deviceId)
        .map((peer) => String(peer?.addr || '').trim())
        .find(Boolean);
      return {
        addr: lanAddr || beaconAddr(this.lanPeers) || beaconAddr(this.meshStatus?.lan_peers) || '',
        pinned: Boolean(String(record?.host_key || '').trim()),
        relay: record ? record.relay !== false : true
      };
    },
    // —— G4/SPEC §10.3 ——
    // 「一并开启」一层确认（RulesSettings clearKnownHosts 的 window.confirm
    // 既有形态;confirm 不可用的环境直接视为确认,与该先例同口径）:确认→落
    // 意图标志随下次整体保存提交;取消→什么都不改。
    confirmEnableSshIngress() {
      if (typeof window !== 'undefined' && typeof window.confirm === 'function') {
        if (!window.confirm(this.t('mesh_sshEnableTogether'))) {
          return;
        }
      }
      this.sshIngressEnableIntent = true;
    },
    peerDeviceMismatched(deviceId) {
      return this.deviceIdMismatches.includes(deviceId);
    },
    formFromConfig(config) {
      const mesh = normalizeMeshConfig(config?.mesh);
      return {
        // 密钥输入位(G3/SPEC §13.3.4):现值从配置回填——「填→保存→刷新仍在」
        // 的读侧(刷新=props.config 更新,watch 深度重建表单)。缺键渲染空串。
        privateKey: mesh.private_key || '',
        keyPassphrase: mesh.key_passphrase || '',
        // 打洞直连(transfer-punch-stun):punch 开关与 STUN 列表的编辑源恒是
        // configMesh(归一化出口)——status 的 stun_servers 只是显示参考,绝不
        // 预填(固化显式列表=失去跟随默认档演进能力);空列表渲染空 textarea。
        punchEnable: mesh.punch_enable === true,
        // 公网直连声明(punch-public-peer):public_listen 开关与 punch 开关同
        // 编辑源口径(configMesh 归一化出口,缺键=false 默认关)。
        publicListen: mesh.public_listen === true,
        stunServersText: mesh.stun_servers.join('\n'),
        // peer 行:整行拷贝(device_id/lan_addrs/relay 只作透传底座,行内仅
        // host_key 可编辑);无 host_key 的 peer 行也渲染(空输入位)
        peerRows: mesh.peers.map((peer) => ({ ...peer, host_key: peer.host_key || '' }))
      };
    },
    // —— runtime 在线态（GET /api/agent/status;runtimeOnline 既有模式）——
    // 拉取失败保持乐观 true:若本地 API 整体不可达,mesh status 也会失败,
    // 降级态优先呈现,不会误报「确认离线」。
    async loadRuntime() {
      try {
        const status = await getAgentStatus();
        this.runtimeOnline = !status?.runtime ? true : Boolean(status.runtime.online);
      } catch {
        this.runtimeOnline = true;
      }
    },
    // —— mesh 状态聚合（GET /api/mesh/status;失败=降级态琥珀+提示）——
    async loadMeshStatus() {
      this.statusLoading = true;
      this.statusFailed = false;
      try {
        this.meshStatus = await getMeshStatus();
      } catch {
        this.meshStatus = null;
        this.statusFailed = true;
      } finally {
        this.statusLoading = false;
      }
    },
    // —— LAN 发现候选(GET /api/mesh/lan_peers,任务 10b 打通)——
    // 只读拉取,失败静默空表(发现是增益面,不打断卡片其余功能);addr/
    // cert_fingerprint 由 agent 侧 beacon 提供 (来源 IP+报文端口/本机 ssh
    // 入口 host key 指纹),指纹空=对端未配 SSH 入口,不可钉扎(诚实降级)。
    async loadLanPeers() {
      this.lanPeersLoading = true;
      try {
        const body = await getMeshLanPeers();
        this.lanPeers = Array.isArray(body?.peers) ? body.peers : [];
      } catch {
        this.lanPeers = [];
      } finally {
        this.lanPeersLoading = false;
      }
    },
    // —— 诊断(GET /api/mesh/diag;NET-09「为什么没用这条路径」)——
    // 只读拉取 last_dial(逐载体 used/failed/skipped/not_reached/absent 与
    // 原因)与 relay_wired。失败静默:诊断是增益面,不打断卡片其余功能。
    async loadMeshDiag() {
      this.meshDiagLoading = true;
      try {
        this.meshDiag = await getMeshDiag();
      } catch {
        this.meshDiag = null;
      } finally {
        this.meshDiagLoading = false;
      }
    },
    // 载体状态徽标配色:used 绿、failed 红、其余(未尝试/未装配/跳过)灰。
    dialStatusClass(status) {
      const neutral =
        'border-slate-200 bg-slate-50 text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400';
      const map = {
        used: 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300',
        failed: 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300'
      };
      return map[status] || neutral;
    },
    // 流量链路徽标配色:云端蓝、直连绿、下一跳紫、未启用灰。
    trafficLinkClass(link) {
      const map = {
        cloud: 'border-sky-200 bg-sky-50 text-sky-700 dark:border-sky-500/30 dark:bg-sky-500/10 dark:text-sky-300',
        direct:
          'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300',
        next_hop:
          'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-500/30 dark:bg-violet-500/10 dark:text-violet-300'
      };
      return (
        map[link] ||
        'border-slate-200 bg-slate-50 text-slate-500 dark:border-slate-700 dark:bg-slate-900/40 dark:text-slate-400'
      );
    },
    // NET-04 可配:切换设备互访链路并经整体保存通道提交。direct 为每个
    // 已配置 peer 补 catch-all mesh 规则;cloud 删掉全部 mesh 规则。多 peer
    // 时全部切(策略页是类别级开关,逐 peer 的细调仍在拓扑/规则页)。
    togglePeerLink() {
      const peerRow = this.trafficRows.find((row) => row.id === 'peer');
      if (!peerRow) {
        return;
      }
      const target = peerRow.link === 'direct' ? 'cloud' : 'direct';
      let next = Array.isArray(this.config?.proxy_rules) ? [...this.config.proxy_rules] : [];
      if (target === 'direct') {
        for (const peer of this.configMesh.peers) {
          next = togglePeerMeshLink(next, peer.device_id, 'direct');
        }
      } else {
        for (const peer of this.configMesh.peers) {
          next = togglePeerMeshLink(next, peer.device_id, 'cloud');
        }
      }
      this.$emit('save', { ...(this.config || {}), proxy_rules: next });
    },
    // LAN 候选一键入表(任务 10b 打通):push 进 form.peerRows,随下次整体
    // 保存带出(整份 canonical 铁律——不单独发请求);host_key 直填对端指纹
    // (钉扎即用户显式动作,no-TOFU 延续)。已配置/不可钉扎的候选按钮不可点。
    addLanPeer(row) {
      if (!row || row.configured || !row.pinnable || !row.addr) {
        return;
      }
      if (typeof row.cert_fingerprint !== 'string' || !row.cert_fingerprint.startsWith('SHA256:')) {
        return; // 双保险:非指纹形态(如攻击者公钥行)不得入表钉扎
      }
      if (this.form.peerRows.some((peer) => peer.device_id === row.device_id)) {
        return;
      }
      this.form.peerRows.push({
        device_id: row.device_id,
        lan_addrs: [row.addr],
        host_key: row.cert_fingerprint
      });
    },

    // 搭桥(NET-02 优化 A):发签名请求给对方。approved → 服务端已钉扎 +
    // next_hop,刷新状态即可;pending → 等对方批准,提示用户。失败原样展示。
    // 搭桥是两段式:C 发请求 → B 批准 → C 再发一次拿 approved 才钉扎。
    // pending 后自动轮询(3s × 20 = 60s),不让用户再点一次「搭桥」。
    async bridgeTo(row) {
      if (!row || !row.pinnable || !row.addr || this.bridging) {
        return;
      }
      this.bridging = row.device_id;
      this.bridgeNotice = '';
      try {
        let res = await applyMeshBridge(row);
        let attempts = 0;
        while (res?.state === 'pending' && attempts < 20) {
          this.bridgeNotice = this.t('mesh_bridgePending');
          this.bridgeNoticeKind = 'info';
          await new Promise((resolve) => setTimeout(resolve, 3000));
          attempts += 1;
          res = await applyMeshBridge(row);
        }
        if (res?.state === 'approved') {
          this.bridgeNotice = this.t('mesh_bridgeApproved');
          this.bridgeNoticeKind = 'ok';
          // 服务端已钉扎 + 设 next_hop:刷新只读状态让状态条/peers 表对账
          await this.loadMeshStatus();
          await this.loadLanPeers();
        } else if (res?.state === 'pending') {
          this.bridgeNotice = this.t('mesh_bridgePendingTimeout');
          this.bridgeNoticeKind = 'info';
        } else if (res?.state === 'rejected') {
          this.bridgeNotice = this.t('mesh_bridgeRejected');
          this.bridgeNoticeKind = 'info';
        } else {
          this.bridgeNotice = String(res?.state || 'unknown');
          this.bridgeNoticeKind = 'info';
        }
      } catch (error) {
        this.bridgeNotice = `${this.t('mesh_bridgeFailed')}: ${error?.message || error}`;
        this.bridgeNoticeKind = 'info';
      } finally {
        this.bridging = '';
      }
    },

    // 入号(NET-02 §4 第三步):经出口设备完成登录。成功 → 刷新登录态;
    // B 无 session(409)/超时/拒绝 → 提示,前端回落到既有扫码登录。
    async enrollVia(row) {
      if (!row || !row.pinnable || !row.addr || this.bridging) {
        return;
      }
      this.bridging = row.device_id;
      this.enrollNotice = '';
      try {
        const res = await enrollViaMeshBridge(row);
        if (res?.username) {
          this.enrollNotice = '';
          await useAuthStore().restoreAuthSession();
          await this.loadMeshStatus();
          await this.loadLanPeers();
        }
      } catch (error) {
        const msg = String(error?.message || error);
        this.enrollNotice = msg.includes('no website session')
          ? this.t('mesh_enrollNoSession')
          : msg.includes('timed out')
            ? this.t('mesh_enrollTimeout')
            : `${this.t('mesh_enrollFailed')}: ${msg}`;
      } finally {
        this.bridging = '';
      }
    },

    async loadBridgeInbox() {
      this.bridgeInboxLoading = true;
      this.bridgeInboxError = false;
      try {
        const body = await getMeshBridgeRequests();
        this.bridgeInbox = Array.isArray(body?.requests) ? body.requests : [];
      } catch {
        this.bridgeInbox = [];
        this.bridgeInboxError = true;
      } finally {
        this.bridgeInboxLoading = false;
      }
    },

    async revokeBridge(req) {
      if (!req || req.state !== 'approved' || this.bridgeDeciding) {
        return;
      }
      this.bridgeDeciding = req.device_id;
      try {
        await revokeMeshBridge(req.device_id);
      } finally {
        await this.loadBridgeInbox();
        this.bridgeDeciding = '';
      }
    },

    async decideBridge(req, approve) {
      if (!req || req.state !== 'pending' || this.bridgeDeciding) {
        return;
      }
      this.bridgeDeciding = req.device_id;
      try {
        await decideMeshBridge(req.device_id, approve);
        await this.loadBridgeInbox();
      } catch {
        // 表态失败:留在原态,刷新一次对账服务端真值
        await this.loadBridgeInbox();
      } finally {
        this.bridgeDeciding = '';
      }
    },

    // 提交载荷:整配置透传 + mesh 覆盖（ModelMappingSettings/SshIngressSettings
    // 同款）。恒产出显式布尔（normalizeMeshConfig 三态→显式,防保存 200 但
    // 永不落盘）;peers/max_hops/开关等未编辑字段经归一化规整透传（Task 3
    // 画布接管编辑前,卡片不丢配置现值）。
    save() {
      const mesh = normalizeMeshConfig({
        ...(this.config?.mesh && typeof this.config.mesh === 'object' ? this.config.mesh : {}),
        // 密钥表单值（G3/SPEC §13.3.4）:节点私钥/口令与 peers 行内 host_key 进入
        // 载荷;空串经归一化不落键（G1 省缺）,撤销意图由 SettingsPage G2 清空块
        // 显式带出空串,后端 deep-merge 才会真正清掉旧值——三段接力缺一不可。
        private_key: String(this.form.privateKey ?? ''),
        key_passphrase: String(this.form.keyPassphrase ?? ''),
        // 打洞直连(transfer-punch-stun):开关布尔与 STUN 列表(每行一条)随表单
        // 带出;split 后交 normalizeMeshConfig 归一(TrimSpace/剔空行),未编辑时
        // 与现值等价 → 父层 diff 为零不进 patch(空列表=回默认档的显式意图经
        // 数组整体替换分支带出 [])。
        punch_enable: this.form.punchEnable === true,
        // 公网直连声明(punch-public-peer):开关布尔随表单带出,归一化产出显式
        // 布尔;未编辑时与现值等价 → 不进 patch(与 punch_enable 同族口径)。
        public_listen: this.form.publicListen === true,
        stun_servers: String(this.form.stunServersText ?? '').split('\n'),
        // peers 以表单行为准（行内 host_key 编辑值必须带出）;未编辑字段整行透传
        peers: this.form.peerRows.map((row) => ({ ...row }))
      });
      // fallback 编辑权已挪至代理设置「平台流量代理」卡(2026-11-15):
      // PlatformProxySettings 是 fallback 的唯一 UI 写者。本卡载荷透传保存态
      // fallback 现值(上方 config.mesh 展开已携带,经归一化保持显式布尔)——
      // 不编辑 → 与现值 diff 为零 → 不进 patch → 后端 deep-merge preserve。
      // ⚠️ 不能省缺该键:父层 buildCustomerSavePatch 是顶层浅合并+归一化链,
      // 载荷缺键会在父层被归一化成默认值,diff 出 enable:false 反把开关打关
      // (全量快照契约,与 peers/密钥同族)。
      this.$emit('save', this.savePayload(mesh));
    },
    // 整体保存载荷（整配置透传 + mesh 覆盖）之上的 G4 附加:「一并开启」确认
    // 后的意图随整体保存带出——ssh_ingress 段原样透传仅翻转 enable（port/
    // authorized_keys 等不动）,父层递归 diff 只会把 enable 进 patch;不单独
    // 发请求。已启用则意图空转（幂等）。
    savePayload(mesh) {
      const payload = {
        ...(this.config || {}),
        mesh
      };
      if (this.sshIngressEnableIntent && this.config?.ssh_ingress?.enable !== true) {
        payload.ssh_ingress = {
          ...(this.config?.ssh_ingress && typeof this.config.ssh_ingress === 'object' ? this.config.ssh_ingress : {}),
          enable: true
        };
      }
      return payload;
    }
  }
};
</script>
