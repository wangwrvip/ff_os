package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"osdir/internal/auth"
	"osdir/internal/config"
	"osdir/internal/httpapi"
	"osdir/internal/platform"
	"osdir/internal/store"
)

// fakeProvider 是测试用平台适配器：记录变更调用并可按需返回错误。
type fakeProvider struct {
	info        platform.SystemInfo
	devices     []platform.StorageDevice
	network     platform.NetworkInfo
	sensors     []platform.SensorReading
	peripherals platform.Peripherals
	infoErr     error
	devicesErr  error
	mountErr    error
	unmountErr  error
	networkErr  error
	configErr   error

	mountCalls      []string
	unmountCalls    []string
	configureCalls  []string
	lastNetworkCfg  platform.NetworkConfig
	storageGetCalls int
}

// SystemInfo 实现 platform.Provider。
func (f *fakeProvider) SystemInfo(context.Context) (platform.SystemInfo, error) {
	return f.info, f.infoErr
}

// StorageDevices 实现 platform.Provider。
func (f *fakeProvider) StorageDevices(context.Context) ([]platform.StorageDevice, error) {
	f.storageGetCalls++
	return f.devices, f.devicesErr
}

// Mount 实现 platform.Provider。
func (f *fakeProvider) Mount(_ context.Context, device, mountpoint string) error {
	if f.mountErr != nil {
		return f.mountErr
	}
	f.mountCalls = append(f.mountCalls, device+" -> "+mountpoint)
	return nil
}

// Unmount 实现 platform.Provider。
func (f *fakeProvider) Unmount(_ context.Context, mountpoint string) error {
	if f.unmountErr != nil {
		return f.unmountErr
	}
	f.unmountCalls = append(f.unmountCalls, mountpoint)
	return nil
}

// NetworkInfo 实现 platform.Provider。
func (f *fakeProvider) NetworkInfo(context.Context) (platform.NetworkInfo, error) {
	return f.network, f.networkErr
}

// ConfigureNetwork 实现 platform.Provider。
func (f *fakeProvider) ConfigureNetwork(_ context.Context, iface string, cfg platform.NetworkConfig) error {
	if f.configErr != nil {
		return f.configErr
	}
	f.configureCalls = append(f.configureCalls, iface)
	f.lastNetworkCfg = cfg
	return nil
}

// Sensors 实现 platform.Provider。
func (f *fakeProvider) Sensors(context.Context) ([]platform.SensorReading, error) {
	return f.sensors, nil
}

// Peripherals 实现 platform.Provider。
func (f *fakeProvider) Peripherals(context.Context) (platform.Peripherals, error) {
	return f.peripherals, nil
}

// newPlatformEnv 创建注入 fakeProvider 的测试环境。
func newPlatformEnv(t *testing.T, fake *fakeProvider) *testEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "osdir.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	tok, err := auth.EnsureSetupToken(dir)
	if err != nil {
		t.Fatalf("EnsureSetupToken: %v", err)
	}
	env := &testEnv{
		t: t, db: db, dir: dir, token: tok,
		now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}
	cfg := config.Config{DataDir: dir, ListenAddr: "127.0.0.1:0"}
	env.srv = httpapi.NewServer(db, cfg, httpapi.WithPlatform(fake))
	env.srv.SetNow(func() time.Time { return env.now })
	return env
}

