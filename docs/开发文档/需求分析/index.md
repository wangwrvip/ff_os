# 需求分析

| 属性 | 值 |
| --- | --- |
| 当前版本 | 未定 |
| 更新日期 | 2026-12-26 |

## 命名规则

- 需求编号全局递增，格式为 `REQ-<三位序号>`，例如 `REQ-001`。
- 每份需求一张卡，文件放在 `docs/开发文档/需求分析/REQ-001-<名称>.md`。
- 纯重构、杂务可以没有需求卡，在任务导航的需求列写 `—`。

## 需求总表

| 编号 | 标题 | 状态 | 模块 | 验收标准 | 文档 |
| --- | --- | --- | --- | --- | --- |
| REQ-001 | ffos Web 管理桌面第一版 | 已完成（QEMU/root 验收待环境） | ffos | 见 `REQ-001-ffos-web-desktop.md` 的 AC-1～AC-7 | [REQ-001-ffos-web-desktop.md](REQ-001-ffos-web-desktop.md) |
| REQ-002 | ffos SSH 终端应用 | 已完成（root+systemd/QEMU 验收待环境） | ssh-app | 见 `REQ-002-ssh-terminal-app.md` 的 AC-1～AC-8 | [REQ-002-ssh-terminal-app.md](REQ-002-ssh-terminal-app.md) |
| REQ-003 | 独立应用工程模板与 ffos-app 开发 CLI | 已完成 | app-sdk | 见 `REQ-003-app-sdk-template.md` 的 AC-1～AC-8 | [REQ-003-app-sdk-template.md](REQ-003-app-sdk-template.md) |
| REQ-004 | ffos 应用安装授权 key | 已完成（root+systemd 实装待环境） | app-auth | 见 `REQ-004-app-key.md` 的 AC-1～AC-8（AC-2/4/8 含权限绑定） | [REQ-004-app-key.md](REQ-004-app-key.md) |
| REQ-005 | 资源管理器内置应用 | 已完成（真机验收待环境） | resource-manager | 见 `REQ-005-resource-manager-app.md` 的 AC-1～AC-9 | [REQ-005-resource-manager-app.md](REQ-005-resource-manager-app.md) |
| REQ-006 | 内部应用清单与可配置裁剪编译 | 已完成 | app-build | 见 `REQ-006-internal-app-build.md` 的 AC-1～AC-8 | [REQ-006-internal-app-build.md](REQ-006-internal-app-build.md) |
| REQ-007 | Kconfig 与 make menuconfig 构建配置 | 已完成（真实终端中操作菜单待人工验收） | app-build | 见 `REQ-007-kconfig-menuconfig.md` 的 AC-1～AC-9 | [REQ-007-kconfig-menuconfig.md](REQ-007-kconfig-menuconfig.md) |
| REQ-008 | 资源管理器整合状态监控 | 已完成（真机验收待环境） | resource-manager | AC-1～AC-8（见需求卡） | [REQ-008-resource-manager-consolidate-metrics.md](REQ-008-resource-manager-consolidate-metrics.md) |

新增需求时复制 `_模板_需求卡.md`，填写后在总表补一行。

## 变更记录

| 日期 | 编号 | 变更内容 | 原因 |
| --- | --- | --- | --- |
| 2026-12-21 | REQ-001 | 新建需求卡：ffos Web 管理桌面第一版 | 第一版需求登记 |
| 2026-12-21 | REQ-001 | 实现完成并通过本机自动化/集成/资源验证；状态更新为已完成（QEMU/root 环境验收待补跑） | TASK-001 实施与测试记录 |
| 2026-12-22 | REQ-002 | 新建需求卡：ffos SSH 终端应用（应用包形态，本机+远程，密码+私钥，full 档位） | 用户提出 SSH 应用需求并确认四项决策 |
| 2026-12-22 | REQ-003 | 新建需求卡：独立应用工程模板与 ffos-app 开发 CLI（full 档位）；明确 TASK-002 作为独立工程示例 | 用户要求应用可独立工程化，方便后续他人开发 |
| 2026-12-22 | REQ-003 | 实现 app-template、internal/appdev 与 cmd/ffos-app（init/validate/pack/dev/version）；AC-1～AC-6、AC-8 已验证，AC-7 待 TASK-002 验收 | TASK-003 实施与测试记录 |
| 2026-12-22 | REQ-002 | 实现独立工程 `apps/ssh-terminal/`、后端 SSH 桥接与 TOFU known_hosts、离线 xterm.js 前端与 Host Bridge、测试/打包；root+systemd/QEMU 安装卸载待环境补跑；REQ-003 AC-7 随 TASK-002 验收通过 | TASK-002 实施与测试记录 |
| 2026-12-22 | REQ-004 | 新建需求卡：应用安装授权 key（full 档位） | 用户确认方案 B 并登记 TASK-004 |
| 2026-12-22 | REQ-004 | 实现与验证完成（Ed25519 离线验签、配置/403、CLI keygen/sign、模板/SSH/集成与全量回归）；状态更新为已完成（root+systemd 实装待环境） | TASK-004 实施与测试记录 |
| 2026-12-22 | REQ-004 | 补充 AC-8：`ffos-app sign --id/--name` 一条命令直签（无需应用目录），自动追加/更新授权列表 `app-key-list.json`，默认输出 `app-key.json`，保留 `--manifest` 兼容 | 用户要求简化 app-key.json 生成流程 |
| 2026-12-22 | REQ-004 | AC-8 补充 `--out` 目录语义：`--out <dir>` 输出 `<dir>/<appId>/app-key.json` 且自动递归创建目录；`.json` 后缀按文件路径兼容 | 用户要求 `--out /root/ffos-platform` 输出到 `/root/ffos-platform/$id/app-key.json` |
| 2026-12-23 | REQ-006 | 新建需求卡：内部应用清单与可配置裁剪编译（full 档位） | 用户希望资源紧缺的设备只安装部分内部应用，确认方案 A 并登记 TASK-006 |
| 2026-12-23 | REQ-006 | 实现与验证完成；AC-1～AC-8 均已通过，状态更新为已完成 | TASK-006 实施与测试记录 |
| 2026-12-24 | REQ-007 | 新建需求卡：Kconfig 与 make menuconfig 构建配置（full 档位） | 用户希望用类似 Linux 的 make menuconfig 方式选择内置应用，新功能通过 Kconfig 登记；方案与设计经选择菜单确认 |
| 2026-12-24 | REQ-007 | 实现与验证完成；AC-1～AC-9 均已通过，状态更新为已完成（真实终端中操作菜单待人工验收） | TASK-007 实施与测试记录 |
| 2026-12-23 | REQ-005 | 新建需求卡：资源管理器内置应用（full 档位） | 用户要求做一个类似飞牛资源管理器的内置应用；在 TASK-006 完成后开始 |
| 2026-12-23 | REQ-005 | 实现与验证完成；AC-1～AC-9 均已通过，状态更新为已完成（真机验收待环境） | TASK-005 实施与测试记录 |
| 2026-12-24 | REQ-008 | 新建需求卡：资源管理器整合状态监控并移除状态监控应用（full 档位） | 用户指出状态监控与资源管理器功能重叠，要求把分级历史曲线并入资源管理器并去掉状态监控应用；合并方式经选择菜单确认 |
| 2026-12-26 | REQ-004 | AC-2/4/8 补充权限绑定（`schemaVersion: 2` 签名含 `permissions`；`sign --permissions`；v1 key 仅兼容无权限应用）（TASK-009） | 用户要求把权限纳入 app-key 签名原文 |
