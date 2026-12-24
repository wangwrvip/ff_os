# ffos 资源管理器整合状态监控设计

更新日期：2026-12-24
关联任务：TASK-008（档位 full）
状态：已实现（2026-12-24）

## 背景与目标

ffos 当前内置两个资源相关的应用，功能重叠：

- **状态监控**（`metrics`）：后台每 2 秒采样并推送到 WebSocket；SQLite 存 1 分钟聚合历史，保留 7 天；前端展示概览卡片与 1h / 6h / 24h / 7d 历史曲线（CPU、内存、网络、磁盘）。
- **资源管理器**（`resource-manager`）：前端每 3 秒轮询 `/api/v1/resmon/summary`，按需采样、无后台任务；展示概览、CPU、内存、网络三个子标签的 60 点实时曲线与进程列表。

用户（2026-12-24）指出两者在概览指标与实时曲线上重复，希望把状态监控独有的分级历史曲线（1 小时 / 6 小时 / 24 小时 / 7 天）做到资源管理器里，然后去掉状态监控应用。

已确认的决策（2026-12-24 选择菜单）：

1. 历史曲线并入资源管理器**各子标签内切换**；新增「**磁盘**」子标签（磁盘表 + 磁盘读写历史曲线），四个历史图各有归属。
2. 各子标签的曲线区上方放一个**范围栏**：「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」。选「实时」用现有 3 秒轮询的 60 点曲线；选历史档查询 1 分钟聚合数据并绘制同一张图。
3. 状态监控独有功能处理：**负载（1/5/15 分钟）并入概览卡片**；**保留系统设置的「监控设置」页签**（启用条件从 `metrics` 改为 `resource-manager`）；**去掉 WebSocket 推送**（实时数据统一走资源管理器 3 秒轮询）；**接口与设置键迁移** 到 `resmon` 命名空间。

目标：

- 内置应用只剩 5 个：文件管理、设备管理、资源管理器、应用中心、系统设置；`metrics` 条目与状态监控视图/接口/后台任务全部移除。
- 资源管理器「性能」子标签为 概览 / CPU / 内存 / 网络 / 磁盘；每个子标签的曲线区可切换「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」。
- 采集历史的后台任务归属 `resource-manager`：启用它才启动，裁剪掉时不启动任何后台任务。
- 接口与设置键迁移到 `resmon` 命名空间；不带旧键兼容层。

## 非目标

- 不重写采样算法与历史聚合口径（沿用现有 `internal/metrics/collector.go`、`history.go`、`detail.go` 的实现）。
- 不保留 `/api/v1/ws` 的兼容层，不迁移旧 `metrics.*` 设置键与旧 `metrics_history` 表数据（见「风险与应对」）。
- 不引入新图表库或 WebSocket 替代推送方案。
- 不改进程列表、磁盘繁忙口径、网卡虚拟判定等既有功能。

## 现有实现与改动面

### 后端（Go）

- `internal/internalapps/apps.json`：删除 `metrics` 条目（`状态监控`，`MetricsView.vue`）；`resource-manager` 的宽度/高度不变。
- `Kconfig`：删除 `config APP_METRICS` 段；`CONFIG_APP_RESOURCE_MANAGER` 的帮助文本补充历史曲线、后台采样与历史清理、监控设置页签的说明；「状态监控」不再作为可选项。
- `cmd/ffos/main.go`：
  - `startComponents`：把 `if selection.Enabled("metrics")` 改为 `if selection.Enabled("resource-manager")`；不再创建 `metrics.Hub`，只创建 `Collector`、`History` 并启动采集与清理协程。注意采集器的 `Snapshot` 回调不再 `Publish` 到 Hub，只 `Record` 历史。
  - `loadMetricsSettings`：读 `resmon.sample_interval_seconds` 与 `resmon.retention_days`。
  - `serveComponents.hub` 字段删除；`flushHistory` 判断 `history == nil` 不变。
  - 相关注释改「状态监控」为「资源管理器历史」。
