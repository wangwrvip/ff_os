package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// login 用用户名密码登录并返回会话 Cookie 与 CSRF token。
func (e *testEnv) login(username, password string) (*http.Cookie, string) {
	e.t.Helper()
	rec := e.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": username, "password": password,
	}, nil, "")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login %s status = %d body=%s", username, rec.Code, rec.Body.String())
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("decode login: %v", err)
	}
	cookie := findCookie(rec, "osdir_session")
	if cookie == nil {
		e.t.Fatal("login missing session cookie")
	}
	return cookie, resp.CSRFToken
}

// createUserViaAPI 由管理员创建用户并返回用户 ID。
func (e *testEnv) createUserViaAPI(adminCookie *http.Cookie, adminCSRF, username, password, role string) int64 {
	e.t.Helper()
	rec := e.request(http.MethodPost, "/api/v1/users", map[string]string{
		"username": username, "password": password, "role": role,
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("create user %s status = %d body=%s", username, rec.Code, rec.Body.String())
	}
	var resp struct {
		User struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		e.t.Fatalf("decode create user: %v", err)
	}
	return resp.User.ID
}

// errorCode 从错误响应中取出错误码。
func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return env.Error.Code
}

// TestUsersCRUDAndRBAC 验证创建用户、输入校验、普通用户 403、禁用使旧会话失效。
func TestUsersCRUDAndRBAC(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()

	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	if aliceID == 0 {
		t.Fatal("created user id = 0")
	}

	rec := env.request(http.MethodPost, "/api/v1/users", map[string]string{
		"username": "bad name", "password": "password123", "role": "user",
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid username status = %d, want 400", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/v1/users", map[string]string{
		"username": "shortpw", "password": "short", "role": "user",
	}, adminCookie, adminCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("short password status = %d, want 400", rec.Code)
	}

	aliceCookie, _ := env.login("alice", "alicepass1")
	rec = env.request(http.MethodGet, "/api/v1/users", nil, aliceCookie, "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-admin GET /users status = %d, want 403", rec.Code)
	}

	rec = env.request(http.MethodPatch, "/api/v1/users/"+itoa(aliceID), map[string]bool{"disabled": true}, adminCookie, adminCSRF)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable alice status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodGet, "/api/v1/auth/me", nil, aliceCookie, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("disabled user me status = %d, want 401", rec.Code)
	}
}

// TestLastAdminProtection 验证最后一个启用中的管理员不能被降级、禁用或删除。
func TestLastAdminProtection(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()
	rec := env.request(http.MethodGet, "/api/v1/users", nil, adminCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /users status = %d", rec.Code)
	}
	var list struct {
		Users []struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Users) != 1 || list.Users[0].Username != "admin" {
		t.Fatalf("unexpected users: %+v", list.Users)
	}
	adminID := itoa(list.Users[0].ID)
	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"demote", http.MethodPatch, "/api/v1/users/" + adminID, map[string]string{"role": "user"}},
		{"disable", http.MethodPatch, "/api/v1/users/" + adminID, map[string]bool{"disabled": true}},
		{"delete", http.MethodDelete, "/api/v1/users/" + adminID, nil},
	} {
		rec := env.request(tc.method, tc.path, tc.body, adminCookie, adminCSRF)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s status = %d body=%s, want 409", tc.name, rec.Code, rec.Body.String())
			continue
		}
		if code := errorCode(t, rec); code != "USER_LAST_ADMIN" {
			t.Errorf("%s error code = %q, want USER_LAST_ADMIN", tc.name, code)
		}
	}
}

// TestPasswordFlows 验证管理员重置密码、普通用户越权修改与自改密码。
func TestPasswordFlows(t *testing.T) {
	env := newEnv(t, nil)
	adminCookie, adminCSRF := env.setupAdmin()
	aliceID := env.createUserViaAPI(adminCookie, adminCSRF, "alice", "alicepass1", "user")
	bobID := env.createUserViaAPI(adminCookie, adminCSRF, "bob", "bobpass12", "user")

	rec := env.request(http.MethodPost, "/api/v1/users/"+itoa(aliceID)+"/password",
		map[string]string{"newPassword": "newpassword1"}, adminCookie, adminCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("admin reset password status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "alice", "password": "alicepass1",
	}, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("old password login status = %d, want 401", rec.Code)
	}
	aliceCookie, aliceCSRF := env.login("alice", "newpassword1")

	rec = env.request(http.MethodPost, "/api/v1/users/"+itoa(bobID)+"/password",
		map[string]string{"newPassword": "bobnewpass1"}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusForbidden {
		t.Errorf("user changing other's password status = %d, want 403", rec.Code)
	}

	rec = env.request(http.MethodPost, "/api/v1/users/"+itoa(aliceID)+"/password",
		map[string]string{"newPassword": "newpassword2"}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("self change without currentPassword status = %d, want 400", rec.Code)
	}
	rec = env.request(http.MethodPost, "/api/v1/users/"+itoa(aliceID)+"/password",
		map[string]string{"currentPassword": "newpassword1", "newPassword": "newpassword2"}, aliceCookie, aliceCSRF)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("self change password status = %d body=%s", rec.Code, rec.Body.String())
	}
	env.login("alice", "newpassword2")
}

// itoa 将 int64 转为十进制字符串（测试辅助）。
func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
