// ffos 命令行入口：子命令 version / serve / init-admin。
package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ffos/internal/apps"
	"ffos/internal/audit"
	"ffos/internal/auth"
	"ffos/internal/config"
	"ffos/internal/files"
	"ffos/internal/httpapi"
	"ffos/internal/internalapps"
	"ffos/internal/metrics"
	"ffos/internal/store"
	"ffos/web"
)

// version 由构建时的 -ldflags "-X main.version=..." 覆盖。
var version = "dev"

// cliUsernamePattern 是 CLI 创建管理员时的用户名规则。
var cliUsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,32}$`)

// main 解析进程参数并以退出码结束进程。
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run 执行 CLI 子命令并返回退出码。
// 参数 args 为不含程序名后的参数；stdout/stderr 为输出目标。
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: ffos <version|serve|init-admin> [flags]")
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "ffos %s\n", version)
		return 0
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.SetOutput(stderr)
		configPath := fs.String("config", "/etc/ffos/config.toml", "path to config file")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return runServe(cfg, stderr)
	case "init-admin":
		return runInitAdmin(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		return 2
	}
}

// runServe 启动 HTTP 服务（含 SQLite、迁移、初始化 token、优雅退出与每日审计清理）。
// 启动前先校验编译期的内部应用选择，并自检它与嵌入前端的选择一致；任一不合法都以退出码 1 拒绝启动，
// 且发生在创建任何目录或数据库之前。
func runServe(cfg config.Config, stderr io.Writer) int {
	selection, err := internalapps.BuildSelection()
	if err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	if err := checkSelectionConsistency(web.Assets, selection); err != nil {
		fmt.Fprintln(stderr, "serve:", err)
		return 1
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		fmt.Fprintf(stderr, "serve: mkdir data dir: %v\n", err)
		return 1
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, "ffos.db"))
	if err != nil {
		fmt.Fprintf(stderr, "serve: open database: %v\n", err)
		return 1
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := store.Migrate(ctx, db); err != nil {
		fmt.Fprintf(stderr, "serve: migrate database: %v\n", err)
		return 1
	}
	var userCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&userCount); err != nil {
		fmt.Fprintf(stderr, "serve: count users: %v\n", err)
		return 1
	}
	if userCount == 0 {
		if _, err := auth.EnsureSetupToken(cfg.DataDir); err != nil {
			fmt.Fprintf(stderr, "serve: ensure setup token: %v\n", err)
			return 1
		}
	}
	go runAuditPrune(ctx, db)

	// 按编译期的内部应用选择创建并启动后台组件；未启用的应用不启动协程、不创建目录。
	comps, err := startComponents(ctx, cfg, db, selection)
	if err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return 1
	}
	server := httpapi.NewServer(db, cfg, comps.serverOptions()...)
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		var serveErr error
		if cfg.TLSCert != "" && cfg.TLSKey != "" {
			serveErr = httpServer.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
		} else {
			serveErr = httpServer.ListenAndServe()
		}
		errCh <- serveErr
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		// 退出前把最后一个未满分钟的历史聚合落库（状态监控未启用时不做任何事）。
		if err := comps.flushHistory(shutdownCtx); err != nil {
			log.Printf("metrics flush: %v", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(stderr, "serve: %v\n", err)
			return 1
		}
		return 0
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(stderr, "serve: %v\n", err)
			return 1
		}
		return 0
	}
}

// serveComponents 是 ffos serve 按内部应用选择装配出的运行组件。
// 未启用的应用对应字段为 nil；由 startComponents 创建后在协程之间只读共享，生命周期与进程相同。
type serveComponents struct {
	// selection 是本次启动使用的内部应用选择，同时决定 HTTP 服务注册哪些应用的路由。
	selection internalapps.Set
	// fileSvc 是文件管理服务；files 未启用时为 nil。
	fileSvc *files.Service
	// manager 是应用中心的管理器；apps 未启用时为 nil。
	manager *apps.Manager
	// hub、history、collector 是状态监控的推送、历史与采集组件；metrics 未启用时三者均为 nil。
	hub       *metrics.Hub
	history   *metrics.History
	collector *metrics.Collector
}

// serverOptions 把装配结果转换为 httpapi.NewServer 的选项。
// 参数：无。
// 返回：选项切片。首项永远是应用选择（否则 HTTP 服务会按默认的全量注册路由，裁剪对真实启动无效），
//
//	其后只包含已启用应用的共享实例。
//
// 错误：无。
// 注意：无。
func (c *serveComponents) serverOptions() []httpapi.ServerOption {
	opts := []httpapi.ServerOption{httpapi.WithInternalApps(c.selection)}
	if c.fileSvc != nil {
		opts = append(opts, httpapi.WithFiles(c.fileSvc))
	}
	if c.collector != nil {
		opts = append(opts, httpapi.WithMetrics(c.collector, c.history, c.hub))
	}
	if c.manager != nil {
		opts = append(opts, httpapi.WithApps(c.manager))
	}
	return opts
}

// flushHistory 把监控历史中最后一个未满分钟的聚合落库。
// 参数：ctx — 超时控制，不能为 nil。
// 返回：落库失败时的错误。
// 错误：metrics 未启用（history 为 nil）时不做任何事，直接返回 nil。
// 注意：只在进程退出路径调用一次。
func (c *serveComponents) flushHistory(ctx context.Context) error {
	if c.history == nil {
		return nil
	}
	return c.history.Flush(ctx)
}

// startComponents 按编译期的内部应用选择创建并启动后台组件。
// 参数：ctx — 后台协程的生命周期，取消时协程退出；cfg — 启动配置；db — 已完成迁移的数据库；
// selection — 启用的内部应用集合，不能为 nil。
// 返回：装配好的组件；出错时为 nil。
// 错误：files 启用但固定文件空间无法初始化时返回 ensure files root 错误，调用方必须拒绝启动。
// 注意：metrics 启用时会启动采集与历史清理两个协程，因此必须在 ctx 可取消之后调用。
func startComponents(ctx context.Context, cfg config.Config, db *sql.DB, selection internalapps.Set) (*serveComponents, error) {
	comps := &serveComponents{selection: selection}
	if selection.Enabled("metrics") {
		// 状态监控：读取已保存的设置项作为采样间隔/保留期初始值；每日清理过期历史。
		sampleInterval, retention := loadMetricsSettings(ctx, db)
		comps.hub = metrics.NewHub()
		comps.history = metrics.NewHistory(db, retention, time.Now)
		comps.collector = metrics.NewCollector(metrics.Options{Interval: sampleInterval})
		go comps.collector.Start(ctx, func(snap metrics.Snapshot) {
			comps.hub.Publish(snap)
			if err := comps.history.Record(ctx, snap); err != nil {
				log.Printf("metrics record: %v", err)
			}
		})
		go runHistoryCleanup(ctx, comps.history)
	}
	if selection.Enabled("apps") {
		// 应用管理器默认使用配置派生的路径（<data_root>/apps、<run_dir>、/etc/systemd/system）；
		// 允许通过环境变量覆盖以便集成测试/本地开发在非 root 环境隔离运行（不影响生产默认值）。
		managerOpts := apps.ManagerOptions{DB: db, DataDir: cfg.DataDir, AppsDir: cfg.AppsDir, RunDir: cfg.RunDir, AppPublicKey: cfg.AppPublicKey}
		if v := os.Getenv("FFOS_APPS_DIR"); v != "" {
			managerOpts.AppsDir = v
		}
		if v := os.Getenv("FFOS_RUN_DIR"); v != "" {
			managerOpts.RunDir = v
		}
		if v := os.Getenv("FFOS_UNIT_DIR"); v != "" {
			managerOpts.UnitDir = v
		}
		comps.manager = apps.NewManager(managerOpts)
	}
	if selection.Enabled("files") {
		// 文件管理固定根为 <data_root>/files：启动时初始化目录与唯一根记录，
		// 清理历史任意路径根配置，避免带病启动。
		comps.fileSvc = files.NewService(db, cfg.DataRoot)
		if _, err := comps.fileSvc.EnsureRoot(ctx); err != nil {
			return nil, fmt.Errorf("ensure files root: %w", err)
		}
	}
	return comps, nil
}

// checkSelectionConsistency 自检嵌入前端的应用选择与编译期选择一致。
// 用途：前端产物 web/dist 是入库文件，裁剪构建会改写它；绕过 Makefile 直接 go build 会得到
//
//	「前端裁剪、后端全量」或反过来的二进制，而且症状隐蔽。这里把不一致变成明确的启动失败。
//
// 参数：assets — 内嵌的前端资源（生产传 web.Assets）；selection — 编译期的内部应用选择。
// 返回：一致时为 nil。
// 错误：标记文件读取失败；标记文件损坏；标记中的应用与编译期选择不一致（错误信息提示重新执行 make build）。
// 注意：产物中没有标记文件（本功能上线之前构建的前端）时不拦截，按编译期选择运行。
func checkSelectionConsistency(assets fs.FS, selection internalapps.Set) error {
	data, err := fs.ReadFile(assets, web.InternalAppsSelectionFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read embedded app selection: %w", err)
	}
	embedded, err := internalapps.ParseSelectionFile(data)
	if err != nil {
		return err
	}
	compiled := selection.IDs()
	if !equalStringSlices(embedded, compiled) {
		return fmt.Errorf("embedded frontend apps do not match compiled apps (%s vs %s); rebuild with \"make build\"",
			strings.Join(embedded, ", "), strings.Join(compiled, ", "))
	}
	return nil
}

// equalStringSlices 判断两个字符串切片是否长度相同且逐项相等。
// 参数：a、b — 待比较的切片，可以为 nil（nil 与空切片视为相等）。返回：相等时为 true。
// 错误：无。注意：无。
func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// loadMetricsSettings 从 settings 表读取采样间隔与历史保留期；缺失或非法时使用默认 2 秒 / 7 天。
func loadMetricsSettings(ctx context.Context, db *sql.DB) (interval, retention time.Duration) {
	interval = 2 * time.Second
	retention = 7 * 24 * time.Hour
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return interval, retention
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			continue
		}
		switch k {
		case "metrics.sample_interval_seconds":
			if n >= 1 && n <= 5 {
				interval = time.Duration(n) * time.Second
			}
		case "metrics.retention_days":
			if n >= 1 && n <= 90 {
				retention = time.Duration(n) * 24 * time.Hour
			}
		}
	}
	return interval, retention
}

// runHistoryCleanup 每日清理超过保留期的历史监控数据。
func runHistoryCleanup(ctx context.Context, history *metrics.History) {
	cleanup := func() {
		if err := history.Cleanup(ctx); err != nil {
			log.Printf("metrics cleanup: %v", err)
		}
	}
	cleanup()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanup()
		}
	}
}

// runAuditPrune 每日清理超过 30 天的审计日志。
func runAuditPrune(ctx context.Context, db *sql.DB) {
	logger := audit.NewLogger(db, time.Now)
	prune := func() {
		if err := logger.Prune(ctx, time.Now().Add(-30*24*time.Hour)); err != nil {
			log.Printf("audit prune: %v", err)
		}
		// 审计表行数上限（约 50 MB 数据预算的量级保护）：保留最新 100000 条。
		if _, err := db.ExecContext(ctx,
			`DELETE FROM audit_logs WHERE id NOT IN (SELECT id FROM audit_logs ORDER BY id DESC LIMIT 100000)`); err != nil {
			log.Printf("audit cap prune: %v", err)
		}
	}
	prune()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}

// runInitAdmin 在没有用户时创建第一个管理员账号（密码可从 stdin 读取一行）。
func runInitAdmin(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init-admin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "/etc/ffos/config.toml", "path to config file")
	username := fs.String("username", "admin", "admin username")
	password := fs.String("password", "", "admin password (or read one line from stdin)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !cliUsernamePattern.MatchString(*username) {
		fmt.Fprintln(stderr, "init-admin: invalid username")
		return 1
	}
	pw := *password
	if pw == "" {
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			fmt.Fprintf(stderr, "init-admin: read password: %v\n", err)
			return 1
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	if len(pw) < 8 {
		fmt.Fprintln(stderr, "init-admin: password must be at least 8 characters")
		return 1
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		fmt.Fprintf(stderr, "init-admin: mkdir data dir: %v\n", err)
		return 1
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, "ffos.db"))
	if err != nil {
		fmt.Fprintf(stderr, "init-admin: open database: %v\n", err)
		return 1
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db); err != nil {
		fmt.Fprintf(stderr, "init-admin: migrate database: %v\n", err)
		return 1
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil {
		fmt.Fprintf(stderr, "init-admin: count users: %v\n", err)
		return 1
	}
	if count > 0 {
		fmt.Fprintln(stderr, "init-admin: admin already initialized")
		return 1
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		fmt.Fprintf(stderr, "init-admin: hash password: %v\n", err)
		return 1
	}
	now := time.Now().Unix()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at) VALUES (?, ?, 'admin', 0, ?, ?)`,
		*username, hash, now, now); err != nil {
		fmt.Fprintf(stderr, "init-admin: create admin: %v\n", err)
		return 1
	}
	_ = os.Remove(filepath.Join(cfg.DataDir, "setup-token"))
	fmt.Fprintf(stdout, "created admin user %s\n", *username)
	return 0
}
