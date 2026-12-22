package apps

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// MaxPackageBytes 是应用包解压后允许的最大字节数（200 MiB）。
const MaxPackageBytes int64 = 200 << 20

// ExtractPackage 把 tar.gz 应用包安全解压到 destDir 并解析校验 manifest。
// 拒绝：绝对路径、任何含 ".." 段的成员、符号链接/硬链接/设备等非普通文件/目录、
// 超过 maxBytes 的总大小；要求包内存在 manifest.json，静态应用（无 service）必须存在 ui/index.html。
func ExtractPackage(r io.Reader, maxBytes int64, destDir string) (Manifest, error) {
	if maxBytes <= 0 {
		maxBytes = MaxPackageBytes
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("%w: create extract dir: %v", ErrPackageInvalid, err)
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: invalid gzip: %v", ErrPackageInvalid, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, fmt.Errorf("%w: read tar: %v", ErrPackageInvalid, err)
		}
		clean, err := sanitizeTarName(hdr.Name)
		if err != nil {
			return Manifest{}, err
		}
		if clean == "" {
			continue
		}
		target := filepath.Join(destDir, clean)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return Manifest{}, fmt.Errorf("%w: create dir: %v", ErrPackageInvalid, err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || hdr.Size > maxBytes-total {
				return Manifest{}, fmt.Errorf("%w: package exceeds size limit", ErrPackageInvalid)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return Manifest{}, fmt.Errorf("%w: create parent dir: %v", ErrPackageInvalid, err)
			}
			perm := hdr.FileInfo().Mode().Perm()
			if perm == 0 {
				perm = 0o644
			}
			perm &= 0o777
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
			if err != nil {
				return Manifest{}, fmt.Errorf("%w: create file: %v", ErrPackageInvalid, err)
			}
			n, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return Manifest{}, fmt.Errorf("%w: extract file: %v", ErrPackageInvalid, copyErr)
			}
			if closeErr != nil {
				return Manifest{}, fmt.Errorf("%w: close file: %v", ErrPackageInvalid, closeErr)
			}
			total += n
			if n != hdr.Size || total > maxBytes {
				return Manifest{}, fmt.Errorf("%w: package exceeds size limit", ErrPackageInvalid)
			}
		default:
			// 符号链接、硬链接、设备文件、FIFO 等一律拒绝。
			return Manifest{}, fmt.Errorf("%w: unsupported tar entry type %q for %s", ErrPackageInvalid, hdr.Typeflag, hdr.Name)
		}
	}

	manifestPath := filepath.Join(destDir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: manifest.json is required", ErrPackageInvalid)
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrPackageInvalid, err)
	}
	if manifest.Service == nil {
		indexPath := filepath.Join(destDir, "ui", "index.html")
		info, err := os.Stat(indexPath)
		if err != nil || info.IsDir() {
			return Manifest{}, fmt.Errorf("%w: static app requires ui/index.html", ErrPackageInvalid)
		}
	}
	return manifest, nil
}

// sanitizeTarName 校验并规范化 tar 成员名；空/当前目录返回空串表示跳过。
// 拒绝绝对路径、含 NUL、任何 ".." 路径段以及 Windows 风格盘符/反斜杠。
func sanitizeTarName(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%w: invalid empty tar path", ErrPackageInvalid)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || filepath.IsAbs(name) {
		return "", fmt.Errorf("%w: absolute tar path %q", ErrPackageInvalid, name)
	}
	if strings.Contains(name, "\\") {
		return "", fmt.Errorf("%w: invalid tar path %q", ErrPackageInvalid, name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: tar path traversal %q", ErrPackageInvalid, name)
		}
	}
	clean := path.Clean(name)
	if clean == "." || clean == "" {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: tar path traversal %q", ErrPackageInvalid, name)
	}
	return clean, nil
}
