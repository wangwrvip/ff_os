package main

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"ffos/internal/config"
	"ffos/internal/httpapi"
	"ffos/internal/internalapps"
	"ffos/internal/store"
	"ffos/web"
)

// newSelectionDB 建一个已完成迁移的临时 SQLite，供启动装配测试使用。
func newSelectionDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "ffos.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return db
}

// trimConfig 返回各目录都指向独立临时目录的配置，避免测试触碰系统路径。
func trimConfig(t *testing.T) config.Config {
	t.Helper()
	return config.Config{DataRoot: t.TempDir(), DataDir: t.TempDir(), AppsDir: t.TempDir(), RunDir: t.TempDir()}
}

// TestStartComponentsSelection 验证启动装配按选择创建组件：未启用应用的组件为 nil；
// files 的启动期副作用（创建固定文件空间目录）只在 files 启用时发生。
func TestStartComponentsSelection(t *testing.T) {
	db := newSelectionDB(t)
	cases := []struct {
		spec                 string
		files, apps, metrics bool
	}{
		{spec: "settings"},
		{spec: "files,metrics", files: true, metrics: true},
		{spec: "files,apps", files: true, apps: true},
	}
	for _, tc := range cases {
		t.Run(tc.spec, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg := trimConfig(t)
			set, err := internalapps.ParseSelection(tc.spec)
			if err != nil {
				t.Fatalf("ParseSelection(%q)：%v", tc.spec, err)
			}

			comps, err := startComponents(ctx, cfg, db, set)
			if err != nil {
				t.Fatalf("startComponents: %v", err)
			}

			if (comps.fileSvc != nil) != tc.files {
				t.Errorf("文件服务是否创建 = %v，期望 %v", comps.fileSvc != nil, tc.files)
			}
			if (comps.manager != nil) != tc.apps {
				t.Errorf("应用管理器是否创建 = %v，期望 %v", comps.manager != nil, tc.apps)
			}
			// 监控的三个组件必须同生同灭：只建其中一部分会让接口在访问 nil 时崩溃。
			if (comps.collector != nil) != tc.metrics || (comps.history != nil) != tc.metrics || (comps.hub != nil) != tc.metrics {
				t.Errorf("监控组件是否创建 = collector %v / history %v / hub %v，期望均为 %v",
					comps.collector != nil, comps.history != nil, comps.hub != nil, tc.metrics)
			}

			_, statErr := os.Stat(filepath.Join(cfg.DataRoot, "files"))
			switch {
			case tc.files && statErr != nil:
				t.Errorf("files 启用时固定根目录应被创建：%v", statErr)
			case !tc.files && !errors.Is(statErr, fs.ErrNotExist):
				t.Errorf("files 未启用时不应创建固定根目录，实际 err = %v", statErr)
			}

			// serve 就是用这份选项构造 HTTP 服务的：未启用应用的路由必须不存在，否则裁剪对真实启动无效。
			srv := httpapi.NewServer(db, cfg, comps.serverOptions()...)
			for _, probe := range []struct{ appID, path string }{
				{"settings", "/api/v1/users"},
				{"devices", "/api/v1/device/info"},
				{"files", "/api/v1/file-roots"},
				{"apps", "/api/v1/apps"},
				{"metrics", "/api/v1/metrics/current"},
				{"resource-manager", "/api/v1/resmon/summary"},
			} {
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, probe.path, nil))
				// 未登录请求：已注册的接口返回 401，未注册的返回 404。
				if got, want := rec.Code != http.StatusNotFound, set.Enabled(probe.appID); got != want {
					t.Errorf("应用 %s 的路由 %s 已注册 = %v，期望 %v（状态码 %d）",
						probe.appID, probe.path, got, want, rec.Code)
				}
			}
		})
	}
}

// TestStartComponentsEnsureRootFailure 验证 files 启用但固定文件空间无法创建时启动失败，而不是带着残缺状态运行。
func TestStartComponentsEnsureRootFailure(t *testing.T) {
	db := newSelectionDB(t)
	cfg := trimConfig(t)
	// 让 data_root 成为一个普通文件：无法在其下创建 files 目录。
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("创建占位文件：%v", err)
	}
	cfg.DataRoot = blocker

	set, err := internalapps.ParseSelection("files")
	if err != nil {
		t.Fatalf("ParseSelection: %v", err)
	}
	comps, err := startComponents(context.Background(), cfg, db, set)
	if err == nil || !strings.Contains(err.Error(), "ensure files root") {
		t.Errorf("err = %v，期望包含 ensure files root", err)
	}
	if comps != nil {
		t.Errorf("失败时不应返回组件，实际 %+v", comps)
	}
}

// TestCheckSelectionConsistency 验证启动期一致性自检：产物没有标记文件、或标记与编译期选择一致时放行；
// 两边不一致、或标记损坏时报错。
func TestCheckSelectionConsistency(t *testing.T) {
	compiled, err := internalapps.ParseSelection("files")
	if err != nil {
		t.Fatalf("ParseSelection: %v", err)
	}
	mark := func(apps string) fstest.MapFS {
		return fstest.MapFS{
			web.InternalAppsSelectionFile: &fstest.MapFile{Data: []byte(`{"apps":[` + apps + `]}`)},
		}
	}
	cases := []struct {
		name    string
		assets  fs.FS
		wantErr string
	}{
		{name: "产物没有标记文件", assets: fstest.MapFS{}},
		{name: "与编译期选择一致", assets: mark(`"files"`)},
		{name: "前端比后端多带应用", assets: mark(`"files","settings"`), wantErr: "make build"},
		{name: "选择完全不同", assets: mark(`"settings"`), wantErr: "make build"},
		{
			name:    "标记损坏",
			assets:  fstest.MapFS{web.InternalAppsSelectionFile: &fstest.MapFile{Data: []byte(`{"apps":"files"}`)}},
			wantErr: "internal apps selection file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSelectionConsistency(tc.assets, compiled)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("应放行，实际错误：%v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v，期望包含 %q", err, tc.wantErr)
			}
		})
	}
}
