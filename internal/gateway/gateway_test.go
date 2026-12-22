package gateway_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"osdir/internal/apps"
	"osdir/internal/auth"
	"osdir/internal/config"
	"osdir/internal/gateway"
	"osdir/internal/httpapi"
	"osdir/internal/store"
)

// fakeChecker 是可编程的 TargetChecker：targets 按 appID 返回或返回错误。
type fakeChecker struct {
	targets map[string]apps.Target
	errs    map[string]error
	mu      sync.Mutex
	calls   []string
}

func (f *fakeChecker) Target(_ context.Context, _ int64, _ string, appID string) (apps.Target, error) {
	f.mu.Lock()
	f.calls = append(f.calls, appID)
	f.mu.Unlock()
	if err, ok := f.errs[appID]; ok {
		return apps.Target{}, err
	}
	target, ok := f.targets[appID]
	if !ok {
		return apps.Target{}, apps.ErrNotFound
	}
	return target, nil
}

// capturedRequest 是上游收到的请求摘要。
type capturedRequest struct {
	path     string
	rawQuery string
	host     string
	header   http.Header
}

// TestProxyStripsPrefixSanitizesHeadersAndInjectsIdentity 验证代理路径/query 保留与请求头清洗注入。
func TestProxyStripsPrefixSanitizesHeadersAndInjectsIdentity(t *testing.T) {
	var mu sync.Mutex
	var captured []capturedRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		captured = append(captured, capturedRequest{
			path:     r.URL.Path,
			rawQuery: r.URL.RawQuery,
			host:     r.Host,
			header:   r.Header.Clone(),
		})
		mu.Unlock()
		_, _ = w.Write([]byte("upstream-ok"))
	}))
	defer upstream.Close()
	addr := strings.TrimPrefix(upstream.URL, "http://")

	checker := &fakeChecker{targets: map[string]apps.Target{
		"foo": {ID: "foo", Kind: "tcp", UpstreamAddr: addr},
	}}
	h := gateway.New(checker)

	makeReq := func(target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("Cookie", "osdir_session=secret-session")
		req.Header.Set("X-Osdir-User", "evil")
		req.Header.Set("X-Osdir-Role", "superadmin")
		req.Header.Set("X-Osdir-User-Id", "999")
		req.Header.Set("X-Forwarded-For", "203.0.113.99")
		req.Header.Set("X-Forwarded-Prefix", "/evil")
		req.Header.Set("X-Custom", "keep-me")
		ctx := gateway.WithUsername(req.Context(), "admin")
		return req.WithContext(ctx)
	}

	rec := httptest.NewRecorder()
	h.Serve(rec, makeReq("/apps/foo/assets/a.js?x=1"), 7, "admin")
	if rec.Code != http.StatusOK || rec.Body.String() != "upstream-ok" {
		t.Fatalf("proxy status=%d body=%q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	first := captured[len(captured)-1]
	mu.Unlock()
	if first.path != "/assets/a.js" {
		t.Errorf("upstream path = %q, want /assets/a.js", first.path)
	}
	if first.rawQuery != "x=1" {
		t.Errorf("upstream query = %q, want x=1", first.rawQuery)
	}
	if first.header.Get("X-Osdir-User") != "admin" {
		t.Errorf("X-Osdir-User = %q, want admin", first.header.Get("X-Osdir-User"))
	}
	if first.header.Get("X-Osdir-Role") != "admin" {
		t.Errorf("X-Osdir-Role = %q, want admin", first.header.Get("X-Osdir-Role"))
	}
	if first.header.Get("X-Osdir-User-Id") != "7" {
		t.Errorf("X-Osdir-User-Id = %q, want 7", first.header.Get("X-Osdir-User-Id"))
	}
	if first.header.Get("X-Osdir-App-Id") != "foo" {
		t.Errorf("X-Osdir-App-Id = %q, want foo", first.header.Get("X-Osdir-App-Id"))
	}
	if first.header.Get("X-Forwarded-Prefix") != "/apps/foo" {
		t.Errorf("X-Forwarded-Prefix = %q, want /apps/foo", first.header.Get("X-Forwarded-Prefix"))
	}
	if _, ok := first.header["Cookie"]; ok {
		t.Errorf("Cookie header should be stripped, got %v", first.header["Cookie"])
	}
	if got := first.header.Get("X-Forwarded-For"); strings.Contains(got, "203.0.113.99") {
		t.Errorf("forged X-Forwarded-For leaked: %q", got)
	}
	if first.header.Get("X-Custom") != "keep-me" {
		t.Errorf("normal header not forwarded: %q", first.header.Get("X-Custom"))
	}

	// 空路径视为 "/"。
	rec = httptest.NewRecorder()
	h.Serve(rec, makeReq("/apps/foo"), 7, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty path status = %d", rec.Code)
	}
	mu.Lock()
	last := captured[len(captured)-1]
	mu.Unlock()
	if last.path != "/" {
		t.Errorf("empty path upstream path = %q, want /", last.path)
	}

	// query 原样保留（多个参数）。
	rec = httptest.NewRecorder()
	h.Serve(rec, makeReq("/apps/foo/search?q=a%20b&page=2"), 7, "admin")
	mu.Lock()
	last = captured[len(captured)-1]
	mu.Unlock()
	if last.path != "/search" || last.rawQuery != "q=a%20b&page=2" {
		t.Errorf("query forwarding path=%q query=%q", last.path, last.rawQuery)
	}
}

// TestGatewayPermissionAndNotFound 验证 Target 错误映射为 403/404、非法 id 不查 Target。
func TestGatewayPermissionAndNotFound(t *testing.T) {
	checker := &fakeChecker{
		targets: map[string]apps.Target{},
		errs: map[string]error{
			"forbidden": apps.ErrForbidden,
			"boom":      errors.New("internal db failure"),
		},
	}
	h := gateway.New(checker)
	cases := []struct {
		path    string
		code    int
		errCode string
	}{
		{"/apps/forbidden/", http.StatusForbidden, "APP_FORBIDDEN"},
		{"/apps/missing/", http.StatusNotFound, "APP_NOT_FOUND"},
		{"/apps/Bad_ID/", http.StatusNotFound, "GATEWAY_NOT_FOUND"},
		{"/apps/boom/", http.StatusInternalServerError, "INTERNAL"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		h.Serve(rec, req, 1, "user")
		if rec.Code != tc.code {
			t.Errorf("%s status = %d, want %d body=%s", tc.path, rec.Code, tc.code, rec.Body.String())
			continue
		}
		var env struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Errorf("%s invalid JSON error envelope: %s", tc.path, rec.Body.String())
			continue
		}
		if env.Error.Code != tc.errCode {
			t.Errorf("%s error code = %q, want %q", tc.path, env.Error.Code, tc.errCode)
		}
	}
	checker.mu.Lock()
	defer checker.mu.Unlock()
	for _, appID := range checker.calls {
		if appID == "Bad_ID" {
			t.Error("invalid app id should be rejected before Target lookup")
		}
	}
}

// TestStaticAppServingAndPathSafety 验证静态应用文件服务、SPA 回退与逃逸防护。
func TestStaticAppServingAndPathSafety(t *testing.T) {
	root := t.TempDir()
	ui := filepath.Join(root, "ui")
	if err := os.MkdirAll(filepath.Join(ui, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "index.html"), []byte("INDEX-CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "app.js"), []byte("console.log('js')"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "sub", "index.html"), []byte("SUB-INDEX"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(ui, "leak.txt")); err != nil {
		t.Fatal(err)
	}

	checker := &fakeChecker{targets: map[string]apps.Target{
		"static": {ID: "static", Kind: "static", UIDir: ui},
	}}
	h := gateway.New(checker)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.Serve(rec, req, 1, "user")
		return rec
	}

	cases := []struct {
		name   string
		path   string
		status int
		body   string
	}{
		{"index", "/apps/static/index.html", 200, "INDEX-CONTENT"},
		{"root", "/apps/static/", 200, "INDEX-CONTENT"},
		{"asset", "/apps/static/app.js", 200, "console.log('js')"},
		{"subdir index", "/apps/static/sub/", 200, "SUB-INDEX"},
		{"spa fallback", "/apps/static/unknown/route", 200, "INDEX-CONTENT"},
		{"missing asset 404", "/apps/static/assets/missing.js", 404, "GATEWAY_NOT_FOUND"},
		{"traversal literal", "/apps/static/../secret.txt", 404, "GATEWAY_NOT_FOUND"},
		{"traversal encoded", "/apps/static/%2e%2e/secret.txt", 404, "GATEWAY_NOT_FOUND"},
		{"symlink escape", "/apps/static/leak.txt", 404, "GATEWAY_NOT_FOUND"},
	}
	for _, tc := range cases {
		rec := get(tc.path)
		if rec.Code != tc.status {
			t.Errorf("%s (%s) status = %d, want %d body=%s", tc.name, tc.path, rec.Code, tc.status, rec.Body.String())
			continue
		}
		if tc.status == 200 && !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s body = %q, want %q", tc.name, rec.Body.String(), tc.body)
		}
		if strings.Contains(rec.Body.String(), "TOP-SECRET") {
			t.Errorf("%s leaked secret file: %s", tc.name, rec.Body.String())
		}
		if tc.status != 200 && !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s error body = %q, want code %q", tc.name, rec.Body.String(), tc.body)
		}
	}
	// Content-Type 可用于静态资源。
	rec := get("/apps/static/index.html")
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("index Content-Type = %q", ct)
	}
}

