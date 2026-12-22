package httpapi

import (
	"log"
	"net/http"
	"strconv"
	"strings"
)

// handleMetricsCurrent 返回一次现场采样的主机状态快照（GET /metrics/current）。
func (s *Server) handleMetricsCurrent(w http.ResponseWriter, r *http.Request) {
	snap, err := s.collector.Snapshot(r.Context())
	if err != nil {
		log.Printf("metrics current: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// handleMetricsHistory 查询历史分钟聚合点（GET /metrics/history?metric=&from=&to=）。
func (s *Server) handleMetricsHistory(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	metric := strings.TrimSpace(query.Get("metric"))
	if metric == "" {
		writeError(w, http.StatusBadRequest, "METRICS_INVALID", "metric is required")
		return
	}
	now := s.now().Unix()
	from := now - 3600
	to := now
	if raw := query.Get("from"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "METRICS_INVALID", "invalid from timestamp")
			return
		}
		from = v
	}
	if raw := query.Get("to"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "METRICS_INVALID", "invalid to timestamp")
			return
		}
		to = v
	}
	if from > to {
		writeError(w, http.StatusBadRequest, "METRICS_INVALID", "from must be <= to")
		return
	}
	points, err := s.history.Query(r.Context(), metric, from, to)
	if err != nil {
		log.Printf("metrics history: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}
