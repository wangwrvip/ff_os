package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// testApp 启动使用临时数据目录与真实 ui 目录的测试应用及 httptest 服务器。
func testApp(t *testing.T, mutate func(*Config)) (*App, *httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	uiDir, err := filepath.Abs(filepath.Join("..", "ui"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.DataDir = dir
	cfg.UIDir = uiDir
	cfg.ConfirmTimeout = 2 * time.Second
	cfg.ConnectTimeout = 3 * time.Second
	cfg.IdleTimeout = 30 * time.Second
	if mutate != nil {
		mutate(&cfg)
	}
	app, err := NewApp(cfg)
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	return app, ts, dir
}

// wsDial 使用指定请求头连接应用 /ws。
func wsDial(ts *httptest.Server, headers http.Header) (*websocket.Conn, *http.Response, error) {
	u := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	return websocket.DefaultDialer.Dial(u, headers)
}

// testHeaders 返回模拟网关注入的身份头。
func testHeaders() http.Header {
	h := http.Header{}
	h.Set("X-Ffos-User-Id", "7")
	h.Set("X-Ffos-User", "alice")
	h.Set("X-Ffos-Role", "admin")
	return h
}

// mustDialWS 建立带身份头的 WebSocket 连接并注册清理。
func mustDialWS(t *testing.T, ts *httptest.Server) *websocket.Conn {
	t.Helper()
	c, resp, err := wsDial(ts, testHeaders())
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("dial ws: %v (status=%d)", err, code)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// sendJSON 发送一条客户端 JSON 消息。
func sendJSON(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	if err := c.WriteJSON(v); err != nil {
		t.Fatalf("write ws: %v", err)
	}
}

// readMsg 在超时内读取并解析一条服务端消息。
func readMsg(t *testing.T, c *websocket.Conn, timeout time.Duration) map[string]any {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	_, data, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("read ws: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode ws message %q: %v", data, err)
	}
	return m
}

// readUntilType 持续读取消息直到出现指定类型；等待 error 以外的消息时遇到 error 立即失败。
func readUntilType(t *testing.T, c *websocket.Conn, want string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var seen []string
	for time.Now().Before(deadline) {
		m := readMsg(t, c, time.Until(deadline))
		typ := fmt.Sprint(m["type"])
		seen = append(seen, typ)
		if typ == want {
			return m
		}
		if typ == "error" && want != "error" && want != "closed" {
			t.Fatalf("unexpected error while waiting for %s: %v (seen=%v)", want, m, seen)
		}
	}
	t.Fatalf("timeout waiting for %s; seen types=%v", want, seen)
	return nil
}

// waitOutput 等待包含指定子串的 output 消息。
func waitOutput(t *testing.T, c *websocket.Conn, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var out strings.Builder
	for time.Now().Before(deadline) {
		m := readMsg(t, c, time.Until(deadline))
		switch fmt.Sprint(m["type"]) {
		case "output":
			out.WriteString(fmt.Sprint(m["data"]))
			if strings.Contains(out.String(), substr) {
				return
			}
		case "error":
			t.Fatalf("unexpected error while waiting output %q: %v", substr, m)
		}
	}
	t.Fatalf("timeout waiting output %q, got %q", substr, out.String())
}

// sendConnect 发送 connect 消息。
func sendConnect(t *testing.T, c *websocket.Conn, target map[string]any, auth map[string]any, cols, rows int) {
	t.Helper()
	sendJSON(t, c, map[string]any{
		"type":   "connect",
		"v":      1,
		"target": target,
		"auth":   auth,
		"cols":   cols,
		"rows":   rows,
	})
}

// waitFor 轮询等待条件成立或超时失败。
func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", desc)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// assertNoSecrets 检查目录内所有文件不包含指定敏感字符串。
func assertNoSecrets(t *testing.T, dir string, secrets ...string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, secret := range secrets {
			if secret != "" && strings.Contains(string(data), secret) {
				t.Errorf("file %s contains secret %q", p, secret)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan secret dir: %v", err)
	}
}

// TestHostKeyStorePersistenceAndChanged 验证 known_hosts 权限、持久化、重复与密钥变化拒绝。
func TestHostKeyStorePersistenceAndChanged(t *testing.T) {
	dir := t.TempDir()
	store, err := NewHostKeyStore(dir)
	if err != nil {
		t.Fatalf("NewHostKeyStore: %v", err)
	}
	if _, ok := store.Lookup("127.0.0.1", 22); ok {
		t.Fatal("empty store should not find host")
	}
	key1 := newHostSigner(t).PublicKey()
	key2 := newHostSigner(t).PublicKey()
	rec, err := store.Add("127.0.0.1", 2222, key1)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if rec.Fingerprint != ssh.FingerprintSHA256(key1) || rec.Algorithm != key1.Type() {
		t.Fatalf("record = %+v", rec)
	}
	path := filepath.Join(dir, "known_hosts")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("known_hosts mode = %o, want 600", info.Mode().Perm())
	}
	// 重新加载应读到记录。
	reloaded, err := NewHostKeyStore(dir)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Lookup("127.0.0.1", 2222)
	if !ok || got.PublicKey != rec.PublicKey {
		t.Fatalf("reloaded record = %+v ok=%v", got, ok)
	}
	// 同密钥幂等。
	if _, err := reloaded.Add("127.0.0.1", 2222, key1); err != nil {
		t.Fatalf("Add same key: %v", err)
	}
	// 不同密钥必须拒绝且不覆盖文件。
	if _, err := reloaded.Add("127.0.0.1", 2222, key2); err == nil {
		t.Fatal("Add changed key should fail")
	}
	after, _ := reloaded.Lookup("127.0.0.1", 2222)
	if after.PublicKey != rec.PublicKey {
		t.Fatal("record overwritten after changed key rejection")
	}
}

// TestStaticAssetsAndTraversal 验证静态页面/离线资源可加载且拒绝路径穿越与符号链接逃逸。
func TestStaticAssetsAndTraversal(t *testing.T) {
	_, ts, _ := testApp(t, nil)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET / status=%d", resp.StatusCode)
	}
	html := string(body)
	if !strings.Contains(html, "./vendor/xterm.js") || !strings.Contains(html, "./vendor/addon-fit.js") {
		t.Fatalf("index missing local vendor references")
	}
	if strings.Contains(html, "http://") || strings.Contains(html, "https://") {
		t.Fatalf("index references external URL")
	}
	for _, p := range []string{"/app.js", "/vendor/xterm.js", "/vendor/xterm.css", "/vendor/addon-fit.js"} {
		r, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Errorf("GET %s status=%d", p, r.StatusCode)
		}
	}
	// 不存在的资源返回 404。
	r, err := http.Get(ts.URL + "/missing.js")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatalf("missing.js status=%d", r.StatusCode)
	}

	// 符号链接逃逸：ui 内链接指向外部文件必须返回 404 且不泄露内容。
	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(uiDir, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(Config{DataDir: t.TempDir(), UIDir: uiDir})
	if err != nil {
		t.Fatal(err)
	}
	ts2 := httptest.NewServer(app.Handler())
	defer ts2.Close()
	resp2, err := http.Get(ts2.URL + "/leak.txt")
	if err != nil {
		t.Fatal(err)
	}
	leakBody, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != 404 || strings.Contains(string(leakBody), "TOP-SECRET") {
		t.Fatalf("symlink leak status=%d body=%q", resp2.StatusCode, leakBody)
	}
	// 原始路径含 .. 必须被拒绝。
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL.Path = "/../go.mod"
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("dotdot path status=%d, want 404", rec.Code)
	}
}

