package metrics

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// approxEq 判断两个浮点数在 1e-6 的绝对误差内相等（速率与百分比用浮点计算，不能直接比较）。
func approxEq(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

// writeProcFixture 在假根下写一个进程目录。
// stat 行只关心 pid/comm/state/utime/stime/rss 六个字段，其余按 /proc/<pid>/stat 的布局填占位值，
// 保证 utime、stime 落在第 14、15 个字段、rss 落在第 24 个字段；io 为空串时不写 io 文件。
func writeProcFixture(t *testing.T, root string, pid int, comm, state string, utime, stime, rss uint64, io string) {
	t.Helper()
	fields := []string{
		strconv.Itoa(pid), "(" + comm + ")", state,
		"0", "1", "1", "0", "-1", "0", "0", "0", "0", "0",
		strconv.FormatUint(utime, 10), strconv.FormatUint(stime, 10),
		"0", "0", "20", "0", "1", "0", "0", "0",
		strconv.FormatUint(rss, 10),
	}
	dir := filepath.Join("proc", strconv.Itoa(pid))
	writeMetricFixture(t, root, filepath.Join(dir, "stat"), strings.Join(fields, " ")+"\n")
	if io != "" {
		writeMetricFixture(t, root, filepath.Join(dir, "io"), io)
	}
}

// procIOContent 生成一份 /proc/<pid>/io，只有 read_bytes 与 write_bytes 是有效数字。
func procIOContent(readBytes, writeBytes uint64) string {
	return "rchar: 1000\nwchar: 2000\nsyscr: 10\nsyscw: 20\n" +
		"read_bytes: " + strconv.FormatUint(readBytes, 10) + "\n" +
		"write_bytes: " + strconv.FormatUint(writeBytes, 10) + "\n" +
		"cancelled_write_bytes: 0\n"
}

// findNIC 按名称取网卡；找不到时 t.Fatalf。
func findNIC(t *testing.T, nics []NIC, name string) NIC {
	t.Helper()
	for _, nic := range nics {
		if nic.Name == name {
			return nic
		}
	}
	t.Fatalf("网卡 %q 不在结果 %v 中", name, nics)
	return NIC{}
}

// findDisk 按挂载点取磁盘条目；found 为 false 表示不在列表中（用于断言某挂载点被排除）。
func findDisk(disks []Disk, mount string) (disk Disk, found bool) {
	for _, d := range disks {
		if d.Mount == mount {
			return d, true
		}
	}
	return Disk{}, false
}

// TestDetailSamplerCPUTimes 验证 CPU 时间分解：相邻两次 /proc/stat 第一行差分得到
// User/System/IOWait/Other 四项占比，四者之和等于 Usage，且 Usage = 100 − Δidle/Δtotal×100。
func TestDetailSamplerCPUTimes(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()

	// 基线：user=100 nice=10 system=100 idle=700 iowait=50 irq=5 softirq=5 steal=10。
	// 额外的 cpu0 行用于确认只读第一行。
	writeMetricFixture(t, root, "proc/stat", "cpu  100 10 100 700 50 5 5 10 0 0\ncpu0 50 5 50 350 25 2 3 5 0 0\n")
	first, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("first Sample: %v", err)
	}
	if first.RatesValid {
		t.Errorf("首次 RatesValid = true，期望 false（尚无基线）")
	}
	if first.CPUTimes != (CPUTimes{}) {
		t.Errorf("首次 CPUTimes = %+v，期望全 0", first.CPUTimes)
	}

	// 第二次各字段递增：Δuser=20 Δnice=5 Δsystem=15 Δidle=40 Δiowait=10 Δirq=2 Δsoftirq=3 Δsteal=5，
	// Δtotal = 20+5+15+40+10+2+3+5 = 100。
	writeMetricFixture(t, root, "proc/stat", "cpu  120 15 115 740 60 7 8 15 0 0\ncpu0 60 7 57 370 30 3 4 7 0 0\n")
	now = now.Add(2 * time.Second)
	second, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	if !second.RatesValid {
		t.Fatalf("第二次 RatesValid = false，期望 true")
	}
	// 手算：分子是各类 tick 的增量，分母是 Δtotal。
	dUser := float64(20+5) / 100 * 100
	dSystem := float64(15+2+3) / 100 * 100
	dIOWait := float64(10) / 100 * 100
	dOther := float64(5) / 100 * 100
	got := second.CPUTimes
	if !approxEq(got.User, dUser) {
		t.Errorf("User = %v，期望 %v", got.User, dUser)
	}
	if !approxEq(got.System, dSystem) {
		t.Errorf("System = %v，期望 %v", got.System, dSystem)
	}
	if !approxEq(got.IOWait, dIOWait) {
		t.Errorf("IOWait = %v，期望 %v", got.IOWait, dIOWait)
	}
	if !approxEq(got.Other, dOther) {
		t.Errorf("Other = %v，期望 %v", got.Other, dOther)
	}
	if !approxEq(got.Usage, got.User+got.System+got.IOWait+got.Other) {
		t.Errorf("Usage = %v，期望等于四项之和 %v", got.Usage, got.User+got.System+got.IOWait+got.Other)
	}
	if want := 100 - float64(40)/100*100; !approxEq(got.Usage, want) {
		t.Errorf("Usage = %v，期望 100 − Δidle/Δtotal×100 = %v", got.Usage, want)
	}
}

