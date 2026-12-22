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

	"osdir/internal/store"
)

// newTestService 创建临时 SQLite 数据库与文件服务。
func newTestService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "files.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return NewService(db), db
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

// TestResolveRootAndEscapes 覆盖 Resolve 的核心路径安全与授权路径。
func TestResolveRootAndEscapes(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	adminID := insertTestUser(t, db, "admin", "admin")
	aliceID := insertTestUser(t, db, "alice", "user")

	parent := t.TempDir()
	rootDir := filepath.Join(parent, "root-a")
	sibling := filepath.Join(parent, "root-ab")
	mustWrite(t, filepath.Join(sibling, "secret.txt"), "secret")
	mustWrite(t, filepath.Join(rootDir, "sub", "file.txt"), "ok")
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

	root, err := svc.CreateRoot(ctx, "root-a", rootDir)
	if err != nil {
		t.Fatalf("CreateRoot: %v", err)
	}
	root2Dir := filepath.Join(parent, "root2")
	mustWrite(t, filepath.Join(root2Dir, ".keep"), "")
	root2, err := svc.CreateRoot(ctx, "root2", root2Dir)
	if err != nil {
		t.Fatalf("CreateRoot root2: %v", err)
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

	// 给 alice root-a 只读授权。
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: root.ID, Access: "ro"}}); err != nil {
		t.Fatalf("SetUserRoots: %v", err)
	}
	// 路径穿越。
	for _, rel := range []string{"../../etc/passwd", "../root-ab/secret.txt", "/etc/passwd"} {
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
	// 未分配根被拒绝。
	if _, _, err := svc.Resolve(ctx, aliceID, "user", root2.ID, "", false); !errors.Is(err, ErrForbidden) {
		t.Errorf("unassigned Resolve err = %v, want ErrForbidden", err)
	}
	// admin 对未授权根仍有 rw。
	if err := svc.Mkdir(ctx, adminID, "admin", root2.ID, "admin-dir"); err != nil {
		t.Errorf("admin Mkdir root2: %v", err)
	}
	// 不存在路径的父级解析：返回根内拼接路径。
	abs, _, err = svc.Resolve(ctx, aliceID, "user", root.ID, "newdir/nested.txt", false)
	if err != nil {
		t.Fatalf("Resolve missing nested: %v", err)
	}
	if abs != filepath.Join(resolvedRoot, "newdir", "nested.txt") {
		t.Errorf("missing nested resolved = %q", abs)
	}
	// 不存在的根返回 ErrNotFound。
	if _, _, err := svc.Resolve(ctx, adminID, "admin", 9999, "", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing root err = %v, want ErrNotFound", err)
	}
	// RootsForUser：admin 全部 rw；alice 仅 root-a ro。
	adminRoots, err := svc.RootsForUser(ctx, adminID, "admin")
	if err != nil || len(adminRoots) != 2 {
		t.Fatalf("admin roots = %+v err=%v", adminRoots, err)
	}
	for _, r := range adminRoots {
		if r.Access != "rw" {
			t.Errorf("admin root access = %q", r.Access)
		}
	}
	aliceRoots, err := svc.RootsForUser(ctx, aliceID, "user")
	if err != nil || len(aliceRoots) != 1 || aliceRoots[0].ID != root.ID || aliceRoots[0].Access != "ro" {
		t.Fatalf("alice roots = %+v err=%v", aliceRoots, err)
	}
	// 根路径非法 / 重复校验。
	if _, err := svc.CreateRoot(ctx, "bad", "relative/path"); !errors.Is(err, ErrInvalid) {
		t.Errorf("relative root err = %v", err)
	}
	if _, err := svc.CreateRoot(ctx, "dup", rootDir); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("duplicate root err = %v", err)
	}
	// SetUserRoots 校验。
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: root2.ID, Access: "bad"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad access err = %v", err)
	}
	if err := svc.SetUserRoots(ctx, aliceID, []RootGrant{{RootID: 9999, Access: "rw"}}); err == nil {
		t.Error("unknown root grant should fail")
	}
	// 删除根级联用户授权。
	if err := svc.DeleteRoot(ctx, root2.ID); err != nil {
		t.Fatalf("DeleteRoot: %v", err)
	}
	if _, err := svc.GetRoot(ctx, root2.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetRoot deleted err = %v", err)
	}
}

// TestFileCRUDAndPaging 验证目录、列表排序分页、重命名、复制、移动与删除约束。
func TestFileCRUDAndPaging(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	adminID := insertTestUser(t, db, "admin", "admin")
	rootDir := t.TempDir()
	root, err := svc.CreateRoot(ctx, "root", rootDir)
	if err != nil {
		t.Fatal(err)
	}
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
	rootDir := t.TempDir()
	root, err := svc.CreateRoot(ctx, "root", rootDir)
	if err != nil {
		t.Fatal(err)
	}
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
	rootDir := t.TempDir()
	mustWrite(t, filepath.Join(rootDir, "target", "keep.txt"), "keep")
	if err := os.Symlink("target", filepath.Join(rootDir, "link")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(outside, filepath.Join(rootDir, "outlink")); err != nil {
		t.Fatal(err)
	}
	root, err := svc.CreateRoot(ctx, "r", rootDir)
	if err != nil {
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
