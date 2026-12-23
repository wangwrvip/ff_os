package dockerdaemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// runnerCall 记录一次被伪造命令执行器调用的程序名与参数。
type runnerCall struct {
	// name 是执行的程序名（例如 systemctl）。
	name string
	// args 是命令行参数列表。
	args []string
}

// fakeRunner 实现 Runner 接口，用于记录命令调用并按需注入返回值或错误。
type fakeRunner struct {
	// calls 按顺序保存所有 Run 调用。
	calls []runnerCall
	// respond 决定每次 Run 的返回；为 nil 时返回空输出且无错误。
	respond func(name string, args []string) ([]byte, error)
}

// Run 记录调用参数并委托给 respond（若已设置）。
func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	// 复制参数切片，避免调用方复用底层数组导致记录被篡改。
	copied := append([]string(nil), args...)
	f.calls = append(f.calls, runnerCall{name: name, args: copied})
	if f.respond != nil {
		return f.respond(name, args)
	}
	return nil, nil
}

// restartCalls 统计针对 systemctl restart docker 的调用次数。
func (f *fakeRunner) restartCalls() int {
	count := 0
	for _, call := range f.calls {
		if call.name == "systemctl" && strings.Join(call.args, " ") == "restart docker" {
			count++
		}
	}
	return count
}

// startCalls 统计针对 systemctl start docker 的调用次数。
func (f *fakeRunner) startCalls() int {
	count := 0
	for _, call := range f.calls {
		if call.name == "systemctl" && strings.Join(call.args, " ") == "start docker" {
			count++
		}
	}
	return count
}

// commandSequence 返回按顺序格式化的命令列表（如 "systemctl restart docker"），便于断言调用顺序。
func (f *fakeRunner) commandSequence() []string {
	out := make([]string, 0, len(f.calls))
	for _, call := range f.calls {
		out = append(out, call.name+" "+strings.Join(call.args, " "))
	}
	return out
}

// systemctlResponder 返回一个模拟 systemd 的响应函数：
// is-active docker 返回给定输出，restart docker 返回给定错误，start docker 默认成功，
// 其它命令视为意外调用。
func systemctlResponder(activeOutput string, restartErr error) func(name string, args []string) ([]byte, error) {
	return systemctlResponderWithStart(activeOutput, restartErr, nil)
}

// systemctlResponderWithStart 与 systemctlResponder 类似，但可单独控制 start docker 的返回错误，
// 用于覆盖重启失败后的服务恢复成功与失败两条路径。
func systemctlResponderWithStart(activeOutput string, restartErr, startErr error) func(name string, args []string) ([]byte, error) {
	return func(name string, args []string) ([]byte, error) {
		command := name + " " + strings.Join(args, " ")
		switch command {
		case "systemctl is-active docker":
			return []byte(activeOutput), nil
		case "systemctl restart docker":
			if restartErr != nil {
				return nil, restartErr
			}
			return nil, nil
		case "systemctl start docker":
			if startErr != nil {
				return nil, startErr
			}
			return nil, nil
		default:
			return nil, errors.New("unexpected command: " + command)
		}
	}
}

// writeTestFile 将内容写入指定路径，失败则终止测试。
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// readTestFile 读取指定路径的完整内容，失败则终止测试。
func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// readTestJSONMap 将 daemon.json 解析为原始键值映射，便于断言未知键保留与键删除。
func readTestJSONMap(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(readTestFile(t, path)), &raw); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return raw
}

