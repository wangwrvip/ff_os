# resource-manager 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | resource-manager |
| 关联设计 | 详细设计/resource-manager/README.md |
| 更新日期 | 2026-12-31 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-RESMON-001 | REQ-005 AC-1 | 仓库源码；默认构建 | 读取清单；挂载桌面 | 清单包含 `resource-manager`（当前位于 `devices` 之后、`apps` 之前；TASK-005 交付时位于 `metrics` 之后，TASK-008 已移除 `metrics`；标题「资源管理器」，视图 `ResourceMonitorView.vue`）；桌面内置应用图标数量与清单一致（当前 5 个） | `internalapps.TestManifest`、`registry.test.ts`、`DesktopShell.test.ts` |
| TC-RESMON-002 | REQ-005 AC-6 | 假的 `/proc` 根目录（`Options.Root`） | 写入两份 `/proc/stat` 后采样两次 | `User`、`System`、`IOWait`、`Other` 等于手算的百分比，四者之和等于 `Usage`，且 `Usage = 100 − Δidle/Δtotal×100` | `metrics.TestDetailSamplerCPUTimes` |
| TC-RESMON-003 | REQ-005 AC-6 | 假的 `/proc` 根目录（`Options.Root`） | 写入 `/proc/meminfo` 与 `/proc/cpuinfo` 后采样 | `Used = Total − Available`；`Cached = Cached + SReclaimable`；`SwapUsed = SwapTotal − SwapFree`；单位为字节；CPU 型号与线程数正确；型号取不到时回退 | `metrics.TestDetailSamplerMemory`、`metrics.TestDetailSamplerCPUInfoFallback` |
| TC-RESMON-004 | REQ-005 AC-6 | 假的 `/proc` 根目录（`Options.Root`） | `/proc/cpuinfo` 写入双插槽、每个插槽多个逻辑 CPU 条目 | 核心数按插槽各取一次再求和，不随逻辑 CPU 条目数成倍增加 | `metrics.TestDetailSamplerCPUCoresPerSocket` |
| TC-RESMON-005 | REQ-005 AC-6 | 假的 `/proc` 根目录（`Options.Root`） | 写入两份 `/proc/net/dev`、`/proc/mounts`、`/proc/diskstats` 与 `/sys/class/net` 后采样两次 | 网卡速率为差分值，`lo` 不出现；`/sys/class/net/<name>/device` 不存在的网卡 `virtual=true`；diskstats 中找得到的设备 `tracked=true` 且读速、写速、繁忙为手算值；找不到的 `tracked=false`；`fuse.portal`、`fusectl` 不出现在磁盘表中；LVM 挂载源经 `dm/name` 对应到 `dm-N` 并算出速率 | `metrics.TestDetailSamplerRates`、`metrics.TestDetailSamplerNetworkVirtual`、`metrics.TestDetailSamplerMapperDevice` |
| TC-RESMON-006 | REQ-005 AC-6 | 假的 `/proc` 根目录（`Options.Root`） | 让某设备的 `io_ticks` 增量大于两次采样之间的毫秒数 | 该设备的 `BusyPct` 为 100，`Tracked` 仍为 true | `metrics.TestDetailSamplerBusyPctCapped` |
| TC-RESMON-007 | REQ-005 AC-5、AC-6 | 假的 `/proc` 根目录（`Options.Root`） | 首次采样；30 秒内再采样；把时钟拨到 31 秒后采样 | 首次 `ratesValid=false` 且速率为 0；30 秒内为 true；超过 30 秒再次为 false | `metrics.TestDetailSamplerBaseline` |
| TC-RESMON-008 | REQ-005 AC-4、AC-6 | 假的 `/proc` 根目录（`Options.Root`） | 建多个假进程目录（名字含空格与括号、缺少 `io` 文件、遍历中消失）后采样两次 | 名称、PID、状态正确；`CPU` 等于 Δ(utime+stime)/Δtotal×100，全部进程之和约等于总使用率；内存等于 rss × 页大小；读写速率为差分值；读不到 `io` 的速率为 0 且不报错；首次 `valid=false`；用户名查不到时显示数字 | `metrics.TestDetailSamplerProcesses`、`metrics.TestDetailSamplerProcessUserFallback` |
| TC-RESMON-009 | REQ-005 AC-5 | 假的 `/proc` 根目录（`Options.Root`） | 1 秒内连续调用两次进程列表；1 秒后再调用 | 第二次返回上次结果；之后重新采样 | `metrics.TestDetailSamplerProcessesThrottle` |
| TC-RESMON-010 | REQ-005 AC-5 | 空的根目录；已取消的 ctx | 分别调用 `Sample` 与 `Processes` | 空根目录不报错，返回零值与空切片（不是 nil）；ctx 已取消时返回错误 | `metrics.TestDetailSamplerMissingFiles`、`metrics.TestDetailSamplerContextCanceled` |
| TC-RESMON-011 | REQ-005 AC-5 | 临时 SQLite | 未登录与管理员分别请求 `GET /api/v1/resmon/summary` | 未登录 401；管理员 200，响应含全部约定字段，数组字段为 `[]` 而不是 `null`；不注入采样器时由服务端构造默认实例 | `httpapi.TestResmonSummary` |
| TC-RESMON-012 | REQ-005 AC-5 | 临时 SQLite | 未登录、普通用户、管理员分别请求 `GET /api/v1/resmon/processes` | 依次为 401、403、200；200 的响应含 `valid` 与 `processes` | `httpapi.TestResmonProcessesAdminOnly` |
| TC-RESMON-013 | REQ-005 AC-7 | 临时 SQLite | 仅启用单个应用后逐条请求两条接口 | 仅启用 `resource-manager` 时两条接口已注册且服务已构造；未启用时 404 | `httpapi.TestInternalAppRouteOwnership`、`httpapi.TestInternalAppTrimmedServerServesEnabledApp` |
| TC-RESMON-014 | REQ-005 AC-2、AC-5 | vitest | 启动轮询；请求失败；页面隐藏再恢复；`enabled()` 变化；销毁作用域 | 立即请求一次后每 3000 毫秒一次，重复 `start()` 不叠加定时器；失败时 `error` 为可读文案且轮询继续，成功后清空；页面不可见时不请求，恢复可见后立即请求；`enabled()` 为 false 时不请求；同一时刻只有一个请求；`stop()` 中止进行中的请求且不记为错误；作用域销毁后不再请求 | `useResmonPolling.test.ts` |
| TC-RESMON-015 | REQ-005 AC-3 | vitest | 向曲线窗口推入有效帧、无效帧、缺失序列值与超过 60 个点 | 有效帧追加一点；无效帧沿用上一个点（窗口为空时忽略）；缺失的序列值沿用上一个点；超过 60 点时丢弃最旧的点；不修改传入的窗口；新帧只调用 `setData`，卸载时 `destroy` | `ResmonLineChart.test.ts` |
| TC-RESMON-016 | REQ-005 AC-2 | vitest | 渲染 `ratesValid` 为 true 的概览 | 出现主机名、运行时间、CPU、内存、网络合计与磁盘表（每盘一行）；网络合计只累加物理网卡，虚拟网卡的流量不计入 | `ResmonOverview.test.ts` |
| TC-RESMON-017 | REQ-005 AC-2 | vitest | `ratesValid` 为 false；某磁盘 `tracked` 为 false；一张物理网卡都没有 | 速率与占比显示「—」而不是 0，容量照常；该磁盘行的读速、写速与繁忙显示「—」；网络合计显示「—」，不退回去累加虚拟网卡 | `ResmonOverview.test.ts` |
| TC-RESMON-018 | REQ-005 AC-2 | vitest | CPU 最高温度 66°C 与 76°C；磁盘繁忙 75% 与 95%；没有温度传感器 | 分别使用警告类名、危险类名；没有传感器时最高温度显示「—」且不带阈值类名 | `ResmonOverview.test.ts` |
| TC-RESMON-019 | REQ-005 AC-3 | vitest | 渲染多张网卡（物理与虚拟）；点击网卡卡片 | 「全部合计」只累加物理网卡；虚拟网卡保留卡片、标注「虚拟」并排在物理网卡之后；点击卡片后曲线切换到该网卡；没有物理网卡时「全部合计」显示「—」且曲线不画 | `ResmonNetwork.test.ts` |
| TC-RESMON-020 | REQ-005 AC-4 | vitest | 渲染进程表；点击列头；重新挂载；`localStorage` 中的记录损坏 | 默认按 CPU 降序（相同按 PID 升序）；点击列头降序、再点一次升序，表头标记方向；排序方式写入 `localStorage` 并在重新挂载后沿用，记录损坏时回退且不报错；状态列显示中文，未知状态原样显示；`valid` 为 false 时 CPU 与读写速率显示「—」；表内没有任何操作按钮 | `ResmonProcesses.test.ts` |
| TC-RESMON-021 | REQ-005 AC-1、AC-2、AC-4 | vitest | 挂载主视图；切换分区与子标签；非管理员打开「进程」；请求失败；卸载 | 默认「性能 › 概览」并只启动 summary 轮询；切到「进程」后停止 summary、启动 processes，切回后相反；非管理员显示提示且不请求进程列表；请求失败时保留上次数据并提示，恢复后提示消失；卸载后停止轮询 | `ResourceMonitorView.test.ts` |
| TC-RESMON-022 | REQ-005 AC-7、AC-8 | Node、Go 环境 | 运行 `bash tests/build_selection_test.sh` | `files,settings` 构建中 `/api/v1/resmon/summary` 为 404、产物不含 `resource-monitor-view`；全量产物包含它；输出 `FFOS_BUILD_SELECTION_OK` | `tests/build_selection_test.sh` |
| TC-RESMON-023 | REQ-005 AC-8 | 全部单测通过 | `make build` 后运行集成冒烟 | 输出 `FFOS_SMOKE_OK`，默认构建行为不变 | `tests/integration/run.sh` |
| TC-RESMON-024 | REQ-005 AC-3 | vitest（运行真实 uPlot） | 以字节量级的数值渲染曲线 | 纵轴刻度显示为「9.3 GB」这样的可读单位并完整显示，不被裁剪；内存与网络面板各自传入字节、速率的格式化函数 | `ResmonLineChart.legend.test.ts`、`ResmonMemory.test.ts` |
| TC-RESMON-025 | REQ-005 AC-3 | vitest（运行真实 uPlot） | 鼠标未悬停时创建图表并推入新数据 | 图例显示每条序列最新点的值与时间，随数据更新而刷新；窗口为空的序列显示「—」 | `ResmonLineChart.legend.test.ts` |
| TC-RESMON-026 | REQ-005 AC-1～AC-4 | Chromium 无头浏览器 | 登录、打开应用、切换各分区、点击排序列头 | 应用每 3 秒请求一次；各面板显示真实数据；进程表排序与持久化生效；表内没有操作按钮；没有页面异常 | 浏览器验收（临时工具；证据 `测试记录/证据/task-005-browser.log` 与截图） |
| TC-RESMON-027 | REQ-008 AC-1 | 仓库源码；默认构建 | 读取清单、Kconfig 与桌面 | 清单只剩 5 个应用且不含 `metrics`；Kconfig 与之一致；桌面不再出现「状态监控」 | `internalapps`、`tools/kconfig`、`registry.test.ts` |
| TC-RESMON-028 | REQ-008 AC-2、AC-3 | vitest + 无头 Chromium | 挂载资源管理器，切换各子标签与范围栏；浏览器打开各子标签并切换历史档 | 子标签含「磁盘」；概览卡片显示 1/5/15 分钟负载；磁盘子标签显示磁盘读写历史曲线；范围栏含「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」并触发对应查询；历史档无点（空库/加载中/失败）时保持空图与图例「—」，不回退实时曲线，切换范围立即清空旧点 | `ResourceMonitorView.test.ts`、`useResmonHistory.test.ts`、各面板测试、`测试记录/证据/task-008-browser.log` |
| TC-RESMON-029 | REQ-008 AC-3、AC-4 | 临时 SQLite | 未登录/管理员分别请求 `GET /api/v1/resmon/history`，并请求旧接口 | history 未登录 401、管理员 200 且参数校验返回 400（原 `METRICS_INVALID` 改为 `RESMON_INVALID`）；`/api/v1/metrics/current`、`/api/v1/metrics/history`、`/api/v1/ws` 为 404 | `httpapi` 测试、归属表与探针表 |
| TC-RESMON-030 | REQ-008 AC-5 | 临时 SQLite / 裁剪构建 | 仅启用 `resource-manager` 与不含它两种构建 | 启用时采集器与历史清理协程启动、接口可用；裁剪时不启动后台协程且 `/api/v1/resmon/*` 404、桌面无入口 | `cmd/ffos/serve_selection_test.go`、`tests/build_selection_test.sh` |
| TC-RESMON-031 | REQ-008 AC-6 | 临时 SQLite / vitest | 读写设置与「监控设置」页签 | 页签仅在 `resource-manager` 编入时显示；读写 `resmon.sample_interval_seconds`（1～5）与 `resmon.retention_days`（1～90）并热更新；旧 `metrics.*` 键被拒绝 | `httpapi/settings_handlers_test.go`、`SettingsView.test.ts`、`SettingsView.trimmed.test.ts` |
| TC-RESMON-032 | REQ-008 AC-7 | 全部单测通过 | 运行全量回归与裁剪/配置脚本 | `make test`、`make web-test`、`vue-tsc`、`make build`、集成冒烟、`tests/build_selection_test.sh`、`make test-kconfig`、`doc_lint` 全部通过 | 各验证命令 |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果；Go 测试的「包.测试名」简写指「包路径 + 测试名」（如 `internal/apps.TestVerifyAppKey` 表示 `internal/apps` 包的 `TestVerifyAppKey`），前端测试写测试文件名（如 `registry.test.ts`）。
