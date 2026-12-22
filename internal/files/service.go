// Package files 实现文件管理的核心业务：授权根、路径安全、文件 CRUD、
// 上传（原子写入）、搜索与根/授权管理。HTTP 层只负责参数解析与错误映射。
package files

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"osdir/internal/auth"
)

// 文件操作错误哨兵；HTTP 层据此映射状态码与语义错误码。
var (
	// ErrNotFound 根、路径或目标文件不存在。
	ErrNotFound = errors.New("file not found")
	// ErrAlreadyExists 目标路径已存在（mkdir/rename/copy/move/上传目录冲突等）。
	ErrAlreadyExists = errors.New("target already exists")
	// ErrPathEscape 路径越出授权根（绝对路径、.. 穿越或符号链接逃逸）。
	ErrPathEscape = errors.New("path escapes root")
	// ErrForbidden 当前用户未获该根授权，或只读授权执行写操作。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 参数或操作非法（删除根、复制到子路径、非法文件名等）。
	ErrInvalid = errors.New("invalid file operation")
	// ErrDirectoryNotEmpty 非递归删除非空目录。
	ErrDirectoryNotEmpty = errors.New("directory not empty")
)

// UploadTempPrefix 是上传临时文件前缀；成功原子重命名后不残留。
const UploadTempPrefix = ".osdir-upload-"

// MaxUploadBytes 是单次上传大小上限（2 GiB）。
const MaxUploadBytes int64 = 2 << 30

// Root 是文件根及其对当前用户的访问权限（rw/ro）。
type Root struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Access string `json:"access"`
}

// RootGrant 是给用户分配根的授权项。
type RootGrant struct {
	RootID int64  `json:"rootId"`
	Access string `json:"access"`
}

// Item 是目录项（列表、stat、搜索结果共用）。
type Item struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

// ListResult 是分页目录列表结果。
type ListResult struct {
	Items     []Item `json:"items"`
	Truncated bool   `json:"truncated"`
}

// 文件操作并发与复制总量限制（设计 6.2：限制并发与总量，保护嵌入式设备磁盘/IO）。
const (
	// maxConcurrentCopies 是同时进行的目录/文件复制上限。
	maxConcurrentCopies = 2
	// maxConcurrentUploads 是同时进行的上传上限。
	maxConcurrentUploads = 4
	// MaxCopyBytes 是单次复制允许写入的最大总字节数（10 GiB）。
	MaxCopyBytes int64 = 10 << 30
)

// Service 聚合文件业务所需的数据库连接。
type Service struct {
	db *sql.DB
	// copySem 限制并发复制数；uploadSem 限制并发上传数。
	copySem   chan struct{}
	uploadSem chan struct{}
}

// NewService 创建文件服务。
func NewService(db *sql.DB) *Service {
	return &Service{
		db:        db,
		copySem:   make(chan struct{}, maxConcurrentCopies),
		uploadSem: make(chan struct{}, maxConcurrentUploads),
	}
}

