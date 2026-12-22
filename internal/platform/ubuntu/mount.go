package ubuntu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"osdir/internal/platform"
)

// Mount 校验设备路径与挂载点后执行 mount（禁止 shell，直接 argv）。
// 挂载点必须位于 Options.MountBases 白名单内，且解析符号链接后仍不得逃逸。
func (p *Provider) Mount(ctx context.Context, device, mountpoint string) error {
	if err := validateDevicePath(device); err != nil {
		return err
	}
	resolved, err := p.validateMountpoint(mountpoint)
	if err != nil {
		return err
	}
	if _, err := p.runner.Run(ctx, "mount", device, resolved); err != nil {
		return fmt.Errorf("mount %s: %w", device, err)
	}
	return nil
}

// Unmount 校验挂载点后执行 umount（禁止 shell，直接 argv）。
func (p *Provider) Unmount(ctx context.Context, mountpoint string) error {
	resolved, err := p.validateMountpoint(mountpoint)
	if err != nil {
		return err
	}
	if _, err := p.runner.Run(ctx, "umount", resolved); err != nil {
		return fmt.Errorf("umount %s: %w", mountpoint, err)
	}
	return nil
}

// validateDevicePath 只接受 /dev/ 下的规范路径，拒绝相对路径、..、NUL 与空白字符。
func validateDevicePath(device string) error {
	if !strings.HasPrefix(device, "/dev/") || len(device) <= len("/dev/") {
		return fmt.Errorf("%w: device must be under /dev/", platform.ErrInvalid)
	}
	if strings.ContainsAny(device, "\x00 \t\r\n") || filepath.Clean(device) != device {
		return fmt.Errorf("%w: invalid device path", platform.ErrInvalid)
	}
	for _, part := range strings.Split(filepath.ToSlash(device), "/") {
		if part == ".." || part == "." {
			return fmt.Errorf("%w: invalid device path", platform.ErrInvalid)
		}
	}
	return nil
}

// validateMountpoint 校验挂载点为绝对路径、无 . / .. 段、存在且为目录，
// 解析符号链接后仍位于 MountBases 白名单内；返回解析后的路径。
func (p *Provider) validateMountpoint(mountpoint string) (string, error) {
	if mountpoint == "" || !filepath.IsAbs(mountpoint) {
		return "", fmt.Errorf("%w: mountpoint must be absolute", platform.ErrInvalid)
	}
	if strings.Contains(mountpoint, "\x00") {
		return "", fmt.Errorf("%w: invalid mountpoint", platform.ErrInvalid)
	}
	for _, part := range strings.Split(filepath.ToSlash(mountpoint), "/") {
		if part == ".." || part == "." {
			return "", fmt.Errorf("%w: invalid mountpoint", platform.ErrInvalid)
		}
	}
	cleaned := filepath.Clean(mountpoint)
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", fmt.Errorf("%w: mountpoint does not exist", platform.ErrInvalid)
	}
	resolved = filepath.Clean(resolved)
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: mountpoint is not a directory", platform.ErrInvalid)
	}
	if !p.withinMountBases(resolved) {
		return "", fmt.Errorf("%w: mountpoint outside allowed bases", platform.ErrInvalid)
	}
	return resolved, nil
}

// withinMountBases 判断 path 是否等于或位于某个 MountBases 目录之下（按路径分段比较）。
func (p *Provider) withinMountBases(path string) bool {
	for _, base := range p.mountBases {
		rel, err := filepath.Rel(base, path)
		if err != nil {
			continue
		}
		if rel == "." {
			return true
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
