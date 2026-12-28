package apps

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testAppKeyManifest 返回应用授权 key 测试用 manifest（静态应用）。
func testAppKeyManifest() Manifest {
	return Manifest{
		SchemaVersion: 1,
		ID:            "com.example.demo",
		Name:          "示例应用",
		Version:       "1.0.0",
		Icon:          "icon.svg",
		Entry:         Entry{Type: "iframe", Path: "/"},
		Trust:         "trusted",
	}
}

// marshalTestAppKey 将 AppKey 序列化为 JSON 字节。
func marshalTestAppKey(t *testing.T, key AppKey) []byte {
	t.Helper()
	data, err := json.Marshal(key)
	if err != nil {
		t.Fatalf("marshal app key: %v", err)
	}
	return data
}

// TestAppKeyGenerateSignVerify 验证密钥对生成、私钥 PEM 编解码、签发与验签。
func TestAppKeyGenerateSignVerify(t *testing.T) {
	priv, pub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatalf("GenerateAppKeyPair: %v", err)
	}
	if len(priv) != ed25519.PrivateKeySize || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("key sizes = (%d,%d)", len(priv), len(pub))
	}
	encodedPub := base64.StdEncoding.EncodeToString(pub)
	decodedPub, err := DecodeAppPublicKey(encodedPub)
	if err != nil || string(decodedPub) != string(pub) {
		t.Fatalf("DecodeAppPublicKey = %v err=%v", decodedPub, err)
	}
	for _, bad := range []string{"", "not-base64***", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := DecodeAppPublicKey(bad); err == nil {
			t.Errorf("DecodeAppPublicKey(%q) should fail", bad)
		}
	}

	pemData, err := EncodeAppPrivateKeyPEM(priv)
	if err != nil {
		t.Fatalf("EncodeAppPrivateKeyPEM: %v", err)
	}
	if !strings.Contains(string(pemData), "PRIVATE KEY") {
		t.Fatalf("private pem = %q", pemData)
	}
	parsedPriv, err := ParseAppPrivateKeyPEM(pemData)
	if err != nil || string(parsedPriv) != string(priv) {
		t.Fatalf("ParseAppPrivateKeyPEM = %v err=%v", parsedPriv, err)
	}
	if _, err := ParseAppPrivateKeyPEM([]byte("bad pem")); err == nil {
		t.Error("ParseAppPrivateKeyPEM bad data should fail")
	}

	m := testAppKeyManifest()
	key, err := SignAppKey(priv, m)
	if err != nil {
		t.Fatalf("SignAppKey: %v", err)
	}
	if key.SchemaVersion != AppKeySchemaVersionV2 || key.Alg != "ed25519" || key.AppID != m.ID || key.AppName != m.Name {
		t.Fatalf("signed key = %+v", key)
	}
	if key.Permissions == nil || len(key.Permissions) != 0 {
		t.Errorf("no-permission manifest signed key permissions = %v, want empty non-nil slice", key.Permissions)
	}
	parsed, err := ParseAppKey(marshalTestAppKey(t, key))
	if err != nil {
		t.Fatalf("ParseAppKey: %v", err)
	}
	if err := VerifyAppKey(parsed, m, pub); err != nil {
		t.Fatalf("VerifyAppKey: %v", err)
	}
	// 服务应用同样只需绑定 id/name。
	service := m
	service.Service = &Service{Command: []string{"bin/app"}, Upstream: Upstream{Kind: "unix"}}
	if err := VerifyAppKey(parsed, service, pub); err != nil {
		t.Fatalf("VerifyAppKey service: %v", err)
	}
	// 带权限的 manifest：签发 key 必须绑定 permissions，且与 manifest 权限顺序无关。
	rootManifest := m
	rootManifest.SchemaVersion = 2
	rootManifest.Service = &Service{Command: []string{"bin/app"}, Upstream: Upstream{Kind: "unix"}}
	rootManifest.Permissions = []string{"root"}
	rootKey, err := SignAppKey(priv, rootManifest)
	if err != nil {
		t.Fatalf("SignAppKey root: %v", err)
	}
	if len(rootKey.Permissions) != 1 || rootKey.Permissions[0] != PermissionRoot {
		t.Fatalf("root key permissions = %v, want [root]", rootKey.Permissions)
	}
	if err := VerifyAppKey(rootKey, rootManifest, pub); err != nil {
		t.Fatalf("VerifyAppKey root: %v", err)
	}
	// 权限顺序不同（manifest 写 docker,root 或 root,docker）签名原文归一化一致。
	ordered := rootManifest
	ordered.Permissions = []string{PermissionDocker, PermissionRoot}
	keyA, err := SignAppKey(priv, ordered)
	if err != nil {
		t.Fatalf("SignAppKey ordered A: %v", err)
	}
	reordered := rootManifest
	reordered.Permissions = []string{PermissionRoot, PermissionDocker}
	keyB, err := SignAppKey(priv, reordered)
	if err != nil {
		t.Fatalf("SignAppKey ordered B: %v", err)
	}
	if !equalStringSlices(keyA.Permissions, keyB.Permissions) || keyA.Signature != keyB.Signature {
		t.Errorf("permission order changed signed key: A=%v B=%v", keyA.Permissions, keyB.Permissions)
	}
	if err := VerifyAppKey(keyA, reordered, pub); err != nil {
		t.Fatalf("VerifyAppKey order-insensitive: %v", err)
	}
}

