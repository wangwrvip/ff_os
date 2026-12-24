package metrics

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// 资源管理器采样器的两个时间阈值。
const (
	// baselineMaxAge 是基线的最长有效时间（秒数由 baselineWindow 换算）：距上次采样超过它，
	// 两次累计值的差已不能代表「当前」速率，按无基线处理（速率为 0，本次累计值成为新基线）。
	baselineMaxAge = 30 * time.Second
	// processesMinInterval 是进程列表两次真实遍历 /proc 之间的最短间隔：不足它直接返回上次结果，
	// 避免高频请求反复遍历 /proc。
	processesMinInterval = time.Second
)

// CPUInfo 描述 CPU 型号与拓扑，只在首次采样时读取一次并缓存。属于只读的系统静态信息，不持久化。
type CPUInfo struct {
	// Model 是 CPU 型号：依次取 /proc/cpuinfo 的 model name、Hardware、Processor，都没有为空串。
	Model string `json:"model"`
	// Sockets 是物理插槽（封装）数：physical id 去重后的个数，取不到为 0。
	Sockets int `json:"sockets"`
	// Cores 是物理核心数：各物理插槽的 cpu cores 之和（同一插槽的超线程条目只算一次）；为 0（ARM 常见）时等于 Threads。
	Cores int `json:"cores"`
	// Threads 是逻辑 CPU 数：processor 条目数。
	Threads int `json:"threads"`
}

// CPUTimes 是相邻两次采样之间 CPU 时间在各类别上的占比，取值 0～100。
// Usage 是 User、System、IOWait、Other 四项之和，即「占全机 CPU 能力的百分比」。
type CPUTimes struct {
	Usage  float64 `json:"usage"`
	User   float64 `json:"user"`
	System float64 `json:"system"`
	IOWait float64 `json:"iowait"`
	Other  float64 `json:"other"`
}

// Memory 是以字节计的内存与交换分区视图（/proc/meminfo 的 kB 已乘 1024）。
type Memory struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Free      uint64 `json:"free"`
	Available uint64 `json:"available"`
	Cached    uint64 `json:"cached"`
	Buffers   uint64 `json:"buffers"`
	SwapTotal uint64 `json:"swapTotal"`
	SwapUsed  uint64 `json:"swapUsed"`
	SwapFree  uint64 `json:"swapFree"`
}

