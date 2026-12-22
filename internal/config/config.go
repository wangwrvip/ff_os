package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
)

// 默认启动级配置值。
const (
	defaultListenAddr = "0.0.0.0:8080"
	defaultDataDir    = "/var/lib/osdir"
	defaultLogLevel   = "info"
)

// Config 是启动级配置（只来自 config.toml），业务配置保存在 SQLite 中。
type Config struct {
	// ListenAddr 是 HTTP 监听地址（host:port）。
	ListenAddr string `toml:"listen_addr"`
	// DataDir 是数据目录（SQLite、setup-token 等）。
	DataDir string `toml:"data_dir"`
	// TLSCert 与 TLSKey 为可选的 TLS 证书/私钥路径，必须成对出现。
	TLSCert string `toml:"tls_cert"`
	TLSKey  string `toml:"tls_key"`
	// LogLevel 是日志级别（debug/info/warn/error）。
	LogLevel string `toml:"log_level"`
}

// defaults 返回未配置任何字段时的默认启动级配置。
func defaults() Config {
	return Config{
		ListenAddr: defaultListenAddr,
		DataDir:    defaultDataDir,
		LogLevel:   defaultLogLevel,
	}
}

// Load 读取并解析 TOML 配置文件。
// 文件不存在时返回默认值；字段为空时补默认值；TLS 证书与私钥必须成对设置。
// 参数 path 为配置文件路径。返回配置与错误。
func Load(path string) (Config, error) {
	cfg := defaults()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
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
	if cfg.DataDir == "" {
		cfg.DataDir = defaultDataDir
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = defaultLogLevel
	}
	if (cfg.TLSCert == "") != (cfg.TLSKey == "") {
		return cfg, errors.New("tls_cert and tls_key must be set together")
	}
	return cfg, nil
}
