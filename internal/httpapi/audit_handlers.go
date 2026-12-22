package httpapi

import (
	"database/sql"
	"net/http"
	"strconv"
)

// auditLog 是审计查询返回的单条记录。
type auditLog struct {
	ID       int64  `json:"id"`
	Ts       int64  `json:"ts"`
	UserID   *int64 `json:"userId"`
	Username string `json:"username"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Result   string `json:"result"`
	Detail   string `json:"detail"`
}

// handleAuditLogs 查询审计日志（admin）。
func (s *Server) handleAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid limit")
			return
		}
		if n > 500 {
			n = 500
		}
		limit = n
	}
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, ts, user_id, username, action, target, result, detail
		 FROM audit_logs ORDER BY ts DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	defer rows.Close()
	logs := make([]auditLog, 0)
	for rows.Next() {
		var entry auditLog
		var uid sql.NullInt64
		if err := rows.Scan(&entry.ID, &entry.Ts, &uid, &entry.Username, &entry.Action, &entry.Target, &entry.Result, &entry.Detail); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
		if uid.Valid {
			v := uid.Int64
			entry.UserID = &v
		}
		logs = append(logs, entry)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}
