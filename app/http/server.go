package http

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"aliang.one/nursorgate/app"
	"aliang.one/nursorgate/app/http/middleware"
	"aliang.one/nursorgate/app/http/routes"
	"aliang.one/nursorgate/app/http/services"
	"aliang.one/nursorgate/common/logger"
	httpServer "aliang.one/nursorgate/inbound/http"
	"aliang.one/nursorgate/processor/config"
)

// wireAIEndpointSelector 把 endpoint registry service 适配成 56432 AI path 的
// 选择器(spec 2026-11-25 Task 3 接线)。挂在 StartHttpServer 是刻意的:所有
// core 启动形态(cmd/start、cmd/core、tray、windows/linux autostart)都在
// 56432 可能起口之前经过这里,是唯一覆盖全部路径的单点。GetEndpointService
// 构造失败返回 nil → SetAIEndpointSelector(nil) = 路由层不激活,AI path 走
// 原透明代理(降级安全,不允许 panic)。
func wireAIEndpointSelector() {
	httpServer.SetAIEndpointSelector(services.NewAIEndpointSelectorAdapter(services.GetEndpointService()))
}

var (
	// mux is the custom request multiplexer for applying middleware
	mux *http.ServeMux

	// server is the HTTP server instance
	server *http.Server

	// serverMutex protects server state
	serverMutex sync.Mutex

	// isRunning indicates if server is currently running
	isRunning bool

	// actualPort stores the actual port the server is listening on
	actualPort string
)

// StartHttpServer 启动HTTP服务器，注册所有路由
func StartHttpServer() error {
	serverMutex.Lock()
	defer serverMutex.Unlock()

	if isRunning {
		logger.Info("HTTP server is already running")
		return nil
	}

	// 定义 HTTP 服务端口
	port := config.ManagementListenAddr()

	// LLM endpoint 路由层接线(幂等:registry service 是 sync.Once 单例)。
	wireAIEndpointSelector()

	// Initialize custom mux
	mux = http.NewServeMux()

	// 注册所有路由
	registerAllRoutes()

	logger.Info(fmt.Sprintf("Starting HTTP server on %s...\n", port))

	// Wrap mux with middleware stack
	middlewares := middleware.GetDefaultMiddleware()
	wrappedMux := middleware.Chain(mux, middlewares...)

	// 尝试监听端口，如果被占用则尝试其他端口
	// ownerFallbackHost 非空表示发生了端口回退，记录回退后真实可连的 host。
	var ownerFallbackHost string
	listener, err := net.Listen("tcp", port)
	if err != nil {
		if strings.Contains(err.Error(), "address already in use") {
			// 尝试自动选择可用端口，并沿用显式配置的 host。
			logger.Warn(fmt.Sprintf("Port %s is already in use, trying to find an available port...", port))
			bindHost, _, _ := net.SplitHostPort(port)
			if bindHost == "" {
				bindHost = config.DefaultServiceBindHost
			}
			listener, err = net.Listen("tcp", net.JoinHostPort(bindHost, "0")) // 0 means auto-select port
			if err != nil {
				return fmt.Errorf("http server failed: unable to find available port: %w", err)
			}
			actualAddr := listener.Addr().(*net.TCPAddr)
			actualPort = fmt.Sprintf("%d", actualAddr.Port)
			// 记录回退后真实可连的 host（绑定 0.0.0.0 等通配地址时本地回环即可达），
			// 供下方回灌 owner 通知地址使用。
			ownerFallbackHost = "127.0.0.1"
			if actualAddr.IP != nil && !actualAddr.IP.IsUnspecified() {
				ownerFallbackHost = actualAddr.IP.String()
			}
			logger.Info(fmt.Sprintf("HTTP server listening on alternative port: %s", actualAddr.String()))
		} else {
			return fmt.Errorf("http server failed: %w", err)
		}
	} else {
		// Store the actual port from the default port
		_, portStr, _ := net.SplitHostPort(port)
		actualPort = portStr
	}
	if actualPort != "" {
		services.SetAgentAIApprovalHookBaseURL("http://127.0.0.1:" + actualPort)
	}
	// 端口回退时把真实监听地址回灌给 agent 通知链（agentruntime.ownerBaseURL
	// 注入 ALIANG_SESSION_OWNER_ADDR 用，优先级最高的显式 override），否则
	// agent 上报"凭据被远端拒绝"仍会打向已不可达的默认端口。
	if ownerFallbackHost != "" && actualPort != "" {
		services.SetSessionOwnerAddrOverride("http://" + net.JoinHostPort(ownerFallbackHost, actualPort))
	}

	// Create HTTP server
	server = &http.Server{
		Handler: wrappedMux,
	}
	srv := server
	isRunning = true

	// 启动 HTTP 服务（非阻塞）
	go func(listener net.Listener, srv *http.Server) {
		err := srv.Serve(listener)
		if err != nil && err != http.ErrServerClosed {
			logger.Error(fmt.Sprintf("HTTP server failed: %v", err))
		}

		serverMutex.Lock()
		defer serverMutex.Unlock()
		if server == srv {
			isRunning = false
			server = nil
			actualPort = ""
		}
	}(listener, srv)

	return nil
}

