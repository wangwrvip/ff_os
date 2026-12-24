package httpapi

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"ffos/internal/apps"
	"ffos/internal/audit"
	"ffos/internal/auth"
	"ffos/internal/config"
	"ffos/internal/dockerdaemon"
	"ffos/internal/files"
	"ffos/internal/gateway"
	"ffos/internal/internalapps"
	"ffos/internal/metrics"
	"ffos/internal/platform"
	"ffos/internal/platform/ubuntu"
)

// 会话与登录保护常量。
const (
	sessionCookieName     = "ffos_session"
	sessionIdleTimeout    = 30 * time.Minute
	sessionAbsoluteExpiry = 12 * time.Hour
	loginMaxFailures      = 5
	loginLockoutWindow    = 5 * time.Minute
)

// ServerOption 用于定制 Server 依赖（测试与后续模块注入）。
type ServerOption func(*Server)

// Server 聚合 HTTP 路由与依赖。
type Server struct {
	db           *sql.DB
	cfg          config.Config
	now          func() time.Time
	audit        *audit.Logger
	limiter      *auth.RateLimiter
	ipLimiter    *auth.RateLimiter
	mux          *http.ServeMux
	platform     platform.Provider
	files        *files.Service
	appsMgr      *apps.Manager
	dockerDaemon *dockerdaemon.Store
	gateway      *gateway.Handler
	collector    *metrics.Collector
	history      *metrics.History
	hub          *metrics.Hub
	resmon       *metrics.DetailSampler
	// internalApps 是编译期启用的内部应用集合：决定注册哪些应用的路由、构造哪些服务。
	// 未启用应用对应的上面的服务字段保持 nil。
	internalApps internalapps.Set
	wsActive     atomic.Int32
}

// WithPlatform 注入平台适配器（测试使用 fake Provider；nil 时忽略）。
func WithPlatform(p platform.Provider) ServerOption {
	return func(s *Server) {
		if p != nil {
			s.platform = p
		}
	}
}

// WithApps 注入应用管理器（nil 时保留默认实例）。
func WithApps(m *apps.Manager) ServerOption {
	return func(s *Server) {
		if m != nil {
			s.appsMgr = m
		}
	}
}

// WithFiles 注入文件服务（nil 时保留按配置 data_root 创建的默认实例）。
func WithFiles(svc *files.Service) ServerOption {
	return func(s *Server) {
		if svc != nil {
			s.files = svc
		}
	}
}

// WithMetrics 注入状态监控组件（collector/history/hub 为 nil 时保留默认实例）。
func WithMetrics(collector *metrics.Collector, history *metrics.History, hub *metrics.Hub) ServerOption {
	return func(s *Server) {
		if collector != nil {
			s.collector = collector
		}
		if history != nil {
			s.history = history
		}
		if hub != nil {
			s.hub = hub
		}
	}
}

// WithDockerDaemon 注入 Docker daemon 设置存储（nil 时保留默认实例）。
func WithDockerDaemon(store *dockerdaemon.Store) ServerOption {
	return func(s *Server) {
		if store != nil {
			s.dockerDaemon = store
		}
	}
}

// WithResmon 注入资源监视器的按需采样器（nil 时忽略：应用启用时保留 initAppServices 构造的默认实例）。
// 测试用它指向假的 /proc 根目录，避免读取测试机的真实数据。
func WithResmon(sampler *metrics.DetailSampler) ServerOption {
	return func(s *Server) {
		if sampler != nil {
			s.resmon = sampler
		}
	}
}

// WithInternalApps 设置编译期启用的内部应用集合（nil 时忽略，保持默认的全量）。
// 只有启用的应用才会注册路由、创建默认服务；测试用它构造裁剪后的服务。
func WithInternalApps(set internalapps.Set) ServerOption {
	return func(s *Server) {
		if set != nil {
			s.internalApps = set
		}
	}
}