// TestDetailSamplerMemory 验证内存口径（字节）与 CPU 信息（型号、线程、核心、插槽），
// 以及 CPU 信息只在首次采样时读取并缓存。
func TestDetailSamplerMemory(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()
	writeMetricFixture(t, root, "proc/meminfo",
		"MemTotal:       8192 kB\n"+
			"MemFree:         512 kB\n"+
			"MemAvailable:   2048 kB\n"+
			"Buffers:         256 kB\n"+
			"Cached:         1024 kB\n"+
			"SReclaimable:    128 kB\n"+
			"SwapTotal:      4096 kB\n"+
			"SwapFree:       1024 kB\n")
	writeMetricFixture(t, root, "proc/cpuinfo",
		"processor\t: 0\n"+
			"model name\t: Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz\n"+
			"cpu cores\t: 4\n"+
			"physical id\t: 0\n"+
			"\n"+
			"processor\t: 1\n"+
			"model name\t: Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz\n"+
			"cpu cores\t: 4\n"+
			"physical id\t: 0\n")

	first, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("first Sample: %v", err)
	}
	mem := first.Mem
	if mem.Total != 8192*1024 || mem.Free != 512*1024 || mem.Available != 2048*1024 || mem.Buffers != 256*1024 {
		t.Errorf("mem total/free/available/buffers = %d/%d/%d/%d", mem.Total, mem.Free, mem.Available, mem.Buffers)
	}
	if mem.Used != mem.Total-mem.Available || mem.Used != 6144*1024 {
		t.Errorf("Used = %d，期望 Total − Available = %d", mem.Used, 6144*1024)
	}
	if mem.Cached != (1024+128)*1024 {
		t.Errorf("Cached = %d，期望 Cached + SReclaimable = %d", mem.Cached, (1024+128)*1024)
	}
	if mem.SwapTotal != 4096*1024 || mem.SwapFree != 1024*1024 || mem.SwapUsed != 3072*1024 {
		t.Errorf("swap total/used/free = %d/%d/%d", mem.SwapTotal, mem.SwapUsed, mem.SwapFree)
	}
	if mem.SwapUsed != mem.SwapTotal-mem.SwapFree {
		t.Errorf("SwapUsed = %d，期望 SwapTotal − SwapFree", mem.SwapUsed)
	}
	cpu := first.CPU
	if cpu.Model != "Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz" {
		t.Errorf("CPU.Model = %q", cpu.Model)
	}
	if cpu.Threads != 2 {
		t.Errorf("CPU.Threads = %d，期望 2（processor 条目数）", cpu.Threads)
	}
	// 同一插槽的两个超线程条目 cpu cores 都是 4：按插槽只取一次，Cores = 4 而不是 8。
	if cpu.Cores != 4 {
		t.Errorf("CPU.Cores = %d，期望 4（所在插槽的 cpu cores，不能把各条直接相加）", cpu.Cores)
	}
	if cpu.Sockets != 1 {
		t.Errorf("CPU.Sockets = %d，期望 1（physical id 去重）", cpu.Sockets)
	}

	// CPU 信息只在首次采样时读取：之后改写 cpuinfo 不应影响结果。
	writeMetricFixture(t, root, "proc/cpuinfo", "processor\t: 0\nmodel name\t: Something Else\ncpu cores\t: 1\nphysical id\t: 0\n")
	now = now.Add(2 * time.Second)
	second, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	if second.CPU != first.CPU {
		t.Errorf("第二次 CPU = %+v，期望与首次一致 %+v（应缓存）", second.CPU, first.CPU)
	}
}

// TestDetailSamplerCPUCoresPerSocket 验证核心数按插槽各取一次 cpu cores：x86 上每个 processor 条目
// （包括同一核心的超线程）的 cpu cores 都是所在插槽的核心数，直接相加会得到 N 倍的值。
func TestDetailSamplerCPUCoresPerSocket(t *testing.T) {
	root := t.TempDir()
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return time.Unix(1700000000, 0) }})
	// 两个插槽，每个 4 核 8 线程：8 个 processor 条目，physical id 0/1 各 4 个，cpu cores 都是 4。
	var sb strings.Builder
	for socket := 0; socket < 2; socket++ {
		for i := 0; i < 4; i++ {
			sb.WriteString("processor\t: " + strconv.Itoa(socket*4+i) + "\n")
			sb.WriteString("model name\t: Dual Socket CPU\n")
			sb.WriteString("physical id\t: " + strconv.Itoa(socket) + "\n")
			sb.WriteString("core id\t\t: " + strconv.Itoa(i) + "\n")
			sb.WriteString("cpu cores\t: 4\n\n")
		}
	}
	writeMetricFixture(t, root, "proc/cpuinfo", sb.String())
	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if got.CPU.Threads != 8 || got.CPU.Cores != 8 || got.CPU.Sockets != 2 {
		t.Errorf("Threads/Cores/Sockets = %d/%d/%d，期望 8/8/2（每插槽 4 核，共 2 插槽）", got.CPU.Threads, got.CPU.Cores, got.CPU.Sockets)
	}

	// 没有 physical id 的 x86 条目：全部视为同一个插槽，取一次 cpu cores；Sockets 为 0。
	root2 := t.TempDir()
	s2 := NewDetailSampler(Options{Root: root2, Now: func() time.Time { return time.Unix(1700000000, 0) }})
	writeMetricFixture(t, root2, "proc/cpuinfo", "processor\t: 0\ncpu cores\t: 2\n\nprocessor\t: 1\ncpu cores\t: 2\n")
	got, err = s2.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample(root2): %v", err)
	}
	if got.CPU.Threads != 2 || got.CPU.Cores != 2 || got.CPU.Sockets != 0 {
		t.Errorf("Threads/Cores/Sockets = %d/%d/%d，期望 2/2/0（无 physical id 时归为一个插槽）", got.CPU.Threads, got.CPU.Cores, got.CPU.Sockets)
	}
}