// TestProxyUpstreamUnavailableReturns502 验证上游不可用返回 502 JSON 错误信封。
func TestProxyUpstreamUnavailableReturns502(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "missing.sock")
	checker := &fakeChecker{targets: map[string]apps.Target{
		"down": {ID: "down", Kind: "unix", UpstreamAddr: socket},
	}}
	h := gateway.New(checker)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/apps/down/", nil)
	h.Serve(rec, req, 1, "admin")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "GATEWAY_UPSTREAM") {
		t.Errorf("body = %q, want GATEWAY_UPSTREAM", rec.Body.String())
	}
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != "GATEWAY_UPSTREAM" {
		t.Errorf("error envelope = %s err=%v", rec.Body.String(), err)
	}
}

// gatewayTestServer 封装完整 httpapi.Server + 真实 apps.Manager 的测试服务。
type gatewayTestServer struct {
	ts    *httptest.Server
	db    *sql.DB
	token string
	lc    *noopLifecycle
}

// noopLifecycle 是 gateway 集成测试用生命周期替身。
type noopLifecycle struct{}

func (noopLifecycle) DaemonReload(context.Context) error                { return nil }
func (noopLifecycle) Enable(context.Context, string) error              { return nil }
func (noopLifecycle) Start(context.Context, string) error               { return nil }
func (noopLifecycle) Stop(context.Context, string) error                { return nil }
func (noopLifecycle) Restart(context.Context, string) error             { return nil }
func (noopLifecycle) Disable(context.Context, string) error             { return nil }
func (noopLifecycle) IsActive(context.Context, string) (bool, error)    { return true, nil }
func (noopLifecycle) Logs(context.Context, string, int) (string, error) { return "", nil }

