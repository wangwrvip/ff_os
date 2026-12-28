package httpapi_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ffos/internal/apps"
	"ffos/internal/auth"
	"ffos/internal/config"
	"ffos/internal/httpapi"
	"ffos/internal/store"
)

// fakeAppsLifecycle 是 HTTP 测试用的生命周期替身。
type fakeAppsLifecycle struct {
	active bool
	logs   string
	calls  []string
}

func (f *fakeAppsLifecycle) record(method, unit string) error {
	f.calls = append(f.calls, method+":"+unit)
	return nil
}
func (f *fakeAppsLifecycle) DaemonReload(context.Context) error { return f.record("DaemonReload", "") }
func (f *fakeAppsLifecycle) Enable(_ context.Context, unit string) error {
	return f.record("Enable", unit)
}
func (f *fakeAppsLifecycle) Start(_ context.Context, unit string) error {
	return f.record("Start", unit)
}
func (f *fakeAppsLifecycle) Stop(_ context.Context, unit string) error {
	return f.record("Stop", unit)
}
func (f *fakeAppsLifecycle) Restart(_ context.Context, unit string) error {
	return f.record("Restart", unit)
}
func (f *fakeAppsLifecycle) Disable(_ context.Context, unit string) error {
	return f.record("Disable", unit)
}
func (f *fakeAppsLifecycle) IsActive(context.Context, string) (bool, error) { return f.active, nil }
func (f *fakeAppsLifecycle) Logs(context.Context, string, int) (string, error) {
	return f.logs, nil
}

// fakeAppsRunner 是不执行真实系统命令的 Runner 替身。
type fakeAppsRunner struct{}

func (fakeAppsRunner) Run(context.Context, string, ...string) ([]byte, error) { return nil, nil }

// testAppPrivateKey 返回 HTTP 测试共用的确定性 Ed25519 测试私钥（非真实平台私钥）。
func testAppPrivateKey() ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x43}, ed25519.SeedSize))
}

// testAppPublicKeyBase64 返回 HTTP 测试公钥的 Base64 编码。
func testAppPublicKeyBase64() string {
	pub := testAppPrivateKey().Public().(ed25519.PublicKey)
	return base64.StdEncoding.EncodeToString(pub)
}

// testAppKeyJSONForManifest 为 manifest 生成测试授权 key JSON 文本。
func testAppKeyJSONForManifest(t *testing.T, manifestJSON string) string {
	t.Helper()
	manifest, err := apps.ParseManifest([]byte(manifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	key, err := apps.SignAppKey(testAppPrivateKey(), manifest)
	if err != nil {
		t.Fatalf("SignAppKey: %v", err)
	}
	data, err := json.Marshal(key)
	if err != nil {
		t.Fatalf("marshal app key: %v", err)
	}
	return string(data)
}

// newAppsEnv 创建注入临时目录 apps.Manager 的测试环境（平台公钥已配置）。
func newAppsEnv(t *testing.T) (*testEnv, *fakeAppsLifecycle) {
	t.Helper()
	return newAppsEnvWithPublicKey(t, testAppPublicKeyBase64())
}

// newAppsEnvWithPublicKey 创建注入测试 Manager 的环境；publicKey 为空表示未配置公钥。
func newAppsEnvWithPublicKey(t *testing.T, publicKey string) (*testEnv, *fakeAppsLifecycle) {
	t.Helper()
	return newAppsEnvWithManagerOptions(t, publicKey, nil)
}

// newAppsEnvWithManagerOptions 创建注入测试 Manager 的环境，并允许修改 ManagerOptions
// （例如注入 DockerPrereq 替身）。
func newAppsEnvWithManagerOptions(t *testing.T, publicKey string, mutate func(*apps.ManagerOptions)) (*testEnv, *fakeAppsLifecycle) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "ffos.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	tok, err := auth.EnsureSetupToken(dir)
	if err != nil {
		t.Fatalf("EnsureSetupToken: %v", err)
	}
	lc := &fakeAppsLifecycle{active: true}
	opts := apps.ManagerOptions{
		DB:           db,
		AppsDir:      filepath.Join(dir, "opt-apps"),
		DataDir:      filepath.Join(dir, "data"),
		RunDir:       filepath.Join(dir, "run"),
		UnitDir:      filepath.Join(dir, "units"),
		AppPublicKey: publicKey,
		Lifecycle:    lc,
		Runner:       fakeAppsRunner{},
		Now:          func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) },
	}
	if mutate != nil {
		mutate(&opts)
	}
	manager := apps.NewManager(opts)
	env := &testEnv{
		t: t, db: db, dir: dir, token: tok,
		now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}
	cfg := config.Config{DataDir: dir, ListenAddr: "127.0.0.1:0"}
	env.srv = httpapi.NewServer(db, cfg, httpapi.WithApps(manager))
	env.srv.SetNow(func() time.Time { return env.now })
	return env, lc
}

