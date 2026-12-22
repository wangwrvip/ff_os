package appdev

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"osdir/internal/apps"
)

// DevOptions 是本地开发代理（osdir-app dev / NewDev）的参数。
// AppDir 为应用目录；Listen 为监听地址（默认 127.0.0.1:18090）；
// UserID/Username/Role 为模拟注入的 osdir 身份（默认 1/dev/admin）；
// Output 接收子进程输出与访问地址提示（默认 io.Discard，RunDev 默认 os.Stdout）；
// DevDir 为开发期数据/配置/运行目录（默认 <app>/.osdir-dev）；
// NoBrowser 保留给 CLI 兼容（CLI 不自动打开浏览器）。
type DevOptions struct {
	AppDir    string
	Listen    string
	UserID    int64
	Username  string
	Role      string
	Output    io.Writer
	DevDir    string
	NoBrowser bool
}

// Dev 是已启动的本地开发代理实例。
// Prefix 为 `/apps/<id>`；AppID 为 manifest id；
// handler 为挂载前缀后的 http.Handler；closeOnce/cleanup 清理子进程与运行目录。
type Dev struct {
	Prefix string
	AppID  string
	// URL 是访问前缀（RunDev 监听后提供完整 URL 时由调用方拼接）。
	handler   http.Handler
	closeOnce sync.Once
	cleanup   func() error
	closeErr  error
}

// Handler 返回本地开发代理的 http.Handler（按 /apps/<id>/* 路由）。
func (d *Dev) Handler() http.Handler { return d.handler }

// Close 停止服务子进程（若为服务应用）、释放连接并清理运行目录；可重复调用。
func (d *Dev) Close() error {
	d.closeOnce.Do(func() {
		if d.cleanup != nil {
			d.closeErr = d.cleanup()
		}
	})
	return d.closeErr
}

