// Package apps 实现应用包 manifest 校验、安全解压、systemd 生命周期管理与安装/卸载/授权。
package apps

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// 应用相关错误哨兵；HTTP 层据此映射状态码与语义错误码。
var (
	// ErrInvalid manifest 或参数不合法。
	ErrInvalid = errors.New("invalid app")
	// ErrPackageInvalid 应用包损坏、缺文件、含非法成员或超限。
	ErrPackageInvalid = errors.New("invalid app package")
	// ErrCommandInvalid 服务命令包含非法参数（绝对路径、空白/控制字符等）。
	ErrCommandInvalid = errors.New("invalid app command")
	// ErrAlreadyExists 应用 id 已安装。
	ErrAlreadyExists = errors.New("app already exists")
	// ErrNotFound 应用不存在。
	ErrNotFound = errors.New("app not found")
	// ErrForbidden 当前用户无权访问该应用。
	ErrForbidden = errors.New("forbidden")
	// ErrNoService 对静态应用调用启停/日志等仅服务应用支持的操作。
	ErrNoService = errors.New("app has no service")
)

// appIDPattern 是 manifest id 的合法格式：小写字母数字、点、连字符，首尾必须字母数字。
var appIDPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,62}[a-z0-9])?$`)

// PermissionDocker 表示应用需要访问宿主机 Docker daemon（/var/run/docker.sock）。
// 声明该权限的应用安装后会被加入 docker 组，仅 schemaVersion 2 的带服务应用允许声明。
const PermissionDocker = "docker"

// PermissionRoot 表示应用需要以 root 身份运行服务进程（官方应用或客户特殊需求应用）。
// 声明该权限的应用 systemd 单元不设置 User=，由 systemd 以 root 启动，从而可创建 TUN 设备、
// 配置路由与 DNS；仅 schemaVersion 2 的带服务应用允许声明，且安装前需通过 root 前置校验。
const PermissionRoot = "root"

// knownPermissions 是当前支持的应用权限白名单；manifest 中出现的权限必须属于该集合。
var knownPermissions = map[string]struct{}{
	PermissionDocker: {},
	PermissionRoot:   {},
}

// Manifest 是 manifest.json 的完整结构。
type Manifest struct {
	SchemaVersion int      `json:"schemaVersion"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Description   string   `json:"description"`
	Icon          string   `json:"icon"`
	Publisher     string   `json:"publisher"`
	Homepage      string   `json:"homepage,omitempty"`
	Trust         string   `json:"trust"`
	Entry         Entry    `json:"entry"`
	Service       *Service `json:"service,omitempty"`
	// Permissions 是应用声明的特权权限列表（如 ["docker"]）。
	// 仅 schemaVersion 2 允许；v1 出现任何权限均视为非法；空切片等同于未声明。
	Permissions []string `json:"permissions,omitempty"`
}

// Entry 描述桌面入口方式：iframe（窗口内打开）或 url（新标签打开）；Path 为应用内路径。
type Entry struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

// Service 描述服务应用的启动命令与上游类型。
type Service struct {
	Command  []string `json:"command"`
	Upstream Upstream `json:"upstream"`
}

// Upstream 描述应用后端上游类型：unix（默认）或 tcp。
type Upstream struct {
	Kind string `json:"kind"`
}

