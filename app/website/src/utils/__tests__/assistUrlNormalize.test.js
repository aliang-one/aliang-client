// 远程协助观看页资产 URL 归一单元测试(P2 修复批 F4)。
import { describe, it, expect } from 'vitest';
import {
  collectorFromMeta,
  normalizeAssetUrl,
  normalizeSrcset,
  normalizeCssText,
  normalizeRrEvent,
} from '../assistUrlNormalize';

const COLLECTOR = { origin: 'https://console.example.com', prefix: '/assist/sess42/service/' };

function metaEvent(href) {
  return { type: 4, timestamp: 1, data: { href, width: 1280, height: 800 } };
}

describe('collectorFromMeta', () => {
  it('标准采集 URL 提取 origin+prefix', () => {
    expect(collectorFromMeta(metaEvent('https://console.example.com/assist/sess42/service/dashboard'))).toEqual(COLLECTOR);
  });

  it('嵌套 id 段(含点/横线)同样提取', () => {
    expect(collectorFromMeta(metaEvent('https://c.io/assist/dev-9.x/service/'))).toEqual({
      origin: 'https://c.io',
      prefix: '/assist/dev-9.x/service/',
    });
  });

  it('非 /assist/<seg>/service/ 形态(裸页/根路径)返回 null', () => {
    expect(collectorFromMeta(metaEvent('https://c.io/dashboard'))).toBeNull();
    expect(collectorFromMeta(metaEvent('https://c.io/assist/service/x'))).toBeNull(); // 缺 id 段
  });

  it('无 href/非 http(s)/不可解析 → null', () => {
    expect(collectorFromMeta(metaEvent(undefined))).toBeNull();
    expect(collectorFromMeta(metaEvent('about:blank'))).toBeNull();
    expect(collectorFromMeta(metaEvent('::not-a-url::'))).toBeNull();
    expect(collectorFromMeta({ type: 4, data: {} })).toBeNull();
  });
});

describe('normalizeAssetUrl', () => {
  it('采集前缀 → 本机 /assist/service/', () => {
    expect(
      normalizeAssetUrl('https://console.example.com/assist/sess42/service/assets/logo.svg', COLLECTOR),
    ).toBe('/assist/service/assets/logo.svg');
  });

  it('相对 URL/跨 origin/别的路径 原样返回', () => {
    expect(normalizeAssetUrl('/assets/local.svg', COLLECTOR)).toBe('/assets/local.svg');
    expect(normalizeAssetUrl('https://cdn.example.com/x.png', COLLECTOR)).toBe('https://cdn.example.com/x.png');
    expect(normalizeAssetUrl('https://console.example.com/other/x', COLLECTOR)).toBe('https://console.example.com/other/x');
  });

  it('collector=null 恒等', () => {
    const u = 'https://console.example.com/assist/sess42/service/a.js';
    expect(normalizeAssetUrl(u, null)).toBe(u);
  });
});

describe('normalizeSrcset', () => {
  it('多值逐项归一,descriptor 保留', () => {
    expect(
      normalizeSrcset(
        'https://console.example.com/assist/sess42/service/a.png 1x, https://console.example.com/assist/sess42/service/b.png 2x',
        COLLECTOR,
      ),
    ).toBe('/assist/service/a.png 1x, /assist/service/b.png 2x');
  });
  it('null collector 恒等', () => {
    const v = 'https://x/a.png 1x';
    expect(normalizeSrcset(v, null)).toBe(v);
  });
});

describe('normalizeCssText', () => {
  it('url() 三种引号形态 + 裸值归一', () => {
    const root = 'https://console.example.com/assist/sess42/service';
    const css = `@font-face{src:url("${root}/fonts.f.woff2")} .b{background:url('${root}/i.png')} .c{background:url(${root}/r.svg)}`;
    const out = normalizeCssText(css, COLLECTOR);
    expect(out).not.toContain('console.example.com');
    expect(out).toContain('url("/assist/service/fonts.f.woff2")');
    expect(out).toContain("url('/assist/service/i.png')");
    expect(out).toContain('url(/assist/service/r.svg)');
  });
  it('不含采集 origin 的 CSS 原样返回', () => {
    const css = 'body{background:url(/local.png)}';
    expect(normalizeCssText(css, COLLECTOR)).toBe(css);
  });
});

describe('normalizeRrEvent', () => {
  it('FullSnapshot 节点树递归:attributes/style/style 元素 textContent', () => {
    const ev = {
      type: 2,
      data: {
        node: {
          type: 0,
          attributes: {
            src: 'https://console.example.com/assist/sess42/service/img.png',
            srcset: 'https://console.example.com/assist/sess42/service/a.png 1x',
          },
          childNodes: [
            {
              type: 2,
              tagName: 'style',
              textContent: `@font-face{src:url("https://console.example.com/assist/sess42/service/f.woff2")}`,
            },
            { type: 1, attributes: { style: `background:url('https://console.example.com/assist/sess42/service/x.png')` } },
          ],
        },
      },
    };
    normalizeRrEvent(ev, COLLECTOR);
    expect(ev.data.node.attributes.src).toBe('/assist/service/img.png');
    expect(ev.data.node.attributes.srcset).toBe('/assist/service/a.png 1x');
    expect(ev.data.node.childNodes[0].textContent).toContain('/assist/service/f.woff2');
    expect(ev.data.node.childNodes[1].attributes.style).toContain('/assist/service/x.png');
  });

  it('Mutation 增量:adds 节点树 + attributes 臂 + texts(style 内联)', () => {
    const ev = {
      type: 3,
      data: {
        source: 0,
        adds: [{ node: { type: 1, attributes: { href: 'https://console.example.com/assist/sess42/service/l' } } }],
        texts: [{ value: `a{background:url("https://console.example.com/assist/sess42/service/b.png")}` }],
        attributes: [{ attributes: { src: 'https://console.example.com/assist/sess42/service/c.png' } }],
      },
    };
    normalizeRrEvent(ev, COLLECTOR);
    expect(ev.data.adds[0].node.attributes.href).toBe('/assist/service/l');
    expect(ev.data.texts[0].value).toContain('/assist/service/b.png');
    expect(ev.data.attributes[0].attributes.src).toBe('/assist/service/c.png');
  });

  it('鼠标/触摸/滚动/resize 增量不动', () => {
    const mv = { type: 3, data: { source: 1, x: 1, y: 2 } };
    normalizeRrEvent(mv, COLLECTOR);
    expect(mv.data).toEqual({ source: 1, x: 1, y: 2 });
  });

  it('Meta 事件不被归一(href 是采集上下文真源)', () => {
    const ev = metaEvent('https://console.example.com/assist/sess42/service/dashboard');
    normalizeRrEvent(ev, COLLECTOR);
    expect(ev.data.href).toBe('https://console.example.com/assist/sess42/service/dashboard');
  });

  it('collector=null 恒等', () => {
    const ev = { type: 2, data: { node: { attributes: { src: 'https://x/a.png' } } } };
    normalizeRrEvent(ev, null);
    expect(ev.data.node.attributes.src).toBe('https://x/a.png');
  });
});
