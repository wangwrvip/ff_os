package httpapi

import (
	"log"
	"net/http"
	"strconv"
	"strings"
)

// handleResmonSummary 返回一次按需采样的性能数据（GET /api/v1/resmon/summary，登录即可）。
// 响应体直接是 metrics.Detail，没有额外信封。
// 参数：w、r — 标准的响应与请求；调用方已由 requireUser 完成认证。
// 返回：无（结果写入 w）。
// 错误：采样失败时写出 500 与 INTERNAL 错误码；目前只有请求的 ctx 已取消才会走到这里。
// 注意：采样在请求内同步进行，不启动后台协程；采样器内部用互斥锁串行化并发请求。
func (s *Server) handleResmonSummary(w http.ResponseWriter, r *http.Request) {
	detail, err := s.resmon.Sample(r.Context())
	if err != nil {
		log.Printf("resmon summary: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleResmonProcesses 返回一次按需采样的进程列表（GET /api/v1/resmon/processes，仅管理员）。
// 响应体直接是 metrics.ProcessList。只返回可执行文件名，不读取命令行参数。
// 参数：w、r — 标准的响应与请求；调用方已由 requireAdmin 完成认证与管理员校验。
// 返回：无（结果写入 w）。
// 错误：采样失败时写出 500 与 INTERNAL 错误码；目前只有请求的 ctx 已取消才会走到这里。
// 注意：采样器对 1 秒内的重复调用直接返回上次结果，这里不做额外的限流。
func (s *Server) handleResmonProcesses(w http.ResponseWriter, r *http.Request) {
	list, err := s.resmon.Processes(r.Context())
	if err != nil {
		log.Printf("resmon processes: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleResmonHistory 查询资源管理器历史分钟聚合点（GET /api/v1/resmon/history?metric=&from=&to=，登录即可）。
// 参数：metric 必填；from/to 可选（秒级 Unix 时间戳，默认最近 1 小时）；from <= to。
// 返回：{"points":[{ts,label,avg,max},...]}，按 ts 升序。
// 错误：缺少 metric、时间戳非法或 from > to 写出 400 与 RESMON_INVALID；查询失败写出 500。
// 注意：历史表沿用 metrics_history，指标名见 internal/metrics/history.go 的 extractSamples。
func (s *Server) handleResmonHistory(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	metric := strings.TrimSpace(query.Get("metric"))
	if metric == "" {
		writeError(w, http.StatusBadRequest, "RESMON_INVALID", "metric is required")
		return
	}
	now := s.now().Unix()
	from := now - 3600
	to := now
	if raw := query.Get("from"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "RESMON_INVALID", "invalid from timestamp")
			return
		}
		from = v
	}
	if raw := query.Get("to"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "RESMON_INVALID", "invalid to timestamp")
			return
		}
		to = v
	}
	if from > to {
		writeError(w, http.StatusBadRequest, "RESMON_INVALID", "from must be <= to")
		return
	}
	points, err := s.history.Query(r.Context(), metric, from, to)
	if err != nil {
		log.Printf("resmon history: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}
