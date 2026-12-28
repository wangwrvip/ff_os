package apps

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rootServiceManifestJSON 是测试用携带 root 权限的 schemaVersion 2 服务应用 manifest。
const rootServiceManifestJSON = `{"schemaVersion":2,"id":"com.example.root-demo","name":"Root Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${FFOS_APP_SOCKET}"],"upstream":{"kind":"unix"}},"permissions":["root"],"trust":"trusted"}`

// rootAppPkg 构造携带 root 权限声明的测试服务应用包。
func rootAppPkg(t *testing.T) *bytes.Buffer {
	t.Helper()
	return buildPackage(t, []tarMember{
		{name: "manifest.json", body: rootServiceManifestJSON},
		{name: "bin/app", mode: 0o755, body: "#!/bin/sh\n"},
		{name: AppKeyFileName, body: testSignedAppKeyJSON(t, rootServiceManifestJSON)},
	})
}

// newRootTestManager 基于测试环境目录构造可注入 RootPrereq 的 Manager。
func newRootTestManager(env *managerTestEnv, prereq func() error) *Manager {
	return NewManager(ManagerOptions{
		DB:           env.db,
		AppsDir:      env.appsDir,
		DataDir:      env.dataDir,
		RunDir:       env.runDir,
		UnitDir:      env.unitDir,
		AppPublicKey: testAppPublicKeyBase64(),
		Lifecycle:    env.lc,
		Runner:       env.runner,
		Now:          func() time.Time { return time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC) },
		RootPrereq:   prereq,
	})
}

// TestParseManifestRootPermission 验证 root 权限在 schemaVersion 2 的服务应用上合法，
// 且 v1 声明、无 service、重复、未知权限均被拒绝。
func TestParseManifestRootPermission(t *testing.T) {
	m, err := ParseManifest([]byte(rootServiceManifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest root: %v", err)
	}
	if len(m.Permissions) != 1 || m.Permissions[0] != PermissionRoot {
		t.Fatalf("permissions = %v, want [root]", m.Permissions)
	}

	// v1 不允许 root 权限。
	v1 := strings.Replace(rootServiceManifestJSON, `"schemaVersion":2`, `"schemaVersion":1`, 1)
	if _, err := ParseManifest([]byte(v1)); !errors.Is(err, ErrInvalid) {
		t.Errorf("v1 root permission err = %v, want ErrInvalid", err)
	}

	// 无 service 的静态应用不允许 root 权限。
	staticRoot := `{"schemaVersion":2,"id":"com.example.root-static","name":"R","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe"},"permissions":["root"]}`
	if _, err := ParseManifest([]byte(staticRoot)); !errors.Is(err, ErrInvalid) {
		t.Errorf("static root permission err = %v, want ErrInvalid", err)
	}

	// 重复声明被拒绝。
	dup := strings.Replace(rootServiceManifestJSON, `"permissions":["root"]`, `"permissions":["root","root"]`, 1)
	if _, err := ParseManifest([]byte(dup)); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate root permission err = %v, want ErrInvalid", err)
	}

	// 未知权限仍被拒绝。
	unknown := strings.Replace(rootServiceManifestJSON, `"permissions":["root"]`, `"permissions":["netadmin"]`, 1)
	if _, err := ParseManifest([]byte(unknown)); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown permission err = %v, want ErrInvalid", err)
	}
}

