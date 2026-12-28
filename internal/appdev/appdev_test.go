package appdev

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ffos/internal/apps"
)

// TestMain 在子进程模式下充当测试用应用服务（避免测试期间额外编译二进制）：
// 复制当前测试二进制为 app/bin/server 后，NewDev 以专用环境变量启动它，
// 这里拦截并监听 FFOS_APP_SOCKET/FFOS_APP_PORT，提供 /api/hello 与 /ws 回显。
func TestMain(m *testing.M) {
	if os.Getenv("APPSDK_HELPER_SERVER") == "1" {
		runHelperServer()
		return
	}
	os.Exit(m.Run())
}

// runHelperServer 运行测试用应用上游服务。
func runHelperServer() {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path":   r.URL.Path,
			"query":  r.URL.RawQuery,
			"user":   r.Header.Get("X-Ffos-User"),
			"role":   r.Header.Get("X-Ffos-Role"),
			"appId":  r.Header.Get("X-Ffos-App-Id"),
			"prefix": r.Header.Get("X-Forwarded-Prefix"),
			"cookie": r.Header.Get("Cookie"),
			"fake":   r.Header.Get("X-Ffos-Fake"),
		})
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(mt, append([]byte("echo:"), data...)); err != nil {
				return
			}
		}
	})
	var (
		ln  net.Listener
		err error
	)
	if sock := os.Getenv("FFOS_APP_SOCKET"); sock != "" {
		_ = os.MkdirAll(filepath.Dir(sock), 0o755)
		_ = os.Remove(sock)
		ln, err = net.Listen("unix", sock)
	} else {
		addr := "127.0.0.1:" + os.Getenv("FFOS_APP_PORT")
		ln, err = net.Listen("tcp", addr)
	}
	if err != nil {
		os.Exit(2)
	}
	_ = http.Serve(ln, mux)
	os.Exit(0)
}

// writeAppFiles 在 dir 写入 manifest 与若干文件（自动创建父目录）。
func writeAppFiles(t *testing.T, dir, manifest string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "bin/") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
}

const testStaticManifest = `{"schemaVersion":1,"id":"com.example.static","name":"Static","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"trust":"trusted"}`

const testServiceManifest = `{"schemaVersion":1,"id":"com.example.service","name":"Service","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/server"],"upstream":{"kind":"unix"}},"trust":"trusted"}`

// testRootServiceManifest 是携带 root 权限的 schemaVersion 2 合法服务应用 manifest。
const testRootServiceManifest = `{"schemaVersion":2,"id":"com.example.root","name":"Root","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/server"],"upstream":{"kind":"unix"}},"permissions":["root"],"trust":"trusted"}`

