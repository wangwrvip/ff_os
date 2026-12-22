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
	if key.SchemaVersion != 1 || key.Alg != "ed25519" || key.AppID != m.ID || key.AppName != m.Name {
		t.Fatalf("signed key = %+v", key)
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
		{"schema", func(k *AppKey) { k.SchemaVersion = 2 }, pub},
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
	// 修改绑定后即使重新序列化也应被 Parse/Verify 拒绝。
	for _, raw := range []string{
		`{}`,
		`{"schemaVersion":1,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","signature":"AAAA","extra":1}`,
		`{"schemaVersion":1,"alg":"ed25519","appId":"com.example.demo","appName":"示例应用","signature":"notbase64"}`,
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

// TestSignAppKeyByIDName 验证无需 manifest/应用目录即可按 id 与 name 签发并验签。
func TestSignAppKeyByIDName(t *testing.T) {
	priv, pub, err := GenerateAppKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	key, err := SignAppKeyByIDName(priv, "com.example.direct", "直签应用")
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
	directSame, err := SignAppKeyByIDName(priv, testAppKeyManifest().ID, testAppKeyManifest().Name)
	if err != nil {
		t.Fatal(err)
	}
	if directSame != manifestKey {
		t.Errorf("direct sign = %+v, manifest sign = %+v", directSame, manifestKey)
	}
	badCases := []struct {
		name    string
		priv    ed25519.PrivateKey
		appID   string
		appName string
	}{
		{"bad id upper", priv, "Com.Example.Bad", "Bad"},
		{"bad id slash", priv, "com/example", "Bad"},
		{"empty name", priv, "com.example.direct", ""},
		{"blank name", priv, "com.example.direct", "   "},
		{"nul name", priv, "com.example.direct", "bad\x00name"},
		{"bad private key", ed25519.PrivateKey{1, 2, 3}, "com.example.direct", "Direct"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := SignAppKeyByIDName(tc.priv, tc.appID, tc.appName); err == nil {
				t.Errorf("SignAppKeyByIDName(%q,%q) should fail", tc.appID, tc.appName)
			}
		})
	}
}
