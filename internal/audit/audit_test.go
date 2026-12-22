package audit

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"osdir/internal/store"
)

// TestLogAndPrune 验证审计写入字段与按时间清理。
func TestLogAndPrune(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "osdir.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	logger := NewLogger(db, func() time.Time { return now })
	uid := int64(7)
	if err := logger.Log(ctx, Entry{
		UserID: &uid, Username: "admin", Action: "auth.login",
		Target: "session", Result: "ok", Detail: "test",
	}); err != nil {
		t.Fatalf("Log: %v", err)
	}
	var username, action, target, result, detail string
	var ts int64
	err = db.QueryRowContext(ctx,
		`SELECT ts, username, action, target, result, detail FROM audit_logs ORDER BY id DESC LIMIT 1`).
		Scan(&ts, &username, &action, &target, &result, &detail)
	if err != nil {
		t.Fatalf("query audit_logs: %v", err)
	}
	if ts != now.Unix() || username != "admin" || action != "auth.login" ||
		target != "session" || result != "ok" || detail != "test" {
		t.Errorf("audit row = ts=%d %q %q %q %q %q", ts, username, action, target, result, detail)
	}

	// 写入一条更早的记录并清理，只应删除旧记录。
	old := now.Add(-31 * 24 * time.Hour).Unix()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO audit_logs (ts, username, action, target, result, detail) VALUES (?, 'old', 'x', 'y', 'ok', '')`,
		old); err != nil {
		t.Fatal(err)
	}
	if err := logger.Prune(ctx, now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE username='old'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("old audit rows remaining = %d, want 0", n)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE username='admin'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("recent audit rows = %d, want 1", n)
	}
}