// TestDetailSamplerCPUInfoFallback 验证 CPU 信息的回退规则：没有 model name 时依次试 Hardware、Processor；
// cpu cores 为 0（ARM 常见）时 Cores 回退为 Threads；没有 physical id 时 Sockets 为 0。
func TestDetailSamplerCPUInfoFallback(t *testing.T) {
	root := t.TempDir()
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return time.Unix(1700000000, 0) }})
	writeMetricFixture(t, root, "proc/cpuinfo",
		"processor\t: 0\nBogoMIPS\t: 48.00\n\nprocessor\t: 1\nBogoMIPS\t: 48.00\n\nHardware\t: BCM2835\nModel\t\t: Raspberry Pi\n")
	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if got.CPU.Model != "BCM2835" {
		t.Errorf("Model = %q，期望回退为 Hardware", got.CPU.Model)
	}
	if got.CPU.Cores != 2 || got.CPU.Threads != 2 {
		t.Errorf("Cores/Threads = %d/%d，期望 2/2（cpu cores 缺失时 Cores 回退为 Threads）", got.CPU.Cores, got.CPU.Threads)
	}
	if got.CPU.Sockets != 0 {
		t.Errorf("Sockets = %d，期望 0（没有 physical id）", got.CPU.Sockets)
	}

	// 再试 Processor：Hardware 也没有时取它；三者都没有时为空串。
	root2 := t.TempDir()
	s2 := NewDetailSampler(Options{Root: root2, Now: func() time.Time { return time.Unix(1700000000, 0) }})
	writeMetricFixture(t, root2, "proc/cpuinfo", "Processor\t: ARMv6-compatible processor rev 7 (v6l)\nprocessor\t: 0\nBogoMIPS\t: 48.00\n")
	got, err = s2.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample(root2): %v", err)
	}
	if got.CPU.Model != "ARMv6-compatible processor rev 7 (v6l)" || got.CPU.Threads != 1 || got.CPU.Cores != 1 {
		t.Errorf("CPU = %+v，期望 Model 取 Processor、Threads = Cores = 1", got.CPU)
	}

	s3 := NewDetailSampler(Options{Root: t.TempDir(), Now: func() time.Time { return time.Unix(1700000000, 0) }})
	got, err = s3.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample(empty): %v", err)
	}
	if got.CPU != (CPUInfo{}) {
		t.Errorf("空根目录 CPU = %+v，期望零值", got.CPU)
	}
}

