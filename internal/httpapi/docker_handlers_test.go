package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ffos/internal/dockerdaemon"
	"ffos/internal/httpapi"
)

// dockerSettingsPath 是 Docker 设置 API 的固定路由路径。
const dockerSettingsPath = "/api/v1/docker/settings"

// dockerRunnerCall 记录一次 fakeRunner 收到的外部命令调用，便于断言是否触发重启。
type dockerRunnerCall struct {
	name string
	args []string
}

// fakeDockerDaemonRunner 实现 dockerdaemon.Runner，不执行真实系统命令。
type fakeDockerDaemonRunner struct {
	// active 控制 systemctl is-active docker 的输出：true 返回 active，false 返回错误。
	active bool
	// restartErr 非 nil 时 systemctl restart docker 返回该错误。
	restartErr error
	// startErr 非 nil 时 systemctl start docker 返回该错误。
	startErr error
	// calls 按调用顺序记录全部命令，用于验证 is-active、restart 与 start 的调用次数。
	calls []dockerRunnerCall
}

// Run 记录命令调用并按 systemctl 子命令返回可预期的结果。
func (f *fakeDockerDaemonRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, dockerRunnerCall{name: name, args: append([]string(nil), args...)})
	if name == "systemctl" && len(args) > 0 {
		switch args[0] {
		case "is-active":
			// Store 以输出等于 active 判定运行中，非 active 会附带非零退出错误。
			if f.active {
				return []byte("active\n"), nil
			}
			return []byte("inactive\n"), errors.New("exit status 3")
		case "restart":
			if f.restartErr != nil {
				return nil, f.restartErr
			}
			return nil, nil
		case "start":
			if f.startErr != nil {
				return nil, f.startErr
			}
			return nil, nil
		}
	}
	return nil, fmt.Errorf("unexpected command %s %v", name, args)
}

// restartCalls 返回 systemctl restart docker 的调用次数。
func (f *fakeDockerDaemonRunner) restartCalls() int {
	count := 0
	for _, call := range f.calls {
		if call.name == "systemctl" && len(call.args) >= 2 && call.args[0] == "restart" && call.args[1] == "docker" {
			count++
		}
	}
	return count
}

// startCalls 返回 systemctl start docker 的调用次数。
func (f *fakeDockerDaemonRunner) startCalls() int {
	count := 0
	for _, call := range f.calls {
		if call.name == "systemctl" && len(call.args) >= 2 && call.args[0] == "start" && call.args[1] == "docker" {
			count++
		}
	}
	return count
}

// newDockerTestEnv 创建注入临时 daemon.json 路径与 fakeRunner 的测试环境，并返回文件路径。
func newDockerTestEnv(t *testing.T, runner *fakeDockerDaemonRunner) (*testEnv, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.json")
	env := newEnvWithOpts(t, nil, httpapi.WithDockerDaemon(dockerdaemon.New(path, runner)))
	return env, path
}

// dockerSettingsResponseBody 是 Docker 设置 GET/PATCH 的成功响应体。
type dockerSettingsResponseBody struct {
	Settings dockerdaemon.Settings `json:"settings"`
	Status   dockerdaemon.Status   `json:"status"`
}

// decodeDockerSettingsResponse 解析成功响应；解析失败直接终止测试。
func decodeDockerSettingsResponse(t *testing.T, rec *httptest.ResponseRecorder) dockerSettingsResponseBody {
	t.Helper()
	var got dockerSettingsResponseBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode docker settings response %q: %v", rec.Body.String(), err)
	}
	return got
}

// rawDockerPatchRequest 直接发送原始 PATCH 请求体，用于覆盖非法 JSON 等场景。
func rawDockerPatchRequest(env *testEnv, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPatch, dockerSettingsPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// dockerAuditEntry 是审计查询返回条目的测试精简结构。
type dockerAuditEntry struct {
	Action string `json:"action"`
	Target string `json:"target"`
	Result string `json:"result"`
	Detail string `json:"detail"`
}

// fetchDockerAuditEntries 通过审计查询接口读取审计记录。
func fetchDockerAuditEntries(t *testing.T, env *testEnv, adminCookie *http.Cookie) []dockerAuditEntry {
	t.Helper()
	rec := env.request(http.MethodGet, "/api/v1/audit/logs?limit=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit logs status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Logs []dockerAuditEntry `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode audit logs: %v", err)
	}
	return resp.Logs
}

