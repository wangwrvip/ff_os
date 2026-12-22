package metrics

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Options 配置采样器；零值字段使用默认（Root="/"、Interval=2s、Now=time.Now）。
type Options struct {
	Root     string
	Interval time.Duration
	Now      func() time.Time
}

// cpuSample 保存 /proc/stat 第一行的累计 tick，用于计算相邻采样差。
type cpuSample struct {
	total uint64
	idle  uint64
}

// diskSample 保存 /proc/diskstats 中某设备的累计读写扇区数。
type diskSample struct {
	readSectors  uint64
	writeSectors uint64
}

// netSample 保存 /proc/net/dev 中某网卡的累计收发字节数。
type netSample struct {
	rx uint64
	tx uint64
}

// Collector 采集主机状态；内部保存上一次采样用于计算 CPU 使用率与磁盘/网络速率。
// Snapshot 与 Start 可并发调用，内部通过互斥锁串行化采样与基线更新。
type Collector struct {
	root     string
	interval time.Duration
	now      func() time.Time

	intervalCh chan struct{}

	mu       sync.Mutex
	prevCPU  *cpuSample
	prevDisk map[string]diskSample
	prevNet  map[string]netSample
	prevAt   time.Time
	hasPrev  bool
}

// NewCollector 构造采样器并填充默认值。
func NewCollector(opts Options) *Collector {
	root := opts.Root
	if root == "" {
		root = "/"
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Collector{
		root:       root,
		interval:   interval,
		now:        now,
		intervalCh: make(chan struct{}, 1),
		prevDisk:   make(map[string]diskSample),
		prevNet:    make(map[string]netSample),
	}
}

// hostPath 把系统绝对路径映射到 Root 前缀下（用于读取 fixture 或真实根）。
func (c *Collector) hostPath(abs string) string {
	if c.root == "" || c.root == "/" {
		return abs
	}
	return filepath.Join(c.root, abs)
}

// Interval 返回当前采样间隔。
func (c *Collector) Interval() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.interval
}

// SetInterval 运行期更新采样间隔（用于设置项热更新）；非正值忽略。
func (c *Collector) SetInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	c.interval = d
	c.mu.Unlock()
	select {
	case c.intervalCh <- struct{}{}:
	default:
	}
}

// Start 阻塞运行采样循环：启动时先采样一次建立基线（不发布），随后每 Interval
// 采样一次并调用 publish；设置项更新间隔时立即重置计时器；ctx 取消后返回。
func (c *Collector) Start(ctx context.Context, publish func(Snapshot)) {
	_, _ = c.Snapshot(ctx)
	timer := time.NewTimer(c.Interval())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.intervalCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(c.Interval())
		case <-timer.C:
			snap, err := c.Snapshot(ctx)
			if err == nil && publish != nil {
				publish(snap)
			}
			timer.Reset(c.Interval())
		}
	}
}

