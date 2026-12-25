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

	"ffos/internal/apps"
)

// unbuiltPlaceholderMarker 是 init/模板为 bin/server 生成的未构建占位脚本标记；
// pack 检测到该标记时拒绝打包，避免把无法运行的服务占位符带入安装包。
const unbuiltPlaceholderMarker = "ffos-app-unbuilt-placeholder"

// packExcludedDirs 是白名单范围内仍需跳过的开发/构建目录名（任意层级匹配，与
// scripts/pack-app.sh 的 --exclude 规则一致）。
var packExcludedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	".ffos-dev":    true,
}

// packExcludedFile 判断白名单内的文件是否属于应排除的开发/系统垃圾。
// 规则与 scripts/pack-app.sh 一致：任意 .opkg、测试脚本（*_test.* / *.test.* / *.spec.*）
// 与 .DS_Store；真正的运行时文件不会命中这些模式。
func packExcludedFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".opkg") || name == ".DS_Store" {
		return true
	}
	// 去掉最后一个扩展名后检查测试文件主干：app_test.mjs / app.test.mjs / app.spec.mjs。
	stem := strings.TrimSuffix(lower, filepath.Ext(lower))
	return strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec")
}

// runtimePackEntries 返回按运行时白名单推导出的、相对应用根的包成员路径列表。
// 白名单规则：
//   - manifest.json 始终包含；
//   - 应用根存在 app-key.json 时原样包含（缺失仍可打包，由安装阶段拒绝）；
//   - 应用根存在 ui/ 目录时整体包含（静态应用必须有 ui/index.html，服务应用可按需提供页面）；
//   - manifest.icon 指向的图标始终包含；
//   - 服务应用包含 manifest.service.command[0] 指向的可执行文件。
//
// 参数 root 为已通过 ValidateDir 的应用绝对目录；manifest 为解析后的清单。
// 返回去重、保序的成员路径列表；列表内路径都位于 root 内且为普通文件/目录。
// 源码、文档、工具、测试、构建脚本与本地文件不再纳入包内。
func runtimePackEntries(root string, manifest apps.Manifest) []string {
	// 去重辅助：同一路径可能同时由 icon、ui/ 等来源命中。
	seen := make(map[string]bool)
	entries := make([]string, 0, 5)
	add := func(rel string) {
		if rel == "" || seen[rel] {
			return
		}
		// ui/ 已整体加入时，其内部路径不再重复添加。
		if seen["ui"] && strings.HasPrefix(rel, "ui/") {
			return
		}
		seen[rel] = true
		entries = append(entries, rel)
	}

	add("manifest.json")
	if _, err := os.Lstat(filepath.Join(root, apps.AppKeyFileName)); err == nil {
		add(apps.AppKeyFileName)
	}
	if info, err := os.Stat(filepath.Join(root, "ui")); err == nil && info.IsDir() {
		add("ui")
	}
	add(filepath.ToSlash(filepath.Clean(manifest.Icon)))
	if manifest.Service != nil && len(manifest.Service.Command) > 0 {
		add(filepath.ToSlash(filepath.Clean(filepath.FromSlash(manifest.Service.Command[0]))))
	}
	return entries
}

// Pack 校验应用目录并打包为 tar.gz 格式的 .opkg 文件。
// 规则：
//   - 先执行 ValidateDir，存在错误立即失败；
//   - manifest 与所有成员相对包根，不包含应用目录名前缀；
//   - 只打包运行时白名单（见 runtimePackEntries）：manifest.json、manifest.icon 指向的图标、
//     可选 app-key.json、ui/（存在时）、服务应用 manifest.service.command[0]；
//     源码、文档、工具、测试、构建脚本、.git/node_modules/dist/.ffos-dev、旧 *.opkg 等均不入包；
//   - 拒绝符号链接等非常规文件（与服务端 ExtractPackage 安全规则一致）；
//   - 先写入同目录临时文件再原子重命名，失败清理临时文件；
//   - 服务二进制仍为未构建占位脚本时拒绝打包。
//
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
	tmp, err := os.CreateTemp(outDir, ".ffos-pack-*.tmp")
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
	// failWrite 统一关闭 tar/gzip/临时文件并包装写入错误，避免各处重复清理代码。
	failWrite := func(err error) error {
		_ = tw.Close()
		_ = gz.Close()
		_ = tmp.Close()
		return fmt.Errorf("write package: %w", err)
	}
	// writeFile 写入单个常规文件成员；跳过输出文件自身、临时包与任意 .opkg，拒绝非常规文件。
	writeFile := func(name, absPath string) error {
		info, err := os.Lstat(absPath)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported file type in app dir: %s", name)
		}
		if absPath == absOut || absPath == tmpPath || packExcludedFile(info.Name()) {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		// 统一使用 / 作为 tar 成员分隔符（与白名单路径一致）。
		hdr.Name = name
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(absPath)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	// writeDir 写入目录成员（保留目录节点，名称以 / 结尾）。
	writeDir := func(name string, info fs.FileInfo) error {
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = name + "/"
		return tw.WriteHeader(hdr)
	}
	// writeTree 递归写入 ui/ 目录：子目录写目录成员，常规文件写文件成员，拒绝符号链接与特殊文件。
	writeTree := func(relRoot, absRoot string) error {
		return filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			childRel, err := filepath.Rel(absApp, p)
			if err != nil {
				return err
			}
			name := filepath.ToSlash(childRel)
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("unsupported file type in app dir: %s", name)
			}
			if info.IsDir() {
				// 即使 ui/ 在白名单内，也跳过依赖目录、构建输出与本地开发目录。
				if packExcludedDirs[d.Name()] {
					return filepath.SkipDir
				}
				return writeDir(name, info)
			}
			return writeFile(name, p)
		})
	}

	for _, rel := range runtimePackEntries(absApp, res.Manifest) {
		absPath := filepath.Join(absApp, filepath.FromSlash(rel))
		info, err := os.Lstat(absPath)
		if err != nil {
			return failWrite(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return failWrite(fmt.Errorf("unsupported file type in app dir: %s", rel))
		}
		if info.IsDir() {
			if err := writeTree(rel, absPath); err != nil {
				return failWrite(err)
			}
			continue
		}
		if err := writeFile(rel, absPath); err != nil {
			return failWrite(err)
		}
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