// acquire 获取信号量；ctx 取消时返回 ctx.Err()。
func acquire(ctx context.Context, sem chan struct{}) error {
	select {
	case sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// release 释放信号量。
func release(sem chan struct{}) { <-sem }

// RootsForUser 返回用户可访问的文件根；管理员对所有根拥有 rw 权限。
func (s *Service) RootsForUser(ctx context.Context, userID int64, role string) ([]Root, error) {
	roots := make([]Root, 0)
	if role == auth.RoleAdmin {
		rows, err := s.db.QueryContext(ctx, `SELECT id, name, path FROM file_roots ORDER BY name, id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var r Root
			if err := rows.Scan(&r.ID, &r.Name, &r.Path); err != nil {
				return nil, err
			}
			r.Access = "rw"
			roots = append(roots, r)
		}
		return roots, rows.Err()
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.id, r.name, r.path, ufr.access
		 FROM file_roots r JOIN user_file_roots ufr ON ufr.root_id = r.id
		 WHERE ufr.user_id = ? ORDER BY r.name, r.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Root
		if err := rows.Scan(&r.ID, &r.Name, &r.Path, &r.Access); err != nil {
			return nil, err
		}
		roots = append(roots, r)
	}
	return roots, rows.Err()
}

// ListRoots 返回全部文件根（管理员视图，access 固定为 rw）。
func (s *Service) ListRoots(ctx context.Context) ([]Root, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, path FROM file_roots ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roots := make([]Root, 0)
	for rows.Next() {
		var r Root
		if err := rows.Scan(&r.ID, &r.Name, &r.Path); err != nil {
			return nil, err
		}
		r.Access = "rw"
		roots = append(roots, r)
	}
	return roots, rows.Err()
}

// GetRoot 查询单个文件根；不存在返回 ErrNotFound。
func (s *Service) GetRoot(ctx context.Context, id int64) (Root, error) {
	var r Root
	err := s.db.QueryRowContext(ctx, `SELECT id, name, path FROM file_roots WHERE id = ?`, id).Scan(&r.ID, &r.Name, &r.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return Root{}, ErrNotFound
	}
	if err != nil {
		return Root{}, err
	}
	r.Access = "rw"
	return r, nil
}

// validateRootFields 校验根名称与路径：名称非空，路径必须为已存在的绝对目录。
func validateRootFields(name, path string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsRune(name, 0) {
		return "", "", fmt.Errorf("%w: root name is required", ErrInvalid)
	}
	if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
		return "", "", fmt.Errorf("%w: root path must be absolute", ErrInvalid)
	}
	cleaned := filepath.Clean(path)
	info, err := os.Stat(cleaned)
	if err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("%w: root path must be an existing directory", ErrInvalid)
	}
	return name, cleaned, nil
}

// isUniqueConstraintError 判断 SQLite 错误是否为唯一约束冲突。
func isUniqueConstraintError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique")
}

// CreateRoot 创建文件根（校验名称、绝对存在的目录路径与路径唯一）。
func (s *Service) CreateRoot(ctx context.Context, name, path string) (Root, error) {
	name, path, err := validateRootFields(name, path)
	if err != nil {
		return Root{}, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO file_roots (name, path, created_at) VALUES (?, ?, ?)`,
		name, path, time.Now().Unix())
	if err != nil {
		if isUniqueConstraintError(err) {
			return Root{}, ErrAlreadyExists
		}
		return Root{}, err
	}
	id, _ := res.LastInsertId()
	return Root{ID: id, Name: name, Path: path, Access: "rw"}, nil
}

// UpdateRoot 更新文件根名称与路径（要求根已存在，路径校验同 CreateRoot）。
func (s *Service) UpdateRoot(ctx context.Context, id int64, name, path string) (Root, error) {
	if _, err := s.GetRoot(ctx, id); err != nil {
		return Root{}, err
	}
	name, path, err := validateRootFields(name, path)
	if err != nil {
		return Root{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE file_roots SET name = ?, path = ? WHERE id = ?`, name, path, id); err != nil {
		if isUniqueConstraintError(err) {
			return Root{}, ErrAlreadyExists
		}
		return Root{}, err
	}
	return Root{ID: id, Name: name, Path: path, Access: "rw"}, nil
}

// DeleteRoot 删除文件根配置（user_file_roots 通过外键级联删除；不删除磁盘文件）。
func (s *Service) DeleteRoot(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM file_roots WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// SetUserRoots 覆盖设置某用户可访问的根与权限（事务内先删后插）。
func (s *Service) SetUserRoots(ctx context.Context, userID int64, grants []RootGrant) error {
	if userID <= 0 {
		return fmt.Errorf("%w: invalid user", ErrInvalid)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id = ?`, userID).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	seen := make(map[int64]bool, len(grants))
	for _, g := range grants {
		if g.RootID <= 0 {
			return fmt.Errorf("%w: invalid rootId", ErrInvalid)
		}
		if g.Access != "rw" && g.Access != "ro" {
			return fmt.Errorf("%w: access must be rw or ro", ErrInvalid)
		}
		if seen[g.RootID] {
			return fmt.Errorf("%w: duplicate rootId", ErrInvalid)
		}
		seen[g.RootID] = true
		var roots int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM file_roots WHERE id = ?`, g.RootID).Scan(&roots); err != nil {
			return err
		}
		if roots == 0 {
			return fmt.Errorf("%w: root %d does not exist", ErrInvalid, g.RootID)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_file_roots WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, g := range grants {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO user_file_roots (user_id, root_id, access) VALUES (?, ?, ?)`,
			userID, g.RootID, g.Access); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// mapOSError 把常见文件系统错误映射为业务错误哨兵。
func mapOSError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return ErrNotFound
	case errors.Is(err, os.ErrExist):
		return ErrAlreadyExists
	case errors.Is(err, syscall.ENOTEMPTY):
		return ErrDirectoryNotEmpty
	default:
		return err
	}
}

// List 列出相对路径 rel 对应目录的内容：目录优先、再按名称升序；
// page 从 1 开始，pageSize 默认 500 最大 1000；truncated 表示还有后续项。
func (s *Service) List(ctx context.Context, userID int64, role string, rootID int64, rel string, page, pageSize int) (ListResult, error) {
	abs, _, err := s.Resolve(ctx, userID, role, rootID, rel, false)
	if err != nil {
		return ListResult{}, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return ListResult{}, mapOSError(err)
	}
	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		itemType := "file"
		if entry.Type()&os.ModeSymlink != 0 {
			itemType = "symlink"
		} else if entry.IsDir() {
			itemType = "dir"
		}
		items = append(items, Item{
			Name:  entry.Name(),
			Type:  itemType,
			Size:  info.Size(),
			Mtime: info.ModTime().Unix(),
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		di, dj := items[i].Type == "dir", items[j].Type == "dir"
		if di != dj {
			return di // 目录排在文件之前
		}
		return items[i].Name < items[j].Name
	})
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 500
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	total := len(items)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	truncated := end < total
	if end > total {
		end = total
	}
	return ListResult{Items: items[start:end], Truncated: truncated}, nil
}

// Stat 返回相对路径 rel 对应项的元信息（符号链接按链接本身报告）。
func (s *Service) Stat(ctx context.Context, userID int64, role string, rootID int64, rel string) (Item, error) {
	abs, rootAbs, err := s.ResolveEntry(ctx, userID, role, rootID, rel, false)
	if err != nil {
		return Item{}, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return Item{}, mapOSError(err)
	}
	name := filepath.Base(abs)
	if abs == rootAbs {
		name = filepath.Base(rootAbs)
	}
	itemType := "file"
	if info.Mode()&os.ModeSymlink != 0 {
		itemType = "symlink"
	} else if info.IsDir() {
		itemType = "dir"
	}
	return Item{Name: name, Type: itemType, Size: info.Size(), Mtime: info.ModTime().Unix()}, nil
}

// Mkdir 创建单层目录（父目录必须存在；目标已存在返回 ErrAlreadyExists；不允许创建根自身）。
func (s *Service) Mkdir(ctx context.Context, userID int64, role string, rootID int64, rel string) error {
	abs, rootAbs, err := s.Resolve(ctx, userID, role, rootID, rel, true)
	if err != nil {
		return err
	}
	if abs == rootAbs {
		return fmt.Errorf("%w: cannot create root itself", ErrInvalid)
	}
	if _, err := os.Lstat(abs); err == nil {
		return ErrAlreadyExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return mapOSError(err)
	}
	parent := filepath.Dir(abs)
	parentInfo, err := os.Stat(parent)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return mapOSError(err)
	}
	if !parentInfo.IsDir() {
		return fmt.Errorf("%w: parent is not a directory", ErrInvalid)
	}
	if err := os.Mkdir(abs, 0o755); err != nil {
		return mapOSError(err)
	}
	return nil
}

// validateNewName 校验重命名的目标名必须是单层文件名。
func validateNewName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("%w: invalid new name", ErrInvalid)
	}
	return nil
}

