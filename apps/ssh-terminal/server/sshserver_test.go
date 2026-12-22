package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// testSSHServer 是测试用内存 SSH 服务器：
// 支持密码/公钥认证、可热替换主机密钥、PTY/window-change 记录，以及 shell 回显。
type testSSHServer struct {
	t            *testing.T
	ln           net.Listener
	mu           sync.Mutex
	signer       ssh.Signer
	user         string
	password     string
	authorized   map[string]bool
	conns        map[net.Conn]struct{}
	closed       bool
	active       atomic.Int32
	resizeEvents chan [2]int
	shellInputs  atomic.Int64
}

// newTestSSHServer 启动监听 127.0.0.1:0 的测试 SSH 服务器。
// user/password 为可登录的密码账号；公钥默认未授权，可通过 authorizeKey 添加。
// 主机密钥由 newHostSigner 生成，可通过 setSigner 热替换以测试密钥变化。
func newTestSSHServer(t *testing.T, user, password string) *testSSHServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen test ssh: %v", err)
	}
	s := &testSSHServer{
		t:            t,
		ln:           ln,
		signer:       newHostSigner(t),
		user:         user,
		password:     password,
		authorized:   map[string]bool{},
		conns:        map[net.Conn]struct{}{},
		resizeEvents: make(chan [2]int, 32),
	}
	go s.acceptLoop()
	t.Cleanup(s.Close)
	return s
}

// newHostSigner 生成一个 ed25519 SSH 主机密钥签名器。
func newHostSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	return signer
}

// setSigner 热替换后续新连接使用的主机密钥。
func (s *testSSHServer) setSigner(signer ssh.Signer) {
	s.mu.Lock()
	s.signer = signer
	s.mu.Unlock()
}

// authorizeKey 授权一个客户端公钥。
func (s *testSSHServer) authorizeKey(pub ssh.PublicKey) {
	s.mu.Lock()
	s.authorized[string(pub.Marshal())] = true
	s.mu.Unlock()
}

// port 返回监听端口。
func (s *testSSHServer) port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

// Close 关闭监听与全部活动连接。
func (s *testSSHServer) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	_ = s.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
}

// acceptLoop 接收 TCP 连接并为每个连接启动 SSH 处理。
func (s *testSSHServer) acceptLoop() {
	for {
		nc, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = nc.Close()
			return
		}
		s.conns[nc] = struct{}{}
		s.active.Add(1)
		s.mu.Unlock()
		go s.handleConn(nc)
	}
}

// handleConn 执行 SSH 服务端握手、认证与 channel 分发。
func (s *testSSHServer) handleConn(nc net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, nc)
		s.mu.Unlock()
		_ = nc.Close()
		s.active.Add(-1)
	}()
	s.mu.Lock()
	signer := s.signer
	user, password := s.user, s.password
	authorized := make(map[string]bool, len(s.authorized))
	for k, v := range s.authorized {
		authorized[k] = v
	}
	s.mu.Unlock()
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == user && password != "" && string(pass) == password {
				return nil, nil
			}
			return nil, errTestAuth
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == user && authorized[string(key.Marshal())] {
				return nil, nil
			}
			return nil, errTestAuth
		},
	}
	cfg.AddHostKey(signer)
	sc, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, chReqs)
	}
}

// errTestAuth 是测试服务器认证失败错误（不包含凭据）。
var errTestAuth = &testAuthError{}

// testAuthError 实现 error 接口。
type testAuthError struct{}

// Error 返回固定认证失败文本。
func (*testAuthError) Error() string { return "test auth failed" }

// ptyRequest 对应 pty-req 负载（SSH 字符串 + uint32 字段）。
type ptyRequest struct {
	Term         string
	Columns      uint32
	Rows         uint32
	WidthPixels  uint32
	HeightPixels uint32
	Modes        string
}

// windowChangeRequest 对应 window-change 负载。
type windowChangeRequest struct {
	Columns uint32
	Rows    uint32
	Width   uint32
	Height  uint32
}

// handleSession 处理 session channel 的请求：PTY、window-change 与 shell 回显。
func (s *testSSHServer) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	var shellStarted bool
	defer func() {
		if !shellStarted {
			_ = ch.Close()
		}
	}()
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			var p ptyRequest
			if err := ssh.Unmarshal(req.Payload, &p); err == nil {
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
			} else if req.WantReply {
				_ = req.Reply(false, nil)
			}
		case "window-change":
			var w windowChangeRequest
			if err := ssh.Unmarshal(req.Payload, &w); err == nil {
				select {
				case s.resizeEvents <- [2]int{int(w.Columns), int(w.Rows)}:
				default:
				}
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
			} else if req.WantReply {
				_ = req.Reply(false, nil)
			}
		case "env":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "shell":
			if shellStarted {
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				continue
			}
			shellStarted = true
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			go s.runEchoShell(ch)
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

// runEchoShell 回显客户端输入；收到包含 exit 的输入或 EOF 时关闭 channel。
func (s *testSSHServer) runEchoShell(ch ssh.Channel) {
	defer ch.Close()
	buf := make([]byte, 4096)
	for {
		n, err := ch.Read(buf)
		if n > 0 {
			s.shellInputs.Add(1)
			data := append([]byte(nil), buf[:n]...)
			if strings.Contains(string(data), "exit") {
				_, _ = ch.Write([]byte("bye\r\n"))
				return
			}
			if _, werr := ch.Write(data); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// waitResize 等待测试服务器收到指定 cols/rows 的 window-change。
func (s *testSSHServer) waitResize(t *testing.T, wantCols, wantRows int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-s.resizeEvents:
			if ev[0] == wantCols && ev[1] == wantRows {
				return
			}
		case <-deadline:
			t.Fatalf("resize event %dx%d not received", wantCols, wantRows)
		}
	}
}

// clientKey 是测试客户端密钥材料（含明文与带 passphrase 加密的 PEM）。
type clientKey struct {
	signer     ssh.Signer
	plainPEM   string
	encPEM     string
	passphrase string
}

// newClientKey 生成 ed25519 客户端密钥及明文/加密两种 PEM 编码。
func newClientKey(t *testing.T) clientKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("new client signer: %v", err)
	}
	plainBlock, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	pass := "test-key-passphrase"
	encBlock, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(pass))
	if err != nil {
		t.Fatalf("marshal encrypted key: %v", err)
	}
	return clientKey{
		signer:     signer,
		plainPEM:   string(pem.EncodeToMemory(plainBlock)),
		encPEM:     string(pem.EncodeToMemory(encBlock)),
		passphrase: pass,
	}
}
