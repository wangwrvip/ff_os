package httpapi

import (
	"context"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ffos/internal/apps"
)

// writeAppError 把 apps 包错误映射为 HTTP 状态码与语义错误码。
func writeAppError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, apps.ErrPackageInvalid), errors.Is(err, apps.ErrInvalid):
		writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "invalid app package or parameters")
	case errors.Is(err, apps.ErrCommandInvalid):
		writeError(w, http.StatusBadRequest, "APP_COMMAND_INVALID", "invalid app service command")
	case errors.Is(err, apps.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "APP_EXISTS", "app already installed")
	case errors.Is(err, apps.ErrNotFound):
		writeError(w, http.StatusNotFound, "APP_NOT_FOUND", "app not found")
	case errors.Is(err, apps.ErrForbidden):
		writeError(w, http.StatusForbidden, "FORBIDDEN", "app access denied")
	case errors.Is(err, apps.ErrNoService):
		writeError(w, http.StatusConflict, "APP_NO_SERVICE", "app has no service")
	case errors.Is(err, apps.ErrDockerUnavailable):
		writeError(w, http.StatusConflict, "APP_DOCKER_UNAVAILABLE", "docker group or socket unavailable")
	case errors.Is(err, apps.ErrRootUnavailable):
		writeError(w, http.StatusConflict, "APP_ROOT_UNAVAILABLE", "root permission unavailable")
	case errors.Is(err, apps.ErrAppKeyUnconfigured):
		writeError(w, http.StatusForbidden, "APP_KEY_UNCONFIGURED", "app authorization key is not configured")
	case errors.Is(err, apps.ErrAppKeyInvalid):
		writeError(w, http.StatusForbidden, "APP_KEY_INVALID", "app authorization key missing or invalid")
	default:
		log.Printf("apps: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
	}
}

// findAppView 在列表中查找指定应用视图；找不到返回 ErrNotFound。
func findAppView(list []apps.AppView, id string) (apps.AppView, error) {
	for _, app := range list {
		if app.ID == id {
			return app, nil
		}
	}
	return apps.AppView{}, apps.ErrNotFound
}

// handleAppIcon 返回应用图标（GET /apps/{id}/icon，所有已登录且有权限的用户可读）。
// 图标来自安装目录中 manifest.icon 指向的常规文件；响应带私有缓存与 nosniff。
func (s *Server) handleAppIcon(w http.ResponseWriter, r *http.Request) {
	actor, ok := UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
		return
	}
	iconPath, err := s.appsMgr.IconPath(r.Context(), actor.UserID, actor.Role, r.PathValue("id"))
	if err != nil {
		writeAppError(w, err)
		return
	}
	f, err := os.Open(iconPath)
	if err != nil {
		writeAppError(w, apps.ErrNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeAppError(w, apps.ErrNotFound)
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(iconPath))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, filepath.Base(iconPath), info.ModTime(), f)
}

// handleListApps 返回当前用户可见的应用列表（GET /apps）。
func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFromContext(r.Context())
	list, err := s.appsMgr.List(r.Context(), actor.UserID, actor.Role)
	if err != nil {
		writeAppError(w, err)
		return
	}
	if list == nil {
		list = []apps.AppView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": list})
}

// handleInstallApp 上传并安装应用包（POST /apps/install，multipart 字段 package，仅管理员）。
func (s *Server) handleInstallApp(w http.ResponseWriter, r *http.Request) {
	// 使用 MultipartReader 流式读取应用包，直接交给 Manager.Install 解压，避免大包落盘到系统临时目录。
	r.Body = http.MaxBytesReader(w, r.Body, apps.MaxPackageBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "invalid multipart form")
		return
	}
	var packagePart io.ReadCloser
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			if strings.Contains(nextErr.Error(), "request body too large") {
				writeError(w, http.StatusRequestEntityTooLarge, "APP_PACKAGE_TOO_LARGE", "app package exceeds size limit")
				return
			}
			writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "invalid multipart form")
			return
		}
		if part.FormName() == "package" {
			packagePart = part
			break
		}
		_ = part.Close()
	}
	if packagePart == nil {
		writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "missing package field")
		return
	}
	defer packagePart.Close()
	actor, _ := UserFromContext(r.Context())
	view, err := s.appsMgr.Install(r.Context(), packagePart, actor.UserID)
	if err != nil {
		s.auditFromRequest(r, "app.install", "package", "error", err.Error())
		writeAppError(w, err)
		return
	}
	s.auditFromRequest(r, "app.install", view.ID, "ok", "")
	writeJSON(w, http.StatusCreated, map[string]any{"app": view})
}

