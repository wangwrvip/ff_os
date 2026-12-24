// Package internalapps 维护 ffos 内置（内部）应用清单与编译期应用选择，供 httpapi 与 cmd/ffos
// 按应用裁剪路由、服务与后台任务。
//
// 清单 apps.json 同时被前端构建读取（web/build/internal-apps.ts），是桌面顺序与构建裁剪的单一来源。
package internalapps

import (
	"bytes"
	// 嵌入到 []byte 时必须用空白导入：embed 包只在指令中出现，没有可直接引用的标识符。
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// App 是清单中的一个内置（内部）应用条目。它属于编译期资产，不持久化，运行期只读。
type App struct {
	// ID 是应用唯一标识：匹配 idPattern 且清单内唯一，也是应用选择串中使用的名称。
	ID string `json:"id"`
	// Title 是桌面图标与窗口标题。
	Title string `json:"title"`
	// Icon 是图标字符（emoji）。
	Icon string `json:"icon"`
	// View 是前端视图文件路径，相对仓库根（如 web/src/views/FilesView.vue）。
	View string `json:"view"`
	// Width 是新窗口默认宽度，单位像素，必须大于 0。
	Width int `json:"width"`
	// Height 是新窗口默认高度，单位像素，必须大于 0。
	Height int `json:"height"`
	// AdminOnly 为 true 时仅管理员可见。
	AdminOnly bool `json:"adminOnly"`
}

// Set 是已启用的内部应用 ID 集合。零值（nil）表示没有任何应用被启用，Enabled 对任何 ID 都返回 false。
type Set map[string]struct{}

// manifestJSON 是内嵌的内部应用清单，随二进制发布，在包初始化时解析一次。
//
//go:embed apps.json
var manifestJSON []byte

// idPattern 是合法应用 ID 的格式：小写字母开头，其后为小写字母、数字或连字符。
// 前端选择解析（web/build/internal-apps.ts）使用同一条规则。
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// apps 是解析后的清单，顺序与 apps.json 一致（即桌面顺序）。只在 init 中写入，之后并发只读。
var apps []App

// compileSelection 是编译期注入的应用选择串，由构建命令设置：
//
//	go build -ldflags "-X ffos/internal/internalapps.compileSelection=<选择串>"
//
// 未注入时为空串，表示全部应用。取值在构建期确定，运行期不修改（单测注入除外）。
var compileSelection string

// init 在包加载时解析并校验清单。清单是编译期资产，损坏属于编程错误，直接 panic 让问题尽早暴露。
// 参数：无。返回：无。错误：清单非法时 panic。
// 注意：包内测试可以通过修改 compileSelection 模拟注入，但不应改动 apps。
func init() {
	parsed, err := parseManifest(manifestJSON)
	if err != nil {
		panic("internalapps: " + err.Error())
	}
	apps = parsed
}

// parseManifest 解析并校验清单内容。
// 参数：data — apps.json 的原始字节，不能为空。
// 返回：按文件顺序排列的条目。
// 错误：JSON 非法、存在未知字段、清单之后还有多余数据、清单为空，或任一条目的字段不满足约束。
// 注意：只校验数据本身，不访问文件系统（运行中的二进制里没有源码树）。
func parseManifest(data []byte) ([]App, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	// 拒绝未知字段：字段名拼错时不能被静默当成零值。
	dec.DisallowUnknownFields()
	var list []App
	if err := dec.Decode(&list); err != nil {
		return nil, fmt.Errorf("parse apps.json: %w", err)
	}
	// 数组之后不能再有其它 JSON 值，否则说明文件被拼接或截断错位。
	if dec.More() {
		return nil, fmt.Errorf("parse apps.json: unexpected trailing data")
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("apps.json must contain at least one app")
	}
	seen := make(map[string]bool, len(list))
	for i, app := range list {
		if !idPattern.MatchString(app.ID) {
			return nil, fmt.Errorf("apps.json[%d]: invalid id %q", i, app.ID)
		}
		if seen[app.ID] {
			return nil, fmt.Errorf("apps.json[%d]: duplicate id %q", i, app.ID)
		}
		seen[app.ID] = true
		if app.Title == "" || app.Icon == "" || app.View == "" {
			return nil, fmt.Errorf("apps.json[%d] (%s): title, icon and view are required", i, app.ID)
		}
		if app.Width <= 0 || app.Height <= 0 {
			return nil, fmt.Errorf("apps.json[%d] (%s): width and height must be positive", i, app.ID)
		}
	}
	return list, nil
}

// Apps 返回内部应用清单的副本，顺序与 apps.json 一致（即桌面图标与开始菜单的顺序）。
// 参数：无。
// 返回：清单条目组成的新切片，调用方可以自由修改。
// 错误：无。
// 注意：每次调用都复制一份；清单只有个位数条目，直接复制即可。
func Apps() []App {
	return append([]App(nil), apps...)
}

// ValidID 判断 id 是否为清单中的合法应用 ID。
// 参数：id — 待检查的 ID，可以为空。
// 返回：id 在清单中时为 true。
// 错误：无。
// 注意：无。
func ValidID(id string) bool {
	for _, app := range apps {
		if app.ID == id {
			return true
		}
	}
	return false
}

// All 返回包含清单中全部应用的集合。
// 参数：无。
// 返回：新建的全量集合。
// 错误：无。
// 注意：每次调用都返回新集合，调用方修改它不影响其它调用方。
func All() Set {
	set := make(Set, len(apps))
	for _, app := range apps {
		set[app.ID] = struct{}{}
	}
	return set
}

// Enabled 判断 id 对应的应用是否在集合中，即是否编入了本次构建。
// 参数：s — 应用集合，可以为 nil；id — 应用 ID，可以为空。
// 返回：应用启用时为 true；nil 或空集合对任何 ID 都返回 false。
// 错误：无。
// 注意：没有显式配置时一律按「未启用」处理，避免漏配时意外暴露路由。
func (s Set) Enabled(id string) bool {
	_, ok := s[id]
	return ok
}

// IDs 返回集合中的应用 ID，按清单顺序排列（与选择串的书写顺序无关）。
// 参数：s — 应用集合，可以为 nil。
// 返回：ID 切片；空集合返回空切片。
// 错误：无。
// 注意：无。
func (s Set) IDs() []string {
	ids := make([]string, 0, len(s))
	for _, app := range apps {
		if _, ok := s[app.ID]; ok {
			ids = append(ids, app.ID)
		}
	}
	return ids
}

// ParseSelection 解析应用选择串。规则与前端构建共用同一份用例表（testdata/selection_cases.json）。
// 参数：spec — 选择串。空串、纯空白或 "all" 表示全部应用；否则为逗号分隔的应用 ID，整串与每一项两端的空白忽略。
// 返回：已启用应用的集合；出错时为 nil。
// 错误：错误信息以 "internal apps selection: " 开头——含空项（empty item）、未知 ID（unknown app，附全部合法 ID）、重复 ID（duplicate app，附全部合法 ID）。
// 注意：只做文本解析，不读取环境变量，也不读取编译期注入值。
func ParseSelection(spec string) (Set, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "all" {
		return All(), nil
	}
	set := make(Set)
	for _, item := range strings.Split(spec, ",") {
		id := strings.TrimSpace(item)
		if id == "" {
			return nil, fmt.Errorf("internal apps selection: empty item in %q", spec)
		}
		if !ValidID(id) {
			return nil, fmt.Errorf("internal apps selection: unknown app %q (valid: %s)", id, strings.Join(All().IDs(), ", "))
		}
		// 重复 ID 多半是复制粘贴出错，按非法处理而不是静默去重。
		if _, dup := set[id]; dup {
			return nil, fmt.Errorf("internal apps selection: duplicate app %q (valid: %s)", id, strings.Join(All().IDs(), ", "))
		}
		set[id] = struct{}{}
	}
	return set, nil
}

// BuildSelection 返回编译期注入的应用选择（包级变量 compileSelection）对应的集合。
// 参数：无。
// 返回：已启用应用的集合；注入值为空串时等于全量。
// 错误：编译期注入的选择串非法时返回 ParseSelection 的错误，调用方必须拒绝启动。
// 注意：供 ffos serve 启动时调用；直接 go build 不注入时等同全量，保证开发与测试路径不变。
func BuildSelection() (Set, error) {
	return ParseSelection(compileSelection)
}