// NewDev 校验应用并创建本地开发代理。
// 静态应用直接返回托管 ui/ 的处理器；服务应用会准备 .osdir-dev 目录、启动
// manifest.service.command 子进程、注入 OSDIR_APP_* 环境变量并等待上游就绪，
// 然后返回执行前缀重写、头清洗/注入与 WebSocket 反向代理的处理器。
// 参数 ctx 取消时会自动 Close；调用方必须调用 Close 释放子进程。
func NewDev(ctx context.Context, opts DevOptions) (*Dev, error) {
	if opts.UserID == 0 {
		opts.UserID = 1
	}
	if opts.Username == "" {
		opts.Username = "dev"
	}
	if opts.Role == "" {
		opts.Role = "admin"
	}
	res := ValidateDir(opts.AppDir)
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("validation failed: %s", strings.Join(res.Errors, "; "))
	}
	manifest := res.Manifest
	absApp, err := filepath.Abs(opts.AppDir)
	if err != nil {
		return nil, fmt.Errorf("resolve app dir: %w", err)
	}
	devDir := opts.DevDir
	if devDir == "" {
		devDir = filepath.Join(absApp, ".osdir-dev")
	}
	prefix := "/apps/" + manifest.ID

	if manifest.Service == nil {
		// 静态应用：直接托管 ui/，无需子进程与开发数据目录。
		static := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serveStatic(w, r, filepath.Join(absApp, "ui"), prefix)
		})
		return &Dev{
			Prefix:  prefix,
			AppID:   manifest.ID,
			handler: wrapPrefix(prefix, static),
			cleanup: func() error { return nil },
		}, nil
	}

	svc := manifest.Service
	dataDir := filepath.Join(devDir, "data")
	configDir := filepath.Join(devDir, "config")
	runDir := filepath.Join(devDir, "run")
	for _, d := range []string{dataDir, configDir, runDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("create dev dir %s: %w", d, err)
		}
	}

	upstreamKind := svc.Upstream.Kind
	if upstreamKind == "" {
		upstreamKind = "unix"
	}
	// env 是子进程环境：先剔除宿主已有的 OSDIR_APP_*，再注入本次开发会话值。
	env := filterOutEnv(os.Environ(), "OSDIR_APP_")
	env = append(env,
		"OSDIR_APP_ID="+manifest.ID,
		"OSDIR_APP_DATA_DIR="+dataDir,
		"OSDIR_APP_CONFIG_DIR="+configDir,
	)
	var (
		socketPath string
		targetHost string
		transport  *http.Transport
	)
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	switch upstreamKind {
	case "unix":
		socketPath = filepath.Join(runDir, "app.sock")
		// 清理上次异常退出可能残留的 socket 文件。
		_ = os.Remove(socketPath)
		env = append(env, "OSDIR_APP_SOCKET="+socketPath)
		targetHost = "app"
		transport = &http.Transport{
			Proxy:             nil,
			ForceAttemptHTTP2: false,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socketPath)
			},
			MaxIdleConns:    10,
			IdleConnTimeout: 30 * time.Second,
		}
	case "tcp":
		// 向内核申请一个空闲本地端口；关闭监听后把端口注入 OSDIR_APP_PORT 供子进程监听。
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("allocate tcp port: %w", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		env = append(env, "OSDIR_APP_PORT="+strconv.Itoa(port))
		targetHost = "127.0.0.1:" + strconv.Itoa(port)
		transport = &http.Transport{
			Proxy:             nil,
			ForceAttemptHTTP2: false,
			DialContext:       dialer.DialContext,
			MaxIdleConns:      10,
			IdleConnTimeout:   30 * time.Second,
		}
	default:
		return nil, fmt.Errorf("unsupported upstream kind %q", upstreamKind)
	}

	execPath := filepath.Join(absApp, filepath.FromSlash(svc.Command[0]))
	cmd := exec.Command(execPath, svc.Command[1:]...)
	cmd.Dir = absApp
	cmd.Env = env
	output := opts.Output
	if output == nil {
		output = io.Discard
	}
	cmd.Stdout = output
	cmd.Stderr = output
	if err := cmd.Start(); err != nil {
		transport.CloseIdleConnections()
		return nil, fmt.Errorf("start service %s: %w", svc.Command[0], err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	// 等待上游就绪：Unix socket 尝试连接 socket 文件，TCP 尝试连接 127.0.0.1:port。
	readyDeadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(readyDeadline) {
		select {
		case err := <-waitCh:
			transport.CloseIdleConnections()
			return nil, fmt.Errorf("service exited before ready: %v", err)
		default:
		}
		var conn net.Conn
		var err error
		if upstreamKind == "unix" {
			conn, err = dialer.DialContext(ctx, "unix", socketPath)
		} else {
			conn, err = dialer.DialContext(ctx, "tcp", targetHost)
		}
		if err == nil {
			_ = conn.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		_ = cmd.Process.Kill()
		<-waitCh
		transport.CloseIdleConnections()
		return nil, errors.New("service did not become ready within 5s")
	}

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      log.New(output, "osdir-app dev proxy: ", log.LstdFlags),
		Rewrite: func(pr *httputil.ProxyRequest) {
			// 路径剥离 /apps/<id> 前缀后转发，保留 query。
			rest := strings.TrimPrefix(pr.In.URL.Path, prefix)
			if rest == "" {
				rest = "/"
			}
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = targetHost
			pr.Out.URL.Path = rest
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			// 清洗客户端伪造的 Cookie、X-Osdir-*、X-Forwarded-* 与 Forwarded。
			for key := range pr.Out.Header {
				lower := strings.ToLower(key)
				if strings.HasPrefix(lower, "x-osdir-") ||
					strings.HasPrefix(lower, "x-forwarded-") ||
					lower == "forwarded" || lower == "cookie" {
					pr.Out.Header.Del(key)
				}
			}
			// 注入模拟 osdir 身份与子路径前缀（与生产统一网关保持一致）。
			hdr := pr.Out.Header
			hdr.Set("X-Forwarded-Prefix", prefix)
			hdr.Set("X-Osdir-User-Id", strconv.FormatInt(opts.UserID, 10))
			hdr.Set("X-Osdir-User", opts.Username)
			hdr.Set("X-Osdir-Role", opts.Role)
			hdr.Set("X-Osdir-App-Id", manifest.ID)
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
			writeDevError(rw, http.StatusBadGateway, "GATEWAY_UPSTREAM", "upstream unavailable")
		},
	}

	closeOnce := sync.Once{}
	var closeErr error
	cleanup := func() error {
		closeOnce.Do(func() {
			transport.CloseIdleConnections()
			if cmd.Process != nil {
				// 先发送 SIGTERM 并等待 2 秒，超时再强杀，避免残留子进程/端口/socket。
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-waitCh:
				case <-time.After(2 * time.Second):
					_ = cmd.Process.Kill()
					<-waitCh
				}
			}
			// 清理运行目录（socket 等）；保留 data/config 以便本地调试数据延续。
			_ = os.RemoveAll(runDir)
		})
		return closeErr
	}
	dev := &Dev{
		Prefix:  prefix,
		AppID:   manifest.ID,
		handler: wrapPrefix(prefix, proxy),
		cleanup: cleanup,
	}
	// ctx 取消时自动清理，防止调用方遗忘 Close 留下子进程。
	if ctx != nil {
		go func() {
			<-ctx.Done()
			_ = dev.Close()
		}()
	}
	return dev, nil
}

