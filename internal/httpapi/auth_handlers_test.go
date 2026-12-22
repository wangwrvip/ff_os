package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"osdir/internal/auth"
	"osdir/internal/config"
	"osdir/internal/httpapi"
	"osdir/internal/store"
)

// testEnv 封装一套临时 SQLite + httpapi.Server 测试环境。
type testEnv struct {
	t     *testing.T
	db    *sql.DB
	srv   *httpapi.Server
	dir   string
	token string
	now   time.Time
}

// newEnv 创建测试环境；cfgMod 可修改配置。
func newEnv(t *testing.T, cfgMod func(*config.Config)) *testEnv {
	t.Helper()
	return newEnvWithOpts(t, cfgMod)
}

// newEnvWithOpts 创建测试环境并追加 httpapi.ServerOption。
func newEnvWithOpts(t *testing.T, cfgMod func(*config.Config), opts ...httpapi.ServerOption) *testEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "osdir.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	cfg := config.Config{DataDir: dir, ListenAddr: "127.0.0.1:0"}
	if cfgMod != nil {
		cfgMod(&cfg)
	}
	tok, err := auth.EnsureSetupToken(dir)
	if err != nil {
		t.Fatalf("EnsureSetupToken: %v", err)
	}
	env := &testEnv{
		t: t, db: db, dir: dir, token: tok,
		now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}
	env.srv = httpapi.NewServer(db, cfg, opts...)
	env.srv.SetNow(func() time.Time { return env.now })
	return env
}

