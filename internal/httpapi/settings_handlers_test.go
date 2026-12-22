package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"osdir/internal/httpapi"
	"osdir/internal/metrics"
)

// settingsResponse 是 GET/PATCH /settings 的响应体。
type settingsResponse struct {
	Settings map[string]string `json:"settings"`
}

// TestSettingsHandlers 验证默认设置、更新、校验与非管理员拒绝。
func TestSettingsHandlers(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()

	rec := env.request(http.MethodGet, "/api/v1/settings", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings status = %d body=%s", rec.Code, rec.Body.String())
	}
	var got settingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Settings["metrics.sample_interval_seconds"] != "2" || got.Settings["metrics.retention_days"] != "7" {
		t.Fatalf("default settings = %v", got.Settings)
	}

	rec = env.request(http.MethodPatch, "/api/v1/settings", map[string]any{
		"settings": map[string]string{"metrics.retention_days": "14"},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Settings["metrics.retention_days"] != "14" {
		t.Fatalf("patched retention = %q, want 14", got.Settings["metrics.retention_days"])
	}
	rec = env.request(http.MethodGet, "/api/v1/settings", nil, adminCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Settings["metrics.retention_days"] != "14" {
		t.Fatalf("readback retention = %q, want 14", got.Settings["metrics.retention_days"])
	}

	for name, body := range map[string]map[string]string{
		"unknown key":  {"unknown.key": "1"},
		"zero":         {"metrics.retention_days": "0"},
		"not integer":  {"metrics.retention_days": "abc"},
		"out of range": {"metrics.sample_interval_seconds": "9"},
	} {
		rec = env.request(http.MethodPatch, "/api/v1/settings", map[string]any{"settings": body}, adminCookie, adminCSRF)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d body=%s, want 400", name, rec.Code, rec.Body.String())
			continue
		}
		if code := errorCode(t, rec); code != "SETTINGS_INVALID" {
			t.Errorf("%s error code = %q, want SETTINGS_INVALID", name, code)
		}
	}

	env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")
	rec = env.request(http.MethodGet, "/api/v1/settings", nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-admin GET settings status = %d, want 403", rec.Code)
	}
	rec = env.request(http.MethodPatch, "/api/v1/settings", map[string]any{
		"settings": map[string]string{"metrics.retention_days": "10"},
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-admin PATCH settings status = %d, want 403", rec.Code)
	}
}

// TestSettingsApplyMetricsRuntime 验证 PATCH 设置后立即更新采集间隔与历史保留期。
func TestSettingsApplyMetricsRuntime(t *testing.T) {
	collector := metrics.NewCollector(metrics.Options{})
	history := metrics.NewHistory(nil, 7*24*time.Hour, nil)
	env := newEnvWithOpts(t, nil, httpapi.WithMetrics(collector, history, nil))
	adminCookie, adminCSRF := env.setupAdmin()
	rec := env.request(http.MethodPatch, "/api/v1/settings", map[string]any{
		"settings": map[string]string{
			"metrics.sample_interval_seconds": "3",
			"metrics.retention_days":          "14",
		},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH settings status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := collector.Interval(); got != 3*time.Second {
		t.Errorf("collector interval = %v, want 3s", got)
	}
	if got := history.Retention(); got != 14*24*time.Hour {
		t.Errorf("history retention = %v, want 14d", got)
	}
}
