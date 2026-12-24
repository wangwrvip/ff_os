package internalapps

import (
	"strings"
	"testing"
)

// validAppJSON 是一份合法的清单条目，各用例在它基础上构造坏输入。
const validAppJSON = `{"id":"files","title":"文件管理","icon":"x","view":"web/src/views/FilesView.vue","width":960,"height":620,"adminOnly":false}`

// TestParseManifestRejectsBadInput 验证清单校验拒绝各种损坏的输入。
// 清单是编译期资产：放过一份坏清单，会让前端与后端读到不一致或为零值的数据。
func TestParseManifestRejectsBadInput(t *testing.T) {
	cases := []struct {
		name string
		json string
		want string
	}{
		{"JSON 非法", `[{`, "parse apps.json"},
		// encoding/json 匹配字段名不区分大小写，必须用一个与现有字段毫无关系的名字才能触发未知字段校验。
		{"未知字段", `[` + strings.Replace(validAppJSON, `"adminOnly":false`, `"adminOnly":false,"description":"x"`, 1) + `]`, `unknown field "description"`},
		{"清单之后还有数据", `[` + validAppJSON + `] [` + validAppJSON + `]`, "trailing data"},
		{"空清单", `[]`, "at least one app"},
		{"非法 ID", `[` + strings.Replace(validAppJSON, `"id":"files"`, `"id":"Files"`, 1) + `]`, `invalid id "Files"`},
		{"重复 ID", `[` + validAppJSON + `,` + validAppJSON + `]`, `duplicate id "files"`},
		{"缺少必填字段", `[` + strings.Replace(validAppJSON, `"title":"文件管理",`, ``, 1) + `]`, "title, icon and view are required"},
		{"窗口尺寸非正", `[` + strings.Replace(validAppJSON, `"width":960`, `"width":0`, 1) + `]`, "width and height must be positive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			apps, err := parseManifest([]byte(tc.json))
			if err == nil {
				t.Fatalf("parseManifest 应拒绝该输入，实际解析出 %d 个条目", len(apps))
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("错误信息 = %q，期望包含 %q", err, tc.want)
			}
		})
	}
}

// TestParseManifestAcceptsValidInput 验证合法清单被完整解析，字段映射正确。
func TestParseManifestAcceptsValidInput(t *testing.T) {
	apps, err := parseManifest([]byte(`[` + validAppJSON + `]`))
	if err != nil {
		t.Fatalf("parseManifest 返回错误：%v", err)
	}
	if len(apps) != 1 {
		t.Fatalf("解析出 %d 个条目，期望 1", len(apps))
	}
	app := apps[0]
	if app.ID != "files" || app.Title != "文件管理" || app.Icon != "x" ||
		app.View != "web/src/views/FilesView.vue" || app.Width != 960 || app.Height != 620 || app.AdminOnly {
		t.Errorf("解析结果 = %+v，与输入不符", app)
	}
}
