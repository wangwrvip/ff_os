// Package files 实现文件管理的核心业务：固定文件空间（<data_root>/files）、路径安全、
// 文件 CRUD、上传（原子写入）、搜索与用户授权。HTTP 层只负责参数解析与错误映射。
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
	"sync"
	"syscall"
	"time"

	"ffos/internal/auth"
)

// 文件操作错误哨兵；HTTP 层据此映射状态码与语义错误码。
var (
	// ErrNotFound 根、路径或目标文件不存在。
	ErrNotFound = errors.New("file not found")
	// ErrAlreadyExists 目标路径已存在（mkdir/rename/copy/move/上传目录冲突等）。
	ErrAlreadyExists = errors.New("target already exists")
	// ErrPathEscape 路径越出固定文件空间（绝对路径、.. 穿越或符号链接逃逸）。
	ErrPathEscape = errors.New("path escapes root")
	// ErrForbidden 当前用户未获固定文件空间授权，或只读授权执行写操作。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 参数或操作非法（删除根、复制到子路径、非法文件名等）。
	ErrInvalid = errors.New("invalid file operation")
	// ErrDirectoryNotEmpty 非递归删除非空目录。
	ErrDirectoryNotEmpty = errors.New("directory not empty")
)

// UploadTempPrefix 是上传临时文件前缀；成功原子重命名后不残留。
const UploadTempPrefix = ".ffos-upload-"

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

// FixedRootName 是固定文件空间根在界面与接口中的展示名称。
const FixedRootName = "文件空间"

// Service 聚合文件业务所需的数据库连接与固定根信息。
// 文件管理只允许访问配置 data_root 下的 files 子目录，不允许配置任意宿主机路径。
type Service struct {
	db *sql.DB
	// dataRoot 是配置文件中的 data_root；filesDir 固定为 <data_root>/files。
	dataRoot string
	filesDir string
	// mu 保护 fixedRoot 的一次性初始化；DB 查询仍由调用方按需执行。
	mu sync.Mutex
	// fixedRoot 缓存 EnsureRoot 后的固定根信息；nil 表示尚未初始化。
	fixedRoot *Root
	// copySem 限制并发复制数；uploadSem 限制并发上传数。
	copySem   chan struct{}
	uploadSem chan struct{}
}

// NewService 创建文件服务；固定根路径由 dataRoot 派生为 <dataRoot>/files。
// 参数 dataRoot 为配置文件 data_root（应为绝对路径）；数据库记录与实际目录由 EnsureRoot 初始化。
func NewService(db *sql.DB, dataRoot string) *Service {
	root := strings.TrimSpace(dataRoot)
	filesDir := ""
	if root != "" {
		filesDir = filepath.Join(filepath.Clean(root), "files")
	}
	return &Service{
		db:        db,
		dataRoot:  root,
		filesDir:  filesDir,
		copySem:   make(chan struct{}, maxConcurrentCopies),
		uploadSem: make(chan struct{}, maxConcurrentUploads),
	}
}

