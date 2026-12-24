# TASK-007 计划：Kconfig 与 make menuconfig 构建配置

- 关联需求：`需求分析/REQ-007-kconfig-menuconfig.md`
- 关联设计：`详细设计/app-build/README.md`（完整设计：`docs/superpowers/specs/2026-12-24-ffos-kconfig-menuconfig-design.md`）
- 关联用例：`详细设计/测试设计/用例/app-build.md`
- 档位：full
- 状态：已完成（真实终端中操作菜单待人工验收）

## 目标

用 `make menuconfig` 的全屏菜单选择要编入 ffos 的内置应用，选择保存到本地 `.config`，`make build` 据此裁剪；新增内置应用时，测试与验证脚本不再需要跟着改。

## 范围

包含：kconfiglib 随仓库自带（`tools/kconfig/`）；仓库根 `Kconfig`；配置脚本 `ffos_config.py`；Makefile 新目标与读取 `.config`；会触发构建的脚本忽略本地 `.config`；测试与验证脚本不再写死应用列表；端到端验证与菜单冒烟；文档。

不包含：图形界面配置；按板卡命名的 defconfig 目标；把元数据放进 Kconfig；修改 kconfiglib；自动化后端路由注册与前端视图编写。

## 用户已确认决策

- 采用真正的 Kconfig：kconfiglib 放进仓库，`make menuconfig` 是与 Linux 相同的全屏菜单。用户在知悉许可是 ISC、两个文件合计约 1.05 万行之后确认采用。
- 选择结果保存到仓库根的本地 `.config`（不入库）；`make build` 不带参数时读取它，`APPS=` 可临时覆盖，没有 `.config` 时默认全部。
- Kconfig 放菜单项（名称、标题、说明、默认值），`apps.json` 继续放图标、视图、窗口尺寸，由测试检查两边一一对应、顺序一致。
- 在菜单里把所有内置应用都取消勾选视为配置错误，不构建。
- 档位 full；设计于 2026-12-24 获用户批准；执行方式为本会话直接实现。

## 里程碑

1. **M1 文档基线**：需求卡、模块设计补充、用例、计划与索引。
2. **M2 kconfiglib 与 Kconfig**：引入第三方库，写 `Kconfig` 与读取选择的脚本。
3. **M3 一致性检查**：检查 Kconfig 与清单一致；查看与补全命令。
4. **M4 Makefile 接入**：读取 `.config`、优先级与来源提示；会触发构建的脚本隔离；端到端验证。
5. **M5 菜单冒烟**：在伪终端里驱动菜单并核对保存结果。
6. **M6 测试去硬编码**：测试与验证脚本里写死的应用列表改为取自清单。
7. **M7 文档收尾与全量验证**：使用文档、测试记录与证据。

## 实施顺序

1. 实施计划：`docs/superpowers/plans/2026-12-24-ffos-kconfig-menuconfig.md`（7 个任务，含逐任务测试步骤）。
2. 按任务编号顺序执行，每个任务先写失败测试再实现。
3. 最后运行全量回归、端到端验证与菜单冒烟，回填文档。

## 验收

按 `需求分析/REQ-007-kconfig-menuconfig.md` 的 AC-1～AC-9 与 `TC-APPBUILD-020`～`TC-APPBUILD-033` 执行；完成后更新 `任务列表/index.md`、`需求分析/index.md`、测试记录与进度记忆。
