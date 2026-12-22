package httpapi

import (
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"osdir/internal/files"
)

// ---------- 通用辅助 ----------

// currentSessionUser 取当前请求的会话用户（requireUser 已保证存在）。
func currentSessionUser(r *http.Request) (int64, string) {
	u, _ := UserFromContext(r.Context())
	return u.UserID, u.Role
}

// parsePositiveID 解析路径或表单中的正整数 id。
func parsePositiveID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, files.ErrInvalid
	}
	return id, nil
}

// parseRootIDQuery 读取并校验查询参数 rootId。
func parseRootIDQuery(r *http.Request) (int64, error) {
	return parsePositiveID(r.URL.Query().Get("rootId"))
}

// parseNonNegativeQuery 解析可选的非负整数查询参数（缺省返回 0）。
func parseNonNegativeQuery(r *http.Request, key string) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, files.ErrInvalid
	}
	return n, nil
}

// writeFileServiceError 把 files 包错误映射为 HTTP 状态码与语义错误码。
func writeFileServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, files.ErrNotFound):
		writeError(w, http.StatusNotFound, "FILES_NOT_FOUND", "file or directory not found")
	case errors.Is(err, files.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "FILES_EXISTS", "target already exists")
	case errors.Is(err, files.ErrPathEscape):
		writeError(w, http.StatusBadRequest, "FILES_PATH_ESCAPE", "path escapes root")
	case errors.Is(err, files.ErrForbidden):
		writeError(w, http.StatusForbidden, "FILES_FORBIDDEN", "access denied")
	case errors.Is(err, files.ErrDirectoryNotEmpty):
		writeError(w, http.StatusConflict, "FILES_NOT_EMPTY", "directory not empty")
	case errors.Is(err, files.ErrInvalid):
		writeError(w, http.StatusBadRequest, "FILES_INVALID", "invalid file operation")
	default:
		log.Printf("files: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
	}
}

// writeRootServiceError 把根管理相关错误映射为 HTTP 响应；userNotFound 为 true 时
// ErrNotFound 映射为 USER_NOT_FOUND（用于用户授权接口）。
func writeRootServiceError(w http.ResponseWriter, err error, userNotFound bool) {
	switch {
	case errors.Is(err, files.ErrInvalid):
		writeError(w, http.StatusBadRequest, "FILE_ROOT_INVALID", "invalid file root configuration")
	case errors.Is(err, files.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "FILE_ROOT_EXISTS", "file root path already exists")
	case errors.Is(err, files.ErrNotFound):
		if userNotFound {
			writeError(w, http.StatusNotFound, "USER_NOT_FOUND", "user not found")
		} else {
			writeError(w, http.StatusNotFound, "FILE_ROOT_NOT_FOUND", "file root not found")
		}
	default:
		log.Printf("file roots: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
	}
}

// joinRelPath 以 POSIX 风格拼接展示用相对路径（用于审计目标）。
func joinRelPath(dir, name string) string {
	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." {
		return name
	}
	return dir + "/" + name
}

// auditFile 记录文件操作审计结果。
func (s *Server) auditFile(r *http.Request, action string, rootID int64, relPath, result string, detail string) {
	target := fmt.Sprintf("root=%d path=%s", rootID, relPath)
	s.auditFromRequest(r, action, target, result, detail)
}

// ---------- 文件根与授权 ----------

// handleListMyFileRoots 返回当前用户可访问的文件根（GET /files/roots）。
func (s *Server) handleListMyFileRoots(w http.ResponseWriter, r *http.Request) {
	userID, role := currentSessionUser(r)
	roots, err := s.files.RootsForUser(r.Context(), userID, role)
	if err != nil {
		log.Printf("list my file roots: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": roots})
}

// handleListFileRoots 返回全部文件根（GET /file-roots，管理员）。
func (s *Server) handleListFileRoots(w http.ResponseWriter, r *http.Request) {
	roots, err := s.files.ListRoots(r.Context())
	if err != nil {
		log.Printf("list file roots: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": roots})
}

