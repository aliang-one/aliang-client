import { defineConfig } from 'vite';
import vue from '@vitejs/plugin-vue';

// demoShim — 远程协助演示环境的 canned 响应中间件。
// dev agent(56493,user-agent runtime)只挂 /api/agent/* 与 /assist/service/*;
// 仪表盘 boot 打的一批 core 专属端点(/api/dashboard/session、/api/run/status、
// /api/cert/status 等)在其上恒 404,而「报错全量弹窗化」会把每个失败变成
// 全局弹窗,页面被盖成「没有任何内容」。本插件在代理之前拦截这批端点返回
// canned 成功信封——仅供本地演示,不进生产构建路径。
const demoUser = {
  id: 1,
  username: 'demo',
  email: 'demo@local.test',
  role: '',
  status: 'active',
  balance: 0,
  concurrency: 0,
  allowed_groups: [],
  created_at: '',
  profile_updated_at: '',
  expires_in: 0,
  expires_at: '',
  updated_at: new Date().toISOString(),
};

const canned = {
  // auth 面板的身份与 SSE
  'POST /api/dashboard/session': { status: 'success' },
  'GET /api/auth/session': {
    type: 'session_snapshot',
    instance_id: 'demo-instance',
    revision: 1,
    state: 'active',
    user: demoUser,
  },
  // run/startup 面(useRunStatus / sampleServerLink)
  'GET /api/run/status': {
    status: 'stopped',
    running: false,
    mode: 'none',
    protocol: 'socks5',
    startup_status: 'ready',
  },
  'GET /api/startup/status': { status: 'ready', fetch_success: true },
  'GET /api/run/aliang/status': { status: 'idle', link_status: 'unknown' },
  'GET /api/health': { ok: true },
  // 证书 / 软件更新
  'GET /api/cert/status': { found: false, certs: [] },
  'GET /api/software-update/status': { update_available: false, current_version: 'demo' },
  // customer 配置面(SettingsPage)
  'GET /api/config/customer': { proxy: { enable: false }, ai_rules: {}, proxy_rules: [] },
  'GET /api/config/customer/providers': [],
  // 仪表盘统计(dashboardApi)
  'GET /api/dashboard/stats': { total_requests: 0, total_tokens: 0 },
  'GET /api/dashboard/trend': [],
  'GET /api/dashboard/models': [],
  'GET /api/dashboard/usage': { buckets: [] },
};

function demoShim() {
  return {
    name: 'assist-demo-shim',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = req.url || '';
        // dev agent 真身面(/api/agent/*)与镜像面(/assist/*)永不过 shim——
        // 否则兜底空信封会吞掉 assist session/gates/stream 等真实端点。
        if (url.startsWith('/api/agent/') || url.startsWith('/assist/') || url.startsWith('/ws/')) return next();
        if (!url.startsWith('/api/')) return next();
        const path = url.split('?')[0];
        const key = `${req.method} ${path}`;
        // SSE 会话事件:保持长连,不发消息(周期 GET 仍为权威源)。
        if (key === 'GET /api/session/events') {
          res.writeHead(200, {
            'Content-Type': 'text/event-stream',
            'Cache-Control': 'no-cache',
            Connection: 'keep-alive',
          });
          return; // 挂着不结束
        }
        if (key in canned) {
          res.writeHead(200, { 'Content-Type': 'application/json' });
          res.end(JSON.stringify({ code: 0, msg: 'success', data: canned[key] }));
          return;
        }
        // 兜底:其余未知的 /api/* GET 一律给成功空信封,防弹窗风暴。
        // (POST/PUT 不兜底——写操作误伤比弹窗更糟,放行给代理走真 404。)
        if (req.method === 'GET') {
          res.writeHead(200, { 'Content-Type': 'application/json' });
          res.end(JSON.stringify({ code: 0, msg: 'success', data: {} }));
          return;
        }
        next();
      });
    },
  };
}

export default defineConfig({
  plugins: [vue(), demoShim()],
  // 远程协助 P2(Task 3):相对 base——仪表盘须能在任意路径前缀下挂载
  // (管理端镜像 /assist/service/,Task 2 同构代理剥前缀反代本机真身)。
  // 构建产物引用 ./assets/...,根挂载(/)解析为 /assets/...(原语义不变),
  // 镜像挂载解析为 /assist/service/assets/...(代理剥前缀后命中同一真身)。
  // 注:相对 base 下 vite dev 不支持挂前缀,前缀挂载冒烟走构建产物+代理。
  base: './',
  test: {
    include: ['src/**/*.test.js'],
    environment: 'jsdom',
  },
  build: {
    outDir: 'dist',
    // 双入口:仪表盘(index.html)与托盘面板(panel.html,Task 7)各自独立
    // 打包——面板入口不进仪表盘 chunk 图,仪表盘重依赖也不进面板产物。
    rollupOptions: {
      input: {
        main: 'index.html',
        panel: 'panel.html'
      }
    }
  },
  server: {
    port: 5180,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:56493',
        // changeOrigin 关键:false——保留浏览器 Host(localhost:5180)转发给 dev agent,
        // agent 的 aiStreamHostAllowed 才能把 Origin==Host 判成同源放行观看 WS;
        // true 会把 Host 改写成 127.0.0.1:56493,同源闸必 403(等待画面同步根因)。
        changeOrigin: false,
        ws: true
      }
    }
  }
});