// Rename 在同一目录内重命名；目标已存在时拒绝覆盖。
func (s *Service) Rename(ctx context.Context, userID int64, role string, rootID int64, rel, newName string) error {
	if err := validateNewName(newName); err != nil {
		return err
	}
	abs, rootAbs, err := s.ResolveEntry(ctx, userID, role, rootID, rel, true)
	if err != nil {
		return err
	}
	if abs == rootAbs {
		return fmt.Errorf("%w: cannot rename root", ErrInvalid)
	}
	if _, err := os.Lstat(abs); err != nil {
		return mapOSError(err)
	}
	target := filepath.Join(filepath.Dir(abs), newName)
	if _, err := os.Lstat(target); err == nil {
		return ErrAlreadyExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return mapOSError(err)
	}
	return mapOSError(os.Rename(abs, target))
}

// validateTransfer 校验同根复制/移动的源与目标：源存在且非根，目标非根、非自身或自身子路径、
// 不存在，且目标父目录存在。
func validateTransfer(srcAbs, dstAbs, rootAbs string) (os.FileInfo, error) {
	if srcAbs == rootAbs || dstAbs == rootAbs {
		return nil, fmt.Errorf("%w: source or destination cannot be root", ErrInvalid)
	}
	if srcAbs == dstAbs {
		return nil, fmt.Errorf("%w: source and destination are the same", ErrInvalid)
	}
	if rel, err := filepath.Rel(srcAbs, dstAbs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return nil, fmt.Errorf("%w: destination is inside source", ErrInvalid)
	}
	srcInfo, err := os.Lstat(srcAbs)
	if err != nil {
		return nil, mapOSError(err)
	}
	if _, err := os.Lstat(dstAbs); err == nil {
		return nil, ErrAlreadyExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, mapOSError(err)
	}
	parentInfo, err := os.Stat(filepath.Dir(dstAbs))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, mapOSError(err)
	}
	if !parentInfo.IsDir() {
		return nil, fmt.Errorf("%w: destination parent is not a directory", ErrInvalid)
	}
	return srcInfo, nil
}