// TestDetailSamplerRates 验证网络与磁盘速率：lo 不在结果中；网卡速率为差分值；
// 能在 diskstats 找到的设备 Tracked = true 且读写速率与繁忙占比为手算值；找不到的设备 Tracked = false 且速率为 0。
func TestDetailSamplerRates(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()

	netDevHeader := "Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"
	// /mnt/data 在假根下有真实目录，statfs 能取到容量；/mnt/resmon-fixture-lv 与 /mnt/usb 没有。
	// 另加两条内核内部的 fuse 挂载（portal、fusectl）：挂载源不是 /dev/ 下的块设备，不应出现在磁盘表里；
	// ntfs-3g 挂的 /dev/sdb1（fuseblk）则是真实块设备，要保留。
	if err := os.MkdirAll(filepath.Join(root, "mnt", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	// LVM 逻辑卷在 /sys/block/dm-N/dm/name 里记录卷名；挂载源 /dev/mapper/vg-lv 由此对应到 diskstats 的 dm-0。
	writeMetricFixture(t, root, "sys/block/dm-0/dm/name", "vg-lv\n")
	writeMetricFixture(t, root, "proc/mounts",
		"/dev/mapper/vg-lv /mnt/resmon-fixture-lv ext4 rw 0 0\n"+
			"proc /proc proc rw 0 0\n"+
			"/dev/sda1 /mnt/data ext4 rw 0 0\n"+
			"portal /run/user/1003/doc fuse.portal rw 0 0\n"+
			"fusectl /sys/fs/fuse/connections fusectl rw 0 0\n"+
			"/dev/sdb1 /mnt/usb fuseblk rw 0 0\n")
	writeMetricFixture(t, root, "proc/net/dev", netDevHeader+
		"    lo:    1000      10    0    0    0     0          0         0     1000      10    0    0    0     0          0         0\n"+
		"  wlan0:  500000      50    0    0    0     0          0         0   500000      50    0    0    0     0          0         0\n"+
		"  eth0: 1000000     100    0    0    0     0          0         0  2000000     200    0    0    0     0          0         0\n")
	// 字段（0 起始）：2=name 5=读扇区 9=写扇区 12=io_ticks(ms)。
	writeMetricFixture(t, root, "proc/diskstats",
		"   8       1 sda1 100 0 1000 100 50 0 2000 200 0 400 800 0 0 0 0 0 0 0\n"+
			" 253       0 dm-0 10 0 100 10 5 0 200 20 0 40 80 0 0 0 0 0 0 0\n")

	first, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("first Sample: %v", err)
	}
	if first.RatesValid {
		t.Errorf("首次 RatesValid = true，期望 false")
	}
	if len(first.Networks) != 2 || first.Networks[0].Name != "eth0" || first.Networks[1].Name != "wlan0" {
		t.Fatalf("首次 Networks = %+v，期望按名称排序的 eth0、wlan0（不含 lo）", first.Networks)
	}
	if first.Networks[0].Receive != 0 || first.Networks[0].Transmit != 0 || first.Networks[0].RxBytes != 1000000 {
		t.Errorf("首次 eth0 = %+v，期望速率为 0、累计值取当前值", first.Networks[0])
	}
	if len(first.Disks) != 3 || first.Disks[0].Mount != "/mnt/data" || first.Disks[1].Mount != "/mnt/resmon-fixture-lv" || first.Disks[2].Mount != "/mnt/usb" {
		t.Fatalf("首次 Disks = %+v，期望按挂载点排序的 /mnt/data、/mnt/resmon-fixture-lv、/mnt/usb", first.Disks)
	}
	// 非块设备的挂载（内核内部的 fuse 挂载）不能以「0 字节的假磁盘」出现在磁盘表里。
	for _, mount := range []string{"/run/user/1003/doc", "/sys/fs/fuse/connections"} {
		if _, found := findDisk(first.Disks, mount); found {
			t.Errorf("挂载点 %s 不应出现在 Disks 中：%+v", mount, first.Disks)
		}
	}
	// LVM 挂载源 /dev/mapper/vg-lv 经 /sys/block/dm-0/dm/name 对上 diskstats 的 dm-0，因此被跟踪。
	if lv := first.Disks[1]; lv.Device != "mapper/vg-lv" || !lv.Tracked {
		t.Errorf("vg-lv = %+v，期望保留且 Tracked = true（经 dm/name 对上 dm-0）", lv)
	}
	if usb := first.Disks[2]; usb.Device != "sdb1" {
		t.Errorf("/mnt/usb = %+v，期望保留 fuseblk 挂载，Device = sdb1", usb)
	}
	if first.Disks[0].Total == 0 || first.Disks[0].Used > first.Disks[0].Total || first.Disks[0].Device != "sda1" {
		t.Errorf("首次 sda1 = %+v，期望有容量且 Device 去掉 /dev/ 前缀", first.Disks[0])
	}
	if first.Disks[0].ReadBps != 0 || first.Disks[0].WriteBps != 0 || first.Disks[0].BusyPct != 0 {
		t.Errorf("首次 sda1 速率 = %+v，期望全 0", first.Disks[0])
	}

	// 第二次（2 秒后）。
	writeMetricFixture(t, root, "proc/net/dev", netDevHeader+
		"    lo:    2000      20    0    0    0     0          0         0     2000      20    0    0    0     0          0         0\n"+
		"  wlan0:  500000      50    0    0    0     0          0         0   600000      60    0    0    0     0          0         0\n"+
		"  eth0: 1100000     110    0    0    0     0          0         0  2100000     210    0    0    0     0          0         0\n")
	writeMetricFixture(t, root, "proc/diskstats",
		"   8       1 sda1 200 0 3000 200 60 0 6000 300 0 1000 1600 0 0 0 0 0 0 0\n"+
			" 253       0 dm-0 20 0 200 20 10 0 400 40 0 80 160 0 0 0 0 0 0 0\n")
	now = now.Add(2 * time.Second)
	second, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	if !second.RatesValid {
		t.Fatalf("第二次 RatesValid = false，期望 true")
	}
	eth0 := findNIC(t, second.Networks, "eth0")
	// Δrx = 100000 字节 / 2 秒；Δtx = 100000 字节 / 2 秒。
	if !approxEq(eth0.Receive, 100000.0/2) || !approxEq(eth0.Transmit, 100000.0/2) {
		t.Errorf("eth0 速率 = %v/%v，期望 50000/50000", eth0.Receive, eth0.Transmit)
	}
	if eth0.RxBytes != 1100000 || eth0.TxBytes != 2100000 {
		t.Errorf("eth0 累计 = %d/%d，期望 1100000/2100000", eth0.RxBytes, eth0.TxBytes)
	}
	wlan0 := findNIC(t, second.Networks, "wlan0")
	if !approxEq(wlan0.Receive, 0) || !approxEq(wlan0.Transmit, 100000.0/2) {
		t.Errorf("wlan0 速率 = %v/%v，期望 0/50000", wlan0.Receive, wlan0.Transmit)
	}
	for _, nic := range second.Networks {
		if nic.Name == "lo" {
			t.Errorf("lo 不应出现在结果中：%+v", second.Networks)
		}
	}
	// sda1：读 2000 扇区 ×512 / 2 秒；写 4000 扇区 ×512 / 2 秒；繁忙 Δio_ticks 600ms / 2000ms。
	sda := second.Disks[0]
	if !sda.Tracked {
		t.Errorf("sda1 Tracked = false，期望 true")
	}
	if !approxEq(sda.ReadBps, float64(2000*512)/2) || !approxEq(sda.WriteBps, float64(4000*512)/2) {
		t.Errorf("sda1 速率 = %v/%v，期望 512000/1024000", sda.ReadBps, sda.WriteBps)
	}
	if !approxEq(sda.BusyPct, float64(1000-400)/2000*100) {
		t.Errorf("sda1 BusyPct = %v，期望 30", sda.BusyPct)
	}
	// LVM 逻辑卷经 dm-0 跟踪：Δ读 = 100 扇区 ×512 / 2 秒；Δ写 = 200 扇区 ×512 / 2 秒；繁忙 Δio_ticks 40ms / 2000ms。
	lv := second.Disks[1]
	if lv.Device != "mapper/vg-lv" || !lv.Tracked {
		t.Errorf("vg-lv = %+v，期望 Device = mapper/vg-lv、Tracked = true", lv)
	}
	if !approxEq(lv.ReadBps, float64(100*512)/2) || !approxEq(lv.WriteBps, float64(200*512)/2) {
		t.Errorf("vg-lv 速率 = %v/%v，期望 25600/51200", lv.ReadBps, lv.WriteBps)
	}
	if !approxEq(lv.BusyPct, float64(40)/2000*100) {
		t.Errorf("vg-lv BusyPct = %v，期望 2", lv.BusyPct)
	}
	if lv.Total != 0 || lv.Used != 0 {
		t.Errorf("vg-lv 容量 = %d/%d，假根下取不到容量，期望 0", lv.Total, lv.Used)
	}
}

// TestDetailSamplerMapperDevice 验证设备映射（LVM、加密卷）在各种挂载源写法下都能对上 diskstats：
// /dev/vg/lv（点分路径）与 /dev/dm-1（直接写 dm 名）；没有 /sys/block 信息时退回不跟踪。
func TestDetailSamplerMapperDevice(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()

	// vg/lv 写法对应卷名 vg-lv（LVM 的 / 换成 -）；/dev/dm-1 直接就是 diskstats 的名字。
	writeMetricFixture(t, root, "sys/block/dm-2/dm/name", "vg-lv\n")
	writeMetricFixture(t, root, "proc/mounts",
		"/dev/vg/lv /mnt/lv ext4 rw 0 0\n"+
			"/dev/dm-1 /mnt/direct ext4 rw 0 0\n")
	writeMetricFixture(t, root, "proc/diskstats",
		" 253       2 dm-2 10 0 100 10 5 0 200 20 0 40 80 0 0 0 0 0 0 0\n"+
			" 253       1 dm-1 20 0 200 20 10 0 400 40 0 80 160 0 0 0 0 0 0 0\n")
	first, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("first Sample: %v", err)
	}
	lv, ok := findDisk(first.Disks, "/mnt/lv")
	if !ok || !lv.Tracked || lv.Device != "vg/lv" {
		t.Errorf("/mnt/lv = %+v，期望 Device = vg/lv 且 Tracked = true", lv)
	}
	direct, ok := findDisk(first.Disks, "/mnt/direct")
	if !ok || !direct.Tracked || direct.Device != "dm-1" {
		t.Errorf("/mnt/direct = %+v，期望 Device = dm-1 且 Tracked = true", direct)
	}

	// 没有 /sys/block 下的 dm/name 信息时，映射设备退回不跟踪（保持原有行为）。
	root2 := t.TempDir()
	s2 := NewDetailSampler(Options{Root: root2, Now: func() time.Time { return now }})
	writeMetricFixture(t, root2, "proc/mounts", "/dev/mapper/vg-lv /mnt/unknown ext4 rw 0 0\n")
	writeMetricFixture(t, root2, "proc/diskstats", " 253       0 dm-0 10 0 100 10 5 0 200 20 0 40 80 0 0 0 0 0 0 0\n")
	d2, err := s2.Sample(ctx)
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	unk, ok := findDisk(d2.Disks, "/mnt/unknown")
	if !ok || unk.Tracked || unk.ReadBps != 0 || unk.WriteBps != 0 || unk.BusyPct != 0 {
		t.Errorf("未知映射设备 = %+v，期望 Tracked = false 且速率为 0", unk)
	}
}