// TestWSAuthRequired 验证缺少或有非法身份头时 /ws 返回 401，带正确头可升级。
func TestWSAuthRequired(t *testing.T) {
	_, ts, _ := testApp(t, nil)
	resp, err := http.Get(ts.URL + "/ws")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("missing headers status=%d, want 401", resp.StatusCode)
	}
	// 缺少用户名。
	h := http.Header{}
	h.Set("X-Ffos-User-Id", "1")
	if _, resp, err := wsDial(ts, h); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("missing user header: err=%v resp=%v", err, resp)
	}
	// 非法用户 ID。
	h = testHeaders()
	h.Set("X-Ffos-User-Id", "abc")
	if _, resp, err := wsDial(ts, h); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("invalid user id: err=%v resp=%v", err, resp)
	}
	// 正确头可升级。
	c, _, err := wsDial(ts, testHeaders())
	if err != nil {
		t.Fatalf("valid headers dial: %v", err)
	}
	_ = c.Close()
}

// TestPasswordConnectTOFUResizeDisconnect 覆盖密码认证、TOFU、输入输出、resize、断开、
// known_hosts 重新加载、密钥变化拒绝与凭据不落盘。
func TestPasswordConnectTOFUResizeDisconnect(t *testing.T) {
	srv := newTestSSHServer(t, "root", "secret-pass")
	app, ts, dataDir := testApp(t, nil)
	key1 := srv.signer.PublicKey()
	ws := mustDialWS(t, ts)

	sendConnect(t, ws, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "secret-pass"}, 90, 30)
	challenge := readUntilType(t, ws, "hostkey-challenge", 5*time.Second)
	if challenge["host"] != "127.0.0.1" {
		t.Fatalf("challenge host = %v", challenge["host"])
	}
	if challenge["fingerprint"] != ssh.FingerprintSHA256(key1) {
		t.Fatalf("challenge fingerprint = %v, want %s", challenge["fingerprint"], ssh.FingerprintSHA256(key1))
	}
	if challenge["algorithm"] != key1.Type() {
		t.Fatalf("challenge algorithm = %v", challenge["algorithm"])
	}
	changed, ok := challenge["changed"]
	if !ok || changed != false {
		t.Fatalf("challenge changed field = %v (present=%v), want false", changed, ok)
	}
	sendJSON(t, ws, map[string]any{
		"type": "hostkey-confirm", "v": 1,
		"fingerprint": challenge["fingerprint"], "accept": true,
	})
	ready := readUntilType(t, ws, "ready", 5*time.Second)
	if ready["host"] != "127.0.0.1" || ready["username"] != "root" {
		t.Fatalf("ready = %v", ready)
	}
	if _, ok := ready["sessionId"].(string); !ok {
		t.Fatalf("ready missing sessionId: %v", ready)
	}

	sendJSON(t, ws, map[string]any{"type": "input", "v": 1, "data": "hello world\r"})
	waitOutput(t, ws, "hello world\r", 3*time.Second)

	sendJSON(t, ws, map[string]any{"type": "resize", "v": 1, "cols": 120, "rows": 40})
	srv.waitResize(t, 120, 40)

	// known_hosts 权限与内容，且不含密码。
	khPath := filepath.Join(dataDir, "known_hosts")
	info, err := os.Stat(khPath)
	if err != nil {
		t.Fatalf("known_hosts missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("known_hosts mode = %o, want 600", info.Mode().Perm())
	}
	khData, _ := os.ReadFile(khPath)
	if !strings.Contains(string(khData), ssh.FingerprintSHA256(key1)) {
		t.Fatalf("known_hosts missing fingerprint: %s", khData)
	}
	assertNoSecrets(t, dataDir, "secret-pass")

	sendJSON(t, ws, map[string]any{"type": "disconnect", "v": 1})
	closed := readUntilType(t, ws, "closed", 3*time.Second)
	if closed["reason"] != "client-disconnect" {
		t.Fatalf("closed reason = %v", closed["reason"])
	}
	waitFor(t, 2*time.Second, "slot release", func() bool { return app.activeSlots() == 0 })
	waitFor(t, 2*time.Second, "ssh server connection close", func() bool { return srv.active.Load() == 0 })

	// 第二次连接：已知主机无需再次挑战，首条即 ready。
	ws2 := mustDialWS(t, ts)
	sendConnect(t, ws2, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "secret-pass"}, 80, 24)
	first := readMsg(t, ws2, 5*time.Second)
	if first["type"] != "ready" {
		t.Fatalf("known host first message = %v, want ready", first)
	}
	sendJSON(t, ws2, map[string]any{"type": "disconnect", "v": 1})
	_ = readUntilType(t, ws2, "closed", 3*time.Second)
	waitFor(t, 2*time.Second, "slot release 2", func() bool { return app.activeSlots() == 0 })

	// 修改服务端主机密钥后再次连接：必须返回 SSH_HOST_KEY_CHANGED 且不提供忽略选项。
	srv.setSigner(newHostSigner(t))
	ws3 := mustDialWS(t, ts)
	sendConnect(t, ws3, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "secret-pass"}, 80, 24)
	errMsg := readUntilType(t, ws3, "error", 5*time.Second)
	if errMsg["code"] != codeHostKeyChanged {
		t.Fatalf("changed host key error = %v", errMsg)
	}
	waitFor(t, 2*time.Second, "slot release after changed key", func() bool { return app.activeSlots() == 0 })
	// 记录未被覆盖。
	khAfter, _ := os.ReadFile(khPath)
	if strings.Contains(string(khAfter), ssh.FingerprintSHA256(srv.signer.PublicKey())) {
		t.Fatal("changed host key must not overwrite known_hosts")
	}
}

