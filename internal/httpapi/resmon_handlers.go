package httpapi

import (
	"log"
	"net/http"
)

// handleResmonSummary 返回一次按需采样的性能数据（GET /api/v1/resmon/summary，登录即可）。
// 响应体直接是 metrics.Detail，与 /api/v1/metrics/current 一样没有额外信封。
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
