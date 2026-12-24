package httpapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ffos/internal/httpapi"
	"ffos/internal/internalapps"
)

// routeOwners 列出 httpapi 注册的每一条路由及其归属的内部应用；"" 表示核心路由，始终注册。
// 新增或删除路由而未同步本表时，TestInternalAppRouteOwnership 会失败——漏归类的路由等于无条件暴露。
var routeOwners = map[string]string{
	// 核心：初始化、登录会话、本人改密。
	"GET /api/v1/setup/status":         "",
	"POST /api/v1/setup":               "",
	"POST /api/v1/auth/login":          "",
	"GET /api/v1/auth/me":              "",
	"POST /api/v1/auth/logout":         "",
	"POST /api/v1/users/{id}/password": "",
	// settings：用户管理、审计查询、系统设置、Docker 设置。
	"GET /api/v1/users":             "settings",
	"POST /api/v1/users":            "settings",
	"PATCH /api/v1/users/{id}":      "settings",
	"DELETE /api/v1/users/{id}":     "settings",
	"GET /api/v1/audit/logs":        "settings",
	"GET /api/v1/settings":          "settings",
	"PATCH /api/v1/settings":        "settings",
	"GET /api/v1/docker/settings":   "settings",
	"PATCH /api/v1/docker/settings": "settings",
	// devices：设备信息与挂载、网络变更。
	"GET /api/v1/device/info":              "devices",
	"GET /api/v1/device/storage":           "devices",
	"GET /api/v1/device/network":           "devices",
	"GET /api/v1/device/sensors":           "devices",
	"GET /api/v1/device/peripherals":       "devices",
	"POST /api/v1/device/storage/mount":    "devices",
	"POST /api/v1/device/storage/unmount":  "devices",
	"PATCH /api/v1/device/network/{iface}": "devices",
	// files：文件根授权与文件操作。
	"GET /api/v1/files/roots":           "files",
	"GET /api/v1/file-roots":            "files",
	"GET /api/v1/users/{id}/file-roots": "files",
	"PUT /api/v1/users/{id}/file-roots": "files",
	"GET /api/v1/files/list":            "files",
	"GET /api/v1/files/stat":            "files",
	"POST /api/v1/files/mkdir":          "files",
	"POST /api/v1/files/rename":         "files",
	"POST /api/v1/files/copy":           "files",
	"POST /api/v1/files/move":           "files",
	"POST /api/v1/files/delete":         "files",
	"POST /api/v1/files/upload":         "files",
	"GET /api/v1/files/download":        "files",
	"GET /api/v1/files/search":          "files",
	// apps：应用中心与统一网关（/apps/ 由 s.mux.Handle 注册，模式不带方法前缀）。
	"GET /api/v1/apps":               "apps",
	"POST /api/v1/apps/install":      "apps",
	"DELETE /api/v1/apps/{id}":       "apps",
	"POST /api/v1/apps/{id}/start":   "apps",
	"POST /api/v1/apps/{id}/stop":    "apps",
	"POST /api/v1/apps/{id}/restart": "apps",
	"PATCH /api/v1/apps/{id}":        "apps",
	"GET /api/v1/apps/{id}/logs":     "apps",
	"GET /api/v1/apps/{id}/icon":     "apps",
	"/apps/":                         "apps",
	// metrics：当前快照、历史与 WebSocket。
	"GET /api/v1/metrics/current": "metrics",
	"GET /api/v1/metrics/history": "metrics",
	"GET /api/v1/ws":              "metrics",
	// resource-manager：资源监视器的按需采样（summary 登录即可，processes 仅管理员）。
	"GET /api/v1/resmon/summary":   "resource-manager",
	"GET /api/v1/resmon/processes": "resource-manager",
}

// muxPattern 匹配 s.mux.Handle / s.mux.HandleFunc 的第一个字符串字面量参数，即路由模式。
var muxPattern = regexp.MustCompile(`s\.mux\.Handle(?:Func)?\(\s*"([^"]+)"`)

// sourceRoutes 从包内非测试源码抽取全部已注册的 mux 模式。
// 路由是否注册是行为，只能逐条请求验证；「一共有哪些路由」则从源码发现，二者合起来才能发现漏归类的路由。
func sourceRoutes(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("列出源码文件：%v", err)
	}
	found := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s：%v", file, err)
		}
		for _, m := range muxPattern.FindAllStringSubmatch(string(data), -1) {
			found[m[1]] = true
		}
	}
	return found
}

// requestPath 把路由模式转成可直接请求的方法与路径：填充路径参数，网关前缀补一段探测路径。
func requestPath(pattern string) (method, path string) {
	if !strings.Contains(pattern, " ") {
		return http.MethodGet, strings.TrimSuffix(pattern, "/") + "/probe/"
	}
	method, path, _ = strings.Cut(pattern, " ")
	path = strings.ReplaceAll(path, "{id}", "1")
	return method, strings.ReplaceAll(path, "{iface}", "eth0")
}

// selectionFor 返回只启用指定应用的选择集合。
func selectionFor(t *testing.T, appID string) internalapps.Set {
	t.Helper()
	set, err := internalapps.ParseSelection(appID)
	if err != nil {
		t.Fatalf("ParseSelection(%q)：%v", appID, err)
	}
	return set
}

// TestInternalAppRouteOwnership 验证路由归属：源码中的每条路由都已归类；默认构造等于全量；
// 仅启用单个应用时，只有核心路由与该应用的路由已注册，其余应用的路由一律 404。
func TestInternalAppRouteOwnership(t *testing.T) {
	// 1) 归属表与源码双向一致。
	found := sourceRoutes(t)
	for pattern := range found {
		if _, ok := routeOwners[pattern]; !ok {
			t.Errorf("路由 %q 已在源码中注册，但没有归入 routeOwners", pattern)
		}
	}
	for pattern := range routeOwners {
		if !found[pattern] {
			t.Errorf("routeOwners 中的路由 %q 已不在源码中注册", pattern)
		}
	}

	// 不带 Cookie 发请求：已注册的受保护接口返回 401，未注册的接口返回 404，以此判断路由是否注册。
	assertRegistered := func(env *testEnv, pattern string, want bool) {
		t.Helper()
		method, path := requestPath(pattern)
		rec := env.request(method, path, nil, nil, "")
		if got := rec.Code != http.StatusNotFound; got != want {
			t.Errorf("%s %s（%q）已注册 = %v，期望 %v（状态码 %d）", method, path, pattern, got, want, rec.Code)
		}
	}

	// 2) 默认构造（不传 WithInternalApps）与传入 nil 集合都等于全量。
	for _, env := range []*testEnv{
		newEnv(t, nil),
		newEnvWithOpts(t, nil, httpapi.WithInternalApps(nil)),
	} {
		for pattern := range routeOwners {
			assertRegistered(env, pattern, true)
		}
	}

	// 3) 仅启用单个应用：核心路由与该应用的路由已注册，其它应用的路由全部 404（未登录请求也一样）。
	for _, app := range internalapps.Apps() {
		env := newEnvWithOpts(t, nil, httpapi.WithInternalApps(selectionFor(t, app.ID)))
		for pattern, owner := range routeOwners {
			assertRegistered(env, pattern, owner == "" || owner == app.ID)
		}
	}
}
