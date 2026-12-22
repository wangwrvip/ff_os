// Package appdev 实现 osdir 独立应用开发配套：工程初始化、目录校验、
// .opkg 打包与本地开发代理（模拟 osdir 统一网关和身份头）。
// 本包只服务开发期工具 osdir-app，不改变 osdir 运行时契约。
package appdev

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"osdir/internal/apps"
)

// ValidateResult 是 osdir-app validate 的校验结果。
// Manifest 为成功解析后的清单（解析失败时为零值）；
// Errors 为阻塞性问题（任一存在即校验失败）；Warnings 为不阻塞提示。
type ValidateResult struct {
	Manifest apps.Manifest
	Errors   []string
	Warnings []string
}

// addError 追加一条错误文本。
func (r *ValidateResult) addError(format string, args ...any) {
	r.Errors = append(r.Errors, fmt.Sprintf(format, args...))
}

// ValidateDir 校验一个应用源码/安装目录是否符合 osdir 应用契约：
// - manifest.json 存在并通过与 osdir 服务端一致的 apps.ParseManifest 规则；
// - manifest.icon 指向包内常规文件，解析符号链接后不得逃出应用目录；
// - 静态应用（无 service）必须存在 ui/index.html 常规文件；
// - 服务应用 service.command[0] 必须指向包内存在且可执行的常规文件；
// - manifest 中 service.command 不得借助符号链接逃出应用目录。
// 参数 dir 为应用目录路径。返回校验结果，调用方根据 Errors 是否为空决定退出码。
func ValidateDir(dir string) ValidateResult {
	var res ValidateResult
	abs, err := filepath.Abs(dir)
	if err != nil {
		res.addError("resolve app dir: %v", err)
		return res
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		res.addError("app dir not found or not a directory: %s", dir)
		return res
	}
	manifestPath := filepath.Join(abs, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		res.addError("manifest.json is required: %v", err)
		return res
	}
	manifest, err := apps.ParseManifest(data)
	if err != nil {
		res.addError("manifest: %v", err)
		return res
	}
	res.Manifest = manifest

	// 图标必须存在且为目录内常规文件（禁止符号链接逃逸）。
	if _, err := checkRegularWithin(abs, manifest.Icon, false); err != nil {
		res.addError("icon %q: %v", manifest.Icon, err)
	}
	if manifest.Service == nil {
		// 静态应用必须具备入口页面 ui/index.html。
		if _, err := checkRegularWithin(abs, filepath.Join("ui", "index.html"), false); err != nil {
			res.addError("static app requires ui/index.html: %v", err)
		}
	} else {
		execRel := filepath.FromSlash(manifest.Service.Command[0])
		if _, err := checkRegularWithin(abs, execRel, true); err != nil {
			res.addError("service.command[0] %q: %v", manifest.Service.Command[0], err)
		}
	}
	return res
}

// checkRegularWithin 检查相对路径 rel 在应用根 root 内解析后仍是常规文件。
// requireExec 为 true 时还要求至少一个执行位；符号链接解析后必须仍位于 root 内。
// 返回解析后的真实路径与错误；错误文本可直接用于 CLI 提示。
func checkRegularWithin(root, rel string, requireExec bool) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) || filepath.IsAbs(rel) {
		return "", errors.New("must be a non-empty relative path")
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes app directory")
	}
	rootResolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve app dir: %v", err)
	}
	rootResolved = filepath.Clean(rootResolved)
	candidate := filepath.Join(rootResolved, cleaned)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", errors.New("file not found")
	}
	if !withinRoot(rootResolved, resolved) {
		return "", errors.New("path escapes app directory")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", errors.New("file not found")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("must be a regular file")
	}
	if requireExec && info.Mode().Perm()&0o111 == 0 {
		return "", errors.New("must be executable")
	}
	return resolved, nil
}

// withinRoot 判断 target 是否等于或位于 root 目录内（均应为清理后的绝对路径）。
func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