// ParseManifest 解析 manifest.json 并填充默认值后校验。
// 默认值：entry.path 为空时设为 "/"；service.upstream.kind 为空时设为 "unix"。
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	// 与 JSON Schema additionalProperties=false 对齐：拒绝未知字段，避免拼写错误被静默忽略。
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%w: parse manifest: %v", ErrInvalid, err)
	}
	if m.Entry.Path == "" {
		m.Entry.Path = "/"
	}
	if m.Service != nil && m.Service.Upstream.Kind == "" {
		m.Service.Upstream.Kind = "unix"
	}
	if err := ValidateManifest(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// ValidateManifest 校验 manifest 全部字段规则；不合法返回带哨兵的说明错误。
func ValidateManifest(m Manifest) error {
	// 目前仅支持 schemaVersion 1（基础契约）与 2（支持 permissions 声明）。
	if m.SchemaVersion != 1 && m.SchemaVersion != 2 {
		return fmt.Errorf("%w: schemaVersion must be 1 or 2", ErrInvalid)
	}
	// v1 契约不允许声明任何扩展权限，避免旧版本 manifest 被静默赋予特权。
	if m.SchemaVersion == 1 && len(m.Permissions) > 0 {
		return fmt.Errorf("%w: permissions require schemaVersion 2", ErrInvalid)
	}
	// 权限校验：v2 中权限必须属于白名单、不可重复，且声明权限的应用必须带 service
	// （静态应用没有运行进程，不应授予宿主机特权）。空切片按未声明处理。
	if len(m.Permissions) > 0 {
		if m.Service == nil {
			return fmt.Errorf("%w: permissions require service", ErrInvalid)
		}
		seen := make(map[string]struct{}, len(m.Permissions))
		for _, p := range m.Permissions {
			if _, ok := knownPermissions[p]; !ok {
				return fmt.Errorf("%w: unknown permission %q", ErrInvalid, p)
			}
			if _, dup := seen[p]; dup {
				return fmt.Errorf("%w: duplicate permission %q", ErrInvalid, p)
			}
			seen[p] = struct{}{}
		}
	}
	if !appIDPattern.MatchString(m.ID) {
		return fmt.Errorf("%w: invalid app id %q", ErrInvalid, m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("%w: version is required", ErrInvalid)
	}
	if strings.TrimSpace(m.Icon) == "" {
		return fmt.Errorf("%w: icon is required", ErrInvalid)
	}
	if strings.HasPrefix(m.Icon, "/") || strings.Contains(m.Icon, "..") || strings.ContainsAny(m.Icon, "\x00\\") {
		return fmt.Errorf("%w: icon must be a relative path without ..", ErrInvalid)
	}
	if m.Entry.Type != "iframe" && m.Entry.Type != "url" {
		return fmt.Errorf("%w: entry.type must be iframe or url", ErrInvalid)
	}
	if err := validateEntryPath(m.Entry.Path); err != nil {
		return err
	}
	if m.Trust != "" && m.Trust != "trusted" {
		return fmt.Errorf("%w: trust must be trusted", ErrInvalid)
	}
	if m.Service != nil {
		if len(m.Service.Command) == 0 {
			return fmt.Errorf("%w: service.command must not be empty", ErrCommandInvalid)
		}
		exec := m.Service.Command[0]
		if exec == "" || filepath.IsAbs(exec) || strings.HasPrefix(exec, "/") ||
			strings.Contains(exec, "..") {
			return fmt.Errorf("%w: service.command[0] must be a relative executable path", ErrCommandInvalid)
		}
		for _, arg := range m.Service.Command {
			if arg == "" {
				return fmt.Errorf("%w: empty command argument", ErrCommandInvalid)
			}
			for _, r := range arg {
				if unicode.IsSpace(r) || r < 0x20 || r == 0x7f {
					return fmt.Errorf("%w: command argument contains whitespace or control characters", ErrCommandInvalid)
				}
			}
		}
		switch m.Service.Upstream.Kind {
		case "", "unix", "tcp":
		default:
			return fmt.Errorf("%w: upstream.kind must be unix or tcp", ErrInvalid)
		}
	}
	return nil
}

// validateEntryPath 校验入口路径：空串表示默认 "/"，否则必须以 / 开头且不含 ..。
func validateEntryPath(path string) error {
	if path == "" {
		return nil
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsRune(path, 0) {
		return fmt.Errorf("%w: entry.path must start with / and must not contain ..", ErrInvalid)
	}
	return nil
}