// TestHostKeyRejected 验证用户拒绝主机密钥时不写入 known_hosts 并返回拒绝错误。
func TestHostKeyRejected(t *testing.T) {
	srv := newTestSSHServer(t, "root", "pw")
	app, ts, dataDir := testApp(t, nil)
	ws := mustDialWS(t, ts)
	sendConnect(t, ws, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "pw"}, 80, 24)
	ch := readUntilType(t, ws, "hostkey-challenge", 5*time.Second)
	sendJSON(t, ws, map[string]any{
		"type": "hostkey-confirm", "v": 1, "fingerprint": ch["fingerprint"], "accept": false,
	})
	errMsg := readUntilType(t, ws, "error", 5*time.Second)
	if errMsg["code"] != codeHostKeyRejected {
		t.Fatalf("reject error = %v", errMsg)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "known_hosts")); !os.IsNotExist(err) {
		t.Fatalf("known_hosts should not exist after rejection, err=%v", err)
	}
	waitFor(t, 2*time.Second, "slot release", func() bool { return app.activeSlots() == 0 })
}

// TestPrivateKeyAuth 覆盖公钥认证（明文与带 passphrase）、错误口令/未授权密钥与凭据脱敏。
func TestPrivateKeyAuth(t *testing.T) {
	srv := newTestSSHServer(t, "keyuser", "")
	key := newClientKey(t)
	srv.authorizeKey(key.signer.PublicKey())
	otherKey := newClientKey(t)
	app, ts, dataDir := testApp(t, nil)
	ws := mustDialWS(t, ts)

	// 1) 明文私钥：首次连接需确认主机密钥。
	sendConnect(t, ws, map[string]any{"mode": "local", "port": srv.port(), "username": "keyuser"},
		map[string]any{"method": "privateKey", "privateKey": key.plainPEM}, 80, 24)
	ch := readUntilType(t, ws, "hostkey-challenge", 5*time.Second)
	sendJSON(t, ws, map[string]any{
		"type": "hostkey-confirm", "v": 1, "fingerprint": ch["fingerprint"], "accept": true,
	})
	_ = readUntilType(t, ws, "ready", 5*time.Second)
	sendJSON(t, ws, map[string]any{"type": "disconnect", "v": 1})
	_ = readUntilType(t, ws, "closed", 3*time.Second)
	waitFor(t, 2*time.Second, "slot release 1", func() bool { return app.activeSlots() == 0 })

	// 2) 带 passphrase 加密私钥：已知主机直接 ready（断开后客户端需新建 WS）。
	ws2 := mustDialWS(t, ts)
	sendConnect(t, ws2, map[string]any{"mode": "local", "port": srv.port(), "username": "keyuser"},
		map[string]any{"method": "privateKey", "privateKey": key.encPEM, "passphrase": key.passphrase}, 80, 24)
	_ = readUntilType(t, ws2, "ready", 5*time.Second)
	sendJSON(t, ws2, map[string]any{"type": "disconnect", "v": 1})
	_ = readUntilType(t, ws2, "closed", 3*time.Second)
	waitFor(t, 2*time.Second, "slot release 2", func() bool { return app.activeSlots() == 0 })

	// 3) 错误 passphrase：返回 SSH_AUTH_FAILED 且不回显密钥/口令。
	ws3 := mustDialWS(t, ts)
	wrongPass := "wrong-passphrase-xyz"
	sendConnect(t, ws3, map[string]any{"mode": "local", "port": srv.port(), "username": "keyuser"},
		map[string]any{"method": "privateKey", "privateKey": key.encPEM, "passphrase": wrongPass}, 80, 24)
	errMsg := readUntilType(t, ws3, "error", 3*time.Second)
	if errMsg["code"] != codeAuthFailed {
		t.Fatalf("wrong passphrase error = %v", errMsg)
	}
	msgText, _ := errMsg["message"].(string)
	if strings.Contains(msgText, wrongPass) || strings.Contains(msgText, "BEGIN") {
		t.Fatalf("error leaks secret material: %q", msgText)
	}

	// 4) 未授权私钥：认证失败（错误不关闭 WS，可复用 ws3）。
	sendConnect(t, ws3, map[string]any{"mode": "local", "port": srv.port(), "username": "keyuser"},
		map[string]any{"method": "privateKey", "privateKey": otherKey.plainPEM}, 80, 24)
	errMsg = readUntilType(t, ws3, "error", 5*time.Second)
	if errMsg["code"] != codeAuthFailed {
		t.Fatalf("unauthorized key error = %v", errMsg)
	}
	waitFor(t, 2*time.Second, "slot release 3", func() bool { return app.activeSlots() == 0 })

	// 数据目录不包含任何私钥内容或口令。
	assertNoSecrets(t, dataDir, key.passphrase, wrongPass, "BEGIN OPENSSH PRIVATE KEY", strings.TrimSpace(strings.Split(key.plainPEM, "\n")[1]))
}