- `internal/httpapi/server.go`：
  - 删除 `hub *metrics.Hub` 字段、`WithMetrics` 中 `hub` 参数或改为 `WithResmonHistory(history *metrics.History)`。**改造方案**：`WithMetrics(collector, history)` 改为 `WithResmonHistory(collector *metrics.Collector, history *metrics.History)` 或保持选项名 `WithMetrics` 但去掉 hub 参数；由 `resource-manager` 启用时构造默认 `Collector`/`History`；删除 `h` hub 默认构造。
  - `initAppServices`：删除 `Enabled("metrics")` 分支，合并到 `Enabled("resource-manager")` 分支（构造 `DetailSampler`、`Collector`、`History`）。
  - `routes`：删除 `registerMetricsRoutes` 与 `/api/v1/ws`；`registerResmonRoutes` 增加 `GET /api/v1/resmon/history`（`requireUser`）。
  - `handleWS` 与 `ws.go`：删除（WebSocket 只在状态监控里用于推送 metrics；当前其他应用是否使用 `/api/v1/ws`？见下）。
  - `settings_handlers.go`：`settingsDefaults`/`settingsRules` 键改为 `resmon.sample_interval_seconds`、`resmon.retention_days`；`applyMetricsSettings` 读取新键（并改名 `applyResmonSettings`）。
- `ws.go` 归属核查：目前 `/api/v1/ws` 只服务于 metrics 推送；SSH 应用与网关有自己的 WebSocket 端点（`/apps/<id>/ws`）。删除 `ws.go` 与 `ws_test.go` 时需确认 `internal/gateway`、集成脚本、`tests/build_selection_test.sh` 的 `/api/v1/ws` 引用一并移除。若发现其他调用方则保留路由并只移除 metrics 订阅语义——实现前先 grep 确认。
- `internal/httpapi/internal_apps_test.go`：`routeOwners` 删除 `metrics` 三条、`resource-manager` 增加 `GET /api/v1/resmon/history`；`internal_apps_probe_test.go` 的 `appProbe` 删除 `metrics`；`cmd/ffos/serve_selection_test.go` 的 `metrics bool` 改为按 `resource-manager` 断言组件装配。
- `internal/metrics/hub.go` 与 `hub` 相关测试：删除（WebSocket 推送不再使用）。`collector.go` 保留但注释里「供前端与 WebSocket 使用」更新为资源管理器历史与实时（若实时采样不再用 Snapshot，则可注明仅用于历史）。
- `internal/httpapi/metrics_handlers.go`：删除 `handleMetricsCurrent`/`handleMetricsHistory`；`resmon_handlers.go` 新增 `handleResmonHistory`（参数校验同原 `handleMetricsHistory`：`metric` 必填，`from`/`to` 可选，默认 now-3600~now，`from <= to`，错误码 `METRICS_INVALID` → 改为 `RESMON_INVALID`）。

### 前端（TypeScript / Vue）