// NewServer 创建 HTTP 服务实例（默认时钟为 time.Now，默认启用全部内部应用）。
// 各应用依赖的服务只在对应内部应用启用、且未被选项注入时才创建默认实例；
// 生产入口 serve 会通过 WithFiles、WithMetrics、WithApps 注入与后台任务共享的实例。
func NewServer(db *sql.DB, cfg config.Config, opts ...ServerOption) *Server {
	// 文件管理固定根来自配置 data_root；测试/嵌入场景未设置 data_root 时回退到 data_dir，
	// 以避免在未配置时访问当前工作目录。
	dataRoot := cfg.DataRoot
	if dataRoot == "" {
		dataRoot = cfg.DataDir
	}
	s := &Server{
		db:           db,
		cfg:          cfg,
		now:          time.Now,
		internalApps: internalapps.All(),
	}
	s.audit = audit.NewLogger(db, func() time.Time { return s.now() })
	s.limiter = auth.NewRateLimiter(loginMaxFailures, loginLockoutWindow, func() time.Time { return s.now() })
	// 额外按来源 IP 限速，防止攻击者不断更换用户名绕过 username|IP 限速并灌入失败审计日志。
	s.ipLimiter = auth.NewRateLimiter(loginMaxFailures*4, loginLockoutWindow, func() time.Time { return s.now() })
	// 选项先于默认服务应用：调用方通过 WithFiles、WithMetrics、WithApps 注入的实例优先，
	// initAppServices 只为仍然为 nil 的依赖创建默认实例。
	for _, opt := range opts {
		opt(s)
	}
	s.initAppServices(dataRoot)
	s.mux = http.NewServeMux()
	s.routes()
	return s
}

// initAppServices 按启用的内部应用构造各应用的默认服务。
// 参数：dataRoot — 文件管理固定根所在目录（配置 data_root，未设置时回退为 data_dir），可以为空。
// 返回：无（结果写入 Server 的服务字段）。
// 错误：无。
// 注意：只在对应应用启用、且该依赖未被选项注入时才构造；未启用应用的字段保持 nil，
// 其路由不会注册，因此不会被访问到。应用与服务的对应关系见 routes 及各 register*Routes 方法。
func (s *Server) initAppServices(dataRoot string) {
	if s.internalApps.Enabled("devices") && s.platform == nil {
		s.platform = ubuntu.New(ubuntu.Options{})
	}
	if s.internalApps.Enabled("files") && s.files == nil {
		s.files = files.NewService(s.db, dataRoot)
	}
	if s.internalApps.Enabled("apps") {
		if s.appsMgr == nil {
			s.appsMgr = apps.NewManager(apps.ManagerOptions{DB: s.db, DataDir: s.cfg.DataDir, AppsDir: s.cfg.AppsDir, RunDir: s.cfg.RunDir, AppPublicKey: s.cfg.AppPublicKey})
		}
		// 统一应用网关依赖应用管理器，与应用中心同属 apps 应用。
		s.gateway = gateway.New(s.appsMgr)
	}
	if s.internalApps.Enabled("settings") && s.dockerDaemon == nil {
		s.dockerDaemon = dockerdaemon.New("/etc/docker/daemon.json", dockerdaemon.ExecRunner{})
	}
	if s.internalApps.Enabled("metrics") {
		if s.collector == nil {
			s.collector = metrics.NewCollector(metrics.Options{})
		}
		if s.history == nil {
			s.history = metrics.NewHistory(s.db, 7*24*time.Hour, time.Now)
		}
		if s.hub == nil {
			s.hub = metrics.NewHub()
		}
	}
	// 资源监视器只按请求采样，没有后台任务，所以只有一个采样器实例；它与状态监控互不依赖。
	if s.internalApps.Enabled("resource-manager") && s.resmon == nil {
		s.resmon = metrics.NewDetailSampler(metrics.Options{})
	}
}

// SetNow 注入测试用时钟（nil 时忽略）。
func (s *Server) SetNow(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// Handler 返回 HTTP 根处理器（含前端静态资源回退）。
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveWithStatic)
}

// routes 注册路由：核心路由始终注册，其余路由按启用的内部应用分组注册。
// 每条路由的归属由 internal_apps_test.go 中的 routeOwners 表守护；新增路由必须同步归类，否则测试失败。
func (s *Server) routes() {
	s.registerCoreRoutes()
	if s.internalApps.Enabled("settings") {
		s.registerSettingsRoutes()
	}
	if s.internalApps.Enabled("devices") {
		s.registerDeviceRoutes()
	}
	if s.internalApps.Enabled("files") {
		s.registerFilesRoutes()
	}
	if s.internalApps.Enabled("apps") {
		s.registerAppsRoutes()
	}
	if s.internalApps.Enabled("metrics") {
		s.registerMetricsRoutes()
	}
	if s.internalApps.Enabled("resource-manager") {
		s.registerResmonRoutes()
	}
}