// TestDetailSamplerNetworkVirtual 验证网卡的虚拟标志：/sys/class/net/<name>/device 条目存在的是物理网卡，
// 不存在的是虚拟接口（docker0、veth、br-*、tailscale0 等）。容器、网桥、VPN 的流量与物理网卡重复
// （一次容器间流量同时出现在两张 veth 与网桥上），前端只把物理网卡的流量计入合计，所以需要这个标志。
func TestDetailSamplerNetworkVirtual(t *testing.T) {
	root := t.TempDir()
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return time.Unix(1700000000, 0) }})
	// eth0 有 device 条目（物理）；docker0 目录存在但没有 device 条目（虚拟）。
	if err := os.MkdirAll(filepath.Join(root, "sys", "class", "net", "eth0", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sys", "class", "net", "docker0"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeMetricFixture(t, root, "proc/net/dev",
		"Inter-|   Receive                                                |  Transmit\n"+
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"+
			"    lo:       0       0    0    0    0     0          0         0        0       0    0    0    0     0          0         0\n"+
			"  docker0:    3000      10    0    0    0     0          0         0     4000      10    0    0    0     0          0         0\n"+
			"    eth0:    1000      10    0    0    0     0          0         0     2000      10    0    0    0     0          0         0\n")
	d, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if len(d.Networks) != 2 {
		t.Fatalf("Networks = %+v，期望 eth0 与 docker0（lo 仍被跳过）", d.Networks)
	}
	if eth0 := findNIC(t, d.Networks, "eth0"); eth0.Virtual {
		t.Errorf("eth0.Virtual = true，期望 false（/sys/class/net/eth0/device 存在）")
	}
	if docker0 := findNIC(t, d.Networks, "docker0"); !docker0.Virtual {
		t.Errorf("docker0.Virtual = false，期望 true（/sys/class/net/docker0/device 不存在）")
	}
}

// TestDetailSamplerBusyPctCapped 验证繁忙占比的上限：多队列或设备映射（dm/md）设备的 io_ticks 是各队列
// 在途请求时间的累加，两次采样之间的增量可能超过墙钟时间，按公式会算出超过 100 的值；繁忙程度的上限应是 100。
// 读写速率不受影响，仍按扇区差分计算。
func TestDetailSamplerBusyPctCapped(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()
	writeMetricFixture(t, root, "proc/mounts", "/dev/sda1 /mnt/data ext4 rw 0 0\n")
	// 字段（0 起始）：2=name 5=读扇区 9=写扇区 12=io_ticks(ms)。
	writeMetricFixture(t, root, "proc/diskstats",
		"   8       1 sda1 100 0 1000 100 50 0 2000 200 0 400 800 0 0 0 0 0 0 0\n")
	if _, err := s.Sample(ctx); err != nil {
		t.Fatalf("first Sample: %v", err)
	}

	// 2 秒后：Δio_ticks = 3000 ms，超过 2000 ms 的墙钟时间，按公式 BusyPct = 150。
	writeMetricFixture(t, root, "proc/diskstats",
		"   8       1 sda1 200 0 2000 200 60 0 3000 300 0 3400 1600 0 0 0 0 0 0 0\n")
	now = now.Add(2 * time.Second)
	second, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	if len(second.Disks) != 1 || second.Disks[0].Device != "sda1" {
		t.Fatalf("Disks = %+v，期望只有 sda1", second.Disks)
	}
	disk := second.Disks[0]
	if !disk.Tracked {
		t.Errorf("Tracked = false，期望 true")
	}
	// 读写扇区各增 1000，×512 / 2 秒。
	if !approxEq(disk.ReadBps, 256000) || !approxEq(disk.WriteBps, 256000) {
		t.Errorf("速率 = %v/%v，期望 256000/256000（上限只影响繁忙占比）", disk.ReadBps, disk.WriteBps)
	}
	if !approxEq(disk.BusyPct, 100) {
		t.Errorf("BusyPct = %v，期望截断到上限 100（按公式为 150）", disk.BusyPct)
	}
}

