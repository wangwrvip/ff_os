package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"ffos/internal/dockerdaemon"
)

// maxDockerSettingsBodyBytes 是 PATCH /docker/settings 的请求体上限（1 MiB）。
const maxDockerSettingsBodyBytes = 1 << 20

// dockerSettingsResponse 是 Docker 设置 GET/PATCH 的统一成功响应体。
type dockerSettingsResponse struct {
	// Settings 是 daemon.json 白名单配置的归一化结果（registryMirrors 始终为数组）。
	Settings dockerdaemon.Settings `json:"settings"`
	// Status 是 docker 服务当前运行状态。
	Status dockerdaemon.Status `json:"status"`
}

// handleGetDockerSettings 返回当前 Docker daemon 白名单配置与服务状态（管理员）。
func (s *Server) handleGetDockerSettings(w http.ResponseWriter, r *http.Request) {
	settings, status, err := s.dockerDaemon.Get(r.Context())
	if err != nil {
		// 读取或解析 daemon.json 失败映射为专用错误码，便于前端区分“配置不可读”。
		if errors.Is(err, dockerdaemon.ErrReadFailed) {
			writeError(w, http.StatusInternalServerError, "DOCKER_SETTINGS_READ_FAILED", "failed to read docker settings")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, dockerSettingsResponse{Settings: settings, Status: status})
}

// handlePatchDockerSettings 部分更新 Docker daemon 白名单配置（管理员 + CSRF）。
// 成功时返回最新配置与状态；参数非法、读写或重启失败按错误哨兵映射为对应错误码。
func (s *Server) handlePatchDockerSettings(w http.ResponseWriter, r *http.Request) {
	patch, ok := decodeDockerSettingsPatch(w, r)
	if !ok {
		return
	}
	settings, status, changed, err := s.dockerDaemon.Patch(r.Context(), patch)
	if err != nil {
		// 审计 detail 只含键名，避免代理 URL 中的凭据写入审计日志。
		detail := changedKeys(patch)
		switch {
		case errors.Is(err, dockerdaemon.ErrInvalid):
			writeError(w, http.StatusBadRequest, "DOCKER_SETTINGS_INVALID", "invalid docker settings")
		case errors.Is(err, dockerdaemon.ErrReadFailed):
			writeError(w, http.StatusInternalServerError, "DOCKER_SETTINGS_READ_FAILED", "failed to read docker settings")
		case errors.Is(err, dockerdaemon.ErrApplyFailed):
			// 写入或备份失败时记录失败审计，便于追踪未生效的修改尝试。
			s.auditFromRequest(r, "docker.settings.update", "docker", "fail", detail)
			writeError(w, http.StatusInternalServerError, "DOCKER_SETTINGS_APPLY_FAILED", "failed to apply docker settings")
		case errors.Is(err, dockerdaemon.ErrRestartFailed):
			// 重启失败时 Store 已尽力回滚文件；此处记录失败审计并返回重启错误码。
			s.auditFromRequest(r, "docker.settings.update", "docker", "fail", detail)
			writeError(w, http.StatusInternalServerError, "DOCKER_RESTART_FAILED", "failed to restart docker")
		default:
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		}
		return
	}
	// 语义无变化时不写文件、不重启、不记录修改审计；有变化才记录 ok 审计。
	if changed {
		s.auditFromRequest(r, "docker.settings.update", "docker", "ok", changedKeys(patch))
	}
	writeJSON(w, http.StatusOK, dockerSettingsResponse{Settings: settings, Status: status})
}

// decodeDockerSettingsPatch 严格解码 PATCH 请求体到 dockerdaemon.Patch。
// 请求体上限 1 MiB、拒绝未知字段、拒绝 null/空体/尾随内容；任何解码失败都写出
// 400 DOCKER_SETTINGS_INVALID 并返回 false，避免未校验字段进入后续校验与写文件流程。
func decodeDockerSettingsPatch(w http.ResponseWriter, r *http.Request) (dockerdaemon.Patch, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDockerSettingsBodyBytes)
	dec := json.NewDecoder(r.Body)
	// DisallowUnknownFields 同时作用于 Patch 及其嵌套的 Proxies 结构。
	dec.DisallowUnknownFields()
	// 用指针接收以便区分 JSON null（指针为 nil）与空对象 {}（非 nil 零值补丁）。
	var patch *dockerdaemon.Patch
	if err := dec.Decode(&patch); err != nil || patch == nil {
		writeError(w, http.StatusBadRequest, "DOCKER_SETTINGS_INVALID", "invalid docker settings request")
		return dockerdaemon.Patch{}, false
	}
	// 只允许单个 JSON 对象；尾随非空白内容或第二个 JSON 值都视为非法请求。
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "DOCKER_SETTINGS_INVALID", "invalid docker settings request")
		return dockerdaemon.Patch{}, false
	}
	return *patch, true
}

// changedKeys 返回补丁中显式出现的键名列表（逗号分隔、顺序固定）。
// 仅用于审计 detail，不包含任何字段值，因此不会泄露代理 URL 凭据或镜像源地址。
func changedKeys(p dockerdaemon.Patch) string {
	keys := make([]string, 0, 4)
	if p.RegistryMirrors != nil {
		keys = append(keys, "registryMirrors")
	}
	if p.Proxies != nil {
		keys = append(keys, "proxies")
	}
	if p.DataRoot != nil {
		keys = append(keys, "dataRoot")
	}
	if p.LiveRestore != nil {
		keys = append(keys, "liveRestore")
	}
	return strings.Join(keys, ",")
}
