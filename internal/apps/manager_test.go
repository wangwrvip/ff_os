package apps

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ffos/internal/store"
)

// testAppKeyPrivateKey 是所有 apps 单元测试共用的确定性 Ed25519 测试私钥；
// 它不是平台真实私钥，仅用于生成可验证的测试应用包。
func testAppKeyPrivateKey() ed25519.PrivateKey {
	seed := bytes.Repeat([]byte{0x42}, ed25519.SeedSize)
	return ed25519.NewKeyFromSeed(seed)
}

// testAppPublicKeyBase64 返回与 testAppKeyPrivateKey 配对的 Base64 公钥。
func testAppPublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(testAppKeyPrivateKey().Public().(ed25519.PublicKey))
}

// testSignedAppKeyJSON 为指定 manifest 生成测试用 app-key.json。
func testSignedAppKeyJSON(t *testing.T, manifestJSON string) string {
	t.Helper()
	manifest, err := ParseManifest([]byte(manifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	key, err := SignAppKey(testAppKeyPrivateKey(), manifest)
	if err != nil {
		t.Fatalf("SignAppKey: %v", err)
	}
	data, err := json.Marshal(key)
	if err != nil {
		t.Fatalf("marshal app key: %v", err)
	}
	return string(data)
}

// fakeLifecycle 记录生命周期方法调用，可配置返回值与失败方法。
type fakeLifecycle struct {
	mu    sync.Mutex
	calls []string
	// active 是 IsActive 的返回值。
	active bool
	logs   string
	// fail 按方法名注入错误。
	fail map[string]error
}

func (f *fakeLifecycle) record(method, unit string) error {
	f.mu.Lock()
	f.calls = append(f.calls, method+":"+unit)
	err := f.fail[method]
	f.mu.Unlock()
	return err
}

func (f *fakeLifecycle) callsCopy() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeLifecycle) resetCalls() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func (f *fakeLifecycle) DaemonReload(context.Context) error { return f.record("DaemonReload", "") }
func (f *fakeLifecycle) Enable(_ context.Context, unit string) error {
	return f.record("Enable", unit)
}
func (f *fakeLifecycle) Start(_ context.Context, unit string) error {
	return f.record("Start", unit)
}
func (f *fakeLifecycle) Stop(_ context.Context, unit string) error {
	return f.record("Stop", unit)
}
func (f *fakeLifecycle) Restart(_ context.Context, unit string) error {
	return f.record("Restart", unit)
}
func (f *fakeLifecycle) Disable(_ context.Context, unit string) error {
	return f.record("Disable", unit)
}
func (f *fakeLifecycle) IsActive(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active, nil
}
func (f *fakeLifecycle) Logs(_ context.Context, unit string, lines int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "Logs:"+unit+":"+itoaInt(lines))
	return f.logs, nil
}

// runnerCall 记录 Runner 调用参数。
type runnerCall struct {
	name string
	args []string
}

// fakeRunner 记录 useradd/chown 等系统命令调用。
type fakeRunner struct {
	mu    sync.Mutex
	calls []runnerCall
}

func (r *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, runnerCall{name: name, args: append([]string(nil), args...)})
	r.mu.Unlock()
	return nil, nil
}

func (r *fakeRunner) callsCopy() []runnerCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runnerCall(nil), r.calls...)
}

// itoaInt 避免引入 strconv 仅用于测试字符串拼接。
func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if neg {
		return "-" + string(digits)
	}
	return string(digits)
}

// managerTestEnv 封装 Manager 测试环境与目录。
type managerTestEnv struct {
	manager *Manager
	lc      *fakeLifecycle
	runner  *fakeRunner
	db      *sql.DB
	appsDir string
	dataDir string
	runDir  string
	unitDir string
	adminID int64
	aliceID int64
}