// TestDetailSamplerBaseline 验证基线规则：首次采样 RatesValid = false 且速率为 0；第二次为 true；
// 距上次采样超过 30 秒再次为 false，并且下一次请求恢复正常。
func TestDetailSamplerBaseline(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()
	netDev := func(rx, tx string) string {
		return "Inter-|   Receive                                                |  Transmit\n" +
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
			"  eth0: " + rx + " 10 0 0 0 0 0 0 " + tx + " 10 0 0 0 0 0 0\n"
	}
	stat := func(user, idle string) string { return "cpu  " + user + " 0 0 " + idle + " 0 0 0 0\n" }

	writeMetricFixture(t, root, "proc/stat", stat("100", "800"))
	writeMetricFixture(t, root, "proc/net/dev", netDev("1000", "1000"))
	first, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("first Sample: %v", err)
	}
	if first.RatesValid || first.CPUTimes.Usage != 0 || first.Networks[0].Receive != 0 || first.Networks[0].Transmit != 0 {
		t.Errorf("首次 = RatesValid %v, CPU %v, net %+v；期望 RatesValid = false 且速率为 0", first.RatesValid, first.CPUTimes.Usage, first.Networks[0])
	}

	writeMetricFixture(t, root, "proc/stat", stat("150", "850"))
	writeMetricFixture(t, root, "proc/net/dev", netDev("3000", "4000"))
	now = now.Add(2 * time.Second)
	second, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	if !second.RatesValid || second.CPUTimes.Usage == 0 || second.Networks[0].Receive == 0 || second.Networks[0].Transmit == 0 {
		t.Errorf("第二次 = RatesValid %v, CPU %v, net %+v；期望 RatesValid = true 且速率非 0", second.RatesValid, second.CPUTimes.Usage, second.Networks[0])
	}

	// 时钟拨到 31 秒后：基线失效，速率为 0。
	writeMetricFixture(t, root, "proc/stat", stat("200", "900"))
	writeMetricFixture(t, root, "proc/net/dev", netDev("5000", "6000"))
	now = now.Add(31 * time.Second)
	third, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("third Sample: %v", err)
	}
	if third.RatesValid || third.CPUTimes.Usage != 0 || third.Networks[0].Receive != 0 || third.Networks[0].Transmit != 0 {
		t.Errorf("31 秒后 = RatesValid %v, CPU %v, net %+v；期望 RatesValid = false 且速率为 0", third.RatesValid, third.CPUTimes.Usage, third.Networks[0])
	}

	// 失效的那次已经重新建立基线：下一次请求恢复正常。
	writeMetricFixture(t, root, "proc/stat", stat("250", "950"))
	writeMetricFixture(t, root, "proc/net/dev", netDev("7000", "8000"))
	now = now.Add(2 * time.Second)
	fourth, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("fourth Sample: %v", err)
	}
	if !fourth.RatesValid || fourth.CPUTimes.Usage == 0 || fourth.Networks[0].Receive == 0 || fourth.Networks[0].Transmit == 0 {
		t.Errorf("恢复后 = RatesValid %v, CPU %v, net %+v；期望 RatesValid = true 且速率非 0", fourth.RatesValid, fourth.CPUTimes.Usage, fourth.Networks[0])
	}

	// 时钟正好 30 秒：未超过阈值，基线仍有效。
	now = now.Add(30 * time.Second)
	fifth, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("fifth Sample: %v", err)
	}
	if !fifth.RatesValid {
		t.Errorf("30 秒后 RatesValid = false，期望 true（阈值是「超过 30 秒」）")
	}
}