// Snapshot 现场计算一次完整快照。
// 第一次调用建立 CPU/磁盘/网络基线（对应速率为 0）；后续调用按 Now 差值计算速率。
// 缺失的可选文件/目录不会报错，对应字段保持 0 或空切片。
func (c *Collector) Snapshot(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	snap := Snapshot{
		Ts:           now.Unix(),
		Disks:        make([]DiskUsage, 0),
		Networks:     make([]NetUsage, 0),
		Temperatures: make([]Temperature, 0),
	}
	elapsed := c.interval.Seconds()
	if c.hasPrev {
		if d := now.Sub(c.prevAt).Seconds(); d > 0 {
			elapsed = d
		}
	}

	// CPU 使用率：1 - (idle+iowait 差值 / 总 tick 差值)。
	if fields, ok := firstLineFields(c.hostPath("/proc/stat")); ok && len(fields) >= 5 && fields[0] == "cpu" {
		var total, idle uint64
		for i := 1; i < len(fields) && i <= 8; i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				continue
			}
			total += v
			if i == 4 || i == 5 { // 第 4 列 idle，第 5 列 iowait
				idle += v
			}
		}
		if c.prevCPU != nil && total >= c.prevCPU.total && idle >= c.prevCPU.idle {
			totalDelta := total - c.prevCPU.total
			idleDelta := idle - c.prevCPU.idle
			if totalDelta > 0 {
				usage := (1 - float64(idleDelta)/float64(totalDelta)) * 100
				if usage < 0 {
					usage = 0
				}
				if usage > 100 {
					usage = 100
				}
				snap.CPUUsage = usage
			}
		}
		c.prevCPU = &cpuSample{total: total, idle: idle}
	}

	// 内存与交换分区。
	mem := readMeminfo(c.hostPath("/proc/meminfo"))
	memTotal := mem["MemTotal"]
	memAvailable, ok := mem["MemAvailable"]
	if !ok {
		memAvailable = mem["MemFree"] + mem["Buffers"] + mem["Cached"]
	}
	if memAvailable > memTotal {
		memAvailable = memTotal
	}
	snap.MemTotal = memTotal
	snap.MemAvailable = memAvailable
	snap.MemUsed = memTotal - memAvailable
	snap.SwapTotal = mem["SwapTotal"]
	swapFree := mem["SwapFree"]
	if snap.SwapTotal > swapFree {
		snap.SwapUsed = snap.SwapTotal - swapFree
	}

	// 负载、运行时长、进程数。
	snap.Load1, snap.Load5, snap.Load15 = readLoadavg(c.hostPath("/proc/loadavg"))
	snap.UptimeSec = readUptime(c.hostPath("/proc/uptime"))
	snap.ProcessCount = countProcesses(c.hostPath("/proc"))

	// 磁盘容量与速率。
	snap.Disks = c.collectDisks(elapsed)
	// 网络速率。
	snap.Networks = c.collectNetworks(elapsed)
	// 温度传感器。
	snap.Temperatures = readTemperatures(c.root)

	c.prevAt = now
	c.hasPrev = true
	return snap, nil
}

// firstLineFields 读取文件第一行并按空白切分；读取失败返回 false。
func firstLineFields(path string) ([]string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	lines := strings.SplitN(string(data), "\n", 2)
	fields := strings.Fields(lines[0])
	return fields, len(fields) > 0
}

// readMeminfo 解析 /proc/meminfo 为字节数映射（kB 单位自动乘以 1024）。
func readMeminfo(path string) map[string]uint64 {
	out := make(map[string]uint64)
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) >= 3 && strings.EqualFold(fields[2], "kB") {
			value *= 1024
		}
		out[key] = value
	}
	return out
}

// readLoadavg 读取 /proc/loadavg 前三列；缺失或非法返回 0。
func readLoadavg(path string) (float64, float64, float64) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return 0, 0, 0
	}
	var vals [3]float64
	for i := 0; i < 3; i++ {
		if v, err := strconv.ParseFloat(fields[i], 64); err == nil {
			vals[i] = v
		}
	}
	return vals[0], vals[1], vals[2]
}

// readUptime 读取 /proc/uptime 第一列（秒，浮点）并截断为整数秒。
func readUptime(path string) uint64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || seconds < 0 {
		return 0
	}
	return uint64(seconds)
}

// countProcesses 统计 /proc 下纯数字目录数量（进程数）。
func countProcesses(procDir string) int {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		numeric := name != ""
		for _, r := range name {
			if r < '0' || r > '9' {
				numeric = false
				break
			}
		}
		if numeric {
			count++
		}
	}
	return count
}

// isTrackedFSType 判断文件系统类型是否纳入磁盘容量统计（本地文件系统与 fuse.*）。
func isTrackedFSType(fsType string) bool {
	switch fsType {
	case "ext4", "ext3", "xfs", "btrfs", "vfat", "ntfs":
		return true
	}
	return strings.HasPrefix(fsType, "fuse")
}

// parseDiskstats 解析 /proc/diskstats：key=设备名，value=累计读写扇区数。
// 字段（0 起始）：2=name、5=sectors read、9=sectors written。
func parseDiskstats(path string) map[string]diskSample {
	out := make(map[string]diskSample)
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		readSectors, err1 := strconv.ParseUint(fields[5], 10, 64)
		writeSectors, err2 := strconv.ParseUint(fields[9], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out[fields[2]] = diskSample{readSectors: readSectors, writeSectors: writeSectors}
	}
	return out
}

