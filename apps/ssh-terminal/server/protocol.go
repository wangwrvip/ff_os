package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// 应用内 WebSocket 协议常量（v1）。
const (
	protoVersion     = 1
	maxMessageBytes  = 64 << 10
	maxTerminalCols  = 1000
	maxTerminalRows  = 1000
	maxUsernameBytes = 64
	maxHostBytes     = 253
	maxPasswordBytes = 2048
	maxKeyBytes      = 64 << 10
)

// 协议错误码（与详细设计及前端提示对应）。
const (
	codeInvalidRequest  = "SSH_INVALID_REQUEST"
	codeInvalidTarget   = "SSH_INVALID_TARGET"
	codeInvalidAuth     = "SSH_INVALID_AUTH"
	codeHostKeyChanged  = "SSH_HOST_KEY_CHANGED"
	codeHostKeyRejected = "SSH_HOST_KEY_REJECTED"
	codeDialFailed      = "SSH_DIAL_FAILED"
	codeAuthFailed      = "SSH_AUTH_FAILED"
	codeSessionLimit    = "SSH_SESSION_LIMIT"
	codeSessionTimeout  = "SSH_SESSION_TIMEOUT"
	codeInternal        = "SSH_INTERNAL"
)

// codeMessage 返回错误码对应的通用可读消息（不包含任何凭据或服务端细节）。
func codeMessage(code string) string {
	switch code {
	case codeInvalidRequest:
		return "请求格式或参数无效"
	case codeInvalidTarget:
		return "目标主机、端口或用户名无效"
	case codeInvalidAuth:
		return "认证参数无效"
	case codeHostKeyChanged:
		return "主机密钥已变化，连接被拒绝"
	case codeHostKeyRejected:
		return "主机密钥未被接受"
	case codeDialFailed:
		return "无法连接 SSH 服务"
	case codeAuthFailed:
		return "SSH 认证失败"
	case codeSessionLimit:
		return "并发会话数已达上限"
	case codeSessionTimeout:
		return "会话空闲超时"
	case codeInternal:
		return "应用内部错误"
	default:
		return "未知错误"
	}
}

// clientEnvelope 是所有客户端消息共有的头部字段。
type clientEnvelope struct {
	Type string `json:"type"`
	V    int    `json:"v"`
}