// fixtureProcUID 返回假根下进程目录 owner 的 uid（/proc 的约定：进程目录属主即进程属主）。
func fixtureProcUID(t *testing.T, root string, pid int) uint32 {
	t.Helper()
	info, err := os.Stat(filepath.Join(root, "proc", strconv.Itoa(pid)))
	if err != nil {
		t.Fatalf("stat proc/%d: %v", pid, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("proc/%d 的 FileInfo.Sys 不是 *syscall.Stat_t", pid)
	}
	return st.Uid
}

// TestDetailSamplerProcesses 验证进程列表：名字含空格与括号、PID、状态、CPU 占比、内存、IO 速率、
// 缺少 io 文件、遍历中消失的进程、首次 Valid = false、用户名查找与缓存；进程 CPU 之和约等于同区间总使用率。
func TestDetailSamplerProcesses(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()
	pageSize := uint64(os.Getpagesize())

	// 进程：systemd（含 io）、sd-pam（名字含括号与连字符）、Worker Pool（含空格）、a)b（名字含右括号）、
	// noio（没有 io 文件）、gone（第二次前消失）；另有一个没有 stat 的空目录与非数字目录，都应被跳过。
	writeProcFixture(t, root, 1, "systemd", "S", 100, 50, 300, procIOContent(3000, 4000))
	writeProcFixture(t, root, 42, "sd-pam", "S", 10, 5, 50, procIOContent(100, 200))
	writeProcFixture(t, root, 100, "Worker Pool", "R", 30, 20, 120, procIOContent(0, 0))
	writeProcFixture(t, root, 150, "a)b", "D", 3, 2, 7, procIOContent(10, 20))
	writeProcFixture(t, root, 200, "noio", "S", 0, 0, 10, "")
	writeProcFixture(t, root, 300, "gone", "Z", 0, 0, 1, procIOContent(500, 500))
	for _, dir := range []string{"proc/301", "proc/sys"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeMetricFixture(t, root, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")

	// 用户名查找替换为固定值，并记录传入的 uid。
	ownerUID := fixtureProcUID(t, root, 1)
	var asked []uint32
	s.lookupUser = func(uid uint32) (string, error) {
		asked = append(asked, uid)
		return "tester", nil
	}

	// Sample 也在同一时刻先建立基线，稍后用它与 Processes 对比同一区间的总使用率。
	if _, err := s.Sample(ctx); err != nil {
		t.Fatalf("first Sample: %v", err)
	}
	first, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("first Processes: %v", err)
	}
	if first.Valid {
		t.Errorf("首次 Valid = true，期望 false")
	}
	wantPIDs := []int32{1, 42, 100, 150, 200, 300}
	if len(first.Processes) != len(wantPIDs) {
		t.Fatalf("首次进程数 = %d，期望 %d：%+v", len(first.Processes), len(wantPIDs), first.Processes)
	}
	for i, p := range first.Processes {
		if p.PID != wantPIDs[i] {
			t.Errorf("首次第 %d 个 PID = %d，期望 %d（按 PID 升序，空目录与非数字目录跳过）", i, p.PID, wantPIDs[i])
		}
		if p.CPU != 0 || p.ReadBps != 0 || p.WriteBps != 0 {
			t.Errorf("首次 pid %d 速率 = %v/%v/%v，期望全 0", p.PID, p.CPU, p.ReadBps, p.WriteBps)
		}
	}
	if p := first.Processes[0]; p.Name != "systemd" || p.State != "S" || p.Memory != 300*pageSize {
		t.Errorf("首次 pid 1 = %+v，期望 Name = systemd、State = S、Memory = rss × 页大小", p)
	}
	if p := first.Processes[1]; p.Name != "sd-pam" || p.State != "S" || p.Memory != 50*pageSize {
		t.Errorf("首次 pid 42 = %+v，期望 Name = sd-pam（以最后一个 ) 为界）", p)
	}
	if p := first.Processes[2]; p.Name != "Worker Pool" || p.State != "R" || p.Memory != 120*pageSize {
		t.Errorf("首次 pid 100 = %+v，期望 Name = Worker Pool（含空格）、State = R", p)
	}
	if p := first.Processes[3]; p.Name != "a)b" || p.State != "D" {
		t.Errorf("首次 pid 150 = %+v，期望 Name = a)b（名字内含右括号）、State = D", p)
	}
	for _, p := range first.Processes {
		if p.User != "tester" {
			t.Errorf("首次 pid %d User = %q，期望 tester", p.PID, p.User)
		}
	}
	// 所有进程目录 owner 相同：查一次后命中缓存。
	if len(asked) != 1 || asked[0] != ownerUID {
		t.Errorf("用户名查找传入的 uid = %v，期望恰好一次且为目录 owner 的 %d", asked, ownerUID)
	}

	// gone 在第二次采样前消失。
	if err := os.RemoveAll(filepath.Join(root, "proc", "300")); err != nil {
		t.Fatal(err)
	}
	// /proc/stat：Δtotal = 100，Δidle = 50，总使用率 50%。各进程 tick 增量之和也是 50：
	// systemd 20 + sd-pam 5 + Worker Pool 25 + a)b 0 + noio 0。
	writeMetricFixture(t, root, "proc/stat", "cpu  130 0 120 850 0 0 0 0 0 0\n")
	writeProcFixture(t, root, 1, "systemd", "S", 110, 60, 310, procIOContent(5000, 9000))
	writeProcFixture(t, root, 42, "sd-pam", "S", 15, 5, 50, procIOContent(300, 400))
	writeProcFixture(t, root, 100, "Worker Pool", "S", 45, 30, 120, procIOContent(0, 0))
	writeProcFixture(t, root, 150, "a)b", "S", 3, 2, 7, procIOContent(10, 20))
	writeProcFixture(t, root, 200, "noio", "R", 0, 0, 10, "")
	now = now.Add(2 * time.Second)

	// 先取同一区间的总使用率：Sample 与 Processes 各自保存基线，互不影响。
	summary, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	second, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("second Processes: %v", err)
	}
	if !second.Valid {
		t.Fatalf("第二次 Valid = false，期望 true")
	}
	// gone 已消失，其余进程按 PID 升序。
	wantPIDs = []int32{1, 42, 100, 150, 200}
	if len(second.Processes) != len(wantPIDs) {
		t.Fatalf("第二次进程数 = %d，期望 %d：%+v", len(second.Processes), len(wantPIDs), second.Processes)
	}
	// CPU = Δ(utime+stime) / Δtotal × 100：systemd 20、sd-pam 5、Worker Pool 25、a)b 0、noio 0。
	wantCPU := map[int32]float64{1: 20, 42: 5, 100: 25, 150: 0, 200: 0}
	var sum float64
	for i, p := range second.Processes {
		if p.PID != wantPIDs[i] {
			t.Errorf("第二次第 %d 个 PID = %d，期望 %d", i, p.PID, wantPIDs[i])
		}
		if !approxEq(p.CPU, wantCPU[p.PID]) {
			t.Errorf("第二次 pid %d CPU = %v，期望 %v", p.PID, p.CPU, wantCPU[p.PID])
		}
		sum += p.CPU
		if p.User != "tester" {
			t.Errorf("第二次 pid %d User = %q，期望 tester", p.PID, p.User)
		}
	}
	// 全部进程 CPU 之和约等于同区间总使用率。
	if !approxEq(sum, 50) || !approxEq(summary.CPUTimes.Usage, 50) {
		t.Errorf("进程 CPU 之和 = %v，总使用率 = %v，期望两者都约等于 50", sum, summary.CPUTimes.Usage)
	}
	byPID := map[int32]Process{}
	for _, p := range second.Processes {
		byPID[p.PID] = p
	}
	if p := byPID[1]; !approxEq(p.ReadBps, float64(5000-3000)/2) || !approxEq(p.WriteBps, float64(9000-4000)/2) || p.Memory != 310*pageSize {
		t.Errorf("第二次 pid 1 = %+v，期望 ReadBps 1000、WriteBps 2500、Memory 跟随 rss", p)
	}
	if p := byPID[42]; !approxEq(p.ReadBps, 100) || !approxEq(p.WriteBps, 100) {
		t.Errorf("第二次 pid 42 = %+v，期望 ReadBps 100、WriteBps 100", p)
	}
	if p := byPID[100]; p.ReadBps != 0 || p.WriteBps != 0 {
		t.Errorf("第二次 pid 100 = %+v，期望 IO 无变化时速率为 0", p)
	}
	if p := byPID[200]; p.ReadBps != 0 || p.WriteBps != 0 || p.State != "R" {
		t.Errorf("第二次 pid 200 = %+v，期望缺少 io 文件时速率为 0 且不报错、State = R", p)
	}
	// 缓存持续命中：第二次没有再查用户名。
	if len(asked) != 1 {
		t.Errorf("第二次采样后用户名查找次数 = %d，期望仍为 1（缓存）", len(asked))
	}
}

// TestDetailSamplerProcessUserFallback 验证用户名查不到时显示数字字符串，且同样被缓存。
func TestDetailSamplerProcessUserFallback(t *testing.T) {
	root := t.TempDir()
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return time.Unix(1700000000, 0) }})
	writeProcFixture(t, root, 7, "init", "S", 1, 1, 1, "")
	calls := 0
	s.lookupUser = func(uid uint32) (string, error) {
		calls++
		return "", syscall.ENOENT
	}
	ownerUID := fixtureProcUID(t, root, 7)
	want := strconv.FormatUint(uint64(ownerUID), 10)
	for i := 0; i < 2; i++ {
		list, err := s.Processes(context.Background())
		if err != nil {
			t.Fatalf("Processes #%d: %v", i+1, err)
		}
		if len(list.Processes) != 1 || list.Processes[0].User != want {
			t.Errorf("第 %d 次进程 = %+v，期望 User = %q（查不到时显示数字）", i+1, list.Processes, want)
		}
	}
	if calls != 1 {
		t.Errorf("用户名查找次数 = %d，期望 1（查不到的结果也缓存）", calls)
	}
}

