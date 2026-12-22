package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// pendingChallenge 表示一次等待用户确认的主机密钥挑战。
// fingerprint 用于匹配客户端 hostkey-confirm；decision 缓冲 1 条 true/false。
type pendingChallenge struct {
	fingerprint string
	decision    chan bool
}

// connState 保存单条 WebSocket 连接上的会话状态，由 mu 保护：
// connecting/cancelConnect/pending 用于握手与主机密钥确认阶段；
// session 为当前活动 SSH 会话；slotHeld 表示连接阶段占用的并发槽位。
type connState struct {
	app      *App
	ws       *wsConn
	userID   int64
	username string
	role     string

	mu            sync.Mutex
	closed        bool
	connecting    bool
	connectGen    uint64
	cancelConnect context.CancelFunc
	pending       *pendingChallenge
	session       *activeSession
	slotHeld      bool
}

// activeSession 表示一个已建立 PTY+Shell 的 SSH 会话（仅内存）。
// done 关闭表示会话结束；finishOnce 保证清理与 closed 通知只执行一次；
// lastActive 为最近输入/输出/调整尺寸时间（UnixNano），用于空闲超时判断。
type activeSession struct {
	id         string
	st         *connState
	client     *ssh.Client
	sshSession *ssh.Session
	stdin      io.WriteCloser
	inputCh    chan []byte
	done       chan struct{}
	finishOnce sync.Once
	ownsSlot   bool
	lastActive atomic.Int64
}

// touch 更新会话最近活动时间。
func (s *activeSession) touch() {
	s.lastActive.Store(time.Now().UnixNano())
}

// inputLoop 按顺序把客户端输入写入 SSH stdin；会话结束时退出。
func (s *activeSession) inputLoop() {
	for {
		select {
		case <-s.done:
			return
		case data := <-s.inputCh:
			if len(data) == 0 {
				continue
			}
			if _, err := s.stdin.Write(data); err != nil {
				s.st.app.finishSession(s, "", "remote-exit", true)
				return
			}
		}
	}
}

// sessionOutput 实现 io.Writer，把 SSH stdout/stderr 分块作为 output 消息发送。
// 在 ready 消息发送前阻塞输出写入，保证客户端先收到 ready 再收到终端输出。
type sessionOutput struct {
	s     *activeSession
	ready <-chan struct{}
}

// Write 将 p 按不超过 16 KiB 的块发送为 output 消息。
// 返回成功写入字节数；WebSocket 发送失败或会话结束返回错误以终止 SSH 读取。
func (w *sessionOutput) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	select {
	case <-w.ready:
	case <-w.s.done:
		return 0, io.ErrClosedPipe
	}
	w.s.touch()
	written := 0
	const chunk = 16 * 1024
	for len(p) > 0 {
		n := len(p)
		if n > chunk {
			n = chunk
			// 避免在 UTF-8 多字节字符中间切块。
			for n > 0 && p[n]&0xC0 == 0x80 {
				n--
			}
			if n == 0 {
				n = chunk
			}
		}
		if err := w.s.st.ws.sendServer(ServerMessage{Type: "output", Data: string(p[:n])}); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

// handleConnectMessage 解析并校验 connect 消息，占用并发槽位后在后台建立 SSH 连接。
func (a *App) handleConnectMessage(st *connState, data []byte) {
	var m ConnectMessage
	if pe := decodeJSON(data, &m); pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	// envelope 已校验版本，这里再次防止消息体 V 字段缺失/不一致。
	if pe := checkVersion(m.V); pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	target, pe := normalizeTarget(m.Target)
	if pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	cols, rows, pe := normalizeSize(m.Cols, m.Rows, true)
	if pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	authMethod, pe := buildAuthMethod(m.Auth)
	if pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}

	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return
	}
	if st.connecting || st.session != nil {
		st.mu.Unlock()
		st.ws.sendError(codeInvalidRequest, "already connected or connecting")
		return
	}
	if !a.acquireSlot() {
		st.mu.Unlock()
		st.ws.sendError(codeSessionLimit, codeMessage(codeSessionLimit))
		return
	}
	st.connecting = true
	st.slotHeld = true
	st.connectGen++
	gen := st.connectGen
	ctx, cancel := context.WithCancel(context.Background())
	st.cancelConnect = cancel
	st.mu.Unlock()

	go a.doConnect(st, gen, ctx, cancel, target, authMethod, cols, rows)
}