- `web/src/views/MetricsView.vue` 与 `MetricsView.test.ts`：删除。
- `web/src/api/metrics.ts`：删除；`Temperature` 类型迁到 `web/src/api/resmon.ts`（或 `web/src/api/types.ts`），`ResmonDetail`/`ResmonOverview` 等的导入同步。
- `web/src/api/ws.ts` 与 `ws.test.ts`：删除（metrics WebSocket 客户端）；`web/src/stores/metrics.ts` 中 `applySnapshot`/`loadHistory` 删除或迁移为资源管理器历史 store；`formatBytes` 迁至 `web/src/utils/format.ts`（已有同名函数，去重）；相关导入改为从 `utils/format` 导入（`ResmonOverview.vue`、`ResmonMemory.vue`、`ResmonProcesses.vue`、`api/resmon.ts` 等）。
- `web/src/stores/metrics.ts` 与 `metrics.test.ts`：若保留历史 store，改名为 `stores/resmonHistory.ts`（或并入资源管理器本地状态）；`metrics.test.ts` 改写为历史加载测试。
- `web/src/views/ResourceMonitorView.vue`：
  - 子标签 `PerformanceTab` 增加 `'disk'`；`TABS` 为 概览 / CPU / 内存 / 网络 / 磁盘。
  - 新增磁盘面板 `web/src/views/resmon/ResmonDisk.vue`：磁盘表（沿用原概览中的磁盘表，或从概览移入？**决策：磁盘表保留在原概览卡片区不动，磁盘子标签只放磁盘读写历史曲线 + 每块磁盘的读写速率明细**——需要确认是「磁盘表 + 曲线」还是「曲线 + 明细」；设计取：磁盘子标签展示磁盘读写历史曲线与每盘当前读写速率/繁忙明细表，避免概览重复。见「待用户确认」）。
  - 范围栏组件：`web/src/views/resmon/ResmonRangeBar.vue`（或各子面板共用 `useResmonRange`），范围键 `'live' | '1h' | '6h' | '24h' | '7d'`；「实时」对应现有 60 点滑动曲线；历史档调用 `getResmonHistory(metric, from, to)` 并渲染历史折线。
  - 各子面板（`ResmonOverview.vue`、`ResmonCpu.vue`、`ResmonMemory.vue`、`ResmonNetwork.vue`、`ResmonDisk.vue`）的曲线区：实时/历史切换；历史曲线复用 `ResmonLineChart`（或新增历史图表封装，单位与坐标轴格式化沿用 `formatRate`/`formatBytes`/`formatPercent`）。
  - 概览卡片加入「负载（1 / 5 / 15 分钟）」：`ResmonOverview.vue` 显示 `load1/load5/load15`。
  - `ResourceMonitorView.vue` 的轮询保持 3 秒；历史档加载不依赖轮询，切换范围或子标签时按需查询。
- `web/src/views/SettingsView.vue`：`metricsEnabled` 改为 `isInternalAppEnabled('resource-manager')` 或新常量 `resmonEnabled`；设置键读写改为 `resmon.sample_interval_seconds` / `resmon.retention_days`；页签标题「监控设置」「状态监控设置」改为「资源管理器设置」或保留「监控设置」（**决策：保留页签标题「监控设置」，说明调整**）；`SettingsView.test.ts`、`SettingsView.trimmed.test.ts` 同步。
- `web/src/apps/registry.ts` 与 `registry.test.ts`、`web/build/internal-apps.test.ts` 的 `MANIFEST_ORDER`、`tests/build_selection_test.sh` 的断言（`metrics-view`、`/api/v1/metrics/current`、`/api/v1/ws` 等）改为资源管理器相关，且全量应用数从 6 变 5。
- `web/dist`：重建全量产物（入库），应用数 5。

### 文档与测试

- `README.md`：内置应用表删除「状态监控」，资源管理器描述补充历史曲线、负载、监控设置；裁剪表删除 `metrics` 行、`resource-manager` 描述更新。
- `docs/deploy.md`：裁剪表同上。
- `Kconfig` 帮助文本与 `详细设计/app-build/README.md` 路由归属表（`metrics` 行删除，`resource-manager` 行加 history 与后台协程）。
- `详细设计/ffos/README.md`：接口清单去掉 `/api/v1/metrics/*` 与 `/api/v1/ws`，补 `/api/v1/resmon/history`；「指标 2 秒采样 → WebSocket 推送」流程改为「资源管理器后台采样 + 聚合历史」。
- `详细设计/resource-manager/README.md`：模块概述/职责/接口/数据结构/流程/依赖/测试要点更新。
- `详细设计/测试设计/用例/resource-manager.md`：追加 TC-RESMON-027 起的整合用例；`用例/ffos.md` 中 TC-FFOS-003/010/011（WebSocket、历史）更新为资源管理器历史或标注被取代。
- `需求分析/REQ-005-resource-manager-app.md`：范围与验收不再「不包含历史」，可标注由 REQ-008 扩展；REQ-008 为本次需求卡。
- 测试记录（测试日志、用例执行记录、测试报告、证据）。

## 接口与设置键

