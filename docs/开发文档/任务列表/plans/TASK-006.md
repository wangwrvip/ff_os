# TASK-006 计划：内部应用清单与可配置裁剪编译

- 关联需求：`需求分析/REQ-006-internal-app-build.md`
- 关联设计：`详细设计/app-build/README.md`（完整设计：`docs/superpowers/specs/2026-12-23-ffos-internal-app-build-design.md`）
- 关联用例：`详细设计/测试设计/用例/app-build.md`
- 档位：full
- 状态：已完成

## 目标

提供一份内部应用清单，并通过构建参数 `APPS` 编译出只携带所选内部应用的 ffos：前端只打包选中应用的视图，后端只注册并启动选中应用的路由、服务与后台任务；不传参数时包含全部 5 个内部应用，行为与改造前一致；非法的应用 ID 在构建期与启动期都被拒绝。

## 范围

包含：机器可读清单 `internal/internalapps/apps.json` 与 Go 选择解析包；`httpapi` 按应用分组注册路由、按需构造服务；Vite 插件与虚拟模块裁剪前端视图；系统设置与桌面的跨应用页面降级；`ffos serve` 的选择校验、前后端一致性自检与后台组件按选择装配；Makefile 的 `APPS`、`OUTPUT` 参数；端到端裁剪验证脚本 `tests/build_selection_test.sh`；部署说明。

不包含：运行时配置白名单；用 Go build tags 剔除未选应用的 Go 模块；裁剪 `.opkg` 独立应用；按板卡命名的构建 profile；迁移现有内置应用的图标、标题与 API 路径。

## 用户已确认决策

- 采用方案 A：构建参数 `APPS` 裁剪前后端，默认全量；不传参数时行为与改造前一致。
- 现有 5 个内置应用（首版 `files`/`devices`/`metrics`/`apps`/`settings`；TASK-008 后 `metrics` 已替换为 `resource-manager`）全部可裁剪，不设「核心应用」；后续 TASK-005 的应用按同一机制登记。
- TASK-006 先于 TASK-005 实施。
- 设计文档于 2026-12-23 获用户确认（原话「确认设计，开始实施」）；实施方式为在本会话直接实现。

## 里程碑

1. **M1 文档基线**：需求卡、模块设计、用例、计划与索引登记。
2. **M2 清单与选择解析**：`internal/internalapps`（`apps.json`、`ParseSelection`、`BuildSelection`）与共享用例表。
3. **M3 后端路由裁剪**：`httpapi` 按应用分组注册路由、按需构造服务，路由归属完备性测试。
4. **M4 前端裁剪**：Vite 插件、虚拟模块 `virtual:ffos-internal-apps`、注册表接入、选择标记文件。
5. **M5 页面降级**：系统设置按 `files`/`resource-manager` 是否启用隐藏页签（首版为 `metrics`，TASK-008 后改为 `resource-manager`）；桌面在 `apps` 未启用时不请求应用列表。
6. **M6 启动装配**：`serve` 校验选择、自检前后端一致、按选择启动后台组件。
7. **M7 构建参数与端到端验证**：Makefile `APPS`/`OUTPUT`，`tests/build_selection_test.sh`。
8. **M8 文档回填与全量验证**：部署说明、`README.md`、测试记录与证据、进度记忆。

## 实施顺序

1. 实施计划：`docs/superpowers/plans/2026-12-23-ffos-internal-app-build.md`（8 个任务，含逐任务测试步骤）。
2. 每个任务先写失败测试再实现；M3 与 M4 互不依赖，其余按 M1～M8 顺序执行。
3. 最后运行全量单测、集成冒烟与裁剪验证脚本，回填文档。

## 验收

按 `需求分析/REQ-006-internal-app-build.md` 的 AC-1～AC-8 与 `TC-APPBUILD-001`～`TC-APPBUILD-019` 执行；完成后更新 `任务列表/index.md`、`需求分析/index.md`、测试记录与进度记忆。