// request 发送请求并返回响应记录器。
func (e *testEnv) request(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// findCookie 从响应中按名称取 Cookie。
func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// setupAdmin 走初始化流程创建 admin 用户，返回会话 Cookie 与 CSRF token。
func (e *testEnv) setupAdmin() (*http.Cookie, string) {
	e.t.Helper()
	rec := e.request(http.MethodPost, "/api/v1/setup", map[string]string{
		"token": e.token, "username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("setup status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		User      struct{ Username, Role string } `json:"user"`
		CSRFToken string                          `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("decode setup response: %v", err)
	}
	cookie := findCookie(rec, "osdir_session")
	if cookie == nil {
		e.t.Fatal("setup response missing osdir_session cookie")
	}
	return cookie, resp.CSRFToken
}

// TestSetupFlow 验证初始化状态、token 校验、建管理员与重复初始化。
func TestSetupFlow(t *testing.T) {
	env := newEnv(t, nil)
	rec := env.request(http.MethodGet, "/api/v1/setup/status", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d", rec.Code)
	}
	var status struct {
		NeedsSetup bool `json:"needsSetup"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || !status.NeedsSetup {
		t.Fatalf("setup status = %s err=%v", rec.Body.String(), err)
	}

	rec = env.request(http.MethodPost, "/api/v1/setup", map[string]string{
		"token": "wrong", "username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong token status = %d, want 403", rec.Code)
	}

	rec = env.request(http.MethodPost, "/api/v1/setup", map[string]string{
		"token": env.token, "username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("setup status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		User struct {
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.User.Username != "admin" || resp.User.Role != "admin" || resp.CSRFToken == "" {
		t.Fatalf("unexpected setup response: %s", rec.Body.String())
	}
	cookie := findCookie(rec, "osdir_session")
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("bad session cookie: %+v", cookie)
	}

	rec = env.request(http.MethodGet, "/api/v1/setup/status", nil, nil, "")
	var status2 struct {
		NeedsSetup bool `json:"needsSetup"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &status2)
	if status2.NeedsSetup {
		t.Fatal("needsSetup = true after admin created")
	}

	rec = env.request(http.MethodPost, "/api/v1/setup", map[string]string{
		"token": env.token, "username": "other", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("second setup status = %d, want 409", rec.Code)
	}
}

// TestLoginMeLogout 验证登录、me、CSRF、注销与审计。
func TestLoginMeLogout(t *testing.T) {
	env := newEnv(t, nil)
	env.setupAdmin()

	rec := env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "wrong",
	}, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", rec.Code)
	}

	rec = env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var loginResp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &loginResp); err != nil {
		t.Fatal(err)
	}
	cookie := findCookie(rec, "osdir_session")
	if cookie == nil {
		t.Fatal("login response missing cookie")
	}

	rec = env.request(http.MethodGet, "/api/v1/auth/me", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("me status = %d", rec.Code)
	}
	var me struct {
		CSRFToken string `json:"csrfToken"`
		User      struct {
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.User.Username != "admin" || me.User.Role != "admin" || me.CSRFToken != loginResp.CSRFToken {
		t.Fatalf("unexpected me response: %s", rec.Body.String())
	}

	rec = env.request(http.MethodGet, "/api/v1/auth/me", nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("me without cookie status = %d, want 401", rec.Code)
	}

	rec = env.request(http.MethodPost, "/api/v1/auth/logout", nil, cookie, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("logout without csrf status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/v1/auth/logout", nil, cookie, loginResp.CSRFToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204, body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/auth/me", nil, cookie, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout status = %d, want 401", rec.Code)
	}

	// 审计记录应包含成功与失败登录。
	for _, action := range []string{"auth.login", "auth.login_failed"} {
		var n int
		if err := env.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action = ?`, action).Scan(&n); err != nil {
			t.Fatalf("query audit: %v", err)
		}
		if n == 0 {
			t.Errorf("audit_logs has no %s entry", action)
		}
	}
	var uid sql.NullInt64
	if err := env.db.QueryRow(`SELECT user_id FROM audit_logs WHERE action='auth.login_failed' ORDER BY id DESC LIMIT 1`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if uid.Valid {
		t.Errorf("failed login audit user_id = %v, want NULL", uid)
	}
}

// TestLoginLockout 验证 5 次失败后锁定 5 分钟。
func TestLoginLockout(t *testing.T) {
	env := newEnv(t, nil)
	env.setupAdmin()
	for i := 0; i < 5; i++ {
		rec := env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
			"username": "admin", "password": "wrong",
		}, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}
	rec := env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusLocked {
		t.Fatalf("locked login status = %d, want 423", rec.Code)
	}
	env.now = env.now.Add(5*time.Minute + time.Second)
	rec = env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login after lockout status = %d, want 200", rec.Code)
	}
}

// TestSessionTimeouts 验证空闲 30 分钟与绝对 12 小时超时。
func TestSessionTimeouts(t *testing.T) {
	env := newEnv(t, nil)
	cookie, _ := env.setupAdmin()
	env.now = env.now.Add(31 * time.Minute)
	rec := env.request(http.MethodGet, "/api/v1/auth/me", nil, cookie, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("idle timeout status = %d, want 401", rec.Code)
	}

	// 新登录：每 10 分钟访问一次，直到超过 12 小时绝对时长。
	rec = env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "password123",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("relogin status = %d", rec.Code)
	}
	cookie = findCookie(rec, "osdir_session")
	for i := 0; i < 71; i++ {
		env.now = env.now.Add(10 * time.Minute)
		rec = env.request(http.MethodGet, "/api/v1/auth/me", nil, cookie, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("me at step %d status = %d, want 200", i, rec.Code)
		}
	}
	env.now = env.now.Add(11 * time.Minute)
	rec = env.request(http.MethodGet, "/api/v1/auth/me", nil, cookie, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("absolute timeout status = %d, want 401", rec.Code)
	}
}

// TestSecureCookieWithTLS 验证配置 TLS 后 Cookie 带 Secure。
func TestSecureCookieWithTLS(t *testing.T) {
	env := newEnv(t, func(cfg *config.Config) {
		cfg.TLSCert = "/etc/osdir/cert.pem"
		cfg.TLSKey = "/etc/osdir/key.pem"
	})
	cookie, _ := env.setupAdmin()
	if !cookie.Secure {
		t.Fatal("session cookie Secure = false with TLS configured")
	}
}
