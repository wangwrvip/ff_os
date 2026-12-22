package metrics

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"

	"osdir/internal/store"
)

// newHistoryDB 创建带迁移的临时 SQLite 数据库。
func newHistoryDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return db
}

// TestHistoryMinuteAggregation 验证同一分钟聚合、跨分钟分桶、Flush 与指标提取。
func TestHistoryMinuteAggregation(t *testing.T) {
	db := newHistoryDB(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	now := base
	h := NewHistory(db, 7*24*time.Hour, func() time.Time { return now })

	// 同一分钟内 3 个采样：CPU 10/20/40 => avg=70/3, max=40。
	for i, cpu := range []float64{10, 20, 40} {
		snap := Snapshot{
			Ts:           base.Add(time.Duration(10+i*10) * time.Second).Unix(),
			CPUUsage:     cpu,
			MemTotal:     1000,
			MemUsed:      400,
			Disks:        []DiskUsage{{Device: "sda1", Mount: "/", Total: 100, Used: 50, ReadBps: 100, WriteBps: 200}},
			Networks:     []NetUsage{{Name: "eth0", RxBps: 10, TxBps: 20}},
			Temperatures: []Temperature{{Name: "cpu-thermal", Celsius: 40}},
		}
		if err := h.Record(ctx, snap); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	if err := h.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	points, err := h.Query(ctx, "cpu.usage", base.Unix(), base.Add(time.Minute).Unix())
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("len(points) = %d, want 1: %+v", len(points), points)
	}
	if points[0].Ts != base.Unix() {
		t.Errorf("Ts = %d, want minute bucket %d", points[0].Ts, base.Unix())
	}
	if math.Abs(points[0].Avg-70.0/3.0) > 1e-6 {
		t.Errorf("Avg = %v, want %v", points[0].Avg, 70.0/3.0)
	}
	if points[0].Max != 40 {
		t.Errorf("Max = %v, want 40", points[0].Max)
	}

	// 验证其它指标名称与 label 也写入历史。
	for metric, wantAvg := range map[string]float64{
		"load.1":         0,
		"memory.used":    400,
		"memory.total":   1000,
		"disk.used":      50,
		"disk.read_bps":  100,
		"disk.write_bps": 200,
		"net.rx_bps":     10,
		"net.tx_bps":     20,
		"temp.celsius":   40,
	} {
		pts, err := h.Query(ctx, metric, base.Unix(), base.Add(time.Minute).Unix())
		if err != nil {
			t.Fatalf("Query(%s): %v", metric, err)
		}
		if metric == "load.1" {
			// load 未在快照中设置，仍应产生一条 0 记录。
			if len(pts) != 1 || pts[0].Avg != wantAvg {
				t.Errorf("%s points = %+v", metric, pts)
			}
			continue
		}
		if len(pts) != 1 || math.Abs(pts[0].Avg-wantAvg) > 1e-6 {
			t.Errorf("%s points = %+v, want avg %v", metric, pts, wantAvg)
		}
	}

	// 跨分钟：12:01 与 12:02 各一个采样，分钟切换自动落盘 + 最后一次 Flush。
	if err := h.Record(ctx, Snapshot{Ts: base.Add(65 * time.Second).Unix(), CPUUsage: 50}); err != nil {
		t.Fatal(err)
	}
	if err := h.Record(ctx, Snapshot{Ts: base.Add(125 * time.Second).Unix(), CPUUsage: 60}); err != nil {
		t.Fatal(err)
	}
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	points, err = h.Query(ctx, "cpu.usage", base.Unix(), base.Add(3*time.Minute).Unix())
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 3 {
		t.Fatalf("cross-minute points = %+v, want 3", points)
	}
	if points[1].Ts != base.Add(time.Minute).Unix() || points[1].Avg != 50 || points[1].Max != 50 {
		t.Errorf("minute1 point = %+v", points[1])
	}
	if points[2].Ts != base.Add(2*time.Minute).Unix() || points[2].Avg != 60 || points[2].Max != 60 {
		t.Errorf("minute2 point = %+v", points[2])
	}
}

// TestHistoryCleanup 验证默认保留策略删除 8 天前记录并保留 6 天前记录。
func TestHistoryCleanup(t *testing.T) {
	db := newHistoryDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	h := NewHistory(db, 7*24*time.Hour, func() time.Time { return now })
	oldTs := now.Add(-8 * 24 * time.Hour).Unix()
	keepTs := now.Add(-6 * 24 * time.Hour).Unix()
	for _, ts := range []int64{oldTs, keepTs} {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO metrics_history (ts, metric, label, avg, max) VALUES (?, 'test.cleanup', '', 1, 2)`, ts); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	points, err := h.Query(ctx, "test.cleanup", 0, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].Ts != keepTs {
		t.Errorf("remaining points = %+v, want only keepTs=%d", points, keepTs)
	}
}

// TestHistoryQueryPreservesLabels 验证同一指标不同 label 的点分别返回且带 label。
func TestHistoryQueryPreservesLabels(t *testing.T) {
	db := newHistoryDB(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	h := NewHistory(db, 7*24*time.Hour, func() time.Time { return base })
	snap := Snapshot{
		Ts: base.Unix(),
		Networks: []NetUsage{
			{Name: "eth0", RxBps: 100, TxBps: 200},
			{Name: "lo", RxBps: 10, TxBps: 20},
		},
		Disks: []DiskUsage{
			{Device: "sda", Mount: "/", Total: 100, Used: 50},
			{Device: "sdb", Mount: "/data", Total: 100, Used: 20},
		},
	}
	if err := h.Record(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if err := h.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	pts, err := h.Query(ctx, "net.rx_bps", base.Unix(), base.Unix()+60)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 {
		t.Fatalf("points = %+v, want 2 labeled points", pts)
	}
	labels := map[string]float64{}
	for _, pt := range pts {
		labels[pt.Label] = pt.Avg
	}
	if labels["eth0"] != 100 || labels["lo"] != 10 {
		t.Errorf("labels = %v, want eth0=100 lo=10", labels)
	}
}

// TestHistoryRetentionUpdate 验证运行期更新保留期后 Cleanup 使用新值。
func TestHistoryRetentionUpdate(t *testing.T) {
	db := newHistoryDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	h := NewHistory(db, 7*24*time.Hour, func() time.Time { return now })
	h.SetRetention(30 * 24 * time.Hour)
	if got := h.Retention(); got != 30*24*time.Hour {
		t.Fatalf("Retention = %v, want 30d", got)
	}
	oldTs := now.Add(-20 * 24 * time.Hour).Unix()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO metrics_history (ts, metric, label, avg, max) VALUES (?, 'test.ret', '', 1, 2)`, oldTs); err != nil {
		t.Fatal(err)
	}
	if err := h.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	pts, err := h.Query(ctx, "test.ret", 0, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 {
		t.Errorf("20-day-old point should be kept with 30d retention, got %+v", pts)
	}
}
