package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// 默认配置常量。
const (
	defaultMaxSessions          = 8
	defaultIdleTimeout          = 30 * time.Minute
	minIdleTimeout              = 10 * time.Millisecond // 测试可注入更短超时
	defaultConnectTimeout       = 10 * time.Second
	defaultConfirmTimeout       = 2 * time.Minute
	defaultWriteTimeout         = 10 * time.Second
	wsHardReadLimit       int64 = 1 << 20 // 1 MiB 硬上限；超过 64 KiB 由应用层返回语义错误
	maxSessionsLimit            = 64
)

// Config 是应用运行配置（环境变量或测试注入）。
// DataDir 为 known_hosts 数据目录；UIDir 为前端静态资源目录；
// MaxSessions 为并发会话上限；IdleTimeout 为空闲超时；ConnectTimeout 为 SSH 连接超时；
// ConfirmTimeout 为等待用户确认主机密钥的超时。
type Config struct {
	DataDir        string
	UIDir          string
	MaxSessions    int
	IdleTimeout    time.Duration
	ConnectTimeout time.Duration
	ConfirmTimeout time.Duration
}

// DefaultConfig 返回默认运行配置（DataDir/UIDir 由调用方或环境变量填写）。
func DefaultConfig() Config {
	return Config{
		DataDir:        filepath.Join(".ffos-dev", "data"),
		UIDir:          "ui",
		MaxSessions:    defaultMaxSessions,
		IdleTimeout:    defaultIdleTimeout,
		ConnectTimeout: defaultConnectTimeout,
		ConfirmTimeout: defaultConfirmTimeout,
	}
}

// applyDefaults 填充零值字段并校验范围。
func (c *Config) applyDefaults() error {
	if c.DataDir == "" {
		c.DataDir = filepath.Join(".ffos-dev", "data")
	}
	if c.UIDir == "" {
		c.UIDir = "ui"
	}
	if c.MaxSessions == 0 {
		c.MaxSessions = defaultMaxSessions
	}
	if c.MaxSessions < 1 || c.MaxSessions > maxSessionsLimit {
		return fmt.Errorf("max sessions must be 1-%d", maxSessionsLimit)
	}
	if c.IdleTimeout == 0 {
		c.IdleTimeout = defaultIdleTimeout
	}
	if c.IdleTimeout < minIdleTimeout {
		c.IdleTimeout = minIdleTimeout
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = defaultConnectTimeout
	}
	if c.ConfirmTimeout <= 0 {
		c.ConfirmTimeout = defaultConfirmTimeout
	}
	return nil
}

// App 是 SSH 终端应用核心：持有 known_hosts 存储、会话槽位与静态资源根。
// slots 通道容量为 MaxSessions，占用表示一个连接中或已建立的会话。
type App struct {
	cfg      Config
	store    *HostKeyStore
	uiRoot   string
	slots    chan struct{}
	nextID   atomic.Uint64
	upgrader websocket.Upgrader
}

// NewApp 校验配置、准备数据目录与 known_hosts、解析 UI 目录并返回应用实例。
func NewApp(cfg Config) (*App, error) {
	if err := cfg.applyDefaults(); err != nil {
		return nil, err
	}
	store, err := NewHostKeyStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	uiAbs, err := filepath.Abs(cfg.UIDir)
	if err != nil {
		return nil, fmt.Errorf("resolve ui dir: %w", err)
	}
	if info, err := os.Stat(uiAbs); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("ui dir not found: %s", cfg.UIDir)
	}
	a := &App{
		cfg:    cfg,
		store:  store,
		uiRoot: filepath.Clean(uiAbs),
		slots:  make(chan struct{}, cfg.MaxSessions),
	}
	a.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     checkSameOrigin,
	}
	return a, nil
}

// checkSameOrigin 校验 WebSocket Origin：非浏览器请求（无 Origin）允许；
// 有 Origin 时要求主机与请求 Host 一致（经网关转发时保持原 Host）。
func checkSameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// Handler 返回应用 HTTP 处理器：/ws 为终端 WebSocket，其余路径托管 ui/ 静态资源。
func (a *App) Handler() http.Handler {
	// 不使用 ServeMux：其自动路径清理会先返回 301，掩盖对含 .. 原始路径的拒绝。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			a.handleWS(w, r)
			return
		}
		a.handleStatic(w, r)
	})
}

