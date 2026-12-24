package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"ffos/internal/httpapi"
	"ffos/internal/metrics"
)

// resmonPathSummary 与 resmonPathProcesses 是资源管理器的两条只读接口。
const (
	resmonPathSummary   = "/api/v1/resmon/summary"
	resmonPathProcesses = "/api/v1/resmon/processes"
	resmonPathHistory   = "/api/v1/resmon/history"
)

// newResmonEnv 创建启用指定内部应用、并注入指向空目录的采样器的测试环境（采样器不读真实 /proc，结果全是零值与空切片）。
// 参数：apps — 应用选择串，通常含 "resource-manager"；需要通过 API 创建普通用户时还要带上 "settings"。
func newResmonEnv(t *testing.T, apps string) *testEnv {
	t.Helper()
	return newEnvWithOpts(t, nil,
		httpapi.WithInternalApps(selectionFor(t, apps)),
		httpapi.WithResmon(metrics.NewDetailSampler(metrics.Options{Root: t.TempDir()})),
	)
}

// decodeStrict 把响应体严格解码到 dst：响应里出现 dst 没有声明的字段时失败。
// 用途：钉住 JSON 契约——多余字段与缺失字段一样都意味着契约变了。
// 注意：从响应体的副本读取，之后还能继续用 rec.Body 查看原始内容。
func decodeStrict(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		t.Fatalf("decode response: %v（body=%s）", err, rec.Body.String())
	}
}

// TestResmonSummary 验证 GET /api/v1/resmon/summary：未登录 401，登录后 200，
// 响应顶层就是 Detail（与 /metrics/current 一样没有额外信封），字段名为 camelCase，切片字段在无数据时为 []；
// 应用未启用时 404，默认全量构造时服务已自行构造。
// 解码用的匿名结构体故意不引用 metrics.Detail：它钉住的是前端依赖的 JSON 契约，而不是 Go 类型本身。
func TestResmonSummary(t *testing.T) {
	env := newResmonEnv(t, "resource-manager")

	// 未登录被拒绝。
	rec := env.request(http.MethodGet, resmonPathSummary, nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous GET %s status = %d, want 401", resmonPathSummary, rec.Code)
	}

	adminCookie, _ := env.setupAdmin()
	rec = env.request(http.MethodGet, resmonPathSummary, nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d body=%s", resmonPathSummary, rec.Code, rec.Body.String())
	}
	var summary struct {
		Hostname   string `json:"hostname"`
		UptimeSec  uint64 `json:"uptimeSec"`
		RatesValid bool   `json:"ratesValid"`
		CPU        struct {
			Model   string `json:"model"`
			Sockets int    `json:"sockets"`
			Cores   int    `json:"cores"`
			Threads int    `json:"threads"`
		} `json:"cpu"`
		CPUTimes struct {
			Usage  float64 `json:"usage"`
			User   float64 `json:"user"`
			System float64 `json:"system"`
			IOWait float64 `json:"iowait"`
			Other  float64 `json:"other"`
		} `json:"cpuTimes"`
		Load1  float64 `json:"load1"`
		Load5  float64 `json:"load5"`
		Load15 float64 `json:"load15"`
		Mem    struct {
			Total     uint64 `json:"total"`
			Used      uint64 `json:"used"`
			Free      uint64 `json:"free"`
			Available uint64 `json:"available"`
			Cached    uint64 `json:"cached"`
			Buffers   uint64 `json:"buffers"`
			SwapTotal uint64 `json:"swapTotal"`
			SwapUsed  uint64 `json:"swapUsed"`
			SwapFree  uint64 `json:"swapFree"`
		} `json:"mem"`
		Disks []struct {
			Device   string  `json:"device"`
			Mount    string  `json:"mount"`
			Total    uint64  `json:"total"`
			Used     uint64  `json:"used"`
			ReadBps  float64 `json:"readBps"`
			WriteBps float64 `json:"writeBps"`
			BusyPct  float64 `json:"busyPct"`
			Tracked  bool    `json:"tracked"`
		} `json:"disks"`
		Networks []struct {
			Name     string  `json:"name"`
			Receive  float64 `json:"receive"`
			Transmit float64 `json:"transmit"`
			RxBytes  uint64  `json:"rxBytes"`
			TxBytes  uint64  `json:"txBytes"`
			Virtual  bool    `json:"virtual"`
		} `json:"networks"`
		Temperatures []struct {
			Name    string  `json:"name"`
			Celsius float64 `json:"celsius"`
		} `json:"temperatures"`
	}
	decodeStrict(t, rec, &summary)
	if summary.RatesValid {
		t.Errorf("首次采样 ratesValid = true，期望 false")
	}
	// 原始 JSON 里切片字段必须是 []，而不是 null（前端直接 map 渲染）。
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode summary as raw map: %v", err)
	}
	for _, field := range []string{"disks", "networks", "temperatures"} {
		if got := string(raw[field]); got != "[]" {
			t.Errorf("summary.%s = %s，期望 []（空切片而不是 null）", field, got)
		}
	}

	// 应用未启用时路由不存在（404 而不是 401）：只启用系统设置的环境里没有任何 resmon 路由。
	other := newEnvWithOpts(t, nil, httpapi.WithInternalApps(selectionFor(t, "settings")))
	adminOther, _ := other.setupAdmin()
	for _, path := range []string{resmonPathSummary, resmonPathProcesses} {
		rec = other.request(http.MethodGet, path, nil, adminOther, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("未启用 resource-manager 时 GET %s status = %d, want 404", path, rec.Code)
		}
	}

	// 默认全量构造（不注入 WithResmon）时，服务会自行构造采样器：管理员能拿到 200。
	// 这里读的是测试机真实的 /proc，正好覆盖默认实例的构造路径。
	full := newEnv(t, nil)
	fullCookie, _ := full.setupAdmin()
	rec = full.request(http.MethodGet, resmonPathSummary, nil, fullCookie, "")
	if rec.Code != http.StatusOK {
		t.Errorf("默认构造 GET %s status = %d body=%s, want 200", resmonPathSummary, rec.Code, rec.Body.String())
	}
}

