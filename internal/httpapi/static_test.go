package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestSPAStaticFallback 验证嵌入前端的静态资源与 SPA 回退，且不吞掉 API 路由。
func TestSPAStaticFallback(t *testing.T) {
	env := newEnv(t, nil)

	for _, path := range []string{"/desktop", "/login"} {
		rec := env.request(http.MethodGet, path, nil, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", path, ct)
		}
		if !strings.Contains(rec.Body.String(), `<div id="app">`) {
			t.Errorf("GET %s body missing #app: %s", path, rec.Body.String())
		}
	}

	rec := env.request(http.MethodGet, "/api/v1/setup/status", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET setup/status status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"needsSetup"`) {
		t.Errorf("API route was swallowed by static fallback: %s", rec.Body.String())
	}

	rec = env.request(http.MethodGet, "/api/v1/does-not-exist", nil, nil, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown API status = %d, want 404", rec.Code)
	}
}
