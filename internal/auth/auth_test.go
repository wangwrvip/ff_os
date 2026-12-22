package auth

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHashPassword 验证同密码两次哈希不同且可校验。
func TestHashPassword(t *testing.T) {
	h1, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	h2, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword second: %v", err)
	}
	if h1 == h2 {
		t.Fatal("two hashes of the same password are equal; want different salts")
	}
	if !VerifyPassword(h1, "correct horse battery staple") {
		t.Error("VerifyPassword returned false for correct password")
	}
	if VerifyPassword(h1, "wrong password") {
		t.Error("VerifyPassword returned true for wrong password")
	}
}

// TestNewToken 验证随机令牌与哈希的一致性。
func TestNewToken(t *testing.T) {
	raw, hash, err := NewToken()
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	if raw == "" || hash == "" {
		t.Fatalf("NewToken returned empty value: raw=%q hash=%q", raw, hash)
	}
	if got := HashToken(raw); got != hash {
		t.Errorf("HashToken(raw) = %q, want %q", got, hash)
	}
}

// TestRateLimiter 验证连续失败达到上限后锁定，窗口过后恢复。
func TestRateLimiter(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(5, 5*time.Minute, func() time.Time { return now })
	key := "admin|127.0.0.1"
	for i := 0; i < 4; i++ {
		rl.Fail(key)
	}
	if !rl.Allowed(key) {
		t.Fatal("Allowed false after 4 failures; want true")
	}
	rl.Fail(key)
	if rl.Allowed(key) {
		t.Fatal("Allowed true after 5 failures; want false")
	}
	now = now.Add(5*time.Minute + time.Second)
	if !rl.Allowed(key) {
		t.Fatal("Allowed false after lockout window; want true")
	}
	rl.Fail(key)
	rl.Reset(key)
	if !rl.Allowed(key) {
		t.Fatal("Allowed false after Reset; want true")
	}
}

// TestEnsureSetupToken 验证 setup token 幂等生成与 0600 权限。
func TestEnsureSetupToken(t *testing.T) {
	dir := t.TempDir()
	tok1, err := EnsureSetupToken(dir)
	if err != nil {
		t.Fatalf("EnsureSetupToken: %v", err)
	}
	if tok1 == "" {
		t.Fatal("empty setup token")
	}
	tok2, err := EnsureSetupToken(dir)
	if err != nil {
		t.Fatalf("EnsureSetupToken second: %v", err)
	}
	if tok1 != tok2 {
		t.Errorf("second token = %q, want %q", tok2, tok1)
	}
	info, err := os.Stat(filepath.Join(dir, "setup-token"))
	if err != nil {
		t.Fatalf("stat setup-token: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("setup-token mode = %o, want 600", perm)
	}
}