// doConnect 在后台执行 TCP 拨号、SSH 握手/主机密钥校验、认证、PTY 与 Shell 建立。
// 成功后把槽位所有权转移给 activeSession 并启动输入/输出/监控；
// 失败则通过 failConnect 释放槽位并返回语义错误码。
func (a *App) doConnect(st *connState, gen uint64, ctx context.Context, cancel context.CancelFunc, target normalizedTarget, authMethod ssh.AuthMethod, cols, rows int) {
	defer cancel()
	addr := formatAddr(target.Host, target.Port)
	dialer := net.Dialer{Timeout: a.cfg.ConnectTimeout}
	nc, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		a.failConnect(st, gen, codeDialFailed)
		return
	}
	_ = nc.SetDeadline(time.Now().Add(a.cfg.ConnectTimeout))
	cfg := &ssh.ClientConfig{
		User: target.Username,
		Auth: []ssh.AuthMethod{authMethod},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			return a.checkHostKey(st, ctx, target, key)
		},
		Timeout: a.cfg.ConnectTimeout,
	}
	sconn, chans, reqs, err := ssh.NewClientConn(nc, addr, cfg)
	if err != nil {
		_ = nc.Close()
		a.failConnect(st, gen, classifySSHHandshakeError(err))
		return
	}
	_ = nc.SetDeadline(time.Time{})
	client := ssh.NewClient(sconn, chans, reqs)
	sess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		a.failConnect(st, gen, codeInternal)
		return
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		_ = client.Close()
		a.failConnect(st, gen, codeInternal)
		return
	}

	readyCh := make(chan struct{})
	s := &activeSession{
		id:         fmt.Sprintf("s-%d", a.nextID.Add(1)),
		st:         st,
		client:     client,
		sshSession: sess,
		stdin:      stdin,
		inputCh:    make(chan []byte, 64),
		done:       make(chan struct{}),
		ownsSlot:   true,
	}
	s.touch()
	out := &sessionOutput{s: s, ready: readyCh}
	sess.Stdout = out
	sess.Stderr = out
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sess.Close()
		_ = client.Close()
		a.failConnect(st, gen, codeDialFailed)
		return
	}
	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		_ = client.Close()
		a.failConnect(st, gen, codeDialFailed)
		return
	}

	// 注册会话并把槽位所有权转移给 activeSession；期间若连接已关闭/取消则回滚。
	st.mu.Lock()
	if st.closed || !st.connecting || st.connectGen != gen || ctx.Err() != nil {
		st.mu.Unlock()
		_ = sess.Close()
		_ = client.Close()
		close(readyCh)
		a.failConnect(st, gen, "")
		return
	}
	st.session = s
	st.connecting = false
	st.slotHeld = false
	st.cancelConnect = nil
	st.pending = nil
	st.mu.Unlock()

	go s.inputLoop()
	go a.monitorSession(s)
	if err := st.ws.sendServer(ServerMessage{
		Type:      "ready",
		SessionID: s.id,
		Host:      target.Host,
		Port:      target.Port,
		Username:  target.Username,
	}); err != nil {
		close(readyCh)
		a.finishSession(s, "", "", false)
		return
	}
	close(readyCh)
}

