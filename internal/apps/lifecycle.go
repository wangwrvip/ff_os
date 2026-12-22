package apps

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Lifecycle 抽象应用 systemd 单元的生命周期操作，便于测试注入 fake。
type Lifecycle interface {
	// DaemonReload 执行 systemctl daemon-reload。
	DaemonReload(ctx context.Context) error
	// Enable 启用开机自启（systemctl enable，不改变当前运行状态）。
	Enable(ctx context.Context, unit string) error
	// Start 启动单元。
	Start(ctx context.Context, unit string) error
	// Stop 停止单元。
	Stop(ctx context.Context, unit string) error
	// Restart 重启单元。
	Restart(ctx context.Context, unit string) error
	// Disable 禁用开机自启（systemctl disable，不改变当前运行状态）。
	Disable(ctx context.Context, unit string) error
	// IsActive 返回单元当前是否处于 active 状态。
	IsActive(ctx context.Context, unit string) (bool, error)
	// Logs 返回单元最近 lines 行日志文本。
	Logs(ctx context.Context, unit string, lines int) (string, error)
}

// Runner 抽象外部命令执行（禁止 shell），便于测试注入。
type Runner interface {
	// Run 执行 name 及参数并返回输出；退出码非 0 时返回错误。
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// OSRunner 是基于 os/exec 的默认 Runner 实现。
type OSRunner struct{}

// Run 通过 exec.CommandContext 执行命令并合并 stdout/stderr。
func (OSRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
		}
		return out, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

// systemdLifecycle 通过 systemctl/journalctl 管理单元。
type systemdLifecycle struct {
	runner Runner
}

// NewSystemdLifecycle 创建 systemd 生命周期实现；runner 为 nil 时使用 OSRunner。
func NewSystemdLifecycle(runner Runner) Lifecycle {
	if runner == nil {
		runner = OSRunner{}
	}
	return &systemdLifecycle{runner: runner}
}

// DaemonReload 执行 systemctl daemon-reload。
func (s *systemdLifecycle) DaemonReload(ctx context.Context) error {
	_, err := s.runner.Run(ctx, "systemctl", "daemon-reload")
	return err
}

// Enable 执行 systemctl enable --now <unit>。
func (s *systemdLifecycle) Enable(ctx context.Context, unit string) error {
	_, err := s.runner.Run(ctx, "systemctl", "enable", unit)
	return err
}

// Start 执行 systemctl start <unit>。
func (s *systemdLifecycle) Start(ctx context.Context, unit string) error {
	_, err := s.runner.Run(ctx, "systemctl", "start", unit)
	return err
}

// Stop 执行 systemctl stop <unit>。
func (s *systemdLifecycle) Stop(ctx context.Context, unit string) error {
	_, err := s.runner.Run(ctx, "systemctl", "stop", unit)
	return err
}

// Restart 执行 systemctl restart <unit>。
func (s *systemdLifecycle) Restart(ctx context.Context, unit string) error {
	_, err := s.runner.Run(ctx, "systemctl", "restart", unit)
	return err
}

// Disable 执行 systemctl disable --now <unit>。
func (s *systemdLifecycle) Disable(ctx context.Context, unit string) error {
	_, err := s.runner.Run(ctx, "systemctl", "disable", unit)
	return err
}

// IsActive 执行 systemctl is-active <unit> 并解析 active 状态。
func (s *systemdLifecycle) IsActive(ctx context.Context, unit string) (bool, error) {
	out, err := s.runner.Run(ctx, "systemctl", "is-active", unit)
	status := strings.TrimSpace(string(out))
	if status == "active" {
		return true, nil
	}
	if err != nil && status == "" {
		return false, err
	}
	// inactive/failed/unknown 等状态视为未运行，不算错误。
	return false, nil
}

// Logs 执行 journalctl -u <unit> -n <lines> --no-pager 并返回输出文本。
func (s *systemdLifecycle) Logs(ctx context.Context, unit string, lines int) (string, error) {
	if lines <= 0 {
		lines = 200
	}
	out, err := s.runner.Run(ctx, "journalctl", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager")
	if err != nil {
		return "", err
	}
	return string(out), nil
}
