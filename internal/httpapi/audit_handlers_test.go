package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"osdir/internal/audit"
)

// TestAuditQueryAndPrune 验证审计查询权限、内容与按时间清理。
func TestAuditQueryAndPrune(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()
	env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	env.login("admin", "password123")

	rec := env.request(http.MethodGet, "/api/v1/audit/logs?limit=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit logs status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Logs []struct {
			Action string `json:"action"`
		} `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	seen := map[string]bool{}
	for _, entry := range resp.Logs {
		seen[entry.Action] = true
	}
	for _, action := range []string{"auth.login", "user.create"} {
		if !seen[action] {
			t.Errorf("audit logs missing action %q; got %v", action, seen)
		}
	}

	aliceCookie, _ := env.login("alice", "alicepass1")
	rec = env.request(http.MethodGet, "/api/v1/audit/logs", nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-admin audit logs status = %d, want 403", rec.Code)
	}

	// 旧记录（31 天前）被 Prune 删除，29 天前记录保留。
	ctx := context.Background()
	logger := audit.NewLogger(env.db, func() time.Time { return env.now })
	oldNow := env.now
	env.now = env.now.Add(-31 * 24 * time.Hour)
	if err := logger.Log(ctx, audit.Entry{Username: "old", Action: "old.action", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	env.now = env.now.Add(2 * 24 * time.Hour) // 现在为 29 天前
	if err := logger.Log(ctx, audit.Entry{Username: "recent", Action: "recent.action", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	env.now = oldNow
	if err := logger.Prune(ctx, env.now.Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='old.action'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("old audit rows remaining = %d, want 0", n)
	}
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='recent.action'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("recent audit rows = %d, want 1", n)
	}
}
