package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"osdir/internal/auth"
	"osdir/internal/config"
	"osdir/internal/httpapi"
	"osdir/internal/metrics"
	"osdir/internal/store"
)

// newMetricsEnv 创建注入 metrics 组件的测试环境。
func newMetricsEnv(t *testing.T) (*testEnv, *metrics.Hub) {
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
	tok, err := auth.EnsureSetupToken(dir)
	if err != nil {
		t.Fatalf("EnsureSetupToken: %v", err)
	}
	hub := metrics.NewHub()
	history := metrics.NewHistory(db, 7*24*time.Hour, time.Now)
	collector := metrics.NewCollector(metrics.Options{Root: t.TempDir(), Interval: 50 * time.Millisecond})
	env := &testEnv{
		t: t, db: db, dir: dir, token: tok,
		now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}
	cfg := config.Config{DataDir: dir, ListenAddr: "127.0.0.1:0"}
	env.srv = httpapi.NewServer(db, cfg, httpapi.WithMetrics(collector, history, hub))
	env.srv.SetNow(func() time.Time { return env.now })
	return env, hub
}

// wsEndpoint 启动 httptest 服务器并返回 WebSocket 地址与关闭函数。
func wsEndpoint(t *testing.T, env *testEnv) (string, func()) {
	t.Helper()
	ts := httptest.NewServer(env.srv.Handler())
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/ws"
	return url, ts.Close
}

// dialWS 使用 Cookie 建立 WebSocket 连接。
func dialWS(url string, cookie *http.Cookie) (*websocket.Conn, *http.Response, error) {
	header := http.Header{}
	if cookie != nil {
		header.Set("Cookie", cookie.Name+"="+cookie.Value)
	}
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	return dialer.Dial(url, header)
}

// waitForCondition 轮询等待条件成立（最多 2 秒）。
func waitForCondition(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before deadline")
}

// TestWSSubscribeAndBroadcast 验证未登录 401、订阅后收到 metrics 消息、未订阅不收广播、断开后计数归零。
func TestWSSubscribeAndBroadcast(t *testing.T) {
	env, hub := newMetricsEnv(t)
	adminCookie, _ := env.setupAdmin()
	url, closeSrv := wsEndpoint(t, env)
	defer closeSrv()

	// 未登录连接返回 401。
	_, resp, err := dialWS(url, nil)
	if err == nil {
		t.Fatal("expected unauthorized dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("unauthorized status = %d, want 401", status)
	}
	_ = resp.Body.Close()

	// 已登录连接。
	conn, _, err := dialWS(url, adminCookie)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := conn.WriteJSON(map[string]string{"type": "subscribe", "topic": "metrics"}); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}
	waitForCondition(t, func() bool { return hub.SubscriberCount() == 1 })

	hub.Publish(metrics.Snapshot{
		Ts:           1700000000,
		CPUUsage:     12.5,
		Disks:        []metrics.DiskUsage{},
		Networks:     []metrics.NetUsage{},
		Temperatures: []metrics.Temperature{},
	})
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read metrics message: %v", err)
	}
	var msg struct {
		Type string `json:"type"`
		Data struct {
			Ts       int64   `json:"ts"`
			CPUUsage float64 `json:"cpuUsage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal message %q: %v", data, err)
	}
	if msg.Type != "metrics" || msg.Data.CPUUsage != 12.5 || msg.Data.Ts != 1700000000 {
		t.Fatalf("message = %+v, raw=%s", msg, data)
	}

	// 未订阅的连接收不到广播。
	conn2, _, err := dialWS(url, adminCookie)
	if err != nil {
		t.Fatalf("dial conn2: %v", err)
	}
	hub.Publish(metrics.Snapshot{Ts: 1700000001, CPUUsage: 99})
	_ = conn2.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if _, _, err := conn2.ReadMessage(); err == nil {
		t.Fatal("unsubscribed connection unexpectedly received broadcast")
	}
	_ = conn2.Close()
	if hub.SubscriberCount() != 1 {
		t.Errorf("unsubscribed connection should not change subscriber count, got %d", hub.SubscriberCount())
	}

	// 断开连接后订阅数归零。
	_ = conn.Close()
	waitForCondition(t, func() bool { return hub.SubscriberCount() == 0 })
}

// TestWSMaxConnections 验证并发连接上限 32，第 33 个返回 503。
func TestWSMaxConnections(t *testing.T) {
	env, _ := newMetricsEnv(t)
	adminCookie, _ := env.setupAdmin()
	url, closeSrv := wsEndpoint(t, env)
	defer closeSrv()

	conns := make([]*websocket.Conn, 0, 32)
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for i := 0; i < 32; i++ {
		conn, _, err := dialWS(url, adminCookie)
		if err != nil {
			t.Fatalf("dial %d: %v", i+1, err)
		}
		conns = append(conns, conn)
	}
	_, resp, err := dialWS(url, adminCookie)
	if err == nil {
		t.Fatal("33rd connection should be rejected")
	}
	if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("33rd connection status = %d, want 503", status)
	}
	_ = resp.Body.Close()
}