// registerAllRoutes 注册所有HTTP路由
func registerAllRoutes() {
	// Create all handlers with dependency injection
	handlers := routes.NewHandlersWithRunService(services.GetSharedRunService())

	// Register all feature-grouped routes (using custom mux)
	// registerRoutesWithMux(handlers)
	routes.RegisterRoutes(handlers, mux)

	// NOTE: Rule engine initialization has been MOVED to cmd/start.go:InitializeGlobalRuleEngine()
	// This ensures the singleton rule engine is initialized only ONCE at startup
	// Previously this was duplicated in both HTTP mode and TUN mode
	logger.Info("HTTP: Rule engine has been initialized globally (see cmd/start.go)")

	// Initialize and start stats collector
	if handlers.TrafficStats != nil {
		logger.Info("Starting traffic stats collector...")
		// Note: statsCollector is created in routes.NewHandlers()
		// We need to access it through a package-level function
		routes.StartStatsCollector(handlers)
	}

	if handlers.HTTPStats != nil {
		logger.Info("Starting HTTP stats collector...")
		routes.StartHTTPStatsCollector(handlers)
	}

	services.StartSoftwareUpdateChecker()

	// Register static file server for web dashboard
	registerStaticFiles()
}

// initializeRuleEngine has been REMOVED - replaced by cmd/start.go:InitializeGlobalRuleEngine()
// This function was causing duplicate initialization of the singleton rule engine
// See: cmd/start.go for the new centralized initialization

// gzipAssetCache 预压缩副本缓存:embed 资产构建期固定,压缩结果进程内永久
// 有效。key=资产在 websiteRoot 下的完整路径,value=gzip 字节。
var gzipAssetCache sync.Map

// gzipCompressibleExt 可压缩的文本类资产扩展名。字体/位图本身已压缩,
// 再压无收益还多一层解码。
func gzipCompressibleExt(ext string) bool {
	switch ext {
	case ".js", ".css", ".json", ".svg":
		return true
	}
	return false
}

// gzipAsset 返回资产的 gzip 副本(命中缓存或现压后入缓存)。ok=false 表示
// 不可压缩/读取或压缩失败——调用方回落 ServeContent。
func gzipAsset(fsys fs.FS, path string) ([]byte, bool) {
	if !gzipCompressibleExt(filepath.Ext(path)) {
		return nil, false
	}
	if v, ok := gzipAssetCache.Load(path); ok {
		return v.([]byte), true
	}
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, false
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, false
	}
	if err := zw.Close(); err != nil {
		return nil, false
	}
	gz := buf.Bytes()
	gzipAssetCache.Store(path, gz)
	return gz, true
}