// failConnect 结束连接阶段的尝试：取消上下文、释放槽位并返回错误。
// code 为空表示静默失败（连接已关闭或被新状态取代）。只在仍属于当前尝试时生效。
func (a *App) failConnect(st *connState, gen uint64, code string) {
	st.mu.Lock()
	if st.closed || !st.connecting || st.connectGen != gen {
		st.mu.Unlock()
		return
	}
	cancel := st.cancelConnect
	st.connecting = false
	st.cancelConnect = nil
	st.pending = nil
	slot := st.slotHeld
	st.slotHeld = false
	st.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if slot {
		a.releaseSlot()
	}
	if code != "" {
		st.ws.sendError(code, codeMessage(code))
	}
}

// checkHostKey 作为 SSH HostKeyCallback 执行主机密钥校验：
//   - 已知 host:port 且公钥一致：直接接受；
//   - 已知但公钥不一致：返回 errHostKeyChanged（拒绝，不提供忽略选项）；
//   - 未知：发送 hostkey-challenge，等待 hostkey-confirm 确认后保存并接受；
//     用户拒绝、超时或连接关闭则返回对应哨兵错误。
func (a *App) checkHostKey(st *connState, ctx context.Context, target normalizedTarget, key ssh.PublicKey) error {
	pub := base64.StdEncoding.EncodeToString(key.Marshal())
	if rec, ok := a.store.Lookup(target.Host, target.Port); ok {
		if rec.PublicKey == pub {
			return nil
		}
		return errHostKeyChanged
	}
	fp := ssh.FingerprintSHA256(key)
	p := &pendingChallenge{fingerprint: fp, decision: make(chan bool, 1)}
	st.mu.Lock()
	if st.closed || ctx.Err() != nil {
		st.mu.Unlock()
		return errHostKeyAborted
	}
	st.pending = p
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		if st.pending == p {
			st.pending = nil
		}
		st.mu.Unlock()
	}()

	changed := false
	if err := st.ws.sendServer(ServerMessage{
		Type:        "hostkey-challenge",
		Host:        target.Host,
		Port:        target.Port,
		Algorithm:   key.Type(),
		Fingerprint: fp,
		Changed:     &changed,
	}); err != nil {
		return errHostKeyAborted
	}
	timer := time.NewTimer(a.cfg.ConfirmTimeout)
	defer timer.Stop()
	select {
	case accept := <-p.decision:
		if !accept {
			return errHostKeyRejected
		}
		if _, err := a.store.Add(target.Host, target.Port, key); err != nil {
			if errors.Is(err, errHostKeyChanged) {
				return errHostKeyChanged
			}
			return err
		}
		return nil
	case <-ctx.Done():
		return errHostKeyAborted
	case <-timer.C:
		return errHostKeyRejected
	}
}

// handleHostKeyConfirm 处理客户端对主机密钥挑战的确认或拒绝。
func (a *App) handleHostKeyConfirm(st *connState, data []byte) {
	var m HostKeyConfirmMessage
	if pe := decodeJSON(data, &m); pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	st.mu.Lock()
	p := st.pending
	st.mu.Unlock()
	if p == nil || m.Fingerprint == "" || p.fingerprint != m.Fingerprint {
		st.ws.sendError(codeInvalidRequest, "no matching host key challenge")
		return
	}
	select {
	case p.decision <- m.Accept:
	default:
		st.ws.sendError(codeInvalidRequest, "host key challenge already answered")
	}
}

// handleInput 处理终端输入：转发到会话输入队列并更新活动时间。
func (a *App) handleInput(st *connState, data []byte) {
	var m InputMessage
	if pe := decodeJSON(data, &m); pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	if m.Data == "" {
		return
	}
	st.mu.Lock()
	s := st.session
	st.mu.Unlock()
	if s == nil {
		st.ws.sendError(codeInvalidRequest, "not connected")
		return
	}
	s.touch()
	payload := []byte(m.Data)
	select {
	case s.inputCh <- payload:
	case <-s.done:
	default:
		st.ws.sendError(codeInvalidRequest, "input buffer full")
	}
}