// TestVerifyAppKeyRejectsInvalid 覆盖签名、算法、版本、绑定字段与服务端公钥错误。
func TestVerifyAppKeyRejectsInvalid(t *testing.T) {
	priv, pub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	_, otherPub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	m := testAppKeyManifest()
	key, err := SignAppKey(priv, m)
	if err != nil {
		t.Fatal(err)
	}
	clone := func() AppKey { return key }

	cases := []struct {
		name string
		mod  func(*AppKey)
		pub  ed25519.PublicKey
	}{
		{"wrong signature", func(k *AppKey) { k.Signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)) }, pub},
		{"alg", func(k *AppKey) { k.Alg = "rsa" }, pub},
		{"schema", func(k *AppKey) { k.SchemaVersion = 3 }, pub},
		{"permissions tampered", func(k *AppKey) { k.Permissions = []string{PermissionRoot} }, pub},
		{"app id", func(k *AppKey) { k.AppID = "com.example.other" }, pub},
		{"app name", func(k *AppKey) { k.AppName = "另一个名称" }, pub},
		{"wrong public key", func(k *AppKey) {}, otherPub},
		{"short public key", func(k *AppKey) {}, ed25519.PublicKey{1, 2, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := clone()
			if tc.mod != nil {
				tc.mod(&k)
			}
			if err := VerifyAppKey(k, m, tc.pub); !errors.Is(err, ErrAppKeyInvalid) {
				t.Errorf("VerifyAppKey err = %v, want ErrAppKeyInvalid", err)
			}
		})
	}
	// 修改绑定后即使重新序列化也应被 Parse/Verify 拒绝；v1 不允许携带权限。
	for _, raw := range []string{
		`{}`,
		`{"schemaVersion":1,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","signature":"AAAA","extra":1}`,
		`{"schemaVersion":1,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","signature":"notbase64"}`,
		`{"schemaVersion":1,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","permissions":["root"],"signature":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="}`,
		`{"schemaVersion":2,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","permissions":["netadmin"],"signature":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="}`,
		`{"schemaVersion":2,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","permissions":["root","root"],"signature":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="}`,
	} {
		if _, err := ParseAppKey([]byte(raw)); !errors.Is(err, ErrAppKeyInvalid) {
			t.Errorf("ParseAppKey(%s) err = %v, want ErrAppKeyInvalid", raw, err)
		}
	}
	if _, err := ParseAppKey(make([]byte, AppKeyMaxBytes+1)); !errors.Is(err, ErrAppKeyInvalid) {
		t.Errorf("oversized ParseAppKey err = %v, want ErrAppKeyInvalid", err)
	}
}