// serveGzipAsset 在客户端接受 gzip 且非 Range 请求时写预压缩副本。
// ok=false(不可压缩/不接受/Range)由调用方回落 ServeContent。/assets/ 与根
// 路径两个静态处理器共用,避免 NET-11 这类「主包压了、同步 <script> 没压」
// 的漏网(2026-12-16 实测 tailwind3.4.js 419KB 原样下发)。
func serveGzipAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, path string) bool {
	if r.Header.Get("Range") != "" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return false
	}
	gz, ok := gzipAsset(fsys, path)
	if !ok {
		return false
	}
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Vary", "Accept-Encoding")
	w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(gz)
	return true
}

// assetsFileHandler 返回 /assets/ 的嵌入资产处理器。
//
// 缓存语义(2026-11-27 面板白屏残留根因修复):immutable 只允许出现在
// **命中**的响应上。此前 setAssetsCacheHeaders 在进入任何 miss 判定之前
// 就已设好,404/400 带着一年期 immutable 出门——浏览器按规范合法负缓存,
// 而资产 URL 是内容寻址(修复版前端引用同一 URL),缓存的 404 永远压着
// 真文件,白屏自愈无门(本机实证:修复装机后用户浏览器仍白,无缓存
// 上下文却正常)。miss 一律 no-store:404 永远不值得缓存。
func assetsFileHandler(websiteRoot fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 移除前导 /assets/
		filePath := strings.TrimPrefix(r.URL.Path, "/assets/")

		// 安全检查：确保没有目录遍历
		if strings.Contains(filePath, "..") {
			setNoStore(w)
			http.Error(w, "Invalid path", http.StatusBadRequest)
			return
		}

		// 尝试打开文件
		file, err := websiteRoot.Open("assets/" + filePath)
		if err != nil {
			setNoStore(w)
			http.NotFound(w, r)
			return
		}
		defer file.Close()

		// 获取文件信息
		info, err := file.Stat()
		if err != nil {
			setNoStore(w)
			http.NotFound(w, r)
			return
		}

		// 命中才谈缓存:内容寻址资产一年 immutable
		setAssetsCacheHeaders(w)

		// 设置 Content-Type
		setContentType(w, filePath)

		// NET-11:可压缩资产且客户端接受 gzip 且非 Range 请求时,服务预压缩
		// 副本(仪表盘首屏 2MB 单包,家宽下传输是首屏主项)。资产是内容寻址
		// + 一年 immutable,不需要 304/Range 语义;其余请求回落 ServeContent。
		if serveGzipAsset(w, r, websiteRoot, "assets/"+filePath) {
			return
		}

		// 使用 ServeContent（支持 Range 请求和缓存）
		if rs, ok := file.(io.ReadSeeker); ok {
			http.ServeContent(w, r, filepath.Base(filePath), info.ModTime(), rs)
		} else {
			w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
			io.Copy(w, file)
		}
	}
}

