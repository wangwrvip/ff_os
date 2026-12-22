package httpapi

import (
	"encoding/json"
	"net/http"
)

// errorEnvelope 是统一错误响应信封。
type errorEnvelope struct {
	Error errorBody `json:"error"`
}

// errorBody 是错误详情。
type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// writeJSON 写出 JSON 响应（带状态码）。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// writeError 写出统一错误信封。
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: message}})
}

// decodeJSON 解析请求 JSON 体（限制 1 MiB）；失败时直接写出 400 并返回 false。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return false
	}
	return true
}