// TestRemoteMode 验证 remote 模式连接与 local 遵守同一协议。
func TestRemoteMode(t *testing.T) {
	srv := newTestSSHServer(t, "ops", "remote-pass")
	_, ts, _ := testApp(t, nil)
	ws := mustDialWS(t, ts)
	sendConnect(t, ws, map[string]any{"mode": "remote", "host": "127.0.0.1", "port": srv.port(), "username": "ops"},
		map[string]any{"method": "password", "password": "remote-pass"}, 100, 30)
	ch := readUntilType(t, ws, "hostkey-challenge", 5*time.Second)
	sendJSON(t, ws, map[string]any{"type": "hostkey-confirm", "v": 1, "fingerprint": ch["fingerprint"], "accept": true})
	ready := readUntilType(t, ws, "ready", 5*time.Second)
	if ready["host"] != "127.0.0.1" || ready["username"] != "ops" {
		t.Fatalf("remote ready = %v", ready)
	}
	sendJSON(t, ws, map[string]any{"type": "input", "v": 1, "data": "remote-ok\r"})
	waitOutput(t, ws, "remote-ok", 3*time.Second)
	sendJSON(t, ws, map[string]any{"type": "disconnect", "v": 1})
	_ = readUntilType(t, ws, "closed", 3*time.Second)
}