// wrapPrefix 为处理器加上 `/apps/<id>` 路由约束：
// 精确路径 `/apps/<id>` 重定向到 `/apps/<id>/`（保证相对资源路径正确）；
// 非前缀路径、含 NUL 或 `..` 路径段返回 404 JSON 错误信封。
func wrapPrefix(prefix string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == prefix {
			http.Redirect(w, r, prefix+"/", http.StatusMovedPermanently)
			return
		}
		if !strings.HasPrefix(p, prefix+"/") {
			writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "not found")
			return
		}
		if strings.ContainsRune(p, 0) {
			writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "invalid path")
			return
		}
		for _, part := range strings.Split(p, "/") {
			if part == ".." {
				writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "invalid path")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// serveStatic 在 /apps/<id>/* 下托管 uiDir，规则与生产网关静态托管一致：
// 优先返回目标文件或目录 index.html；文件不存在且请求无扩展名时回退根 index.html；
// 所有解析符号链接后的真实路径必须仍位于 uiDir 内，否则拒绝。
func serveStatic(w http.ResponseWriter, r *http.Request, uiDir, prefix string) {
	rootResolved, err := filepath.EvalSymlinks(uiDir)
	if err != nil {
		writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "app files not found")
		return
	}
	rootResolved = filepath.Clean(rootResolved)
	relPath := strings.TrimPrefix(r.URL.Path, prefix)
	if relPath == "" {
		relPath = "/"
	}
	cleaned := path.Clean("/" + strings.TrimPrefix(relPath, "/"))
	rel := strings.TrimPrefix(cleaned, "/")
	candidate := filepath.Join(rootResolved, filepath.FromSlash(rel))
	if !withinRoot(rootResolved, candidate) {
		writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "not found")
		return
	}
	servePath := ""
	if info, err := os.Stat(candidate); err == nil {
		if info.IsDir() {
			index := filepath.Join(candidate, "index.html")
			if idxInfo, idxErr := os.Stat(index); idxErr == nil && !idxInfo.IsDir() {
				servePath = index
			}
		} else if info.Mode().IsRegular() {
			servePath = candidate
		}
	}
	if servePath == "" {
		// 带扩展名的资源请求不存在直接 404，其余按 SPA 回退到根 index.html。
		if path.Ext(rel) != "" {
			writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "not found")
			return
		}
		servePath = filepath.Join(rootResolved, "index.html")
	}
	resolved, err := filepath.EvalSymlinks(servePath)
	if err != nil || !withinRoot(rootResolved, resolved) {
		writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "not found")
		return
	}
	f, err := os.Open(resolved)
	if err != nil {
		writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeDevError(w, http.StatusNotFound, "DEV_NOT_FOUND", "not found")
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(resolved))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, filepath.Base(resolved), info.ModTime(), f)
}

// writeDevError 写与 osdir 网关一致的 JSON 错误信封。
func writeDevError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// filterOutEnv 从环境变量切片中移除指定前缀的条目（格式 KEY=VALUE）。
func filterOutEnv(env []string, prefix string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// RunDev 启动本地开发 HTTP 服务并阻塞直到 ctx 取消或服务异常退出。
// 监听 opts.Listen（默认 127.0.0.1:18090），启动成功后在 opts.Output（默认 os.Stdout）
// 打印访问 URL；ctx 取消时优雅关闭 HTTP 服务并清理子进程与运行目录。
func RunDev(ctx context.Context, opts DevOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Listen == "" {
		opts.Listen = "127.0.0.1:18090"
	}
	out := opts.Output
	if out == nil {
		out = os.Stdout
	}
	opts.Output = out
	dev, err := NewDev(ctx, opts)
	if err != nil {
		return err
	}
	defer dev.Close()
	ln, err := net.Listen("tcp", opts.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", opts.Listen, err)
	}
	url := "http://" + ln.Addr().String() + dev.Prefix + "/"
	fmt.Fprintf(out, "osdir-app dev: %s (Ctrl-C 退出)\n", url)
	srv := &http.Server{
		Handler:           dev.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		<-serveErr
		_ = dev.Close()
		return nil
	case err := <-serveErr:
		_ = dev.Close()
		return err
	}
}

// 确保 apps 包在编译期被引用（Manifest 类型通过 ValidateResult 已使用）。
var _ = apps.Manifest{}
