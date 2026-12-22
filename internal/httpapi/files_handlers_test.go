package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rawRequest 发送带自定义头的请求（用于 Range 等无法通过 JSON helper 设置的场景）。
func (e *testEnv) rawRequest(method, path string, cookie *http.Cookie, csrf string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// uploadFile 构造 multipart 上传请求并返回响应记录器。
func (e *testEnv) uploadFile(cookie *http.Cookie, csrf string, rootID int64, dir, filename, content string) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		e.t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		e.t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		e.t.Fatalf("close multipart: %v", err)
	}
	path := fmt.Sprintf("/api/v1/files/upload?rootId=%d&path=%s", rootID, url.QueryEscape(dir))
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// TestFixedFileRootAndUserAuth 验证文件根固定为 <data_root>/files、任意路径根管理接口已移除，
// 普通用户默认无文件权限，以及管理员对固定根的 rw/ro 授权、撤销与审计。
func TestFixedFileRootAndUserAuth(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()
	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")
	fixedDir := filepath.Join(env.dir, "files")

	// 管理员读取固定根：唯一、路径为 <data_root>/files、实际目录已创建。
	rec := env.request(http.MethodGet, "/api/v1/files/roots", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /files/roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	var rootsResp struct {
		Roots []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Path   string `json:"path"`
			Access string `json:"access"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rootsResp); err != nil {
		t.Fatalf("decode roots: %v", err)
	}
	if len(rootsResp.Roots) != 1 || rootsResp.Roots[0].Path != fixedDir || rootsResp.Roots[0].Access != "rw" {
		t.Fatalf("admin roots = %+v, want single fixed %q rw", rootsResp.Roots, fixedDir)
	}
	rootID := rootsResp.Roots[0].ID
	if info, err := os.Stat(fixedDir); err != nil || !info.IsDir() {
		t.Fatalf("fixed dir stat = %+v err=%v", info, err)
	}
	// 管理员只读查询 /file-roots 也返回唯一固定根。
	rec = env.request(http.MethodGet, "/api/v1/file-roots", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /file-roots status = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rootsResp); err != nil || len(rootsResp.Roots) != 1 || rootsResp.Roots[0].ID != rootID {
		t.Fatalf("GET /file-roots = %+v err=%v", rootsResp.Roots, err)
	}

	// 任意路径根的增改删接口不再提供（POST 405 / PATCH、DELETE 404 或 405）。
	otherDir := t.TempDir()
	rec = env.request(http.MethodPost, "/api/v1/file-roots", map[string]string{
		"name": "docs", "path": otherDir,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /file-roots status = %d body=%s, want 405", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPatch, "/api/v1/file-roots/"+itoa(rootID), map[string]string{"path": otherDir}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PATCH /file-roots/{id} status = %d body=%s, want 404/405", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodDelete, "/api/v1/file-roots/"+itoa(rootID), nil, adminCookie, adminCSRF)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE /file-roots/{id} status = %d body=%s, want 404/405", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPost, "/api/v1/file-roots", map[string]string{
		"name": "docs", "path": otherDir,
	}, adminCookie, "")
	if rec.Code >= 200 && rec.Code < 300 {
		t.Errorf("POST /file-roots without CSRF must not succeed: %d", rec.Code)
	}

	// 普通用户默认无文件权限：/files/roots 为空，列表请求 403。
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice GET /files/roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rootsResp)
	if len(rootsResp.Roots) != 0 {
		t.Errorf("alice roots before grant = %+v", rootsResp.Roots)
	}
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/list?rootId=%d&path=", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "FILES_FORBIDDEN" {
		t.Errorf("alice list before grant status = %d body=%s", rec.Code, rec.Body.String())
	}
	// 普通用户禁止访问管理员文件根列表。
	rec = env.request(http.MethodGet, "/api/v1/file-roots", nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("alice GET /file-roots status = %d, want 403", rec.Code)
	}

	// 授权校验：非法 access、非固定根 id 被拒。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": rootID, "access": "admin"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid access status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": 9999, "access": "rw"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown rootId status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
	// 缺少 CSRF 的授权写请求被拒绝。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": rootID, "access": "rw"}},
	}, adminCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "CSRF_INVALID" {
		t.Errorf("grant missing CSRF status = %d body=%s", rec.Code, rec.Body.String())
	}

	// 授权 rw：普通用户可见固定根并能执行文件操作。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": rootID, "access": "rw"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("grant rw status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, aliceCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &rootsResp)
	if len(rootsResp.Roots) != 1 || rootsResp.Roots[0].ID != rootID || rootsResp.Roots[0].Path != fixedDir || rootsResp.Roots[0].Access != "rw" {
		t.Fatalf("alice roots after grant = %+v", rootsResp.Roots)
	}
	// 管理员查询用户当前授权。
	rec = env.request(http.MethodGet, "/api/v1/users/"+itoa(aliceID)+"/file-roots", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET user file-roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	var userGrants struct {
		Roots []struct {
			RootID int64  `json:"rootId"`
			Access string `json:"access"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &userGrants); err != nil {
		t.Fatalf("decode user grants: %v", err)
	}
	if len(userGrants.Roots) != 1 || userGrants.Roots[0].RootID != rootID || userGrants.Roots[0].Access != "rw" {
		t.Errorf("GET user file-roots = %+v", userGrants.Roots)
	}
	rec = env.request(http.MethodPost, "/api/v1/files/mkdir", map[string]any{
		"rootId": rootID, "path": "newdir",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("rw mkdir status = %d body=%s", rec.Code, rec.Body.String())
	}

	// 改为只读后写操作 403，读取仍可用。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": rootID, "access": "ro"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT ro status = %d", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/v1/files/mkdir", map[string]any{
		"rootId": rootID, "path": "rodir",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "FILES_FORBIDDEN" {
		t.Errorf("ro mkdir status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/list?rootId=%d&path=", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Errorf("ro list status = %d body=%s", rec.Code, rec.Body.String())
	}

	// 撤销授权（空列表）后不可见且不可访问。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, aliceCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &rootsResp)
	if len(rootsResp.Roots) != 0 {
		t.Errorf("alice roots after revoke = %+v", rootsResp.Roots)
	}

	// 用户授权变更写审计日志；任意路径根管理动作不再产生。
	rec = env.request(http.MethodGet, "/api/v1/audit/logs?limit=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit logs status = %d", rec.Code)
	}
	auditBody := rec.Body.String()
	if !strings.Contains(auditBody, "user.file_roots.update") {
		t.Error("audit logs missing user.file_roots.update")
	}
	for _, action := range []string{"file_root.create", "file_root.update", "file_root.delete"} {
		if strings.Contains(auditBody, action) {
			t.Errorf("audit logs unexpectedly contains removed action %q", action)
		}
	}
}

// TestFileOperationsHTTP 验证文件接口全链路：建目录、上传、列表、下载（含 Range/中文名）、
// 搜索、重命名、复制、移动、删除、路径逃逸、权限与审计。
func TestFileOperationsHTTP(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()
	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")
	fixedDir := filepath.Join(env.dir, "files")

	rec := env.request(http.MethodGet, "/api/v1/files/roots", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /files/roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Roots []struct {
			ID   int64  `json:"id"`
			Path string `json:"path"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || len(created.Roots) != 1 || created.Roots[0].Path != fixedDir {
		t.Fatalf("fixed roots = %+v err=%v, want %q", created.Roots, err, fixedDir)
	}
	rootID := created.Roots[0].ID

	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": rootID, "access": "rw"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("grant rw status = %d", rec.Code)
	}

	// mkdir。
	rec = env.request(http.MethodPost, "/api/v1/files/mkdir", map[string]any{
		"rootId": rootID, "path": "docs",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("mkdir status = %d body=%s", rec.Code, rec.Body.String())
	}
	// 缺少 CSRF 的写接口被拒绝。
	rec = env.request(http.MethodPost, "/api/v1/files/mkdir", map[string]any{
		"rootId": rootID, "path": "x",
	}, aliceCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "CSRF_INVALID" {
		t.Errorf("mkdir missing csrf status = %d", rec.Code)
	}
	// 列表。
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/list?rootId=%d&path=", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list root status = %d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Items []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"items"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || len(listResp.Items) != 1 ||
		listResp.Items[0].Name != "docs" || listResp.Items[0].Type != "dir" {
		t.Fatalf("list root = %+v err=%v", listResp, err)
	}
	// 路径逃逸。
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/list?rootId=%d&path=%s", rootID, url.QueryEscape("../../etc")), nil, aliceCookie, "")
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "FILES_PATH_ESCAPE" {
		t.Errorf("path escape status = %d body=%s", rec.Code, rec.Body.String())
	}

	// 上传。
	rec = env.uploadFile(aliceCookie, aliceCSRF, rootID, "docs", "hello.txt", "hello world")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.uploadFile(aliceCookie, aliceCSRF, rootID, "docs", "中文.txt", "abcdef")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload chinese status = %d body=%s", rec.Code, rec.Body.String())
	}
	// 列表子目录与 stat。
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/list?rootId=%d&path=docs", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list docs status = %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 2 {
		t.Fatalf("list docs items = %+v", listResp.Items)
	}
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/stat?rootId=%d&path=docs/hello.txt", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stat status = %d body=%s", rec.Code, rec.Body.String())
	}
	var statItem struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Size int64  `json:"size"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &statItem)
	if statItem.Name != "hello.txt" || statItem.Type != "file" || statItem.Size != 11 {
		t.Errorf("stat item = %+v", statItem)
	}

	// 下载：完整内容、Range 206、越界 416、中文文件名 filename*。
	rec = env.rawRequest(http.MethodGet, fmt.Sprintf("/api/v1/files/download?rootId=%d&path=docs/hello.txt", rootID), aliceCookie, "", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello world" {
		t.Errorf("download status = %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Disposition") == "" {
		t.Error("download missing Content-Disposition")
	}
	rec = env.rawRequest(http.MethodGet, fmt.Sprintf("/api/v1/files/download?rootId=%d&path=%s", rootID, url.QueryEscape("docs/中文.txt")), aliceCookie, "", map[string]string{"Range": "bytes=0-3"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "abcd" {
		t.Errorf("range download status = %d body=%q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "filename*=") {
		t.Errorf("content-disposition = %q, want filename*=", rec.Header().Get("Content-Disposition"))
	}
	rec = env.rawRequest(http.MethodGet, fmt.Sprintf("/api/v1/files/download?rootId=%d&path=docs/hello.txt", rootID), aliceCookie, "", map[string]string{"Range": "bytes=100-200"})
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("range out-of-bounds status = %d, want 416", rec.Code)
	}

	// 搜索。
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/search?rootId=%d&path=&q=hello", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search status = %d body=%s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
		Truncated bool `json:"truncated"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &searchResp)
	if len(searchResp.Items) != 1 || searchResp.Items[0].Name != "hello.txt" || searchResp.Truncated {
		t.Errorf("search resp = %+v", searchResp)
	}

	// rename / copy / move。
	rec = env.request(http.MethodPost, "/api/v1/files/rename", map[string]any{
		"rootId": rootID, "path": "docs/hello.txt", "newName": "hi.txt",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("rename status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPost, "/api/v1/files/copy", map[string]any{
		"rootId": rootID, "src": "docs/hi.txt", "dst": "docs/copy.txt",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("copy status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPost, "/api/v1/files/move", map[string]any{
		"rootId": rootID, "src": "docs/copy.txt", "dst": "moved.txt",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("move status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/stat?rootId=%d&path=moved.txt", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Errorf("stat moved status = %d", rec.Code)
	}

	// delete：非空目录拒绝；删除根拒绝；递归删除成功；缺失返回 404。
	rec = env.request(http.MethodPost, "/api/v1/files/delete", map[string]any{
		"rootId": rootID, "path": "docs", "recursive": false,
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusConflict || errorCode(t, rec) != "FILES_NOT_EMPTY" {
		t.Errorf("delete non-empty status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPost, "/api/v1/files/delete", map[string]any{
		"rootId": rootID, "path": "", "recursive": true,
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "FILES_INVALID" {
		t.Errorf("delete root status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPost, "/api/v1/files/delete", map[string]any{
		"rootId": rootID, "path": "docs", "recursive": true,
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete recursive status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/stat?rootId=%d&path=docs", rootID), nil, aliceCookie, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("stat deleted status = %d, want 404", rec.Code)
	}

	// 审计日志包含 file.mkdir 与 file.upload。
	rec = env.request(http.MethodGet, "/api/v1/audit/logs?limit=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit logs status = %d", rec.Code)
	}
	auditBody := rec.Body.String()
	for _, action := range []string{"file.mkdir", "file.upload", "file.rename", "file.copy", "file.move", "file.delete"} {
		if !strings.Contains(auditBody, action) {
			t.Errorf("audit logs missing action %q", action)
		}
	}

	// 未授权用户：/files/roots 空，list 403。
	bobID := env.createUserViaAPI(adminCookie, adminCSRF, "bob", "bobpass123", "user")
	_ = bobID
	bobCookie, _ := env.login("bob", "bobpass123")
	rec = env.request(http.MethodGet, fmt.Sprintf("/api/v1/files/list?rootId=%d&path=", rootID), nil, bobCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "FILES_FORBIDDEN" {
		t.Errorf("bob list status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, bobCookie, "")
	var bobRoots struct {
		Roots []any `json:"roots"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &bobRoots)
	if len(bobRoots.Roots) != 0 {
		t.Errorf("bob roots = %+v", bobRoots.Roots)
	}
}