// Disk 描述一个被跟踪的文件系统挂载点：容量（字节）、读写速率（字节/秒）与繁忙占比（0～100）。
type Disk struct {
	Device string `json:"device"`
	Mount  string `json:"mount"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
	// ReadBps、WriteBps、BusyPct 由 /proc/diskstats 差分得到；Tracked 为 false 时三者恒为 0。
	ReadBps  float64 `json:"readBps"`
	WriteBps float64 `json:"writeBps"`
	BusyPct  float64 `json:"busyPct"`
	// Tracked 表示能在 /proc/diskstats 中找到该挂载点对应的设备并算出速率。
	// 普通分区按去掉 /dev/ 前缀后的同名设备查找；LVM、加密卷等设备映射在 diskstats 中叫 dm-N，
	// 经 /sys/block/<dm-N>/dm/name 里的卷名对上挂载源（/dev/mapper/<卷名>、/dev/<vg>/<lv> 或直接 /dev/dm-N），
	// 对不上时保持不跟踪。
	Tracked bool `json:"tracked"`
}

// NIC 描述一张网卡（不含回环 lo）：收发速率（字节/秒）、累计收发字节数与是否为虚拟接口。
type NIC struct {
	Name     string  `json:"name"`
	Receive  float64 `json:"receive"`
	Transmit float64 `json:"transmit"`
	RxBytes  uint64  `json:"rxBytes"`
	TxBytes  uint64  `json:"txBytes"`
	// Virtual 为 true 表示虚拟接口（docker0、veth、br-*、tailscale0 等）。容器、网桥、VPN 的流量与物理网卡重复
	// （一次容器间流量同时出现在两张 veth 与网桥上），前端只把物理网卡的流量计入「网络合计」。
	// 判定依据：/sys/class/net/<name>/device 条目存在的是物理网卡，不存在的是虚拟接口。
	Virtual bool `json:"virtual"`
}

// Detail 是资源管理器「性能」页一次按需采样的完整结果，直接作为 /api/v1/resmon/summary 的 JSON。
type Detail struct {
	Hostname     string        `json:"hostname"`
	UptimeSec    uint64        `json:"uptimeSec"`
	RatesValid   bool          `json:"ratesValid"`
	CPU          CPUInfo       `json:"cpu"`
	CPUTimes     CPUTimes      `json:"cpuTimes"`
	Load1        float64       `json:"load1"`
	Load5        float64       `json:"load5"`
	Load15       float64       `json:"load15"`
	Mem          Memory        `json:"mem"`
	Disks        []Disk        `json:"disks"`
	Networks     []NIC         `json:"networks"`
	Temperatures []Temperature `json:"temperatures"`
}

// Process 描述一个进程在资源管理器「进程」页里的一行。只包含可执行文件名，不含命令行参数。
type Process struct {
	PID int32 `json:"pid"`
	// Name 是 /proc/<pid>/stat 里的 comm（可执行文件名，最长 15 字符，可能含空格与括号）。
	Name string `json:"name"`
	// User 是进程属主的用户名（来自进程目录的 owner uid）；查不到时为 uid 的十进制字符串。
	User string `json:"user"`
	// State 原样返回 /proc/<pid>/stat 的 state 字段：R/S/D/T/T/t/Z/X/I 等。
	State string `json:"state"`
	// CPU 是该进程占全机 CPU 能力的百分比：Δ(utime+stime) / Δtotal × 100，全部进程之和约等于 CPUTimes.Usage。
	CPU float64 `json:"cpu"`
	// Memory 是常驻内存（rss 页数 × 页大小），单位字节。
	Memory uint64 `json:"memory"`
	// ReadBps、WriteBps 来自 /proc/<pid>/io 的 read_bytes 与 write_bytes 差分；读不到或上一次读不到时为 0。
	ReadBps  float64 `json:"readBps"`
	WriteBps float64 `json:"writeBps"`
}

// ProcessList 是 /api/v1/resmon/processes 的 JSON：进程列表与基线是否有效。
type ProcessList struct {
	// Valid 的含义与 Detail.RatesValid 相同：false 表示本次没有可用基线，速率与占比字段应显示为「—」而不是 0。
	Valid bool `json:"valid"`
	// Processes 按 PID 升序；没有进程时为空切片（JSON 为 []）。
	Processes []Process `json:"processes"`
}

// DetailSampler 是资源管理器的按需采样器：只在 Sample 与 Processes 被调用时读取 /proc 与 /sys，
// 不启动后台协程，没有全局状态。两个方法各自保存上一次的累计值与时间用于差分，互不影响；
// 由同一把互斥锁串行化采样与基线更新，可并发调用。
type DetailSampler struct {
	// root 是 /proc 与 /sys 所在的根目录：生产环境为 "/"，测试指向一个假的目录树。
	root string
	// now 返回当前时间，测试可替换以控制差分的时间差与基线失效。
	now func() time.Time
	// lookupUser 把 uid 换成用户名，查不到时返回错误；默认 lookupUserName，测试可替换。
	lookupUser func(uid uint32) (string, error)

	mu sync.Mutex
	// cpuInfoReady 为 true 后不再读取 /proc/cpuinfo：型号与拓扑在运行期不会变化。
	cpuInfo      CPUInfo
	cpuInfoReady bool
	// userNames 缓存 uid 到显示名（查不到时缓存数字字符串），避免每个进程都查一次 passwd。
	// 条目数以系统内出现过的不同 uid 为上限。
	userNames map[uint32]string
	// summary 与 proc 分别是 Sample 与 Processes 的上一次累计值，各自独立。
	summary summaryBaseline
	proc    processBaseline
	// lastList 是上一次 Processes 的结果，lastListAt 是它的采样时刻，用于 1 秒节流。
	lastList    ProcessList
	lastListAt  time.Time
	hasLastList bool
}

// summaryBaseline 是 Sample 保存的上一次累计值：at 是采样时刻，ready 表示已有基线（首次采样后为 true）。
type summaryBaseline struct {
	at    time.Time
	ready bool
	// cpu 是上一次 /proc/stat 第一行；hasCPU 为 false 表示上次没读到，不能用来差分。
	cpu    cpuCounters
	hasCPU bool
	// disks、nets 是上一次各设备、各网卡的累计值，key 为去掉 /dev/ 前缀的设备名与网卡名。
	disks map[string]diskCounters
	nets  map[string]netSample
}

// processBaseline 是 Processes 保存的上一次累计值，字段含义与 summaryBaseline 对应。
type processBaseline struct {
	at    time.Time
	ready bool
	// cpuTotal 是上一次 /proc/stat 第一行的总 tick，是进程 CPU 占比的分母。
	cpuTotal uint64
	hasCPU   bool
	// procs 是上一次各进程的累计值，key 为 pid。
	procs map[int32]procCounters
}

// cpuCounters 是 /proc/stat 第一行（汇总行 cpu）的八类累计 tick。
type cpuCounters struct {
	user, nice, system, idle, iowait, irq, softirq, steal uint64
}

// diskCounters 是 /proc/diskstats 中某设备的累计读写扇区数与 io_ticks（毫秒）。
type diskCounters struct {
	readSectors, writeSectors, ioTicks uint64
}

// procCounters 是一个进程上一次采样留下的累计值；ioOK 为 false 表示上次没读到 /proc/<pid>/io，不能用来差分。
type procCounters struct {
	cpuTicks   uint64 // utime + stime
	readBytes  uint64
	writeBytes uint64
	ioOK       bool
}

// procStat 是 /proc/<pid>/stat 中采样器关心的字段。
type procStat struct {
	comm  string // 进程名（comm）
	state string // R/S/D/T/Z/I 等
	utime uint64 // 用户态 tick（第 14 个字段）
	stime uint64 // 内核态 tick（第 15 个字段）
	rss   uint64 // 常驻页数（第 24 个字段）
}

// procIOBytes 是 /proc/<pid>/io 中采样器关心的累计字节数。
type procIOBytes struct {
	readBytes  uint64
	writeBytes uint64
}

// netCounters 是 /proc/net/dev 中一张网卡的累计收发字节数。
type netCounters struct {
	name string
	rx   uint64
	tx   uint64
}

// NewDetailSampler 构造按需采样器并填充默认值。
// 参数：opts — 采样器配置。Root 为空时用 "/"；Now 为 nil 时用 time.Now；Interval 不使用（采样只按请求进行）。
// 返回：可直接调用的采样器，内部尚无任何基线。
// 错误：无。
// 注意：不启动任何后台协程，也没有全局状态；用户名查找默认用 os/user.LookupId。
func NewDetailSampler(opts Options) *DetailSampler {
	root := opts.Root
	if root == "" {
		root = "/"
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &DetailSampler{
		root:       root,
		now:        now,
		lookupUser: lookupUserName,
		userNames:  make(map[uint32]string),
	}
}

// Sample 现场采样一次「性能」页需要的全部数据。
// 用途：读取 /proc/stat、meminfo、cpuinfo、loadavg、uptime、mounts、diskstats、net/dev 与 /sys 下的温度，组装 Detail。
// 参数：ctx — 只用于取消检查；已取消时直接返回 ctx.Err()。
// 返回：Detail 为本次结果。首次采样、距上次采样超过 30 秒或时钟倒退时 RatesValid 为 false，速率与占比为 0，
// 否则按与上一次的差分计算。缺失的可选文件不报错，对应字段为 0 或空切片（非 nil）。
// 错误：仅 ctx 已取消时返回 ctx.Err()。
// 注意：无论本次能否差分，累计值都会成为下一次的基线；与 Processes 共用一把锁，二者不会并发执行。
func (s *DetailSampler) Sample(ctx context.Context) (Detail, error) {
	if err := ctx.Err(); err != nil {
		return Detail{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	d := Detail{
		Disks:        make([]Disk, 0),
		Networks:     make([]NIC, 0),
		Temperatures: readTemperatures(s.root),
	}
	// 主机名来自内核，与 Root 无关；取不到时为空串。
	d.Hostname, _ = os.Hostname()
	d.UptimeSec = readUptime(s.rootPath("/proc/uptime"))
	d.Load1, d.Load5, d.Load15 = readLoadavg(s.rootPath("/proc/loadavg"))
	d.CPU = s.readCPUInfoOnce()
	d.Mem = readMemory(s.rootPath("/proc/meminfo"))

	// 时间窗口：有基线且距上次 0 < elapsed ≤ 30 秒才能差分。
	elapsed, valid := baselineWindow(s.summary.at, s.summary.ready, now)
	d.RatesValid = valid

	// CPU 时间分解：本次与上一次都要读到 /proc/stat 第一行。
	curCPU, hasCPU := readCPUCounters(s.rootPath("/proc/stat"))
	if d.RatesValid && hasCPU && s.summary.hasCPU {
		d.CPUTimes = curCPU.ratio(s.summary.cpu)
	}
	d.Disks, s.summary.disks = s.collectDisks(elapsed, s.summary.disks)
	d.Networks, s.summary.nets = s.collectNetworks(elapsed, s.summary.nets)
	s.summary.at, s.summary.ready = now, true
	s.summary.cpu, s.summary.hasCPU = curCPU, hasCPU
	return d, nil
}

// Processes 现场遍历 /proc 得到进程列表。
// 用途：读取每个数字目录的 stat 与 io，按与上一次的差分计算 CPU 占比与磁盘读写速率。
// 参数：ctx — 只用于取消检查；已取消时直接返回 ctx.Err()。
// 返回：ProcessList 按 PID 升序。首次调用、距上次超过 30 秒或时钟倒退时 Valid 为 false，速率与占比为 0。
// 距上次调用不足 1 秒时不重新遍历，直接返回上次结果的副本。
// 错误：仅 ctx 已取消时返回 ctx.Err()。单个进程在遍历中消失、stat/io 不可读都只跳过该进程。
// 注意：基线与 Sample 的基线互不影响；无论本次能否差分，累计值都会成为下一次的基线。
func (s *DetailSampler) Processes(ctx context.Context) (ProcessList, error) {
	if err := ctx.Err(); err != nil {
		return ProcessList{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	// 节流：1 秒内重复调用直接复用上次结果。
	if s.hasLastList && now.Sub(s.lastListAt) < processesMinInterval {
		return s.lastList.clone(), nil
	}

	elapsed, valid := baselineWindow(s.proc.at, s.proc.ready, now)
	// 进程 CPU 占比的分母：本次与上一次 /proc/stat 总 tick 之差。
	curCPU, hasCPU := readCPUCounters(s.rootPath("/proc/stat"))
	deltaTotal := uint64(0)
	if valid && hasCPU && s.proc.hasCPU && curCPU.total() >= s.proc.cpuTotal {
		deltaTotal = curCPU.total() - s.proc.cpuTotal
	}

	list := ProcessList{Valid: valid, Processes: make([]Process, 0)}
	next := make(map[int32]procCounters)
	pageSize := uint64(os.Getpagesize())
	if entries, err := os.ReadDir(s.rootPath("/proc")); err == nil {
		for _, entry := range entries {
			pid, ok := parsePID(entry.Name())
			if !ok || !entry.IsDir() {
				continue
			}
			dir := filepath.Join(s.rootPath("/proc"), entry.Name())
			// 进程已消失或 stat 不可读：跳过，不让整个请求失败。
			st, ok := readProcStat(filepath.Join(dir, "stat"))
			if !ok {
				continue
			}
			ioBytes, ioOK := readProcIO(filepath.Join(dir, "io"))
			p := Process{
				PID:    pid,
				Name:   st.comm,
				State:  st.state,
				Memory: st.rss * pageSize,
				User:   s.processUser(entry),
			}
			if valid {
				if prev, hasPrev := s.proc.procs[pid]; hasPrev {
					p.CPU = cpuShare(prev.cpuTicks, st.utime+st.stime, deltaTotal)
					// IO 速率要求本次与上一次都读到 io 文件，否则累计值会被误当成增量。
					if ioOK && prev.ioOK {
						p.ReadBps = counterRate(prev.readBytes, ioBytes.readBytes, elapsed)
						p.WriteBps = counterRate(prev.writeBytes, ioBytes.writeBytes, elapsed)
					}
				}
			}
			next[pid] = procCounters{cpuTicks: st.utime + st.stime, readBytes: ioBytes.readBytes, writeBytes: ioBytes.writeBytes, ioOK: ioOK}
			list.Processes = append(list.Processes, p)
		}
	}
	// /proc 的目录序是字典序（1 < 100 < 20），按数值升序输出才稳定。
	sort.Slice(list.Processes, func(i, j int) bool { return list.Processes[i].PID < list.Processes[j].PID })

	s.proc = processBaseline{at: now, ready: true, cpuTotal: curCPU.total(), hasCPU: hasCPU, procs: next}
	s.lastList, s.lastListAt, s.hasLastList = list, now, true
	return list.clone(), nil
}

// rootPath 把系统绝对路径映射到 Root 前缀下（生产环境 Root 为 "/" 时原样返回；测试用假根目录替代真实的 /proc）。
// 用途：让所有 /proc、/sys 读取都能被 Options.Root 重定向。
// 参数：abs — 以 / 开头的系统路径，可以为空。
// 返回：实际要读的路径。
// 错误：无。
// 注意：与 Collector.hostPath 的规则相同；为了不改动 Collector，这里单独实现一份。
func (s *DetailSampler) rootPath(abs string) string {
	if s.root == "" || s.root == "/" {
		return abs
	}
	return filepath.Join(s.root, abs)
}

// readCPUInfoOnce 返回 CPU 信息：已缓存则直接返回，否则读取一次；读到至少一个 processor 条目才缓存，
// 读不到（文件缺失或为空）时下次再试，避免一次瞬时失败把空值永久缓存下来。
// 参数：无。
// 返回：CPU 型号与拓扑；读不到时为零值。
// 错误：无。
// 注意：调用方必须持有 s.mu。
func (s *DetailSampler) readCPUInfoOnce() CPUInfo {
	if s.cpuInfoReady {
		return s.cpuInfo
	}
	info := readCPUInfo(s.rootPath("/proc/cpuinfo"))
	if info.Threads > 0 {
		s.cpuInfo = info
		s.cpuInfoReady = true
	}
	return info
}

// processUser 返回进程目录 owner 的显示名：先查缓存，未命中时调用 lookupUser，查不到则显示 uid 的数字字符串。
// 参数：entry — /proc 下的目录项（调用方已确认是数字目录）。
// 返回：用户名或数字字符串；目录信息取不到时为空串。
// 错误：无。
// 注意：调用方必须持有 s.mu（缓存 map 没有单独加锁）。
func (s *DetailSampler) processUser(entry os.DirEntry) string {
	uid, ok := procDirUID(entry)
	if !ok {
		return ""
	}
	if name, ok := s.userNames[uid]; ok {
		return name
	}
	name, err := s.lookupUser(uid)
	if err != nil {
		name = strconv.FormatUint(uint64(uid), 10)
	}
	s.userNames[uid] = name
	return name
}

// collectDisks 解析挂载点、计算容量，并按 diskstats 差分计算读写速率与繁忙占比。
// 用途：只跟踪真实块设备文件系统（沿用 isTrackedFSType），设备名去掉 /dev/ 前缀后到 diskstats 找同名设备。
// 参数：elapsed — 距上次采样的秒数，无基线时为 0（此时不算速率）；prev — 上一次各设备的累计值，可以为 nil。
// 返回：disks 按挂载点（其次设备名）升序，无数据时为空切片；next 是本次的累计值，作为下一次的基线。
// 错误：无。mounts 读不到时返回空切片与空基线。
// 注意：容量在假根下取不到时为 0，不报错。
func (s *DetailSampler) collectDisks(elapsed float64, prev map[string]diskCounters) (disks []Disk, next map[string]diskCounters) {
	disks = make([]Disk, 0)
	next = make(map[string]diskCounters)
	data, err := os.ReadFile(s.rootPath("/proc/mounts"))
	if err != nil {
		return disks, next
	}
	stats := parseDiskstatsDetail(s.rootPath("/proc/diskstats"))
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		device, mount, fsType := fields[0], fields[1], fields[2]
		if !isTrackedFSType(fsType) {
			continue
		}
		// 只保留挂载源是 /dev/ 下块设备的条目（设计：只跟踪真实块设备文件系统）。isTrackedFSType 把所有 fuse
		// 开头的类型都算作磁盘，fuse.portal、fusectl 这类内核内部挂载因此混入：它们没有块设备，statfs 也取不到容量，
		// 会以「0 字节的假磁盘」出现在磁盘表里。LVM（/dev/mapper/*）与 fuseblk（ntfs-3g 挂的 /dev/sdXN）的挂载源
		// 同样在 /dev/ 下，照常保留——LVM 仍因 diskstats 里没有同名设备而 Tracked=false。
		if !strings.HasPrefix(device, "/dev/") {
			continue
		}
		name := strings.TrimPrefix(device, "/dev/")
		item := Disk{Device: name, Mount: mount}
		item.Total, item.Used = statfsCapacity(s.root, mount)
		// 先按同名设备找（普通分区、直接写 /dev/dm-N 的挂载源）；找不到再经 dm/name 对应设备映射。
		statsKey := name
		if _, ok := stats[name]; !ok {
			if mapped, ok := s.mapperDevice(name); ok {
				statsKey = mapped
			}
		}
		if cur, ok := stats[statsKey]; ok {
			item.Tracked = true
			if p, hasPrev := prev[statsKey]; hasPrev {
				item.ReadBps, item.WriteBps, item.BusyPct = cur.rate(p, elapsed)
			}
			next[statsKey] = cur
		}
		disks = append(disks, item)
	}
	sort.Slice(disks, func(i, j int) bool {
		if disks[i].Mount != disks[j].Mount {
			return disks[i].Mount < disks[j].Mount
		}
		return disks[i].Device < disks[j].Device
	})
	return disks, next
}

// mapperDevice 把挂载源（去掉 /dev/ 前缀后的名字）对应到 /proc/diskstats 中的设备名（如 dm-1）。
// 用途：LVM、加密卷等映射设备的挂载源是 /dev/mapper/<卷名> 或 /dev/<vg>/<lv>，在 diskstats 里却是 dm-N；
//
//	/sys/block/<dm-N>/dm/name 记录了卷名；LVM 的卷名把 / 写成 -（/dev/vg/lv 的卷名是 vg-lv）。
//
// 参数：name — 挂载源去掉 /dev/ 前缀后的名字，例如 mapper/vg-lv、vg/lv、dm-1。
// 返回：diskstats 里的设备名与 true；没有对上时返回空串与 false。
// 错误：无。/sys/block 读不到时返回 false（退回不跟踪）。
// 注意：只在按同名设备找不到时才调用，普通分区不会走到这里。
func (s *DetailSampler) mapperDevice(name string) (string, bool) {
	// 候选卷名：/dev/mapper/<卷名> 去掉前缀即卷名本身；/dev/<vg>/<lv> 的卷名把这几段用 - 连起来（LVM 的 / 写成 -）。
	// 例如 mapper/vg0-lv_root -> vg0-lv_root；vg0/lv_root -> vg0-lv_root。直接写 dm-N 的情况同名查找已经命中。
	var candidates []string
	if rest, ok := strings.CutPrefix(name, "mapper/"); ok {
		candidates = append(candidates, rest)
	}
	if strings.Contains(name, "/") {
		candidates = append(candidates, strings.ReplaceAll(name, "/", "-"))
	}
	if len(candidates) == 0 {
		return "", false
	}
	want := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		if c != "" {
			want[c] = true
		}
	}
	entries, err := os.ReadDir(s.rootPath("/sys/block"))
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		devName, ok := s.blockMapperName(e.Name())
		if !ok || !want[devName] {
			continue
		}
		return e.Name(), true
	}
	return "", false
}

// blockMapperName 返回某个块设备在 diskstats 中的设备名（如 dm-1）对应的设备映射卷名。
// 参数：dev — /sys/block 下的目录名，例如 dm-1。
// 返回：/sys/block/<dev>/dm/name 的内容（去掉首尾空白）与 true；文件不存在或为空时返回空串与 false。
// 错误：无。
// 注意：dm/name 里的卷名来自内核，LVM 的 / 写成 -（例如 vg0-lv_root）；加密卷（dm-crypt）的条目通常没有这道信息，
//
//	写自定义卷名或以 dm-* 直接挂载时不依赖它。
func (s *DetailSampler) blockMapperName(dev string) (string, bool) {
	data, err := os.ReadFile(s.rootPath(filepath.Join("/sys/block", dev, "dm/name")))
	if err != nil {
		return "", false
	}
	name := strings.TrimSpace(string(data))
	if name == "" {
		return "", false
	}
	return name, true
}

// collectNetworks 解析 /proc/net/dev 并按与上一次的差分计算收发速率，跳过 lo；每张网卡附带是否虚拟的标志。
// 参数：elapsed — 距上次采样的秒数，无基线时为 0；prev — 上一次各网卡的累计值，可以为 nil。
// 返回：nics 按名称升序，无数据时为空切片；next 是本次的累计值，作为下一次的基线。
// 错误：无。文件读不到时返回空切片与空基线。
// 注意：无。
func (s *DetailSampler) collectNetworks(elapsed float64, prev map[string]netSample) (nics []NIC, next map[string]netSample) {
	nics = make([]NIC, 0)
	next = make(map[string]netSample)
	counters, ok := parseNetDev(s.rootPath("/proc/net/dev"))
	if !ok {
		return nics, next
	}
	for _, c := range counters {
		item := NIC{Name: c.name, RxBytes: c.rx, TxBytes: c.tx, Virtual: s.nicVirtual(c.name)}
		if p, hasPrev := prev[c.name]; hasPrev {
			item.Receive = counterRate(p.rx, c.rx, elapsed)
			item.Transmit = counterRate(p.tx, c.tx, elapsed)
		}
		next[c.name] = netSample{rx: c.rx, tx: c.tx}
		nics = append(nics, item)
	}
	sort.Slice(nics, func(i, j int) bool { return nics[i].Name < nics[j].Name })
	return nics, next
}

// nicVirtual 判断网卡是否为虚拟接口。
// 用途：物理网卡在 /sys/class/net/<name>/ 下有 device 条目（指向它所在的 PCI/USB 等物理设备），
// docker0、veth、br-*、tailscale0 这类虚拟接口没有。容器、网桥、VPN 的流量与物理网卡重复
// （一次容器间流量同时出现在两张 veth 与网桥上），前端只把物理网卡的流量计入「网络合计」，所以需要这个标志。
// 参数：name — 网卡名（/proc/net/dev 冒号前的名字），可以为空。
// 返回：true 表示虚拟接口（或无法判定）。/sys 不可读时一律按虚拟处理，宁可少算也不放大合计。
// 错误：无。
// 注意：用 Lstat 只看条目是否存在，不跟随符号链接（sysfs 里 device 是指向设备目录的链接）。
func (s *DetailSampler) nicVirtual(name string) bool {
	_, err := os.Lstat(s.rootPath(filepath.Join("/sys/class/net", name, "device")))
	return err != nil
}

// clone 返回列表的副本：Processes 切片独立，调用方修改返回值不会污染采样器保存的上次结果。
// 用途：节流路径反复返回同一份内部结果，必须以副本交付。
// 参数：无。
// 返回：内容相同的新列表；原列表为空切片时副本也是空切片而不是 nil。
// 错误：无。
// 注意：无。
func (l ProcessList) clone() ProcessList {
	out := l
	out.Processes = make([]Process, len(l.Processes))
	copy(out.Processes, l.Processes)
	return out
}

// lookupUserName 是用户名查找的默认实现。
// 用途：用 os/user.LookupId 按 uid 查用户名（来源由 os/user 决定，通常是 /etc/passwd）。
// 参数：uid — 进程目录 owner 的 uid。
// 返回：用户名。
// 错误：uid 没有对应用户、或底层解析失败时返回 os/user 的错误。
// 注意：无 cgo 时为纯 Go 实现，静态链接的二进制也能工作。
func lookupUserName(uid uint32) (string, error) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

// procDirUID 返回 /proc 下进程目录 owner 的 uid（/proc 的约定：目录属主即进程属主）。
// 参数：entry — /proc 下的目录项。
// 返回：uid 与是否取到。
// 错误：无。
// 注意：目录已消失、lstat 失败或平台不支持 Stat_t 时返回 false。
func procDirUID(entry os.DirEntry) (uint32, bool) {
	info, err := entry.Info()
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// parsePID 把目录名解析为 pid。
// 用途：遍历 /proc 时只接受进程目录，忽略 sys、self、irq 之类的非数字目录。
// 参数：name — 目录名，可以为空。
// 返回：pid 与是否是合法的进程目录名。
// 错误：无。
// 注意：只接受非空的纯十进制数字串；超出 int32 范围视为不合法。
func parsePID(name string) (int32, bool) {
	if name == "" {
		return 0, false
	}
	for _, r := range name {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(name, 10, 32)
	if err != nil {
		return 0, false
	}
	return int32(v), true
}

// baselineWindow 根据上次采样时刻判断本次能否差分。
// 用途：统一 Sample 与 Processes 的基线规则。
// 参数：prevAt — 上次采样时刻；ready — 是否已有基线；now — 本次时刻。
// 返回：elapsed 是距上次的秒数；ok 为 true 表示可以差分。首次采样、时钟倒退或停滞（elapsed ≤ 0）、
// 距上次超过 30 秒都返回 (0, false)，调用方应把速率填 0 并把本次的累计值作为新基线。
// 错误：无。
// 注意：无。
func baselineWindow(prevAt time.Time, ready bool, now time.Time) (elapsed float64, ok bool) {
	if !ready {
		return 0, false
	}
	elapsed = now.Sub(prevAt).Seconds()
	if elapsed <= 0 || elapsed > baselineMaxAge.Seconds() {
		return 0, false
	}
	return elapsed, true
}

// counterRate 用两次累计值与时间差算速率。
// 用途：网卡与进程 IO 的字节计数差分。
// 参数：prev、cur — 上一次与本次的累计值；elapsed — 秒数，无基线时为 0。
// 返回：速率；elapsed 非正或计数器回绕（cur < prev）时为 0。
// 错误：无。
// 注意：无。
func counterRate(prev, cur uint64, elapsed float64) float64 {
	if elapsed <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / elapsed
}

// cpuShare 计算进程占全机 CPU 能力的百分比。
// 用途：把进程的 tick 增量换算成与 CPUTimes.Usage 同口径的百分比。
// 参数：prevTicks、curTicks — 上一次与本次的 utime+stime；deltaTotal — 同区间 /proc/stat 总 tick 的增量。
// 返回：百分比；deltaTotal 为 0 或增量为负时为 0。
// 错误：无。
// 注意：分子分母单位相同（都是 tick），结果与采样间隔无关。
func cpuShare(prevTicks, curTicks, deltaTotal uint64) float64 {
	if deltaTotal == 0 || curTicks < prevTicks {
		return 0
	}
	return float64(curTicks-prevTicks) / float64(deltaTotal) * 100
}

// total 返回八类 tick 之和，即 CPU 时间分解的分母。
// 用途：供进程 CPU 占比与基线比较使用。
// 参数：无。
// 返回：总和。
// 错误：无。
// 注意：无。
func (c cpuCounters) total() uint64 {
	return c.user + c.nice + c.system + c.idle + c.iowait + c.irq + c.softirq + c.steal
}

// ratio 按设计口径计算相邻两次采样的 CPU 时间占比（0～100）。
// 用途：Δtotal 为八类 tick 增量之和；User = Δ(user+nice)，System = Δ(system+irq+softirq)，IOWait = Δiowait，
// Other = Δsteal，均除以 Δtotal 乘 100；Usage 为四者之和，等价于 100 − Δidle/Δtotal×100。
// 参数：prev — 上一次的累计值。
// 返回：占比；任何一类出现负增量（计数器重置）或 Δtotal 为 0 时返回零值。
// 错误：无。
// 注意：用有符号整数做差，避免 uint 下溢把负增量变成巨大的正数。
func (c cpuCounters) ratio(prev cpuCounters) CPUTimes {
	d := [8]int64{
		int64(c.user) - int64(prev.user),
		int64(c.nice) - int64(prev.nice),
		int64(c.system) - int64(prev.system),
		int64(c.idle) - int64(prev.idle),
		int64(c.iowait) - int64(prev.iowait),
		int64(c.irq) - int64(prev.irq),
		int64(c.softirq) - int64(prev.softirq),
		int64(c.steal) - int64(prev.steal),
	}
	var total int64
	for _, v := range d {
		if v < 0 {
			return CPUTimes{}
		}
		total += v
	}
	if total == 0 {
		return CPUTimes{}
	}
	pct := func(v int64) float64 { return float64(v) / float64(total) * 100 }
	r := CPUTimes{
		User:   pct(d[0] + d[1]),
		System: pct(d[2] + d[5] + d[6]),
		IOWait: pct(d[4]),
		Other:  pct(d[7]),
	}
	r.Usage = r.User + r.System + r.IOWait + r.Other
	return r
}

// rate 用两次累计值与时间差计算磁盘的读写速率（字节/秒，每扇区 512 字节）与繁忙占比。
// 用途：BusyPct = Δio_ticks（毫秒）/ Δ时间（毫秒）× 100，上限 100。
// 参数：prev — 上一次的累计值；elapsed — 秒数，无基线时为 0。
// 返回：读写速率与繁忙占比；elapsed 非正或任一计数器回绕时三项都为 0。
// 错误：无。
// 注意：繁忙占比截断到不超过 100，原因见函数体内注释。
func (c diskCounters) rate(prev diskCounters, elapsed float64) (readBps, writeBps, busyPct float64) {
	if elapsed <= 0 || c.readSectors < prev.readSectors || c.writeSectors < prev.writeSectors || c.ioTicks < prev.ioTicks {
		return 0, 0, 0
	}
	elapsedMS := elapsed * 1000
	busyPct = float64(c.ioTicks-prev.ioTicks) / elapsedMS * 100
	// 多队列或设备映射（dm/md）设备的 io_ticks 是各队列在途请求时间的累加，增量可能超过墙钟时间差，
	// 按公式会得到「繁忙 137%」这种对使用者不合理的值；繁忙程度是一个占比，上限是 100。
	if busyPct > 100 {
		busyPct = 100
	}
	return float64(c.readSectors-prev.readSectors) * 512 / elapsed,
		float64(c.writeSectors-prev.writeSectors) * 512 / elapsed,
		busyPct
}

// readCPUCounters 读取 /proc/stat 第一行（汇总行 cpu）的八类累计 tick。
// 参数：path — /proc/stat 的路径。
// 返回：累计值与是否读到。
// 错误：无。文件缺失、首列不是 cpu 或字段不足时返回 false。
// 注意：只读第一行，忽略各核心的 cpuN 行。
func readCPUCounters(path string) (cpuCounters, bool) {
	fields, ok := firstLineFields(path)
	if !ok || fields[0] != "cpu" || len(fields) < 9 {
		return cpuCounters{}, false
	}
	var vals [8]uint64
	for i := range vals {
		v, err := strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return cpuCounters{}, false
		}
		vals[i] = v
	}
	return cpuCounters{user: vals[0], nice: vals[1], system: vals[2], idle: vals[3], iowait: vals[4], irq: vals[5], softirq: vals[6], steal: vals[7]}, true
}

// readMemory 把 /proc/meminfo 换算成以字节计的内存视图。
// 用途：Available 取 MemAvailable，缺失时回退 MemFree + Buffers + Cached；Used = Total − Available；
// Cached = Cached + SReclaimable；SwapUsed = SwapTotal − SwapFree。
// 参数：path — /proc/meminfo 的路径。
// 返回：内存视图；文件缺失时为零值。
// 错误：无。
// 注意：回退公式算出的 Available 可能超过 Total，此时截到 Total，避免 Used 下溢。
func readMemory(path string) Memory {
	m := readMeminfo(path)
	mem := Memory{
		Total:     m["MemTotal"],
		Free:      m["MemFree"],
		Buffers:   m["Buffers"],
		Cached:    m["Cached"] + m["SReclaimable"],
		SwapTotal: m["SwapTotal"],
		SwapFree:  m["SwapFree"],
	}
	avail, ok := m["MemAvailable"]
	if !ok {
		avail = m["MemFree"] + m["Buffers"] + m["Cached"]
	}
	// 与现有采集器一致：Available 不超过 Total，保证 Used 不会下溢。
	if avail > mem.Total {
		avail = mem.Total
	}
	mem.Available = avail
	mem.Used = mem.Total - avail
	if mem.SwapFree <= mem.SwapTotal {
		mem.SwapUsed = mem.SwapTotal - mem.SwapFree
	}
	return mem
}

// readCPUInfo 解析 /proc/cpuinfo 得到 CPU 型号与拓扑。
// 用途：Threads 为 processor 条目数；Sockets 为 physical id 去重后的个数（没有该字段为 0）；
// Cores 为各物理插槽的 cpu cores 之和，为 0 时回退为 Threads；型号依次取 model name、Hardware、Processor，都没有为空串。
// 参数：path — /proc/cpuinfo 的路径。
// 返回：CPU 信息；读不到文件时 Threads 为 0，调用方据此决定是否缓存。
// 错误：无。
// 注意：x86 上每个 processor 条目的 cpu cores 都是「所在插槽的核心数」（超线程的两个条目值相同），
// 所以不能把各条直接相加（8 核 16 线程会得到 128），而是按插槽各取一次；没有 physical id 时全部视为同一个插槽。
// Hardware 与 Processor 是整机级的键（ARM 上出现在所有 processor 块之后），取第一个非空值即可。
func readCPUInfo(path string) CPUInfo {
	var info CPUInfo
	var hardware, processor string
	// socketCores 按插槽（physical id）记录该插槽的 cpu cores；seenPhysicalID 区分「没有该字段」与「值为空」。
	socketCores := make(map[string]string)
	seenPhysicalID := false
	// cur 是正在读取的 processor 块；curStarted 表示已经进入某个块。
	var curPhysical, curCores string
	curStarted := false
	// flush 把当前块记入 socketCores：同一插槽以第一次出现的值为准。
	flush := func() {
		if curStarted {
			if _, ok := socketCores[curPhysical]; !ok {
				socketCores[curPhysical] = curCores
			}
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return info
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "processor":
			flush()
			curPhysical, curCores, curStarted = "", "", true
			info.Threads++
		case "model name":
			if info.Model == "" {
				info.Model = value
			}
		case "cpu cores":
			curCores = value
		case "physical id":
			curPhysical = value
			seenPhysicalID = true
		case "Hardware":
			if hardware == "" {
				hardware = value
			}
		case "Processor":
			if processor == "" {
				processor = value
			}
		}
	}
	flush()
	if info.Model == "" {
		info.Model = hardware
	}
	if info.Model == "" {
		info.Model = processor
	}
	for _, cores := range socketCores {
		if n, err := strconv.Atoi(cores); err == nil && n > 0 {
			info.Cores += n
		}
	}
	if info.Cores == 0 {
		info.Cores = info.Threads
	}
	if seenPhysicalID {
		info.Sockets = len(socketCores)
	}
	return info
}

// parseNetDev 解析 /proc/net/dev。
// 用途：每行形如「eth0: 接收字节 … 发送字节」，冒号前是网卡名（可能带空格），冒号后第 1 与第 9 列为收发字节数。
// 参数：path — /proc/net/dev 的路径。
// 返回：各行按文件顺序；ok 为 false 表示文件读不到。表头与回环 lo 被跳过。
// 错误：无。格式不对的行被跳过。
// 注意：无。
func parseNetDev(path string) ([]netCounters, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var out []netCounters
	for _, line := range strings.Split(string(data), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		// 表头两行含 "|" 或以 face 开头；lo 是回环，不计入网络流量。
		if name == "" || strings.ContainsAny(name, "|") || strings.EqualFold(name, "face") || name == "lo" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, netCounters{name: name, rx: rx, tx: tx})
	}
	return out, true
}

// parseDiskstatsDetail 解析 /proc/diskstats，比 parseDiskstats 多取 io_ticks。
// 用途：为磁盘速率与繁忙占比提供累计值。
// 参数：path — /proc/diskstats 的路径。
// 返回：key 为设备名；文件读不到时为空 map。
// 错误：无。字段不足或解析失败的行被跳过。
// 注意：字段（0 起始）2=name、5=读扇区、9=写扇区、12=io_ticks（毫秒）；不改动 Collector 用的 parseDiskstats。
func parseDiskstatsDetail(path string) map[string]diskCounters {
	out := make(map[string]diskCounters)
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 13 {
			continue
		}
		var vals [3]uint64
		bad := false
		for i, idx := range [...]int{5, 9, 12} {
			v, err := strconv.ParseUint(fields[idx], 10, 64)
			if err != nil {
				bad = true
				break
			}
			vals[i] = v
		}
		if bad {
			continue
		}
		out[fields[2]] = diskCounters{readSectors: vals[0], writeSectors: vals[1], ioTicks: vals[2]}
	}
	return out
}

// statfsCapacity 计算挂载点的总容量与已用量（字节）。
// 用途：与现有采集器的口径一致，保证「状态监控」与「资源管理器」显示同一个容量。
// 参数：root — 采样器的根目录；mount — 挂载点。
// 返回：总量与已用量；取不到时都为 0。
// 错误：无。
// 注意：模拟根（root 不是 "/"）下优先对 root 内的挂载点做 statfs，不存在时回退真实路径。
func statfsCapacity(root, mount string) (total, used uint64) {
	statPath := mount
	if root != "" && root != "/" {
		candidate := filepath.Join(root, mount)
		if _, err := os.Stat(candidate); err == nil {
			statPath = candidate
		}
	}
	var st unix.Statfs_t
	if err := unix.Statfs(statPath, &st); err != nil || st.Blocks <= 0 || st.Bsize <= 0 {
		return 0, 0
	}
	return uint64(st.Blocks) * uint64(st.Bsize), uint64(st.Blocks-st.Bfree) * uint64(st.Bsize)
}

// readProcStat 解析 /proc/<pid>/stat。
// 用途：以最后一个 ")" 为界切出进程名（只取 comm，不读命令行参数）与其后的字段。
// 参数：path — 文件路径。
// 返回：进程名、状态、utime、stime、rss；文件读不到或字段不足时 ok 为 false。
// 错误：无。
// 注意：字段按 1 起始：pid(1) comm(2) state(3) … utime(14) stime(15) … rss(24)。
// 进程名可能含空格与括号（如 "Worker Pool"、"(sd-pam)"、甚至 "a)b"），所以不能用空白切分或第一个 ")"。
func readProcStat(path string) (procStat, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return procStat{}, false
	}
	line := strings.TrimSpace(string(data))
	open := strings.Index(line, "(")
	closing := strings.LastIndex(line, ")")
	if open < 0 || closing < open {
		return procStat{}, false
	}
	// rest[0] 是第 3 个字段（state），因此第 n 个字段对应 rest[n-3]。
	rest := strings.Fields(line[closing+1:])
	if len(rest) < 22 { // 至少到第 24 个字段
		return procStat{}, false
	}
	utime, err1 := strconv.ParseUint(rest[11], 10, 64)
	stime, err2 := strconv.ParseUint(rest[12], 10, 64)
	rss, err3 := strconv.ParseUint(rest[21], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return procStat{}, false
	}
	return procStat{comm: line[open+1 : closing], state: rest[0], utime: utime, stime: stime, rss: rss}, true
}

// readProcIO 读取 /proc/<pid>/io 的 read_bytes 与 write_bytes。
// 用途：这两个值是内核实际下发到块设备的字节数，与 /proc/diskstats 的口径对应。
// 参数：path — 文件路径。
// 返回：累计字节数；两个键都读到才 ok。
// 错误：无。文件不存在或不可读（进程已消失、无权限）时返回 false，调用方把速率记为 0 而不是报错。
// 注意：无。
func readProcIO(path string) (procIOBytes, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return procIOBytes{}, false
	}
	var out procIOBytes
	seen := 0
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(key) {
		case "read_bytes":
			out.readBytes = v
			seen++
		case "write_bytes":
			out.writeBytes = v
			seen++
		}
	}
	return out, seen == 2
}
