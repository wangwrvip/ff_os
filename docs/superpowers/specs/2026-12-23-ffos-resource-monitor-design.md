# ffos 资源管理器内置应用设计

更新日期：2026-12-23
关联任务：TASK-005（需求 `需求分析/REQ-005-resource-manager-app.md`）

## 背景与目标

用户希望 ffos 有一个类似飞牛 fnOS「资源管理器」（应用 ID `trim.resource-manager`，界面名 ResourceMonitor）的内置应用。对 fnOS 该应用的静态分析显示，它是一个**只读**的系统资源监视面板：顶层「性能」「进程管理」两个分区；性能下有概览、CPU、内存、网络（以及有对应硬件才出现的 GPU、NPU）；数据每 3 秒轮询；没有结束进程、筛选、导出或告警设置。

ffos 已有的「状态监控」应用偏重历史趋势（分钟级聚合、小时/天范围）。本需求新增一个内置应用「资源管理器」，提供**秒级、细粒度**的实时资源视图和进程列表，与「状态监控」并存，不改动现有应用。

目标：

- 一屏看清系统当前状态：主机名与运行时间、CPU 使用率、内存、网络收发速率、磁盘读写速率，以及各磁盘的容量与繁忙程度。
- 能下钻到 CPU、内存、网络的实时曲线（60 点，约 3 分钟窗口）与细分指标。
- 能查看每个进程的 CPU、内存、磁盘读写速率，并按任意列排序。
- 未打开应用时后台零开销：不启动常驻协程，只在用户请求时采样。
- 作为普通的内部应用登记到清单，可被 `APPS` 裁剪。

## 用户授权与本文档的地位

用户指示「能自己处理的问题就自己处理，不能处理的等我明天处理」。因此本文档中的决策由实现者按下面的理由自行确定，并在文末「待用户确认的决策」中列出，供用户事后核对或推翻。

## 参考对象的功能取舍

fnOS 资源管理器的功能与本需求的对应：

| fnOS 的功能 | 本需求 | 理由 |
| --- | --- | --- |
| 概览：系统、CPU、内存、网络、磁盘卡片 | 做 | 核心价值 |
| 概览：硬盘信息表（容量、温度、繁忙、读写速率） | 做，温度除外 | 温度需要 smartctl 或厂商工具，按硬件而异 |
| CPU 页：型号/核心/线程、曲线、时间分解、负载 | 做 | 核心价值 |
| 内存页：物理/交换、曲线、分段、细分 | 做 | 核心价值 |
| 网络页：总计与分网卡、曲线 | 做 | 核心价值 |
| 进程页：列表、排序、排序持久化 | 做 | 核心价值；不提供结束进程 |
| 服务页（systemd 服务树） | 不做 | 需要与 systemd 深度集成，留作后续 |
| 每进程的端口与网络流量 | 不做 | 需要连接跟踪，权限敏感 |
| GPU、NPU、风扇 | 不做 | 取决于具体硬件，留作按硬件扩展 |
| 概览卡点击跳到对应子标签、阈值变色 | 做阈值变色 | 纯展示，成本低；跳转在单窗口内意义不大 |

## 非目标

- 不改动现有「状态监控」应用、它的接口与后台采集。
- 不提供结束进程、修改优先级等任何写操作。
- 不提供历史时间范围查询（由「状态监控」提供）。
- 不引入新的前端依赖，图表沿用项目已有的 uPlot。

## 详细设计

### 1. 应用登记

在 `internal/internalapps/apps.json` 的 `metrics` 之后增加一条：

```json
{ "id": "resource-manager", "title": "资源管理器", "icon": "📊", "view": "web/src/views/ResourceMonitorView.vue", "width": 1120, "height": 700, "adminOnly": false }
```

ID 与模块目录名 `resource-manager` 保持一致，便于追溯；界面上叫「资源管理器」而不是「资源管理器」，因为它是只读监视，而 ffos 已有「文件管理」，两个「管理器」并列容易混淆。

### 2. 后端：按需采样器

位置：`internal/metrics/detail.go`（放进现有监控包，直接复用包内已有的 `/proc` 解析函数与 `Options.Root` 测试机制）。不启动任何后台协程，没有全局状态，由 `httpapi.Server` 在应用启用时构造一个实例。

