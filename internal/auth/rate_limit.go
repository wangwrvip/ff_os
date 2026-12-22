package auth

import (
	"sync"
	"time"
)

// rateEntry 记录某个 key 在一个窗口内的失败次数与窗口起点。
type rateEntry struct {
	failures    int
	windowStart time.Time
}

// RateLimiter 是按 key 计数的固定窗口失败限速器（用于登录保护）。
type RateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	now         func() time.Time
	entries     map[string]*rateEntry
}

// NewRateLimiter 创建限速器：同一 key 在 window 内失败 maxFailures 次后锁定到窗口结束。
// 参数 now 用于注入时钟（测试）。
func NewRateLimiter(maxFailures int, window time.Duration, now func() time.Time) *RateLimiter {
	if now == nil {
		now = time.Now
	}
	return &RateLimiter{
		maxFailures: maxFailures,
		window:      window,
		now:         now,
		entries:     make(map[string]*rateEntry),
	}
}

// Allowed 判断 key 当前是否允许尝试。
func (l *RateLimiter) Allowed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return true
	}
	if l.now().Sub(e.windowStart) >= l.window {
		delete(l.entries, key)
		return true
	}
	return e.failures < l.maxFailures
}

// Fail 记录一次失败。
func (l *RateLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e, ok := l.entries[key]
	if !ok || now.Sub(e.windowStart) >= l.window {
		e = &rateEntry{windowStart: now}
		l.entries[key] = e
	}
	e.failures++
}

// Reset 清空 key 的失败记录（登录成功时调用）。
func (l *RateLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