// TestGetMissingFileDefaults 验证 daemon.json 缺失时返回默认空配置，
// 且 status.Active 依据 systemctl is-active docker 的输出计算。
func TestGetMissingFileDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")

	t.Run("active", func(t *testing.T) {
		runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
		store := New(path, runner)

		settings, status, err := store.Get(context.Background())
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		// 缺失文件按空配置处理：空切片（JSON 序列化为 []）、空字符串、false。
		if settings.RegistryMirrors == nil || len(settings.RegistryMirrors) != 0 {
			t.Errorf("RegistryMirrors = %#v, want non-nil empty slice", settings.RegistryMirrors)
		}
		if settings.Proxies != (Proxies{}) {
			t.Errorf("Proxies = %+v, want zero value", settings.Proxies)
		}
		if settings.DataRoot != "" || settings.LiveRestore {
			t.Errorf("settings = %+v, want zero value fields", settings)
		}
		encoded, err := json.Marshal(settings)
		if err != nil {
			t.Fatalf("marshal settings: %v", err)
		}
		if !strings.Contains(string(encoded), `"registryMirrors":[]`) {
			t.Errorf("encoded settings = %s, want registryMirrors as []", encoded)
		}
		if !status.Active {
			t.Errorf("status.Active = false, want true")
		}
		if len(runner.calls) != 1 {
			t.Fatalf("runner calls = %+v, want only is-active", runner.calls)
		}
		if got := runner.calls[0].name + " " + strings.Join(runner.calls[0].args, " "); got != "systemctl is-active docker" {
			t.Errorf("runner call = %q, want systemctl is-active docker", got)
		}
	})

	t.Run("inactive output", func(t *testing.T) {
		runner := &fakeRunner{respond: systemctlResponder("inactive\n", nil)}
		store := New(path, runner)
		_, status, err := store.Get(context.Background())
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if status.Active {
			t.Errorf("status.Active = true, want false for inactive")
		}
	})

	t.Run("command failure", func(t *testing.T) {
		runner := &fakeRunner{respond: func(string, []string) ([]byte, error) {
			return []byte("inactive\n"), errors.New("exit status 3")
		}}
		store := New(path, runner)
		_, status, err := store.Get(context.Background())
		if err != nil {
			t.Fatalf("Get should not fail on status command error: %v", err)
		}
		if status.Active {
			t.Errorf("status.Active = true, want false when is-active fails")
		}
	})
}