// newGatewayTestServer 创建带临时目录 app manager 的完整 HTTP 服务。
func newGatewayTestServer(t *testing.T) *gatewayTestServer {
	t.Helper()
	base := t.TempDir()
	db, err := store.Open(filepath.Join(base, "osdir.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	tok, err := auth.EnsureSetupToken(base)
	if err != nil {
		t.Fatalf("EnsureSetupToken: %v", err)
	}
	mgr := apps.NewManager(apps.ManagerOptions{
		DB:        db,
		AppsDir:   filepath.Join(base, "opt-apps"),
		DataDir:   filepath.Join(base, "data"),
		RunDir:    filepath.Join(base, "run"),
		UnitDir:   filepath.Join(base, "units"),
		Lifecycle: noopLifecycle{},
		Runner:    nilRunner{},
	})
	cfg := config.Config{DataDir: base, ListenAddr: "127.0.0.1:0"}
	srv := httpapi.NewServer(db, cfg, httpapi.WithApps(mgr))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &gatewayTestServer{ts: ts, db: db, token: tok, lc: &noopLifecycle{}}
}

// nilRunner 是不执行真实命令的 Runner。
type nilRunner struct{}

func (nilRunner) Run(context.Context, string, ...string) ([]byte, error) { return nil, nil }

// setupAdmin 通过初始化接口创建管理员并返回会话 Cookie。
func (s *gatewayTestServer) setupAdmin(t *testing.T) *http.Cookie {
	t.Helper()
	body := strings.NewReader(`{"token":"` + s.token + `","username":"admin","password":"password123"}`)
	resp, err := http.Post(s.ts.URL+"/api/v1/setup", "application/json", body)
	if err != nil {
		t.Fatalf("setup request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setup status = %d", resp.StatusCode)
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "osdir_session" {
			return cookie
		}
	}
	t.Fatal("setup response missing session cookie")
	return nil
}

// insertAppRow 直接插入应用记录（用于测试网关而不走真实安装）。
func (s *gatewayTestServer) insertAppRow(t *testing.T, id, kind, addr string) {
	t.Helper()
	manifest := `{"schemaVersion":1,"id":"` + id + `","name":"Test App","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/x"],"upstream":{"kind":"` + kind + `"}}}`
	if _, err := s.db.Exec(
		`INSERT INTO apps (id, name, version, manifest_json, upstream_kind, upstream_addr, installed_at, autostart)
		 VALUES (?, 'Test App', '1.0.0', ?, ?, ?, 1, 1)`, id, manifest, kind, addr); err != nil {
		t.Fatalf("insert app row: %v", err)
	}
}

// TestHTTPGatewayAuthAndErrors 验证外层层 requireUser 401、应用授权 403 与不存在 404。
func TestHTTPGatewayAuthAndErrors(t *testing.T) {
	env := newGatewayTestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()
	env.insertAppRow(t, "com.example.app", "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	adminCookie := env.setupAdmin(t)

	// 未登录返回 401。
	resp, err := http.Get(env.ts.URL + "/apps/com.example.app/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated gateway status = %d, want 401", resp.StatusCode)
	}

	// 登录后的普通用户未授权访问返回 403 APP_FORBIDDEN。
	// 通过直接插入用户与会话构造普通用户请求。
	hash, err := auth.HashPassword("alicepass1")
	if err != nil {
		t.Fatal(err)
	}
	res, err := env.db.Exec(`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at) VALUES ('alice', ?, 'user', 0, 1, 1)`, hash)
	if err != nil {
		t.Fatal(err)
	}
	aliceID, _ := res.LastInsertId()
	rawToken, tokenHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if _, err := env.db.Exec(`INSERT INTO sessions (token_hash, user_id, csrf_token, created_at, expires_at, last_seen_at) VALUES (?, ?, 'csrf', ?, ?, ?)`,
		tokenHash, aliceID, now, now+3600, now); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/apps/com.example.app/", nil)
	req.AddCookie(&http.Cookie{Name: "osdir_session", Value: rawToken})
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("forbidden gateway status = %d, want 403", resp.StatusCode)
	}

	// 管理员访问不存在的应用返回 404 APP_NOT_FOUND。
	req, _ = http.NewRequest(http.MethodGet, env.ts.URL+"/apps/no-such-app/", nil)
	req.AddCookie(adminCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 512)
	n, _ := resp.Body.Read(body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body[:n]), "APP_NOT_FOUND") {
		t.Errorf("missing app status=%d body=%s", resp.StatusCode, string(body[:n]))
	}
}

