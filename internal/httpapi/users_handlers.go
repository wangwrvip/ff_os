package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"osdir/internal/auth"
)

// userDetail 是用户管理接口返回的用户完整视图。
type userDetail struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	Disabled  bool   `json:"disabled"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// userRow 便于扫描用户查询结果。
type userRow struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
	CreatedAt    int64
	UpdatedAt    int64
}

// scanUserRow 从 query row 扫描 userRow。
func scanUserRow(row interface{ Scan(dest ...any) error }) (userRow, error) {
	var u userRow
	var disabled int
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &disabled, &u.CreatedAt, &u.UpdatedAt)
	u.Disabled = disabled != 0
	return u, err
}

// fetchUserByID 查询单个用户；不存在返回 sql.ErrNoRows。
func (s *Server) fetchUserByID(r *http.Request, id int64) (userRow, error) {
	return scanUserRow(s.db.QueryRowContext(r.Context(),
		`SELECT id, username, password_hash, role, disabled, created_at, updated_at FROM users WHERE id = ?`, id))
}

// handleListUsers 返回全部用户（admin）。
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, username, password_hash, role, disabled, created_at, updated_at FROM users ORDER BY id`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	defer rows.Close()
	users := make([]userDetail, 0)
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
		users = append(users, userDetail{
			ID: u.ID, Username: u.Username, Role: u.Role, Disabled: u.Disabled,
			CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

// createUserRequest 是创建用户请求体。
type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

// handleCreateUser 创建新用户（admin）。
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !usernamePattern.MatchString(req.Username) || len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid username or password")
		return
	}
	role := req.Role
	if role == "" {
		role = auth.RoleUser
	}
	if role != auth.RoleAdmin && role != auth.RoleUser {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid role")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	now := s.now().Unix()
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO users (username, password_hash, role, disabled, created_at, updated_at) VALUES (?, ?, ?, 0, ?, ?)`,
		req.Username, hash, role, now, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "USER_EXISTS", "username already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	id, _ := res.LastInsertId()
	actor, _ := UserFromContext(r.Context())
	_ = s.audit.Log(r.Context(), auditEntry(&actor.UserID, actor.Username, "user.create", req.Username, "ok", ""))
	writeJSON(w, http.StatusCreated, map[string]any{
		"user": userDetail{ID: id, Username: req.Username, Role: role, Disabled: false, CreatedAt: now, UpdatedAt: now},
	})
}

// updateUserRequest 是更新用户请求体（nil 表示不修改）。
type updateUserRequest struct {
	Role     *string `json:"role"`
	Disabled *bool   `json:"disabled"`
}

// handleUpdateUser 更新用户角色或禁用状态（admin）。
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid user id")
		return
	}
	var req updateUserRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	target, err := s.fetchUserByID(r, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "USER_NOT_FOUND", "user not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	newRole := target.Role
	if req.Role != nil {
		if *req.Role != auth.RoleAdmin && *req.Role != auth.RoleUser {
			writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid role")
			return
		}
		newRole = *req.Role
	}
	newDisabled := target.Disabled
	if req.Disabled != nil {
		newDisabled = *req.Disabled
	}
	if target.Role == auth.RoleAdmin && !target.Disabled && (newRole != auth.RoleAdmin || newDisabled) {
		var adminCount int
		if err := s.db.QueryRowContext(r.Context(),
			`SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&adminCount); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
		if adminCount <= 1 {
			writeError(w, http.StatusConflict, "USER_LAST_ADMIN", "cannot remove the last enabled admin")
			return
		}
	}
	now := s.now().Unix()
	disabledInt := 0
	if newDisabled {
		disabledInt = 1
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE users SET role = ?, disabled = ?, updated_at = ? WHERE id = ?`,
		newRole, disabledInt, now, id); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if newDisabled {
		_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE user_id = ?`, id)
	}
	actor, _ := UserFromContext(r.Context())
	_ = s.audit.Log(r.Context(), auditEntry(&actor.UserID, actor.Username, "user.update", target.Username, "ok", ""))
	updated, err := s.fetchUserByID(r, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": userDetail{
			ID: updated.ID, Username: updated.Username, Role: updated.Role, Disabled: updated.Disabled,
			CreatedAt: updated.CreatedAt, UpdatedAt: updated.UpdatedAt,
		},
	})
}

// handleDeleteUser 删除用户（admin）。
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid user id")
		return
	}
	target, err := s.fetchUserByID(r, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "USER_NOT_FOUND", "user not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if target.Role == auth.RoleAdmin && !target.Disabled {
		var adminCount int
		if err := s.db.QueryRowContext(r.Context(),
			`SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&adminCount); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
			return
		}
		if adminCount <= 1 {
			writeError(w, http.StatusConflict, "USER_LAST_ADMIN", "cannot delete the last enabled admin")
			return
		}
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM users WHERE id = ?`, id); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	actor, _ := UserFromContext(r.Context())
	_ = s.audit.Log(r.Context(), auditEntry(&actor.UserID, actor.Username, "user.delete", target.Username, "ok", ""))
	w.WriteHeader(http.StatusNoContent)
}

// passwordRequest 是修改/重置密码请求体。
type passwordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// handleSetPassword 修改密码：管理员可重置任意用户；用户自改需 currentPassword。
func (s *Server) handleSetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid user id")
		return
	}
	actor, ok := UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "AUTH_REQUIRED", "authentication required")
		return
	}
	var req passwordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "password must be at least 8 characters")
		return
	}
	target, err := s.fetchUserByID(r, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "USER_NOT_FOUND", "user not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	if actor.UserID != target.ID && actor.Role != auth.RoleAdmin {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "cannot change another user's password")
		return
	}
	if actor.UserID == target.ID {
		if req.CurrentPassword == "" {
			writeError(w, http.StatusBadRequest, "INVALID_INPUT", "currentPassword is required")
			return
		}
		if !auth.VerifyPassword(target.PasswordHash, req.CurrentPassword) {
			writeError(w, http.StatusForbidden, "AUTH_INVALID", "current password is incorrect")
			return
		}
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	now := s.now().Unix()
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, now, id); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return
	}
	_ = s.audit.Log(r.Context(), auditEntry(&actor.UserID, actor.Username, "user.password", target.Username, "ok", ""))
	w.WriteHeader(http.StatusNoContent)
}
