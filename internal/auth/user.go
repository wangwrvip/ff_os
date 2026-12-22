package auth

// 角色常量。
const (
	// RoleAdmin 管理员：全部权限。
	RoleAdmin = "admin"
	// RoleUser 普通用户：按授权访问。
	RoleUser = "user"
)

// User 是认证与授权使用的用户视图。
type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
	CreatedAt    int64
	UpdatedAt    int64
}
