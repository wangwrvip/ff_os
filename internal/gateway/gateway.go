// Package gateway 实现统一应用网关：/apps/<id>/* 的权限校验、静态应用托管，
// 以及到服务应用上游（Unix socket 或 127.0.0.1 TCP）的反向代理与身份头注入/清洗。
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"osdir/internal/apps"
)

// TargetChecker 解析用户请求的应用目标（实现为 apps.Manager.Target）。
type TargetChecker interface {
	Target(ctx context.Context, userID int64, role, appID string) (apps.Target, error)
}

// Handler 是应用网关处理器：负责鉴权后的路径解析、静态托管与反向代理。
type Handler struct {
	checker TargetChecker
}

// New 创建应用网关处理器。
func New(checker TargetChecker) *Handler {
	return &Handler{checker: checker}
}

// usernameCtxKey 是 context 中保存当前会话用户名的私有键类型。
type usernameCtxKey struct{}

// WithUsername 把已认证调用的用户名写入 context，供代理注入 X-Osdir-User。
func WithUsername(ctx context.Context, username string) context.Context {
	return context.WithValue(ctx, usernameCtxKey{}, username)
}

// usernameFromContext 从 context 取出用户名（缺失返回空串）。
func usernameFromContext(ctx context.Context) string {
	name, _ := ctx.Value(usernameCtxKey{}).(string)
	return name
}

