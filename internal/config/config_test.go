package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadDefaults 验证配置文件不存在时 Load 返回全部默认值。
func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("Load(missing) returned error: %v", err)
	}
	if cfg.ListenAddr != "0.0.0.0:8080" {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, "0.0.0.0:8080")
	}
	if cfg.DataDir != "/var/lib/osdir" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/var/lib/osdir")
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
}

// TestLoadTOML 验证 TOML 字段能够被正确读取。
func TestLoadTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "listen_addr = \"127.0.0.1:18080\"\ndata_dir = \"/tmp/osdir\"\nlog_level = \"debug\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:18080" {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, "127.0.0.1:18080")
	}
	if cfg.DataDir != "/tmp/osdir" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/tmp/osdir")
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
}

// TestTLSPairRequired 验证 tls_cert 与 tls_key 必须成对出现。
func TestTLSPairRequired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("tls_cert = \"/etc/osdir/cert.pem\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted tls_cert without tls_key; want error")
	}
}

// TestBadTOML 验证非法 TOML 返回错误。
func TestBadTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("listen_addr = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted malformed TOML; want error")
	}
}