// handleUninstallApp 卸载应用（DELETE /apps/{id}?deleteData=true|false，仅管理员）。
func (s *Server) handleUninstallApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deleteData := false
	if raw := r.URL.Query().Get("deleteData"); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "invalid deleteData flag")
			return
		}
		deleteData = parsed
	}
	if err := s.appsMgr.Uninstall(r.Context(), id, deleteData); err != nil {
		s.auditFromRequest(r, "app.uninstall", id, "error", err.Error())
		writeAppError(w, err)
		return
	}
	s.auditFromRequest(r, "app.uninstall", id, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleAppStart 启动应用服务（POST /apps/{id}/start，仅管理员）。
func (s *Server) handleAppStart(w http.ResponseWriter, r *http.Request) {
	s.handleAppLifecycleAction(w, r, "start", "app.start", s.appsMgr.Start)
}

// handleAppStop 停止应用服务（POST /apps/{id}/stop，仅管理员）。
func (s *Server) handleAppStop(w http.ResponseWriter, r *http.Request) {
	s.handleAppLifecycleAction(w, r, "stop", "app.stop", s.appsMgr.Stop)
}

// handleAppRestart 重启应用服务（POST /apps/{id}/restart，仅管理员）。
func (s *Server) handleAppRestart(w http.ResponseWriter, r *http.Request) {
	s.handleAppLifecycleAction(w, r, "restart", "app.restart", s.appsMgr.Restart)
}

// handleAppLifecycleAction 复用启停/重启处理逻辑并记录审计。
func (s *Server) handleAppLifecycleAction(
	w http.ResponseWriter,
	r *http.Request,
	_ string,
	auditAction string,
	action func(ctx context.Context, id string) error,
) {
	id := r.PathValue("id")
	if err := action(r.Context(), id); err != nil {
		s.auditFromRequest(r, auditAction, id, "error", err.Error())
		writeAppError(w, err)
		return
	}
	s.auditFromRequest(r, auditAction, id, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// updateAppRequest 是 PATCH /apps/{id} 请求体（字段可选）。
type updateAppRequest struct {
	Autostart      *bool    `json:"autostart"`
	AllowedUserIDs *[]int64 `json:"allowedUserIds"`
}

// handleUpdateApp 更新应用自启/授权（PATCH /apps/{id}，仅管理员）。
func (s *Server) handleUpdateApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req updateAppRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Autostart == nil && req.AllowedUserIDs == nil {
		writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "nothing to update")
		return
	}
	if err := s.appsMgr.UpdateSettings(r.Context(), id, req.Autostart, req.AllowedUserIDs); err != nil {
		s.auditFromRequest(r, "app.update", id, "error", err.Error())
		writeAppError(w, err)
		return
	}
	actor, _ := UserFromContext(r.Context())
	list, err := s.appsMgr.List(r.Context(), actor.UserID, actor.Role)
	if err != nil {
		writeAppError(w, err)
		return
	}
	view, err := findAppView(list, id)
	if err != nil {
		writeAppError(w, err)
		return
	}
	s.auditFromRequest(r, "app.update", id, "ok", "")
	writeJSON(w, http.StatusOK, map[string]any{"app": view})
}

// handleAppLogs 返回应用日志（GET /apps/{id}/logs?lines=200）。
// 管理员或应用授权用户可读取；静态应用返回空列表。
func (s *Server) handleAppLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lines := 200
	if raw := r.URL.Query().Get("lines"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "APP_PACKAGE_INVALID", "invalid lines parameter")
			return
		}
		// 设计 6.5：日志最多返回 500 行。
		if n > 500 {
			n = 500
		}
		lines = n
	}
	actor, _ := UserFromContext(r.Context())
	if _, err := s.appsMgr.Target(r.Context(), actor.UserID, actor.Role, id); err != nil {
		writeAppError(w, err)
		return
	}
	result, err := s.appsMgr.Logs(r.Context(), id, lines)
	if err != nil {
		writeAppError(w, err)
		return
	}
	if result == nil {
		result = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": result})
}