// registerStaticFiles 注册静态文件服务（使用 embed 嵌入的文件）
func registerStaticFiles() {
	websiteRoot, rootPath, err := resolveWebsiteRoot()
	if err != nil {
		logger.Warn(fmt.Sprintf("Failed to access embedded website files: %v", err))
		return
	}

	// 注册 assets 路径处理器
	mux.HandleFunc("/assets/", assetsFileHandler(websiteRoot))

	// 注册根路径处理器，支持 SPA 路由
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// API路径返回404 JSON，防止返回HTML
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"code":404,"msg":"API endpoint not found","data":null}`))
			return
		}

		// Security check: prevent directory traversal for static file lookup.
		requestPath := strings.TrimPrefix(r.URL.Path, "/")
		if strings.Contains(requestPath, "..") {
			http.Error(w, "Invalid path", http.StatusBadRequest)
			return
		}

		// Prefer serving real files (e.g. /icon.svg, /favicon.ico) before SPA fallback.
		if requestPath != "" {
			file, err := websiteRoot.Open(requestPath)
			if err == nil {
				defer file.Close()
				info, statErr := file.Stat()
				if statErr == nil && !info.IsDir() {
					if filepath.Ext(requestPath) == ".html" {
						setNoCacheHTMLHeaders(w)
					} else {
						setAssetsCacheHeaders(w)
					}
					setContentType(w, requestPath)

					// NET-11 补漏(2026-12-16 实测):根路径静态文件(tailwind3.4.js 等)
					// 走的是本处理器,此前没有 gzip 分支——主包压了 3.54×,而同步
					// <script> 的 tailwind 运行时 419KB 原样下发,首屏总量里它是
					// 第二大项。与 /assets/ 处理器同口径:可压缩扩展名 + 客户端
					// 接受 gzip + 非 Range 才服务预压缩副本,其余回落 ServeContent
					// (根路径文件非内容寻址,缓存期短,304/Range 语义要保留)。
					if serveGzipAsset(w, r, websiteRoot, requestPath) {
						return
					}
					if rs, ok := file.(io.ReadSeeker); ok {
						http.ServeContent(w, r, filepath.Base(requestPath), info.ModTime(), rs)
					} else {
						w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
						io.Copy(w, file)
					}
					return
				}
			}
		}

		// SPA fallback to index.html.
		indexFile, err := websiteRoot.Open("index.html")
		if err != nil {
			setNoStore(w)
			http.NotFound(w, r)
			return
		}
		defer indexFile.Close()
		setNoCacheHTMLHeaders(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.Copy(w, indexFile)
	})

	logger.Debug(fmt.Sprintf("Static file server registered using embedded website files (root=%s)", rootPath))
}

func resolveWebsiteRoot() (fs.FS, string, error) {
	preferredRoots := []string{
		"website/dist",
		"website",
	}

	for _, root := range preferredRoots {
		sub, err := fs.Sub(app.WebsiteFS, root)
		if err != nil {
			continue
		}
		if _, openErr := sub.Open("index.html"); openErr == nil {
			return sub, root, nil
		}
	}

	return nil, "", fmt.Errorf("no valid embedded website root found (tried: %s)", strings.Join(preferredRoots, ", "))
}

func setNoCacheHTMLHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
}

func setAssetsCacheHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
}

// setNoStore 未命中路径的缓存封条:404/400 一律禁止缓存(含负缓存)。
// 404 带长效缓存头出门时,浏览器对同 URL(内容寻址资产修复后 URL 不变)
// 的毒缓存永不自愈,只能用户手清——2026-11-27 本机实证。
func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// setContentType 根据文件扩展名设置 Content-Type
// StopHttpServer gracefully stops the HTTP server
func StopHttpServer() error {
	serverMutex.Lock()
	defer serverMutex.Unlock()

	if !isRunning || server == nil {
		logger.Info("HTTP server is not running")
		return nil
	}

	logger.Info("Stopping HTTP server...")

	// Create shutdown context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Gracefully shutdown
	if err := server.Shutdown(ctx); err != nil {
		logger.Error(fmt.Sprintf("HTTP server shutdown error: %v", err))
		return err
	}

	isRunning = false
	server = nil
	actualPort = ""
	logger.Info("HTTP server stopped successfully")
	return nil
}

// IsServerRunning returns whether the HTTP server is currently running
func IsServerRunning() bool {
	serverMutex.Lock()
	defer serverMutex.Unlock()
	return isRunning
}

// GetActualPort returns the actual port the HTTP server is listening on
func GetActualPort() string {
	serverMutex.Lock()
	defer serverMutex.Unlock()
	return actualPort
}

// setContentType 根据文件扩展名设置 Content-Type
func setContentType(w http.ResponseWriter, path string) {
	ext := filepath.Ext(path)
	switch ext {
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case ".json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".jpg", ".jpeg":
		w.Header().Set("Content-Type", "image/jpeg")
	case ".ico":
		w.Header().Set("Content-Type", "image/x-icon")
	case ".woff", ".woff2":
		w.Header().Set("Content-Type", "fonts/woff2")
	case ".ttf":
		w.Header().Set("Content-Type", "fonts/ttf")
	case ".eot":
		w.Header().Set("Content-Type", "application/vnd.ms-fontobject")
	}
}