// registerCoreRoutes 注册核心路由：初始化、登录会话与本人改密。
// 它们不属于任何内部应用，任何裁剪组合下都必须可用。
func (s *Server) registerCoreRoutes() {
	s.mux.HandleFunc("GET /api/v1/setup/status", s.handleSetupStatus)
	s.mux.HandleFunc("POST /api/v1/setup", s.handleSetup)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("GET /api/v1/auth/me", s.requireUser(s.handleMe))
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.requireUser(s.requireCSRF(s.handleLogout)))
	// 本人改密是账户的核心能力：系统设置应用被裁掉时界面没有入口，但接口必须保留。
	s.mux.HandleFunc("POST /api/v1/users/{id}/password", s.requireUser(s.requireCSRF(s.handleSetPassword)))
}

// registerSettingsRoutes 注册系统设置应用的路由：用户管理、审计查询、系统设置与 Docker 设置。
func (s *Server) registerSettingsRoutes() {
	s.mux.HandleFunc("GET /api/v1/users", s.requireAdmin(s.handleListUsers))
	s.mux.HandleFunc("POST /api/v1/users", s.requireAdmin(s.requireCSRF(s.handleCreateUser)))
	s.mux.HandleFunc("PATCH /api/v1/users/{id}", s.requireAdmin(s.requireCSRF(s.handleUpdateUser)))
	s.mux.HandleFunc("DELETE /api/v1/users/{id}", s.requireAdmin(s.requireCSRF(s.handleDeleteUser)))
	s.mux.HandleFunc("GET /api/v1/audit/logs", s.requireAdmin(s.handleAuditLogs))
	s.mux.HandleFunc("GET /api/v1/settings", s.requireAdmin(s.handleGetSettings))
	s.mux.HandleFunc("PATCH /api/v1/settings", s.requireAdmin(s.requireCSRF(s.handleUpdateSettings)))
	// Docker 设置：仅管理员可读写，修改 daemon.json 需 CSRF 校验。
	s.mux.HandleFunc("GET /api/v1/docker/settings", s.requireAdmin(s.handleGetDockerSettings))
	s.mux.HandleFunc("PATCH /api/v1/docker/settings", s.requireAdmin(s.requireCSRF(s.handlePatchDockerSettings)))
}

// registerDeviceRoutes 注册设备管理应用的路由。
func (s *Server) registerDeviceRoutes() {
	// 设备管理：读取接口所有已登录用户可用；挂载/卸载/网络变更仅管理员且需 CSRF。
	s.mux.HandleFunc("GET /api/v1/device/info", s.requireUser(s.handleDeviceInfo))
	s.mux.HandleFunc("GET /api/v1/device/storage", s.requireUser(s.handleDeviceStorage))
	s.mux.HandleFunc("GET /api/v1/device/network", s.requireUser(s.handleDeviceNetwork))
	s.mux.HandleFunc("GET /api/v1/device/sensors", s.requireUser(s.handleDeviceSensors))
	s.mux.HandleFunc("GET /api/v1/device/peripherals", s.requireUser(s.handleDevicePeripherals))
	s.mux.HandleFunc("POST /api/v1/device/storage/mount", s.requireAdmin(s.requireCSRF(s.handleDeviceMount)))
	s.mux.HandleFunc("POST /api/v1/device/storage/unmount", s.requireAdmin(s.requireCSRF(s.handleDeviceUnmount)))
	s.mux.HandleFunc("PATCH /api/v1/device/network/{iface}", s.requireAdmin(s.requireCSRF(s.handleDeviceNetworkUpdate)))
}