```go
type CPUInfo struct { Model string; Sockets, Cores, Threads int }
type CPUTimes struct { Usage, User, System, IOWait, Other float64 }       // 0～100
type Memory struct { Total, Used, Free, Available, Cached, Buffers, SwapTotal, SwapUsed, SwapFree uint64 } // 字节
type Disk struct { Device, Mount string; Total, Used uint64; ReadBps, WriteBps, BusyPct float64; Tracked bool }
type NIC struct { Name string; Receive, Transmit float64; RxBytes, TxBytes uint64; Virtual bool }
type Detail struct {
	Hostname    string
	UptimeSec   uint64
	RatesValid  bool          // false 表示这是首次采样，速率与占比尚无基线
	CPU         CPUInfo
	CPUTimes    CPUTimes
	Load1, Load5, Load15 float64
	Mem         Memory
	Disks       []Disk
	Networks    []NIC
	Temperatures []Temperature
}
type Process struct { PID int32; Name, User, State string; CPU float64; Memory uint64; ReadBps, WriteBps float64 }
type ProcessList struct { Valid bool; Processes []Process }

func NewDetailSampler(opts Options) *DetailSampler
func (s *DetailSampler) Sample(ctx context.Context) (Detail, error)
func (s *DetailSampler) Processes(ctx context.Context) (ProcessList, error)
```

采集与计算口径：

- **CPU 占比**：`/proc/stat` 第一行的累计 tick 做相邻两次差分。`Δtotal` 取 user、nice、system、idle、iowait、irq、softirq、steal 之和的增量。`User` = Δ(user+nice)，`System` = Δ(system+irq+softirq)，`IOWait` = Δiowait，`Other` = Δsteal，均除以 `Δtotal` 乘 100；`Usage` 为四者之和。
- **CPU 信息**：型号取 `/proc/cpuinfo` 的 `model name`，取不到再依次试 `Hardware`、`Processor`，都取不到为空串；`Threads` 为 `processor` 条目数；`Cores` 为每个物理插槽（`physical id`）各取一次 `cpu cores` 再求和——同一个插槽的多个逻辑 CPU 条目会重复报告相同的核数，直接对全部条目求和会得到成倍的错误值（16 线程 8 核的机器会算出 128）；取不到（ARM 上常见为 0）时回退为 `Threads`；`Sockets` 为 `physical id` 去重后的个数（取不到为 0）。只在首次采样时读取并缓存。
- **内存**：`/proc/meminfo`。`Available` 取 `MemAvailable`，缺失时回退 `MemFree + Buffers + Cached`；`Used = Total - Available`；`Cached` 取 `Cached + SReclaimable`；`SwapUsed = SwapTotal - SwapFree`。
- **网络**：`/proc/net/dev`，跳过 `lo`；速率为相邻两次累计字节差除以时间差。每个接口带 `Virtual` 标志：`/sys/class/net/<name>/device` 不存在即为虚拟（Docker 网桥、veth、tailscale 等）。前端做「合计」时只累加物理网卡——容器与网桥的流量会与物理网卡重复，全部相加会让合计高出 2～3 倍。
- **磁盘**：挂载点沿用现有采集器的文件系统类型过滤，并且只保留挂载源以 `/dev/` 开头的条目——`fuse.portal`、`fusectl` 这类内核内部挂载不是磁盘；容量取法沿用现有采集器。读写速率与繁忙按 `/proc/diskstats` 中同名设备（挂载源去掉 `/dev/` 前缀）差分；找不到时再按设备映射查找：经 `/sys/block/<dm-N>/dm/name` 里的卷名对上挂载源（`/dev/mapper/<卷名>`、`/dev/<vg>/<lv>`，LVM 卷名把 `/` 写成 `-`；或直接写的 `/dev/dm-N`），对得上就用 `dm-N` 的计数器，仍对不上则 `tracked=false`。设备名去掉 `/dev/` 前缀后到 `/proc/diskstats` 找同名设备：找到则 `Tracked = true`，读写速率由扇区数差分（每扇区 512 字节）得到，`BusyPct` 由 `io_ticks` 差分除以时间差（毫秒）乘 100，结果上限为 100——多队列或设备映射设备的 `io_ticks` 增量可能超过墙钟时间；找不到（如 LVM、加密卷）则 `Tracked = false`，三个速率字段为 0。
- **基线**：采样器保存上一次的累计值与时间。首次采样，或距上次采样超过 30 秒，`RatesValid = false`，速率与占比字段填 0；下一次请求恢复正常。
- **温度**：复用现有 `readTemperatures`。
- **主机名与运行时间**：`os.Hostname()` 与 `/proc/uptime`。