// collectDisks 根据 /proc/mounts 过滤本地文件系统，statfs 计算容量并按 diskstats 差值计算速率。
func (c *Collector) collectDisks(elapsed float64) []DiskUsage {
	disks := make([]DiskUsage, 0)
	data, err := os.ReadFile(c.hostPath("/proc/mounts"))
	if err != nil {
		c.prevDisk = make(map[string]diskSample)
		return disks
	}
	stats := parseDiskstats(c.hostPath("/proc/diskstats"))
	nextPrev := make(map[string]diskSample)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		device, mount, fsType := fields[0], fields[1], fields[2]
		if !isTrackedFSType(fsType) {
			continue
		}
		name := strings.TrimPrefix(device, "/dev/")
		item := DiskUsage{Device: name, Mount: mount}
		// 模拟根（Root != "/"）下优先对 fixture 内的挂载点做 statfs，不存在时回退真实路径。
		statPath := mount
		if c.root != "" && c.root != "/" {
			candidate := c.hostPath(mount)
			if _, statErr := os.Stat(candidate); statErr == nil {
				statPath = candidate
			}
		}
		var st unix.Statfs_t
		if err := unix.Statfs(statPath, &st); err == nil && st.Blocks > 0 && st.Bsize > 0 {
			item.Total = uint64(st.Blocks) * uint64(st.Bsize)
			item.Used = uint64(st.Blocks-st.Bfree) * uint64(st.Bsize)
		}
		if sample, ok := stats[name]; ok {
			if prev, hasPrev := c.prevDisk[name]; hasPrev {
				if sample.readSectors >= prev.readSectors {
					item.ReadBps = float64(sample.readSectors-prev.readSectors) * 512 / elapsed
				}
				if sample.writeSectors >= prev.writeSectors {
					item.WriteBps = float64(sample.writeSectors-prev.writeSectors) * 512 / elapsed
				}
			}
			nextPrev[name] = sample
		}
		disks = append(disks, item)
	}
	c.prevDisk = nextPrev
	sort.Slice(disks, func(i, j int) bool {
		if disks[i].Mount != disks[j].Mount {
			return disks[i].Mount < disks[j].Mount
		}
		return disks[i].Device < disks[j].Device
	})
	return disks
}

// collectNetworks 解析 /proc/net/dev 并用相邻采样差值计算收发速率。
func (c *Collector) collectNetworks(elapsed float64) []NetUsage {
	networks := make([]NetUsage, 0)
	data, err := os.ReadFile(c.hostPath("/proc/net/dev"))
	if err != nil {
		c.prevNet = make(map[string]netSample)
		return networks
	}
	nextPrev := make(map[string]netSample)
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" || strings.ContainsAny(name, "|") || strings.EqualFold(name, "face") {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		item := NetUsage{Name: name}
		if prev, ok := c.prevNet[name]; ok {
			if rx >= prev.rx {
				item.RxBps = float64(rx-prev.rx) / elapsed
			}
			if tx >= prev.tx {
				item.TxBps = float64(tx-prev.tx) / elapsed
			}
		}
		nextPrev[name] = netSample{rx: rx, tx: tx}
		networks = append(networks, item)
	}
	c.prevNet = nextPrev
	sort.Slice(networks, func(i, j int) bool { return networks[i].Name < networks[j].Name })
	return networks
}

// readTemperatures 读取 /sys/class/thermal/thermal_zone*/temp（毫摄氏度 ÷1000）。
func readTemperatures(root string) []Temperature {
	readings := make([]Temperature, 0)
	pattern := filepath.Join(root, "/sys/class/thermal/thermal_zone*/temp")
	if root == "" || root == "/" {
		pattern = "/sys/class/thermal/thermal_zone*/temp"
	}
	files, _ := filepath.Glob(pattern)
	sort.Strings(files)
	for _, tempFile := range files {
		data, err := os.ReadFile(tempFile)
		if err != nil {
			continue
		}
		milli, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
		if err != nil {
			continue
		}
		dir := filepath.Dir(tempFile)
		name := strings.TrimSpace(readTextFile(filepath.Join(dir, "type")))
		if name == "" {
			name = filepath.Base(dir)
		}
		readings = append(readings, Temperature{Name: name, Celsius: float64(milli) / 1000})
	}
	sort.Slice(readings, func(i, j int) bool { return readings[i].Name < readings[j].Name })
	return readings
}

// readTextFile 读取文本文件并返回内容；失败返回空串。
func readTextFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}