// TestValidateDir 覆盖合法/非法应用目录的离线校验。
func TestValidateDir(t *testing.T) {
	base := t.TempDir()
	// 合法静态应用。
	staticDir := filepath.Join(base, "static")
	writeAppFiles(t, staticDir, testStaticManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>",
	})
	if res := ValidateDir(staticDir); len(res.Errors) != 0 {
		t.Fatalf("valid static errors = %v", res.Errors)
	}
	// 合法服务应用。
	serviceDir := filepath.Join(base, "service")
	writeAppFiles(t, serviceDir, testServiceManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/server": "#!/bin/sh\n",
	})
	if res := ValidateDir(serviceDir); len(res.Errors) != 0 {
		t.Fatalf("valid service errors = %v", res.Errors)
	}
	// 合法 root 权限服务应用。
	rootDir := filepath.Join(base, "root")
	writeAppFiles(t, rootDir, testRootServiceManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/server": "#!/bin/sh\n",
	})
	if res := ValidateDir(rootDir); len(res.Errors) != 0 {
		t.Fatalf("valid root service errors = %v", res.Errors)
	}
	// root 权限但缺少 service 的静态应用必须在校验阶段被拒绝。
	rootStatic := strings.Replace(testRootServiceManifest, `,"service":{"command":["bin/server"],"upstream":{"kind":"unix"}}`, ``, 1)
	rootStaticDir := filepath.Join(base, "root-static")
	writeAppFiles(t, rootStaticDir, rootStatic, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "x",
	})
	if res := ValidateDir(rootStaticDir); len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, "; "), "service") {
		t.Fatalf("root static errors = %v, want permission service requirement", res.Errors)
	}

	cases := []struct {
		name     string
		manifest string
		files    map[string]string
		wantSub  string
	}{
		{
			name:     "schema version",
			manifest: strings.Replace(testStaticManifest, `"schemaVersion":1`, `"schemaVersion":3`, 1),
			files:    map[string]string{"icon.svg": "<svg/>", "ui/index.html": "x"},
			wantSub:  "schemaVersion",
		},
		{
			name:     "missing icon file",
			manifest: testStaticManifest,
			files:    map[string]string{"ui/index.html": "x"},
			wantSub:  "icon",
		},
		{
			name:     "static missing ui/index.html",
			manifest: testStaticManifest,
			files:    map[string]string{"icon.svg": "<svg/>"},
			wantSub:  "ui/index.html",
		},
		{
			name:     "service missing binary",
			manifest: testServiceManifest,
			files:    map[string]string{"icon.svg": "<svg/>"},
			wantSub:  "service.command",
		},
		{
			name:     "service binary not executable",
			manifest: testServiceManifest,
			files:    map[string]string{"icon.svg": "<svg/>", "bin/server": "x"},
			wantSub:  "executable",
		},
		{
			name:     "unknown manifest field",
			manifest: strings.Replace(testStaticManifest, `"trust":"trusted"`, `"trust":"trusted","extra":1`, 1),
			files:    map[string]string{"icon.svg": "<svg/>", "ui/index.html": "x"},
			wantSub:  "manifest",
		},
	}
	for i, tc := range cases {
		dir := filepath.Join(base, "bad", string(rune('a'+i)))
		writeAppFiles(t, dir, tc.manifest, tc.files)
		if tc.name == "service binary not executable" {
			if err := os.Chmod(filepath.Join(dir, "bin", "server"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		res := ValidateDir(dir)
		if len(res.Errors) == 0 {
			t.Errorf("%s: expected validation error", tc.name)
			continue
		}
		joined := strings.Join(res.Errors, "; ")
		if !strings.Contains(joined, tc.wantSub) {
			t.Errorf("%s: errors = %q, want contains %q", tc.name, joined, tc.wantSub)
		}
	}
}

// TestInitProject 验证 service/static 工程初始化、拒绝非空目录与生成结果可校验。
func TestInitProject(t *testing.T) {
	base := t.TempDir()
	serviceDir := filepath.Join(base, "svc")
	if err := InitProject(InitOptions{Dir: serviceDir, ID: "com.example.myapp", Name: "My App", Kind: "service"}); err != nil {
		t.Fatalf("InitProject service: %v", err)
	}
	for _, rel := range []string{"go.mod", "manifest.json", "icon.svg", "ui/index.html", "ui/app.js", "server/main.go", "Makefile", "scripts/pack-app.sh", "README.md"} {
		if _, err := os.Stat(filepath.Join(serviceDir, rel)); err != nil {
			t.Errorf("service template missing %s: %v", rel, err)
		}
	}
	if res := ValidateDir(serviceDir); len(res.Errors) != 0 {
		t.Errorf("service generated invalid: %v", res.Errors)
	}
	// 生成的前端脚本必须注入 manifest id 且 Host Bridge 使用顶层字段（非 payload 包装）。
	appJS, err := os.ReadFile(filepath.Join(serviceDir, "ui", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(appJS), "var APP_ID = 'com.example.myapp';") || strings.Contains(string(appJS), "__APP_ID__") {
		t.Errorf("generated app.js missing manifest app id")
	}
	if strings.Contains(string(appJS), "payload:") || !strings.Contains(string(appJS), "ffos:window.setTitle") {
		t.Errorf("generated app.js Host Bridge fields must be top-level")
	}
	if err := InitProject(InitOptions{Dir: serviceDir, ID: "com.example.myapp", Name: "My App", Kind: "service"}); err == nil {
		t.Error("expected error for non-empty dir")
	}

	staticDir := filepath.Join(base, "static")
	if err := InitProject(InitOptions{Dir: staticDir, ID: "com.example.static", Name: "Static", Kind: "static"}); err != nil {
		t.Fatalf("InitProject static: %v", err)
	}
	if _, err := os.Stat(filepath.Join(staticDir, "server/main.go")); !os.IsNotExist(err) {
		t.Error("static template should not have server/main.go")
	}
	if res := ValidateDir(staticDir); len(res.Errors) != 0 {
		t.Errorf("static generated invalid: %v", res.Errors)
	}
}

// TestPack 验证运行时白名单打包、开发目录不入包与 ffos ExtractPackage 兼容性。
func TestPack(t *testing.T) {
	dir := t.TempDir()
	writeAppFiles(t, dir, testServiceManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/server": "#!/bin/sh\n",
		".git/config": "x", "node_modules/pkg/a.js": "x", "dist/old.js": "x", "old.opkg": "x",
		// 以下源码、文档、工具与脚本不属于运行时白名单，不应进入 .opkg。
		"server/main.go": "package main\n", "docs/README.md": "# doc\n",
		"scripts/build.sh": "#!/bin/sh\n", "tools/x.py": "print(1)\n",
		"Makefile": "all:\n", "go.mod": "module example.com/app\n",
		"README.md": "# app\n", "CLAUDE.md": "# claude\n", "fnos.host": "secret\n",
		"ui/app_test.mjs": "// test\n", "ui/node_modules/a.js": "x", "ui/assets/extra.js": "console.log(1)\n",
	})
	out := filepath.Join(t.TempDir(), "out.opkg")
	if err := Pack(dir, out); err != nil {
		t.Fatalf("Pack: %v", err)
	}
	names := listAppTarGzNames(t, out)
	for _, want := range []string{"manifest.json", "icon.svg", "ui/index.html", "ui/assets/extra.js", "bin/server"} {
		if !names[want] {
			t.Errorf("packed names missing %q: %v", want, names)
		}
	}
	for name := range names {
		if strings.HasPrefix(name, ".git/") || strings.HasPrefix(name, "node_modules/") ||
			strings.HasPrefix(name, "dist/") || strings.HasSuffix(name, ".opkg") {
			t.Errorf("packed name should be excluded: %q", name)
		}
		// 白名单之外的顶层源码/文档/工具/构建文件与本地凭据不得入包。
		switch {
		case strings.HasPrefix(name, "server/"), strings.HasPrefix(name, "docs/"),
			strings.HasPrefix(name, "scripts/"), strings.HasPrefix(name, "tools/"),
			name == "Makefile", name == "go.mod", name == "README.md",
			name == "CLAUDE.md", name == "fnos.host",
			strings.HasPrefix(name, "ui/app_test.mjs"), strings.HasPrefix(name, "ui/node_modules/"):
			t.Errorf("packed name is outside runtime whitelist: %q", name)
		}
	}
	// 打包产物应可被 ffos ExtractPackage 安全解压并解析。
	pf, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	extracted, err := apps.ExtractPackage(pf, apps.MaxPackageBytes, filepath.Join(t.TempDir(), "extract"))
	if err != nil {
		t.Fatalf("ExtractPackage: %v", err)
	}
	if extracted.ID != "com.example.service" {
		t.Fatalf("extracted id = %q", extracted.ID)
	}

	// 输出路径位于应用目录内时不得把输出文件或写入中的临时包自身打包进去。
	inAppOut := filepath.Join(dir, "out.opkg")
	if err := Pack(dir, inAppOut); err != nil {
		t.Fatalf("Pack inside app dir: %v", err)
	}
	inAppNames := listAppTarGzNames(t, inAppOut)
	if inAppNames["out.opkg"] {
		t.Fatalf("output opkg should not be packed: %v", inAppNames)
	}
	for name := range inAppNames {
		if strings.HasPrefix(name, ".ffos-pack-") {
			t.Fatalf("temp package file should not be packed: %q", name)
		}
	}
}

// listAppTarGzNames 读取 tar.gz 文件成员名称集合（供打包测试使用）。
func listAppTarGzNames(t *testing.T, p string) map[string]bool {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names[hdr.Name] = true
	}
	return names
}

// TestDevStatic 验证静态应用本地代理的子路径托管、SPA 回退与符号链接拒绝。
func TestDevStatic(t *testing.T) {
	dir := t.TempDir()
	writeAppFiles(t, dir, testStaticManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>static</h1>", "ui/assets/app.js": "console.log(1)",
	})
	dev, err := NewDev(context.Background(), DevOptions{AppDir: dir, UserID: 1, Username: "dev", Role: "admin"})
	if err != nil {
		t.Fatalf("NewDev: %v", err)
	}
	defer dev.Close()
	ts := httptest.NewServer(dev.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/apps/com.example.static/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET index status=%v err=%v", resp, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "static") {
		t.Errorf("index body = %q", body)
	}
	resp, err = http.Get(ts.URL + "/apps/com.example.static/assets/app.js")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET asset status=%v err=%v", resp, err)
	}
	resp.Body.Close()
	// 无扩展名路径 SPA 回退到 index.html。
	resp, err = http.Get(ts.URL + "/apps/com.example.static/some/route")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("SPA fallback status=%v err=%v", resp, err)
	}
	resp.Body.Close()
	// 符号链接逃出 ui/ 的请求必须被拒绝（不返回外部文件内容）。
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "ui", "leak.txt")); err != nil {
		t.Fatal(err)
	}
	resp, err = http.Get(ts.URL + "/apps/com.example.static/leak.txt")
	if err != nil {
		t.Fatal(err)
	}
	leakBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 404 || strings.Contains(string(leakBody), "TOP-SECRET") {
		t.Fatalf("symlink escape status=%d body=%q", resp.StatusCode, leakBody)
	}
	// 带 .. 段的原始请求路径必须被拒绝。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/apps/com.example.static/../secret.txt", nil)
	req.URL.Path = "/apps/com.example.static/../secret.txt"
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("dotdot status=%d, want 404", resp.StatusCode)
	}
}

