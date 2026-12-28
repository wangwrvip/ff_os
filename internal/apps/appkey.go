package apps

// 本文件实现应用安装授权 key：平台方签名 key 的格式、解析、验签、
// 密钥对生成与私钥 PEM 编解码。授权 key 是公开签名文件 app-key.json，
// 绑定 manifest.id、manifest.name 与 manifest.permissions（权限列表）；
// 平台私钥只在平台方离线持有。

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 授权 key 文件与格式常量。
const (
	// AppKeyFileName 是应用包根目录下的授权 key 文件名。
	AppKeyFileName = "app-key.json"
	// AppKeySchemaVersionV1 是最初的授权 key 格式：签名原文只绑定 appId 与 appName，
	// 等价于仅授权“无权限”应用（manifest.permissions 为空）；保留只读兼容以支持存量无权限应用重装。
	AppKeySchemaVersionV1 = 1
	// AppKeySchemaVersionV2 是当前授权 key 格式：签名原文额外绑定 permissions（权限列表），
	// 平台签发的权限不能被篡改，且 manifest 新增权限后旧 key 自动失效。
	AppKeySchemaVersionV2 = 2
	// AppKeySchemaVersion 是签发新授权 key 时使用的格式版本。
	AppKeySchemaVersion = AppKeySchemaVersionV2
	// AppKeyAlgEd25519 是唯一支持的签名算法标识。
	AppKeyAlgEd25519 = "ed25519"
	// AppKeyMaxBytes 是 app-key.json 允许的最大字节数（16 KiB）。
	AppKeyMaxBytes = 16 << 10
	// appKeySigningPrefixV1 是 v1 签名原文前缀（只含版本与换行，兼容历史 key）。
	appKeySigningPrefixV1 = "ffos-app-key:v1\n"
	// appKeySigningPrefixV2 是 v2 签名原文前缀（后接规范化 JSON 载荷）。
	appKeySigningPrefixV2 = "ffos-app-key:v2\n"
)

// 授权 key 校验错误哨兵；HTTP 层据此映射 403 语义错误码。
var (
	// ErrAppKeyInvalid 表示授权 key 缺失、格式非法、签名错误或与应用不匹配。
	ErrAppKeyInvalid = errors.New("app authorization key invalid")
	// ErrAppKeyUnconfigured 表示 ffos 未配置平台公钥 app_public_key。
	ErrAppKeyUnconfigured = errors.New("app authorization key not configured")
)

// AppKey 是 app-key.json 的 JSON 结构。
// 注意：该结构是公开签名文件，不包含平台私钥；安装后随应用文件保留。
type AppKey struct {
	// SchemaVersion 是授权 key 格式版本：1（历史，仅无权限应用）或 2（包含 permissions 绑定）。
	SchemaVersion int `json:"schemaVersion"`
	// Alg 是签名算法，当前固定为 "ed25519"。
	Alg string `json:"alg"`
	// AppID 是绑定的应用 manifest.id。
	AppID string `json:"appId"`
	// AppName 是绑定的应用 manifest.name（逐字节匹配）。
	AppName string `json:"appName"`
	// Permissions 是平台方授权该应用声明的权限列表（白名单子集，签发时按字典序排序、去重）。
	// schemaVersion 2 可为空数组；schemaVersion 1 必须为空（旧 key 仅对无权限应用有效）。
	Permissions []string `json:"permissions"`
	// Signature 是标准 Base64 编码的 64 字节 Ed25519 签名。
	Signature string `json:"signature"`
}

// appKeySignedPayload 是 v2 签名原文中参与签名的规范化载荷。
type appKeySignedPayload struct {
	AppID       string   `json:"appId"`
	AppName     string   `json:"appName"`
	Permissions []string `json:"permissions"`
}

// normalizePermissions 返回权限列表的排序副本（空列表返回非 nil 空切片），
// 使签名原文与 app-key.json 中的 permissions 顺序稳定、不受 manifest 书写顺序影响。
func normalizePermissions(perms []string) []string {
	out := make([]string, len(perms))
	copy(out, perms)
	sort.Strings(out)
	return out
}