// filterDockerAudit 按 action 过滤审计记录。
func filterDockerAudit(entries []dockerAuditEntry, action string) []dockerAuditEntry {
	out := make([]dockerAuditEntry, 0)
	for _, entry := range entries {
		if entry.Action == action {
			out = append(out, entry)
		}
	}
	return out
}

// TestDockerSettingsRequiresAdmin 验证未登录返回 401、普通用户访问返回 403。
func TestDockerSettingsRequiresAdmin(t *testing.T) {
	runner := &fakeDockerDaemonRunner{active: true}
	env, path := newDockerTestEnv(t, runner)

	// 未登录 GET/PATCH 都应被 requireUser 拒绝为 401。
	rec := env.request(http.MethodGet, dockerSettingsPath, nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous GET status = %d, want 401", rec.Code)
	}
	rec = env.request(http.MethodPatch, dockerSettingsPath, map[string]any{"liveRestore": true}, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous PATCH status = %d, want 401", rec.Code)
	}

	adminCookie, adminCSRF := env.setupAdmin()
	env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")

	// 普通用户 GET/PATCH 都应被 requireAdmin 拒绝为 403。
	rec = env.request(http.MethodGet, dockerSettingsPath, nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "FORBIDDEN" {
		t.Errorf("non-admin GET status = %d body=%s, want 403 FORBIDDEN", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPatch, dockerSettingsPath, map[string]any{"liveRestore": true}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "FORBIDDEN" {
		t.Errorf("non-admin PATCH status = %d body=%s, want 403 FORBIDDEN", rec.Code, rec.Body.String())
	}

	// 被拒绝的请求不得触碰 daemon.json，也不得触发任何 systemctl 调用。
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("daemon.json unexpectedly created: stat err=%v", err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("runner calls = %d, want 0", len(runner.calls))
	}
}

// TestDockerSettingsGetDefaultsAndActive 验证文件缺失默认值、状态来源与非法 JSON 读取失败。
func TestDockerSettingsGetDefaultsAndActive(t *testing.T) {
	runner := &fakeDockerDaemonRunner{active: true}
	env, path := newDockerTestEnv(t, runner)
	adminCookie, _ := env.setupAdmin()

	// 文件缺失时返回 200 与归一化默认值，状态取 fakeRunner 的 active 输出。
	rec := env.request(http.MethodGet, dockerSettingsPath, nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET defaults status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"registryMirrors":[]`) {
		t.Errorf("GET defaults body missing empty registryMirrors array: %s", rec.Body.String())
	}
	got := decodeDockerSettingsResponse(t, rec)
	if got.Settings.RegistryMirrors == nil || len(got.Settings.RegistryMirrors) != 0 {
		t.Errorf("default registryMirrors = %#v, want non-nil empty slice", got.Settings.RegistryMirrors)
	}
	if got.Settings.DataRoot != "" || got.Settings.LiveRestore {
		t.Errorf("default settings = %+v, want empty dataRoot and liveRestore=false", got.Settings)
	}
	if got.Settings.Proxies != (dockerdaemon.Proxies{}) {
		t.Errorf("default proxies = %+v, want empty", got.Settings.Proxies)
	}
	if !got.Status.Active {
		t.Errorf("status.active = false, want true from fake runner")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("GET must not create daemon.json: stat err=%v", err)
	}

	// 切换到未激活状态后，GET 的 status.active 应随 fakeRunner 变化。
	runner.active = false
	rec = env.request(http.MethodGet, dockerSettingsPath, nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET inactive status = %d body=%s", rec.Code, rec.Body.String())
	}
	got = decodeDockerSettingsResponse(t, rec)
	if got.Status.Active {
		t.Errorf("status.active = true, want false from fake runner")
	}

	// daemon.json 内容非法时返回 500 DOCKER_SETTINGS_READ_FAILED。
	if err := os.WriteFile(path, []byte("{not-valid-json"), 0o644); err != nil {
		t.Fatalf("write invalid daemon.json: %v", err)
	}
	rec = env.request(http.MethodGet, dockerSettingsPath, nil, adminCookie, "")
	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "DOCKER_SETTINGS_READ_FAILED" {
		t.Errorf("GET invalid file status = %d body=%s, want 500 DOCKER_SETTINGS_READ_FAILED", rec.Code, rec.Body.String())
	}
}

// TestDockerSettingsPatchRequiresCSRFAndValidates 验证 CSRF 与请求体/字段校验错误码。
func TestDockerSettingsPatchRequiresCSRFAndValidates(t *testing.T) {
	runner := &fakeDockerDaemonRunner{active: true}
	env, path := newDockerTestEnv(t, runner)
	adminCookie, adminCSRF := env.setupAdmin()

	validBody := map[string]any{"registryMirrors": []string{"https://docker.fnnas.com"}}

	// 缺少 CSRF 与错误 CSRF 都应返回 403 CSRF_INVALID。
	rec := env.request(http.MethodPatch, dockerSettingsPath, validBody, adminCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "CSRF_INVALID" {
		t.Errorf("missing csrf status = %d body=%s, want 403 CSRF_INVALID", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPatch, dockerSettingsPath, validBody, adminCookie, "wrong-csrf")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "CSRF_INVALID" {
		t.Errorf("wrong csrf status = %d body=%s, want 403 CSRF_INVALID", rec.Code, rec.Body.String())
	}

	// 原始非法 JSON 请求体（含空体、null、尾随内容、多个 JSON 值）都应返回 400。
	rawCases := []struct {
		name string
		body string
	}{
		{"empty body", ""},
		{"malformed json", `{"registryMirrors":[`},
		{"null body", `null`},
		{"trailing garbage", `{"liveRestore":true}x`},
		{"second json value", `{"liveRestore":true} {}`},
	}
	for _, tc := range rawCases {
		rec = rawDockerPatchRequest(env, tc.body, adminCookie, adminCSRF)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "DOCKER_SETTINGS_INVALID" {
			t.Errorf("%s status = %d body=%s, want 400 DOCKER_SETTINGS_INVALID", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 结构合法但字段非法/未知/类型错误的请求体同样返回 400 DOCKER_SETTINGS_INVALID。
	invalidCases := []struct {
		name string
		body map[string]any
	}{
		{"unknown field", map[string]any{"unknown": true}},
		{"unknown proxy field", map[string]any{"proxies": map[string]any{"bad-field": "x"}}},
		{"invalid mirror scheme", map[string]any{"registryMirrors": []string{"ftp://mirror.example.com"}}},
		{"mirror with whitespace", map[string]any{"registryMirrors": []string{"https://bad host.example.com"}}},
		{"relative dataRoot", map[string]any{"dataRoot": "relative/path"}},
		{"traversal dataRoot", map[string]any{"dataRoot": "/vol/../etc"}},
		{"invalid proxy scheme", map[string]any{"proxies": map[string]string{"http-proxy": "ftp://proxy.example.com"}}},
		{"wrong liveRestore type", map[string]any{"liveRestore": "true"}},
	}
	for _, tc := range invalidCases {
		rec = env.request(http.MethodPatch, dockerSettingsPath, tc.body, adminCookie, adminCSRF)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "DOCKER_SETTINGS_INVALID" {
			t.Errorf("%s status = %d body=%s, want 400 DOCKER_SETTINGS_INVALID", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 所有非法请求都不得写文件或触发 systemctl。
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("invalid PATCH must not create daemon.json: stat err=%v", err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("invalid PATCH runner calls = %d, want 0", len(runner.calls))
	}
}

// TestDockerSettingsPatchSuccessAndAudit 验证成功更新、未知键保留、备份、重启与审计。
func TestDockerSettingsPatchSuccessAndAudit(t *testing.T) {
	runner := &fakeDockerDaemonRunner{active: true}
	env, path := newDockerTestEnv(t, runner)
	adminCookie, adminCSRF := env.setupAdmin()

	// 初始文件包含未知键 log-driver，更新后必须原样保留。
	initial := "{\n  \"log-driver\": \"json-file\",\n  \"registry-mirrors\": [\"https://old.example.com\"],\n  \"live-restore\": false\n}\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial daemon.json: %v", err)
	}

	rec := env.request(http.MethodPatch, dockerSettingsPath, map[string]any{
		"registryMirrors": []string{"https://docker.fnnas.com"},
		"liveRestore":     true,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d body=%s", rec.Code, rec.Body.String())
	}
	got := decodeDockerSettingsResponse(t, rec)
	if len(got.Settings.RegistryMirrors) != 1 || got.Settings.RegistryMirrors[0] != "https://docker.fnnas.com" {
		t.Errorf("patched registryMirrors = %v", got.Settings.RegistryMirrors)
	}
	if !got.Settings.LiveRestore {
		t.Errorf("patched liveRestore = false, want true")
	}
	if got.Settings.DataRoot != "" {
		t.Errorf("patched dataRoot = %q, want empty", got.Settings.DataRoot)
	}
	if !got.Status.Active {
		t.Errorf("status.active = false, want true")
	}

	// daemon.json 应写入白名单键，同时保留未知键。
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read daemon.json: %v", err)
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("parse daemon.json %s: %v", string(data), err)
	}
	var mirrors []string
	if err := json.Unmarshal(entries["registry-mirrors"], &mirrors); err != nil {
		t.Fatalf("parse registry-mirrors: %v", err)
	}
	if len(mirrors) != 1 || mirrors[0] != "https://docker.fnnas.com" {
		t.Errorf("daemon.json registry-mirrors = %v, want new mirror", mirrors)
	}
	var liveRestore bool
	if err := json.Unmarshal(entries["live-restore"], &liveRestore); err != nil {
		t.Fatalf("parse live-restore: %v", err)
	}
	if !liveRestore {
		t.Errorf("daemon.json live-restore = false, want true")
	}
	var logDriver string
	if err := json.Unmarshal(entries["log-driver"], &logDriver); err != nil {
		t.Fatalf("parse log-driver: %v", err)
	}
	if logDriver != "json-file" {
		t.Errorf("daemon.json log-driver = %q, want preserved json-file", logDriver)
	}

	// .bak 应保留原始文件字节，且 restart 只调用一次。
	bak, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("read daemon.json.bak: %v", err)
	}
	if string(bak) != initial {
		t.Errorf("daemon.json.bak = %q, want original %q", string(bak), initial)
	}
	if count := runner.restartCalls(); count != 1 {
		t.Errorf("restart calls = %d, want 1", count)
	}

	// 审计应新增一条 docker.settings.update 记录，detail 只含键名不含 URL。
	entriesAudit := filterDockerAudit(fetchDockerAuditEntries(t, env, adminCookie), "docker.settings.update")
	if len(entriesAudit) != 1 {
		t.Fatalf("docker.settings.update audit entries = %d, want 1", len(entriesAudit))
	}
	entry := entriesAudit[0]
	if entry.Target != "docker" || entry.Result != "ok" {
		t.Errorf("audit target/result = %q/%q, want docker/ok", entry.Target, entry.Result)
	}
	if entry.Detail != "registryMirrors,liveRestore" {
		t.Errorf("audit detail = %q, want registryMirrors,liveRestore", entry.Detail)
	}
	if strings.Contains(entry.Detail, "https://") {
		t.Errorf("audit detail leaked URL: %q", entry.Detail)
	}
}

// TestDockerSettingsPatchRestartFailure 验证重启失败返回 500 并恢复原文件。
func TestDockerSettingsPatchRestartFailure(t *testing.T) {
	runner := &fakeDockerDaemonRunner{
		active:     true,
		restartErr: errors.New("systemctl restart failed: secret detail"),
	}
	env, path := newDockerTestEnv(t, runner)
	adminCookie, adminCSRF := env.setupAdmin()

	initial := `{"log-driver":"local","registry-mirrors":["https://old.example.com"]}` + "\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial daemon.json: %v", err)
	}

	rec := env.request(http.MethodPatch, dockerSettingsPath, map[string]any{
		"registryMirrors": []string{"https://new.example.com"},
		"liveRestore":     true,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "DOCKER_RESTART_FAILED" {
		t.Fatalf("PATCH restart failure status = %d body=%s, want 500 DOCKER_RESTART_FAILED", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret detail") {
		t.Errorf("PATCH response leaked internal error detail: %s", rec.Body.String())
	}

	// 重启失败后 daemon.json 必须恢复为原始内容。
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read daemon.json after rollback: %v", err)
	}
	if string(after) != initial {
		t.Errorf("daemon.json after rollback = %q, want original %q", string(after), initial)
	}
	if count := runner.restartCalls(); count != 1 {
		t.Errorf("restart calls = %d, want 1", count)
	}
	// 重启失败后应尽力执行 systemctl start docker 恢复服务。
	if count := runner.startCalls(); count != 1 {
		t.Errorf("start calls = %d, want 1", count)
	}

	// 失败路径同样写审计：result=fail，detail 仅键名。
	entriesAudit := filterDockerAudit(fetchDockerAuditEntries(t, env, adminCookie), "docker.settings.update")
	if len(entriesAudit) != 1 {
		t.Fatalf("docker.settings.update audit entries = %d, want 1", len(entriesAudit))
	}
	entry := entriesAudit[0]
	if entry.Target != "docker" || entry.Result != "fail" {
		t.Errorf("audit target/result = %q/%q, want docker/fail", entry.Target, entry.Result)
	}
	if entry.Detail != "registryMirrors,liveRestore" {
		t.Errorf("audit detail = %q, want registryMirrors,liveRestore", entry.Detail)
	}
	if strings.Contains(entry.Detail, "https://") {
		t.Errorf("audit detail leaked URL: %q", entry.Detail)
	}
}

// TestDockerSettingsPatchNoChange 验证语义无变化时不写文件、不重启、不写审计。
func TestDockerSettingsPatchNoChange(t *testing.T) {
	runner := &fakeDockerDaemonRunner{active: true}
	env, path := newDockerTestEnv(t, runner)
	adminCookie, adminCSRF := env.setupAdmin()

	initial := `{"registry-mirrors":["https://mirror.example.com"],"live-restore":true}` + "\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial daemon.json: %v", err)
	}

	// 重复提交与现值相同的字段：200、不重启、不产生备份。
	rec := env.request(http.MethodPatch, dockerSettingsPath, map[string]any{
		"registryMirrors": []string{"https://mirror.example.com"},
		"liveRestore":     true,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH no-change status = %d body=%s", rec.Code, rec.Body.String())
	}
	got := decodeDockerSettingsResponse(t, rec)
	if len(got.Settings.RegistryMirrors) != 1 || got.Settings.RegistryMirrors[0] != "https://mirror.example.com" {
		t.Errorf("no-change registryMirrors = %v", got.Settings.RegistryMirrors)
	}
	if !got.Settings.LiveRestore || !got.Status.Active {
		t.Errorf("no-change liveRestore/status = %v/%v, want true/true", got.Settings.LiveRestore, got.Status.Active)
	}
	if count := runner.restartCalls(); count != 0 {
		t.Errorf("restart calls = %d, want 0", count)
	}
	if _, err := os.Stat(path + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no-change PATCH must not create .bak: stat err=%v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read daemon.json: %v", err)
	}
	if string(after) != initial {
		t.Errorf("daemon.json changed: got %q, want %q", string(after), initial)
	}

	// 空对象补丁同样视为无变化，仅只读查询 is-active。
	rec = env.request(http.MethodPatch, dockerSettingsPath, map[string]any{}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH empty status = %d body=%s", rec.Code, rec.Body.String())
	}
	if count := runner.restartCalls(); count != 0 {
		t.Errorf("restart calls after empty PATCH = %d, want 0", count)
	}
	if _, err := os.Stat(path + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("empty PATCH must not create .bak: stat err=%v", err)
	}

	// 无变化不记录修改审计。
	entriesAudit := filterDockerAudit(fetchDockerAuditEntries(t, env, adminCookie), "docker.settings.update")
	if len(entriesAudit) != 0 {
		t.Errorf("no-change PATCH wrote %d audit entries, want 0", len(entriesAudit))
	}
}
