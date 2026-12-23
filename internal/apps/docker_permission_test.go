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

// dockerServiceManifestJSON 是测试用携带 docker 权限的 schemaVersion 2 服务应用 manifest。
const dockerServiceManifestJSON = `{"schemaVersion":2,"id":"com.example.docker-demo","name":"Docker Demo","version":"1.0.0","icon":"icon.svg","entry":{"type":"iframe","path":"/"},"service":{"command":["bin/app","--socket","${FFOS_APP_SOCKET}"],"upstream":{"kind":"unix"}},"permissions":["docker"],"trust":"trusted"}`

// dockerAppPkg 构造携带 docker 权限声明的测试服务应用包。
func dockerAppPkg(t *testing.T) *bytes.Buffer {
	t.Helper()
	return buildPackage(t, []tarMember{
		{name: "manifest.json", body: dockerServiceManifestJSON},
		{name: "bin/app", mode: 0o755, body: "#!/bin/sh\n"},
		{name: AppKeyFileName, body: testSignedAppKeyJSON(t, dockerServiceManifestJSON)},
	})
}

// newDockerTestManager 基于测试环境目录构造可注入 DockerPrereq 的 Manager。
func newDockerTestManager(env *managerTestEnv, prereq func() error) *Manager {
	return NewManager(ManagerOptions{
		DB:           env.db,
		AppsDir:      env.appsDir,
		DataDir:      env.dataDir,
		RunDir:       env.runDir,
		UnitDir:      env.unitDir,
		AppPublicKey: testAppPublicKeyBase64(),
		Lifecycle:    env.lc,
		Runner:       env.runner,
		Now:          func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) },
		DockerPrereq: prereq,
	})
}

// TestRenderUnitDockerPermission 验证 docker 权限单元注入依赖与附加组，无权限单元保持原样。
func TestRenderUnitDockerPermission(t *testing.T) {
	withPerm, err := ParseManifest([]byte(dockerServiceManifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest with docker: %v", err)
	}
	unit, err := renderUnit(withPerm, "/opt/ffos/apps/com.example.docker-demo", "/var/lib/ffos/apps/com.example.docker-demo", "/var/lib/ffos/apps/com.example.docker-demo/config", "/run/ffos/apps/com.example.docker-demo/app.sock", "", "ffos-app-docker-demo")
	if err != nil {
		t.Fatalf("renderUnit docker: %v", err)
	}
	if !strings.Contains(unit, "After=network.target docker.service\n") {
		t.Errorf("unit missing docker After dependency:\n%s", unit)
	}
	if !strings.Contains(unit, "SupplementaryGroups=docker\n") {
		t.Errorf("unit missing SupplementaryGroups=docker:\n%s", unit)
	}

	withoutPerm, err := ParseManifest([]byte(serviceManifestJSON))
	if err != nil {
		t.Fatalf("ParseManifest without docker: %v", err)
	}
	plainUnit, err := renderUnit(withoutPerm, "/opt/ffos/apps/com.example.service-demo", "/var/lib/ffos/apps/com.example.service-demo", "/var/lib/ffos/apps/com.example.service-demo/config", "/run/ffos/apps/com.example.service-demo/app.sock", "", "ffos-app-service-demo")
	if err != nil {
		t.Fatalf("renderUnit plain: %v", err)
	}
	if strings.Contains(plainUnit, "docker.service") || strings.Contains(plainUnit, "SupplementaryGroups=docker") {
		t.Errorf("unit without docker permission unexpectedly includes docker directives:\n%s", plainUnit)
	}
	if !strings.Contains(plainUnit, "After=network.target\n") {
		t.Errorf("unit without docker permission lost After=network.target:\n%s", plainUnit)
	}
}

// TestInstallDockerPermissionPrereqFailure 验证 docker 前置校验失败时拒绝安装且不产生安装副作用。
func TestInstallDockerPermissionPrereqFailure(t *testing.T) {
	env := newManagerTestEnv(t)
	manager := newDockerTestManager(env, func() error { return ErrDockerUnavailable })
	_, err := manager.Install(context.Background(), dockerAppPkg(t), env.adminID)
	if !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("Install err = %v, want ErrDockerUnavailable", err)
	}
	assertInstallSidesEmpty(t, env, "com.example.docker-demo")
	// 安装失败后临时解压目录必须被清理，不残留 .tmp-。
	if entries, readErr := os.ReadDir(env.appsDir); readErr == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".tmp-") {
				t.Errorf("temp dir left after docker prerequisite rejection: %s", entry.Name())
			}
		}
	}
}

// TestInstallDockerPermissionSuccess 验证 docker 前置校验通过时安装成功并写入附加组单元配置。
func TestInstallDockerPermissionSuccess(t *testing.T) {
	env := newManagerTestEnv(t)
	prereqCalls := 0
	manager := newDockerTestManager(env, func() error {
		prereqCalls++
		return nil
	})
	view, err := manager.Install(context.Background(), dockerAppPkg(t), env.adminID)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if view.ID != "com.example.docker-demo" || view.Status != "running" {
		t.Errorf("view = %+v", view)
	}
	if prereqCalls != 1 {
		t.Errorf("DockerPrereq calls = %d, want 1", prereqCalls)
	}
	unitPath := filepath.Join(env.unitDir, "ffos-app-com.example.docker-demo.service")
	data, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read unit file: %v", err)
	}
	unit := string(data)
	if !strings.Contains(unit, "SupplementaryGroups=docker\n") {
		t.Errorf("unit missing SupplementaryGroups=docker:\n%s", unit)
	}
	if !strings.Contains(unit, "After=network.target docker.service\n") {
		t.Errorf("unit missing docker After dependency:\n%s", unit)
	}
}