// checkPermissionList 校验权限列表只包含白名单权限且无重复。
// 返回 nil 或说明错误（unknown/duplicate）；不包装错误哨兵，由调用方决定包装类型。
func checkPermissionList(perms []string) error {
	seen := make(map[string]struct{}, len(perms))
	for _, p := range perms {
		if _, ok := knownPermissions[p]; !ok {
			return fmt.Errorf("unknown permission %q", p)
		}
		if _, dup := seen[p]; dup {
			return fmt.Errorf("duplicate permission %q", p)
		}
		seen[p] = struct{}{}
	}
	return nil
}

// equalStringSlices 判断两个已排序字符串切片逐元素相等。
func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// AppKeySigningMessage 返回 v2 授权 key 的签名原文。
// 参数 appID 为 manifest.id；appName 为 manifest.name（逐字节保留）；
// permissions 为该应用被授权声明的权限列表（内部按字典序排序后参与签名，顺序无关）。
// 返回固定前缀 "ffos-app-key:v2\n" + 规范化 JSON 载荷的 UTF-8 字节串；
// JSON 关闭 HTML 转义，包含 appId、appName 与排序后的 permissions 三个字段。
func AppKeySigningMessage(appID, appName string, permissions []string) []byte {
	payload := appKeySignedPayload{
		AppID:       appID,
		AppName:     appName,
		Permissions: normalizePermissions(permissions),
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// 关闭 HTML 转义，避免 appName 中的 & < > 被改写，便于文档/外部工具按同一规则复算签名原文。
	enc.SetEscapeHTML(false)
	// 结构字段固定，序列化不会失败；Encode 会在末尾追加换行，去掉后与前缀拼接。
	_ = enc.Encode(payload)
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	msg := make([]byte, 0, len(appKeySigningPrefixV2)+len(body))
	msg = append(msg, appKeySigningPrefixV2...)
	return append(msg, body...)
}

// appKeySigningMessageV1 返回 v1 历史授权 key 的签名原文（只绑定 appId 与 appName）。
// 仅用于验签存量无权限应用的 key；新签发一律使用 v2（含 permissions）。
func appKeySigningMessageV1(appID, appName string) []byte {
	return []byte(appKeySigningPrefixV1 + appID + "\n" + appName)
}

// DecodeAppPublicKey 解码配置中的平台 Ed25519 公钥。
// 参数 encoded 为标准 Base64 编码的 32 字节原始公钥。
// 返回公钥字节或解码/长度错误（包装 ErrAppKeyInvalid）。
func DecodeAppPublicKey(encoded string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: public key is not valid base64", ErrAppKeyInvalid)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: public key must be %d bytes", ErrAppKeyInvalid, ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// ParseAppKey 解析并校验 app-key.json 的格式（不做 manifest 绑定与验签）。
// 参数 data 为文件内容，最大 AppKeyMaxBytes 字节。
// 返回解析后的 AppKey；格式错误返回包装 ErrAppKeyInvalid 的错误。
func ParseAppKey(data []byte) (AppKey, error) {
	if len(data) > AppKeyMaxBytes {
		return AppKey{}, fmt.Errorf("%w: key file exceeds size limit", ErrAppKeyInvalid)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	// 与 manifest 解析一致：拒绝未知字段，避免拼写错误被静默忽略。
	dec.DisallowUnknownFields()
	var key AppKey
	if err := dec.Decode(&key); err != nil {
		return AppKey{}, fmt.Errorf("%w: parse app key: %v", ErrAppKeyInvalid, err)
	}
	// 拒绝 JSON 后附加的多余内容。
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return AppKey{}, fmt.Errorf("%w: unexpected trailing data", ErrAppKeyInvalid)
	}
	if err := validateAppKeyFields(key); err != nil {
		return AppKey{}, err
	}
	return key, nil
}

// validateAppKeyFields 校验 AppKey 字段取值与签名编码（不验签、不比对 manifest）。
func validateAppKeyFields(key AppKey) error {
	if key.SchemaVersion != AppKeySchemaVersionV1 && key.SchemaVersion != AppKeySchemaVersionV2 {
		return fmt.Errorf("%w: schemaVersion must be %d or %d", ErrAppKeyInvalid, AppKeySchemaVersionV1, AppKeySchemaVersionV2)
	}
	if key.Alg != AppKeyAlgEd25519 {
		return fmt.Errorf("%w: alg must be %s", ErrAppKeyInvalid, AppKeyAlgEd25519)
	}
	if !appIDPattern.MatchString(key.AppID) {
		return fmt.Errorf("%w: invalid appId", ErrAppKeyInvalid)
	}
	if key.AppName == "" || strings.ContainsRune(key.AppName, 0) {
		return fmt.Errorf("%w: appName is required", ErrAppKeyInvalid)
	}
	// v1 旧格式签名原文不包含权限，因此不允许携带权限声明（避免未签名字段被信任）。
	if key.SchemaVersion == AppKeySchemaVersionV1 && len(key.Permissions) > 0 {
		return fmt.Errorf("%w: schemaVersion 1 app key cannot carry permissions", ErrAppKeyInvalid)
	}
	if err := checkPermissionList(key.Permissions); err != nil {
		return fmt.Errorf("%w: %v", ErrAppKeyInvalid, err)
	}
	sig, err := base64.StdEncoding.DecodeString(key.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature must be %d bytes base64", ErrAppKeyInvalid, ed25519.SignatureSize)
	}
	return nil
}

// CheckAppKeyPermissions 校验授权 key 中的 permissions 与 manifest.permissions 是否一致。
// 参数 key 为已解析授权 key；manifest 为已解析 manifest。
// 权限列表按字典序归一化后按集合比较（顺序无关），v1 key 的权限集合恒为空。
// 返回 nil 表示一致；否则返回包装 ErrAppKeyInvalid 的错误。
func CheckAppKeyPermissions(key AppKey, manifest Manifest) error {
	if err := checkPermissionList(key.Permissions); err != nil {
		return fmt.Errorf("%w: %v", ErrAppKeyInvalid, err)
	}
	if err := checkPermissionList(manifest.Permissions); err != nil {
		return fmt.Errorf("%w: manifest permissions invalid: %v", ErrAppKeyInvalid, err)
	}
	if !equalStringSlices(normalizePermissions(key.Permissions), normalizePermissions(manifest.Permissions)) {
		return fmt.Errorf("%w: app key permissions do not match manifest permissions", ErrAppKeyInvalid)
	}
	return nil
}

// VerifyAppKey 校验授权 key 的字段、绑定关系（id/name/permissions）与 Ed25519 签名。
// 参数 key 为已解析授权 key；manifest 为应用 manifest；publicKey 为平台公钥。
// 返回 nil 表示通过；否则返回包装 ErrAppKeyInvalid 的错误（不输出签名内容）。
// 注意：权限必须同时满足“与 manifest 一致”且“在签名原文内”；任何一方的权限被篡改都会失败。
func VerifyAppKey(key AppKey, manifest Manifest, publicKey ed25519.PublicKey) error {
	if err := validateAppKeyFields(key); err != nil {
		return err
	}
	if key.AppID != manifest.ID {
		return fmt.Errorf("%w: appId does not match manifest id", ErrAppKeyInvalid)
	}
	if key.AppName != manifest.Name {
		return fmt.Errorf("%w: appName does not match manifest name", ErrAppKeyInvalid)
	}
	if err := CheckAppKeyPermissions(key, manifest); err != nil {
		return err
	}
	if len(publicKey) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: platform public key is invalid", ErrAppKeyInvalid)
	}
	sig, err := base64.StdEncoding.DecodeString(key.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid signature encoding", ErrAppKeyInvalid)
	}
	// 按 key 声明的格式版本选择签名原文：v1 不含权限（仅空权限集合），v2 含规范化后的 permissions。
	message := AppKeySigningMessage(key.AppID, key.AppName, key.Permissions)
	if key.SchemaVersion == AppKeySchemaVersionV1 {
		message = appKeySigningMessageV1(key.AppID, key.AppName)
	}
	if !ed25519.Verify(publicKey, message, sig) {
		return fmt.Errorf("%w: signature verification failed", ErrAppKeyInvalid)
	}
	return nil
}

// VerifyAppKeyDir 读取应用根目录的 app-key.json 并校验绑定与签名。
// 参数 dir 为解压后的应用根目录；manifest 为已解析 manifest；publicKey 为平台公钥。
// 返回 nil 表示通过；缺失、非常规文件、超限、解析失败或签名不匹配返回 ErrAppKeyInvalid 包装。
// 注意：只接受常规文件，不跟随符号链接；错误信息不包含签名原文。
func VerifyAppKeyDir(dir string, manifest Manifest, publicKey ed25519.PublicKey) error {
	path := filepath.Join(dir, AppKeyFileName)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s is required", ErrAppKeyInvalid, AppKeyFileName)
		}
		return fmt.Errorf("%w: stat app key: %v", ErrAppKeyInvalid, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: app key must be a regular file", ErrAppKeyInvalid)
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: open app key: %v", ErrAppKeyInvalid, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, AppKeyMaxBytes+1))
	if err != nil {
		return fmt.Errorf("%w: read app key: %v", ErrAppKeyInvalid, err)
	}
	if len(data) > AppKeyMaxBytes {
		return fmt.Errorf("%w: key file exceeds size limit", ErrAppKeyInvalid)
	}
	key, err := ParseAppKey(data)
	if err != nil {
		return err
	}
	return VerifyAppKey(key, manifest, publicKey)
}

// GenerateAppKeyPair 使用加密安全随机源生成 Ed25519 密钥对。
// 返回私钥、公钥或随机源错误。
func GenerateAppKeyPair() (ed25519.PrivateKey, ed25519.PublicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate ed25519 key: %w", err)
	}
	return priv, pub, nil
}