// TestGetInvalidJSONReturnsReadFailed 验证非法 JSON 与错误类型白名单字段都映射为 ErrReadFailed。
func TestGetInvalidJSONReturnsReadFailed(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"malformed", "{bad"},
		{"non-object", `["x"]`},
		{"mirrors wrong type", `{"registry-mirrors":"not-array"}`},
		{"proxies wrong type", `{"proxies":"not-object"}`},
		{"data-root wrong type", `{"data-root":123}`},
		{"live-restore wrong type", `{"live-restore":"yes"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "daemon.json")
			writeTestFile(t, path, tc.content)
			runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
			store := New(path, runner)

			_, _, err := store.Get(context.Background())
			if !errors.Is(err, ErrReadFailed) {
				t.Fatalf("Get err = %v, want ErrReadFailed", err)
			}
		})
	}
}

// TestPatchUpdatesWhitelistAndPreservesUnknown 验证 Patch 更新白名单键、保留未知键、
// 生成 .bak 备份、调用重启并返回 changed=true 与新状态。
func TestPatchUpdatesWhitelistAndPreservesUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	original := `{"log-driver":"json-file","registry-mirrors":["old"]}`
	writeTestFile(t, path, original)
	runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
	store := New(path, runner)

	mirrors := []string{"https://mirror.example.com"}
	liveRestore := false
	settings, status, changed, err := store.Patch(context.Background(), Patch{
		RegistryMirrors: &mirrors,
		LiveRestore:     &liveRestore,
	})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !changed {
		t.Errorf("changed = false, want true")
	}
	if !reflect.DeepEqual(settings.RegistryMirrors, mirrors) {
		t.Errorf("settings.RegistryMirrors = %#v, want %#v", settings.RegistryMirrors, mirrors)
	}
	if settings.LiveRestore {
		t.Errorf("settings.LiveRestore = true, want false")
	}
	if !status.Active {
		t.Errorf("status.Active = false, want true")
	}

	raw := readTestJSONMap(t, path)
	var driver string
	if err := json.Unmarshal(raw["log-driver"], &driver); err != nil || driver != "json-file" {
		t.Errorf("log-driver = %q (err=%v), want preserved json-file", driver, err)
	}
	var gotMirrors []string
	if err := json.Unmarshal(raw["registry-mirrors"], &gotMirrors); err != nil {
		t.Fatalf("unmarshal registry-mirrors: %v", err)
	}
	if !reflect.DeepEqual(gotMirrors, mirrors) {
		t.Errorf("registry-mirrors = %#v, want %#v", gotMirrors, mirrors)
	}
	liveRaw, ok := raw["live-restore"]
	if !ok {
		t.Fatalf("live-restore key missing from %s", readTestFile(t, path))
	}
	var gotLiveRestore bool
	if err := json.Unmarshal(liveRaw, &gotLiveRestore); err != nil {
		t.Fatalf("unmarshal live-restore: %v", err)
	}
	if gotLiveRestore {
		t.Errorf("live-restore = true, want false")
	}

	if bak := readTestFile(t, path+".bak"); bak != original {
		t.Errorf(".bak = %q, want original %q", bak, original)
	}
	if runner.restartCalls() != 1 {
		t.Errorf("restart calls = %d, want 1 (calls=%+v)", runner.restartCalls(), runner.calls)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Errorf("file perm = %o, want 0644", perm)
	}
}

// TestPatchEmptyDeletesKeys 验证空镜像源与三项全空代理会从 daemon.json 删除对应键，
// 并保留其它白名单键与未知键。
func TestPatchEmptyDeletesKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	original := `{"log-driver":"json-file","registry-mirrors":["https://old.example.com"],"proxies":{"http-proxy":"http://proxy:8080","https-proxy":"https://proxy:8443","no-proxy":"localhost"},"data-root":"/var/lib/docker","live-restore":true}`
	writeTestFile(t, path, original)
	runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
	store := New(path, runner)

	emptyMirrors := []string{}
	emptyProxies := Proxies{}
	settings, _, changed, err := store.Patch(context.Background(), Patch{
		RegistryMirrors: &emptyMirrors,
		Proxies:         &emptyProxies,
	})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !changed {
		t.Errorf("changed = false, want true")
	}
	if len(settings.RegistryMirrors) != 0 || settings.Proxies != (Proxies{}) {
		t.Errorf("settings = %+v, want empty mirrors/proxies", settings)
	}
	if settings.DataRoot != "/var/lib/docker" || !settings.LiveRestore {
		t.Errorf("untouched fields changed: %+v", settings)
	}

	raw := readTestJSONMap(t, path)
	if _, ok := raw["registry-mirrors"]; ok {
		t.Errorf("registry-mirrors should be deleted")
	}
	if _, ok := raw["proxies"]; ok {
		t.Errorf("proxies should be deleted")
	}
	if _, ok := raw["log-driver"]; !ok {
		t.Errorf("log-driver should be preserved")
	}
	if string(raw["data-root"]) != `"/var/lib/docker"` {
		t.Errorf("data-root = %s, want preserved", raw["data-root"])
	}
	if string(raw["live-restore"]) != "true" {
		t.Errorf("live-restore = %s, want preserved true", raw["live-restore"])
	}
	if runner.restartCalls() != 1 {
		t.Errorf("restart calls = %d, want 1", runner.restartCalls())
	}
}

// TestPatchDuplicateProxiesReplaced 验证 proxies 整体替换：只传 http-proxy 时
// 文件中 proxies 仅包含 http-proxy，旧 https-proxy/no-proxy 被移除。
func TestPatchDuplicateProxiesReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	original := `{"proxies":{"http-proxy":"http://old:8080","https-proxy":"https://old:8443","no-proxy":"localhost"}}`
	writeTestFile(t, path, original)
	runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
	store := New(path, runner)

	proxies := Proxies{HTTPProxy: "http://new:8080"}
	settings, _, changed, err := store.Patch(context.Background(), Patch{Proxies: &proxies})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !changed {
		t.Errorf("changed = false, want true")
	}
	if settings.Proxies != proxies {
		t.Errorf("settings.Proxies = %+v, want %+v", settings.Proxies, proxies)
	}

	raw := readTestJSONMap(t, path)
	var gotProxies map[string]string
	if err := json.Unmarshal(raw["proxies"], &gotProxies); err != nil {
		t.Fatalf("unmarshal proxies: %v", err)
	}
	wantProxies := map[string]string{"http-proxy": "http://new:8080"}
	if !reflect.DeepEqual(gotProxies, wantProxies) {
		t.Errorf("proxies = %#v, want %#v", gotProxies, wantProxies)
	}
}

// TestPatchNoChangeSkipsRestart 验证提交与现值语义相同的配置时不写文件、不备份、不重启 docker，
// 但仍只读查询 is-active 以返回真实状态。
func TestPatchNoChangeSkipsRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	original := `{"log-driver":"json-file","registry-mirrors":["https://mirror.example.com"],"live-restore":true}`
	writeTestFile(t, path, original)
	runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
	store := New(path, runner)

	mirrors := []string{"https://mirror.example.com"}
	liveRestore := true
	settings, status, changed, err := store.Patch(context.Background(), Patch{
		RegistryMirrors: &mirrors,
		LiveRestore:     &liveRestore,
	})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if changed {
		t.Errorf("changed = true, want false")
	}
	if !status.Active {
		t.Errorf("status.Active = false, want true from is-active responder")
	}
	if !reflect.DeepEqual(settings.RegistryMirrors, mirrors) || !settings.LiveRestore {
		t.Errorf("settings = %+v, want current values", settings)
	}
	if runner.restartCalls() != 0 {
		t.Errorf("restart calls = %d, want 0 (calls=%+v)", runner.restartCalls(), runner.calls)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("runner calls = %+v, want only is-active", runner.calls)
	}
	if got := runner.calls[0].name + " " + strings.Join(runner.calls[0].args, " "); got != "systemctl is-active docker" {
		t.Errorf("runner call = %q, want systemctl is-active docker", got)
	}
	if got := readTestFile(t, path); got != original {
		t.Errorf("file content = %q, want unchanged %q", got, original)
	}
	if _, err := os.Stat(path + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".bak should not be created on no-change, stat err = %v", err)
	}
}

// TestPatchValidation 验证非法镜像源、代理 URL、no-proxy 字符与 dataRoot 都返回 ErrInvalid，
// 且不修改文件、不调用 runner。
func TestPatchValidation(t *testing.T) {
	mirrorPatch := func(m []string) Patch { return Patch{RegistryMirrors: &m} }
	dataRootPatch := func(v string) Patch { return Patch{DataRoot: &v} }
	proxyPatch := func(p Proxies) Patch { return Patch{Proxies: &p} }

	tooManyMirrors := make([]string, 33)
	for i := range tooManyMirrors {
		tooManyMirrors[i] = "https://mirror.example.com"
	}

	tests := []struct {
		name  string
		patch Patch
	}{
		{"mirror ftp scheme", mirrorPatch([]string{"ftp://mirror.example.com"})},
		{"mirror missing scheme", mirrorPatch([]string{"mirror.example.com"})},
		{"mirror missing host", mirrorPatch([]string{"https://"})},
		{"mirror whitespace", mirrorPatch([]string{"https://mirror.example.com/a b"})},
		{"mirror control char", mirrorPatch([]string{"https://mirror.example.com/\n"})},
		{"mirror too many", mirrorPatch(tooManyMirrors)},
		{"dataRoot relative", dataRootPatch("var/lib/docker")},
		{"dataRoot contains dotdot", dataRootPatch("/var/lib/../docker")},
		{"dataRoot leading dotdot", dataRootPatch("../docker")},
		{"dataRoot empty", dataRootPatch("")},
		{"dataRoot control char", dataRootPatch("/var/lib/docker\n")},
		{"dataRoot tab", dataRootPatch("/var/lib/docker\tdata")},
		{"proxy ftp scheme", proxyPatch(Proxies{HTTPProxy: "ftp://proxy:8080"})},
		{"proxy missing host", proxyPatch(Proxies{HTTPSProxy: "https://"})},
		{"proxy socks4 scheme", proxyPatch(Proxies{HTTPProxy: "socks4://proxy:1080"})},
		{"no-proxy whitespace", proxyPatch(Proxies{NoProxy: "localhost proxy"})},
		{"no-proxy control char", proxyPatch(Proxies{NoProxy: "localhost\n"})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "daemon.json")
			original := `{"log-driver":"json-file"}`
			writeTestFile(t, path, original)
			runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
			store := New(path, runner)

			_, _, _, err := store.Patch(context.Background(), tc.patch)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("Patch err = %v, want ErrInvalid", err)
			}
			if got := readTestFile(t, path); got != original {
				t.Errorf("file content = %q, want unchanged %q", got, original)
			}
			if len(runner.calls) != 0 {
				t.Errorf("runner calls = %+v, want none", runner.calls)
			}
		})
	}
}

// TestPatchInvalidExistingJSONReturnsReadFailed 验证现有 daemon.json 非法时 Patch 返回 ErrReadFailed。
func TestPatchInvalidExistingJSONReturnsReadFailed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	writeTestFile(t, path, "{bad")
	runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
	store := New(path, runner)

	liveRestore := true
	_, _, _, err := store.Patch(context.Background(), Patch{LiveRestore: &liveRestore})
	if !errors.Is(err, ErrReadFailed) {
		t.Fatalf("Patch err = %v, want ErrReadFailed", err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("runner calls = %+v, want none", runner.calls)
	}
}

// TestPatchRestartFailureRollsBack 验证已有文件时重启失败会恢复旧内容、
// 随后尽力执行 systemctl start docker 恢复服务，并返回 ErrRestartFailed。
func TestPatchRestartFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	original := `{"log-driver":"json-file","registry-mirrors":["old"]}`
	writeTestFile(t, path, original)
	runner := &fakeRunner{respond: systemctlResponder("active\n", errors.New("restart boom"))}
	store := New(path, runner)

	mirrors := []string{"https://mirror.example.com"}
	_, _, changed, err := store.Patch(context.Background(), Patch{RegistryMirrors: &mirrors})
	if !errors.Is(err, ErrRestartFailed) {
		t.Fatalf("Patch err = %v, want ErrRestartFailed", err)
	}
	if changed {
		t.Errorf("changed = true, want false on failure")
	}
	if got := readTestFile(t, path); got != original {
		t.Errorf("file content after rollback = %q, want original %q", got, original)
	}
	if runner.restartCalls() != 1 || runner.startCalls() != 1 {
		t.Errorf("restart/start calls = %d/%d, want 1/1 (calls=%v)", runner.restartCalls(), runner.startCalls(), runner.commandSequence())
	}
	wantSeq := []string{"systemctl restart docker", "systemctl start docker"}
	if got := runner.commandSequence(); !reflect.DeepEqual(got, wantSeq) {
		t.Errorf("command sequence = %v, want %v", got, wantSeq)
	}
	if !strings.Contains(err.Error(), "已恢复旧配置并已启动 docker") || !strings.Contains(err.Error(), "restart boom") {
		t.Errorf("error message = %q, want both restart failure and recovery-success text", err.Error())
	}
}

// TestPatchRestartFailureStartFails 验证重启失败后文件回滚成功但 systemctl start docker 也失败时，
// 错误信息同时包含重启错误与启动错误，且文件仍保持旧内容。
func TestPatchRestartFailureStartFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	original := `{"log-driver":"json-file","registry-mirrors":["old"]}`
	writeTestFile(t, path, original)
	runner := &fakeRunner{respond: systemctlResponderWithStart(
		"active\n",
		errors.New("restart boom"),
		errors.New("start boom"),
	)}
	store := New(path, runner)

	mirrors := []string{"https://mirror.example.com"}
	_, _, changed, err := store.Patch(context.Background(), Patch{RegistryMirrors: &mirrors})
	if !errors.Is(err, ErrRestartFailed) {
		t.Fatalf("Patch err = %v, want ErrRestartFailed", err)
	}
	if changed {
		t.Errorf("changed = true, want false on failure")
	}
	if got := readTestFile(t, path); got != original {
		t.Errorf("file content after rollback = %q, want original %q", got, original)
	}
	wantSeq := []string{"systemctl restart docker", "systemctl start docker"}
	if got := runner.commandSequence(); !reflect.DeepEqual(got, wantSeq) {
		t.Errorf("command sequence = %v, want %v", got, wantSeq)
	}
	msg := err.Error()
	for _, want := range []string{"restart boom", "start boom", "已恢复旧配置", "重新启动 docker 失败"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error message = %q, want substring %q", msg, want)
		}
	}
}

// TestPatchRestartFailureAfterEmptyConfig 验证原文件不存在时 Patch 重启失败会删除新建文件，
// 并仍尝试 systemctl start docker 恢复服务。
func TestPatchRestartFailureAfterEmptyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.json")
	runner := &fakeRunner{respond: systemctlResponder("active\n", errors.New("restart boom"))}
	store := New(path, runner)

	mirrors := []string{"https://mirror.example.com"}
	_, _, changed, err := store.Patch(context.Background(), Patch{RegistryMirrors: &mirrors})
	if !errors.Is(err, ErrRestartFailed) {
		t.Fatalf("Patch err = %v, want ErrRestartFailed", err)
	}
	if changed {
		t.Errorf("changed = true, want false on failure")
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("daemon.json should be removed after rollback, stat err = %v", statErr)
	}
	wantSeq := []string{"systemctl restart docker", "systemctl start docker"}
	if got := runner.commandSequence(); !reflect.DeepEqual(got, wantSeq) {
		t.Errorf("command sequence = %v, want %v", got, wantSeq)
	}
}

// TestPatchConcurrentNoLostUpdate 验证并发 Patch 不会因读-改-写竞争丢失更新：
// 同时提交 registryMirrors 与 liveRestore 两个不同字段后，最终文件应同时包含两者。
func TestPatchConcurrentNoLostUpdate(t *testing.T) {
	for round := 0; round < 10; round++ {
		path := filepath.Join(t.TempDir(), "daemon.json")
		writeTestFile(t, path, `{}`)
		runner := &fakeRunner{respond: systemctlResponder("active\n", nil)}
		store := New(path, runner)

		mirrors := []string{"https://mirror.example.com"}
		liveRestore := true
		patches := []Patch{
			{RegistryMirrors: &mirrors},
			{LiveRestore: &liveRestore},
		}
		var wg sync.WaitGroup
		errCh := make(chan error, len(patches))
		for _, p := range patches {
			wg.Add(1)
			go func(patch Patch) {
				defer wg.Done()
				_, _, _, err := store.Patch(context.Background(), patch)
				errCh <- err
			}(p)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("round %d concurrent Patch: %v", round, err)
			}
		}

		final := readTestJSONMap(t, path)
		if _, ok := final["registry-mirrors"]; !ok {
			t.Fatalf("round %d lost registry-mirrors: %v", round, final)
		}
		if _, ok := final["live-restore"]; !ok {
			t.Fatalf("round %d lost live-restore: %v", round, final)
		}
		// 两次变更都应串行执行 restart（防止 .bak 与重启交错）。
		if runner.restartCalls() != 2 {
			t.Fatalf("round %d restart calls = %d, want 2", round, runner.restartCalls())
		}
	}
}