// TestVerifyAppKeyDir 覆盖应用根目录读取、缺失/非法/符号链接/成功路径。
func TestVerifyAppKeyDir(t *testing.T) {
	priv, pub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	m := testAppKeyManifest()
	key, err := SignAppKey(priv, m)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := VerifyAppKeyDir(dir, m, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Fatalf("missing key err = %v, want ErrAppKeyInvalid", err)
	}
	keyPath := filepath.Join(dir, AppKeyFileName)
	if err := os.WriteFile(keyPath, marshalTestAppKey(t, key), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAppKeyDir(dir, m, pub); err != nil {
		t.Fatalf("VerifyAppKeyDir: %v", err)
	}
	// manifest 在签发后新增权限（key 权限仍为空）必须拒绝：权限被绑定进签名。
	withRoot := m
	withRoot.SchemaVersion = 2
	withRoot.Service = &Service{Command: []string{"bin/app"}, Upstream: Upstream{Kind: "unix"}}
	withRoot.Permissions = []string{PermissionRoot}
	if err := VerifyAppKeyDir(dir, withRoot, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Fatalf("manifest permission escalated err = %v, want ErrAppKeyInvalid", err)
	}
	// 符号链接文件必须拒绝。
	linkDir := t.TempDir()
	if err := os.Symlink(keyPath, filepath.Join(linkDir, AppKeyFileName)); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAppKeyDir(linkDir, m, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Fatalf("symlink key err = %v, want ErrAppKeyInvalid", err)
	}
	// 文件超限拒绝。
	bigDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(bigDir, AppKeyFileName), make([]byte, AppKeyMaxBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAppKeyDir(bigDir, m, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Fatalf("oversized key err = %v, want ErrAppKeyInvalid", err)
	}
}

// TestSignAppKeyByIDName 验证无需 manifest/应用目录即可按 id/name/permissions 签发并验签。
func TestSignAppKeyByIDName(t *testing.T) {
	priv, pub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	key, err := SignAppKeyByIDName(priv, "com.example.direct", "直签应用", nil)
	if err != nil {
		t.Fatalf("SignAppKeyByIDName: %v", err)
	}
	manifest := Manifest{ID: "com.example.direct", Name: "直签应用"}
	if err := VerifyAppKey(key, manifest, pub); err != nil {
		t.Fatalf("VerifyAppKey: %v", err)
	}
	// 同一 id/name 使用同一私钥签发的签名具有确定性，与 manifest 模式结果一致。
	manifestKey, err := SignAppKey(priv, testAppKeyManifest())
	if err != nil {
		t.Fatal(err)
	}
	directSame, err := SignAppKeyByIDName(priv, testAppKeyManifest().ID, testAppKeyManifest().Name, nil)
	if err != nil {
		t.Fatal(err)
	}
	if directSame.Signature != manifestKey.Signature || directSame.SchemaVersion != manifestKey.SchemaVersion ||
		!equalStringSlices(directSame.Permissions, manifestKey.Permissions) {
		t.Errorf("direct sign = %+v, manifest sign = %+v", directSame, manifestKey)
	}
	// 带权限直签：permissions 参与签名原文，验签必须与 manifest 权限一致。
	rootManifest := Manifest{ID: "com.example.direct", Name: "直签应用", Permissions: []string{PermissionRoot}}
	rootKey, err := SignAppKeyByIDName(priv, "com.example.direct", "直签应用", []string{PermissionRoot})
	if err != nil {
		t.Fatalf("SignAppKeyByIDName root: %v", err)
	}
	if err := VerifyAppKey(rootKey, rootManifest, pub); err != nil {
		t.Fatalf("VerifyAppKey root: %v", err)
	}
	// 无权限直签 key 不能用于带权限 manifest。
	if err := VerifyAppKey(key, rootManifest, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Errorf("no-permission key for root manifest err = %v, want ErrAppKeyInvalid", err)
	}
	// 篡改 key 的 permissions（把 root 加进无权限 key）会被 manifest 比对与签名双重拒绝。
	tampered := key
	tampered.Permissions = []string{PermissionRoot}
	if err := VerifyAppKey(tampered, rootManifest, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Errorf("tampered key err = %v, want ErrAppKeyInvalid", err)
	}
	badCases := []struct {
		name    string
		priv    ed25519.PrivateKey
		appID   string
		appName string
		perms   []string
	}{
		{"bad id upper", priv, "Com.Example.Bad", "Bad", nil},
		{"bad id slash", priv, "com/example", "Bad", nil},
		{"empty name", priv, "com.example.direct", "", nil},
		{"blank name", priv, "com.example.direct", "   ", nil},
		{"nul name", priv, "com.example.direct", "bad\x00name", nil},
		{"bad private key", ed25519.PrivateKey{1, 2, 3}, "com.example.direct", "Direct", nil},
		{"unknown permission", priv, "com.example.direct", "Direct", []string{"netadmin"}},
		{"duplicate permission", priv, "com.example.direct", "Direct", []string{PermissionRoot, PermissionRoot}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := SignAppKeyByIDName(tc.priv, tc.appID, tc.appName, tc.perms); err == nil {
				t.Errorf("SignAppKeyByIDName(%q,%q,%v) should fail", tc.appID, tc.appName, tc.perms)
			}
		})
	}
}

// TestLegacyV1AppKeyCompatibility 验证历史 schemaVersion 1 授权 key（仅绑定 id/name）
// 只能用于 manifest 无权限的应用，且 manifest 声明权限时被拒绝。
func TestLegacyV1AppKeyCompatibility(t *testing.T) {
	priv, pub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	m := testAppKeyManifest()
	// 构造历史 v1 key：签名原文 ffos-app-key:v1\n<id>\n<name>。
	sig := ed25519.Sign(priv, appKeySigningMessageV1(m.ID, m.Name))
	legacy := AppKey{
		SchemaVersion: AppKeySchemaVersionV1,
		Alg:           AppKeyAlgEd25519,
		AppID:         m.ID,
		AppName:       m.Name,
		Permissions:   []string{},
		Signature:     base64.StdEncoding.EncodeToString(sig),
	}
	if err := VerifyAppKey(legacy, m, pub); err != nil {
		t.Fatalf("legacy v1 key for no-permission manifest: %v", err)
	}
	// v1 key 不能用于声明了权限的 manifest（即使权限是空集以外的任何值）。
	root := m
	root.SchemaVersion = 2
	root.Service = &Service{Command: []string{"bin/app"}, Upstream: Upstream{Kind: "unix"}}
	root.Permissions = []string{PermissionRoot}
	if err := VerifyAppKey(legacy, root, pub); !errors.Is(err, ErrAppKeyInvalid) {
		t.Errorf("legacy v1 key for root manifest err = %v, want ErrAppKeyInvalid", err)
	}
	// 解析层面：v1 携带权限或 v2 缺少 permissions 字段（nil 视为空）以外均按规则处理。
	if _, err := ParseAppKey([]byte(`{"schemaVersion":1,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","permissions":[],"signature":"` + legacy.Signature + `"}`)); err != nil {
		t.Errorf("ParseAppKey legacy v1 with empty permissions: %v", err)
	}
}
