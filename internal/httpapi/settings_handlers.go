package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// settingsDefaults 是白名单设置项的默认值。
var settingsDefaults = map[string]string{
	"metrics.sample_interval_seconds": "2",
	"metrics.retention_days":          "7",
}

// settingsRules 是白名单设置项的取值范围。
var settingsRules = map[string]struct{ min, max int }{
	"metrics.sample_interval_seconds": {1, 5},
	"metrics.retention_days":          {1, 90},
}

// loadSettings 读取全部设置（默认值 + 数据库覆盖值）。
func (s *Server) loadSettings(r *http.Request) (map[string]string, error) {
	out := make(map[string]string, len(settingsDefaults))
	for k, v := range settingsDefaults {
		out[k] = v
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if _, ok := settingsDefaults[k]; ok {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// handleGetSettings 返回设置项（admin）。
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadSettings(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// settingsPatch 是 PATCH /settings 的请求体。
type settingsPatch struct {
	Settings map[string]string `json:"settings"`
}

// handleUpdateSettings 更新白名单设置项（admin）。
func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsPatch
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Settings) == 0 {
		writeError(w, http.StatusBadRequest, "SETTINGS_INVALID", "settings must provide at least one key")
		return
	}
	for k, v := range req.Settings {
		rule, ok := settingsRules[k]
		if !ok {
			writeError(w, http.StatusBadRequest, "SETTINGS_INVALID", fmt.Sprintf("unknown setting %q", k))
			return
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "SETTINGS_INVALID", fmt.Sprintf("setting %q must be an integer", k))
			return
		}
		if n < rule.min || n > rule.max {
			writeError(w, http.StatusBadRequest, "SETTINGS_INVALID",
				fmt.Sprintf("setting %q must be between %d and %d", k, rule.min, rule.max))
			return
		}
	}
	for k, v := range req.Settings {
		if _, err := s.db.ExecContext(r.Context(),
			`INSERT INTO settings (key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
	}
	actor, _ := UserFromContext(r.Context())
	_ = s.audit.Log(r.Context(), auditEntry(&actor.UserID, actor.Username, "settings.update", "settings", "ok", ""))
	settings, err := s.loadSettings(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	s.applyMetricsSettings(settings)
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// applyMetricsSettings 把设置项即时应用到采集器与历史聚合器（设计 5.1 立即生效）。
func (s *Server) applyMetricsSettings(settings map[string]string) {
	if s.collector != nil {
		if n, err := strconv.Atoi(settings["metrics.sample_interval_seconds"]); err == nil && n > 0 {
			s.collector.SetInterval(time.Duration(n) * time.Second)
		}
	}
	if s.history != nil {
		if n, err := strconv.Atoi(settings["metrics.retention_days"]); err == nil && n > 0 {
			s.history.SetRetention(time.Duration(n) * 24 * time.Hour)
		}
	}
}