// EncodeAppPrivateKeyPEM 把 Ed25519 私钥编码为 PKCS#8 PEM 文本（"PRIVATE KEY"）。
// 参数 key 为 64 字节 Ed25519 私钥。返回 PEM 字节或编码错误。
func EncodeAppPrivateKeyPEM(key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid ed25519 private key")
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("marshal pkcs8 private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ParseAppPrivateKeyPEM 解析平台私钥 PEM（PKCS#8 Ed25519）。
// 参数 data 为 PEM 文本；返回私钥或格式/类型错误。
func ParseAppPrivateKeyPEM(data []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("invalid private key PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse pkcs8 private key: %w", err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("private key is not ed25519")
	}
	return key, nil
}

// SignAppKeyByIDName 直接按应用 id、显示名称与授权权限列表签发 v2 授权 key，
// 不需要完整 manifest 或应用目录。
// 参数 privateKey 为平台 Ed25519 私钥（64 字节）；
// appID 为应用 manifest.id，必须符合小写反向域名格式；
// appName 为应用 manifest.name，不能为空/全空白或包含 NUL，签名按字节原样绑定；
// permissions 为授权该应用声明的权限列表（可为空；只允许白名单权限且不可重复，按字典序写入签名原文与 key）。
// 返回包含绑定字段、权限列表与签名的 AppKey；私钥非法、id/name 不合法或权限非法返回错误。
// 注意：签名原文与 SignAppKey 完全一致；调用方必须保证 id/name/permissions 与最终 manifest 完全一致。
func SignAppKeyByIDName(privateKey ed25519.PrivateKey, appID, appName string, permissions []string) (AppKey, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return AppKey{}, errors.New("invalid ed25519 private key")
	}
	if !appIDPattern.MatchString(appID) {
		return AppKey{}, fmt.Errorf("%w: invalid app id %q", ErrInvalid, appID)
	}
	if strings.TrimSpace(appName) == "" || strings.ContainsRune(appName, 0) {
		return AppKey{}, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if err := checkPermissionList(permissions); err != nil {
		return AppKey{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	perms := normalizePermissions(permissions)
	sig := ed25519.Sign(privateKey, AppKeySigningMessage(appID, appName, perms))
	return AppKey{
		SchemaVersion: AppKeySchemaVersion,
		Alg:           AppKeyAlgEd25519,
		AppID:         appID,
		AppName:       appName,
		Permissions:   perms,
		Signature:     base64.StdEncoding.EncodeToString(sig),
	}, nil
}

// SignAppKey 为应用 manifest 签发 v2 授权 key（绑定 id、name 与 permissions）。
// 参数 privateKey 为平台 Ed25519 私钥；manifest 为已通过校验的应用 manifest。
// 返回包含 appId/appName/permissions 与签名的 AppKey；manifest 非法或私钥非法返回错误。
// 注意：签名覆盖 manifest.id、manifest.name 与 manifest.permissions；任一变化后旧 key 自动失效。
func SignAppKey(privateKey ed25519.PrivateKey, manifest Manifest) (AppKey, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return AppKey{}, errors.New("invalid ed25519 private key")
	}
	if err := ValidateManifest(manifest); err != nil {
		return AppKey{}, err
	}
	return SignAppKeyByIDName(privateKey, manifest.ID, manifest.Name, manifest.Permissions)
}
