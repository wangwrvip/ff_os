package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

// TestMetricsHTTPHandlers 验证当前快照与历史查询接口的认证、参数校验与返回格式。
func TestMetricsHTTPHandlers(t *testing.T) {
	env, _ := newMetricsEnv(t)
	adminCookie, _ := env.setupAdmin()

	// 未登录访问被拒绝。
	for _, path := range []string{"/api/v1/metrics/current", "/api/v1/metrics/history?metric=cpu.usage"} {
		rec := env.request(http.MethodGet, path, nil, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous GET %s status = %d, want 401", path, rec.Code)
		}
	}

	// 当前快照返回完整字段（即使 fixture 缺失也应为合法 JSON 零值）。
	rec := env.request(http.MethodGet, "/api/v1/metrics/current", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics/current status = %d body=%s", rec.Code, rec.Body.String())
	}
	var current map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &current); err != nil {
		t.Fatalf("decode current: %v", err)
	}
	for _, field := range []string{"ts", "cpuUsage", "memTotal", "disks", "networks", "temperatures"} {
		if _, ok := current[field]; !ok {
			t.Errorf("current snapshot missing field %q", field)
		}
	}

	// 历史接口：直接写入一条记录后用时间范围查询。
	ts := env.now.Add(-60 * 1e9).Unix() // 分钟对齐附近的时间点
	ctx := context.Background()
	if _, err := env.db.ExecContext(ctx,
		`INSERT INTO metrics_history (ts, metric, label, avg, max) VALUES (?, 'cpu.usage', '', 12.5, 20)`, ts); err != nil {
		t.Fatalf("insert history: %v", err)
	}
	q := url.Values{}
	q.Set("metric", "cpu.usage")
	q.Set("from", itoa(int64(ts-60)))
	q.Set("to", itoa(int64(ts+60)))
	rec = env.request(http.MethodGet, "/api/v1/metrics/history?"+q.Encode(), nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics/history status = %d body=%s", rec.Code, rec.Body.String())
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
		"missing metric": "/api/v1/metrics/history",
		"invalid from":   "/api/v1/metrics/history?metric=cpu.usage&from=abc",
		"invalid to":     "/api/v1/metrics/history?metric=cpu.usage&to=abc",
		"from > to":      "/api/v1/metrics/history?metric=cpu.usage&from=100&to=10",
	} {
		rec := env.request(http.MethodGet, path, nil, adminCookie, "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d body=%s, want 400", name, rec.Code, rec.Body.String())
		}
	}
}