// newManagerTestEnv 创建临时目录 + SQLite + fake 依赖的 Manager。
func newManagerTestEnv(t *testing.T) *managerTestEnv {
	t.Helper()
	base := t.TempDir()
	env := &managerTestEnv{
		appsDir: filepath.Join(base, "opt-apps"),
		dataDir: filepath.Join(base, "data"),
		runDir:  filepath.Join(base, "run"),
		unitDir: filepath.Join(base, "units"),
	}
	db, err := store.Open(filepath.Join(base, "apps.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	env.db = db
	env.adminID = insertTestUser(t, db, "admin", "admin")
	env.aliceID = insertTestUser(t, db, "alice", "user")
	env.lc = &fakeLifecycle{active: true}
	env.runner = &fakeRunner{}
	env.manager = NewManager(ManagerOptions{
		DB:           db,
		AppsDir:      env.appsDir,
		DataDir:      env.dataDir,
		RunDir:       env.runDir,
		UnitDir:      env.unitDir,
		AppPublicKey: testAppPublicKeyBase64(),
		Lifecycle:    env.lc,
		Runner:       env.runner,
		Now:          func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) },
	})
	return env
}

// insertTestUser 插入测试用户并返回 id。
func insertTestUser(t *testing.T, db *sql.DB, username, role string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at) VALUES (?, 'x', ?, 0, 1, 1)`, username, role)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

// serviceAppPkg 构造测试用服务应用包。
func serviceAppPkg(t *testing.T) *bytes.Buffer {
	t.Helper()
	return buildPackage(t, []tarMember{
		{name: "manifest.json", body: serviceManifestJSON},
		{name: "bin/app", mode: 0o755, body: "#!/bin/sh\n"},
		{name: AppKeyFileName, body: testSignedAppKeyJSON(t, serviceManifestJSON)},
	})
}

// staticAppPkg 构造测试用静态应用包。
func staticAppPkg(t *testing.T) *bytes.Buffer {
	t.Helper()
	return buildPackage(t, []tarMember{
		{name: "manifest.json", body: staticManifestJSON},
		{name: "icon.svg", body: "<svg/>"},
		{name: "ui/index.html", body: "<h1>hi</h1>"},
		{name: AppKeyFileName, body: testSignedAppKeyJSON(t, staticManifestJSON)},
	})
}

// readAppRow 直接查询 apps 表字段（upstream_kind/addr/autostart/created_by）。
func readAppRow(t *testing.T, db *sql.DB, id string) (kind, addr string, autostart int, createdBy sql.NullInt64) {
	t.Helper()
	err := db.QueryRow(`SELECT upstream_kind, upstream_addr, autostart, created_by FROM apps WHERE id = ?`, id).
		Scan(&kind, &addr, &autostart, &createdBy)
	if err != nil {
		t.Fatalf("query app row: %v", err)
	}
	return
}

// TestInstallServiceApp 验证服务应用安装目录/unit 生成、占位符替换、生命周期调用与重复安装拒绝。
func TestInstallServiceApp(t *testing.T) {
	env := newManagerTestEnv(t)
	ctx := context.Background()
	view, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	id := "com.example.service-demo"
	if view.ID != id || view.Name != "Service Demo" || view.Status != "running" || !view.Autostart {
		t.Errorf("view = %+v", view)
	}
	installDir := filepath.Join(env.appsDir, id)
	dataPath := filepath.Join(env.dataDir, "apps", id)
	configPath := filepath.Join(dataPath, "config")
	runPath := filepath.Join(env.runDir, "apps", id)
	socketPath := filepath.Join(runPath, "app.sock")
	unitPath := filepath.Join(env.unitDir, "ffos-app-"+id+".service")
	unitName := "ffos-app-" + id + ".service"

	if _, err := os.Stat(filepath.Join(installDir, "bin", "app")); err != nil {
		t.Errorf("installed binary missing: %v", err)
	}
	dataInfo, err := os.Stat(dataPath)
	if err != nil {
		t.Fatalf("data dir missing: %v", err)
	}
	if dataInfo.Mode().Perm() != 0o700 {
		t.Errorf("data dir mode = %o, want 700", dataInfo.Mode().Perm())
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Errorf("config dir missing: %v", err)
	}
	if _, err := os.Stat(runPath); err != nil {
		t.Errorf("run dir missing: %v", err)
	}

	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	unit := string(unitBytes)
	username := appUserName(id)
	for _, want := range []string{
		"ExecStart=" + filepath.Join(installDir, "bin", "app") + " --socket " + socketPath,
		"Environment=FFOS_APP_ID=" + id,
		"Environment=FFOS_APP_SOCKET=" + socketPath,
		"Environment=FFOS_APP_DATA_DIR=" + dataPath,
		"Environment=FFOS_APP_CONFIG_DIR=" + configPath,
		"User=" + username,
		"WorkingDirectory=" + installDir,
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "${FFOS_APP_SOCKET}") {
		t.Errorf("unit still contains unreplaced placeholder:\n%s", unit)
	}

	calls := env.lc.callsCopy()
	if len(calls) < 3 || calls[0] != "DaemonReload:" || calls[1] != "Enable:"+unitName || calls[2] != "Start:"+unitName {
		t.Errorf("lifecycle calls = %v, want DaemonReload, Enable, Start", calls)
	}

	runnerCalls := env.runner.callsCopy()
	foundUseradd, foundChown, foundChownRun := false, false, false
	for _, call := range runnerCalls {
		if call.name == "useradd" {
			joined := strings.Join(call.args, " ")
			if strings.Contains(joined, "--system") && strings.Contains(joined, "--no-create-home") &&
				strings.Contains(joined, "/usr/sbin/nologin") && strings.HasSuffix(joined, username) {
				foundUseradd = true
			}
		}
		if call.name == "chown" && len(call.args) >= 3 && call.args[0] == "-R" && call.args[1] == username && call.args[2] == dataPath {
			foundChown = true
		}
		if call.name == "chown" && len(call.args) >= 3 && call.args[0] == "-R" && call.args[1] == username && call.args[2] == runPath {
			foundChownRun = true
		}
	}
	if !foundUseradd {
		t.Errorf("useradd call missing: %+v", runnerCalls)
	}
	if !foundChown {
		t.Errorf("chown data dir call missing: %+v", runnerCalls)
	}
	if !foundChownRun {
		t.Errorf("chown run dir call missing: %+v", runnerCalls)
	}

	kind, addr, autostart, createdBy := readAppRow(t, env.db, id)
	if kind != "unix" || addr != socketPath || autostart != 1 || !createdBy.Valid || createdBy.Int64 != env.adminID {
		t.Errorf("row = kind=%q addr=%q autostart=%d createdBy=%+v", kind, addr, autostart, createdBy)
	}

	// 重复安装返回 ErrAlreadyExists 且不残留临时目录。
	if _, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("duplicate install err = %v, want ErrAlreadyExists", err)
	}
	entries, _ := os.ReadDir(env.appsDir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Errorf("temp dir left after install: %s", entry.Name())
		}
	}
	// 损坏包返回 ErrPackageInvalid。
	if _, err := env.manager.Install(ctx, bytes.NewReader([]byte("broken")), env.adminID); !errors.Is(err, ErrPackageInvalid) {
		t.Errorf("broken package err = %v, want ErrPackageInvalid", err)
	}
}

// TestInstallServiceAppDirPermissions 回归：安装目录与父目录必须对专用用户可遍历，
// 数据目录保持 0700；已有过紧的父目录权限应在安装时修复（root+systemd 实装踩坑）。
func TestInstallServiceAppDirPermissions(t *testing.T) {
	env := newManagerTestEnv(t)
	// 模拟旧版本/失败安装遗留的过紧父目录权限。
	for _, p := range []string{
		env.appsDir,
		filepath.Join(env.dataDir, "apps"),
		filepath.Join(env.runDir, "apps"),
	} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.manager.Install(context.Background(), serviceAppPkg(t), env.adminID); err != nil {
		t.Fatalf("Install: %v", err)
	}
	id := "com.example.service-demo"
	paths := map[string]os.FileMode{
		env.appsDir:                            0o755,
		filepath.Join(env.appsDir, id):         0o755,
		env.dataDir:                            0o755,
		filepath.Join(env.dataDir, "apps"):     0o755,
		env.runDir:                             0o755,
		filepath.Join(env.runDir, "apps"):      0o755,
		filepath.Join(env.dataDir, "apps", id): 0o700,
		filepath.Join(env.runDir, "apps", id):  0o755,
	}
	for p, want := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Errorf("stat %s: %v", p, err)
			continue
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %o, want %o", p, info.Mode().Perm(), want)
		}
	}
}

// TestIconPathAccessAndSafety 验证图标路径解析、授权、缺失与符号链接逃逸拒绝。
func TestIconPathAccessAndSafety(t *testing.T) {
	env := newManagerTestEnv(t)
	ctx := context.Background()
	id := "com.example.static-hello"
	if _, err := env.manager.Install(ctx, staticAppPkg(t), env.adminID); err != nil {
		t.Fatalf("Install: %v", err)
	}
	p, err := env.manager.IconPath(ctx, env.adminID, "admin", id)
	if err != nil {
		t.Fatalf("IconPath admin: %v", err)
	}
	if filepath.Base(p) != "icon.svg" {
		t.Errorf("icon path = %s, want icon.svg", p)
	}
	// 未授权普通用户 403。
	if _, err := env.manager.IconPath(ctx, env.aliceID, "user", id); !errors.Is(err, ErrForbidden) {
		t.Errorf("unauthorized user err = %v, want ErrForbidden", err)
	}
	// 授权后可访问。
	allow := []int64{env.aliceID}
	if err := env.manager.UpdateSettings(ctx, id, nil, &allow); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if _, err := env.manager.IconPath(ctx, env.aliceID, "user", id); err != nil {
		t.Errorf("authorized user err = %v", err)
	}
	// 不存在应用返回 ErrNotFound。
	if _, err := env.manager.IconPath(ctx, env.adminID, "admin", "no.such.app"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing app err = %v, want ErrNotFound", err)
	}
	// 图标文件缺失返回 ErrNotFound。
	if err := os.Remove(filepath.Join(env.appsDir, id, "icon.svg")); err != nil {
		t.Fatal(err)
	}
	if _, err := env.manager.IconPath(ctx, env.adminID, "admin", id); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing icon err = %v, want ErrNotFound", err)
	}
}

// TestInstallStaticAppAndAccess 验证静态应用不触发生命周期/用户创建，并验证授权与列表过滤。
func TestInstallStaticAppAndAccess(t *testing.T) {
	env := newManagerTestEnv(t)
	ctx := context.Background()
	view, err := env.manager.Install(ctx, staticAppPkg(t), env.adminID)
	if err != nil {
		t.Fatalf("Install static: %v", err)
	}
	id := "com.example.static-hello"
	if view.Status != "static" || view.ID != id {
		t.Errorf("view = %+v", view)
	}
	if len(env.lc.callsCopy()) != 0 {
		t.Errorf("static install should not call lifecycle: %v", env.lc.callsCopy())
	}
	if len(env.runner.callsCopy()) != 0 {
		t.Errorf("static install should not call runner: %v", env.runner.callsCopy())
	}
	unitPath := filepath.Join(env.unitDir, "ffos-app-"+id+".service")
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Errorf("static app should not write unit file")
	}
	kind, addr, _, _ := readAppRow(t, env.db, id)
	if kind != "" || addr != "" {
		t.Errorf("static row kind=%q addr=%q", kind, addr)
	}

	// admin 可访问静态应用并拿到 UI 目录。
	target, err := env.manager.Target(ctx, env.adminID, "admin", id)
	if err != nil {
		t.Fatalf("admin Target: %v", err)
	}
	if target.Kind != "static" || target.UIDir != filepath.Join(env.appsDir, id, "ui") || target.UpstreamAddr != "" {
		t.Errorf("static target = %+v", target)
	}
	// 未授权普通用户被拒。
	if _, err := env.manager.Target(ctx, env.aliceID, "user", id); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice Target err = %v, want ErrForbidden", err)
	}
	// 授权后可见并出现在列表中。
	grants := []int64{env.aliceID}
	if err := env.manager.UpdateSettings(ctx, id, nil, &grants); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	target, err = env.manager.Target(ctx, env.aliceID, "user", id)
	if err != nil || target.Kind != "static" {
		t.Errorf("alice Target after grant = %+v err=%v", target, err)
	}
	aliceApps, err := env.manager.List(ctx, env.aliceID, "user")
	if err != nil || len(aliceApps) != 1 || aliceApps[0].ID != id {
		t.Errorf("alice List = %+v err=%v", aliceApps, err)
	}
	if len(aliceApps) == 1 && (len(aliceApps[0].AllowedUserIDs) != 1 || aliceApps[0].AllowedUserIDs[0] != env.aliceID) {
		t.Errorf("AllowedUserIDs = %v", aliceApps[0].AllowedUserIDs)
	}
	adminApps, err := env.manager.List(ctx, env.adminID, "admin")
	if err != nil || len(adminApps) != 1 {
		t.Errorf("admin List = %+v err=%v", adminApps, err)
	}
	// 清空授权后普通用户不可见。
	empty := []int64{}
	if err := env.manager.UpdateSettings(ctx, id, nil, &empty); err != nil {
		t.Fatal(err)
	}
	aliceApps, err = env.manager.List(ctx, env.aliceID, "user")
	if err != nil || len(aliceApps) != 0 {
		t.Errorf("alice List after revoke = %+v err=%v", aliceApps, err)
	}
	if _, err := env.manager.Target(ctx, env.aliceID, "user", id); !errors.Is(err, ErrForbidden) {
		t.Errorf("alice Target after revoke err = %v", err)
	}

	// 静态应用启停返回 ErrNoService；日志为空；Target 不存在返回 ErrNotFound。
	for name, fn := range map[string]func(context.Context, string) error{
		"start":   env.manager.Start,
		"stop":    env.manager.Stop,
		"restart": env.manager.Restart,
	} {
		if err := fn(ctx, id); !errors.Is(err, ErrNoService) {
			t.Errorf("%s static err = %v, want ErrNoService", name, err)
		}
	}
	lines, err := env.manager.Logs(ctx, id, 100)
	if err != nil || len(lines) != 0 {
		t.Errorf("static Logs = %v err=%v", lines, err)
	}
	if _, err := env.manager.Target(ctx, env.adminID, "admin", "no-such-app"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Target missing err = %v", err)
	}
	if err := env.manager.Start(ctx, "no-such-app"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Start missing err = %v", err)
	}
}

// TestLifecycleOperationsAndUpdateSettings 验证启停重启、自启开关、授权更新、状态与日志。
func TestLifecycleOperationsAndUpdateSettings(t *testing.T) {
	env := newManagerTestEnv(t)
	ctx := context.Background()
	if _, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID); err != nil {
		t.Fatalf("Install: %v", err)
	}
	id := "com.example.service-demo"
	unitName := "ffos-app-" + id + ".service"
	unit := "ffos-app-" + id + ".service"
	socketPath := filepath.Join(env.runDir, "apps", id, "app.sock")

	env.lc.resetCalls()
	if err := env.manager.Start(ctx, id); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := env.manager.Stop(ctx, id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := env.manager.Restart(ctx, id); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	wantCalls := []string{"Start:" + unitName, "Stop:" + unitName, "Restart:" + unitName}
	got := env.lc.callsCopy()
	if strings.Join(got, ",") != strings.Join(wantCalls, ",") {
		t.Errorf("lifecycle calls = %v, want %v", got, wantCalls)
	}

	// 状态由 IsActive 决定。
	env.lc.mu.Lock()
	env.lc.active = false
	env.lc.mu.Unlock()
	appsList, err := env.manager.List(ctx, env.adminID, "admin")
	if err != nil || len(appsList) != 1 || appsList[0].Status != "stopped" {
		t.Errorf("list stopped = %+v err=%v", appsList, err)
	}
	env.lc.mu.Lock()
	env.lc.active = true
	env.lc.mu.Unlock()
	appsList, _ = env.manager.List(ctx, env.adminID, "admin")
	if len(appsList) != 1 || appsList[0].Status != "running" {
		t.Errorf("list running = %+v", appsList)
	}

	// 自启开关同步调用 Disable/Enable。
	env.lc.resetCalls()
	autostartFalse := false
	if err := env.manager.UpdateSettings(ctx, id, &autostartFalse, nil); err != nil {
		t.Fatalf("UpdateSettings autostart false: %v", err)
	}
	if calls := env.lc.callsCopy(); len(calls) != 1 || calls[0] != "Disable:"+unitName {
		t.Errorf("disable calls = %v", calls)
	}
	var autostart int
	if err := env.db.QueryRow(`SELECT autostart FROM apps WHERE id = ?`, id).Scan(&autostart); err != nil || autostart != 0 {
		t.Errorf("autostart = %d err=%v, want 0", autostart, err)
	}
	env.lc.resetCalls()
	autostartTrue := true
	if err := env.manager.UpdateSettings(ctx, id, &autostartTrue, nil); err != nil {
		t.Fatal(err)
	}
	if calls := env.lc.callsCopy(); len(calls) != 1 || calls[0] != "Enable:"+unit {
		t.Errorf("enable calls = %v", calls)
	}

	// 授权更新 + 普通用户访问。
	grants := []int64{env.aliceID}
	if err := env.manager.UpdateSettings(ctx, id, nil, &grants); err != nil {
		t.Fatal(err)
	}
	aliceApps, err := env.manager.List(ctx, env.aliceID, "user")
	if err != nil || len(aliceApps) != 1 || aliceApps[0].ID != id || len(aliceApps[0].AllowedUserIDs) != 1 || aliceApps[0].AllowedUserIDs[0] != env.aliceID {
		t.Errorf("alice apps = %+v err=%v", aliceApps, err)
	}
	target, err := env.manager.Target(ctx, env.aliceID, "user", id)
	if err != nil || target.Kind != "unix" || target.UpstreamAddr != socketPath {
		t.Errorf("alice target = %+v err=%v", target, err)
	}
	// 无效用户 id 拒绝。
	bad := []int64{99999}
	if err := env.manager.UpdateSettings(ctx, id, nil, &bad); err == nil {
		t.Error("expected invalid user id error")
	}

	// 日志：调用 lifecycle.Logs 并拆行。
	env.lc.resetCalls()
	env.lc.logs = "line1\nline2\n"
	lines, err := env.manager.Logs(ctx, id, 50)
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	if strings.Join(lines, ",") != "line1,line2" {
		t.Errorf("logs = %v", lines)
	}
	if calls := env.lc.callsCopy(); len(calls) != 1 || calls[0] != "Logs:"+unit+":50" {
		t.Errorf("logs lifecycle calls = %v", calls)
	}
}

// TestUninstall 验证卸载调用 Stop/Disable、移除 unit/目录/数据库，以及 deleteData 开关。
func TestUninstall(t *testing.T) {
	env := newManagerTestEnv(t)
	ctx := context.Background()
	if _, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID); err != nil {
		t.Fatalf("Install: %v", err)
	}
	id := "com.example.service-demo"
	unitName := "ffos-app-" + id + ".service"
	dataPath := filepath.Join(env.dataDir, "apps", id)
	installDir := filepath.Join(env.appsDir, id)
	unitPath := filepath.Join(env.unitDir, unitName)
	marker := filepath.Join(dataPath, "keep.txt")
	if err := os.WriteFile(marker, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.lc.resetCalls()
	if err := env.manager.Uninstall(ctx, id, false); err != nil {
		t.Fatalf("Uninstall deleteData=false: %v", err)
	}
	calls := strings.Join(env.lc.callsCopy(), ",")
	if !strings.Contains(calls, "Stop:"+unitName) || !strings.Contains(calls, "Disable:"+unitName) {
		t.Errorf("uninstall lifecycle calls = %v", env.lc.callsCopy())
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Errorf("unit file still exists after uninstall")
	}
	if _, err := os.Stat(installDir); !os.IsNotExist(err) {
		t.Errorf("install dir still exists after uninstall")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("deleteData=false should keep data dir: %v", err)
	}
	foundUserdel := false
	for _, call := range env.runner.callsCopy() {
		if call.name == "userdel" && len(call.args) == 1 && call.args[0] == appUserName(id) {
			foundUserdel = true
		}
	}
	if !foundUserdel {
		t.Errorf("uninstall should call userdel %s: %+v", appUserName(id), env.runner.callsCopy())
	}
	if _, err := env.manager.Target(ctx, env.adminID, "admin", id); !errors.Is(err, ErrNotFound) {
		t.Errorf("Target after uninstall err = %v", err)
	}
	appsList, _ := env.manager.List(ctx, env.adminID, "admin")
	if len(appsList) != 0 {
		t.Errorf("apps after uninstall = %+v", appsList)
	}
	if err := env.manager.Uninstall(ctx, id, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("Uninstall missing err = %v, want ErrNotFound", err)
	}

	// 重新安装后 deleteData=true 应删除数据目录。
	if _, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if err := os.WriteFile(marker, []byte("data2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := env.manager.Uninstall(ctx, id, true); err != nil {
		t.Fatalf("Uninstall deleteData=true: %v", err)
	}
	if _, err := os.Stat(dataPath); !os.IsNotExist(err) {
		t.Errorf("deleteData=true should remove data dir")
	}
}

// TestInstallRollbackOnLifecycleFailure 验证安装过程中生命周期失败时回滚目录、unit、用户与数据库。
func TestInstallRollbackOnLifecycleFailure(t *testing.T) {
	env := newManagerTestEnv(t)
	env.lc.fail = map[string]error{"Start": errors.New("systemd start failed")}
	ctx := context.Background()
	if _, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID); err == nil {
		t.Fatal("expected install error")
	}
	id := "com.example.service-demo"
	if _, err := os.Stat(filepath.Join(env.appsDir, id)); !os.IsNotExist(err) {
		t.Errorf("install dir should be removed on rollback")
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "apps", id)); !os.IsNotExist(err) {
		t.Errorf("data dir should be removed on rollback")
	}
	if _, err := os.Stat(filepath.Join(env.unitDir, "ffos-app-"+id+".service")); !os.IsNotExist(err) {
		t.Errorf("unit file should be removed on rollback")
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM apps WHERE id = ?`, id).Scan(&count); err != nil || count != 0 {
		t.Errorf("apps row count after rollback = %d err=%v", count, err)
	}
	foundUserdel := false
	for _, call := range env.runner.callsCopy() {
		if call.name == "userdel" {
			foundUserdel = true
		}
	}
	if !foundUserdel {
		t.Errorf("userdel rollback call missing: %+v", env.runner.callsCopy())
	}
	entries, _ := os.ReadDir(env.appsDir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Errorf("temp dir left after rollback: %s", entry.Name())
		}
	}
}