// buildAppPackage 构造携带有效测试授权 key 的 tar.gz 应用包字节。
func buildAppPackage(t *testing.T, manifest string, files map[string]string) []byte {
	t.Helper()
	return buildAppPackageWithKey(t, manifest, files, testAppKeyJSONForManifest(t, manifest))
}

// buildAppPackageWithKey 构造指定 app-key.json 内容的 tar.gz 应用包；
// appKey 为空字符串时不写入 app-key.json，用于覆盖缺失 key 的拒绝路径。
func buildAppPackageWithKey(t *testing.T, manifest string, files map[string]string, appKey string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name, body string, mode int64) {
		hdr := &tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("write body: %v", err)
		}
	}
	add("manifest.json", manifest, 0o644)
	if appKey != "" {
		add(apps.AppKeyFileName, appKey, 0o644)
	}
	for name, body := range files {
		mode := int64(0o644)
		if strings.HasPrefix(name, "bin/") {
			mode = 0o755
		}
		add(name, body, mode)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

// uploadAppPackage 以 multipart 字段 package 上传应用包。
func (e *testEnv) uploadAppPackage(cookie *http.Cookie, csrf string, data []byte) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("package", "app.opkg")
	if err != nil {
		e.t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		e.t.Fatalf("write package: %v", err)
	}
	if err := mw.Close(); err != nil {
		e.t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/apps/install", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// appResponse 是单应用响应体。
type appResponse struct {
	App struct {
		ID             string     `json:"id"`
		Name           string     `json:"name"`
		Entry          apps.Entry `json:"entry"`
		Status         string     `json:"status"`
		Autostart      bool       `json:"autostart"`
		AllowedUserIDs []int64    `json:"allowedUserIds"`
	} `json:"app"`
}

const handlerStaticManifest = `{"schemaVersion":1,"id":"com.example.static-hello","name":"Static Hello","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"trust":"trusted"}`

const handlerServiceManifest = `{"schemaVersion":1,"id":"com.example.service-demo","name":"Service Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${FFOS_APP_SOCKET}"],"upstream":{"kind":"unix"}},"trust":"trusted"}`

// TestAppsHandlersInstallListPatchAndPermissions 验证安装、列表过滤、授权、参数错误与卸载。
func TestAppsHandlersInstallListPatchAndPermissions(t *testing.T) {
	env, _ := newAppsEnv(t)
	adminCookie, adminCSRF := env.setupAdmin()
	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")
	env.createUserViaAPI(adminCookie, adminCSRF, "bob", "bobpass123", "user")
	bobCookie, _ := env.login("bob", "bobpass123")

	pkgData := buildAppPackage(t, handlerStaticManifest, map[string]string{
		"ui/index.html": "<h1>hello</h1>",
		"icon.svg":      "<svg/>",
	})
	// 普通用户不能安装。
	rec := env.uploadAppPackage(aliceCookie, aliceCSRF, pkgData)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user install status = %d, want 403", rec.Code)
	}
	// 管理员上传合法包。
	rec = env.uploadAppPackage(adminCookie, adminCSRF, pkgData)
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin install status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created appResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode install response: %v", err)
	}
	id := "com.example.static-hello"
	if created.App.ID != id || created.App.Status != "static" || !created.App.Autostart ||
		created.App.Entry.Path != "/" || created.App.AllowedUserIDs == nil {
		t.Errorf("created app = %+v", created.App)
	}

	// 列表：admin 可见全部；未授权普通用户看不到。
	rec = env.request(http.MethodGet, "/api/v1/apps", nil, adminCookie, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), id) {
		t.Errorf("admin GET apps status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/apps", nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice GET apps status = %d", rec.Code)
	}
	var listResp struct {
		Apps []struct {
			ID string `json:"id"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Apps) != 0 {
		t.Errorf("alice should not see ungranted app: %s", rec.Body.String())
	}

	// 普通用户不能 PATCH；管理员授权后 alice 可见。
	rec = env.request(http.MethodPatch, "/api/v1/apps/"+id, map[string]any{"allowedUserIds": []int64{aliceID}}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("alice PATCH status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPatch, "/api/v1/apps/"+id, map[string]any{"allowedUserIds": []int64{aliceID}}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin PATCH status = %d body=%s", rec.Code, rec.Body.String())
	}
	var patched appResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if len(patched.App.AllowedUserIDs) != 1 || patched.App.AllowedUserIDs[0] != aliceID {
		t.Errorf("patched app allowed = %+v", patched.App)
	}
	rec = env.request(http.MethodGet, "/api/v1/apps", nil, aliceCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Apps) != 1 || listResp.Apps[0].ID != id {
		t.Errorf("alice apps after grant = %s", rec.Body.String())
	}
	// 关闭自启。
	rec = env.request(http.MethodPatch, "/api/v1/apps/"+id, map[string]any{"autostart": false}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH autostart status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.App.Autostart {
		t.Errorf("autostart should be false")
	}

	// 静态应用启停返回 409 APP_NO_SERVICE。
	rec = env.request(http.MethodPost, "/api/v1/apps/"+id+"/start", nil, adminCookie, adminCSRF)
	if rec.Code != http.StatusConflict || errorCode(t, rec) != "APP_NO_SERVICE" {
		t.Errorf("static start status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 日志：仅 admin 可读（设计 6.1 权限矩阵）；授权普通用户与未授权用户均 403；静态应用返回空列表。
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/logs?lines=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"lines":[]`) {
		t.Errorf("admin logs status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/logs", nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("alice logs status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/logs", nil, bobCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("bob logs status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodGet, "/api/v1/apps/no-such/logs", nil, adminCookie, "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "APP_NOT_FOUND" {
		t.Errorf("missing app logs status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 损坏包与缺 ui/index.html 的静态包返回 400 APP_PACKAGE_INVALID。
	rec = env.uploadAppPackage(adminCookie, adminCSRF, []byte("not a package"))
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "APP_PACKAGE_INVALID" {
		t.Errorf("corrupt package status=%d body=%s", rec.Code, rec.Body.String())
	}
	badStatic := buildAppPackage(t, handlerStaticManifest, map[string]string{"icon.svg": "<svg/>"})
	rec = env.uploadAppPackage(adminCookie, adminCSRF, badStatic)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "APP_PACKAGE_INVALID" {
		t.Errorf("missing ui status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 缺少 CSRF 的安装请求 403。
	req := httptest.NewRequest(http.MethodPost, "/api/v1/apps/install", bytes.NewReader(nil))
	req.AddCookie(adminCookie)
	noCSRF := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(noCSRF, req)
	if noCSRF.Code != http.StatusForbidden || errorCode(t, noCSRF) != "CSRF_INVALID" {
		t.Errorf("missing csrf install status=%d body=%s", noCSRF.Code, noCSRF.Body.String())
	}

	// 卸载：普通用户 403；管理员 204 后列表为空。
	rec = env.request(http.MethodDelete, "/api/v1/apps/"+id+"?deleteData=true", nil, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("alice delete status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodDelete, "/api/v1/apps/"+id+"?deleteData=true", nil, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/apps", nil, adminCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Apps) != 0 {
		t.Errorf("apps after uninstall = %s", rec.Body.String())
	}

	// 审计日志包含安装/更新/卸载动作。
	rec = env.request(http.MethodGet, "/api/v1/audit/logs?limit=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit logs status = %d", rec.Code)
	}
	for _, action := range []string{"app.install", "app.update", "app.uninstall"} {
		if !strings.Contains(rec.Body.String(), action) {
			t.Errorf("audit logs missing %q", action)
		}
	}
}

// TestAppIconEndpoint 验证应用图标接口：未登录 401、admin 200、未授权用户 403、授权后 200、缺失 404。
func TestAppIconEndpoint(t *testing.T) {
	env, _ := newAppsEnv(t)
	adminCookie, adminCSRF := env.setupAdmin()
	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, _ := env.login("alice", "alicepass1")
	pkgData := buildAppPackage(t, handlerStaticManifest, map[string]string{
		"ui/index.html": "<h1>hello</h1>",
		"icon.svg":      "<svg/>",
	})
	rec := env.uploadAppPackage(adminCookie, adminCSRF, pkgData)
	if rec.Code != http.StatusCreated {
		t.Fatalf("install status = %d body=%s", rec.Code, rec.Body.String())
	}
	id := "com.example.static-hello"
	// 未登录 401。
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/icon", nil, nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "AUTH_REQUIRED" {
		t.Errorf("unauthenticated icon status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 管理员 200，内容类型与内容正确。
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/icon", nil, adminCookie, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "<svg/>" {
		t.Errorf("admin icon status=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("icon Content-Type = %q, want image/svg+xml", ct)
	}
	// 未授权普通用户 403，授权后 200。
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/icon", nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("alice icon before grant status=%d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPatch, "/api/v1/apps/"+id, map[string]any{"allowedUserIds": []int64{aliceID}}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("grant status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/icon", nil, aliceCookie, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "<svg/>" {
		t.Errorf("alice icon after grant status=%d body=%q", rec.Code, rec.Body.String())
	}
	// 不存在的应用 404。
	rec = env.request(http.MethodGet, "/api/v1/apps/no.such.app/icon", nil, adminCookie, "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "APP_NOT_FOUND" {
		t.Errorf("missing app icon status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestAppsServiceLifecycleHTTP 验证服务应用通过 HTTP 安装/启停/重启/日志/卸载的完整链路。
func TestAppsServiceLifecycleHTTP(t *testing.T) {
	env, lc := newAppsEnv(t)
	adminCookie, adminCSRF := env.setupAdmin()
	pkgData := buildAppPackage(t, handlerServiceManifest, map[string]string{
		"bin/app": "#!/bin/sh\n",
	})
	rec := env.uploadAppPackage(adminCookie, adminCSRF, pkgData)
	if rec.Code != http.StatusCreated {
		t.Fatalf("install service status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created appResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	id := "com.example.service-demo"
	if created.App.ID != id || created.App.Status != "running" {
		t.Errorf("created service app = %+v", created.App)
	}
	joined := strings.Join(lc.calls, ",")
	if !strings.Contains(joined, "Enable:ffos-app-"+id+".service") || !strings.Contains(joined, "Start:ffos-app-"+id+".service") {
		t.Errorf("lifecycle calls after install = %v", lc.calls)
	}

	for _, action := range []string{"stop", "start", "restart"} {
		rec = env.request(http.MethodPost, fmt.Sprintf("/api/v1/apps/%s/%s", id, action), nil, adminCookie, adminCSRF)
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s status = %d body=%s", action, rec.Code, rec.Body.String())
		}
	}
	joined = strings.Join(lc.calls, ",")
	for _, want := range []string{"Stop:ffos-app-" + id + ".service", "Start:ffos-app-" + id + ".service", "Restart:ffos-app-" + id + ".service"} {
		if !strings.Contains(joined, want) {
			t.Errorf("lifecycle calls missing %s: %v", want, lc.calls)
		}
	}
	lc.logs = "first line\nsecond line\n"
	rec = env.request(http.MethodGet, "/api/v1/apps/"+id+"/logs?lines=10", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status = %d body=%s", rec.Code, rec.Body.String())
	}
	var logsResp struct {
		Lines []string `json:"lines"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &logsResp)
	if len(logsResp.Lines) != 2 || logsResp.Lines[0] != "first line" {
		t.Errorf("logs lines = %v", logsResp.Lines)
	}
	rec = env.request(http.MethodDelete, "/api/v1/apps/"+id, nil, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("uninstall status = %d body=%s", rec.Code, rec.Body.String())
	}
	joined = strings.Join(lc.calls, ",")
	if !strings.Contains(joined, "Stop:ffos-app-"+id+".service") || !strings.Contains(joined, "Disable:ffos-app-"+id+".service") {
		t.Errorf("lifecycle calls after uninstall = %v", lc.calls)
	}
}

// TestDefaultServerAppsManagerUsesDB 验证未注入自定义 Manager 时默认应用管理器使用服务端数据库，
// 避免生产 NewServer 默认实例因 DB 为空在列应用时 panic。
func TestDefaultServerAppsManagerUsesDB(t *testing.T) {
	env := newEnv(t, nil)
	cookie, csrf := env.setupAdmin()
	rec := env.request(http.MethodGet, "/api/v1/apps", nil, cookie, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /apps with default manager status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"apps":[]`) {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

// handlerDockerManifest 是携带 docker 权限的 schemaVersion 2 服务应用 manifest。
const handlerDockerManifest = `{"schemaVersion":2,"id":"com.example.docker-demo","name":"Docker Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${FFOS_APP_SOCKET}"],"upstream":{"kind":"unix"}},"permissions":["docker"],"trust":"trusted"}`

// TestInstallDockerPermissionHTTPMapping 验证 docker 权限前置校验失败映射为 409 APP_DOCKER_UNAVAILABLE。
func TestInstallDockerPermissionHTTPMapping(t *testing.T) {
	env, _ := newAppsEnvWithManagerOptions(t, testAppPublicKeyBase64(), func(opts *apps.ManagerOptions) {
		opts.DockerPrereq = func() error { return apps.ErrDockerUnavailable }
	})
	adminCookie, adminCSRF := env.setupAdmin()
	pkgData := buildAppPackage(t, handlerDockerManifest, map[string]string{
		"bin/app": "#!/bin/sh\n",
	})
	rec := env.uploadAppPackage(adminCookie, adminCSRF, pkgData)
	if rec.Code != http.StatusConflict {
		t.Fatalf("install docker app status = %d, want 409, body=%s", rec.Code, rec.Body.String())
	}
	if got := errorCode(t, rec); got != "APP_DOCKER_UNAVAILABLE" {
		t.Errorf("error code = %q, want APP_DOCKER_UNAVAILABLE, body=%s", got, rec.Body.String())
	}
}

// handlerRootManifest 是携带 root 权限的 schemaVersion 2 服务应用 manifest。
const handlerRootManifest = `{"schemaVersion":2,"id":"com.example.root-demo","name":"Root Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${FFOS_APP_SOCKET}"],"upstream":{"kind":"unix"}},"permissions":["root"],"trust":"trusted"}`

// TestInstallRootPermissionHTTPMapping 验证 root 权限前置校验失败映射为 409 APP_ROOT_UNAVAILABLE。
func TestInstallRootPermissionHTTPMapping(t *testing.T) {
	env, _ := newAppsEnvWithManagerOptions(t, testAppPublicKeyBase64(), func(opts *apps.ManagerOptions) {
		opts.RootPrereq = func() error { return apps.ErrRootUnavailable }
	})
	adminCookie, adminCSRF := env.setupAdmin()
	pkgData := buildAppPackage(t, handlerRootManifest, map[string]string{
		"bin/app": "#!/bin/sh\n",
	})
	rec := env.uploadAppPackage(adminCookie, adminCSRF, pkgData)
	if rec.Code != http.StatusConflict {
		t.Fatalf("install root app status = %d, want 409, body=%s", rec.Code, rec.Body.String())
	}
	if got := errorCode(t, rec); got != "APP_ROOT_UNAVAILABLE" {
		t.Errorf("error code = %q, want APP_ROOT_UNAVAILABLE, body=%s", got, rec.Body.String())
	}
}
