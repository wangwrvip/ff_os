// Package main 实现 ffos SSH 终端应用的后端服务：
// 静态页面与离线 xterm.js 资源托管、WebSocket 会话端点、SSH 连接桥接、
// PTY/resize、主机密钥 known_hosts 校验（TOFU/变化拒绝）、会话上限与空闲超时。
package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// main 从 ffos 注入的环境变量读取监听与数据目录配置并启动 HTTP 服务。
// 监听优先 FFOS_APP_SOCKET（Unix socket），否则 FFOS_APP_PORT（127.0.0.1），
// 本地开发两者都未设置时监听 127.0.0.1:18090。
// 环境变量：
// - FFOS_APP_SOCKET / FFOS_APP_PORT：监听地址；
// - FFOS_APP_DATA_DIR：known_hosts 数据目录（默认 .ffos-dev/data）；
// - FFOS_SSH_MAX_SESSIONS：并发会话上限（默认 8，范围 1-64）；
// - FFOS_SSH_IDLE_TIMEOUT：会话空闲超时（Go duration，默认 30m）。
func main() {
	cfg := DefaultConfig()
	if dataDir := os.Getenv("FFOS_APP_DATA_DIR"); dataDir != "" {
		cfg.DataDir = dataDir
	}
	if v := os.Getenv("FFOS_SSH_MAX_SESSIONS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 64 {
			cfg.MaxSessions = n
		} else {
			log.Printf("invalid FFOS_SSH_MAX_SESSIONS=%q, using default", v)
		}
	}
	if v := os.Getenv("FFOS_SSH_IDLE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= time.Second {
			cfg.IdleTimeout = d
		} else {
			log.Printf("invalid FFOS_SSH_IDLE_TIMEOUT=%q, using default", v)
		}
	}
	cfg.UIDir = envOrDefault("FFOS_APP_UI_DIR", "ui")
	app, err := NewApp(cfg)
	if err != nil {
		log.Fatalf("init app failed: %v", err)
	}

	var (
		ln   net.Listener
		addr string
	)
	if socket := os.Getenv("FFOS_APP_SOCKET"); socket != "" {
		// Unix socket：由 ffos 创建并 chown 的运行目录内监听；清理陈旧 socket。
		_ = os.MkdirAll(filepath.Dir(socket), 0o755)
		_ = os.Remove(socket)
		ln, err = net.Listen("unix", socket)
		addr = socket
	} else {
		port := os.Getenv("FFOS_APP_PORT")
		if port == "" {
			port = "18090"
		}
		addr = "127.0.0.1:" + port
		ln, err = net.Listen("tcp", addr)
	}
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	srv := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("ssh-terminal listening on %s", addr)
	if err := srv.Serve(ln); err != nil {
		log.Fatalf("serve failed: %v", err)
	}
}

// envOrDefault 读取环境变量，为空时返回默认值。
func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// String 返回便于日志显示的配置摘要（不包含任何凭据）。
func (c Config) String() string {
	return fmt.Sprintf("data=%s maxSessions=%d idle=%s", c.DataDir, c.MaxSessions, c.IdleTimeout)
}
