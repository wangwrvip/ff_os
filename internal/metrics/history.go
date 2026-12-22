package metrics

import (
	"context"
	"database/sql"
	"sort"
	"sync"
	"time"
)

// Point 是历史查询返回的分钟聚合点。
type Point struct {
	Ts    int64   `json:"ts"`
	Label string  `json:"label"`
	Avg   float64 `json:"avg"`
	Max   float64 `json:"max"`
}

// sampleKey 是历史聚合的指标+标签键。
type sampleKey struct {
	metric string
	label  string
}

// aggregate 是分钟内的累加器。
type aggregate struct {
	sum   float64
	count int
	max   float64
}

// metricSample 是从快照提取出的单个指标值。
type metricSample struct {
	metric string
	label  string
	value  float64
}

// History 按分钟聚合快照并写入 metrics_history 表。
// Record 在内存中累积当前分钟数据，分钟切换或 Flush 时落库；并发安全。
type History struct {
	db        *sql.DB
	retention time.Duration
	now       func() time.Time

	retentionMu   sync.RWMutex
	mu            sync.Mutex
	pendingMinute int64
	pending       map[sampleKey]*aggregate
}

// NewHistory 创建历史聚合器；retention<=0 时默认 7 天，now 为 nil 时默认 time.Now。
func NewHistory(db *sql.DB, retention time.Duration, now func() time.Time) *History {
	if retention <= 0 {
		retention = 7 * 24 * time.Hour
	}
	if now == nil {
		now = time.Now
	}
	return &History{
		db:        db,
		retention: retention,
		now:       now,
		pending:   make(map[sampleKey]*aggregate),
	}
}

// extractSamples 从快照抽出所有历史指标（命名见设计：cpu.usage、memory.used 等）。
func extractSamples(snap Snapshot) []metricSample {
	samples := []metricSample{
		{metric: "cpu.usage", value: snap.CPUUsage},
		{metric: "load.1", value: snap.Load1},
		{metric: "memory.used", value: float64(snap.MemUsed)},
		{metric: "memory.total", value: float64(snap.MemTotal)},
	}
	for _, disk := range snap.Disks {
		samples = append(samples,
			metricSample{metric: "disk.used", label: disk.Mount, value: float64(disk.Used)},
			metricSample{metric: "disk.read_bps", label: disk.Device, value: disk.ReadBps},
			metricSample{metric: "disk.write_bps", label: disk.Device, value: disk.WriteBps},
		)
	}
	for _, net := range snap.Networks {
		samples = append(samples,
			metricSample{metric: "net.rx_bps", label: net.Name, value: net.RxBps},
			metricSample{metric: "net.tx_bps", label: net.Name, value: net.TxBps},
		)
	}
	for _, temp := range snap.Temperatures {
		samples = append(samples, metricSample{metric: "temp.celsius", label: temp.Name, value: temp.Celsius})
	}
	return samples
}

// Record 把快照累加到其所属分钟桶（ts - ts%60）；当分钟切换时先落库上一分钟数据。
func (h *History) Record(ctx context.Context, snap Snapshot) error {
	if snap.Ts <= 0 {
		return nil
	}
	minute := snap.Ts - snap.Ts%60
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pendingMinute != 0 && minute != h.pendingMinute {
		if err := h.writePendingLocked(ctx); err != nil {
			return err
		}
	}
	if h.pendingMinute == 0 {
		h.pendingMinute = minute
	}
	for _, sample := range extractSamples(snap) {
		key := sampleKey{metric: sample.metric, label: sample.label}
		agg, ok := h.pending[key]
		if !ok {
			agg = &aggregate{max: sample.value}
			h.pending[key] = agg
		}
		agg.sum += sample.value
		agg.count++
		if sample.value > agg.max {
			agg.max = sample.value
		}
	}
	return nil
}

// writePendingLocked 把当前分钟桶写入数据库并清空内存状态；调用方必须持有 h.mu。
// 写失败时保留 pending 以便 Flush 重试。
func (h *History) writePendingLocked(ctx context.Context) error {
	if len(h.pending) == 0 {
		h.pendingMinute = 0
		return nil
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO metrics_history (ts, metric, label, avg, max) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(ts, metric, label) DO UPDATE SET avg = excluded.avg, max = excluded.max`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	// 排序键以保证写入顺序确定，便于调试复现。
	keys := make([]sampleKey, 0, len(h.pending))
	for key := range h.pending {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].metric != keys[j].metric {
			return keys[i].metric < keys[j].metric
		}
		return keys[i].label < keys[j].label
	})
	for _, key := range keys {
		agg := h.pending[key]
		avg := agg.sum / float64(agg.count)
		if _, err := stmt.ExecContext(ctx, h.pendingMinute, key.metric, key.label, avg, agg.max); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	h.pending = make(map[sampleKey]*aggregate)
	h.pendingMinute = 0
	return nil
}

// Flush 把内存中当前分钟数据立即写入数据库（供关闭时或测试使用）。
func (h *History) Flush(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.writePendingLocked(ctx)
}

// Retention 返回当前历史保留期。
func (h *History) Retention() time.Duration {
	h.retentionMu.RLock()
	defer h.retentionMu.RUnlock()
	return h.retention
}

// SetRetention 运行期更新历史保留期；非正值忽略。
func (h *History) SetRetention(d time.Duration) {
	if d <= 0 {
		return
	}
	h.retentionMu.Lock()
	h.retention = d
	h.retentionMu.Unlock()
}

// Query 按指标与时间范围（含端点，按 ts 升序）查询历史聚合点，返回点保留 label 以便多标签分序列绘图。
func (h *History) Query(ctx context.Context, metric string, from, to int64) ([]Point, error) {
	rows, err := h.db.QueryContext(ctx,
		`SELECT ts, label, avg, max FROM metrics_history
		 WHERE metric = ? AND ts >= ? AND ts <= ? ORDER BY ts ASC, label ASC`,
		metric, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := make([]Point, 0)
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.Ts, &p.Label, &p.Avg, &p.Max); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// Cleanup 删除超过保留期（now - retention）的历史记录，并限制历史表最大行数（约 50 MB 数据预算的量级保护）。
func (h *History) Cleanup(ctx context.Context) error {
	cutoff := h.now().Add(-h.Retention()).Unix()
	if _, err := h.db.ExecContext(ctx, `DELETE FROM metrics_history WHERE ts < ?`, cutoff); err != nil {
		return err
	}
	// 按 (ts, metric, label) 保留最新 500000 行，避免异常高频/多标签场景无限增长。
	_, err := h.db.ExecContext(ctx,
		`DELETE FROM metrics_history WHERE rowid NOT IN (
			SELECT rowid FROM metrics_history ORDER BY ts DESC, metric ASC, label ASC LIMIT 500000
		)`)
	return err
}
