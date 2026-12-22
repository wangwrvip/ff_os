package config

import (
	"crypto/ed25519"
	"encoding/base64"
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
	if cfg.DataRoot != "/userdata/ff_os" {
		t.Errorf("DataRoot = %q, want %q", cfg.DataRoot, "/userdata/ff_os")
	}
	if cfg.DataDir != "/userdata/ff_os/data" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/userdata/ff_os/data")
	}
	if cfg.AppsDir != "/userdata/ff_os/apps" {
		t.Errorf("AppsDir = %q, want %q", cfg.AppsDir, "/userdata/ff_os/apps")
	}
	if cfg.RunDir != "/run/ff_os" {
		t.Errorf("RunDir = %q, want %q", cfg.RunDir, "/run/ff_os")
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
}

// TestLoadTOML 验证 TOML 字段能够被正确读取。
func TestLoadTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "listen_addr = \"127.0.0.1:18080\"\ndata_root = \"/tmp/ff_root\"\nrun_dir = \"/tmp/ff_run\"\nlog_level = \"debug\"\n"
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
	if cfg.DataRoot != "/tmp/ff_root" {
		t.Errorf("DataRoot = %q, want %q", cfg.DataRoot, "/tmp/ff_root")
	}
	if cfg.DataDir != "/tmp/ff_root/data" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/tmp/ff_root/data")
	}
	if cfg.AppsDir != "/tmp/ff_root/apps" {
		t.Errorf("AppsDir = %q, want %q", cfg.AppsDir, "/tmp/ff_root/apps")
	}
	if cfg.RunDir != "/tmp/ff_run" {
		t.Errorf("RunDir = %q, want %q", cfg.RunDir, "/tmp/ff_run")
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
}

// TestTLSPairRequired 验证 tls_cert 与 tls_key 必须成对出现。
func TestTLSPairRequired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("tls_cert = \"/etc/ffos/cert.pem\"\n"), 0o600); err != nil {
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

// TestLoadExplicitDirOverrides 验证 data_dir/apps_dir 可单独显式覆盖 data_root 的派生路径。
func TestLoadExplicitDirOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "data_root = \"/userdata/ff_os\"\ndata_dir = \"/tmp/custom-data\"\napps_dir = \"/tmp/custom-apps\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DataDir != "/tmp/custom-data" || cfg.AppsDir != "/tmp/custom-apps" {
		t.Errorf("overrides = data=%q apps=%q", cfg.DataDir, cfg.AppsDir)
	}
	if cfg.RunDir != "/run/ff_os" {
		t.Errorf("RunDir = %q, want default /run/ff_os", cfg.RunDir)
	}
}

// TestAppPublicKeyValidation 验证 app_public_key 空值放行、合法 Base64 32 字节通过、非法值报错。
func TestAppPublicKeyValidation(t *testing.T) {
	dir := t.TempDir()
	valid := base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
	// 空值（未配置）允许启动，由安装接口按 APP_KEY_UNCONFIGURED 拒绝。
	emptyPath := filepath.Join(dir, "empty.toml")
	if err := os.WriteFile(emptyPath, []byte("listen_addr = \"127.0.0.1:0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(emptyPath); err != nil || cfg.AppPublicKey != "" {
		t.Fatalf("Load empty app_public_key = %q err=%v", cfg.AppPublicKey, err)
	}
	okPath := filepath.Join(dir, "ok.toml")
	if err := os.WriteFile(okPath, []byte("app_public_key = \""+valid+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(okPath); err != nil || cfg.AppPublicKey != valid {
		t.Fatalf("Load valid app_public_key = %q err=%v", cfg.AppPublicKey, err)
	}
	for name, value := range map[string]string{
		"bad-base64": "!!!",
		"short":      base64.StdEncoding.EncodeToString([]byte("short")),
	} {
		p := filepath.Join(dir, name+".toml")
		if err := os.WriteFile(p, []byte("app_public_key = \""+value+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil {
			t.Errorf("%s Load accepted invalid app_public_key", name)
		}
	}
}
