package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// EnsureSetupToken 确保数据目录下存在 0600 权限的初始化 token 文件。
// 已存在且非空则原样返回；否则生成新 token 写入 `<dataDir>/setup-token`。
// 参数 dataDir 为数据目录；返回 token 字符串与错误。
func EnsureSetupToken(dataDir string) (string, error) {
	path := filepath.Join(dataDir, "setup-token")
	if data, err := os.ReadFile(path); err == nil {
		token := strings.TrimSpace(string(data))
		if token != "" {
			if err := os.Chmod(path, 0o600); err != nil {
				return "", err
			}
			return token, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	raw, _, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(raw+"\n"), 0o600); err != nil {
		return "", err
	}
	return raw, nil
}