| 项 | 原（状态监控） | 新（资源管理器） |
| --- | --- | --- |
| 历史查询 | `GET /api/v1/metrics/history?metric=&from=&to=` | `GET /api/v1/resmon/history?metric=&from=&to=`（登录即可） |
| 当前快照 | `GET /api/v1/metrics/current` | 删除（实时数据走 `/api/v1/resmon/summary` 3 秒轮询） |
| WebSocket | `GET /api/v1/ws`（订阅 metrics） | 删除 |
| 采样间隔设置键 | `metrics.sample_interval_seconds`（1～5 秒） | `resmon.sample_interval_seconds`（1～5 秒） |
| 历史保留设置键 | `metrics.retention_days`（1～90 天） | `resmon.retention_days`（1～90 天） |
| 错误码 | `METRICS_INVALID` | `RESMON_INVALID` |

历史指标名保持原样（`cpu.usage`、`load.1`、`memory.used`、`memory.total`、`disk.used`、`disk.read_bps`、`disk.write_bps`、`net.rx_bps`、`net.tx_bps`、`temp.celsius`），表 `metrics_history` 名称保留（避免不必要迁移）；采集/聚合继续由 `internal/metrics` 的 `Collector`/`History` 完成。

## 依赖与组件归属

- `resource-manager` 启用时：`httpapi` 构造 `DetailSampler`、`Collector`、`History`；`serve` 的 `startComponents` 启动采集协程与每日历史清理协程（采样间隔与保留天数从 `settings` 表读取，可被监控设置页签热更新）。
- `resource-manager` 未启用时：不构造上述组件、不启动协程；`/api/v1/resmon/*` 路由 404。
- `Hub` 与 WebSocket 服务删除；`Collector` 的 `Snapshot` 回调直接 `history.Record`。
- 前端共享：`formatBytes` 统一使用 `web/src/utils/format.ts`；`Temperature` 类型由 `api/resmon.ts` 导出。

## 风险与应对

- **旧数据库设置键与历史数据**：旧 `metrics.*` 设置键不再被读取，用户已配置的采样间隔/保留天数退回默认（2 秒 / 7 天）；旧 `metrics_history` 数据仍按原指标名可被 `/api/v1/resmon/history` 查询（表名不变），无需迁移。文档需注明旧设置键不再生效。
- **删除 `ws.go` 的连锁引用**：实现前先 `rg "/api/v1/ws|handleWS|metrics.Hub"` 确认除 metrics 外无其他使用方（网关/SSH 独立端点不受影响）；集成与裁剪脚本相应断言删除。
- **`web/dist` 是入库文件**：改动后必须 `make web-build`（无本地 `.config` 时全量）重建并确认标记文件为 5 个应用。
- **`tests/kconfig_test.sh` 与 `tests/build_selection_test.sh` 写死 `metrics` 的用例**：需改为 `resource-manager` 被裁时的断言（`GET /api/v1/resmon/summary` 404、无 `resource-monitor-view`、无后台协程）。
- **历史曲线指标的多标签**：`net.*` 按网卡名、`disk.*` 按设备、`memory.*` 全局、`cpu.usage` 全局；历史图表需沿用原 `MetricsView` 的按 label 拆序列逻辑（或迁移到公共函数）。
- **范围切换与轮询并发**：切换历史档时取消在途历史请求（AbortController/序号），避免旧范围结果覆盖新范围。
- **概览磁盘表与磁盘子标签重复**：通过让概览保留精简磁盘表、磁盘子标签放历史曲线与每盘速率明细避免重复（见待确认）。

## 设计取法（已按此实现）

1. 概览仍保留磁盘容量/读写速率表（原样），磁盘子标签放磁盘读写历史曲线 + 每盘当前读写速率与繁忙明细。
2. 设置页签标题保留「监控设置」，表单标题「资源管理器设置」。
3. 旧 `metrics.*` 设置键与旧历史表数据不迁移（旧数据仍可按指标名查询）；文档说明默认值回退。
4. 历史指标名与 `metrics_history` 表名保持不变，只迁移接口路径与设置键前缀。
5. 删除 `/api/v1/ws` 与 `internal/metrics/hub.go`（若无其他使用方）。
