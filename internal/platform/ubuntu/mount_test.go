package ubuntu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"osdir/internal/platform"
)

// TestMountAndUnmountValidation 验证设备路径、挂载点范围、路径穿越与符号链接逃逸防护。
func TestMountAndUnmountValidation(t *testing.T) {
	base := t.TempDir()
	inside := filepath.Join(base, "usb")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	escape := filepath.Join(base, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	p := New(Options{Runner: runner, MountBases: []string{base}})
	ctx := context.Background()

	// 合法挂载：调用 mount 且 argv 正确。
	if err := p.Mount(ctx, "/dev/sdb1", inside); err != nil {
		t.Fatalf("Mount valid: %v", err)
	}
	if len(runner.calls) != 1 || runner.calls[0].name != "mount" ||
		strings.Join(runner.calls[0].args, " ") != "/dev/sdb1 "+inside {
		t.Fatalf("mount call = %+v", runner.calls)
	}

	invalidMounts := []struct {
		name, device, mountpoint string
	}{
		{"device no /dev/", "sdb1", inside},
		{"device traversal", "/dev/../etc/passwd", inside},
		{"empty device", "/dev/", inside},
		{"mountpoint contains ..", "/dev/sdb1", inside + "/../usb"},
		{"mountpoint outside", "/dev/sdb1", outside},
		{"symlink escape", "/dev/sdb1", escape},
		{"mountpoint missing", "/dev/sdb1", filepath.Join(base, "missing")},
	}
	for _, tc := range invalidMounts {
		err := p.Mount(ctx, tc.device, tc.mountpoint)
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		if !errors.Is(err, platform.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
	}
	if len(runner.calls) != 1 {
		t.Errorf("invalid mounts should not invoke runner, calls = %+v", runner.calls)
	}

	// 合法卸载。
	if err := p.Unmount(ctx, inside); err != nil {
		t.Fatalf("Unmount valid: %v", err)
	}
	if len(runner.calls) != 2 || runner.calls[1].name != "umount" ||
		strings.Join(runner.calls[1].args, " ") != inside {
		t.Fatalf("umount call = %+v", runner.calls)
	}
	for _, mp := range []string{outside, escape, inside + "/../usb", ""} {
		err := p.Unmount(ctx, mp)
		if err == nil || !errors.Is(err, platform.ErrInvalid) {
			t.Errorf("Unmount(%q) err = %v, want ErrInvalid", mp, err)
		}
	}
}

// TestMountCommandFailure 验证 mount 命令失败返回内部错误而不是参数错误。
func TestMountCommandFailure(t *testing.T) {
	base := t.TempDir()
	inside := filepath.Join(base, "usb")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{respond: func(string, []string) ([]byte, error) {
		return nil, errors.New("mount: permission denied")
	}}
	p := New(Options{Runner: runner, MountBases: []string{base}})
	err := p.Mount(context.Background(), "/dev/sdb1", inside)
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, platform.ErrInvalid) {
		t.Errorf("command failure should not be ErrInvalid: %v", err)
	}
}