// createFileRootRequest 是新增文件根请求体。
type createFileRootRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// handleCreateFileRoot 新增文件根（POST /file-roots，管理员）。
func (s *Server) handleCreateFileRoot(w http.ResponseWriter, r *http.Request) {
	var req createFileRootRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	root, err := s.files.CreateRoot(r.Context(), req.Name, req.Path)
	if err != nil {
		s.auditFromRequest(r, "file_root.create", req.Name+"="+req.Path, "error", err.Error())
		writeRootServiceError(w, err, false)
		return
	}
	s.auditFromRequest(r, "file_root.create", fmt.Sprintf("root=%d %s=%s", root.ID, root.Name, root.Path), "ok", "")
	writeJSON(w, http.StatusCreated, root)
}

// updateFileRootRequest 是修改文件根请求体（字段可选，未提供则保持原值）。
type updateFileRootRequest struct {
	Name *string `json:"name"`
	Path *string `json:"path"`
}

// handleUpdateFileRoot 修改文件根（PATCH /file-roots/{id}，管理员）。
func (s *Server) handleUpdateFileRoot(w http.ResponseWriter, r *http.Request) {
	id, err := parsePositiveID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "FILE_ROOT_INVALID", "invalid root id")
		return
	}
	var req updateFileRootRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Path == nil {
		writeError(w, http.StatusBadRequest, "FILE_ROOT_INVALID", "nothing to update")
		return
	}
	current, err := s.files.GetRoot(r.Context(), id)
	if err != nil {
		writeRootServiceError(w, err, false)
		return
	}
	name, path := current.Name, current.Path
	if req.Name != nil {
		name = *req.Name
	}
	if req.Path != nil {
		path = *req.Path
	}
	root, err := s.files.UpdateRoot(r.Context(), id, name, path)
	if err != nil {
		s.auditFromRequest(r, "file_root.update", fmt.Sprintf("root=%d", id), "error", err.Error())
		writeRootServiceError(w, err, false)
		return
	}
	s.auditFromRequest(r, "file_root.update", fmt.Sprintf("root=%d %s=%s", id, name, path), "ok", "")
	writeJSON(w, http.StatusOK, root)
}

// handleDeleteFileRoot 删除文件根（DELETE /file-roots/{id}，管理员）。
func (s *Server) handleDeleteFileRoot(w http.ResponseWriter, r *http.Request) {
	id, err := parsePositiveID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "FILE_ROOT_INVALID", "invalid root id")
		return
	}
	if err := s.files.DeleteRoot(r.Context(), id); err != nil {
		s.auditFromRequest(r, "file_root.delete", fmt.Sprintf("root=%d", id), "error", err.Error())
		writeRootServiceError(w, err, false)
		return
	}
	s.auditFromRequest(r, "file_root.delete", fmt.Sprintf("root=%d", id), "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// setUserFileRootsRequest 是覆盖设置用户文件根授权的请求体。
type setUserFileRootsRequest struct {
	Roots []files.RootGrant `json:"roots"`
}

// handleSetUserFileRoots 覆盖设置用户可访问的根与权限（PUT /users/{id}/file-roots，管理员）。
func (s *Server) handleSetUserFileRoots(w http.ResponseWriter, r *http.Request) {
	userID, err := parsePositiveID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "FILE_ROOT_INVALID", "invalid user id")
		return
	}
	var req setUserFileRootsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.files.SetUserRoots(r.Context(), userID, req.Roots); err != nil {
		s.auditFromRequest(r, "user.file_roots.update", fmt.Sprintf("user=%d", userID), "error", err.Error())
		writeRootServiceError(w, err, true)
		return
	}
	s.auditFromRequest(r, "user.file_roots.update", fmt.Sprintf("user=%d", userID), "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleGetUserFileRoots 返回指定用户当前的文件根授权（GET /users/{id}/file-roots，管理员）。
func (s *Server) handleGetUserFileRoots(w http.ResponseWriter, r *http.Request) {
	userID, err := parsePositiveID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "FILE_ROOT_INVALID", "invalid user id")
		return
	}
	grants, err := s.files.UserRoots(r.Context(), userID)
	if err != nil {
		writeRootServiceError(w, err, true)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": grants})
}

