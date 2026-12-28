package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ffos/internal/apps"
)

// testMutatedAppKeyJSON 为 manifestJSON 签发 key 后应用 mutate 并重新序列化。
func testMutatedAppKeyJSON(t *testing.T, manifestJSON string, mutate func(*apps.AppKey)) string {
	t.Helper()
	manifest, err := apps.ParseManifest([]byte(manifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	key, err := apps.SignAppKey(testAppPrivateKey(), manifest)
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

// testBadKeyManifest 构造带不同 id 的静态 manifest，用于无副作用拒绝测试。
func testBadKeyManifest(id, name string) string {
	return `{"schemaVersion":1,"id":"` + id + `","name":"` + name + `","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"trust":"trusted"}`
}

// testStaticFiles 返回静态应用所需的最小文件集合。
func testStaticFiles() map[string]string {
	return map[string]string{"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>"}
}

// TestInstallRequiresAppKey 验证有效 key 的静态/服务应用可安装，缺失/非法/不匹配 key 返回 403 且无副作用。
func TestInstallRequiresAppKey(t *testing.T) {
	env, _ := newAppsEnv(t)
	adminCookie, adminCSRF := env.setupAdmin()

	// 有效 key 的静态应用与服务应用安装成功。
	rec := env.uploadAppPackage(adminCookie, adminCSRF, buildAppPackage(t, handlerStaticManifest, testStaticFiles()))
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid static install status=%d body=%s", rec.Code, rec.Body.String())
	}
	serviceFiles := map[string]string{"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/app": "#!/bin/sh\n"}
	rec = env.uploadAppPackage(adminCookie, adminCSRF, buildAppPackage(t, handlerServiceManifest, serviceFiles))
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid service install status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{"com.example.static-hello", "com.example.service-demo"} {
		keyPath := filepath.Join(env.dir, "opt-apps", id, apps.AppKeyFileName)
		if data, err := os.ReadFile(keyPath); err != nil || len(data) == 0 {
			t.Errorf("installed %s key missing: err=%v", id, err)
		}
	}

	// 使用独立 id 覆盖非法 key 路径，确保失败后没有任何安装副作用。
	const badID = "com.example.bad-key"
	badManifest := testBadKeyManifest(badID, "Bad Key")
	validKey := testAppKeyJSONForManifest(t, badManifest)
	unknownField := strings.TrimSpace(validKey)
	unknownField = unknownField[:len(unknownField)-1] + `,"extra":1}`
	cases := []struct {
		name   string
		key    string
		status int
		code   string
	}{
		{name: "missing key", key: "", status: http.StatusForbidden, code: "APP_KEY_INVALID"},
		{name: "malformed key", key: "{", status: http.StatusForbidden, code: "APP_KEY_INVALID"},
		{name: "unknown field", key: unknownField, status: http.StatusForbidden, code: "APP_KEY_INVALID"},
		{name: "wrong alg", key: testMutatedAppKeyJSON(t, badManifest, func(k *apps.AppKey) { k.Alg = "rsa" }), status: http.StatusForbidden, code: "APP_KEY_INVALID"},
		{name: "bad signature", key: testMutatedAppKeyJSON(t, badManifest, func(k *apps.AppKey) {
			k.Signature = base64.StdEncoding.EncodeToString(make([]byte, 64))
		}), status: http.StatusForbidden, code: "APP_KEY_INVALID"},
		{name: "id mismatch", key: testAppKeyJSONForManifest(t, testBadKeyManifest("com.example.other", "Bad Key")), status: http.StatusForbidden, code: "APP_KEY_INVALID"},
		{name: "name mismatch", key: testAppKeyJSONForManifest(t, testBadKeyManifest(badID, "Other Name")), status: http.StatusForbidden, code: "APP_KEY_INVALID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkg := buildAppPackageWithKey(t, badManifest, testStaticFiles(), tc.key)
			rec := env.uploadAppPackage(adminCookie, adminCSRF, pkg)
			if rec.Code != tc.status || errorCode(t, rec) != tc.code {
				t.Fatalf("status=%d body=%s, want %d %s", rec.Code, rec.Body.String(), tc.status, tc.code)
			}
			if _, err := os.Stat(filepath.Join(env.dir, "opt-apps", badID)); !os.IsNotExist(err) {
				t.Errorf("rejected app install dir exists: err=%v", err)
			}
			var count int
			if err := env.db.QueryRow(`SELECT count(*) FROM apps WHERE id = ?`, badID).Scan(&count); err != nil || count != 0 {
				t.Errorf("rejected app row count=%d err=%v", count, err)
			}
		})
	}

	// 拒绝后既有应用仍可正常列出。
	rec = env.request(http.MethodGet, "/api/v1/apps", nil, adminCookie, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "com.example.static-hello") {
		t.Errorf("existing app list after rejection status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestInstallWithoutPublicKey 验证未配置平台公钥时安装返回 403 APP_KEY_UNCONFIGURED 且无副作用。
func TestInstallWithoutPublicKey(t *testing.T) {
	env, _ := newAppsEnvWithPublicKey(t, "")
	adminCookie, adminCSRF := env.setupAdmin()
	rec := env.uploadAppPackage(adminCookie, adminCSRF, buildAppPackage(t, handlerStaticManifest, testStaticFiles()))
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "APP_KEY_UNCONFIGURED" {
		t.Fatalf("status=%d body=%s, want 403 APP_KEY_UNCONFIGURED", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(env.dir, "opt-apps", "com.example.static-hello")); !os.IsNotExist(err) {
		t.Errorf("install dir should not exist: err=%v", err)
	}
	var count int
	if err := env.db.QueryRow(`SELECT count(*) FROM apps`).Scan(&count); err != nil || count != 0 {
		t.Errorf("apps count=%d err=%v, want 0", count, err)
	}
}

// TestInstallRejectsPermissionEscalation 验证授权 key 绑定权限：用无权限 key 上传声明
// permissions: ["root"] 的 manifest（同 id/name 篡改 manifest）必须返回 403 APP_KEY_INVALID，
// 且不创建安装目录/DB 记录。
func TestInstallRejectsPermissionEscalation(t *testing.T) {
	env, _ := newAppsEnv(t)
	adminCookie, adminCSRF := env.setupAdmin()
	// 无权限 manifest 的合法 key（用与 handlerRootManifest 相同的 id/name，但签名时无权限）。
	noPermManifest := `{"schemaVersion":1,"id":"com.example.root-demo","name":"Root Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${FFOS_APP_SOCKET}"],"upstream":{"kind":"unix"}},"trust":"trusted"}`
	noPermKey := testAppKeyJSONForManifest(t, noPermManifest)
	files := map[string]string{"icon.svg": "<svg/>", "ui/index.html": "<h1>hi</h1>", "bin/app": "#!/bin/sh\n"}
	// 用无权限 key 打包带 root 权限的 manifest：必须被权限比对与签名校验双重拒绝。
	rec := env.uploadAppPackage(adminCookie, adminCSRF, buildAppPackageWithKey(t, handlerRootManifest, files, noPermKey))
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "APP_KEY_INVALID" {
		t.Fatalf("permission escalation install status=%d body=%s, want 403 APP_KEY_INVALID", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(env.dir, "opt-apps", "com.example.root-demo")); !os.IsNotExist(err) {
		t.Errorf("rejected root install dir exists: err=%v", err)
	}
	// 篡改 key 中 permissions 字段为 ["root"] 但保留原无权限签名：签名校验失败。
	tampered := strings.Replace(noPermKey, `"permissions":[]`, `"permissions":["root"]`, 1)
	if tampered == noPermKey {
		t.Fatalf("test setup: key JSON missing permissions field: %s", noPermKey)
	}
	rec = env.uploadAppPackage(adminCookie, adminCSRF, buildAppPackageWithKey(t, handlerRootManifest, files, tampered))
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "APP_KEY_INVALID" {
		t.Fatalf("tampered permission key status=%d body=%s, want 403 APP_KEY_INVALID", rec.Code, rec.Body.String())
	}
}