// TestResmonProcessesAdminOnly 验证 GET /api/v1/resmon/processes 的权限：未登录 401、普通用户 403、管理员 200，
// 响应顶层就是 ProcessList（valid + processes 数组，无进程时为 []）；同一个普通用户看 summary 则是 200。
// 创建普通用户要走 settings 应用的接口，所以这里同时启用 settings。
func TestResmonProcessesAdminOnly(t *testing.T) {
	env := newResmonEnv(t, "resource-manager,settings")

	// 未登录被拒绝。
	rec := env.request(http.MethodGet, resmonPathProcesses, nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous GET %s status = %d, want 401", resmonPathProcesses, rec.Code)
	}

	adminCookie, adminCSRF := env.setupAdmin()
	// 普通用户：已登录但不是管理员，403。
	env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, _ := env.login("alice", "alicepass1")
	rec = env.request(http.MethodGet, resmonPathProcesses, nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("普通用户 GET %s status = %d, want 403", resmonPathProcesses, rec.Code)
	}
	if code := errorCode(t, rec); code != "FORBIDDEN" {
		t.Errorf("普通用户错误码 = %q，期望 FORBIDDEN", code)
	}
	// 同一个普通用户看性能数据：登录即可。
	rec = env.request(http.MethodGet, resmonPathSummary, nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Errorf("普通用户 GET %s status = %d, want 200", resmonPathSummary, rec.Code)
	}

	// 管理员：200，响应含 valid 与 processes。
	rec = env.request(http.MethodGet, resmonPathProcesses, nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员 GET %s status = %d body=%s", resmonPathProcesses, rec.Code, rec.Body.String())
	}
	var list struct {
		Valid     bool `json:"valid"`
		Processes []struct {
			PID      int32   `json:"pid"`
			Name     string  `json:"name"`
			User     string  `json:"user"`
			State    string  `json:"state"`
			CPU      float64 `json:"cpu"`
			Memory   uint64  `json:"memory"`
			ReadBps  float64 `json:"readBps"`
			WriteBps float64 `json:"writeBps"`
		} `json:"processes"`
	}
	decodeStrict(t, rec, &list)
	if list.Valid {
		t.Errorf("首次采样 valid = true，期望 false")
	}
	// 注入的采样器指向空目录：没有任何进程，但必须是 [] 而不是 null。
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode processes as raw map: %v", err)
	}
	if got := string(raw["processes"]); got != "[]" {
		t.Errorf("processes = %s，期望 []（空切片而不是 null）", got)
	}
}

