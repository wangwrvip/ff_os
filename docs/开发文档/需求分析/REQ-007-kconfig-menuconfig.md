# REQ-007：Kconfig 与 make menuconfig 构建配置

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-007 |
| 状态 | 已完成（真实终端中操作菜单待人工验收） |
| 涉及模块 | app-build |
| 关联任务 | TASK-007 |

## 背景

TASK-006 让 ffos 可以按构建参数裁剪内置应用（`make build APPS=…`）。目前的选择方式是在命令行手写应用 ID；新增一个内置应用时，清单、测试、验证脚本和文档里有多处要跟着改。用户希望改成类似 Linux 内核的做法：用 `make menuconfig` 这种交互式菜单选择要编入的功能，新功能通过 Kconfig 登记到列表里。

## 目标

- `make menuconfig` 打开全屏菜单勾选内置应用，选择保存到仓库根的 `.config`（不入库）；`make build` 据此裁剪。
- 选择来源的优先级明确：命令行 `APPS` > `.config` > 默认全部；构建时打印本次携带的应用与来源。
- 新增一个内置应用时，功能登记只改 Kconfig 与清单两处；测试与验证脚本不再跟着改。
- 没有 `.config`、不带 `APPS` 时，构建结果与改造前一致。

## 范围

- 包含：
  - kconfiglib（14.1.0，ISC 许可）随仓库自带，放在 `tools/kconfig/`，不修改。
  - 仓库根的 `Kconfig`：每个内置应用一个布尔符号。
  - 配置脚本 `tools/kconfig/ffos_config.py`：读取选择、一致性检查、查看、补全。
  - Makefile：新增 `menuconfig`、`config-show`、`olddefconfig`、`test-kconfig` 目标，并在没有命令行 `APPS` 时读取 `.config`。
  - 仓库里会触发 `make build` 的脚本忽略开发者本地的 `.config`。
  - 测试与验证脚本里写死的应用列表改为从清单读取。
  - 端到端验证与菜单的自动冒烟；使用文档。
- 不包含：
  - 图形界面配置。
  - 按板卡命名的 defconfig 目标。
  - 把图标、视图路径、窗口尺寸等元数据放进 Kconfig（仍由 `apps.json` 保存）。
  - 自动化后端路由注册与前端视图的编写。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | `make menuconfig` 打开全屏菜单，列出全部内置应用，可勾选并保存到仓库根的 `.config` | 测试（伪终端冒烟）+ 人工验收 |
| AC-2 | 不带 `APPS` 的 `make build` 读取 `.config` 裁剪；构建开始时打印本次携带的应用与来源 | 测试 + 命令 |
| AC-3 | 选择来源优先级为命令行 `APPS` > `.config` > 默认全部；没有 `.config` 时行为与改造前一致 | 测试 + 命令 |
| AC-4 | Kconfig 与 `apps.json` 的 ID 集合、顺序、标题一致，由 `ffos_config.py check` 保证 | 测试 |
| AC-5 | 全部取消、`.config` 半损坏、Kconfig 与清单不一致时报错，不构建 | 测试 + 命令 |
| AC-6 | 新增内置应用时，测试与验证脚本里写死的应用列表不需要修改 | 手工检查 |
| AC-7 | 仓库里会触发 `make build` 的脚本不受本地 `.config` 影响 | 测试 + 命令 |
| AC-8 | 第三方库原样引入，许可文本随附，来源与哈希有记录，有测试防止被改动 | 测试 |
| AC-9 | 文档同步（`README.md`、`docs/deploy.md`、`详细设计/app-build/README.md`、`CLAUDE.md` 构建速查），全量回归通过 | 命令 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-24 | 新建需求卡：Kconfig 与 make menuconfig 构建配置（full 档位） | 用户希望用类似 Linux 的 make menuconfig 方式选择内置应用，新功能通过 Kconfig 登记；方案与设计经选择菜单确认 |
| 2026-12-24 | 实现与验证完成；AC-1～AC-9 均已通过（含伪终端菜单冒烟），状态更新为已完成（真实终端中操作菜单待人工验收） | TASK-007 实施与测试记录 |
