// Package audit 负责审计日志写入与清理。
package audit

import (
	"context"
	"database/sql"
	"time"
)

// Entry 是一条审计记录。
type Entry struct {
	UserID   *int64
	Username string
	Action   string
	Target   string
	Result   string
	Detail   string
}

// Logger 负责向 audit_logs 表写入与清理记录。
type Logger struct {
	db  *sql.DB
	now func() time.Time
}

// NewLogger 创建审计记录器；now 为空时使用 time.Now。
func NewLogger(db *sql.DB, now func() time.Time) *Logger {
	if now == nil {
		now = time.Now
	}
	return &Logger{db: db, now: now}
}

// Log 写入一条审计记录。
func (l *Logger) Log(ctx context.Context, e Entry) error {
	var uid any
	if e.UserID != nil {
		uid = *e.UserID
	}
	_, err := l.db.ExecContext(ctx,
		`INSERT INTO audit_logs (ts, user_id, username, action, target, result, detail) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		l.now().Unix(), uid, e.Username, e.Action, e.Target, e.Result, e.Detail)
	return err
}

// Prune 删除 olderThan 之前（ts < cutoff.Unix()）的审计记录。
func (l *Logger) Prune(ctx context.Context, olderThan time.Time) error {
	_, err := l.db.ExecContext(ctx, `DELETE FROM audit_logs WHERE ts < ?`, olderThan.Unix())
	return err
}