// TestRenderUnitRootPermission 验证 root 权限单元不设置 User= 且保留环境变量注入；
// 无 root 权限的单元仍以专用用户运行。
func TestRenderUnitRootPermission(t *testing.T) {
	withRoot, err := ParseManifest([]byte(rootServiceManifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest root: %v", err)
	}
	unit, err := renderUnit(withRoot, "/opt/ffos/apps/com.example.root-demo", "/var/lib/ffos/apps/com.example.root-demo", "/var/lib/ffos/apps/com.example.root-demo/config", "/run/ffos/apps/com.example.root-demo/app.sock", "", "ffos-app-root-demo")
	if err != nil {
		t.Fatalf("renderUnit root: %v", err)
	}
	if strings.Contains(unit, "User=") {
		t.Errorf("root unit must not set User=:\n%s", unit)
	}
	for _, want := range []string{
		"WorkingDirectory=/opt/ffos/apps/com.example.root-demo\n",
		"Environment=FFOS_APP_ID=com.example.root-demo\n",
		"Environment=FFOS_APP_SOCKET=/run/ffos/apps/com.example.root-demo/app.sock\n",
		"Restart=on-failure\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("root unit missing %q:\n%s", want, unit)
		}
	}

	// 无权限单元保持专用用户与原有指令。
	plain, err := ParseManifest([]byte(serviceManifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest plain: %v", err)
	}
	plainUnit, err := renderUnit(plain, "/opt/ffos/apps/com.example.service-demo", "/var/lib/ffos/apps/com.example.service-demo", "/data/config", "/run/ffos/apps/com.example.service-demo/app.sock", "", "ffos-app-service-demo")
	if err != nil {
		t.Fatalf("renderUnit plain: %v", err)
	}
	if !strings.Contains(plainUnit, "User=ffos-app-service-demo\n") {
		t.Errorf("plain unit missing User=:\n%s", plainUnit)
	}
}

// TestInstallRootPermissionPrereqFailure 验证 root 前置校验失败时拒绝安装且不产生安装副作用。
func TestInstallRootPermissionPrereqFailure(t *testing.T) {
	env := newManagerTestEnv(t)
	manager := newRootTestManager(env, func() error { return ErrRootUnavailable })
	_, err := manager.Install(context.Background(), rootAppPkg(t), env.adminID)
	if !errors.Is(err, ErrRootUnavailable) {
		t.Fatalf("Install err = %v, want ErrRootUnavailable", err)
	}
	assertInstallSidesEmpty(t, env, "com.example.root-demo")
	// 安装失败后临时解压目录必须被清理，不残留 .tmp-。
	if entries, readErr := os.ReadDir(env.appsDir); readErr == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".tmp-") {
				t.Errorf("temp dir left after root prerequisite rejection: %s", entry.Name())
			}
		}
	}
}

// TestInstallRootPermissionSuccess 验证 root 前置校验通过时安装成功且单元不含 User=。
func TestInstallRootPermissionSuccess(t *testing.T) {
	env := newManagerTestEnv(t)
	prereqCalls := 0
	manager := newRootTestManager(env, func() error {
		prereqCalls++
		return nil
	})
	view, err := manager.Install(context.Background(), rootAppPkg(t), env.adminID)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if view.ID != "com.example.root-demo" || view.Status != "running" {
		t.Errorf("view = %+v", view)
	}
	if prereqCalls != 1 {
		t.Errorf("RootPrereq calls = %d, want 1", prereqCalls)
	}
	unitPath := filepath.Join(env.unitDir, "ffos-app-com.example.root-demo.service")
	data, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit file: %v", err)
	}
	unit := string(data)
	if strings.Contains(unit, "User=") {
		t.Errorf("root unit must not set User=:\n%s", unit)
	}
	if !strings.Contains(unit, "Environment=FFOS_APP_ID=com.example.root-demo\n") {
		t.Errorf("root unit missing environment injection:\n%s", unit)
	}
}

// TestCheckTunPrereqFailure 验证 TUN 前置检查在设备缺失或不可创建 TUN 时返回 ErrRootUnavailable。
func TestCheckTunPrereqFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-tun")
	if err := checkTunPrereq(missing); !errors.Is(err, ErrRootUnavailable) {
		t.Errorf("missing device err = %v, want ErrRootUnavailable", err)
	}
	// 普通文件可打开但无法执行 TUNSETIFF，同样必须拒绝。
	regular := filepath.Join(t.TempDir(), "not-a-tun")
	if err := os.WriteFile(regular, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkTunPrereq(regular); !errors.Is(err, ErrRootUnavailable) {
		t.Errorf("regular file err = %v, want ErrRootUnavailable", err)
	}
}
