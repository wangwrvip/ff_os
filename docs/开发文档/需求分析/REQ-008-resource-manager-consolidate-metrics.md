# REQ-008：资源管理器整合状态监控并移除状态监控应用

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-008 |
| 状态 | 已完成（真机验收待环境） |
| 涉及模块 | resource-manager |
| 关联任务 | TASK-008 |

## 背景

首次交付后 ffos 同时内置「状态监控」（`metrics`）与「资源管理器」（`resource-manager`）两个应用：

- 状态监控：后台每 2 秒采样，WebSocket 推送实时快照；SQLite 存 1 分钟聚合历史，前端展示概览卡片与 1h/6h/24h/7d 历史曲线（CPU、内存、网络、磁盘）。
- 资源管理器：前端每 3 秒轮询 `/api/v1/resmon/summary`，按需采样；展示概览、CPU、内存、网络三个子标签的 60 点实时曲线与进程列表。

2026-12-24 用户指出两者在概览指标（CPU、内存、网络、磁盘）与实时曲线上重叠，希望把状态监控独有的「1 小时 / 6 小时 / 24 小时 / 7 天分级历史曲线」做到资源管理器里，然后去掉状态监控应用，桌面只保留一个资源查看入口。

## 目标

- 只保留一个内置应用「资源管理器」（`resource-manager`），移除「状态监控」（`metrics`）的入口、接口、后台组件、前端视图与存储。
- 历史时间范围（1h / 6h / 24h / 7d）改为资源管理器内各子标签的曲线范围切换；范围栏同时提供「实时」档沿用现有 3 秒轮询的 60 点曲线。
- 状态监控独有的功能并入资源管理器：1/5/15 分钟负载显示在概览卡片中；系统设置的「监控设置」页签（采样间隔、历史保留天数）保留，启用条件从 `metrics` 改为 `resource-manager`。
- 去掉状态监控的 WebSocket 实时推送：实时数据统一走资源管理器现有 3 秒轮询；`/api/v1/ws`、`/api/v1/metrics/current`、`/api/v1/metrics/history` 不再提供。
- 接口与设置键迁移到 `resmon` 命名空间：历史接口 `GET /api/v1/resmon/history`；设置键 `metrics.sample_interval_seconds` / `metrics.retention_days` 改为 `resmon.sample_interval_seconds` / `resmon.retention_days`。
- 采样/历史后台任务归属 `resource-manager`：只有启用 `resource-manager` 时才启动采集器、历史聚合与清理任务；裁剪构建不含它时不启动任何后台任务。

## 范围

- 包含：
  - 移除 `metrics` 内部应用：清单条目、Kconfig 菜单项、前端 `MetricsView.vue` 及状态监控相关 API/store/WS 客户端、后端 `/api/v1/metrics/*` 与 `/api/v1/ws`、WebSocket Hub。
  - 资源管理器新增「磁盘」子标签（磁盘表 + 磁盘读写历史曲线），四个历史曲线分别归入 CPU/内存/网络/磁盘子标签。
  - 各子标签曲线区提供范围栏：「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」；「实时」用 3 秒轮询的 60 点曲线，历史档用 1 分钟聚合数据。
  - 概览卡片并入 1/5/15 分钟负载。
  - 历史接口与设置键迁移到 `resmon` 命名空间；采样间隔、保留天数继续由「监控设置」页签配置，热更新到采集器与历史聚合器。
  - 历史采集/聚合/清理组件按 `resource-manager` 的启用状态装配；`internal/metrics` 的采集器与历史继续复用，`Hub`/WebSocket 移除。
  - 核对并更新共享工具：`formatBytes` 迁至 `web/src/utils/format.ts`；`Temperature` 类型移至 `api/resmon.ts` 或公共位置。
  - 裁剪脚本、Kconfig、测试与验证脚本、前端产物 `web/dist` 及全部相关文档同步。
- 不包含：
  - 新写采样算法或历史聚合口径（沿用现有 `internal/metrics` 的实现，只改命名空间与归属）。
  - 不保留 `/api/v1/ws` 的兼容层或旧 `metrics.*` 设置键的迁移读取（见「待用户确认的决策」中的默认取法：旧键与旧表数据不迁移，见设计文档风险节）。
  - 独立应用包（`.opkg`）侧的状态监控应用（不存在）。
  - 引入新的图表库或 WebSocket 替代推送方案。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | 内置应用清单只剩 5 个，`metrics`（状态监控）条目被移除；Kconfig 与之保持一致；桌面不再出现「状态监控」图标与视图 | 测试 + 命令 |
| AC-2 | 资源管理器「性能」子标签为 概览 / CPU / 内存 / 网络 / 磁盘；概览卡片包含 1/5/15 分钟负载；磁盘子标签展示磁盘表与磁盘读写历史曲线 | 测试 |
| AC-3 | CPU、内存、网络、磁盘子标签的曲线区提供「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」范围切换；「实时」为 3 秒轮询 60 点曲线；历史档查询 `GET /api/v1/resmon/history` 并绘图 | 测试 + 浏览器验收 |
| AC-4 | 历史接口 `GET /api/v1/resmon/history` 登录即可访问；`/api/v1/metrics/current`、`/api/v1/metrics/history`、`/api/v1/ws` 返回 404；路由归属表与探针表同步 | 测试 |
| AC-5 | 后台历史采集与清理只在启用 `resource-manager` 时启动；裁剪掉 `resource-manager` 时不启动采集器与历史清理，且相关接口 404、桌面没有入口 | 测试 + 命令 |
| AC-6 | 系统设置「监控设置」页签在 `resource-manager` 编入时显示，读写设置键 `resmon.sample_interval_seconds`（1～5 秒）与 `resmon.retention_days`（1～90 天）并热更新到采集器与历史聚合器；旧 `metrics.*` 键不再被识别 | 测试 |
| AC-7 | 全量回归通过：`make test`、`make web-test`、`vue-tsc --noEmit`、`make build`、集成冒烟、裁剪脚本、`make test-kconfig`、`doc_lint` | 命令 |
| AC-8 | 文档同步：`README.md`、`docs/deploy.md`、`Kconfig` 帮助文本、`详细设计/resource-manager/README.md`、`详细设计/app-build/README.md`、`详细设计/ffos/README.md`、要求/设计/用例/测试记录与索引 | 命令 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-24 | 新建需求卡：资源管理器整合状态监控并移除状态监控应用（full 档位） |
| 2026-12-24 | 实现与验证完成：AC-1～AC-8 通过 TC-RESMON-027～032；状态改为已完成（真机验收待环境） | 用户指出状态监控与资源管理器功能重叠，希望把分级历史曲线并入资源管理器并去掉状态监控应用；合并方式、磁盘子标签、曲线范围切换、负载/监控设置/去 WebSocket/接口与设置键迁移经选择菜单确认 |