// TestInvalidRequestsAndSessionLimit 覆盖非法目标/认证/协议/超大消息与并发会话上限。
func TestInvalidRequestsAndSessionLimit(t *testing.T) {
	srv := newTestSSHServer(t, "root", "pw")
	app, ts, _ := testApp(t, func(c *Config) { c.MaxSessions = 1 })
	ws := mustDialWS(t, ts)

	// 非法目标/认证/协议消息均应返回语义错误码且连接保持可用。
	invalidTargets := []map[string]any{
		{"mode": "bogus", "host": "127.0.0.1", "port": 22, "username": "root"},
		{"mode": "remote", "host": "", "port": 22, "username": "root"},
		{"mode": "remote", "host": "bad host", "port": 22, "username": "root"},
		{"mode": "remote", "host": "127.0.0.1", "port": 70000, "username": "root"},
		{"mode": "remote", "host": "127.0.0.1", "port": 22, "username": strings.Repeat("a", 65)},
		{"mode": "remote", "host": "a/b", "port": 22, "username": "root"},
	}
	for i, target := range invalidTargets {
		sendConnect(t, ws, target, map[string]any{"method": "password", "password": "pw"}, 80, 24)
		m := readUntilType(t, ws, "error", 2*time.Second)
		if m["code"] != codeInvalidTarget {
			t.Fatalf("invalid target #%d (%v) code=%v, want %s", i, target, m["code"], codeInvalidTarget)
		}
	}
	// 认证参数非法。
	for _, auth := range []map[string]any{
		{"method": "unknown"},
		{"method": "password", "password": ""},
		{"method": "privateKey", "privateKey": ""},
	} {
		sendConnect(t, ws, map[string]any{"mode": "local", "port": srv.port(), "username": "root"}, auth, 80, 24)
		m := readUntilType(t, ws, "error", 2*time.Second)
		if m["code"] != codeInvalidAuth && m["code"] != codeAuthFailed {
			t.Fatalf("invalid auth %v code=%v", auth, m["code"])
		}
	}
	// 协议版本/未知类型/超出 64KiB 消息。
	sendJSON(t, ws, map[string]any{"type": "input", "v": 2, "data": "x"})
	if m := readUntilType(t, ws, "error", 2*time.Second); m["code"] != codeInvalidRequest {
		t.Fatalf("version error = %v", m)
	}
	sendJSON(t, ws, map[string]any{"type": "bogus", "v": 1})
	if m := readUntilType(t, ws, "error", 2*time.Second); m["code"] != codeInvalidRequest {
		t.Fatalf("unknown type error = %v", m)
	}
	sendJSON(t, ws, map[string]any{"type": "input", "v": 1, "data": strings.Repeat("a", maxMessageBytes+100)})
	if m := readUntilType(t, ws, "error", 2*time.Second); m["code"] != codeInvalidRequest {
		t.Fatalf("oversized message error = %v", m)
	}

	// 占满唯一会话槽位：第一次连接进入主机密钥确认（已占用槽位）。
	sendConnect(t, ws, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "pw"}, 80, 24)
	ch := readUntilType(t, ws, "hostkey-challenge", 5*time.Second)
	ws2 := mustDialWS(t, ts)
	sendConnect(t, ws2, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "pw"}, 80, 24)
	limitMsg := readUntilType(t, ws2, "error", 3*time.Second)
	if limitMsg["code"] != codeSessionLimit {
		t.Fatalf("session limit error = %v", limitMsg)
	}
	// 放弃 ws2 的失败连接不影响 ws1 确认并建立会话。
	sendJSON(t, ws, map[string]any{"type": "hostkey-confirm", "v": 1, "fingerprint": ch["fingerprint"], "accept": true})
	_ = readUntilType(t, ws, "ready", 5*time.Second)
	sendJSON(t, ws, map[string]any{"type": "disconnect", "v": 1})
	_ = readUntilType(t, ws, "closed", 3*time.Second)
	waitFor(t, 2*time.Second, "slot release", func() bool { return app.activeSlots() == 0 })
	waitFor(t, 2*time.Second, "ssh server active 0", func() bool { return srv.active.Load() == 0 })

	// 槽位释放后 ws2 可重新连接成功（主机已记录，直接 ready）。
	sendConnect(t, ws2, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "pw"}, 80, 24)
	_ = readUntilType(t, ws2, "ready", 5*time.Second)
	sendJSON(t, ws2, map[string]any{"type": "disconnect", "v": 1})
	_ = readUntilType(t, ws2, "closed", 3*time.Second)
}

