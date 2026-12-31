# app-build 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | app-build |
| 关联设计 | 详细设计/app-build/README.md |
| 更新日期 | 2026-12-31 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-APPBUILD-001 | REQ-006 AC-1 | 仓库源码 | 读取 `internal/internalapps/apps.json` | 条目顺序固定（条目数随清单维护：TASK-006 交付时 5 个，TASK-005 新增资源管理器后 6 个，TASK-008 移除 `metrics` 后回到 5 个）；视图文件存在 | `internalapps.TestManifest`、`internalapps.TestParseManifestAcceptsValidInput`、`internalapps.TestParseManifestRejectsBadInput`、`internal-apps.test.ts`「loadManifest」 |
| TC-APPBUILD-002 | REQ-006 AC-6 | — | 用共享用例表逐条解析选择串 | 合法串得到对应 ID；空项/未知/重复报错 | `internalapps.TestParseSelectionCases`、`internalapps.TestSetEnabledAndIDs`、`internal-apps.test.ts`「parseSelection」 |
| TC-APPBUILD-003 | REQ-006 AC-6 | — | 解析 `bogus` | 错误信息含 `bogus` 与全部合法 ID | `internalapps.TestParseSelectionErrorListsValidApps` |
| TC-APPBUILD-004 | REQ-006 AC-6 | Node 环境 | `make build APPS=bogus` | 前端构建失败、make 中止、不产生二进制、`web/dist` 不被清空 | `tests/build_selection_test.sh` |
| TC-APPBUILD-005 | REQ-006 AC-6 | 已构建二进制 | 注入 `compileSelection=bogus` 的二进制执行 `serve` | 退出码 1；错误含合法 ID；不创建数据目录 | `internalapps.TestBuildSelectionUsesCompileSelection`、`tests/build_selection_test.sh` |
| TC-APPBUILD-006 | REQ-006 AC-2、AC-4 | 临时 SQLite | 默认构造 `httpapi.NewServer` 后请求全部路由 | 全部已注册 | `httpapi.TestInternalAppRouteOwnership` |
| TC-APPBUILD-007 | REQ-006 AC-3、AC-4 | 临时 SQLite | 仅启用单个应用后逐条请求路由 | 仅核心与该应用的路由已注册，其余 404 | `httpapi.TestInternalAppRouteOwnership`、`httpapi.TestInternalAppTrimmedServerServesEnabledApp` |
| TC-APPBUILD-008 | REQ-006 AC-3 | — | 源码新增路由而不归类 | 测试失败并指出未归类路由 | `httpapi.TestInternalAppRouteOwnership` |
| TC-APPBUILD-009 | REQ-006 AC-1、AC-2 | — | vitest 下读取内置应用 | 数量与 `apps.json` 一致（当前 5 个）；`isInternalAppEnabled` 全为 true | `registry.test.ts` |
| TC-APPBUILD-010 | REQ-006 AC-3 | — | 按 `files,settings` 渲染虚拟模块 | 只 import 两个视图；标记为 `{"apps":["files","settings"]}` | `internal-apps.test.ts`「renderVirtualModule」「ffosInternalAppsPlugin」 |
| TC-APPBUILD-011 | REQ-006 AC-6 | — | `FFOS_APPS=bogus` 且 `VITEST=true` | 不报错，按全量启用 | `internal-apps.test.ts`「vitest 下忽略 FFOS_APPS」 |
| TC-APPBUILD-012 | REQ-006 AC-5 | — | 仅启用 `settings` 挂载 SettingsView | 只显示用户管理；不请求 `getFileRoots`/`getSettings` | `SettingsView.trimmed.test.ts` |
| TC-APPBUILD-013 | REQ-006 AC-5 | — | 启用 `settings,resource-manager` 与 `settings,files` | 监控设置页签与文件页签各自独立显示 | `SettingsView.trimmed.test.ts` |
| TC-APPBUILD-014 | REQ-006 AC-5 | — | 启用 `files,settings` 挂载 DesktopShell | 2 个图标；`listApps` 未被调用 | `DesktopShell.trimmed.test.ts` |
| TC-APPBUILD-015 | REQ-006 AC-3 | 临时 SQLite | 用不同选择调用 `startComponents` | 未启用应用的组件为 nil；`files` 未启用不创建 `<data_root>/files` | `cmd/ffos.TestStartComponentsSelection`、`cmd/ffos.TestStartComponentsEnsureRootFailure` |
| TC-APPBUILD-016 | REQ-006 AC-7 | — | 一致性自检：无标记/一致/不一致/损坏 | 仅不一致与损坏报错 | `cmd/ffos.TestCheckSelectionConsistency`、`internalapps.TestParseSelectionFile` |
| TC-APPBUILD-017 | REQ-006 AC-3、AC-4 | Node、Go 环境 | 运行 `tests/build_selection_test.sh` | 裁剪产物的路由、目录、前端产物符合预期 | `tests/build_selection_test.sh` |
| TC-APPBUILD-018 | REQ-006 AC-7 | 已构建 | 前端全量、后端 `files` 的二进制启动 | 拒绝启动，退出码 1 | `tests/build_selection_test.sh` |
| TC-APPBUILD-019 | REQ-006 AC-2 | 全部单测通过 | `make build` 后运行 `tests/integration/run.sh` | 输出 `FFOS_SMOKE_OK` | `tests/integration/run.sh` |
| TC-APPBUILD-020 | REQ-007 AC-3 | 临时目录中没有 `.config` | 运行 `apps` 与 `source` | `apps` 输出空串；`source` 输出 `default` | `tools/kconfig/test_ffos_config.py` |
| TC-APPBUILD-021 | REQ-007 AC-2 | 临时 `.config` 关闭其中一项 | 运行 `apps` | 输出其余 ID，顺序同 Kconfig | `tools/kconfig/test_ffos_config.py` |
| TC-APPBUILD-022 | REQ-007 AC-5 | 临时 `.config` 全部关闭 | 运行 `apps`；`make build` | 非 0 退出并提示至少选择一个；`make build` 失败 | 单测 + `tests/kconfig_test.sh` |
| TC-APPBUILD-023 | REQ-007 AC-3 | `.config` 缺少一个条目 | 运行 `apps` | 缺少的条目按默认值编入 | 单测 + `tests/kconfig_test.sh` |
| TC-APPBUILD-024 | REQ-007 AC-4 | 复制一份 Kconfig 并删掉一个条目、改标题或调换顺序 | 运行 `check` | 非 0 退出，指出不一致 | `tools/kconfig/test_ffos_config.py` |
| TC-APPBUILD-025 | REQ-007 AC-5 | `.config` 含无法识别的行或不存在的符号 | 运行 `apps` 与 `check` | 非 0 退出 | 单测 + `tests/kconfig_test.sh` |
| TC-APPBUILD-026 | REQ-007 AC-3 | `.config` 缺少条目 | 运行 `olddefconfig` | `.config` 被补全，原有取值不变 | `tools/kconfig/test_ffos_config.py` |
| TC-APPBUILD-027 | REQ-007 AC-8 | — | 计算 `tools/kconfig/` 下三个第三方文件的哈希 | 与记录的值一致 | `tools/kconfig/test_ffos_config.py` |
| TC-APPBUILD-028 | REQ-007 AC-2、AC-3 | 临时 `.config` | 运行 `make -n build`（不带与带 `APPS`；在别的目录用 `-C`） | 展开的选择与来源符合优先级 | `tests/kconfig_test.sh` |
| TC-APPBUILD-029 | REQ-007 AC-2 | 临时 `.config` | 运行 `make build` | 产物的选择标记与 `.config` 一致 | `tests/kconfig_test.sh` |
| TC-APPBUILD-030 | REQ-007 AC-1 | 伪终端 | 运行菜单冒烟 | 菜单列出全部应用；取消一项并保存后 `.config` 正确 | `tests/kconfig_menu_smoke.py` |
| TC-APPBUILD-031 | REQ-007 AC-7 | 本地有裁剪的 `.config` | 运行 `tests/integration/run.sh` | 输出 `FFOS_SMOKE_OK`，产物为全量 | `tests/kconfig_test.sh` |
| TC-APPBUILD-032 | REQ-007 AC-6 | — | 在 `apps.json` 临时追加一条 | 除逐条元数据期望与守护表外，测试通过 | 手工检查 |
| TC-APPBUILD-033 | REQ-007 AC-9 | 全部单测通过 | 运行全量回归与文档检查 | 全部通过 | 各验证命令 |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果；Go 测试的「包.测试名」简写指「包路径 + 测试名」（如 `internal/apps.TestVerifyAppKey` 表示 `internal/apps` 包的 `TestVerifyAppKey`），前端测试写测试文件名（如 `registry.test.ts`）。