// EnsureRoot 确保固定文件空间目录存在，并把数据库中的 file_roots 同步为唯一固定根。
// 用途：启动/首次访问时创建 <data_root>/files，清理历史上可能配置的任意路径根及其授权，
// 保证接口与文件操作只能看到该固定根。
// 返回固定根（Access 固定为 rw）；配置非法、目录创建或数据库写入失败时返回错误。
func (s *Service) EnsureRoot(ctx context.Context) (Root, error) {
	if s.filesDir == "" || !filepath.IsAbs(s.filesDir) {
		return Root{}, fmt.Errorf("%w: data_root must be an absolute path", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fixedRoot != nil {
		return *s.fixedRoot, nil
	}
	// 固定文件空间目录必须存在；使用 0755 便于管理员/备份工具按主机权限访问，
	// 真正访问控制由 ffos 的登录、角色与 user_file_roots 授权完成。
	if err := os.MkdirAll(s.filesDir, 0o755); err != nil {
		return Root{}, fmt.Errorf("create fixed files dir: %w", err)
	}
	if err := os.Chmod(s.filesDir, 0o755); err != nil {
		return Root{}, fmt.Errorf("chmod fixed files dir: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Root{}, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT id, path FROM file_roots ORDER BY id`)
	if err != nil {
		return Root{}, err
	}
	type rootRow struct {
		id   int64
		path string
	}
	var existing []rootRow
	for rows.Next() {
		var row rootRow
		if err := rows.Scan(&row.id, &row.path); err != nil {
			_ = rows.Close()
			return Root{}, err
		}
		existing = append(existing, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return Root{}, err
	}
	_ = rows.Close()
	var fixedID int64
	for _, row := range existing {
		if filepath.Clean(row.path) == s.filesDir {
			fixedID = row.id
			break
		}
	}
	if fixedID != 0 {
		// 固定根已存在：删除其他任意路径根（级联删除对应授权），并强制名称/路径为固定值。
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_roots WHERE id <> ?`, fixedID); err != nil {
			return Root{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE file_roots SET name = ?, path = ? WHERE id = ?`, FixedRootName, s.filesDir, fixedID); err != nil {
			return Root{}, err
		}
	} else {
		// 不存在固定根：清空旧根配置后插入唯一固定根。
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_roots`); err != nil {
			return Root{}, err
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO file_roots (name, path, created_at) VALUES (?, ?, ?)`,
			FixedRootName, s.filesDir, time.Now().Unix())
		if err != nil {
			return Root{}, err
		}
		fixedID, err = res.LastInsertId()
		if err != nil {
			return Root{}, err
		}
	}
	// 清理不属于固定根的历史授权（外键级联通常已处理，这里显式兜底）。
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_file_roots WHERE root_id <> ?`, fixedID); err != nil {
		return Root{}, err
	}
	if err := tx.Commit(); err != nil {
		return Root{}, err
	}
	root := Root{ID: fixedID, Name: FixedRootName, Path: s.filesDir, Access: "rw"}
	s.fixedRoot = &root
	return root, nil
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

// RootsForUser 返回用户可访问的文件根：固定文件空间。
// 管理员始终拥有 rw；普通用户默认无权限，仅在 user_file_roots 中有授权时返回对应 rw/ro。
func (s *Service) RootsForUser(ctx context.Context, userID int64, role string) ([]Root, error) {
	root, err := s.EnsureRoot(ctx)
	if err != nil {
		return nil, err
	}
	roots := make([]Root, 0, 1)
	if role == auth.RoleAdmin {
		return append(roots, root), nil
	}
	var access string
	err = s.db.QueryRowContext(ctx,
		`SELECT access FROM user_file_roots WHERE user_id = ? AND root_id = ?`,
		userID, root.ID).Scan(&access)
	if errors.Is(err, sql.ErrNoRows) {
		return roots, nil
	}
	if err != nil {
		return nil, err
	}
	if access != "rw" && access != "ro" {
		return roots, nil
	}
	root.Access = access
	return append(roots, root), nil
}

// ListRoots 返回固定文件根（管理员视图，access 固定为 rw）。
func (s *Service) ListRoots(ctx context.Context) ([]Root, error) {
	root, err := s.EnsureRoot(ctx)
	if err != nil {
		return nil, err
	}
	return []Root{root}, nil
}

// SetUserRoots 覆盖设置某用户对固定文件空间的访问权限（事务内先删后插）。
// 仅允许授权固定根（EnsureRoot 返回的 id）；未知根 id、非法 access 或重复项返回 ErrInvalid。
// grants 为空表示撤销该用户的全部文件访问权限。
func (s *Service) SetUserRoots(ctx context.Context, userID int64, grants []RootGrant) error {
	if userID <= 0 {
		return fmt.Errorf("%w: invalid user", ErrInvalid)
	}
	root, err := s.EnsureRoot(ctx)
	if err != nil {
		return err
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
		if g.RootID != root.ID {
			return fmt.Errorf("%w: root %d is not the fixed file space", ErrInvalid, g.RootID)
		}
		if g.Access != "rw" && g.Access != "ro" {
			return fmt.Errorf("%w: access must be rw or ro", ErrInvalid)
		}
		if seen[g.RootID] {
			return fmt.Errorf("%w: duplicate rootId", ErrInvalid)
		}
		seen[g.RootID] = true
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
// 先写入该目录内的临时文件（.ffos-upload-*），Sync 后重命名覆盖目标；任何失败都清理临时文件。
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

// UserRoots 返回指定用户当前对固定文件空间的授权列表（管理员查看/编辑用户授权用）。
// 用户不存在返回 ErrNotFound；未授权返回空切片。
func (s *Service) UserRoots(ctx context.Context, userID int64) ([]RootGrant, error) {
	root, err := s.EnsureRoot(ctx)
	if err != nil {
		return nil, err
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE id = ?`, userID).Scan(&count); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrNotFound
	}
	grants := make([]RootGrant, 0, 1)
	var access string
	err = s.db.QueryRowContext(ctx,
		`SELECT access FROM user_file_roots WHERE user_id = ? AND root_id = ?`,
		userID, root.ID).Scan(&access)
	if errors.Is(err, sql.ErrNoRows) {
		return grants, nil
	}
	if err != nil {
		return nil, err
	}
	if access == "rw" || access == "ro" {
		grants = append(grants, RootGrant{RootID: root.ID, Access: access})
	}
	return grants, nil
}
