# resource-manager 模块详细设计

更新日期：2026-12-23

## 模块概述

resource-manager 是内置应用「资源管理器」：提供秒级、细粒度的实时资源视图（主机、CPU、内存、网络、磁盘）与进程列表。它由按需采样的后端接口和一个前端视图组成，未打开时不产生任何后台任务。它与偏重历史趋势的「状态监控」应用并存。

完整的设计背景、与 fnOS 资源管理器的功能对照、非目标和待用户确认的决策见 `docs/superpowers/specs/2026-12-23-ffos-resource-monitor-design.md`，需求卡见 `需求分析/REQ-005-resource-manager-app.md`。

## 职责与边界

负责：实时资源采样（CPU 时间分解、内存细分、网络与磁盘速率、磁盘繁忙程度、温度、运行时间）；进程列表（CPU、内存、磁盘读写速率）；两条只读 HTTP 接口；前端视图与轮询。

不负责：历史趋势与分钟级聚合（`状态监控` 应用，`internal/metrics` 的采集器与历史）；任何写操作；systemd 服务管理（`internal/apps`）；设备管理（存储挂载、网络配置）。

## 接口定义

### 采样器（Go，`internal/metrics/detail.go`）

```text
*DetailSampler NewDetailSampler(Options opts)
  参数：opts — 与现有采集器相同的选项（Root 为 /proc 的替代根目录，供测试使用；Now 为时钟）
  返回：采样器。它保存上一次采样的累计值，用于计算速率与占比
  错误码：无
  注意：不启动后台协程；同一个实例应被并发请求共享，内部用互斥锁串行化

Detail, error (*DetailSampler) Sample(context.Context ctx)
  参数：ctx — 请求上下文
  返回：本次采样的完整结果；RatesValid 为 false 表示这是首次采样或距上次超过 30 秒，速率与占比字段为 0
  错误码：仅在 ctx 被取消时返回错误；根目录不可读或单个文件缺失时不报错，返回零值与可用的字段

ProcessList, error (*DetailSampler) Processes(context.Context ctx)
  参数：ctx — 请求上下文
  返回：Valid 含义同上；Processes 为全部进程，按 PID 升序
  错误码：同上；单个进程读取失败时跳过
  注意：两次调用间隔不足 1 秒时返回上次结果
```

### HTTP 接口

```text
GET /api/v1/resmon/summary      登录即可；返回 Detail
GET /api/v1/resmon/processes    仅管理员，否则 403；返回 ProcessList
```

两条路由归属内部应用 `resource-manager`，未启用时不存在（404）。

### 前端（TypeScript，`web/src`）

```text
getResmonSummary(signal?: AbortSignal): Promise<ResmonDetail>     // api/resmon.ts
getResmonProcesses(signal?: AbortSignal): Promise<ProcessList>    // api/resmon.ts
useResmonPolling<T>(options: {
  fetcher: (signal?: AbortSignal) => Promise<T>  // 请求函数，可接收中止信号
  onData: (data: T) => void                     // 每次成功后的回调
  intervalMs?: number                           // 轮询间隔，默认 3000
  enabled?: () => boolean                       // 返回 false 时不请求
}): { start: () => void; stop: () => void; error: Ref<string> }
                                                // views/resmon/useResmonPolling.ts：页面不可见时暂停，作用域销毁时清除
```

## 数据结构

`Detail`（接口返回，不持久化）：

| 字段 | 类型 | 含义与单位 |
| --- | --- | --- |
| `hostname`、`uptimeSec` | string、uint64 | 主机名、运行时间（秒） |
| `ratesValid` | bool | 速率与占比是否有基线 |
| `cpu` | `CPUInfo` | 型号 `model`、插槽 `sockets`、核心 `cores`、线程 `threads` |
| `cpuTimes` | `CPUTimes` | 使用率及分解 `usage`/`user`/`system`/`iowait`/`other`，0～100 |
| `load1`、`load5`、`load15` | float64 | 平均负载 |
| `mem` | `Memory` | 字节：`total`/`used`/`free`/`available`/`cached`/`buffers`/`swapTotal`/`swapUsed`/`swapFree` |
| `disks` | `[]Disk` | `device`、`mount`、`total`、`used`（字节）、`readBps`、`writeBps`、`busyPct`（上限 100）、`tracked`（磁盘计数能对上：同名设备，或经 `/sys/block/<dm-N>/dm/name` 对应到的设备映射）；只含挂载源以 `/dev/` 开头的条目 |
| `networks` | `[]NIC` | `name`、`receive`、`transmit`（字节/秒）、`rxBytes`、`txBytes`、`virtual`（是否虚拟接口：`/sys/class/net/<name>/device` 不存在） |
| `temperatures` | `[]Temperature` | 沿用现有监控的温度结构 |

`Process`：`pid`、`name`（可执行文件名，不含命令行参数）、`user`、`state`（`R/S/D/T/Z/I`）、`cpu`（占全机 CPU 能力的百分比）、`memory`（字节）、`readBps`、`writeBps`。

计算口径见设计文档第 2 节；要点：CPU 占比由 `/proc/stat` 相邻两次差分得到；进程 CPU% 的分母是全机 CPU 时间的增量，因此全部进程之和约等于总使用率；内存已用 = 总量 − 可用；网络合计只累加物理网卡（`virtual` 为 false）。

## 流程

1. 用户打开应用，前端每 3 秒请求一次 `summary`（仅「性能」分区激活时）或 `processes`（仅「进程」分区激活时）。
2. 后端采样并与上一次的累计值做差分，得到速率与占比；首次或间隔超过 30 秒时 `ratesValid`/`valid` 为 false。
3. 前端把数据追加到 60 点的滑动窗口并刷新曲线；首轮无效的数值显示「—」。
4. 页面不可见时暂停轮询；关闭窗口后不再请求，后台没有任何常驻任务。

## 依赖

- Go 标准库：`/proc` 与 `/sys` 文件读取；`os/user`（uid 到用户名）。
- 前端：Vue 3、uPlot（项目已有）、`web/src/stores/metrics.ts` 的 `formatBytes`。
- 权限：ffos 以 root 运行时能读取全部进程的 `/proc/<pid>/io`；非 root 运行时其它进程的读写速率为 0。

## 测试要点

- 采样器用假的 `/proc` 根目录：CPU 时间分解、内存口径、网络与磁盘速率、磁盘设备映射不到、首轮与基线失效、进程字段（名字含空格与括号）、CPU% 口径、节流。
- HTTP：两条接口的权限与响应形状；应用未启用时 404、启用时服务已构造。
- 前端：轮询的启停与容错、进程排序与持久化、首轮无效的显示、状态列中文、阈值变色。
- 曲线图（在 jsdom 里运行真实 uPlot 验证实际输出）：纵轴刻度按单位格式化并完整显示；图例在鼠标未悬停时显示每条序列最新点的值，并随数据更新。
- 浏览器验收：组件测试把曲线图打桩，图例、坐标轴与真实定时器只有真实浏览器才能覆盖；用无头 Chromium 登录并逐个分区截图。

对应用例见 `详细设计/测试设计/用例/resource-manager.md`。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-23 | 未定 | 新建：资源管理器的接口、数据结构与计算口径 |
| 2026-12-23 | 未定 | 实现完成（TASK-005）：按需采样器、两条只读接口、前端视图与轮询；独立审查后修正网卡虚拟标志与网络合计口径、磁盘过滤、曲线纵轴刻度格式化与图例显示最新值；签名已与实现核对 |
