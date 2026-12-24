package internalapps

import (
	"reflect"
	"strings"
	"testing"
)

// TestBuildSelectionUsesCompileSelection 验证 BuildSelection 读取 -ldflags -X 注入的编译期选择。
// 变量的真实注入由 tests/build_selection_test.sh 端到端覆盖，这里验证读取、默认全量与报错路径。
func TestBuildSelectionUsesCompileSelection(t *testing.T) {
	old := compileSelection
	t.Cleanup(func() { compileSelection = old })

	compileSelection = ""
	set, err := BuildSelection()
	if err != nil {
		t.Fatalf("未注入选择时 BuildSelection() 应合法：%v", err)
	}
	// 全量 = 清单里的全部 ID，按清单顺序；期望取自清单，新增应用时不需要改这里。
	want := make([]string, 0, len(apps))
	for _, app := range apps {
		want = append(want, app.ID)
	}
	if got := set.IDs(); !reflect.DeepEqual(got, want) {
		t.Errorf("未注入选择时应为全量，实际 %v", got)
	}

	compileSelection = "files,settings"
	set, err = BuildSelection()
	if err != nil {
		t.Fatalf("BuildSelection() 应接受 files,settings：%v", err)
	}
	if got, want := set.IDs(), []string{"files", "settings"}; !reflect.DeepEqual(got, want) {
		t.Errorf("IDs() = %v，期望 %v", got, want)
	}

	compileSelection = "bogus"
	_, err = BuildSelection()
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Errorf("非法编译期选择应报错并点名，实际 err = %v", err)
	}
}
