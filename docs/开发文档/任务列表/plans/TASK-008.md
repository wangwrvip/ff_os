# TASK-008 计划：资源管理器整合状态监控并移除状态监控应用

- 关联需求：`需求分析/REQ-008-resource-manager-consolidate-metrics.md`
- 关联设计：`详细设计/resource-manager/README.md`（完整设计：`docs/superpowers/specs/2026-12-24-ffos-resource-manager-consolidate-metrics-design.md`）
- 关联用例：`详细设计/测试设计/用例/resource-manager.md`
- 档位：full
- 状态：已完成（真机验收待环境）
- 完成日期：2026-12-24

## 目标

只保留一个内置应用「资源管理器」（`resource-manager`），移除「状态监控」（`metrics`）应用；把状态监控的 1h / 6h / 24h / 7d 历史曲线并入资源管理器的 CPU、内存、网络与新增的磁盘子标签（各子标签的曲线区提供「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」范围切换），负载并入概览，保留系统设置的「监控设置」页签，去掉 WebSocket 推送，接口与设置键迁移到 `resmon` 命名空间。

## 范围

包含：移除 `metrics` 内部应用（清单、Kconfig、前端 `MetricsView.vue` 与状态监控 API/store/WS 客户端、后端 `/api/v1/metrics/*` 与 `/api/v1/ws`、WebSocket Hub）；资源管理器新增「磁盘」子标签；各子标签曲线范围切换（实时 + 1h/6h/24h/7d 历史）；概览加入 1/5/15 分钟负载；历史接口 `GET /api/v1/resmon/history`；设置键迁移为 `resmon.sample_interval_seconds` / `resmon.retention_days`；采集/历史/清理后台组件归属 `resource-manager`；共享工具 `formatBytes` 迁移至 `web/src/utils/format.ts`；裁剪脚本、测试与验证脚本、`web/dist` 与文档同步。

不包含：新写采样或聚合口径；保留 WebSocket 或旧 `metrics.*` 设置键兼容层；引入图表库；独立应用包侧改动。

## 用户已确认决策

- 合并历史曲线放在资源管理器**各子标签内切换**（不是单独的「历史」子标签）；新增「磁盘」子标签承载磁盘表与磁盘读写历史曲线。
- 各子标签曲线区用一个范围栏：「实时 / 1 小时 / 6 小时 / 24 小时 / 7 天」；「实时」沿用现有 3 秒轮询 60 点曲线，历史档查询聚合数据。
- 状态监控独有功能：**负载并入概览**、**保留「监控设置」页签**（启用条件改为 `resource-manager`）、**去掉 WebSocket 推送**、**接口与设置键迁移**到 `resmon` 命名空间。
- 档位 full；设计经选择菜单确认（2026-12-24）。

## 里程碑

1. **M1 文档基线**：需求卡、设计草案、模块设计与用例补充、任务计划与索引。
2. **M2 后端接口与命名空间**：新增 `/api/v1/resmon/history`，移除 `/api/v1/metrics/*` 与 `/api/v1/ws`、Hub；设置键与设置接口迁移；路由归属表与探针表同步。
3. **M3 后台组件归属**：采集器、历史聚合与清理改为按 `resource-manager` 启用状态装配；`serve` 装配测试与裁剪脚本同步。
4. **M4 前端核心**：移除状态监控视图/API/store/WS 客户端；`formatBytes` 等共享工具迁移；子标签扩展「磁盘」；范围栏与历史曲线接入。
5. **M5 文档与索引收尾**：README、部署说明、Kconfig 帮助、设计/需求/用例与测试记录更新。
6. **M6 全量验证与收尾**：全量回归、裁剪脚本、`make test-kconfig`、浏览器验收、`doc_lint`，同步进度记忆。

## 实施顺序

1. 先写设计草案 `docs/superpowers/specs/2026-12-24-ffos-resource-manager-consolidate-metrics-design.md`（含接口、迁移与风险）。
2. 按 M2 → M3 → M4 依次实现，每一步先写失败测试再实现；M5 文档随改动同步。
3. 最后运行全量回归与裁剪验证，回填用例执行记录、测试报告与进度记忆。

## 验收

按 `需求分析/REQ-008-resource-manager-consolidate-metrics.md` 的 AC-1～AC-8 与 `详细设计/测试设计/用例/resource-manager.md` 新增用例执行；完成后更新 `任务列表/index.md`、`需求分析/index.md`、测试记录与进度记忆。