// handleResize 处理终端窗口尺寸变化并通知 SSH 会话（window-change）。
func (a *App) handleResize(st *connState, data []byte) {
	var m ResizeMessage
	if pe := decodeJSON(data, &m); pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	cols, rows, pe := normalizeSize(m.Cols, m.Rows, false)
	if pe != nil {
		st.ws.sendError(pe.Code, pe.Message)
		return
	}
	st.mu.Lock()
	s := st.session
	st.mu.Unlock()
	if s == nil {
		st.ws.sendError(codeInvalidRequest, "not connected")
		return
	}
	s.touch()
	if err := s.sshSession.WindowChange(rows, cols); err != nil {
		st.mu.Lock()
		still := st.session == s
		st.mu.Unlock()
		if still {
			st.ws.sendError(codeInternal, "resize failed")
		}
	}
}

// handleDisconnect 处理客户端主动断开：发送 closed(client-disconnect) 并清理会话。
func (a *App) handleDisconnect(st *connState) {
	st.mu.Lock()
	s := st.session
	p := st.pending
	st.mu.Unlock()
	if s != nil {
		a.finishSession(s, "", "client-disconnect", true)
		return
	}
	// 未建立会话（可能仍在握手/等待主机密钥确认）：取消连接并通知关闭。
	st.mu.Lock()
	cancel := st.cancelConnect
	st.cancelConnect = nil
	st.pending = nil
	st.connecting = false
	slot := st.slotHeld
	st.slotHeld = false
	st.mu.Unlock()
	if p != nil {
		select {
		case p.decision <- false:
		default:
		}
	}
	if cancel != nil {
		cancel()
	}
	if slot {
		a.releaseSlot()
	}
	_ = st.ws.sendServer(ServerMessage{Type: "closed", Reason: "client-disconnect"})
}

// finishSession 结束一个活动会话并清理 SSH 资源、槽位与连接状态（幂等）。
// notify 为 true 且连接未关闭时，先按需发送 error，再发送 closed(reason)。
func (a *App) finishSession(s *activeSession, errCode, closedReason string, notify bool) {
	s.finishOnce.Do(func() {
		close(s.done)
		_ = s.sshSession.Close()
		_ = s.client.Close()
		if s.ownsSlot {
			a.releaseSlot()
		}
		s.st.mu.Lock()
		if s.st.session == s {
			s.st.session = nil
		}
		closed := s.st.closed
		s.st.mu.Unlock()
		if notify && !closed {
			if errCode != "" {
				s.st.ws.sendError(errCode, codeMessage(errCode))
			}
			if closedReason != "" {
				_ = s.st.ws.sendServer(ServerMessage{Type: "closed", Reason: closedReason})
			}
		}
	})
}

// monitorSession 监控会话的 SSH 正常/异常退出与空闲超时。
// 一旦触发即调用 finishSession 清理并通知客户端；会话结束时 goroutine 自动退出。
func (a *App) monitorSession(s *activeSession) {
	waitCh := make(chan error, 1)
	go func() { waitCh <- s.sshSession.Wait() }()
	idle := a.cfg.IdleTimeout
	tick := idle / 4
	if tick > time.Second {
		tick = time.Second
	}
	if tick < 5*time.Millisecond {
		tick = 5 * time.Millisecond
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-waitCh:
			a.finishSession(s, "", "remote-exit", true)
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, s.lastActive.Load())) >= idle {
				a.finishSession(s, codeSessionTimeout, "idle-timeout", true)
				return
			}
		}
	}
}

// shutdown 在 WebSocket 连接结束时清理握手尝试、等待中的主机密钥确认与活动会话。
// 可重复调用；连接关闭后不再向客户端发送状态消息。
func (st *connState) shutdown() {
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return
	}
	st.closed = true
	cancel := st.cancelConnect
	st.cancelConnect = nil
	p := st.pending
	st.pending = nil
	s := st.session
	st.session = nil
	st.connecting = false
	slot := st.slotHeld
	st.slotHeld = false
	st.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if p != nil {
		select {
		case p.decision <- false:
		default:
		}
	}
	if slot {
		st.app.releaseSlot()
	}
	if s != nil {
		st.app.finishSession(s, "", "", false)
	}
}