// TestIdleTimeout 验证空闲超时会话关闭并通知 SSH_SESSION_TIMEOUT。
func TestIdleTimeout(t *testing.T) {
	srv := newTestSSHServer(t, "root", "pw")
	app, ts, _ := testApp(t, func(c *Config) { c.IdleTimeout = 120 * time.Millisecond })
	ws := mustDialWS(t, ts)
	sendConnect(t, ws, map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
		map[string]any{"method": "password", "password": "pw"}, 80, 24)
	ch := readUntilType(t, ws, "hostkey-challenge", 5*time.Second)
	sendJSON(t, ws, map[string]any{"type": "hostkey-confirm", "v": 1, "fingerprint": ch["fingerprint"], "accept": true})
	_ = readUntilType(t, ws, "ready", 5*time.Second)

	var sawTimeout bool
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m := readMsg(t, ws, time.Until(deadline))
		if m["type"] == "error" && m["code"] == codeSessionTimeout {
			sawTimeout = true
		}
		if m["type"] == "closed" {
			if m["reason"] != "idle-timeout" {
				t.Fatalf("closed reason = %v, want idle-timeout", m["reason"])
			}
			break
		}
	}
	if !sawTimeout {
		t.Fatal("expected SSH_SESSION_TIMEOUT error before close")
	}
	waitFor(t, 2*time.Second, "slot release", func() bool { return app.activeSlots() == 0 })
	waitFor(t, 2*time.Second, "ssh server active 0", func() bool { return srv.active.Load() == 0 })
}

