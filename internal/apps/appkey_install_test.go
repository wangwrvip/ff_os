package apps

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testKeyJSONFor 用测试私钥为 manifestJSON 签发 app-key.json 内容。
func testKeyJSONFor(t *testing.T, manifestJSON string) string {
	t.Helper()
	return testSignedAppKeyJSON(t, manifestJSON)
}

// testMutatedKeyJSON 签发生成 key 后应用 mutate 再序列化，用于构造非法授权 key。
func testMutatedKeyJSON(t *testing.T, manifestJSON string, mutate func(*AppKey)) string {
	t.Helper()
	manifest, err := ParseManifest([]byte(manifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	key, err := SignAppKey(testAppKeyPrivateKey(), manifest)
	if err != nil {
		t.Fatalf("SignAppKey: %v", err)
	}
	if mutate != nil {
		mutate(&key)
	}
	data, err := json.Marshal(key)
	if err != nil {
		t.Fatalf("marshal app key: %v", err)
	}
	return string(data)
}

// testStaticPackageWithKey 构造带指定 app-key.json 内容的静态应用包。
func testStaticPackageWithKey(t *testing.T, manifestJSON, keyJSON string) *bytes.Buffer {
	t.Helper()
	members := []tarMember{
		{name: "manifest.json", body: manifestJSON},
		{name: "icon.svg", body: "<svg/>"},
		{name: "ui/index.html", body: "<h1>hi</h1>"},
	}
	if keyJSON != "" {
		members = append(members, tarMember{name: AppKeyFileName, body: keyJSON})
	}
	return buildPackage(t, members)
}

// assertInstallSidesEmpty 断言拒绝安装后没有目录、unit、runner 调用与数据库记录。
func assertInstallSidesEmpty(t *testing.T, env *managerTestEnv, id string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(env.appsDir, id)); !os.IsNotExist(err) {
		t.Errorf("install dir should not exist: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "apps", id)); !os.IsNotExist(err) {
		t.Errorf("data dir should not exist: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(env.runDir, "apps", id)); !os.IsNotExist(err) {
		t.Errorf("run dir should not exist: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(env.unitDir, "ffos-app-"+id+".service")); !os.IsNotExist(err) {
		t.Errorf("unit file should not exist: err=%v", err)
	}
	if calls := env.runner.callsCopy(); len(calls) != 0 {
		t.Errorf("runner calls should be empty: %+v", calls)
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM apps WHERE id = ?`, id).Scan(&count); err != nil || count != 0 {
		t.Errorf("apps row count = %d err=%v, want 0", count, err)
	}
}

// TestInstallRejectsInvalidAppKey 验证缺失/损坏/错误算法/未知字段/错误签名/绑定不匹配均拒绝且无副作用。
func TestInstallRejectsInvalidAppKey(t *testing.T) {
	id := "com.example.static-hello"
	cases := []struct {
		name string
		key  string
	}{
		{name: "missing", key: ""},
		{name: "malformed json", key: "{"},
		{name: "wrong alg", key: testMutatedKeyJSON(t, staticManifestJSON, func(k *AppKey) { k.Alg = "rsa" })},
		{name: "wrong schema", key: testMutatedKeyJSON(t, staticManifestJSON, func(k *AppKey) { k.SchemaVersion = 3 })},
		{name: "unknown field", key: strings.TrimSpace(testKeyJSONFor(t, staticManifestJSON))[:len(strings.TrimSpace(testKeyJSONFor(t, staticManifestJSON)))-1] + `,"extra":1}`},
		{name: "bad signature", key: testMutatedKeyJSON(t, staticManifestJSON, func(k *AppKey) {
			k.Signature = base64.StdEncoding.EncodeToString(make([]byte, 64))
		})},
		{name: "app id mismatch", key: testKeyJSONFor(t, strings.Replace(staticManifestJSON, `"com.example.static-hello"`, `"com.example.other"`, 1))},
		{name: "app name mismatch", key: testKeyJSONFor(t, strings.Replace(staticManifestJSON, `"Static Hello"`, `"Other Name"`, 1))},
		{name: "permissions tampered in key", key: testMutatedKeyJSON(t, staticManifestJSON, func(k *AppKey) { k.Permissions = []string{PermissionRoot} })},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newManagerTestEnv(t)
			_, err := env.manager.Install(context.Background(), testStaticPackageWithKey(t, staticManifestJSON, tc.key), env.adminID)
			if !errors.Is(err, ErrAppKeyInvalid) {
				t.Fatalf("Install err = %v, want ErrAppKeyInvalid", err)
			}
			assertInstallSidesEmpty(t, env, id)
			// 临时目录必须清理，不留 .tmp-。
			entries, _ := os.ReadDir(env.appsDir)
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".tmp-") {
					t.Errorf("temp dir left after rejection: %s", entry.Name())
				}
			}
		})
	}
}

// TestInstallWithoutAppPublicKey 验证未配置平台公钥时拒绝安装且无副作用。
func TestInstallWithoutAppPublicKey(t *testing.T) {
	env := newManagerTestEnv(t)
	env.manager.appPublicKey = nil
	_, err := env.manager.Install(context.Background(), staticAppPkg(t), env.adminID)
	if !errors.Is(err, ErrAppKeyUnconfigured) {
		t.Fatalf("Install err = %v, want ErrAppKeyUnconfigured", err)
	}
	assertInstallSidesEmpty(t, env, "com.example.static-hello")
}

// TestSameKeyAcrossVersions 验证同 id/name 不同 version 共用同一 key 可重新安装。
func TestSameKeyAcrossVersions(t *testing.T) {
	env := newManagerTestEnv(t)
	id := "com.example.static-hello"
	key := testSignedAppKeyJSON(t, staticManifestJSON)
	if _, err := env.manager.Install(context.Background(), testStaticPackageWithKey(t, staticManifestJSON, key), env.adminID); err != nil {
		t.Fatalf("install v1: %v", err)
	}
	if err := env.manager.Uninstall(context.Background(), id, false); err != nil {
		t.Fatalf("uninstall v1: %v", err)
	}
	v2 := strings.Replace(staticManifestJSON, `"version":"1.0.0"`, `"version":"2.0.0"`, 1)
	if _, err := env.manager.Install(context.Background(), testStaticPackageWithKey(t, v2, key), env.adminID); err != nil {
		t.Fatalf("install v2 with same key: %v", err)
	}
	// 安装目录保留公开的 app-key.json，且不含私钥内容。
	data, err := os.ReadFile(filepath.Join(env.appsDir, id, AppKeyFileName))
	if err != nil {
		t.Fatalf("read installed app-key.json: %v", err)
	}
	if strings.Contains(string(data), "PRIVATE KEY") {
		t.Errorf("installed app-key.json should not contain private key")
	}
	if _, err := ParseAppKey(data); err != nil {
		t.Errorf("installed app-key.json invalid: %v", err)
	}
}

// TestExistingAppNotRetroactive 验证关闭授权校验后已有应用仍可列出/访问，但新安装仍被拒绝。
func TestExistingAppNotRetroactive(t *testing.T) {
	env := newManagerTestEnv(t)
	if _, err := env.manager.Install(context.Background(), staticAppPkg(t), env.adminID); err != nil {
		t.Fatalf("initial install: %v", err)
	}
	id := "com.example.static-hello"
	// 模拟授权功能启用前的存量环境：Manager 不持有平台公钥。
	env.manager.appPublicKey = nil
	list, err := env.manager.List(context.Background(), env.adminID, "admin")
	if err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("existing app List = %+v err=%v", list, err)
	}
	if _, err := env.manager.Target(context.Background(), env.adminID, "admin", id); err != nil {
		t.Fatalf("existing app Target: %v", err)
	}
	// 新应用安装仍需授权校验，未配置公钥时拒绝。
	newManifest := `{"schemaVersion":1,"id":"com.example.second","name":"Second","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"trust":"trusted"}`
	pkg := testStaticPackageWithKey(t, newManifest, "")
	if _, err := env.manager.Install(context.Background(), pkg, env.adminID); !errors.Is(err, ErrAppKeyUnconfigured) {
		t.Fatalf("new install err = %v, want ErrAppKeyUnconfigured", err)
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM apps`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("apps count = %d err=%v, want 1", count, err)
	}
}

// TestInstallWithAppKey 验证配置平台公钥后静态与服务应用带有效 key 均可安装并保留 app-key.json。
func TestInstallWithAppKey(t *testing.T) {
	env := newManagerTestEnv(t)
	ctx := context.Background()
	if _, err := env.manager.Install(ctx, staticAppPkg(t), env.adminID); err != nil {
		t.Fatalf("Install static: %v", err)
	}
	if _, err := env.manager.Install(ctx, serviceAppPkg(t), env.adminID); err != nil {
		t.Fatalf("Install service: %v", err)
	}
	for _, id := range []string{"com.example.static-hello", "com.example.service-demo"} {
		data, err := os.ReadFile(filepath.Join(env.appsDir, id, AppKeyFileName))
		if err != nil {
			t.Errorf("installed %s missing app-key.json: %v", id, err)
			continue
		}
		if _, err := ParseAppKey(data); err != nil {
			t.Errorf("installed %s app-key.json invalid: %v", id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(env.unitDir, "ffos-app-com.example.service-demo.service")); err != nil {
		t.Errorf("service unit missing: %v", err)
	}
}
