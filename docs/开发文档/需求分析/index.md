# 需求分析

| 属性 | 值 |
| --- | --- |
| 当前版本 | 未定 |
| 更新日期 | 2026-12-22 |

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
