// mermaid 围栏渲染(2026-11-28 方案A:进程内渲染 + 子树专用消毒)。设计要点:
// - 动态 import('mermaid'):仅首个 mermaid 围栏出现才加载(vite 自动分包),
//   仪表盘主 chunk 零增量;加载失败回滚 loadPromise 允许下次重试。
// - securityLevel:'strict':禁 HTML label 与事件交互,渲染产物不含脚本面,
//   与下方子树消毒构成双防线;suppressErrorRendering 防失败时向 body 注入
//   错误图。startOnLoad:false——渲染时机完全由 ChatMarkdown enhance 驱动。
// - 主题:跟随 useTheme 的 .dark 全局态(dark→'dark',亮→'default');主题
//   变化时重初始化(initialize 幂等合并)并按「主题\0源码」缓存键重渲染。
// - 消毒:主管线(chatMarkdown.js)FORBID_TAGS:['style'] 会剥裂 SVG,故本
//   模块用子树专用白名单(svg profile + 放行 style 标签/属性;显式禁
//   foreignObject/script/image 等),不放宽主管线;消毒后再正则加固:CSS 内
//   url() 仅保留片段引用 url(#id)(箭头 marker 依赖它),其余置 none、@import
//   一律剥——SVG 样式里的远程 url() 是信标外传通道,与聊天图片「限同源」
//   同一威胁模型,而 DOMPurify 对 CSS 文本内合法 http url 不做同源限制。
// - 缓存:成功/失败都记(Map 保序,上限裁剪最旧)。流式重渲染同源码直接命中
//   缓存(微任务级,无闪烁);半截围栏的解析失败也入缓存,闭合后源码变化自然
//   绕开失败键。同一源码多气泡复用同一 SVG:产物 id 冲突但几何一致,无视觉
//   影响。
// - 测试面:jsdom 无布局 API,mermaid 真渲染不可单测(靠 e2e/手测);单测
//   覆盖:消毒白名单/url 加固/缓存键/主题重初始化/失败回退。
import DOMPurify from 'dompurify';

// 超长源码拒绝解析(病态输入防线;真实图表远小于此)。
const MAX_SOURCE_LEN = 60000;
// 缓存上限:超出按插入序淘汰最旧(流式增长的前缀失败键是主要膨胀源)。
const CACHE_LIMIT = 100;

let mermaidApi = null;
let loadPromise = null;
let initializedTheme = '';
let renderSeq = 0;
const svgCache = new Map(); // key: `${theme}\u0000${source}` → { ok, svg?, error? }

function currentMermaidThemeMode() {
  const el = typeof document !== 'undefined' ? document.documentElement : null;
  return el && el.classList.contains('dark') ? 'dark' : 'light';
}

function loadMermaid() {
  if (!loadPromise) {
    loadPromise = import('mermaid').then((mod) => {
      mermaidApi = mod.default;
      return mermaidApi;
    }).catch((err) => {
      loadPromise = null; // 允许下次重试
      const wrapped = new Error(`mermaid-load-failed: ${err && err.message ? err.message : err}`);
      throw wrapped;
    });
  }
  return loadPromise;
}

// 主题变化时重初始化(mermaid.initialize 幂等合并,重复调用安全)。
async function ensureMermaid() {
  const mermaid = await loadMermaid();
  const themeMode = currentMermaidThemeMode();
  if (initializedTheme !== themeMode) {
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      suppressErrorRendering: true,
      theme: themeMode === 'dark' ? 'dark' : 'default',
    });
    initializedTheme = themeMode;
  }
  return mermaid;
}

// 子树专用消毒白名单。注意两点:① mermaid 产物必需 <style>(主题 CSS)与
// style 属性,均显式放行;② DOMPurify 默认 FORBID_CONTENTS 含 style(会剥
// 掉 CSS 文本),这里显式给出除 style 外的同一清单。
export function sanitizeMermaidSvg(svg) {
  const clean = DOMPurify.sanitize(String(svg || ''), {
    USE_PROFILES: { svg: true, svgFilters: true },
    ADD_TAGS: ['style'],
    ADD_ATTR: ['style'],
    FORBID_TAGS: ['foreignObject', 'script', 'iframe', 'form', 'image'],
    FORBID_CONTENTS: ['annotation', 'audio', 'colgroup', 'desc', 'foreignobject',
      'head', 'iframe', 'math', 'mi', 'mn', 'mo', 'ms', 'mtext', 'noembed',
      'noframes', 'noscript', 'plaintext', 'script', 'template', 'title', 'xmp'],
  });
  if (!clean) return '';
  // CSS 内容加固:url() 仅保留片段引用 url(#id);@import 一律剥。纯删除/
  // 置 none 的替换不会引入新内容。
  return clean
    .replace(/url\(\s*(['"]?)\s*(?!#)[^)'"]*\1\s*\)/gi, 'none')
    .replace(/@import[^;]*;?/gi, '');
}

// 源码 → 消毒后的 SVG。返回 { ok, svg?, error? };任何失败(加载/解析/消毒)
// 都回退 { ok:false },调用方(ChatMarkdown enhance)保留源码块形态。
export async function renderMermaid(source) {
  const src = String(source ?? '').trim();
  if (!src) return { ok: false, error: 'empty' };
  if (src.length > MAX_SOURCE_LEN) return { ok: false, error: 'too-large' };
  const key = `${currentMermaidThemeMode()}\u0000${src}`;
  if (svgCache.has(key)) return svgCache.get(key);
  let result;
  try {
    const mermaid = await ensureMermaid();
    // id 唯一性:mermaid 产物内 marker/箭头引用按此 id 加前缀,并发渲染用
    // 自增序号防撞。
    const { svg } = await mermaid.render(`chat-mmd-${++renderSeq}`, src);
    const safe = sanitizeMermaidSvg(svg);
    result = safe ? { ok: true, svg: safe } : { ok: false, error: 'sanitize-empty' };
  } catch (err) {
    const msg = err && err.message ? String(err.message) : 'render-failed';
    result = { ok: false, error: msg };
    // 模块加载失败(网络抖动)不入缓存:留出下次重试路径;解析/消毒失败才
    // 缓存(流式半截源码反复重试纯浪费)。
    if (String(msg).startsWith('mermaid-load-failed')) return result;
  }
  svgCache.set(key, result);
  if (svgCache.size > CACHE_LIMIT) {
    const oldest = svgCache.keys().next().value;
    svgCache.delete(oldest);
  }
  return result;
}