进程列表：

- 遍历 `<root>/proc` 下的数字目录。`/proc/<pid>/stat`：以最后一个 `)` 为界切出进程名（只取 `comm`，**不读取命令行参数**）与其后的字段；`state` 为其后第一个字段，原样返回 `R/S/D/T/Z/I`；`utime`、`stime` 为第 14、15 个字段；常驻内存为第 24 个字段（页数）乘以页大小。
- 进程属主取该目录的 owner uid，再用 `os/user` 换成用户名并缓存；查不到时显示数字。
- 磁盘读写速率来自 `/proc/<pid>/io` 的 `read_bytes` 与 `write_bytes` 差分；读不到时为 0，不视为错误。
- `CPU` = Δ(utime+stime) / Δtotal(来自 `/proc/stat`) × 100，即该进程占全机 CPU 能力的百分比。全部进程之和约等于 `CPUTimes.Usage`。
- `Valid` 的含义与 `Detail.RatesValid` 相同。两个方法各自保存基线，互不影响。
- 单个进程在遍历中消失或读失败时跳过，不使整个请求失败。
- `Processes` 两次调用间隔不足 1 秒时直接返回上次结果，避免高频请求反复遍历 `/proc`。
- 并发：互斥锁串行化采样与基线更新。

### 3. HTTP 接口

| 方法与路径 | 权限 | 返回 |
| --- | --- | --- |
| `GET /api/v1/resmon/summary` | 登录即可 | `Detail` |
| `GET /api/v1/resmon/processes` | 仅管理员 | `ProcessList` |

两条路由归属内部应用 `resource-manager`，未启用时不存在（404）。响应信封与现有 `/api/v1/metrics/current` 保持一致。进程列表只对管理员开放：进程名可能暴露设备上运行着哪些服务，普通用户用不到。

### 4. 前端

位置：`web/src/views/ResourceMonitorView.vue` 为主视图，子组件放在 `web/src/views/resmon/`。

```
资源管理器
├─ 性能（默认）
│  ├─ 概览（默认）：卡片网格 + 磁盘表
│  │   系统（主机名、运行时间） · CPU（使用率、最高温度） · 内存（已用/总量、百分比）
│  │   网络（发送/接收速率合计） · 磁盘（读/写速率合计）
│  │   磁盘表：设备 · 挂载点 · 已用/容量（进度条） · 读速 · 写速 · 繁忙
│  ├─ CPU：型号、插槽/核心/线程；曲线（总使用率、用户、系统、IO 等待）；指标（上述各项 + 负载 1/5/15 + 温度）
│  ├─ 内存：曲线（已用、可用）；分段进度条（已用、缓存、可用）；指标（总量、已用、可用、缓存、交换已用/总量）
│  └─ 网络：每张网卡一张卡片（接收/发送速率），物理网卡在前，虚拟网卡在后并标注「虚拟」；
│      曲线显示物理网卡合计或选中的一张网卡；没有物理网卡时合计显示「—」
└─ 进程：表格，默认按 CPU 降序；点击列头排序，同列再点切换升降；排序方式记在 localStorage
    列：名称 · PID · 用户 · 状态 · CPU% · 内存 · 磁盘读 · 磁盘写
```

- 模块：`web/src/api/resmon.ts`（两个请求函数与类型）、`web/src/views/resmon/useResmonPolling.ts`（轮询）、`ResmonOverview.vue`、`ResmonCpu.vue`、`ResmonMemory.vue`、`ResmonNetwork.vue`、`ResmonProcesses.vue`、`ResmonLineChart.vue`（uPlot 实时曲线，60 点滑动窗口）。
- 轮询：概览/CPU/内存/网络共享同一个 `summary` 轮询（3 秒），仅在「性能」分区激活时运行；`processes` 轮询仅在「进程」分区激活时运行。页面不可见（`document.visibilityState`）时暂停，恢复可见时立即采样一次。组件卸载时清除定时器。请求失败时保留上一次的数据并显示错误提示，不打断后续轮询。
- 首轮数据 `RatesValid` 为 false 时，速率与占比显示「—」而不是 0，避免闪现错误的零值。
- 曲线数据点在请求失败处保持上一个值，使曲线连续。
- 状态列显示中文：R 运行中、S 睡眠、D 不可中断睡眠、T 已停止、Z 僵尸、I 空闲，其余原样显示。
- 温度阈值变色：不低于 65°C 为警告色，不低于 75°C 为危险色；磁盘繁忙不低于 70% 为警告色，不低于 90% 为危险色。
- 进程列表不提供任何操作按钮。
- 字节与速率格式化复用 `web/src/stores/metrics.ts` 导出的 `formatBytes`。
- 视图根元素带 `resource-monitor-view` 类名，作为构建产物中的特征。

