package internalapps_test

import (
	"reflect"
	"strings"
	"testing"

	"ffos/internal/internalapps"
)

// TestParseSelectionFile 验证选择标记文件的解析：合法内容按文件顺序返回，损坏的标记一律报错。
// 标记由前端构建写入，serve 启动时用它自检前后端选择是否一致；损坏的标记不能被当成「一致」放过。
func TestParseSelectionFile(t *testing.T) {
	t.Run("合法标记按文件顺序返回", func(t *testing.T) {
		ids, err := internalapps.ParseSelectionFile([]byte(`{"apps":["settings","files"]}`))
		if err != nil {
			t.Fatalf("ParseSelectionFile 返回错误：%v", err)
		}
		if want := []string{"settings", "files"}; !reflect.DeepEqual(ids, want) {
			t.Errorf("ids = %v，期望 %v", ids, want)
		}
	})

	bad := []struct {
		name string
		json string
	}{
		{"空数组", `{"apps":[]}`},
		{"重复 ID", `{"apps":["files","files"]}`},
		{"清单外的 ID", `{"apps":["bogus"]}`},
		{"未知字段", `{"apps":["files"],"extra":1}`},
		{"JSON 非法", `{"apps":`},
		{"类型错误", `{"apps":"files"}`},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			ids, err := internalapps.ParseSelectionFile([]byte(tc.json))
			if err == nil {
				t.Fatalf("应拒绝该标记，实际解析出 %v", ids)
			}
			if !strings.Contains(err.Error(), "internal apps selection file: ") {
				t.Errorf("错误 %q 缺少统一前缀", err)
			}
		})
	}
}
