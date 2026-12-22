package httpapi

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"osdir/internal/auth"
)

// 用户名与密码规则。
var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,32}$`)

// userResponse 是返回给前端的用户摘要。
type userResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// authResponse 是登录/初始化/me 的统一响应体。
type authResponse struct {
	User      userResponse `json:"user"`
	CSRFToken string       `json:"csrfToken"`
}

// clientIP 提取请求来源 IP（不使用不可信的 X-Forwarded-For）。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// setSessionCookie 写入会话 Cookie（HttpOnly、SameSite=Strict、按 TLS 配置加 Secure）。
func (s *Server) setSessionCookie(w http.ResponseWriter, raw string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.cfg.TLSCert != "",
		MaxAge:   int(sessionAbsoluteExpiry.Seconds()),
	})
}

// clearSessionCookie 清除会话 Cookie。
func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.cfg.TLSCert != "",
		MaxAge:   -1,
	})
}

// createSession 为用户生成会话与 CSRF token，写库并设置 Cookie。
func (s *Server) createSession(r *http.Request, w http.ResponseWriter, userID int64) (string, error) {
	raw, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	csrfRaw, _, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	_, err = s.db.ExecContext(r.Context(),
		`INSERT INTO sessions (token_hash, user_id, csrf_token, created_at, expires_at, last_seen_at, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		hash, userID, csrfRaw, now.Unix(), now.Add(sessionAbsoluteExpiry).Unix(), now.Unix(),
		clientIP(r), r.UserAgent())
	if err != nil {
		return "", err
	}
	s.setSessionCookie(w, raw)
	return csrfRaw, nil
}

// handleSetupStatus 返回系统是否还需要初始化管理员。
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	var n int
	if err := s.db.QueryRowContext(r.Context(), `SELECT count(*) FROM users`).Scan(&n); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needsSetup": n == 0})
}

// setupRequest 是初始化请求体。
type setupRequest struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleSetup 首次初始化管理员账号（无用户时）。
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req setupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var count int
	if err := s.db.QueryRowContext(r.Context(), `SELECT count(*) FROM users`).Scan(&count); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if count > 0 {
		writeError(w, http.StatusConflict, "SETUP_DONE", "initial setup already completed")
		return
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "setup-token"))
	if err != nil {
		writeError(w, http.StatusForbidden, "SETUP_INVALID", "invalid setup token")
		return
	}
	expected := strings.TrimSpace(string(data))
	if expected == "" || subtle.ConstantTimeCompare([]byte(req.Token), []byte(expected)) != 1 {
		writeError(w, http.StatusForbidden, "SETUP_INVALID", "invalid setup token")
		return
	}
	if !usernamePattern.MatchString(req.Username) {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid username")
		return
	}
	if len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "password must be at least 8 characters")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	now := s.now().Unix()
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at)
		 VALUES (?, ?, ?, 0, ?, ?)`,
		req.Username, hash, auth.RoleAdmin, now, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	userID, _ := res.LastInsertId()
	csrf, err := s.createSession(r, w, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	_ = os.Remove(filepath.Join(s.cfg.DataDir, "setup-token"))
	_ = s.audit.Log(r.Context(), auditEntry(&userID, req.Username, "auth.setup", "admin", "ok", ""))
	writeJSON(w, http.StatusOK, authResponse{
		User:      userResponse{ID: userID, Username: req.Username, Role: auth.RoleAdmin},
		CSRFToken: csrf,
	})
}

// loginRequest 是登录请求体。
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLogin 校验凭据、写入限速器与审计，并创建会话。
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "username and password are required")
		return
	}
	ip := clientIP(r)
	key := req.Username + "|" + ip
	ipKey := "ip|" + ip
	if !s.limiter.Allowed(key) || !s.ipLimiter.Allowed(ipKey) {
		writeError(w, http.StatusLocked, "AUTH_LOCKED", "too many failed attempts, try again later")
		return
	}
	var (
		userID       int64
		passwordHash string
		role         string
		disabled     int
	)
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id, password_hash, role, disabled FROM users WHERE username = ?`, req.Username).
		Scan(&userID, &passwordHash, &role, &disabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (disabled != 0 || !auth.VerifyPassword(passwordHash, req.Password))) {
		s.limiter.Fail(key)
		s.ipLimiter.Fail(ipKey)
		_ = s.audit.Log(r.Context(), auditEntry(nil, req.Username, "auth.login_failed", req.Username, "fail", ""))
		writeError(w, http.StatusUnauthorized, "AUTH_INVALID", "invalid username or password")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	s.limiter.Reset(key)
	csrf, err := s.createSession(r, w, userID)
	if err != nil {
		log.Printf("createSession failed: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	_ = s.audit.Log(r.Context(), auditEntry(&userID, req.Username, "auth.login", "session", "ok", ""))
	writeJSON(w, http.StatusOK, authResponse{
		User:      userResponse{ID: userID, Username: req.Username, Role: role},
		CSRFToken: csrf,
	})
}

// handleMe 返回当前会话用户与 CSRF token。
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, ok := UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
		return
	}
	writeJSON(w, http.StatusOK, authResponse{
		User:      userResponse{ID: u.UserID, Username: u.Username, Role: u.Role},
		CSRFToken: u.CSRFToken,
	})
}

// handleLogout 删除当前会话并清除 Cookie。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context())
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, auth.HashToken(cookie.Value))
	}
	s.clearSessionCookie(w)
	uid := u.UserID
	_ = s.audit.Log(r.Context(), auditEntry(&uid, u.Username, "auth.logout", "session", "ok", ""))
	w.WriteHeader(http.StatusNoContent)
}
