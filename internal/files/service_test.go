package files

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ffos/internal/store"
)

// newTestService 创建临时 SQLite 数据库与按临时 data_root 配置的文件服务。
func newTestService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "files.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return NewService(db, filepath.Join(dir, "data-root")), db
}

// mustFixedRoot 初始化并返回固定文件空间根（<data_root>/files）。
func mustFixedRoot(t *testing.T, svc *Service) Root {
	t.Helper()
	root, err := svc.EnsureRoot(context.Background())
	if err != nil {
		t.Fatalf("EnsureRoot: %v", err)
	}
	return root
}

// insertTestUser 直接插入测试用户并返回自增 id。
func insertTestUser(t *testing.T, db *sql.DB, username, role string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at) VALUES (?, 'x', ?, 0, 1, 1)`, username, role)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

// mustWrite 写入测试文件并返回路径。
func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// failingReader 在第一次返回部分数据后报错，用于模拟上传中途失败。
type failingReader struct {
	sent bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, "part"), nil
	}
	return 0, errors.New("simulated read failure")
}

// TestResolveRootAndEscapes 覆盖 Resolve 的核心路径安全与授权路径（固定根 <data_root>/files）。
func TestResolveRootAndEscapes(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	adminID := insertTestUser(t, db, "admin", "admin")
	aliceID := insertTestUser(t, db, "alice", "user")

	root := mustFixedRoot(t, svc)
	rootDir := root.Path
	mustWrite(t, filepath.Join(rootDir, "sub", "file.txt"), "ok")
	// 前缀相似兄弟目录（不可被路径前缀校验误判为根内）。
	sibling := rootDir + "-evil"
	mustWrite(t, filepath.Join(sibling, "secret.txt"), "secret")
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "outside.txt"), "outside")
	if err := os.Symlink(outside, filepath.Join(rootDir, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sibling, filepath.Join(rootDir, "sibling-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(rootDir, "sub"), filepath.Join(rootDir, "inside-link")); err != nil {
		t.Fatal(err)
	}
	resolvedRoot, _ := filepath.EvalSymlinks(rootDir)

	// admin 无需授权即拥有 rw。
	for _, rel := range []string{"", "."} {
		abs, rootAbs, err := svc.Resolve(ctx, adminID, "admin", root.ID, rel, true)
		if err != nil {
			t.Fatalf("admin Resolve(%q): %v", rel, err)
		}
		if abs != resolvedRoot || rootAbs != resolvedRoot {
			t.Errorf("Resolve(%q) = (%q,%q), want %q", rel, abs, rootAbs, resolvedRoot)
		}
	}

	// 普通用户默认无文件权限。
	if _, _, err := svc.Resolve(ctx, aliceID, "user", root.ID, "", false); !errors.Is(err, ErrForbidden) {
		t.Errorf("unaligned user Resolve err = %v, want ErrForbidden", err)
	}
	if roots, err := svc.RootsForUser(ctx, aliceID, "user"); err != nil || len(roots) != 0 {
		t.Errorf("unaligned user roots = %+v err=%v, want empty", roots, err)
	}
	// 给 alice 固定根只读授权。
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: root.ID, Access: "ro"}}); err != nil {
		t.Fatalf("SetUserRoots: %v", err)
	}
	// 路径穿越。
	for _, rel := range []string{"../../etc/passwd", "../root-ab/secret.txt", "/etc/passwd", "../data/ffos.db"} {
		_, _, err := svc.Resolve(ctx, aliceID, "user", root.ID, rel, false)
		if !errors.Is(err, ErrPathEscape) {
			t.Errorf("Resolve(%q) err = %v, want ErrPathEscape", rel, err)
		}
	}
	// 符号链接逃逸（指向外部目录/前缀相似兄弟目录）。
	for _, rel := range []string{"escape/outside.txt", "sibling-link/secret.txt"} {
		_, _, err := svc.Resolve(ctx, aliceID, "user", root.ID, rel, false)
		if !errors.Is(err, ErrPathEscape) {
			t.Errorf("Resolve(%q) err = %v, want ErrPathEscape", rel, err)
		}
	}
	// 根内符号链接允许。
	abs, _, err := svc.Resolve(ctx, aliceID, "user", root.ID, "inside-link/file.txt", false)
	if err != nil {
		t.Fatalf("Resolve inside-link: %v", err)
	}
	if abs != filepath.Join(resolvedRoot, "sub", "file.txt") {
		t.Errorf("inside-link resolved = %q", abs)
	}
	// 只读授权写操作被拒绝。
	if _, _, err := svc.Resolve(ctx, aliceID, "user", root.ID, "sub", true); !errors.Is(err, ErrForbidden) {
		t.Errorf("ro write Resolve err = %v, want ErrForbidden", err)
	}
	if err := svc.Mkdir(ctx, aliceID, "user", root.ID, "newdir"); !errors.Is(err, ErrForbidden) {
		t.Errorf("ro Mkdir err = %v, want ErrForbidden", err)
	}
	// admin 始终可写。
	if err := svc.Mkdir(ctx, adminID, "admin", root.ID, "admin-dir"); err != nil {
		t.Errorf("admin Mkdir: %v", err)
	}
	// 不存在路径的父级解析：返回根内拼接路径。
	abs, _, err = svc.Resolve(ctx, aliceID, "user", root.ID, "newdir/nested.txt", false)
	if err != nil {
		t.Fatalf("Resolve missing nested: %v", err)
	}
	if abs != filepath.Join(resolvedRoot, "newdir", "nested.txt") {
		t.Errorf("missing nested resolved = %q", abs)
	}
	// 不存在/非固定根 id 返回 ErrNotFound（不允许访问其他根）。
	if _, _, err := svc.Resolve(ctx, adminID, "admin", 9999, "", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing root err = %v, want ErrNotFound", err)
	}
	// RootsForUser：admin 唯一固定根 rw；alice 唯一固定根 ro。
	adminRoots, err := svc.RootsForUser(ctx, adminID, "admin")
	if err != nil || len(adminRoots) != 1 || adminRoots[0].ID != root.ID || adminRoots[0].Path != root.Path || adminRoots[0].Access != "rw" {
		t.Fatalf("admin roots = %+v err=%v", adminRoots, err)
	}
	aliceRoots, err := svc.RootsForUser(ctx, aliceID, "user")
	if err != nil || len(aliceRoots) != 1 || aliceRoots[0].ID != root.ID || aliceRoots[0].Access != "ro" {
		t.Fatalf("alice roots = %+v err=%v", aliceRoots, err)
	}
	// SetUserRoots 校验：非法 access、未知根 id、重复项被拒；空列表撤销授权。
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: root.ID, Access: "bad"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad access err = %v", err)
	}
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: 9999, Access: "rw"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown root grant err = %v", err)
	}
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: root.ID, Access: "rw"}, {RootID: root.ID, Access: "ro"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate root grant err = %v", err)
	}
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{}); err != nil {
		t.Fatalf("revoke grant: %v", err)
	}
	if roots, err := svc.RootsForUser(ctx, aliceID, "user"); err != nil || len(roots) != 0 {
		t.Errorf("after revoke roots = %+v err=%v", roots, err)
	}
	if grants, err := svc.UserRoots(ctx, aliceID); err != nil || len(grants) != 0 {
		t.Errorf("UserRoots after revoke = %+v err=%v", grants, err)
	}
}

// TestEnsureRootInitializationAndLegacyCleanup 验证固定根自动创建、幂等以及历史任意根清理。
func TestEnsureRootInitializationAndLegacyCleanup(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "files.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	ctx := context.Background()
	aliceID := insertTestUser(t, db, "alice", "user")
	dataRoot := filepath.Join(dir, "data_root")
	fixedDir := filepath.Join(dataRoot, "files")
	legacyDir := t.TempDir()
	// 预置历史任意根（包含一个恰好指向固定目录但名称不规范的旧记录），以及用户授权。
	res, err := db.Exec(`INSERT INTO file_roots (name, path, created_at) VALUES ('legacy', ?, 1)`, legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	legacyID, _ := res.LastInsertId()
	res, err = db.Exec(`INSERT INTO file_roots (name, path, created_at) VALUES ('old-fixed', ?, 1)`, fixedDir)
	if err != nil {
		t.Fatal(err)
	}
	oldFixedID, _ := res.LastInsertId()
	if _, err := db.Exec(`INSERT INTO user_file_roots (user_id, root_id, access) VALUES (?, ?, 'rw'), (?, ?, 'ro')`,
		aliceID, legacyID, aliceID, oldFixedID); err != nil {
		t.Fatal(err)
	}

	svc := NewService(db, dataRoot)
	root, err := svc.EnsureRoot(ctx)
	if err != nil {
		t.Fatalf("EnsureRoot: %v", err)
	}
	if root.ID != oldFixedID || root.Name != FixedRootName || root.Path != fixedDir || root.Access != "rw" {
		t.Fatalf("fixed root = %+v", root)
	}
	info, err := os.Stat(fixedDir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o755 {
		t.Fatalf("fixed dir stat = %+v err=%v", info, err)
	}
	// 数据库中只剩固定根，历史任意根及授权被清理；固定目录原有授权保留。
	var rootCount int
	if err := db.QueryRow(`SELECT count(*) FROM file_roots`).Scan(&rootCount); err != nil || rootCount != 1 {
		t.Fatalf("file_roots count = %d err=%v, want 1", rootCount, err)
	}
	var legacyGrant, fixedGrant int
	_ = db.QueryRow(`SELECT count(*) FROM user_file_roots WHERE root_id = ?`, legacyID).Scan(&legacyGrant)
	_ = db.QueryRow(`SELECT count(*) FROM user_file_roots WHERE root_id = ? AND user_id = ? AND access = 'ro'`, oldFixedID, aliceID).Scan(&fixedGrant)
	if legacyGrant != 0 || fixedGrant != 1 {
		t.Fatalf("grants legacy=%d fixed=%d, want 0/1", legacyGrant, fixedGrant)
	}
	// 再次调用幂等，id 不变。
	again, err := svc.EnsureRoot(ctx)
	if err != nil || again.ID != root.ID || again.Path != fixedDir {
		t.Fatalf("EnsureRoot again = %+v err=%v", again, err)
	}
}

// TestEnsureRootRejectsRelativeDataRoot 验证 data_root 必须是绝对路径，避免相对路径落到进程工作目录。
func TestEnsureRootRejectsRelativeDataRoot(t *testing.T) {
	svc, _ := newTestService(t)
	svc = NewService(svc.db, "relative/root")
	if _, err := svc.EnsureRoot(context.Background()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("EnsureRoot relative data_root err = %v, want ErrInvalid", err)
	}
	if _, err := NewService(svc.db, "").EnsureRoot(context.Background()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("EnsureRoot empty data_root err = %v, want ErrInvalid", err)
	}
}

// TestFileCRUDAndPaging 验证目录、列表排序分页、重命名、复制、移动与删除约束。
func TestFileCRUDAndPaging(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	adminID := insertTestUser(t, db, "admin", "admin")
	root := mustFixedRoot(t, svc)
	rootDir := root.Path
	// 初始目录为空，List 返回空切片。
	res, err := svc.List(ctx, adminID, "admin", root.ID, "", 0, 0)
	if err != nil {
		t.Fatalf("List empty: %v", err)
	}
	if res.Items == nil || len(res.Items) != 0 || res.Truncated {
		t.Errorf("empty list = %+v", res)
	}

	// mkdir 与已存在冲突、父目录缺失。
	if err := svc.Mkdir(ctx, adminID, "admin", root.ID, "sub"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := svc.Mkdir(ctx, adminID, "admin", root.ID, "sub"); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("duplicate Mkdir err = %v", err)
	}
	if err := svc.Mkdir(ctx, adminID, "admin", root.ID, "missing/child"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing parent Mkdir err = %v", err)
	}
	// 上传与覆盖。
	if err := svc.Upload(ctx, adminID, "admin", root.ID, "sub", "hello.txt", strings.NewReader("hello world")); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if err := svc.Upload(ctx, adminID, "admin", root.ID, "sub", "hello.txt", strings.NewReader("replaced")); err != nil {
		t.Fatalf("Upload overwrite: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(rootDir, "sub", "hello.txt"))
	if string(data) != "replaced" {
		t.Errorf("uploaded content = %q, want replaced", data)
	}
	// 上传文件名取 basename。
	if err := svc.Upload(ctx, adminID, "admin", root.ID, "", "../evil.txt", strings.NewReader("evil")); err != nil {
		t.Fatalf("Upload basename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "evil.txt")); err != nil {
		t.Errorf("basename upload missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(rootDir), "evil.txt")); err == nil {
		t.Error("upload escaped root directory")
	}
	for _, badName := range []string{"", ".", ".."} {
		if err := svc.Upload(ctx, adminID, "admin", root.ID, "", badName, strings.NewReader("x")); !errors.Is(err, ErrInvalid) {
			t.Errorf("Upload bad name %q err = %v", badName, err)
		}
	}
	// 上传失败不残留临时文件且不破坏已有文件。
	failDir := filepath.Join(rootDir, "fail")
	if err := os.Mkdir(failDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := svc.Upload(ctx, adminID, "admin", root.ID, "fail", "keep.txt", strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Upload(ctx, adminID, "admin", root.ID, "fail", "keep.txt", &failingReader{}); err == nil {
		t.Fatal("expected upload failure")
	}
	entries, _ := os.ReadDir(failDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), UploadTempPrefix) {
			t.Errorf("left temp file %s", e.Name())
		}
	}
	keepData, _ := os.ReadFile(filepath.Join(failDir, "keep.txt"))
	if string(keepData) != "old" {
		t.Errorf("existing file corrupted: %q", keepData)
	}

	// 再创建文件与目录验证 List 排序（目录优先再按名称）与分页。
	mustWrite(t, filepath.Join(rootDir, "z.txt"), "z")
	mustWrite(t, filepath.Join(rootDir, "a.txt"), "a")
	mustWrite(t, filepath.Join(rootDir, "sub", "inner.txt"), "inner")
	list, err := svc.List(ctx, adminID, "admin", root.ID, "", 0, 0)
	if err != nil {
		t.Fatalf("List root: %v", err)
	}
	var names []string
	for _, item := range list.Items {
		names = append(names, item.Type+":"+item.Name)
	}
	// 目录：fail, sub；文件：a.txt, evil.txt, z.txt（按名称排序）。
	want := []string{"dir:fail", "dir:sub", "file:a.txt", "file:evil.txt", "file:z.txt"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("list order = %v, want %v", names, want)
	}
	page, err := svc.List(ctx, adminID, "admin", root.ID, "", 1, 2)
	if err != nil || len(page.Items) != 2 || !page.Truncated {
		t.Errorf("page1 = %+v err=%v", page, err)
	}
	page3, err := svc.List(ctx, adminID, "admin", root.ID, "", 3, 2)
	if err != nil || len(page3.Items) != 1 || page3.Truncated {
		t.Errorf("page3 = %+v err=%v", page3, err)
	}
	// Stat。
	item, err := svc.Stat(ctx, adminID, "admin", root.ID, "sub/hello.txt")
	if err != nil || item.Name != "hello.txt" || item.Type != "file" || item.Size != int64(len("replaced")) {
		t.Errorf("Stat = %+v err=%v", item, err)
	}

	// Rename。
	if err := svc.Rename(ctx, adminID, "admin", root.ID, "sub/hello.txt", "renamed.txt"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "sub", "renamed.txt")); err != nil {
		t.Error("renamed file missing")
	}
	mustWrite(t, filepath.Join(rootDir, "sub", "other.txt"), "other")
	if err := svc.Rename(ctx, adminID, "admin", root.ID, "sub/renamed.txt", "other.txt"); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("Rename existing err = %v", err)
	}
	if err := svc.Rename(ctx, adminID, "admin", root.ID, "sub/renamed.txt", "../escape.txt"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Rename bad name err = %v", err)
	}

	// Copy 目录递归。
	if err := svc.Mkdir(ctx, adminID, "admin", root.ID, "dir1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Mkdir(ctx, adminID, "admin", root.ID, "dir1/nested"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Upload(ctx, adminID, "admin", root.ID, "dir1/nested", "f.txt", strings.NewReader("copied")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Copy(ctx, adminID, "admin", root.ID, "dir1", "dir2"); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	cpData, err := os.ReadFile(filepath.Join(rootDir, "dir2", "nested", "f.txt"))
	if err != nil || string(cpData) != "copied" {
		t.Errorf("copied data = %q err=%v", cpData, err)
	}
	if err := svc.Copy(ctx, adminID, "admin", root.ID, "dir1", "dir1/child"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Copy into subpath err = %v", err)
	}
	if err := svc.Copy(ctx, adminID, "admin", root.ID, "dir1", "dir1"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Copy onto self err = %v", err)
	}
	if err := svc.Copy(ctx, adminID, "admin", root.ID, "dir1", "z.txt"); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("Copy onto existing err = %v", err)
	}
	if err := svc.Copy(ctx, adminID, "admin", root.ID, "nope", "nope2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Copy missing src err = %v", err)
	}

	// Move。
	if err := svc.Move(ctx, adminID, "admin", root.ID, "dir2", "moved"); err != nil {
		t.Fatalf("Move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "moved", "nested", "f.txt")); err != nil {
		t.Error("moved dir missing")
	}
	if _, err := os.Stat(filepath.Join(rootDir, "dir2")); !os.IsNotExist(err) {
		t.Error("source dir still exists after Move")
	}
	if err := svc.Move(ctx, adminID, "admin", root.ID, "moved", "moved/child"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Move into subpath err = %v", err)
	}
	if err := svc.Move(ctx, adminID, "admin", root.ID, "moved", "z.txt"); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("Move onto existing err = %v", err)
	}

	// Delete。
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "moved", false); !errors.Is(err, ErrDirectoryNotEmpty) {
		t.Errorf("Delete non-empty err = %v", err)
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "", false); !errors.Is(err, ErrInvalid) {
		t.Errorf("Delete root (empty rel) err = %v", err)
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, ".", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("Delete root (.) err = %v", err)
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete missing err = %v", err)
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "moved", true); err != nil {
		t.Fatalf("Delete recursive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "moved")); !os.IsNotExist(err) {
		t.Error("deleted dir still exists")
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "z.txt", false); err != nil {
		t.Errorf("Delete file: %v", err)
	}
}

// TestSearchAndTruncation 验证搜索匹配、子目录范围与条目上限截断。
func TestSearchAndTruncation(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	adminID := insertTestUser(t, db, "admin", "admin")
	root := mustFixedRoot(t, svc)
	rootDir := root.Path
	mustWrite(t, filepath.Join(rootDir, "alpha", "note-alpha.txt"), "1")
	mustWrite(t, filepath.Join(rootDir, "beta", "alpha-inner.txt"), "2")
	mustWrite(t, filepath.Join(rootDir, "gamma.txt"), "3")
	mustWrite(t, filepath.Join(rootDir, "gamma-dir", "alpha2.txt"), "4")

	res, err := svc.Search(ctx, adminID, "admin", root.ID, "", "alpha", SearchOptions{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	names := map[string]bool{}
	for _, item := range res.Items {
		names[item.Name] = true
	}
	for _, want := range []string{"alpha", "alpha-inner.txt", "alpha2.txt", "note-alpha.txt"} {
		if !names[want] {
			t.Errorf("search missing %q in %+v", want, res.Items)
		}
	}
	if names["gamma.txt"] || res.Truncated {
		t.Errorf("unexpected search result: %+v truncated=%v", res.Items, res.Truncated)
	}
	// 限定子目录范围：在 beta 下搜索 alpha，只应得到 alpha-inner.txt。
	sub, err := svc.Search(ctx, adminID, "admin", root.ID, "beta", "alpha", SearchOptions{})
	if err != nil || len(sub.Items) != 1 || sub.Items[0].Name != "alpha-inner.txt" {
		t.Errorf("subdir search = %+v err=%v", sub, err)
	}
	// 10 个匹配目录，MaxEntries=3 触发截断。
	for i := 0; i < 10; i++ {
		if err := os.MkdirAll(filepath.Join(rootDir, "bulk", "match-"+string(rune('a'+i))), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	trunc, err := svc.Search(ctx, adminID, "admin", root.ID, "bulk", "match", SearchOptions{MaxEntries: 3, Timeout: time.Second})
	if err != nil {
		t.Fatalf("Search truncated: %v", err)
	}
	if !trunc.Truncated {
		t.Errorf("expected truncated=true, got %+v", trunc)
	}
	if len(trunc.Items) != 3 {
		t.Errorf("len(items) = %d, want 3", len(trunc.Items))
	}
}

// TestSymlinkOperationsActOnLink 验证 Stat/Rename/Delete 对符号链接操作的是链接本身而非目标。
func TestSymlinkOperationsActOnLink(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	adminID := insertTestUser(t, db, "admin", "admin")
	root := mustFixedRoot(t, svc)
	rootDir := root.Path
	mustWrite(t, filepath.Join(rootDir, "target", "keep.txt"), "keep")
	if err := os.Symlink("target", filepath.Join(rootDir, "link")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(outside, filepath.Join(rootDir, "outlink")); err != nil {
		t.Fatal(err)
	}
	item, err := svc.Stat(ctx, adminID, "admin", root.ID, "link")
	if err != nil || item.Type != "symlink" {
		t.Fatalf("Stat link = %+v err=%v, want symlink", item, err)
	}
	item, err = svc.Stat(ctx, adminID, "admin", root.ID, "outlink")
	if err != nil || item.Type != "symlink" {
		t.Fatalf("Stat outlink = %+v err=%v, want symlink", item, err)
	}
	if err := svc.Rename(ctx, adminID, "admin", root.ID, "link", "link-renamed"); err != nil {
		t.Fatalf("Rename link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(rootDir, "link-renamed")); err != nil {
		t.Fatalf("renamed link missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "target", "keep.txt")); err != nil {
		t.Fatalf("rename should not affect target: %v", err)
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "link-renamed", true); err != nil {
		t.Fatalf("Delete link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(rootDir, "link-renamed")); !os.IsNotExist(err) {
		t.Errorf("link should be removed")
	}
	if _, err := os.Stat(filepath.Join(rootDir, "target", "keep.txt")); err != nil {
		t.Errorf("delete link must not remove target: %v", err)
	}
	if err := svc.Delete(ctx, adminID, "admin", root.ID, "outlink", true); err != nil {
		t.Fatalf("Delete outlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "secret.txt")); err != nil {
		t.Errorf("delete outlink must not touch outside target: %v", err)
	}
}