// TestDevServiceProxy 验证服务应用代理：启动上游、路径重写、头清洗/注入、query、WebSocket 与清理。
func TestDevServiceProxy(t *testing.T) {
	dir := t.TempDir()
	writeAppFiles(t, dir, testServiceManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>",
	})
	// 复制测试二进制为 bin/server，子进程 TestMain 将作为上游服务运行。
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin", "server")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPSDK_HELPER_SERVER", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dev, err := NewDev(ctx, DevOptions{AppDir: dir, UserID: 7, Username: "alice", Role: "user"})
	if err != nil {
		t.Fatalf("NewDev service: %v", err)
	}
	defer dev.Close()
	ts := httptest.NewServer(dev.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/apps/com.example.service/api/hello?x=1", nil)
	req.Header.Set("X-Ffos-User", "evil")
	req.Header.Set("X-Ffos-Fake", "evil")
	req.Header.Set("Cookie", "ffos_session=secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("proxy status = %d", resp.StatusCode)
	}
	var got map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["path"] != "/api/hello" || got["query"] != "x=1" {
		t.Errorf("path/query = %+v", got)
	}
	if got["user"] != "alice" || got["role"] != "user" || got["appId"] != "com.example.service" || got["prefix"] != "/apps/com.example.service" {
		t.Errorf("injected headers = %+v", got)
	}
	if got["cookie"] != "" || got["fake"] != "" {
		t.Errorf("client headers not cleaned: %+v", got)
	}

	// WebSocket 经本地代理升级并回显。
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/apps/com.example.service/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil || string(msg) != "echo:ping" {
		t.Fatalf("ws echo = %q err=%v", msg, err)
	}
	conn.Close()

	// 关闭开发实例后上游应不可用，代理返回 502 JSON 错误信封，且运行 socket 被清理。
	if err := dev.Close(); err != nil {
		t.Fatalf("dev.Close: %v", err)
	}
	resp2, err := http.Get(ts.URL + "/apps/com.example.service/api/hello")
	if err != nil {
		t.Fatalf("proxy request after close: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 502 {
		t.Fatalf("status after upstream stop = %d, want 502", resp2.StatusCode)
	}
	var errEnv struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&errEnv); err != nil {
		t.Fatal(err)
	}
	if errEnv.Error.Code != "GATEWAY_UPSTREAM" {
		t.Fatalf("error code = %q", errEnv.Error.Code)
	}
	sock := filepath.Join(dir, ".ffos-dev", "run", "app.sock")
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket should be cleaned up, stat err=%v", err)
	}
}