// TestConcurrentSessionsCleanup 验证多个并发会话互不干扰、断开后槽位/连接/goroutine 回收。
func TestConcurrentSessionsCleanup(t *testing.T) {
	srv := newTestSSHServer(t, "root", "pw")
	app, ts, _ := testApp(t, func(c *Config) { c.MaxSessions = 4 })
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	conns := make([]*websocket.Conn, 3)
	words := []string{"alpha-one", "beta-two", "gamma-three"}
	for i := range conns {
		conns[i] = mustDialWS(t, ts)
		sendConnect(t, conns[i], map[string]any{"mode": "local", "port": srv.port(), "username": "root"},
			map[string]any{"method": "password", "password": "pw"}, 80, 24)
		if i == 0 {
			ch := readUntilType(t, conns[i], "hostkey-challenge", 5*time.Second)
			sendJSON(t, conns[i], map[string]any{"type": "hostkey-confirm", "v": 1, "fingerprint": ch["fingerprint"], "accept": true})
		}
		_ = readUntilType(t, conns[i], "ready", 5*time.Second)
	}
	if got := app.activeSlots(); got != 3 {
		t.Fatalf("active slots = %d, want 3", got)
	}
	for i, c := range conns {
		sendJSON(t, c, map[string]any{"type": "input", "v": 1, "data": words[i] + "\r"})
	}
	for i, c := range conns {
		waitOutput(t, c, words[i]+"\r", 3*time.Second)
	}
	for _, c := range conns {
		sendJSON(t, c, map[string]any{"type": "disconnect", "v": 1})
		_ = readUntilType(t, c, "closed", 3*time.Second)
		_ = c.Close()
	}
	waitFor(t, 3*time.Second, "all slots released", func() bool { return app.activeSlots() == 0 })
	waitFor(t, 3*time.Second, "all ssh conns closed", func() bool { return srv.active.Load() == 0 })
	// goroutine 数量应回落（允许少量测试/HTTP 运行时 goroutine 波动）。
	waitFor(t, 3*time.Second, "goroutines settle", func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= baseline+8
	})
}
