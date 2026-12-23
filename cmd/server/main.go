// global-ai-memory — NAS 共享全局记忆服务
//
// 完全内存 + 磁盘持久化（WAL + Snapshot）的多客户端共享记忆中心。
// 协议：REST（/api/v1）+ MCP Streamable HTTP（/mcp）。
package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"global-ai-memory/internal/api"
	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/config"
	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/logger"
)

var version = "1.2.1"

// statusWriter 捕获响应状态码供访问日志使用。
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap 暴露底层 ResponseWriter，使 http.ResponseController 能取到 Flusher
// （例如 MCP 的 SSE 长连接需要逐事件 Flush）。
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// accessLog 访问日志中间件：记录 IP/方法/路径/状态/耗时（跳过高频健康检查）。
func accessLog(log *logger.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: 200}
		start := time.Now()
		next.ServeHTTP(sw, r)
		log.Infof("%s \"%s %s\" %d %s",
			r.RemoteAddr, r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
	})
}

func main() {
	cfgPath := flag.String("config", "./configs/config.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		os.Stderr.WriteString("load config: " + err.Error() + "\n")
		os.Exit(1)
	}

	log := logger.New(cfg.Log.Dir, cfg.Log.Level)
	defer log.Close()
	log.Infof("global-ai-memory v%s starting (addr=%s, data=%s, fsync=%s)",
		version, cfg.Server.Addr, cfg.Server.DataDir, cfg.Persistence.FSync)

	// 记忆引擎（启动时从磁盘恢复）
	eng, err := engine.New(cfg.Persistence, cfg.Search, cfg.Server.DataDir, log)
	if err != nil {
		log.Errorf("engine init failed: %v", err)
		os.Exit(1)
	}

	// 认证
	authMgr, err := auth.New(cfg.Auth.Enabled, cfg.Auth.TokensFile, cfg.Auth.AdminUser)
	if err != nil {
		log.Errorf("auth init failed: %v", err)
		os.Exit(1)
	}
	if !cfg.Auth.Enabled {
		log.Warnf("AUTH DISABLED — single-user open mode, only safe on a fully trusted LAN")
	}

	// HTTP：REST + MCP
	api.ServerVersion = version
	rest := api.NewServer(eng, authMgr)
	mcpH := api.NewMCPHandler(eng, authMgr)
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpH)
	if cfg.Dashboard.Enabled {
		dash := api.NewDashboard(eng)
		// 根路径浏览器访问 → 跳转 dashboard 首页（仅精确匹配 GET /，不影响 API/MCP）
		mux.Handle("GET /{$}", http.RedirectHandler("/dashboard", http.StatusFound))
		mux.Handle("/dashboard", dash)
		mux.Handle("/dashboard/", dash)
		// 新客户端一键接入引导页：/start（HTML）与 /start.md（纯 Markdown，供 AI/curl 抓取）。
		// 与 dashboard 同属内网免认证入口，但仅输出 token 与 Bootstrap 模板，不暴露全库正文。
		start := api.NewStartHandler(eng, authMgr)
		mux.Handle("GET /start", start)
		mux.Handle("GET /start.md", start)
		log.Infof("dashboard enabled at http://%s/dashboard (bootstrap guide at /start)", cfg.Server.Addr)
	} else {
		log.Infof("dashboard disabled (dashboard.enabled=false)")
	}
	mux.Handle("/", rest.Router())

	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           accessLog(log, mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Infof("listening on %s", cfg.Server.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Errorf("http server: %v", err)
			os.Exit(1)
		}
	}()

	// 优雅停机：SIGTERM/SIGINT → 停 HTTP → 引擎最终刷盘 + 快照
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Infof("shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Errorf("http shutdown: %v", err)
	}
	if err := eng.Close(); err != nil {
		log.Errorf("engine close: %v", err)
	} else {
		log.Infof("engine closed cleanly (final snapshot written)")
	}
	log.Infof("bye")
}