// TestAppTemplateStandaloneBuild 在仓库外复制 app-template，验证 make test/build/pack
// 与打包产物可被 ffos ExtractPackage 解压；同时检查模板不引用 ffos 内部包。
func TestAppTemplateStandaloneBuild(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", "app-template"))
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "standalone-app")
	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copy template: %v", err)
	}
	runMake := func(target string) {
		t.Helper()
		cmd := exec.Command("make", target)
		cmd.Dir = dst
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("make %s: %v\n%s", target, err, out)
		}
	}
	runMake("test")
	runMake("build")
	runMake("pack")
	// 模板源码不得 import ffos/internal。
	err = filepath.WalkDir(dst, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(p, ".go") {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), "ffos/internal") {
				t.Errorf("%s imports ffos/internal", p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	opkg := filepath.Join(dst, "dist", "com.example.app.opkg")
	f, err := os.Open(opkg)
	if err != nil {
		t.Fatalf("open packed template: %v", err)
	}
	defer f.Close()
	m, err := apps.ExtractPackage(f, apps.MaxPackageBytes, filepath.Join(t.TempDir(), "extract"))
	if err != nil {
		t.Fatalf("ExtractPackage template: %v", err)
	}
	if m.ID != "com.example.app" || m.Service == nil {
		t.Fatalf("template manifest = %+v", m)
	}
}

// copyTree 递归复制目录并保留文件权限位。
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

// TestTemplateDirValid 验证仓库内 app-template 可被校验且不引用 ffos 内部包。
func TestTemplateDirValid(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "..", "app-template"))
	if err != nil {
		t.Fatal(err)
	}
	res := ValidateDir(dir)
	if len(res.Errors) != 0 {
		t.Fatalf("app-template invalid: %v", res.Errors)
	}
	tplJS, err := os.ReadFile(filepath.Join(dir, "ui", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tplJS), "var APP_ID = 'com.example.app';") || strings.Contains(string(tplJS), "__APP_ID__") {
		t.Errorf("app-template ui/app.js app id mismatch")
	}
	if strings.Contains(string(tplJS), "payload:") {
		t.Errorf("app-template ui/app.js must not wrap Host Bridge fields in payload")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "server"))
	if err != nil {
		t.Fatalf("read template server: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".go") {
			data, _ := os.ReadFile(filepath.Join(dir, "server", entry.Name()))
			if strings.Contains(string(data), "ffos/internal") {
				t.Errorf("template must not import ffos/internal: %s", entry.Name())
			}
		}
	}
}

