package metrics

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeMetricFixture 在 root 下写入 fixture 文件（自动创建父目录）。
func writeMetricFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir fixture dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", rel, err)
	}
}

// TestCollectorSnapshotWithFixtures 覆盖两次采样的 CPU/磁盘/网络速率、内存、负载、温度与进程数。
func TestCollectorSnapshotWithFixtures(t *testing.T) {
	root := t.TempDir()
	// 进程数统计：两个数字目录 + 一个非数字目录（后者不计）。
	for _, dir := range []string{"proc/1", "proc/42", "proc/sys"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 第一次采样基线：total=1000, idle(idle+iowait)=800。
	writeMetricFixture(t, root, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	writeMetricFixture(t, root, "proc/meminfo",
		"MemTotal:       4096 kB\nMemFree:         256 kB\nMemAvailable:   1024 kB\nBuffers:         100 kB\nCached:          200 kB\nSwapTotal:      2048 kB\nSwapFree:       1536 kB\n")
	writeMetricFixture(t, root, "proc/loadavg", "0.50 0.25 0.10 1/100 1234\n")
	writeMetricFixture(t, root, "proc/uptime", "1234.56 100.00\n")
	writeMetricFixture(t, root, "proc/net/dev",
		"Inter-|   Receive                                                |  Transmit\n"+
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"+
			"  eth0: 1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0\n")
	writeMetricFixture(t, root, "proc/diskstats", "   8       1 sda1 100 0 1000 0 50 0 2000 0 0 0 0\n")
	// 创建真实目录用于 statfs；/proc/mounts 中 proc 类型应被过滤。
	if err := os.MkdirAll(filepath.Join(root, "mnt", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeMetricFixture(t, root, "proc/mounts",
		"proc /proc proc rw 0 0\n/dev/sda1 /mnt/data ext4 rw 0 0\n")
	writeMetricFixture(t, root, "sys/class/thermal/thermal_zone0/type", "cpu-thermal\n")
	writeMetricFixture(t, root, "sys/class/thermal/thermal_zone0/temp", "42500\n")

	now := time.Unix(1700000000, 0)
	c := NewCollector(Options{
		Root:     root,
		Interval: 2 * time.Second,
		Now:      func() time.Time { return now },
	})
	ctx := context.Background()
	first, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("first Snapshot: %v", err)
	}
	if first.CPUUsage != 0 {
		t.Errorf("first CPUUsage = %v, want 0 (baseline)", first.CPUUsage)
	}
	if first.Ts != 1700000000 {
		t.Errorf("first Ts = %d", first.Ts)
	}

	// 第二次采样：total delta=400，idle delta=300 => 使用率 25%。
	writeMetricFixture(t, root, "proc/stat", "cpu  180 0 120 1050 50 0 0 0 0 0\n")
	writeMetricFixture(t, root, "proc/net/dev",
		"Inter-|   Receive                                                |  Transmit\n"+
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"+
			"  eth0: 3000 30 0 0 0 0 0 0 5000 50 0 0 0 0 0 0\n")
	writeMetricFixture(t, root, "proc/diskstats", "   8       1 sda1 200 0 3000 0 60 0 6000 0 0 0 0\n")
	now = now.Add(2 * time.Second)

	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("second Snapshot: %v", err)
	}
	if math.Abs(snap.CPUUsage-25.0) > 0.01 {
		t.Errorf("CPUUsage = %v, want 25.0", snap.CPUUsage)
	}
	if snap.Load1 != 0.5 || snap.Load5 != 0.25 || snap.Load15 != 0.1 {
		t.Errorf("load = %v/%v/%v", snap.Load1, snap.Load5, snap.Load15)
	}
	if snap.MemTotal != 4096*1024 || snap.MemAvailable != 1024*1024 {
		t.Errorf("mem total/available = %d/%d", snap.MemTotal, snap.MemAvailable)
	}
	if snap.MemUsed != snap.MemTotal-snap.MemAvailable || snap.MemUsed != 3072*1024 {
		t.Errorf("MemUsed = %d, want %d", snap.MemUsed, 3072*1024)
	}
	if snap.SwapTotal != 2048*1024 || snap.SwapUsed != 512*1024 {
		t.Errorf("swap total/used = %d/%d", snap.SwapTotal, snap.SwapUsed)
	}
	if snap.UptimeSec != 1234 {
		t.Errorf("UptimeSec = %d", snap.UptimeSec)
	}
	if snap.ProcessCount != 2 {
		t.Errorf("ProcessCount = %d, want 2", snap.ProcessCount)
	}
	if len(snap.Networks) != 1 || snap.Networks[0].Name != "eth0" {
		t.Fatalf("Networks = %+v", snap.Networks)
	}
	if math.Abs(snap.Networks[0].RxBps-1000) > 0.01 || math.Abs(snap.Networks[0].TxBps-1500) > 0.01 {
		t.Errorf("net rates = %+v, want rx=1000 tx=1500", snap.Networks[0])
	}
	if len(snap.Disks) != 1 || snap.Disks[0].Device != "sda1" || snap.Disks[0].Mount != "/mnt/data" {
		t.Fatalf("Disks = %+v", snap.Disks)
	}
	disk := snap.Disks[0]
	if disk.Total == 0 || disk.Used > disk.Total {
		t.Errorf("disk usage = %+v", disk)
	}
	// 读 2000 扇区 *512 /2s = 512000 Bps；写 4000 扇区 *512 /2s = 1024000 Bps。
	if math.Abs(disk.ReadBps-512000) > 0.01 || math.Abs(disk.WriteBps-1024000) > 0.01 {
		t.Errorf("disk rates = %+v, want read=512000 write=1024000", disk)
	}
	if len(snap.Temperatures) != 1 || snap.Temperatures[0].Name != "cpu-thermal" ||
		math.Abs(snap.Temperatures[0].Celsius-42.5) > 0.001 {
		t.Errorf("Temperatures = %+v", snap.Temperatures)
	}
}

// TestCollectorMissingFiles 验证缺少可选文件/目录时不报错且对应切片为空非 nil。
func TestCollectorMissingFiles(t *testing.T) {
	c := NewCollector(Options{Root: t.TempDir(), Now: func() time.Time { return time.Unix(100, 0) }})
	snap, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Disks == nil || len(snap.Disks) != 0 {
		t.Errorf("Disks = %#v, want empty non-nil slice", snap.Disks)
	}
	if snap.Networks == nil || len(snap.Networks) != 0 {
		t.Errorf("Networks = %#v, want empty non-nil slice", snap.Networks)
	}
	if snap.Temperatures == nil || len(snap.Temperatures) != 0 {
		t.Errorf("Temperatures = %#v, want empty non-nil slice", snap.Temperatures)
	}
	if snap.MemTotal != 0 || snap.CPUUsage != 0 || snap.ProcessCount != 0 {
		t.Errorf("unexpected values for empty root: %+v", snap)
	}
}

// TestCollectorStartPublishes 验证 Start 按周期采样并发布快照，取消后停止。
func TestCollectorStartPublishes(t *testing.T) {
	root := t.TempDir()
	writeMetricFixture(t, root, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	writeMetricFixture(t, root, "proc/meminfo", "MemTotal: 100 kB\nMemAvailable: 50 kB\n")
	c := NewCollector(Options{Root: root, Interval: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan Snapshot, 4)
	go c.Start(ctx, func(s Snapshot) { got <- s })
	select {
	case snap := <-got:
		if snap.MemTotal != 100*1024 {
			t.Errorf("MemTotal = %d", snap.MemTotal)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for collector publish")
	}
}
