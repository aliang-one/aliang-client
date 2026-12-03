// 远程协助观看页 rrweb 事件资产 URL 归一(P2 修复批 F4)。
//
// 背景(审计 major:资产 URL 绝对化):rrweb record 在采集侧把 src/href/
// style/srcset 以采集文档为基**绝对化**——采集文档是 admin 控制台 origin 的
// 镜像 iframe(/assist/<id>/service/…),快照里根本不存在相对 URL。spec §8.3
// 「两端同构即可解析」的前提在序列化层即被抵消:观看端浏览器跨站拉取控制台
// 无凭据必失败(字体强制 CORS、代理要 admin 身份)→ 图标退字面词、图片裂图。
//
// 方案:观看端注入前把「采集 origin + 代理前缀」的 URL 归一到观看端本机同名
// 代理路径(/assist/service/,设备 core routes.go 同构代理)——纯数据变换,
// 不碰 rrweb;采集上下文(origin+id 段)从 Meta 事件 data.href 提取(rrweb
// Meta 必带 href,且先于一切增量)。跨 origin 非采集前缀(第三方 CDN)不动。

// 采集代理路径形态:/assist/<seg>/service/(seg=会话/设备 id 段,观看端不
// 需要知道它的值——归一只保留 service/ 之后的部分)。
const COLLECTOR_PREFIX_RE = /^(\/assist\/[^/]+\/service\/)(.*)$/;

// collectorFromMeta 从 Meta 事件提取采集上下文 { origin, prefix }。
// data.href 缺失/不可解析/非该形态(裸录制、无代理挂载)→ null,调用方据此
// 跳过归一(原样注入,现状不劣化)。
export function collectorFromMeta(ev) {
  const href = ev?.data?.href;
  if (typeof href !== 'string' || !href) return null;
  let url;
  try {
    url = new URL(href);
  } catch (_) {
    return null;
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
  const m = COLLECTOR_PREFIX_RE.exec(url.pathname);
  if (!m) return null;
  return { origin: url.origin, prefix: m[1] };
}

// normalizeAssetUrl 单值归一:匹配「origin+prefix」→ 本机 /assist/service/。
// 不匹配(相对 URL/跨 origin 第三方/别的路径)原样返回。
export function normalizeAssetUrl(url, collector) {
  if (!collector || typeof url !== 'string' || !url) return url;
  const prefix = collector.origin + collector.prefix;
  if (url.startsWith(prefix)) {
    return '/assist/service/' + url.slice(prefix.length);
  }
  return url;
}

// normalizeSrcset srcset 逐项归一(逗号分隔,每项「URL [descriptor]」)。
export function normalizeSrcset(value, collector) {
  if (!collector || typeof value !== 'string' || !value) return value;
  return value
    .split(',')
    .map((part) => {
      const trimmed = part.trim();
      if (!trimmed) return '';
      const sp = trimmed.indexOf(' ');
      if (sp === -1) return normalizeAssetUrl(trimmed, collector);
      return normalizeAssetUrl(trimmed.slice(0, sp), collector) + trimmed.slice(sp);
    })
    .join(', ');
}

// URL 承载属性名(节点 attributes 对象与增量 attributes 同族);style 是
// 独立键(CSS 文本),srcset 特判逐项。
const URL_ATTR_KEYS = new Set(['src', 'href', 'poster', 'xlink:href']);
const SRCSET_KEYS = new Set(['srcset', 'imagesrcset']);

function normalizeAttrMap(attrs, collector) {
  if (!attrs || typeof attrs !== 'object') return;
  for (const key of Object.keys(attrs)) {
    const v = attrs[key];
    if (typeof v !== 'string' || !v) continue;
    const lower = key.toLowerCase();
    if (URL_ATTR_KEYS.has(lower)) {
      attrs[key] = normalizeAssetUrl(v, collector);
    } else if (SRCSET_KEYS.has(lower)) {
      attrs[key] = normalizeSrcset(v, collector);
    } else if (lower === 'style') {
      attrs[key] = normalizeCssText(v, collector);
    }
  }
}

// normalizeCssText CSS 文本级归一:url(...) 内的采集 URL 替换为相对路径
// (@font-face src、background 等)。字符串级替换足够(不做 CSS AST)——
// url() 内的值按 CSS 规范不加未转义括号,引号形态双/单/裸三种都覆盖。
export function normalizeCssText(css, collector) {
  if (!collector || typeof css !== 'string' || !css) return css;
  const root = collector.origin + collector.prefix;
  if (!css.includes(collector.origin)) return css;
  // 三种引号形态 + 裸值;replace 字符串字面量形态(URL 不含正则元字符风险
  // 低,但 origin/prefix 由 URL 解析而来,稳妥起见全部用 split/join)。
  let out = css;
  for (const wrapped of [`"${root}"`, `'${root}'`, `(${root}`, root]) {
    while (out.includes(wrapped)) {
      out = out.replace(wrapped, wrapped === root ? '/assist/service/' : wrapped.slice(0, -root.length) + '/assist/service/');
    }
  }
  // 兜底:剩余的 origin 残留(不带前缀形态)剥 origin。
  while (out.includes(collector.origin + '/')) {
    out = out.replace(collector.origin + '/', '/');
  }
  return out;
}

// normalizeRrEvent 就地归一一条 rrweb 事件(Meta 不动——href 是采集上下文
// 真源;FullSnapshot 递归节点树;增量按 type 分派)。返回同一对象(帧体积
// 大,避免拷贝)。
export function normalizeRrEvent(ev, collector) {
  if (!ev || !collector) return ev;
  if (ev.type === 2) {
    // FullSnapshot:data.node 递归(attributes/style/childNodes)。
    normalizeNode(ev.data?.node, collector);
    return ev;
  }
  if (ev.type === 3) {
    // 增量:Mutation(0) 的 adds/removes/texts/attributes 携带新值;
    // attributes(source 0 的 data.attributes)与 style 表同理。
    const d = ev.data;
    if (!d) return ev;
    if (d.source === 0) {
      for (const add of d.adds || []) {
        normalizeNode(add.node, collector);
      }
      for (const t of d.texts || []) {
        if (typeof t?.value === 'string') {
          // 文本节点不承载 URL(除非 style 标签内联 CSS 文本)。style 元素
          // 的文本走这里:按 CSS 文本归一,普通文本包含采集 origin 的概率
          // 极低且误替换无害(剥 origin 变相对路径)。
          t.value = normalizeCssText(t.value, collector);
        }
      }
      for (const a of d.attributes || []) {
        if (a?.attributes) normalizeAttrMap(a.attributes, collector);
      }
      return ev;
    }
    if (d.source === 1 || d.source === 2 || d.source === 3 || d.source === 4 || d.source === 5) {
      return ev; // 鼠标/触摸/滚动/resize/input 不承载 URL
    }
    // 其余增量形态(未知)保守跳过。
    return ev;
  }
  return ev;
}

function normalizeNode(node, collector) {
  if (!node || typeof node !== 'object') return;
  if (node.attributes) normalizeAttrMap(node.attributes, collector);
  if (node.style) normalizeAttrMap(node.style, collector);
  // style 元素(节点类型 2 且 tagName style)的 textContent 是 CSS 文本。
  if (node.type === 2 && typeof node.textContent === 'string' && node.textContent) {
    const tag = String(node.tagName || '').toLowerCase();
    if (tag === 'style') {
      node.textContent = normalizeCssText(node.textContent, collector);
    }
  }
  for (const child of node.childNodes || []) {
    normalizeNode(child, collector);
  }
}