// TestGatewayWebSocketThroughWholeServer 验证经由完整 HTTP 服务与网关的 WebSocket 升级、
// 回显与身份头注入。
func TestGatewayWebSocketThroughWholeServer(t *testing.T) {
	// 上游 WebSocket echo 服务，记录升级请求头。
	var mu sync.Mutex
	var gotUser, gotRole, gotAppID string
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		gotUser = r.Header.Get("X-Osdir-User")
		gotRole = r.Header.Get("X-Osdir-Role")
		gotAppID = r.Header.Get("X-Osdir-App-Id")
		mu.Unlock()
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(mt, data); err != nil {
				return
			}
		}
	}))
	defer upstream.Close()

	env := newGatewayTestServer(t)
	env.insertAppRow(t, "com.example.ws", "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	adminCookie := env.setupAdmin(t)
	wsURL := "ws" + strings.TrimPrefix(env.ts.URL, "http") + "/apps/com.example.ws/ws"
	header := http.Header{}
	header.Set("Cookie", adminCookie.Name+"="+adminCookie.Value)
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	conn, _, err := dialer.Dial(wsURL, header)
	if err != nil {
		t.Fatalf("gateway websocket dial: %v", err)
	}
	defer conn.Close()
	if err := conn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil || string(data) != "ping" {
		t.Fatalf("echo = %q err=%v", data, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotUser != "admin" || gotRole != "admin" || gotAppID != "com.example.ws" {
		t.Errorf("upstream identity headers = user:%q role:%q app:%q", gotUser, gotRole, gotAppID)
	}
}
