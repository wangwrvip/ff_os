package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigrateCreatesSchema 验证迁移创建全部业务表与索引。
func TestMigrateCreatesSchema(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "osdir.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := Migrate(context.Background(), db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	wantTables := []string{
		"users", "sessions", "file_roots", "user_file_roots", "apps",
		"app_access", "metrics_history", "audit_logs", "settings",
	}
	for _, name := range wantTables {
		var n int
		err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
		if err != nil {
			t.Fatalf("query table %s: %v", name, err)
		}
		if n != 1 {
			t.Errorf("table %s count = %d, want 1", name, n)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name='idx_metrics_history_metric_ts'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("index idx_metrics_history_metric_ts count = %d, want 1", n)
	}
}

// TestMigrateIdempotent 验证迁移可重复执行。
func TestMigrateIdempotent(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "osdir.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

// TestUsersUnique 验证 users.username 唯一约束生效。
func TestUsersUnique(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "osdir.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	insert := func() error {
		_, err := db.ExecContext(ctx,
			`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at) VALUES (?, ?, ?, 0, 1, 1)`,
			"admin", "hash", "admin")
		return err
	}
	if err := insert(); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := insert(); err == nil {
		t.Fatal("duplicate username insert succeeded; want error")
	}
}
