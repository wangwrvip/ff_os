package appdev

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// packExcludedDirs 是打包时整体跳过的目录名（任意层级均跳过）。
// 这些目录属于开发期产物或版本控制元数据，不应进入 .opkg。
var packExcludedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	".osdir-dev":   true,
}

// unbuiltPlaceholderMarker 是 init/模板为 bin/server 生成的未构建占位脚本标记；
// pack 检测到该标记时拒绝打包，避免把无法运行的服务占位符带入安装包。
const unbuiltPlaceholderMarker = "osdir-app-unbuilt-placeholder"

// Pack 校验应用目录并打包为 tar.gz 格式的 .opkg 文件。
// 规则：
// - 先执行 ValidateDir，存在错误立即失败；
// - manifest 与所有成员相对包根，不包含应用目录名前缀；
// - 跳过目录 .git、node_modules、dist、.osdir-dev，跳过 *.opkg 与输出文件自身；
// - 拒绝符号链接等非常规文件（与服务端 ExtractPackage 安全规则一致）；
// - 先写入同目录临时文件再原子重命名，失败清理临时文件；
// - bin/server 仍为未构建占位脚本时拒绝打包。
// 参数 appDir 为应用目录，output 为输出 .opkg 路径。返回错误或 nil。
func Pack(appDir, output string) error {
	if strings.TrimSpace(output) == "" {
		return errors.New("output path is required")
	}
	res := ValidateDir(appDir)
	if len(res.Errors) > 0 {
		return fmt.Errorf("validation failed: %s", strings.Join(res.Errors, "; "))
	}
	absApp, err := filepath.Abs(appDir)
	if err != nil {
		return fmt.Errorf("resolve app dir: %w", err)
	}
	absOut, err := filepath.Abs(output)
	if err != nil {
		return fmt.Errorf("resolve output: %w", err)
	}
	// 服务应用的 bin/server 若还是初始化占位脚本，提示先构建再打包。
	if res.Manifest.Service != nil {
		execPath := filepath.Join(absApp, filepath.FromSlash(res.Manifest.Service.Command[0]))
		if isUnbuiltPlaceholder(execPath) {
			return errors.New("service binary is not built yet; run 'make build' before packing")
		}
	}

	outDir := filepath.Dir(absOut)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	tmp, err := os.CreateTemp(outDir, ".osdir-pack-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp package: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	gz := gzip.NewWriter(tmp)
	tw := tar.NewWriter(gz)
	walkErr := filepath.WalkDir(absApp, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		// 应用根目录本身不作为 tar 成员。
		if p == absApp {
			return nil
		}
		rel, err := filepath.Rel(absApp, p)
		if err != nil {
			return err
		}
		// 统一使用 / 作为 tar 成员分隔符（跨平台一致）。
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			if packExcludedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		// 跳过输出文件自身、正在写入的临时包文件与任意 .opkg（避免旧包/临时包被再次打包）。
		if p == absOut || p == tmpPath || strings.HasSuffix(strings.ToLower(d.Name()), ".opkg") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// 仅允许目录与常规文件；符号链接、设备等一律拒绝。
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported file type in app dir: %s", name)
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = name
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if walkErr != nil {
		_ = tw.Close()
		_ = gz.Close()
		_ = tmp.Close()
		return fmt.Errorf("write package: %w", walkErr)
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		_ = tmp.Close()
		return fmt.Errorf("finish tar: %w", err)
	}
	if err := gz.Close(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("finish gzip: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close package: %w", err)
	}
	if err := os.Rename(tmpPath, absOut); err != nil {
		return fmt.Errorf("install package: %w", err)
	}
	cleanup = false
	return nil
}

// isUnbuiltPlaceholder 判断可执行文件是否为初始化占位脚本（读取前 4KB 查找标记）。
func isUnbuiltPlaceholder(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	return strings.Contains(string(buf[:n]), unbuiltPlaceholderMarker)
}