// signedTestKeyJSON 使用临时 Ed25519 密钥为 manifest 生成 app-key.json 内容。
func signedTestKeyJSON(t *testing.T, manifestJSON string) []byte {
	t.Helper()
	priv, _, err := apps.GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := apps.ParseManifest([]byte(manifestJSON))
	if err != nil {
		t.Fatal(err)
	}
	key, err := apps.SignAppKey(priv, manifest)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestValidateDirAppKey 覆盖 app-key.json 存在时的格式/绑定校验与缺失不阻断。
func TestValidateDirAppKey(t *testing.T) {
	base := t.TempDir()
	validKey := signedTestKeyJSON(t, testStaticManifest)
	newDir := func(name string, key []byte, symlink bool) string {
		dir := filepath.Join(base, name)
		writeAppFiles(t, dir, testStaticManifest, map[string]string{"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>"})
		if symlink {
			target := filepath.Join(base, name+"-target.json")
			if err := os.WriteFile(target, key, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(dir, "app-key.json")); err != nil {
				t.Fatal(err)
			}
		} else if key != nil {
			if err := os.WriteFile(filepath.Join(dir, "app-key.json"), key, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	if res := ValidateDir(newDir("valid", validKey, false)); len(res.Errors) != 0 {
		t.Fatalf("valid app-key errors = %v", res.Errors)
	}
	// 缺失 app-key.json 不阻断离线校验（安装时由 ffos 拒绝）。
	if res := ValidateDir(newDir("missing", nil, false)); len(res.Errors) != 0 {
		t.Fatalf("missing app-key should not block validate: %v", res.Errors)
	}
	if res := ValidateDir(newDir("symlink", validKey, true)); len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, ";"), "regular file") {
		t.Fatalf("symlink app-key errors = %v", res.Errors)
	}

	manifest, err := apps.ParseManifest([]byte(testStaticManifest))
	if err != nil {
		t.Fatal(err)
	}
	priv, _, err := apps.GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	baseKey, err := apps.SignAppKey(priv, manifest)
	if err != nil {
		t.Fatal(err)
	}
	keyCases := []struct {
		name    string
		mutate  func(*apps.AppKey)
		wantSub string
	}{
		{"appId mismatch", func(k *apps.AppKey) { k.AppID = "com.example.other" }, "appId"},
		{"appName mismatch", func(k *apps.AppKey) { k.AppName = "Other" }, "appName"},
		{"unknown field", func(k *apps.AppKey) { k.Signature = "AAAA" }, "signature"},
	}
	for i, tc := range keyCases {
		k := baseKey
		tc.mutate(&k)
		data, err := json.Marshal(k)
		if err != nil {
			t.Fatal(err)
		}
		res := ValidateDir(newDir("bad-"+string(rune('a'+i)), data, false))
		if len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, ";"), tc.wantSub) {
			t.Errorf("%s: errors = %v, want contains %q", tc.name, res.Errors, tc.wantSub)
		}
	}
	// permissions 与 manifest 不一致：无权限 key 用于带 root 权限的 manifest 必须报错；
	// 带 root 权限 key 用于无权限 manifest 或权限集合不同的 manifest 同样报错。
	rootManifestJSON := strings.Replace(testRootServiceManifest, `"permissions":["root"],`, `"permissions":["root"],`, 1)
	rootDir := filepath.Join(base, "root-perm-mismatch")
	writeAppFiles(t, rootDir, rootManifestJSON, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/server": "#!/bin/sh\n",
	})
	if err := os.WriteFile(filepath.Join(rootDir, "app-key.json"), validKey, 0o644); err != nil {
		t.Fatal(err)
	}
	if res := ValidateDir(rootDir); len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, ";"), "permissions") {
		t.Errorf("no-permission key for root manifest errors = %v, want permissions mismatch", res.Errors)
	}
	rootManifest, err := apps.ParseManifest([]byte(rootManifestJSON))
	if err != nil {
		t.Fatal(err)
	}
	rootKey, err := apps.SignAppKey(priv, rootManifest)
	if err != nil {
		t.Fatal(err)
	}
	rootKeyData, err := json.Marshal(rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootDirOK := filepath.Join(base, "root-perm-ok")
	writeAppFiles(t, rootDirOK, rootManifestJSON, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/server": "#!/bin/sh\n",
	})
	if err := os.WriteFile(filepath.Join(rootDirOK, "app-key.json"), rootKeyData, 0o644); err != nil {
		t.Fatal(err)
	}
	if res := ValidateDir(rootDirOK); len(res.Errors) != 0 {
		t.Errorf("matching root permission key errors = %v", res.Errors)
	}
	rootKeyInPlainDir := filepath.Join(base, "root-key-plain-manifest")
	writeAppFiles(t, rootKeyInPlainDir, testServiceManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/server": "#!/bin/sh\n",
	})
	if err := os.WriteFile(filepath.Join(rootKeyInPlainDir, "app-key.json"), rootKeyData, 0o644); err != nil {
		t.Fatal(err)
	}
	if res := ValidateDir(rootKeyInPlainDir); len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, ";"), "permissions") {
		t.Errorf("root key for plain manifest errors = %v, want permissions mismatch", res.Errors)
	}
	// 非法 JSON 与超限文件。
	if res := ValidateDir(newDir("broken", []byte("{"), false)); len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, ";"), "app-key.json") {
		t.Errorf("broken app-key errors = %v", res.Errors)
	}
	big := make([]byte, apps.AppKeyMaxBytes+1)
	if res := ValidateDir(newDir("big", big, false)); len(res.Errors) == 0 || !strings.Contains(strings.Join(res.Errors, ";"), "limit") {
		t.Errorf("oversized app-key errors = %v", res.Errors)
	}
}

// TestPackIncludesAppKey 验证 app-key.json 作为普通文件原样打入包根。
func TestPackIncludesAppKey(t *testing.T) {
	dir := t.TempDir()
	key := string(signedTestKeyJSON(t, testStaticManifest))
	writeAppFiles(t, dir, testStaticManifest, map[string]string{
		"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "app-key.json": key,
	})
	out := filepath.Join(t.TempDir(), "with-key.opkg")
	if err := Pack(dir, out); err != nil {
		t.Fatalf("Pack: %v", err)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name == "app-key.json" {
			found = true
			data, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != key {
				t.Errorf("packed app-key.json = %q, want %q", data, key)
			}
		}
	}
	if !found {
		t.Fatalf("packed package missing app-key.json")
	}
}
