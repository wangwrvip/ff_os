package ubuntu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"osdir/internal/platform"
)

// Options 配置 Ubuntu 平台适配器（所有字段可选）。
type Options struct {
	// Runner 命令执行器；nil 时使用 os/exec 实现。
	Runner CommandRunner
	// FSRoot 文件系统根前缀，仅用于测试注入 /proc、/sys、/etc fixture；空表示真实根。
	FSRoot string
	// MountBases 允许挂载/卸载的挂载点父目录白名单；空时默认 ["/mnt", "/media"]。
	MountBases []string
	// Now 时钟函数；nil 时使用 time.Now（当前实现未使用，保留给后续审计/超时扩展）。
	Now func() time.Time
}

// Provider 实现 platform.Provider 的 Ubuntu/Linux 版本。
type Provider struct {
	runner     CommandRunner
	fsRoot     string
	mountBases []string
	now        func() time.Time
	// lookPath 可在测试中替换，用于模拟系统是否安装 nmcli。
	lookPath func(string) (string, error)
}

// 编译期断言：*Provider 必须实现 platform.Provider。
var _ platform.Provider = (*Provider)(nil)

// New 构造 Ubuntu 平台适配器，填充默认 Runner、时钟与挂载点白名单。
func New(opts Options) *Provider {
	runner := opts.Runner
	if runner == nil {
		runner = execRunner{}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	bases := opts.MountBases
	if len(bases) == 0 {
		bases = []string{"/mnt", "/media"}
	}
	normalized := make([]string, 0, len(bases))
	for _, base := range bases {
		if base == "" || !filepath.IsAbs(base) {
			continue
		}
		normalized = append(normalized, filepath.Clean(base))
	}
	return &Provider{
		runner:     runner,
		fsRoot:     opts.FSRoot,
		mountBases: normalized,
		now:        now,
		lookPath:   exec.LookPath,
	}
}

// hostPath 把绝对系统路径映射到 FSRoot 下；FSRoot 为空或 "/" 时原样返回。
func (p *Provider) hostPath(abs string) string {
	if p.fsRoot == "" || p.fsRoot == "/" {
		return abs
	}
	return filepath.Join(p.fsRoot, abs)
}

// readTrimmed 读取文本文件并去掉首尾空白；读取失败返回空串（调用方按缺失处理）。
func readTrimmed(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