// TargetSpec 是连接目标：mode 为 local/remote；host/port/username。
type TargetSpec struct {
	Mode     string `json:"mode"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
}

// AuthSpec 是认证参数（仅内存使用，不落盘、不写日志）。
type AuthSpec struct {
	Method     string `json:"method"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

// ConnectMessage 是客户端 connect 消息。
type ConnectMessage struct {
	Type   string     `json:"type"`
	V      int        `json:"v"`
	Target TargetSpec `json:"target"`
	Auth   AuthSpec   `json:"auth"`
	Cols   int        `json:"cols"`
	Rows   int        `json:"rows"`
}

// HostKeyConfirmMessage 是客户端对 hostkey-challenge 的确认/拒绝。
type HostKeyConfirmMessage struct {
	Type        string `json:"type"`
	V           int    `json:"v"`
	Fingerprint string `json:"fingerprint"`
	Accept      bool   `json:"accept"`
}

// InputMessage 是客户端终端输入。
type InputMessage struct {
	Type string `json:"type"`
	V    int    `json:"v"`
	Data string `json:"data"`
}

// ResizeMessage 是客户端窗口尺寸变化。
type ResizeMessage struct {
	Type string `json:"type"`
	V    int    `json:"v"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// ServerMessage 是服务端统一消息结构（按 Type 使用对应字段，omitempty 减少冗余）。
type ServerMessage struct {
	Type        string `json:"type"`
	V           int    `json:"v"`
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
	Username    string `json:"username,omitempty"`
	Algorithm   string `json:"algorithm,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Changed     *bool  `json:"changed,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	Data        string `json:"data,omitempty"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// protoError 是带语义错误码的协议/校验错误。
type protoError struct {
	Code    string
	Message string
}

// Error 实现 error 接口。
func (e *protoError) Error() string { return e.Code + ": " + e.Message }

// newProtoError 构造使用标准消息的协议错误。
func newProtoError(code string) *protoError {
	return &protoError{Code: code, Message: codeMessage(code)}
}

// checkVersion 校验协议版本必须为 1。
func checkVersion(v int) *protoError {
	if v != protoVersion {
		return &protoError{Code: codeInvalidRequest, Message: "unsupported protocol version"}
	}
	return nil
}

// normalizedTarget 是校验并规范化后的连接目标（Host 已去除 IPv6 方括号）。
type normalizedTarget struct {
	Mode     string
	Host     string
	Port     int
	Username string
}

// normalizeTarget 校验并规范化连接目标：
// - mode 仅允许 local/remote；
// - local 模式 host 为空默认 127.0.0.1、port 为 0 默认 22；remote 必须显式提供 host 与 port；
// - host 仅允许主机名或 IP 字面量（禁止空白/控制字符/路径/`@`）；
// - port 必须在 1-65535；username 非空、≤64 字节且不含控制字符。
func normalizeTarget(t TargetSpec) (normalizedTarget, *protoError) {
	out := normalizedTarget{Mode: t.Mode, Host: t.Host, Port: t.Port, Username: t.Username}
	if t.Mode != "local" && t.Mode != "remote" {
		return normalizedTarget{}, newProtoError(codeInvalidTarget)
	}
	if t.Mode == "local" {
		if out.Host == "" {
			out.Host = "127.0.0.1"
		}
		if out.Port == 0 {
			out.Port = 22
		}
	} else if out.Host == "" || out.Port == 0 {
		return normalizedTarget{}, newProtoError(codeInvalidTarget)
	}
	host, ok := normalizeHost(out.Host)
	if !ok {
		return normalizedTarget{}, newProtoError(codeInvalidTarget)
	}
	out.Host = host
	if out.Port < 1 || out.Port > 65535 {
		return normalizedTarget{}, newProtoError(codeInvalidTarget)
	}
	if !validUsername(out.Username) {
		return normalizedTarget{}, newProtoError(codeInvalidTarget)
	}
	return out, nil
}

// normalizeHost 校验主机名/IP 并返回可拨号的规范形式（IPv6 去掉方括号）。
func normalizeHost(host string) (string, bool) {
	if host == "" || len(host) > maxHostBytes {
		return "", false
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == utf8.RuneError {
			return "", false
		}
	}
	if strings.ContainsAny(host, "/\\@?#,;\"'<>|") {
		return "", false
	}
	// IPv6 字面量（可能带方括号）。
	trimmed := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if strings.Contains(host, "[") || strings.Contains(host, "]") {
		if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
			return "", false
		}
		if net.ParseIP(trimmed) == nil || !strings.Contains(trimmed, ":") {
			return "", false
		}
		return trimmed, true
	}
	if ip := net.ParseIP(host); ip != nil {
		return host, true
	}
	// 主机名：仅字母数字、点、连字符、下划线；各标签非空且不以连字符开头/结尾。
	if strings.Contains(host, ":") {
		return "", false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, r := range label {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
				return "", false
			}
		}
	}
	return host, true
}

// validUsername 校验 SSH 用户名：非空、≤64 字节、不含控制字符。
func validUsername(u string) bool {
	if u == "" || len(u) > maxUsernameBytes {
		return false
	}
	for _, r := range u {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}

// normalizeSize 校验终端列/行数；allowZero 为 true 时 0 使用默认 80x24。
// 返回规范化后的 cols/rows 或 SSH_INVALID_REQUEST。
func normalizeSize(cols, rows int, allowZero bool) (int, int, *protoError) {
	if allowZero {
		if cols == 0 {
			cols = 80
		}
		if rows == 0 {
			rows = 24
		}
	}
	if cols < 1 || cols > maxTerminalCols || rows < 1 || rows > maxTerminalRows {
		return 0, 0, &protoError{Code: codeInvalidRequest, Message: "invalid terminal size"}
	}
	return cols, rows, nil
}

// buildAuthMethod 校验认证字段并构造 SSH 认证方法。
// 缺少/不支持的认证方式返回 SSH_INVALID_AUTH；私钥格式错误、加密密钥口令错误
// 返回 SSH_AUTH_FAILED，错误消息固定且不包含任何密钥/口令内容。
func buildAuthMethod(a AuthSpec) (ssh.AuthMethod, *protoError) {
	switch a.Method {
	case "password":
		if a.Password == "" || len(a.Password) > maxPasswordBytes {
			return nil, newProtoError(codeInvalidAuth)
		}
		return ssh.Password(a.Password), nil
	case "privateKey":
		if a.PrivateKey == "" || len(a.PrivateKey) > maxKeyBytes {
			return nil, newProtoError(codeInvalidAuth)
		}
		pemBytes := []byte(a.PrivateKey)
		var (
			signer ssh.Signer
			err    error
		)
		if a.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(a.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(pemBytes)
		}
		if err != nil {
			// 绝不把解析错误（可能包含提示细节）返回给客户端或写入日志。
			return nil, newProtoError(codeAuthFailed)
		}
		return ssh.PublicKeys(signer), nil
	default:
		return nil, newProtoError(codeInvalidAuth)
	}
}

// classifySSHHandshakeError 将 SSH 握手/认证失败映射为协议错误码。
// HostKey 回调哨兵错误优先；其余包含 unable to authenticate 的视为认证失败，否则拨号失败。
func classifySSHHandshakeError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errHostKeyChanged):
		return codeHostKeyChanged
	case errors.Is(err, errHostKeyRejected):
		return codeHostKeyRejected
	case errors.Is(err, errHostKeyAborted):
		return codeDialFailed
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unable to authenticate") ||
		strings.Contains(msg, "no supported methods remain") ||
		strings.Contains(msg, "authentication failed") {
		return codeAuthFailed
	}
	return codeDialFailed
}

// decodeJSON 解析客户端 JSON；失败返回通用协议错误（不暴露解析细节）。
func decodeJSON(data []byte, v any) *protoError {
	if err := json.Unmarshal(data, v); err != nil {
		return &protoError{Code: codeInvalidRequest, Message: "invalid json message"}
	}
	return nil
}

// formatAddr 返回 host:port 字符串（用于 SSH 拨号与错误定位，不含凭据）。
func formatAddr(host string, port int) string {
	return net.JoinHostPort(host, fmt.Sprintf("%d", port))
}