// TestDetailSamplerProcessesThrottle 验证节流：同一秒内连续调用两次，第二次不重新读 /proc；
// 间隔 1 秒以上则重新采样。
func TestDetailSamplerProcessesThrottle(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1700000000, 0)
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return now }})
	ctx := context.Background()
	writeMetricFixture(t, root, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	writeProcFixture(t, root, 1, "init", "S", 1, 1, 1, "")

	first, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("first Processes: %v", err)
	}
	if len(first.Processes) != 1 {
		t.Fatalf("首次进程数 = %d，期望 1", len(first.Processes))
	}

	// 半秒后再调用：期间新增的进程 2 与改名后的进程 1 都不应出现在结果里。
	writeProcFixture(t, root, 1, "renamed", "R", 999, 999, 999, procIOContent(1, 1))
	writeProcFixture(t, root, 2, "new", "S", 1, 1, 1, "")
	now = now.Add(500 * time.Millisecond)
	cached, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("throttled Processes: %v", err)
	}
	if len(cached.Processes) != 1 || cached.Processes[0].Name != "init" || cached.Processes[0].State != "S" || cached.Valid != first.Valid {
		t.Errorf("节流返回 = %+v，期望与首次结果相同（未重新读 /proc）", cached)
	}
	// 返回的是副本：调用方修改上一次的结果，不应污染之后节流返回的内容。
	cached.Processes[0].Name = "mutated"
	again, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("throttled again: %v", err)
	}
	if len(again.Processes) != 1 || again.Processes[0].Name != "init" {
		t.Errorf("节流再次返回 = %+v，期望仍是未改动的 init（返回值应为副本）", again.Processes)
	}

	// 满 1 秒后：重新采样，看到新进程名与新增进程。
	now = now.Add(500 * time.Millisecond)
	refreshed, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("refreshed Processes: %v", err)
	}
	if len(refreshed.Processes) != 2 || refreshed.Processes[0].Name != "renamed" || refreshed.Processes[1].PID != 2 {
		t.Errorf("1 秒后返回 = %+v，期望重新采样看到 renamed 与 pid 2", refreshed.Processes)
	}
}

// TestDetailSamplerMissingFiles 验证根目录下什么都没有时，Sample 与 Processes 都不返回错误，
// 返回零值与空切片（切片不为 nil，JSON 为 []）。
func TestDetailSamplerMissingFiles(t *testing.T) {
	now := time.Unix(100, 0)
	s := NewDetailSampler(Options{Root: t.TempDir(), Now: func() time.Time { return now }})
	ctx := context.Background()
	d, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if d.Disks == nil || len(d.Disks) != 0 {
		t.Errorf("Disks = %#v, want empty non-nil slice", d.Disks)
	}
	if d.Networks == nil || len(d.Networks) != 0 {
		t.Errorf("Networks = %#v, want empty non-nil slice", d.Networks)
	}
	if d.Temperatures == nil || len(d.Temperatures) != 0 {
		t.Errorf("Temperatures = %#v, want empty non-nil slice", d.Temperatures)
	}
	if d.Mem != (Memory{}) || d.CPUTimes != (CPUTimes{}) || d.CPU != (CPUInfo{}) || d.UptimeSec != 0 || d.Load1 != 0 || d.Load5 != 0 || d.Load15 != 0 {
		t.Errorf("空根目录下应为零值，实际 %+v", d)
	}
	if d.RatesValid {
		t.Errorf("首次 RatesValid = true，期望 false")
	}
	// 第二次仍然不报错，且时间基线正常建立（没有数据源，速率自然为 0）。
	now = now.Add(2 * time.Second)
	d2, err := s.Sample(ctx)
	if err != nil {
		t.Fatalf("second Sample: %v", err)
	}
	if !d2.RatesValid || d2.CPUTimes != (CPUTimes{}) {
		t.Errorf("第二次 = RatesValid %v, CPUTimes %+v；期望 RatesValid = true、速率为 0", d2.RatesValid, d2.CPUTimes)
	}

	list, err := s.Processes(ctx)
	if err != nil {
		t.Fatalf("Processes: %v", err)
	}
	if list.Processes == nil || len(list.Processes) != 0 {
		t.Errorf("Processes = %#v, want empty non-nil slice", list.Processes)
	}
	if list.Valid {
		t.Errorf("首次 Valid = true，期望 false")
	}
}

// TestDetailSamplerContextCanceled 验证 ctx 已取消时两个方法返回 ctx 的错误而不采样。
func TestDetailSamplerContextCanceled(t *testing.T) {
	root := t.TempDir()
	writeMetricFixture(t, root, "proc/meminfo", "MemTotal: 1 kB\n")
	s := NewDetailSampler(Options{Root: root, Now: func() time.Time { return time.Unix(100, 0) }})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Sample(ctx); err != context.Canceled {
		t.Errorf("Sample err = %v，期望 context.Canceled", err)
	}
	if _, err := s.Processes(ctx); err != context.Canceled {
		t.Errorf("Processes err = %v，期望 context.Canceled", err)
	}
}
