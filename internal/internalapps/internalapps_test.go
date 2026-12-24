package internalapps_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ffos/internal/internalapps"
)

// manifestEntry 是测试期望的清单元数据，取值来自引入清单之前的 web/src/apps/registry.ts。
type manifestEntry struct {
	title  string
	view   string
	width  int
	height int
}

// manifestIDs 返回清单里的应用 ID，顺序即桌面图标与开始菜单的顺序。
// 期望值取自清单本身，新增内置应用时不需要改测试；清单的顺序与 Kconfig 是否一致
// 由 tools/kconfig/ffos_config.py check 负责。
func manifestIDs(t *testing.T) []string {
	t.Helper()
	ids := make([]string, 0)
	for _, app := range internalapps.Apps() {
		ids = append(ids, app.ID)
	}
	return ids
}

// TestManifest 验证清单内容：顺序即桌面顺序，元数据与改造前的注册表一致，视图文件存在，返回值是副本。
func TestManifest(t *testing.T) {
	want := map[string]manifestEntry{
		"resource-manager": {"资源管理器", "web/src/views/ResourceMonitorView.vue", 1120, 700},
		"files":            {"文件管理", "web/src/views/FilesView.vue", 960, 620},
		"devices":          {"设备管理", "web/src/views/DeviceView.vue", 920, 640},
		"metrics":          {"状态监控", "web/src/views/MetricsView.vue", 900, 620},
		"apps":             {"应用中心", "web/src/views/AppsView.vue", 900, 620},
		"settings":         {"系统设置", "web/src/views/SettingsView.vue", 920, 640},
	}

	apps := internalapps.Apps()
	for _, app := range apps {
		exp, ok := want[app.ID]
		if !ok {
			t.Fatalf("清单包含未预期的应用 %q", app.ID)
		}
		if app.Title != exp.title || app.View != exp.view || app.Width != exp.width || app.Height != exp.height {
			t.Errorf("应用 %q 元数据 = %q %q %dx%d，期望 %q %q %dx%d",
				app.ID, app.Title, app.View, app.Width, app.Height, exp.title, exp.view, exp.width, exp.height)
		}
		if app.Icon == "" {
			t.Errorf("应用 %q 缺少图标", app.ID)
		}
		if app.AdminOnly {
			t.Errorf("应用 %q 不应仅管理员可见", app.ID)
		}
		if !internalapps.ValidID(app.ID) {
			t.Errorf("ValidID(%q) 应为 true", app.ID)
		}
		// view 相对仓库根；本包位于 internal/internalapps，仓库根是上两级。
		if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(app.View))); err != nil {
			t.Errorf("应用 %q 的视图文件不存在：%v", app.ID, err)
		}
	}

	// 返回值是副本：调用方改动它不能污染包内清单。
	apps[0].Title = "篡改"
	if got := internalapps.Apps()[0].Title; got != "文件管理" {
		t.Errorf("Apps() 应返回副本，实际后续调用读到 %q", got)
	}
}

// selectionCase 是共享用例表 testdata/selection_cases.json 中的一条用例。
// 前后端两个选择解析器（Go 与 TypeScript）使用同一份数据，保证两端对相同输入的判定一致。
type selectionCase struct {
	Spec string   `json:"spec"`
	OK   bool     `json:"ok"`
	IDs  []string `json:"ids"`
}

// loadSelectionCases 读取共享用例表。
func loadSelectionCases(t *testing.T) []selectionCase {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "selection_cases.json"))
	if err != nil {
		t.Fatalf("读取共享用例表：%v", err)
	}
	var cases []selectionCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("解析共享用例表：%v", err)
	}
	if len(cases) == 0 {
		t.Fatal("共享用例表为空")
	}
	return cases
}

// TestParseSelectionCases 用共享用例表验证选择串解析：合法串得到对应应用（顺序按清单），
// 空项、未知 ID、重复 ID 报错且带统一前缀。
func TestParseSelectionCases(t *testing.T) {
	allIDs := manifestIDs(t)
	for _, tc := range loadSelectionCases(t) {
		set, err := internalapps.ParseSelection(tc.Spec)
		if !tc.OK {
			if err == nil {
				t.Errorf("ParseSelection(%q) 应报错，实际得到 %v", tc.Spec, set.IDs())
			} else if !strings.Contains(err.Error(), "internal apps selection: ") {
				t.Errorf("ParseSelection(%q) 的错误 %q 缺少统一前缀", tc.Spec, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseSelection(%q) 返回错误：%v", tc.Spec, err)
			continue
		}
		want := tc.IDs
		if len(want) == 1 && want[0] == "*" {
			want = allIDs
		}
		if got := set.IDs(); !reflect.DeepEqual(got, want) {
			t.Errorf("ParseSelection(%q).IDs() = %v，期望 %v", tc.Spec, got, want)
		}
	}
}

// TestParseSelectionErrorListsValidApps 验证未知 ID 与重复 ID 的错误信息都点名该 ID，并列出全部合法 ID。
func TestParseSelectionErrorListsValidApps(t *testing.T) {
	cases := []struct{ spec, mention string }{
		{"bogus", `unknown app "bogus"`},
		{"files,files", `duplicate app "files"`},
	}
	for _, tc := range cases {
		_, err := internalapps.ParseSelection(tc.spec)
		if err == nil {
			t.Fatalf("ParseSelection(%q) 应报错", tc.spec)
		}
		msg := err.Error()
		if !strings.Contains(msg, tc.mention) {
			t.Errorf("ParseSelection(%q) 的错误应包含 %q：%q", tc.spec, tc.mention, msg)
		}
		for _, id := range manifestIDs(t) {
			if !strings.Contains(msg, id) {
				t.Errorf("ParseSelection(%q) 的错误应列出合法 ID %q：%q", tc.spec, id, msg)
			}
		}
	}
}

// TestSetEnabledAndIDs 验证集合查询：nil 集合对任何 ID 都视为未启用，IDs() 按清单顺序输出。
func TestSetEnabledAndIDs(t *testing.T) {
	var nilSet internalapps.Set
	if nilSet.Enabled("files") || nilSet.Enabled("") {
		t.Error("nil 集合对任何 ID 都应返回 false")
	}

	set, err := internalapps.ParseSelection("settings,files")
	if err != nil {
		t.Fatalf("ParseSelection: %v", err)
	}
	for id, want := range map[string]bool{"files": true, "settings": true, "devices": false, "": false} {
		if got := set.Enabled(id); got != want {
			t.Errorf("Enabled(%q) = %v，期望 %v", id, got, want)
		}
	}
	// 输入顺序是 settings 在前，输出仍按清单顺序。
	if got, want := set.IDs(), []string{"files", "settings"}; !reflect.DeepEqual(got, want) {
		t.Errorf("IDs() = %v，期望按清单顺序 %v", got, want)
	}
	// 全量集合的顺序应与清单一致。
	if got, want := internalapps.All().IDs(), manifestIDs(t); !reflect.DeepEqual(got, want) {
		t.Errorf("All().IDs() = %v，期望 %v", got, want)
	}
	if internalapps.ValidID("bogus") || internalapps.ValidID("") {
		t.Error("ValidID 对清单外的 ID 应返回 false")
	}
}