// appIDPattern 与 manifest id 规则一致。
var appIDPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,62}[a-z0-9])?$`)

// writeGatewayError 写统一 JSON 错误信封（与 httpapi 层格式一致）。
func writeGatewayError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// splitAppPath 从 /apps/<id>/<rest> 中解析 appID 与剩余路径（保留前导斜杠，空路径为 "/"）。
func splitAppPath(p string) (appID, relPath string, ok bool) {
	if !strings.HasPrefix(p, "/apps/") {
		return "", "", false
	}
	rest := strings.TrimPrefix(p, "/apps/")
	if rest == "" {
		return "", "", false
	}
	if idx := strings.Index(rest, "/"); idx >= 0 {
		appID = rest[:idx]
		relPath = rest[idx:]
	} else {
		appID = rest
		relPath = "/"
	}
	if appID == "" {
		return "", "", false
	}
	if relPath == "" {
		relPath = "/"
	}
	return appID, relPath, true
}

// validRelPath 拒绝含 NUL 或 ".." 段的剩余路径，防止静态文件逃逸与敏感路径转发。
func validRelPath(relPath string) bool {
	if strings.ContainsRune(relPath, 0) {
		return false
	}
	for _, part := range strings.Split(relPath, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// Serve 处理一个已认证的 /apps/<id>/* 请求。用户身份由外层 requireUser 解析后传入。
func (h *Handler) Serve(w http.ResponseWriter, r *http.Request, userID int64, role string) {
	appID, relPath, ok := splitAppPath(r.URL.Path)
	if !ok || !appIDPattern.MatchString(appID) {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "app not found")
		return
	}
	if !validRelPath(relPath) {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "invalid path")
		return
	}
	target, err := h.checker.Target(r.Context(), userID, role, appID)
	if err != nil {
		switch {
		case errors.Is(err, apps.ErrForbidden):
			writeGatewayError(w, http.StatusForbidden, "APP_FORBIDDEN", "app access denied")
		case errors.Is(err, apps.ErrNotFound):
			writeGatewayError(w, http.StatusNotFound, "APP_NOT_FOUND", "app not found")
		default:
			log.Printf("gateway target %s: %v", appID, err)
			writeGatewayError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		}
		return
	}
	switch target.Kind {
	case "static":
		serveStatic(w, r, target, relPath)
	case "unix", "tcp":
		serveProxy(w, r, target, relPath, userID, role, appID)
	default:
		log.Printf("gateway app %s: unsupported upstream kind %q", appID, target.Kind)
		writeGatewayError(w, http.StatusBadGateway, "GATEWAY_UPSTREAM", "upstream unavailable")
	}
}

// withinRoot 判断 target 是否等于或位于 root 目录内（解析后路径分段比较）。
func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// serveStatic 托管静态应用文件：优先返回请求文件或目录 index.html；
// 文件不存在且请求无扩展名时回退到根 index.html（SPA）；所有解析后的真实路径必须仍在 UIDir 内。
func serveStatic(w http.ResponseWriter, r *http.Request, target apps.Target, relPath string) {
	rootResolved, err := filepath.EvalSymlinks(target.UIDir)
	if err != nil {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "app files not found")
		return
	}
	rootResolved = filepath.Clean(rootResolved)

	cleaned := path.Clean("/" + strings.TrimPrefix(relPath, "/"))
	rel := strings.TrimPrefix(cleaned, "/")
	candidate := filepath.Join(rootResolved, filepath.FromSlash(rel))
	if !withinRoot(rootResolved, candidate) {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "not found")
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
		// 不存在或目录无 index：带扩展名的资源请求直接 404，其余按 SPA 回退 index.html。
		if path.Ext(rel) != "" {
			writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "not found")
			return
		}
		servePath = filepath.Join(rootResolved, "index.html")
	}
	resolved, err := filepath.EvalSymlinks(servePath)
	if err != nil || !withinRoot(rootResolved, resolved) {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "not found")
		return
	}
	f, err := os.Open(resolved)
	if err != nil {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeGatewayError(w, http.StatusNotFound, "GATEWAY_NOT_FOUND", "not found")
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(resolved))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, filepath.Base(resolved), info.ModTime(), f)
}

// serveProxy 反向代理由静态网关路径剥离前缀后的请求到服务应用上游：
// - 清洗客户端传入的 Cookie、X-Osdir-*、X-Forwarded-* 与 Forwarded；
// - 注入当前会话身份与 X-Forwarded-Prefix；
// - 保持 query、流式刷新与 Upgrade（WebSocket）支持；上游不可用返回 502 JSON。
func serveProxy(w http.ResponseWriter, r *http.Request, target apps.Target, relPath string, userID int64, role, appID string) {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var (
		transport  *http.Transport
		targetHost string
	)
	if target.Kind == "unix" {
		socket := target.UpstreamAddr
		transport = &http.Transport{
			Proxy:             nil,
			ForceAttemptHTTP2: false,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
			MaxIdleConns:    10,
			IdleConnTimeout: 30 * time.Second,
		}
		targetHost = "app"
	} else {
		transport = &http.Transport{
			Proxy:             nil,
			ForceAttemptHTTP2: false,
			DialContext:       dialer.DialContext,
			MaxIdleConns:      10,
			IdleConnTimeout:   30 * time.Second,
		}
		targetHost = target.UpstreamAddr
	}
	defer transport.CloseIdleConnections()

	username := usernameFromContext(r.Context())
	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			// 路径已剥离 /apps/<id> 前缀；保留原始 query 与编码。
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = targetHost
			pr.Out.URL.Path = relPath
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery

			// 清洗所有客户端伪造的身份与转发头，以及站点 Cookie（不泄露给应用上游）。
			for key := range pr.Out.Header {
				lower := strings.ToLower(key)
				if strings.HasPrefix(lower, "x-osdir-") ||
					strings.HasPrefix(lower, "x-forwarded-") ||
					lower == "forwarded" || lower == "cookie" {
					pr.Out.Header.Del(key)
				}
			}
			header := pr.Out.Header
			header.Set("X-Forwarded-Prefix", "/apps/"+appID)
			header.Set("X-Osdir-User-Id", strconv.FormatInt(userID, 10))
			header.Set("X-Osdir-User", username)
			header.Set("X-Osdir-Role", role)
			header.Set("X-Osdir-App-Id", appID)
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			log.Printf("gateway upstream %s: %v", appID, err)
			writeGatewayError(rw, http.StatusBadGateway, "GATEWAY_UPSTREAM", "upstream unavailable")
		},
	}
	proxy.ServeHTTP(w, r)
}
