package files

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"osdir/internal/auth"
)

// loadRoot 查询文件根（不存在返回 ErrNotFound）。
func (s *Service) loadRoot(ctx context.Context, rootID int64) (Root, error) {
	var r Root
	err := s.db.QueryRowContext(ctx, `SELECT id, name, path FROM file_roots WHERE id = ?`, rootID).
		Scan(&r.ID, &r.Name, &r.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return Root{}, ErrNotFound
	}
	if err != nil {
		return Root{}, err
	}
	return r, nil
}

// checkAccess 校验用户对根的权限：管理员始终 rw；普通用户无授权返回 ErrForbidden，
// write=true 时只读授权返回 ErrForbidden。
func (s *Service) checkAccess(ctx context.Context, userID int64, role string, rootID int64, write bool) error {
	if role == auth.RoleAdmin {
		return nil
	}
	var access string
	err := s.db.QueryRowContext(ctx,
		`SELECT access FROM user_file_roots WHERE user_id = ? AND root_id = ?`,
		userID, rootID).Scan(&access)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if write && access != "rw" {
		return ErrForbidden
	}
	return nil
}

// Resolve 把根内相对路径解析为绝对路径，并完成权限与越界校验。
// 处理流程：查根 → 校验访问权 → 拒绝绝对路径/.. 穿越 → 解析符号链接（目标不存在时解析最近的
// 已存在祖先）→ 用 filepath.Rel 校验解析结果仍在根内（避免前缀相似目录如 root-a/root-ab 误判）。
// 返回 resolved 后的绝对路径与解析后的根绝对路径。
func (s *Service) Resolve(ctx context.Context, userID int64, role string, rootID int64, rel string, write bool) (abs, rootAbs string, err error) {
	root, err := s.loadRoot(ctx, rootID)
	if err != nil {
		return "", "", err
	}
	if err := s.checkAccess(ctx, userID, role, rootID, write); err != nil {
		return "", "", err
	}
	rootResolved, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", ErrNotFound
		}
		return "", "", fmt.Errorf("%w: resolve root: %v", ErrInvalid, err)
	}
	rootResolved = filepath.Clean(rootResolved)
	resolved, err := resolveWithin(rootResolved, rel)
	if err != nil {
		return "", "", err
	}
	return resolved, rootResolved, nil
}

// ResolveEntry 解析相对路径的父目录（解析父目录中的符号链接），但不对最后一级组件做符号链接解引用。
// 用于 Stat/Rename/Move/Delete 等应作用于链接本身（而非链接目标）的操作；
// 父目录解析后仍必须位于根内，否则返回 ErrPathEscape。
func (s *Service) ResolveEntry(ctx context.Context, userID int64, role string, rootID int64, rel string, write bool) (abs, rootAbs string, err error) {
	root, err := s.loadRoot(ctx, rootID)
	if err != nil {
		return "", "", err
	}
	if err := s.checkAccess(ctx, userID, role, rootID, write); err != nil {
		return "", "", err
	}
	rootResolved, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", ErrNotFound
		}
		return "", "", fmt.Errorf("%w: resolve root: %v", ErrInvalid, err)
	}
	rootResolved = filepath.Clean(rootResolved)
	if strings.ContainsRune(rel, 0) {
		return "", "", fmt.Errorf("%w: path contains NUL", ErrInvalid)
	}
	cleaned := filepath.Clean(rel)
	if filepath.IsAbs(rel) || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, `\`) {
		return "", "", fmt.Errorf("%w: absolute path not allowed", ErrPathEscape)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("%w: parent traversal not allowed", ErrPathEscape)
	}
	if cleaned == "." {
		return rootResolved, rootResolved, nil
	}
	candidate := filepath.Join(rootResolved, cleaned)
	parent := filepath.Dir(candidate)
	resolvedParent, err := resolveSymlinks(parent)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", ErrNotFound
		}
		return "", "", fmt.Errorf("%w: resolve parent: %v", ErrInvalid, err)
	}
	relCheck, err := filepath.Rel(rootResolved, resolvedParent)
	if err != nil || filepath.IsAbs(relCheck) || relCheck == ".." ||
		strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("%w: resolved path outside root", ErrPathEscape)
	}
	return filepath.Join(resolvedParent, filepath.Base(candidate)), rootResolved, nil
}

// resolveWithin 在已解析的根目录内解析相对路径并按路径分段校验不逃逸。
func resolveWithin(rootResolved, rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: path contains NUL", ErrInvalid)
	}
	cleaned := filepath.Clean(rel)
	if filepath.IsAbs(rel) || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, `\`) {
		return "", fmt.Errorf("%w: absolute path not allowed", ErrPathEscape)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: parent traversal not allowed", ErrPathEscape)
	}
	candidate := filepath.Join(rootResolved, cleaned)
	resolved, err := resolveSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("%w: resolve path: %v", ErrInvalid, err)
	}
	relCheck, err := filepath.Rel(rootResolved, resolved)
	if err != nil || filepath.IsAbs(relCheck) || relCheck == ".." ||
		strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: resolved path outside root", ErrPathEscape)
	}
	return resolved, nil
}

// resolveSymlinks 解析路径中的符号链接；目标（或其尾部）不存在时，向上寻找最近的
// 已存在祖先解析符号链接，再拼回不存在的尾部组件，确保新建路径同样受根边界约束。
func resolveSymlinks(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return filepath.Clean(resolved), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	current := path
	var tail []string
	for {
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		tail = append([]string{filepath.Base(current)}, tail...)
		current = parent
		resolvedParent, parentErr := filepath.EvalSymlinks(current)
		if parentErr == nil {
			parts := append([]string{resolvedParent}, tail...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
		if !errors.Is(parentErr, os.ErrNotExist) {
			return "", parentErr
		}
	}
	return "", err
}
