package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// TestFileRootsManagementAndAuth 验证文件根管理与用户授权接口的权限、校验与级联。
func TestFileRootsManagementAndAuth(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()
	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	aliceCookie, aliceCSRF := env.login("alice", "alicepass1")
	rootDir := t.TempDir()

	// 创建根。
	rec := env.request(http.MethodPost, "/api/v1/file-roots", map[string]string{
		"name": "docs", "path": rootDir,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /file-roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Path   string `json:"path"`
		Access string `json:"access"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created root: %v", err)
	}
	if created.ID == 0 || created.Name != "docs" || created.Path != rootDir || created.Access != "rw" {
		t.Fatalf("created root = %+v", created)
	}

	// 输入校验：相对路径、不存在目录、重复路径。
	for name, body := range map[string]map[string]string{
		"relative": {"name": "x", "path": "relative/path"},
		"missing":  {"name": "x", "path": rootDir + "/missing"},
		"empty":    {"name": "", "path": rootDir},
	} {
		rec = env.request(http.MethodPost, "/api/v1/file-roots", body, adminCookie, adminCSRF)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d body=%s, want 400", name, rec.Code, rec.Body.String())
		}
	}
	rec = env.request(http.MethodPost, "/api/v1/file-roots", map[string]string{
		"name": "dup", "path": rootDir,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate root status = %d body=%s, want 409", rec.Code, rec.Body.String())
	}

	// 管理员列表与更新。
	rec = env.request(http.MethodGet, "/api/v1/file-roots", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /file-roots status = %d", rec.Code)
	}
	var listed struct {
		Roots []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Access string `json:"access"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Roots) != 1 || listed.Roots[0].ID != created.ID {
		t.Fatalf("listed roots = %+v err=%v", listed, err)
	}
	rec = env.request(http.MethodPatch, "/api/v1/file-roots/"+itoa(created.ID), map[string]string{"name": "documents"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH root status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPatch, "/api/v1/file-roots/9999", map[string]string{"name": "x"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNotFound {
		t.Errorf("PATCH missing root status = %d, want 404", rec.Code)
	}

	// 普通用户禁止根管理；未授权时 /files/roots 为空。
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/file-roots", nil},
		{http.MethodPost, "/api/v1/file-roots", map[string]string{"name": "x", "path": rootDir}},
	} {
		rec = env.request(tc.method, tc.path, tc.body, aliceCookie, aliceCSRF)
		if rec.Code != http.StatusForbidden {
			t.Errorf("user %s %s status = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, aliceCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice GET /files/roots status = %d", rec.Code)
	}
	var rootsResp struct {
		Roots []struct {
			ID     int64  `json:"id"`
			Access string `json:"access"`
		} `json:"roots"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rootsResp)
	if len(rootsResp.Roots) != 0 {
		t.Errorf("alice roots before grant = %+v", rootsResp.Roots)
	}

	// 管理员给 alice 授权 rw；非法 access/rootId 被拒。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": created.ID, "access": "rw"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT user file-roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": created.ID, "access": "admin"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid access status = %d, want 400", rec.Code)
	}
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": 9999, "access": "rw"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown rootId status = %d, want 400", rec.Code)
	}
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, aliceCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &rootsResp)
	if len(rootsResp.Roots) != 1 || rootsResp.Roots[0].ID != created.ID || rootsResp.Roots[0].Access != "rw" {
		t.Fatalf("alice roots after grant = %+v", rootsResp.Roots)
	}
	// 管理员查询用户当前授权（GET /users/{id}/file-roots）。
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
	if len(userGrants.Roots) != 1 || userGrants.Roots[0].RootID != created.ID || userGrants.Roots[0].Access != "rw" {
		t.Errorf("GET user file-roots = %+v", userGrants.Roots)
	}
	// 改为只读后写操作 403。
	rec = env.request(http.MethodPut, "/api/v1/users/"+itoa(aliceID)+"/file-roots", map[string]any{
		"roots": []map[string]any{{"rootId": created.ID, "access": "ro"}},
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT ro status = %d", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/v1/files/mkdir", map[string]any{
		"rootId": created.ID, "path": "newdir",
	}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "FILES_FORBIDDEN" {
		t.Errorf("ro mkdir status = %d body=%s", rec.Code, rec.Body.String())
	}

	// 写接口缺少 CSRF 被拒。
	rec = env.request(http.MethodPost, "/api/v1/file-roots", map[string]string{
		"name": "x", "path": rootDir,
	}, adminCookie, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "CSRF_INVALID" {
		t.Errorf("missing CSRF status = %d body=%s", rec.Code, rec.Body.String())
	}

	// 删除根级联用户授权。
	rec = env.request(http.MethodDelete, "/api/v1/file-roots/"+itoa(created.ID), nil, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE root status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/files/roots", nil, aliceCookie, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &rootsResp)
	if len(rootsResp.Roots) != 0 {
		t.Errorf("alice roots after root delete = %+v", rootsResp.Roots)
	}
	rec = env.request(http.MethodDelete, "/api/v1/file-roots/"+itoa(created.ID), nil, adminCookie, adminCSRF)
	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE missing root status = %d, want 404", rec.Code)
	}

	// 权限变更（文件根增改删与用户授权）必须写审计日志。
	rec = env.request(http.MethodGet, "/api/v1/audit/logs?limit=100", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit logs status = %d", rec.Code)
	}
	auditBody := rec.Body.String()
	for _, action := range []string{"file_root.create", "file_root.update", "file_root.delete", "user.file_roots.update"} {
		if !strings.Contains(auditBody, action) {
			t.Errorf("audit logs missing permission action %q", action)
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
	rootDir := t.TempDir()

	rec := env.request(http.MethodPost, "/api/v1/file-roots", map[string]string{
		"name": "docs", "path": rootDir,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create root status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	rootID := created.ID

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