// registerFilesRoutes 注册文件管理应用的路由。
func (s *Server) registerFilesRoutes() {
	// 文件授权：文件根固定为 <data_root>/files，仅保留只读查询与用户 rw/ro 授权，
	// 不提供新增/修改/删除任意路径根的接口。
	s.mux.HandleFunc("GET /api/v1/files/roots", s.requireUser(s.handleListMyFileRoots))
	s.mux.HandleFunc("GET /api/v1/file-roots", s.requireAdmin(s.handleListFileRoots))
	s.mux.HandleFunc("GET /api/v1/users/{id}/file-roots", s.requireAdmin(s.handleGetUserFileRoots))
	s.mux.HandleFunc("PUT /api/v1/users/{id}/file-roots", s.requireAdmin(s.requireCSRF(s.handleSetUserFileRoots)))
	// 文件操作：全部要求登录，写操作要求 CSRF。
	s.mux.HandleFunc("GET /api/v1/files/list", s.requireUser(s.handleFileList))
	s.mux.HandleFunc("GET /api/v1/files/stat", s.requireUser(s.handleFileStat))
	s.mux.HandleFunc("POST /api/v1/files/mkdir", s.requireUser(s.requireCSRF(s.handleFileMkdir)))
	s.mux.HandleFunc("POST /api/v1/files/rename", s.requireUser(s.requireCSRF(s.handleFileRename)))
	s.mux.HandleFunc("POST /api/v1/files/copy", s.requireUser(s.requireCSRF(s.handleFileCopy)))
	s.mux.HandleFunc("POST /api/v1/files/move", s.requireUser(s.requireCSRF(s.handleFileMove)))
	s.mux.HandleFunc("POST /api/v1/files/delete", s.requireUser(s.requireCSRF(s.handleFileDelete)))
	s.mux.HandleFunc("POST /api/v1/files/upload", s.requireUser(s.requireCSRF(s.handleFileUpload)))
	s.mux.HandleFunc("GET /api/v1/files/download", s.requireUser(s.handleFileDownload))
	s.mux.HandleFunc("GET /api/v1/files/search", s.requireUser(s.handleFileSearch))
}

// registerAppsRoutes 注册应用中心应用的路由，以及它依赖的统一应用网关。
func (s *Server) registerAppsRoutes() {
	// 应用管理：读取接口登录即可；安装/卸载/启停/更新仅管理员且需 CSRF。
	s.mux.HandleFunc("GET /api/v1/apps", s.requireUser(s.handleListApps))
	s.mux.HandleFunc("POST /api/v1/apps/install", s.requireAdmin(s.requireCSRF(s.handleInstallApp)))
	s.mux.HandleFunc("DELETE /api/v1/apps/{id}", s.requireAdmin(s.requireCSRF(s.handleUninstallApp)))
	s.mux.HandleFunc("POST /api/v1/apps/{id}/start", s.requireAdmin(s.requireCSRF(s.handleAppStart)))
	s.mux.HandleFunc("POST /api/v1/apps/{id}/stop", s.requireAdmin(s.requireCSRF(s.handleAppStop)))
	s.mux.HandleFunc("POST /api/v1/apps/{id}/restart", s.requireAdmin(s.requireCSRF(s.handleAppRestart)))
	s.mux.HandleFunc("PATCH /api/v1/apps/{id}", s.requireAdmin(s.requireCSRF(s.handleUpdateApp)))
	s.mux.HandleFunc("GET /api/v1/apps/{id}/logs", s.requireAdmin(s.handleAppLogs))
	s.mux.HandleFunc("GET /api/v1/apps/{id}/icon", s.requireUser(s.handleAppIcon))
	// 统一应用网关：/apps/<id>/*（静态托管或反向代理），外层要求登录。
	s.mux.Handle("/apps/", s.requireUser(s.handleAppGateway))
}

// registerMetricsRoutes 注册状态监控应用的路由。
func (s *Server) registerMetricsRoutes() {
	// 状态监控：当前快照、历史查询与 WebSocket 实时推送均要求登录。
	s.mux.HandleFunc("GET /api/v1/metrics/current", s.requireUser(s.handleMetricsCurrent))
	s.mux.HandleFunc("GET /api/v1/metrics/history", s.requireUser(s.handleMetricsHistory))
	s.mux.HandleFunc("GET /api/v1/ws", s.requireUser(s.handleWS))
}

// registerResmonRoutes 注册资源监视器应用的路由（只读）。
// 性能数据登录即可查看；进程列表仅管理员——进程名会暴露设备上运行着哪些服务，普通用户用不到。
func (s *Server) registerResmonRoutes() {
	s.mux.HandleFunc("GET /api/v1/resmon/summary", s.requireUser(s.handleResmonSummary))
	s.mux.HandleFunc("GET /api/v1/resmon/processes", s.requireAdmin(s.handleResmonProcesses))
}

