package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"osdir/internal/metrics"
)

// WebSocket 连接与心跳常量。
const (
	// maxWSConnections 是单个进程允许的最大并发 WebSocket 连接数。
	maxWSConnections = 32
	// wsPingInterval 是服务端向客户端发送 ping 帧的周期。
	wsPingInterval = 30 * time.Second
	// wsPongTimeout 是等待客户端 pong/读消息的超时时间（大于 2 个 ping 周期）。
	wsPongTimeout = 70 * time.Second
	// wsWriteTimeout 是单次写数据/控制帧的截止时间。
	wsWriteTimeout = 10 * time.Second
)

// wsUpgrader 升级 WebSocket 连接并校验 Origin 与 Host 一致（空 Origin 允许，如非浏览器客户端）。
var wsUpgrader = websocket.Upgrader{
	HandshakeTimeout: 5 * time.Second,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		return sameHostOrigin(origin, r.Host)
	},
}

// wsSubscribeRequest 是客户端发送的订阅控制消息。
type wsSubscribeRequest struct {
	Type  string `json:"type"`
	Topic string `json:"topic"`
}

// handleWS 处理 WebSocket 连接：客户端订阅 metrics 后，每个采样周期接收
// {"type":"metrics","data":Snapshot}；每 30 秒发送 ping；并发连接上限 32。
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	// 先占位计数，超过上限立即返回 503。
	if s.wsActive.Add(1) > maxWSConnections {
		s.wsActive.Add(-1)
		http.Error(w, "too many websocket connections", http.StatusServiceUnavailable)
		return
	}
	defer s.wsActive.Add(-1)

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade 失败时已向客户端写入 HTTP 错误响应。
		return
	}
	defer conn.Close()

	// 读协程：解析客户端消息并通知主循环开始订阅；读取失败（断开/超时）时结束主循环。
	readDone := make(chan struct{})
	subscribeCh := make(chan struct{}, 1)
	_ = conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongTimeout))
	})
	go func() {
		defer close(readDone)
		for {
			_, data, readErr := conn.ReadMessage()
			if readErr != nil {
				return
			}
			var req wsSubscribeRequest
			if err := json.Unmarshal(data, &req); err != nil {
				continue
			}
			if req.Type == "subscribe" && req.Topic == "metrics" {
				select {
				case subscribeCh <- struct{}{}:
				default:
				}
			}
		}
	}()

	var (
		subCh       <-chan metrics.Snapshot
		unsubscribe func()
	)
	defer func() {
		if unsubscribe != nil {
			unsubscribe()
		}
	}()
	pingTicker := time.NewTicker(wsPingInterval)
	defer pingTicker.Stop()

	for {
		select {
		case <-readDone:
			return
		case <-subscribeCh:
			// 订阅幂等：重复 subscribe 不重复注册。
			if subCh == nil {
				subCh, unsubscribe = s.hub.Subscribe()
			}
		case snap := <-subCh:
			message := map[string]any{"type": "metrics", "data": snap}
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			if writeErr := conn.WriteJSON(message); writeErr != nil {
				return
			}
		case <-pingTicker.C:
			if writeErr := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteTimeout)); writeErr != nil {
				return
			}
		}
	}
}