// TestDeviceHandlersAuthAndSuccess 验证设备读取接口认证、管理员写权限与正常返回。
func TestDeviceHandlersAuthAndSuccess(t *testing.T) {
	fake := &fakeProvider{
		info:    platform.SystemInfo{Hostname: "nas", OSName: "Ubuntu", OSVersion: "24.04", CPUCores: 4},
		devices: []platform.StorageDevice{{Name: "sda1", Path: "/dev/sda1", Mountpoint: "/mnt/usb"}},
		network: platform.NetworkInfo{
			Interfaces: []platform.NetworkInterface{{Name: "eth0", MAC: "aa:bb", Up: true, IPv4: []string{"203.0.113.50"}}},
			Gateway:    "203.0.113.1",
			DNS:        []string{"8.8.8.8"},
		},
		sensors:     []platform.SensorReading{{Name: "cpu", Kind: "temperature", Unit: "celsius", Value: 42.5}},
		peripherals: platform.Peripherals{USB: []platform.USBDevice{}, Serial: []platform.SerialDevice{}},
	}
	env := newPlatformEnv(t, fake)
	adminCookie, adminCSRF := env.setupAdmin()
	env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")

	// 普通用户可读取全部只读设备接口。
	for _, path := range []string{
		"/api/v1/device/info",
		"/api/v1/device/storage",
		"/api/v1/device/network",
		"/api/v1/device/sensors",
		"/api/v1/device/peripherals",
	} {
		rec := env.request(http.MethodGet, path, nil, aliceCookie, "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s status = %d body=%s, want 200", path, rec.Code, rec.Body.String())
		}
	}
	rec := env.request(http.MethodGet, "/api/v1/device/info", nil, aliceCookie, "")
	var info platform.SystemInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Hostname != "nas" || info.CPUCores != 4 {
		t.Errorf("info = %+v", info)
	}

	// 未登录拒绝。
	rec = env.request(http.MethodGet, "/api/v1/device/info", nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous GET status = %d, want 401", rec.Code)
	}

	// 普通用户不能执行挂载/卸载/网络变更。
	rec = env.request(http.MethodPost, "/api/v1/device/storage/mount",
		map[string]string{"device": "/dev/sdb1", "mountpoint": "/mnt/usb"}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("user mount status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/v1/device/storage/unmount",
		map[string]string{"mountpoint": "/mnt/usb"}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("user unmount status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPatch, "/api/v1/device/network/eth0",
		map[string]any{"mode": "dhcp"}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("user network patch status = %d, want 403", rec.Code)
	}

	// 管理员挂载与卸载成功，参数正确传递。
	rec = env.request(http.MethodPost, "/api/v1/device/storage/mount",
		map[string]string{"device": "/dev/sdb1", "mountpoint": "/mnt/usb"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin mount status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(fake.mountCalls) != 1 || fake.mountCalls[0] != "/dev/sdb1 -> /mnt/usb" {
		t.Errorf("mountCalls = %v", fake.mountCalls)
	}
	rec = env.request(http.MethodPost, "/api/v1/device/storage/unmount",
		map[string]string{"mountpoint": "/mnt/usb"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin unmount status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(fake.unmountCalls) != 1 || fake.unmountCalls[0] != "/mnt/usb" {
		t.Errorf("unmountCalls = %v", fake.unmountCalls)
	}

	// 管理员修改网络成功并传递配置。
	rec = env.request(http.MethodPatch, "/api/v1/device/network/eth0", map[string]any{
		"mode": "static", "address": "203.0.113.50/24", "gateway": "203.0.113.1", "dns": []string{"203.0.113.53"},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin network patch status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(fake.configureCalls) != 1 || fake.configureCalls[0] != "eth0" {
		t.Errorf("configureCalls = %v", fake.configureCalls)
	}
	if fake.lastNetworkCfg.Mode != "static" || fake.lastNetworkCfg.Address != "203.0.113.50/24" ||
		fake.lastNetworkCfg.Gateway != "203.0.113.1" || len(fake.lastNetworkCfg.DNS) != 1 {
		t.Errorf("lastNetworkCfg = %+v", fake.lastNetworkCfg)
	}
}

// TestDeviceHandlersValidation 验证参数非法返回 400 且不调用 provider。
func TestDeviceHandlersValidation(t *testing.T) {
	fake := &fakeProvider{}
	env := newPlatformEnv(t, fake)
	adminCookie, adminCSRF := env.setupAdmin()

	rec := env.request(http.MethodPost, "/api/v1/device/storage/mount",
		map[string]string{"device": "sdb1", "mountpoint": "/mnt/usb"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid device status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
	if code := errorCode(t, rec); code != "DEVICE_INVALID" {
		t.Errorf("invalid device code = %q, want DEVICE_INVALID", code)
	}
	if len(fake.mountCalls) != 0 {
		t.Errorf("provider should not be called for invalid device")
	}

	// provider 校验失败（如挂载点不在允许范围）同样映射 400。
	fake.mountErr = platform.ErrInvalid
	rec = env.request(http.MethodPost, "/api/v1/device/storage/mount",
		map[string]string{"device": "/dev/sdb1", "mountpoint": "/etc"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("provider invalid mount status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
	if code := errorCode(t, rec); code != "DEVICE_INVALID" {
		t.Errorf("provider invalid mount code = %q, want DEVICE_INVALID", code)
	}

	fake.configErr = platform.ErrInvalid
	rec = env.request(http.MethodPatch, "/api/v1/device/network/eth0",
		map[string]any{"mode": "dhcp"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid network status = %d, want 400", rec.Code)
	}
	// 空 mountpoint 拒绝。
	rec = env.request(http.MethodPost, "/api/v1/device/storage/unmount",
		map[string]string{"mountpoint": ""}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("empty unmount status = %d, want 400", rec.Code)
	}
}

// TestDeviceHandlersInternalErrorHidden 验证 provider 内部错误返回 500 且不泄露命令细节。
func TestDeviceHandlersInternalErrorHidden(t *testing.T) {
	fake := &fakeProvider{
		infoErr:    errors.New("exec lsblk failed: internal-secret-detail"),
		devicesErr: errors.New("exec ip failed: internal-secret-detail"),
		mountErr:   errors.New("mount command failed: internal-secret-detail"),
	}
	env := newPlatformEnv(t, fake)
	adminCookie, adminCSRF := env.setupAdmin()

	rec := env.request(http.MethodGet, "/api/v1/device/info", nil, adminCookie, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET info status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "internal-secret-detail") {
		t.Errorf("response leaked internal error: %s", rec.Body.String())
	}
	if code := errorCode(t, rec); code != "INTERNAL" {
		t.Errorf("error code = %q, want INTERNAL", code)
	}

	rec = env.request(http.MethodPost, "/api/v1/device/storage/mount",
		map[string]string{"device": "/dev/sdb1", "mountpoint": "/mnt/usb"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("mount internal error status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "internal-secret-detail") {
		t.Errorf("response leaked internal error: %s", rec.Body.String())
	}
}

// TestDeviceRoutesNeedCSRF 验证写接口缺少 CSRF 令牌返回 403。
func TestDeviceRoutesNeedCSRF(t *testing.T) {
	fake := &fakeProvider{}
	env := newPlatformEnv(t, fake)
	adminCookie, _ := env.setupAdmin()
	rec := env.request(http.MethodPost, "/api/v1/device/storage/mount",
		map[string]string{"device": "/dev/sdb1", "mountpoint": "/mnt/usb"}, adminCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d, want 403", rec.Code)
	}
	if code := errorCode(t, rec); code != "CSRF_INVALID" {
		t.Errorf("missing CSRF code = %q, want CSRF_INVALID", code)
	}
}