// ---------- 文件浏览与操作 ----------

// handleFileList 列出目录内容（GET /files/list?rootId=&path=&page=&pageSize=）。
func (s *Server) handleFileList(w http.ResponseWriter, r *http.Request) {
	rootID, err := parseRootIDQuery(r)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	page, err := parseNonNegativeQuery(r, "page")
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	pageSize, err := parseNonNegativeQuery(r, "pageSize")
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	userID, role := currentSessionUser(r)
	result, err := s.files.List(r.Context(), userID, role, rootID, r.URL.Query().Get("path"), page, pageSize)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleFileStat 返回单个路径的元信息（GET /files/stat?rootId=&path=）。
func (s *Server) handleFileStat(w http.ResponseWriter, r *http.Request) {
	rootID, err := parseRootIDQuery(r)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	userID, role := currentSessionUser(r)
	item, err := s.files.Stat(r.Context(), userID, role, rootID, r.URL.Query().Get("path"))
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// fileRootPathRequest 是只包含 rootId 与 path 的请求体（mkdir/delete 等）。
type fileRootPathRequest struct {
	RootID int64  `json:"rootId"`
	Path   string `json:"path"`
}

// handleFileMkdir 新建目录（POST /files/mkdir）。
func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	var req fileRootPathRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RootID <= 0 {
		writeFileServiceError(w, files.ErrInvalid)
		return
	}
	userID, role := currentSessionUser(r)
	if err := s.files.Mkdir(r.Context(), userID, role, req.RootID, req.Path); err != nil {
		s.auditFile(r, "file.mkdir", req.RootID, req.Path, "error", err.Error())
		writeFileServiceError(w, err)
		return
	}
	s.auditFile(r, "file.mkdir", req.RootID, req.Path, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// fileRenameRequest 是重命名请求体。
type fileRenameRequest struct {
	RootID  int64  `json:"rootId"`
	Path    string `json:"path"`
	NewName string `json:"newName"`
}

// handleFileRename 重命名（POST /files/rename）。
func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	var req fileRenameRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RootID <= 0 {
		writeFileServiceError(w, files.ErrInvalid)
		return
	}
	userID, role := currentSessionUser(r)
	target := req.Path + " -> " + req.NewName
	if err := s.files.Rename(r.Context(), userID, role, req.RootID, req.Path, req.NewName); err != nil {
		s.auditFile(r, "file.rename", req.RootID, target, "error", err.Error())
		writeFileServiceError(w, err)
		return
	}
	s.auditFile(r, "file.rename", req.RootID, target, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// fileTransferRequest 是复制/移动请求体（同根内 src 到 dst）。
type fileTransferRequest struct {
	RootID int64  `json:"rootId"`
	Src    string `json:"src"`
	Dst    string `json:"dst"`
}

// handleFileCopy 复制文件或目录（POST /files/copy）。
func (s *Server) handleFileCopy(w http.ResponseWriter, r *http.Request) {
	var req fileTransferRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RootID <= 0 {
		writeFileServiceError(w, files.ErrInvalid)
		return
	}
	userID, role := currentSessionUser(r)
	target := req.Src + " -> " + req.Dst
	if err := s.files.Copy(r.Context(), userID, role, req.RootID, req.Src, req.Dst); err != nil {
		s.auditFile(r, "file.copy", req.RootID, target, "error", err.Error())
		writeFileServiceError(w, err)
		return
	}
	s.auditFile(r, "file.copy", req.RootID, target, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleFileMove 移动文件或目录（POST /files/move）。
func (s *Server) handleFileMove(w http.ResponseWriter, r *http.Request) {
	var req fileTransferRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RootID <= 0 {
		writeFileServiceError(w, files.ErrInvalid)
		return
	}
	userID, role := currentSessionUser(r)
	target := req.Src + " -> " + req.Dst
	if err := s.files.Move(r.Context(), userID, role, req.RootID, req.Src, req.Dst); err != nil {
		s.auditFile(r, "file.move", req.RootID, target, "error", err.Error())
		writeFileServiceError(w, err)
		return
	}
	s.auditFile(r, "file.move", req.RootID, target, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// fileDeleteRequest 是删除请求体。
type fileDeleteRequest struct {
	RootID    int64  `json:"rootId"`
	Path      string `json:"path"`
	Recursive bool   `json:"recursive"`
}

// handleFileDelete 删除文件或目录（POST /files/delete）。
func (s *Server) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	var req fileDeleteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RootID <= 0 {
		writeFileServiceError(w, files.ErrInvalid)
		return
	}
	userID, role := currentSessionUser(r)
	if err := s.files.Delete(r.Context(), userID, role, req.RootID, req.Path, req.Recursive); err != nil {
		s.auditFile(r, "file.delete", req.RootID, req.Path, "error", err.Error())
		writeFileServiceError(w, err)
		return
	}
	s.auditFile(r, "file.delete", req.RootID, req.Path, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleFileUpload 上传文件到目录（POST /files/upload?rootId=&path=，multipart 字段 file）。
func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	rootID, err := parseRootIDQuery(r)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	dirRel := r.URL.Query().Get("path")
	// 限制请求体大小（2 GiB）；使用 MultipartReader 流式读取，避免大文件先落入系统临时目录（设计 6.2）。
	r.Body = http.MaxBytesReader(w, r.Body, files.MaxUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "FILES_INVALID", "invalid multipart form")
		return
	}
	var filePart io.ReadCloser
	var filename string
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			writeError(w, http.StatusBadRequest, "FILES_INVALID", "invalid multipart form")
			return
		}
		if part.FormName() == "file" {
			filePart = part
			filename = part.FileName()
			break
		}
		_ = part.Close()
	}
	if filePart == nil {
		writeError(w, http.StatusBadRequest, "FILES_INVALID", "missing file field")
		return
	}
	defer filePart.Close()
	userID, role := currentSessionUser(r)
	base := filepath.Base(filename)
	target := joinRelPath(dirRel, base)
	if err := s.files.Upload(r.Context(), userID, role, rootID, dirRel, filename, filePart); err != nil {
		s.auditFile(r, "file.upload", rootID, target, "error", err.Error())
		writeFileServiceError(w, err)
		return
	}
	s.auditFile(r, "file.upload", rootID, target, "ok", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleFileDownload 下载文件（GET /files/download?rootId=&path=，支持 Range）。
func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	rootID, err := parseRootIDQuery(r)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	rel := r.URL.Query().Get("path")
	userID, role := currentSessionUser(r)
	abs, _, err := s.files.Resolve(r.Context(), userID, role, rootID, rel, false)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeFileServiceError(w, files.ErrNotFound)
			return
		}
		if errors.Is(err, os.ErrPermission) {
			writeFileServiceError(w, files.ErrForbidden)
			return
		}
		log.Printf("files download open: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		log.Printf("files download stat: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if info.IsDir() {
		writeFileServiceError(w, files.ErrInvalid)
		return
	}
	name := filepath.Base(abs)
	// 使用 mime.FormatMediaType 生成符合 RFC 的 Content-Disposition，中文名会自动带 filename*。
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// handleFileSearch 搜索目录（GET /files/search?rootId=&path=&q=）。
func (s *Server) handleFileSearch(w http.ResponseWriter, r *http.Request) {
	rootID, err := parseRootIDQuery(r)
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	userID, role := currentSessionUser(r)
	result, err := s.files.Search(r.Context(), userID, role, rootID,
		r.URL.Query().Get("path"), r.URL.Query().Get("q"), files.SearchOptions{})
	if err != nil {
		writeFileServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