// acquireSlot 尝试占用一个并发会话槽位；已满返回 false。
func (a *App) acquireSlot() bool {
	select {
	case a.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

// releaseSlot 释放一个会话槽位（无占用时为空操作）。
func (a *App) releaseSlot() {
	select {
	case <-a.slots:
	default:
	}
}

// activeSlots 返回当前占用槽位数（供测试检查资源清理）。
func (a *App) activeSlots() int { return len(a.slots) }

// writeHTTPError 写 HTTP JSON 错误信封。
func writeHTTPError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// parseIdentity 从网关注入头解析当前用户身份；缺少或非法返回错误（握手前拒绝 401）。
func parseIdentity(r *http.Request) (int64, string, string, error) {
	idStr := strings.TrimSpace(r.Header.Get("X-Ffos-User-Id"))
	username := r.Header.Get("X-Ffos-User")
	role := r.Header.Get("X-Ffos-Role")
	if idStr == "" || username == "" {
		return 0, "", "", errors.New("missing identity headers")
	}
	uid, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || uid <= 0 {
		return 0, "", "", errors.New("invalid identity headers")
	}
	if strings.ContainsAny(username, "\x00\r\n") || len(username) > 128 {
		return 0, "", "", errors.New("invalid identity headers")
	}
	return uid, username, role, nil
}

// handleWS 校验身份头、升级 WebSocket 并进入消息循环；断开时清理所有会话资源。
func (a *App) handleWS(w http.ResponseWriter, r *http.Request) {
	uid, username, role, err := parseIdentity(r)
	if err != nil {
		writeHTTPError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing or invalid identity")
		return
	}
	if r.Method != http.MethodGet {
		writeHTTPError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
		return
	}
	conn, err := a.upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade 已写出错误响应；不重复写。
		return
	}
	conn.SetReadLimit(wsHardReadLimit)
	ws := &wsConn{ws: conn}
	st := &connState{
		app:      a,
		ws:       ws,
		userID:   uid,
		username: username,
		role:     role,
	}
	defer st.shutdown()
	defer ws.close()

	for {
		_, data, err := ws.readMessage()
		if err != nil {
			return
		}
		if len(data) > maxMessageBytes {
			ws.sendError(codeInvalidRequest, "message too large")
			continue
		}
		var env clientEnvelope
		if pe := decodeJSON(data, &env); pe != nil {
			ws.sendError(pe.Code, pe.Message)
			continue
		}
		if pe := checkVersion(env.V); pe != nil {
			ws.sendError(pe.Code, pe.Message)
			continue
		}
		switch env.Type {
		case "connect":
			a.handleConnectMessage(st, data)
		case "hostkey-confirm":
			a.handleHostKeyConfirm(st, data)
		case "input":
			a.handleInput(st, data)
		case "resize":
			a.handleResize(st, data)
		case "disconnect":
			a.handleDisconnect(st)
			return
		default:
			ws.sendError(codeInvalidRequest, "unknown message type")
		}
	}
}

// wsConn 封装 WebSocket 连接，序列化写入（gorilla 只允许一个并发写者）。
type wsConn struct {
	ws        *websocket.Conn
	writeMu   sync.Mutex
	closeOnce sync.Once
}

// readMessage 读取下一条文本/二进制消息（当前协议只使用文本）。
func (c *wsConn) readMessage() (int, []byte, error) {
	return c.ws.ReadMessage()
}

// writeJSON 序列化并写入一条 JSON 文本消息；写超时 10 秒。
func (c *wsConn) writeJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(defaultWriteTimeout))
	return c.ws.WriteMessage(websocket.TextMessage, data)
}

// sendServer 发送服务端协议消息。
func (c *wsConn) sendServer(m ServerMessage) error {
	m.V = protoVersion
	return c.writeJSON(m)
}

// sendError 发送语义错误消息（code + 通用消息）。
func (c *wsConn) sendError(code, message string) {
	if message == "" {
		message = codeMessage(code)
	}
	_ = c.sendServer(ServerMessage{Type: "error", Code: code, Message: message})
}

// close 关闭底层 WebSocket（幂等）。
func (c *wsConn) close() {
	c.closeOnce.Do(func() { _ = c.ws.Close() })
}

// handleStatic 托管 ui/ 下的静态资源：入口为 index.html，资源使用相对路径。
// 拒绝含 NUL、`..` 或反斜杠的路径以及解析符号链接后逃出 uiRoot 的路径。
func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw := r.URL.Path
	if strings.ContainsRune(raw, 0) || strings.Contains(raw, "\\") {
		http.NotFound(w, r)
		return
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			http.NotFound(w, r)
			return
		}
	}
	rel := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(raw, "/")), "/")
	if rel == "" || rel == "." {
		rel = "index.html"
	}
	target := filepath.Join(a.uiRoot, filepath.FromSlash(rel))
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, "index.html")
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || !withinDir(a.uiRoot, resolved) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(resolved)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(resolved))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	// index.html 不缓存，避免升级应用后浏览器继续使用旧页面。
	if filepath.Base(resolved) == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, filepath.Base(resolved), info.ModTime(), io.ReadSeeker(f))
}

// withinDir 判断 target 是否位于 root 内（均应为清理后的绝对路径）。
func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
