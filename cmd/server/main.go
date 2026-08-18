// 包 main 实现 Web 后端 HTTP API 服务入口：加载配置、初始化分类日志与
// 可选 Eino Dev 调试、构建 NL2Chart 对话智能体、挂载会话 REST/SSE 接口与
// 前端静态资源，监听配置端口并支持 SIGINT/SIGTERM 优雅退出。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cloudwego/eino-ext/devops"

	"nl2chart/agent"
	"nl2chart/config"
	"nl2chart/logging"
	"nl2chart/server"
)

func main() {
	// 解析 -c 参数，默认读取当前目录下的 config.yaml
	var configPath string
	flag.StringVar(&configPath, "c", "config.yaml", "path to config file (YAML)")
	flag.Parse()

	// 加载配置文件
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	// 初始化分类日志（llm/sql/session 各一个文件 + all 汇总），并设为全局默认记录器
	level, err := logging.ParseLevel(cfg.Log.Level)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse log level: %v\n", err)
		os.Exit(1)
	}
	logs, err := logging.Setup(logging.Options{Dir: cfg.Log.Dir, Level: level})
	if err != nil {
		fmt.Fprintf(os.Stderr, "setup logging: %v\n", err)
		os.Exit(1)
	}
	defer logs.Close()
	slog.SetDefault(logs.Logger)

	// SIGINT/SIGTERM 触发优雅退出上下文
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Eino Dev 可视化调试：必须要在 agent.New（内部触发图编译）之前启动调试服务
	if cfg.Debug.Devops.Enable {
		if err := devops.Init(ctx,
			devops.WithDevServerIP(cfg.Debug.Devops.IP),
			devops.WithDevServerPort(cfg.Debug.Devops.Port)); err != nil {
			slog.Error("init eino devops server", "error", err)
			os.Exit(1)
		}
		slog.Info("eino devops server started", "addr", cfg.Debug.Devops.IP+":"+cfg.Debug.Devops.Port)
	}

	// 构建对话智能体
	ag, err := agent.New(ctx, cfg)
	if err != nil {
		slog.Error("build agent", "error", err)
		os.Exit(1)
	}

	// 会话存储（JSON 文件持久化，启动时自动恢复已有会话）
	store, err := server.NewStore(cfg.Server.DataDir)
	if err != nil {
		slog.Error("init conversation store", "error", err)
		os.Exit(1)
	}

	// API 路由 + 可选静态资源托管
	runner := server.NewAgentRunner(ag)
	handler := wrapStatic(server.NewHandler(store, runner), cfg.Server.StaticDir)

	addr := cfg.Server.Host + ":" + cfg.Server.Port
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("http server listening", "addr", addr, "static_dir", cfg.Server.StaticDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-errCh:
		slog.Error("http server error", "error", err)
	}

	// 优雅退出：等待在途请求完成（最长 10 秒）
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("http server shutdown", "error", err)
	}
	slog.Info("http server stopped")
}

// wrapStatic 若静态目录存在且非空，挂载 SPA 静态资源：非 /api/ 路径且文件
// 不存在时 fallback 到 index.html（http.ServeFile）；目录不存在或为空时仅
// 提供 API 并记录 warn 日志。
func wrapStatic(api http.Handler, staticDir string) http.Handler {
	if staticDir == "" {
		return api
	}
	info, err := os.Stat(staticDir)
	if err != nil || !info.IsDir() {
		slog.Warn("static dir not available, serving API only", "static_dir", staticDir, "error", err)
		return api
	}
	entries, err := os.ReadDir(staticDir)
	if err != nil || len(entries) == 0 {
		slog.Warn("static dir empty, serving API only", "static_dir", staticDir)
		return api
	}

	fs := http.FileServer(http.Dir(staticDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		// 请求的是已存在文件：直接由 FileServer 服务
		resolved := filepath.Join(staticDir, filepath.Clean("/"+r.URL.Path))
		if fi, err := os.Stat(resolved); err == nil && !fi.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		// SPA fallback：未命中文件时回退到 index.html，由前端路由接管。
		// 不缓存 HTML（no-cache，仍走 ETag/Last-Modified 条件请求），保证每次
		// 加载引用最新 hash 的构建产物，避免浏览器启发式缓存旧 index.html
		// 导致加载旧代码或资源 404。
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(staticDir, "index.html"))
	})
}
