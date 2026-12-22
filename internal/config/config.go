package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// 默认启动级配置值。
const (
	defaultListenAddr = "0.0.0.0:8080"
	// defaultDataRoot 是所有持久化数据的默认根目录（SQLite、setup-token、应用数据与已安装应用文件）。
	defaultDataRoot = "/userdata/ff_os"
	// defaultRunDir 是应用运行时目录（Unix socket 等），位于 /run 下随重启清空。
	defaultRunDir   = "/run/ff_os"
	defaultLogLevel = "info"
)

// Config 是启动级配置（只来自 config.toml），业务配置保存在 SQLite 中。
type Config struct {
	// ListenAddr 是 HTTP 监听地址（host:port）。
	ListenAddr string `toml:"listen_addr"`
	// DataRoot 是所有持久化数据的根目录，默认 /userdata/ff_os；
	// 未显式设置 data_dir/apps_dir 时分别派生为 <DataRoot>/data 与 <DataRoot>/apps。
	DataRoot string `toml:"data_root"`
	// DataDir 是数据目录（SQLite、setup-token、应用数据 apps/<id>/）。
	DataDir string `toml:"data_dir"`
	// AppsDir 是已安装应用文件目录（每个应用 <AppsDir>/<id>/）。
	AppsDir string `toml:"apps_dir"`
	// RunDir 是应用运行时目录（Unix socket 等），默认 /run/ff_os。
	RunDir string `toml:"run_dir"`
	// TLSCert 与 TLSKey 为可选的 TLS 证书/私钥路径，必须成对出现。
	TLSCert string `toml:"tls_cert"`
	TLSKey  string `toml:"tls_key"`
	// LogLevel 是日志级别（debug/info/warn/error）。
	LogLevel string `toml:"log_level"`
	// AppPublicKey 是应用安装授权校验使用的平台 Ed25519 公钥（原始 32 字节的 Base64）。
	// 空值允许服务启动，但安装应用会返回 APP_KEY_UNCONFIGURED；非空必须为合法 32 字节公钥。
	AppPublicKey string `toml:"app_public_key"`
}

// defaults 返回未配置任何字段时的默认启动级配置（派生目录由 applyDerivedDirs 填充）。
func defaults() Config {
	return Config{
		ListenAddr: defaultListenAddr,
		DataRoot:   defaultDataRoot,
		RunDir:     defaultRunDir,
		LogLevel:   defaultLogLevel,
	}
}

// applyDerivedDirs 填充空字段并按 DataRoot 派生 DataDir/AppsDir。
func applyDerivedDirs(cfg *Config) {
	if cfg.DataRoot == "" {
		cfg.DataRoot = defaultDataRoot
	}
	if cfg.DataDir == "" {
		cfg.DataDir = filepath.Join(cfg.DataRoot, "data")
	}
	if cfg.AppsDir == "" {
		cfg.AppsDir = filepath.Join(cfg.DataRoot, "apps")
	}
	if cfg.RunDir == "" {
		cfg.RunDir = defaultRunDir
	}
}

// Load 读取并解析 TOML 配置文件。
// 文件不存在时返回默认值；字段为空时补默认值；TLS 证书与私钥必须成对设置。
// 参数 path 为配置文件路径。返回配置与错误。
func Load(path string) (Config, error) {
	cfg := defaults()
	if path == "" {
		applyDerivedDirs(&cfg)
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			applyDerivedDirs(&cfg)
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaultListenAddr
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = defaultLogLevel
	}
	applyDerivedDirs(&cfg)
	if (cfg.TLSCert == "") != (cfg.TLSKey == "") {
		return cfg, errors.New("tls_cert and tls_key must be set together")
	}
	// 应用授权公钥在启动配置阶段校验格式，避免服务运行后所有安装才失败；
	// 空值不报错，由安装入口按“未配置公钥”拒绝（fail-closed）。
	if cfg.AppPublicKey != "" {
		key, err := base64.StdEncoding.DecodeString(cfg.AppPublicKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return cfg, errors.New("app_public_key must be base64-encoded 32-byte ed25519 public key")
		}
	}
	return cfg, nil
}