### 5. 裁剪集成

清单新增条目后，下列位置硬编码了应用 ID 列表，需要同步：

- `internal/internalapps/internalapps_test.go`、`internalapps_internal_test.go` 中的应用顺序与全量期望。
- `web/build/internal-apps.test.ts` 中的顺序与错误信息断言。
- `internal/httpapi/internal_apps_test.go` 的路由归属表（新增两条）、`internal_apps_probe_test.go` 的探针表（新增一条）。
- `cmd/ffos/serve_selection_test.go` 的探针表。
- `tests/build_selection_test.sh` 的全部应用列表、错误信息断言与未选路由清单。
- `httpapi.Server` 增加 `resmon *metrics.DetailSampler` 字段，在 `initAppServices` 中当应用启用且未被选项注入时构造；因为采样器没有后台任务，`cmd/ffos/main.go` 不需要改动。

## 验收方式

- 单元测试（Go）：采样器用假的 `/proc` 根目录覆盖 CPU 时间分解、内存口径、网络与磁盘速率、基线失效（`RatesValid`）、磁盘设备映射不到的情况、进程列表（名字含空格与括号、状态、CPU% 与 IO 速率、首轮无效、节流）。HTTP 测试覆盖两条接口的权限、响应形状，以及应用未启用时 404、已启用时服务已构造。
- 单元测试（前端）：轮询（3 秒、失败后保留数据、页面隐藏暂停、卸载清除）、进程表排序（默认 CPU 降序、切换列、升降序、持久化）、首轮无效时显示「—」、状态列中文、阈值变色。
- 全量：`make test`、`make web-test`、`vue-tsc --noEmit`、`make build`、`tests/integration/run.sh`、`tests/build_selection_test.sh`、`doc_lint`。
- 端到端脚本补充：裁剪构建（`files,settings`）中 `/api/v1/resmon/summary` 返回 404；全量构建产物含 `resource-monitor-view`。

## 留给实现者决定

- `internal/metrics/detail.go` 内部的函数拆分与未导出类型的命名。
- 前端各面板的具体排版与配色（沿用现有视图的风格）。
- uPlot 曲线的具体配置（坐标轴、图例、平滑度）。

## 待用户确认的决策

1. 应用在界面上叫「资源管理器」（ID 仍为 `resource-manager`）。如果希望与 fnOS 的叫法一致改成「资源管理器」，只需改清单里的 `title` 一处。
2. 与现有「状态监控」并存而不是合并：新应用管实时与进程，旧应用管历史趋势。
3. 进程列表仅管理员可见；性能数据登录即可查看。
4. 第一版不做：服务树、每进程的网络流量与端口、GPU/NPU/风扇、磁盘温度、结束进程。
5. CPU 百分比的口径是「占全机 CPU 能力的百分比」（全部进程之和约等于总使用率），而不是 top 那种单核口径（可以超过 100%）。
6. 轮询间隔 3 秒、曲线保留 60 个点（约 3 分钟）。
7. 「网络合计」只累加物理网卡。Docker 网桥、虚拟网卡、VPN 等虚拟接口单独列出并标注「虚拟」，不计入合计——它们的流量与物理网卡重复，加进去会让合计高出 2～3 倍。
8. 磁盘表只列出挂载源是真实块设备的文件系统。LVM、加密卷等设备映射的挂载点经 `/sys/block/<dm-N>/dm/name` 里的卷名对应到 `/proc/diskstats` 中的 `dm-N`，读写速率与繁忙照常计算；没有 `dm/name` 信息或对不上时 `tracked=false`，界面显示「—」。