// TestInstallRollbackKeepsExistingData 验证安装失败回滚时不会删除此前已存在的应用数据目录。
func TestInstallRollbackKeepsExistingData(t *testing.T) {
	env := newManagerTestEnv(t)
	id := "com.example.service-demo"
	dataPath := filepath.Join(env.dataDir, "apps", id)
	if err := os.MkdirAll(dataPath, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dataPath, "keep.txt")
	if err := os.WriteFile(marker, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.lc.fail = map[string]error{"Start": errors.New("start failed")}
	if _, err := env.manager.Install(context.Background(), serviceAppPkg(t), env.adminID); err == nil {
		t.Fatal("expected install failure")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "precious" {
		t.Fatalf("existing data should survive rollback: data=%q err=%v", data, err)
	}
}

// TestRenderUnitEscapesSystemdArgs 验证 systemd ExecStart 参数转义（% 与引号/反斜杠）。
func TestRenderUnitEscapesSystemdArgs(t *testing.T) {
	m := Manifest{
		ID: "com.example.escape",
		Service: &Service{
			Command: []string{"bin/app", "--url", "http://x/a%20b", `a"b`},
		},
	}
	unit, err := renderUnit(m, "/opt/ffos/apps/com.example.escape", "/var/lib/ffos/apps/com.example.escape", "/data/config", "/run/ffos/apps/com.example.escape/app.sock", "", "ffos-app-escape")
	if err != nil {
		t.Fatalf("renderUnit: %v", err)
	}
	if !strings.Contains(unit, "ExecStart=/opt/ffos/apps/com.example.escape/bin/app --url http://x/a%%20b \"a\\\"b\"") {
		t.Fatalf("unexpected ExecStart escaping:\n%s", unit)
	}
}

// TestLifecycleEnableDisableDoNotUseNow 验证启用/禁用自启不会顺带启动或停止服务。
func TestLifecycleEnableDisableDoNotUseNow(t *testing.T) {
	runner := &fakeRunner{}
	lc := NewSystemdLifecycle(runner)
	ctx := context.Background()
	if err := lc.Enable(ctx, "u.service"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if err := lc.Disable(ctx, "u.service"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	calls := runner.callsCopy()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	if strings.Join(calls[0].args, " ") != "enable u.service" {
		t.Errorf("Enable args = %v, want enable u.service", calls[0].args)
	}
	if strings.Join(calls[1].args, " ") != "disable u.service" {
		t.Errorf("Disable args = %v, want disable u.service", calls[1].args)
	}
}
