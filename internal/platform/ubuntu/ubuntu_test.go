package ubuntu

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// runCall 记录一次命令调用，供测试断言 argv（禁止 shell）。
type runCall struct {
	name string
	args []string
}

// fakeRunner 是测试用 CommandRunner：记录调用并按回调返回结果。
type fakeRunner struct {
	calls   []runCall
	respond func(name string, args []string) ([]byte, error)
}

// Run 实现 CommandRunner 接口。
func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	copied := append([]string(nil), args...)
	f.calls = append(f.calls, runCall{name: name, args: copied})
	if f.respond != nil {
		return f.respond(name, copied)
	}
	return nil, nil
}

// writeFixture 在 root 下创建文件（自动建父目录），返回绝对路径。
func writeFixture(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir fixture dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", rel, err)
	}
	return path
}
