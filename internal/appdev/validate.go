// Package appdev 实现 ffos 独立应用开发配套：工程初始化、目录校验、
// .opkg 打包与本地开发代理（模拟 ffos 统一网关和身份头）。
// 本包只服务开发期工具 ffos-app，不改变 ffos 运行时契约。
package appdev

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"ffos/internal/apps"
)

// ValidateResult 是 ffos-app validate 的校验结果。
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

// ValidateDir 校验一个应用源码/安装目录是否符合 ffos 应用契约：
//   - manifest.json 存在并通过与 ffos 服务端一致的 apps.ParseManifest 规则；
//   - manifest.icon 指向包内常规文件，解析符号链接后不得逃出应用目录；
//   - 静态应用（无 service）必须存在 ui/index.html 常规文件；
//   - 服务应用 service.command[0] 必须指向包内存在且可执行的常规文件；
//   - manifest 中 service.command 不得借助符号链接逃出应用目录；
//   - 若根目录存在 app-key.json，则必须是常规文件（不跟随符号链接），
//     且可被 apps.ParseAppKey 解析、appId/appName/permissions 与 manifest 一致；缺失不报错，
//     离线 dev 不依赖平台公钥验签。
//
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
	// 存在 app-key.json 时做离线格式与绑定校验（缺失由 ffos 安装阶段拒绝，不阻断 dev）。
	checkOptionalAppKey(abs, manifest, &res)
	return res
}

// checkOptionalAppKey 校验应用根目录可选的 app-key.json。
// 参数 root 为已解析的应用绝对目录；manifest 为已通过校验的 manifest；res 收集错误。
// 返回无；文件缺失时静默通过，存在但非普通文件/超限/格式非法/绑定不一致时追加错误。
// 注意：这里只校验字段与 manifest 绑定，不执行 Ed25519 验签（validate 不持有平台公钥）。
func checkOptionalAppKey(root string, manifest apps.Manifest, res *ValidateResult) {
	keyPath := filepath.Join(root, apps.AppKeyFileName)
	info, err := os.Lstat(keyPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			res.addError("app-key.json: %v", err)
		}
		return
	}
	if !info.Mode().IsRegular() {
		res.addError("app-key.json: must be a regular file (symlinks are not allowed)")
		return
	}
	f, err := os.Open(keyPath)
	if err != nil {
		res.addError("app-key.json: %v", err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, apps.AppKeyMaxBytes+1))
	if err != nil {
		res.addError("app-key.json: read: %v", err)
		return
	}
	if len(data) > apps.AppKeyMaxBytes {
		res.addError("app-key.json: exceeds %d byte limit", apps.AppKeyMaxBytes)
		return
	}
	key, err := apps.ParseAppKey(data)
	if err != nil {
		res.addError("app-key.json: %v", err)
		return
	}
	if key.AppID != manifest.ID {
		res.addError("app-key.json: appId %q does not match manifest id %q", key.AppID, manifest.ID)
	}
	if key.AppName != manifest.Name {
		res.addError("app-key.json: appName %q does not match manifest name %q", key.AppName, manifest.Name)
	}
	// 权限列表必须与 manifest 一致（v1 旧 key 的权限集合为空，仅匹配无权限 manifest）。
	// 这里只做集合比较（不验签，validate 不持有平台公钥），并输出可读说明。
	if err := apps.CheckAppKeyPermissions(key, manifest); err != nil {
		res.addError("app-key.json: permissions %v do not match manifest permissions %v", key.Permissions, manifest.Permissions)
	}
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