// SessionUser 是从会话解析出的当前用户上下文。
type SessionUser struct {
	UserID    int64
	Username  string
	Role      string
	CSRFToken string
}

// sessionCtxKey 是 context 中保存 SessionUser 的私有键类型。
type sessionCtxKey struct{}

// UserFromContext 从请求 context 取出会话用户（未认证时 ok=false）。
func UserFromContext(ctx context.Context) (SessionUser, bool) {
	u, ok := ctx.Value(sessionCtxKey{}).(SessionUser)
	return u, ok
}

// requireUser 校验 Cookie 会话：有效、未过期、未空闲超时、用户未禁用；
// 成功时把 SessionUser 写入 context 并调用 next。
func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
			return
		}
		tokenHash := auth.HashToken(cookie.Value)
		var (
			userID, lastSeenAt, expiresAt int64
			csrfToken, username, role     string
			disabled                      int
		)
		err = s.db.QueryRowContext(r.Context(),
			`SELECT s.user_id, s.csrf_token, s.last_seen_at, s.expires_at, u.username, u.role, u.disabled
			 FROM sessions s JOIN users u ON u.id = s.user_id
			 WHERE s.token_hash = ?`, tokenHash).
			Scan(&userID, &csrfToken, &lastSeenAt, &expiresAt, &username, &role, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
		now := s.now().Unix()
		if now >= expiresAt || now-lastSeenAt > int64(sessionIdleTimeout.Seconds()) || disabled != 0 {
			_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
			return
		}
		if now-lastSeenAt > 60 {
			_, _ = s.db.ExecContext(r.Context(), `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`, now, tokenHash)
		}
		su := SessionUser{UserID: userID, Username: username, Role: role, CSRFToken: csrfToken}
		ctx := context.WithValue(r.Context(), sessionCtxKey{}, su)
		next(w, r.WithContext(ctx))
	}
}

// requireAdmin 要求当前会话用户为管理员（内部先完成认证）。
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok || u.Role != auth.RoleAdmin {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "admin role required")
			return
		}
		next(w, r)
	})
}

// requireCSRF 校验写请求的 X-CSRF-Token 与 Origin/Referer 主机。
func (s *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next(w, r)
			return
		}
		u, ok := UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
			return
		}
		got := r.Header.Get("X-CSRF-Token")
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(u.CSRFToken)) != 1 {
			writeError(w, http.StatusForbidden, "CSRF_INVALID", "invalid CSRF token")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if !sameHostOrigin(origin, r.Host) {
				writeError(w, http.StatusForbidden, "CSRF_INVALID", "origin mismatch")
				return
			}
		}
		if referer := r.Header.Get("Referer"); referer != "" {
			if !sameHostOrigin(referer, r.Host) {
				writeError(w, http.StatusForbidden, "CSRF_INVALID", "referer mismatch")
				return
			}
		}
		next(w, r)
	}
}

// auditEntry 构造审计条目（nil userID 表示匿名/未知用户）。
func auditEntry(userID *int64, username, action, target, result, detail string) audit.Entry {
	return audit.Entry{
		UserID:   userID,
		Username: username,
		Action:   action,
		Target:   target,
		Result:   result,
		Detail:   detail,
	}
}

// sameHostOrigin 判断 origin/referer URL 的主机是否与请求 Host 一致。
func sameHostOrigin(raw, host string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// auditFromRequest 记录当前会话用户触发的审计日志（写失败忽略，不影响主流程）。
func (s *Server) auditFromRequest(r *http.Request, action, target, result, detail string) {
	actor, ok := UserFromContext(r.Context())
	var userID *int64
	if ok && actor.UserID > 0 {
		id := actor.UserID
		userID = &id
	}
	_ = s.audit.Log(r.Context(), auditEntry(userID, actor.Username, action, target, result, detail))
}

// handleAppGateway 将已认证请求交给统一应用网关，并把用户名写入 context 供身份头注入。
func (s *Server) handleAppGateway(w http.ResponseWriter, r *http.Request) {
	actor, ok := UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
		return
	}
	ctx := gateway.WithUsername(r.Context(), actor.Username)
	s.gateway.Serve(w, r.WithContext(ctx), actor.UserID, actor.Role)
}
