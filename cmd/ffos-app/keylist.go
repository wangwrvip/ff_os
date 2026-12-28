package main

// 本文件实现平台方授权列表 app-key-list.json 的读取、合并与序列化：
// 每次 ffos-app sign 成功签发后，把一个授权记录追加/更新到列表，
// 便于平台方集中掌握已授权的 appId、appName、生成的 key 文件与签发时间。
// 列表只保存公开信息（含公开签名），绝不保存平台私钥或私钥内容。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"ffos/internal/apps"
)

// 授权列表与默认文件名常量。
const (
	// appKeyListSchemaVersion 是 app-key-list.json 的格式版本，当前固定为 1。
	appKeyListSchemaVersion = 1
	// appKeyListMaxBytes 是列表文件允许读取的最大字节数（4 MiB），避免异常大文件拖垮 CLI。
	appKeyListMaxBytes = 4 << 20
	// defaultAppKeyOutFileName 是未指定 --out 时在当前目录生成的授权 key 文件名。
	defaultAppKeyOutFileName = "app-key.json"
	// defaultAppKeyListFileName 是未指定 --list 时在平台私钥同目录维护的授权列表文件名。
	defaultAppKeyListFileName = "app-key-list.json"
)

// appKeyList 是 app-key-list.json 的顶层 JSON 结构。
type appKeyList struct {
	// SchemaVersion 是列表格式版本，当前固定为 1。
	SchemaVersion int `json:"schemaVersion"`
	// Apps 是按签发顺序保存的授权记录列表；同一 appId+appName 重复签到时原地更新。
	Apps []appKeyListEntry `json:"apps"`
}

// appKeyListEntry 是授权列表中的单条记录（只含公开信息，不含私钥）。
type appKeyListEntry struct {
	// AppID 是应用 manifest.id，与签发 key 的 appId 一致。
	AppID string `json:"appId"`
	// AppName 是应用 manifest.name，与签发 key 的 appName 逐字节一致。
	AppName string `json:"appName"`
	// Permissions 是本次授权签名的权限列表（字典序，空列表表示无特权权限），与 app-key.json 的 permissions 一致。
	Permissions []string `json:"permissions"`
	// Alg 是签名算法，当前固定为 ed25519。
	Alg string `json:"alg"`
	// KeyFile 是本次生成的 app-key.json 输出文件的绝对路径，便于平台方查找交付物。
	KeyFile string `json:"keyFile"`
	// AuthorizedAt 是签发时间（RFC3339 UTC），每次重新签发同一应用时更新。
	AuthorizedAt string `json:"authorizedAt"`
	// Signature 是 app-key.json 中的公开 Ed25519 签名（Base64），用于核对签发内容。
	Signature string `json:"signature"`
}

// defaultAppKeyListPath 返回平台私钥同目录下的默认授权列表路径。
// 参数 keyPath 为平台私钥路径；无目录部分时返回当前目录下的默认文件名。
func defaultAppKeyListPath(keyPath string) string {
	return filepath.Join(filepath.Dir(keyPath), defaultAppKeyListFileName)
}

// prepareAppKeyListUpdate 读取现有授权列表（不存在视为空列表），合并本次签发记录并返回新 JSON 字节。
// 参数 listPath 为列表文件路径；key 为本次签发的 AppKey；keyFile 为授权 key 输出路径；
// now 为签发时间（UTC 格式化）。
// 返回带末尾换行的格式化 JSON；现有列表损坏/超限/版本不兼容/IO 错误时返回错误且不覆盖文件。
// 注意：同一 appId+appName 的记录原地更新（避免重复），不同 appId 或名称则追加到末尾。
func prepareAppKeyListUpdate(listPath string, key apps.AppKey, keyFile string, now time.Time) ([]byte, error) {
	list := appKeyList{SchemaVersion: appKeyListSchemaVersion, Apps: []appKeyListEntry{}}
	data, err := os.ReadFile(listPath)
	switch {
	case err == nil:
		if len(data) > appKeyListMaxBytes {
			return nil, fmt.Errorf("授权列表超过 %d 字节上限", appKeyListMaxBytes)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		// 拒绝未知字段，避免列表格式损坏或拼写错误被静默忽略。
		dec.DisallowUnknownFields()
		var parsed appKeyList
		if err := dec.Decode(&parsed); err != nil {
			return nil, fmt.Errorf("解析授权列表失败: %w", err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, errors.New("解析授权列表失败: 存在多余内容")
		}
		if parsed.SchemaVersion != appKeyListSchemaVersion {
			return nil, fmt.Errorf("授权列表 schemaVersion=%d，仅支持 %d", parsed.SchemaVersion, appKeyListSchemaVersion)
		}
		if parsed.Apps == nil {
			parsed.Apps = []appKeyListEntry{}
		}
		list = parsed
	case errors.Is(err, os.ErrNotExist):
		// 首次签到时自动创建新列表。
	default:
		return nil, fmt.Errorf("读取授权列表失败: %w", err)
	}
	// 列表记录中的权限顺序固定为签发时归一化后的顺序（空列表写成 []，不省略字段）。
	perms := key.Permissions
	if perms == nil {
		perms = []string{}
	}
	entry := appKeyListEntry{
		AppID:        key.AppID,
		AppName:      key.AppName,
		Permissions:  perms,
		Alg:          key.Alg,
		KeyFile:      keyFile,
		AuthorizedAt: now.UTC().Format(time.RFC3339),
		Signature:    key.Signature,
	}
	updated := false
	for i := range list.Apps {
		if list.Apps[i].AppID == key.AppID && list.Apps[i].AppName == key.AppName {
			list.Apps[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		list.Apps = append(list.Apps, entry)
	}
	encoded, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("编码授权列表失败: %w", err)
	}
	return append(encoded, '\n'), nil
}

// ensureParentDir 确保目标文件所在目录存在，不存在时递归创建（0755）。
// 参数 path 为目标文件路径；返回创建目录失败或路径不是目录的错误。
func ensureParentDir(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录失败 %s: %w", dir, err)
	}
	return nil
}

// sameFilePath 判断两个路径是否指向同一位置（按绝对路径清理后比较，不解析符号链接）。
// 参数 a、b 为文件路径；解析失败时退化为 Clean 比较。
func sameFilePath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		aa = filepath.Clean(a)
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		bb = filepath.Clean(b)
	}
	return aa == bb
}