// TestResmonHistory 验证 GET /api/v1/resmon/history：未登录 401，登录后 200，
// 返回分钟聚合点（ts/avg/max），参数校验返回 400（RESMON_INVALID），旧 metrics 接口已移除（404）。
func TestResmonHistory(t *testing.T) {
	env := newResmonEnv(t, "resource-manager")

	// 未登录被拒绝。
	for _, path := range []string{"/api/v1/resmon/history?metric=cpu.usage", "/api/v1/metrics/current", "/api/v1/metrics/history?metric=cpu.usage", "/api/v1/ws"} {
		rec := env.request(http.MethodGet, path, nil, nil, "")
		if rec.Code == http.StatusOK {
			t.Errorf("anonymous GET %s status = %d, want non-200", path, rec.Code)
		}
	}

	// 旧 metrics 接口不再注册：登录后也是 404。
	adminCookie, _ := env.setupAdmin()
	for _, path := range []string{"/api/v1/metrics/current", "/api/v1/metrics/history?metric=cpu.usage", "/api/v1/ws"} {
		rec := env.request(http.MethodGet, path, nil, adminCookie, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, rec.Code)
		}
	}

	// 历史接口：直接写入一条记录后用时间范围查询。
	ts := env.now.Add(-60 * 1e9).Unix()
	ctx := context.Background()
	if _, err := env.db.ExecContext(ctx,
		`INSERT INTO metrics_history (ts, metric, label, avg, max) VALUES (?, 'cpu.usage', '', 12.5, 20)`, ts); err != nil {
		t.Fatalf("insert history: %v", err)
	}
	q := url.Values{}
	q.Set("metric", "cpu.usage")
	q.Set("from", itoa(int64(ts-60)))
	q.Set("to", itoa(int64(ts+60)))
	rec := env.request(http.MethodGet, "/api/v1/resmon/history?"+q.Encode(), nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET resmon/history status = %d body=%s", rec.Code, rec.Body.String())
	}
	var history struct {
		Points []struct {
			Ts  int64   `json:"ts"`
			Avg float64 `json:"avg"`
			Max float64 `json:"max"`
		} `json:"points"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if len(history.Points) != 1 || history.Points[0].Ts != ts || history.Points[0].Avg != 12.5 || history.Points[0].Max != 20 {
		t.Fatalf("history points = %+v", history.Points)
	}

	// 参数校验。
	for name, path := range map[string]string{
		"missing metric": "/api/v1/resmon/history",
		"invalid from":   "/api/v1/resmon/history?metric=cpu.usage&from=abc",
		"invalid to":     "/api/v1/resmon/history?metric=cpu.usage&to=abc",
		"from > to":      "/api/v1/resmon/history?metric=cpu.usage&from=100&to=10",
	} {
		rec := env.request(http.MethodGet, path, nil, adminCookie, "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d body=%s, want 400", name, rec.Code, rec.Body.String())
			continue
		}
		if code := errorCode(t, rec); code != "RESMON_INVALID" {
			t.Errorf("%s error code = %q, want RESMON_INVALID", name, code)
		}
	}

	// 应用未启用时历史接口也是 404。
	trimmed := newEnvWithOpts(t, nil, httpapi.WithInternalApps(selectionFor(t, "settings")))
	trimCookie, _ := trimmed.setupAdmin()
	rec = trimmed.request(http.MethodGet, "/api/v1/resmon/history?metric=cpu.usage", nil, trimCookie, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("未启用 resource-manager 时 GET resmon/history status = %d, want 404", rec.Code)
	}
}