// Copy 在同一根内复制文件、符号链接或目录（目录递归顺序复制，并发为 1）。
func (s *Service) Copy(ctx context.Context, userID int64, role string, rootID int64, srcRel, dstRel string) error {
	srcAbs, rootAbs, err := s.Resolve(ctx, userID, role, rootID, srcRel, false)
	if err != nil {
		return err
	}
	dstAbs, _, err := s.Resolve(ctx, userID, role, rootID, dstRel, true)
	if err != nil {
		return err
	}
	srcInfo, err := validateTransfer(srcAbs, dstAbs, rootAbs)
	if err != nil {
		return err
	}
	if err := acquire(ctx, s.copySem); err != nil {
		return err
	}
	defer release(s.copySem)
	var copied int64
	return copyEntry(srcAbs, dstAbs, srcInfo, &copied)
}

// copyEntry 递归复制单个条目（普通文件、目录、符号链接），copied 累计已复制字节数并受 MaxCopyBytes 限制。
func copyEntry(src, dst string, info os.FileInfo, copied *int64) error {
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return mapOSError(err)
		}
		return os.Symlink(target, dst)
	}
	if info.IsDir() {
		if err := os.Mkdir(dst, info.Mode().Perm()|0o700); err != nil {
			return mapOSError(err)
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return mapOSError(err)
		}
		for _, entry := range entries {
			entryInfo, err := entry.Info()
			if err != nil {
				return mapOSError(err)
			}
			if err := copyEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), entryInfo, copied); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: unsupported file type", ErrInvalid)
	}
	if info.Size() > MaxCopyBytes-*copied {
		return fmt.Errorf("%w: copy exceeds size limit", ErrInvalid)
	}
	*copied += info.Size()
	in, err := os.Open(src)
	if err != nil {
		return mapOSError(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return mapOSError(err)
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// Move 在同一根内移动/重命名；目标已存在或位于源子路径时拒绝。
func (s *Service) Move(ctx context.Context, userID int64, role string, rootID int64, srcRel, dstRel string) error {
	srcAbs, rootAbs, err := s.ResolveEntry(ctx, userID, role, rootID, srcRel, false)
	if err != nil {
		return err
	}
	dstAbs, _, err := s.ResolveEntry(ctx, userID, role, rootID, dstRel, true)
	if err != nil {
		return err
	}
	if _, err := validateTransfer(srcAbs, dstAbs, rootAbs); err != nil {
		return err
	}
	return mapOSError(os.Rename(srcAbs, dstAbs))
}

// Delete 删除文件或目录；删除根自身返回 ErrInvalid；非空目录非递归删除返回 ErrDirectoryNotEmpty。
func (s *Service) Delete(ctx context.Context, userID int64, role string, rootID int64, rel string, recursive bool) error {
	abs, rootAbs, err := s.ResolveEntry(ctx, userID, role, rootID, rel, true)
	if err != nil {
		return err
	}
	if abs == rootAbs {
		return fmt.Errorf("%w: cannot delete root", ErrInvalid)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return mapOSError(err)
	}
	if info.IsDir() {
		if !recursive {
			entries, err := os.ReadDir(abs)
			if err != nil {
				return mapOSError(err)
			}
			if len(entries) > 0 {
				return ErrDirectoryNotEmpty
			}
			return mapOSError(os.Remove(abs))
		}
		return mapOSError(os.RemoveAll(abs))
	}
	return mapOSError(os.Remove(abs))
}

// Upload 把 r 的内容原子写入目标目录下的 filename：
// 先写入该目录内的临时文件（.osdir-upload-*），Sync 后重命名覆盖目标；任何失败都清理临时文件。
// filename 会先经 filepath.Base 规整（例如 "../evil.txt" 写入目录中的 "evil.txt"）。
func (s *Service) Upload(ctx context.Context, userID int64, role string, rootID int64, dirRel, filename string, r io.Reader) error {
	if err := acquire(ctx, s.uploadSem); err != nil {
		return err
	}
	defer release(s.uploadSem)
	dirAbs, _, err := s.Resolve(ctx, userID, role, rootID, dirRel, true)
	if err != nil {
		return err
	}
	dirInfo, err := os.Stat(dirAbs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return mapOSError(err)
	}
	if !dirInfo.IsDir() {
		return fmt.Errorf("%w: upload target is not a directory", ErrInvalid)
	}
	base := filepath.Base(filename)
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) || strings.ContainsRune(base, 0) {
		return fmt.Errorf("%w: invalid upload filename", ErrInvalid)
	}
	target := filepath.Join(dirAbs, base)
	if info, err := os.Lstat(target); err == nil {
		if info.IsDir() {
			return ErrAlreadyExists
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return mapOSError(err)
	}
	tmp, err := os.CreateTemp(dirAbs, UploadTempPrefix+"*")
	if err != nil {
		return fmt.Errorf("create upload temp: %w", err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		_ = tmp.Close()
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, r); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return mapOSError(err)
	}
	renamed = true
	return nil
}

// UserRoots 返回指定用户当前的文件根授权列表（管理员查看/编辑用户授权用）。
// 用户不存在返回 ErrNotFound。
func (s *Service) UserRoots(ctx context.Context, userID int64) ([]RootGrant, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id = ?`, userID).Scan(&count); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT root_id, access FROM user_file_roots WHERE user_id = ? ORDER BY root_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := make([]RootGrant, 0)
	for rows.Next() {
		var g RootGrant
		if err := rows.Scan(&g.RootID, &g.Access); err != nil {
			return nil, err
		}
		grants = append(grants, g)
	}
	return grants, rows.Err()
}
