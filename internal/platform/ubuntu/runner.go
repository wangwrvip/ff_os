// Package ubuntu 提供 platform.Provider 的 Ubuntu/Linux 实现。
// 所有外部命令通过 CommandRunner 执行（exec.CommandContext，禁止 shell），
// 文件读取支持 FSRoot 前缀以便在测试中注入 sysfs/proc 等 fixture。
package ubuntu

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// CommandRunner 抽象外部命令执行（禁止 shell），便于测试注入调用记录。
type CommandRunner interface {
	// Run 执行指定程序及参数并返回合并后的输出；退出码非 0 时返回错误。
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// execRunner 是基于 os/exec 的默认实现。
type execRunner struct{}

// Run 执行命令并合并 stdout/stderr；失败时在错误中附带命令与输出片段。
func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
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
