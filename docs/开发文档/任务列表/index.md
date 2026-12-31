# 任务列表

| 属性 | 值 |
| --- | --- |
| 当前版本 | 未定 |
| 更新日期 | 2026-12-26 |

## 命名与证据目录

- 任务编号全局递增，至少三位补零，例如 `TASK-001`（超过 999 自然变成四位，如 `TASK-1000`）。
- 导航表「档位」列取 `tweak`（简单任务）/ `native`（常规功能：REQ + 设计 + 审核）/
  `full`（复杂任务，完整追溯）/ `hotfix`（bug 修复：错误修正文档 + 回归证据）；
  缺该列或空单元格按 `full` 处理。
- `记忆/进度记忆.md` 是任务总账：当前任务、计划与已完成记录都写在那里。
- 本文件只做导航：登记编号、标题、关联需求 / 设计 / 用例 / 审核与状态，不复制任务内容。
- 任务证据放在 `docs/开发文档/任务列表/res/TASK-<序号>/`。
- 复杂任务可选建计划文档 `plans/TASK-<序号>.md`，只放计划与决策，默认不建。
- 已完成任务早于 90 天或主表超过 100 条时，把最旧已完成任务移到 `归档/<年份>.md`
  （阈值见 `tools/doc_kit/config.json` 的 `limits.task_archive_days` / `task_archive_keep`）；
  `flow close` 与 `doc-kit flow archive --apply` 会自动归档，AI 检测到 lint I03 提醒后
  自行执行，无需用户输入命令。`doc-kit flow task show|list|search` 会跨主表与归档查询。

## 任务导航

新增任务时在总表补一行；三种视图保持链接一致。

| 编号 | 标题 | 需求 | 设计 | 用例 | 审核 | 模块 | 状态 | 档位 | 文档 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| TASK-001 | 实现 ffos Web 管理桌面第一版 | 需求分析/REQ-001-ffos-web-desktop.md | 详细设计/ffos/README.md | 详细设计/测试设计/用例/ffos.md | — | ffos | 已完成（QEMU/root 验收待环境） | full | [任务列表/plans/TASK-001.md](plans/TASK-001.md) |
| TASK-002 | 实现 SSH 终端应用（应用包） | 需求分析/REQ-002-ssh-terminal-app.md | 详细设计/ssh-app/README.md | 详细设计/测试设计/用例/ssh-app.md | — | ssh-app | 已完成（root+systemd/QEMU 验收待环境） | full | [任务列表/plans/TASK-002.md](plans/TASK-002.md) |
| TASK-003 | 独立应用工程模板与 ffos-app 开发 CLI | 需求分析/REQ-003-app-sdk-template.md | 详细设计/app-sdk/README.md | 详细设计/测试设计/用例/app-sdk.md | — | app-sdk | 已完成 | full | [任务列表/plans/TASK-003.md](plans/TASK-003.md) |
| TASK-004 | 应用安装授权 key（Ed25519 离线验签） | 需求分析/REQ-004-app-key.md | 详细设计/app-auth/README.md | 详细设计/测试设计/用例/app-auth.md | — | app-auth | 已完成（root+systemd 实装待环境） | full | [任务列表/plans/TASK-004.md](plans/TASK-004.md) |
| TASK-005 | 资源管理器式内部应用（fnOS ResourceMonitor 风格） | 需求分析/REQ-005-resource-manager-app.md | 详细设计/resource-manager/README.md | 详细设计/测试设计/用例/resource-manager.md | — | resource-manager | 已完成（真机验收待环境） | full | [任务列表/plans/TASK-005.md](plans/TASK-005.md) |
| TASK-006 | 内部应用清单与可配置裁剪编译 | 需求分析/REQ-006-internal-app-build.md | 详细设计/app-build/README.md | 详细设计/测试设计/用例/app-build.md | — | app-build | 已完成 | full | [任务列表/plans/TASK-006.md](plans/TASK-006.md) |
| TASK-007 | Kconfig 与 make menuconfig 构建配置 | 需求分析/REQ-007-kconfig-menuconfig.md | 详细设计/app-build/README.md | 详细设计/测试设计/用例/app-build.md | — | app-build | 已完成（真实终端中操作菜单待人工验收） | full | [任务列表/plans/TASK-007.md](plans/TASK-007.md) |
| TASK-008 | 资源管理器整合状态监控并移除状态监控应用 | 需求分析/REQ-008-resource-manager-consolidate-metrics.md | 详细设计/resource-manager/README.md | 详细设计/测试设计/用例/resource-manager.md | — | resource-manager | 已完成（真机验收待环境） | full | [任务列表/plans/TASK-008.md](plans/TASK-008.md) |
| TASK-009 | app-key 签名原文纳入应用权限 | 需求分析/REQ-004-app-key.md | 详细设计/app-auth/README.md | 详细设计/测试设计/用例/app-auth.md | — | app-auth | 已完成 | tweak | [任务列表/plans/TASK-009.md](plans/TASK-009.md) |

新增任务时按下面的写法补一行（示例，把尖括号内容换成实际值）：

```markdown
| TASK-<序号> | <任务标题> | REQ-001 / — | <设计路径> | <用例路径> | <审核路径> | <模块> | <待开始 / 进行中 / 已完成> | tweak / native / full / hotfix | <计划路径> / — |
```

关联列写相对文档根的纯文本路径；没有的写 `—`。若用 Markdown 链接，链接按本文件所在目录解析，用 `../` 指回文档根。纯重构 / 杂务的需求列写 `—`。

### 按实施顺序

| 编号 | 标题 | 状态 | 文档 |
| --- | --- | --- | --- |
| TASK-001 | 实现 ffos Web 管理桌面第一版 | 已完成（QEMU/root 验收待环境） | [任务列表/plans/TASK-001.md](plans/TASK-001.md) |
| TASK-002 | 实现 SSH 终端应用（应用包） | 已完成（root+systemd/QEMU 验收待环境） | [任务列表/plans/TASK-002.md](plans/TASK-002.md) |
| TASK-003 | 独立应用工程模板与 ffos-app 开发 CLI | 已完成 | [任务列表/plans/TASK-003.md](plans/TASK-003.md) |
| TASK-004 | 应用安装授权 key（Ed25519 离线验签） | 已完成（root+systemd 实装待环境） | [任务列表/plans/TASK-004.md](plans/TASK-004.md) |
| TASK-005 | 资源管理器式内部应用（fnOS ResourceMonitor 风格） | 已完成（真机验收待环境） | [任务列表/plans/TASK-005.md](plans/TASK-005.md) |
| TASK-006 | 内部应用清单与可配置裁剪编译 | 已完成 | [任务列表/plans/TASK-006.md](plans/TASK-006.md) |
| TASK-007 | Kconfig 与 make menuconfig 构建配置 | 已完成（真实终端中操作菜单待人工验收） | [任务列表/plans/TASK-007.md](plans/TASK-007.md) |
| TASK-008 | 资源管理器整合状态监控并移除状态监控应用 | 已完成（真机验收待环境） | [任务列表/plans/TASK-008.md](plans/TASK-008.md) |
| TASK-009 | app-key 签名原文纳入应用权限 | 已完成 | [任务列表/plans/TASK-009.md](plans/TASK-009.md) |

### 按模块

| 模块 | 编号 | 标题 | 状态 |
| --- | --- | --- | --- |
| ffos | TASK-001 | 实现 ffos Web 管理桌面第一版 | 已完成（QEMU/root 验收待环境） |
| ssh-app | TASK-002 | 实现 SSH 终端应用（应用包） | 已完成（root+systemd/QEMU 验收待环境） |
| app-sdk | TASK-003 | 独立应用工程模板与 ffos-app 开发 CLI | 已完成 |
| app-auth | TASK-004 | 应用安装授权 key（Ed25519 离线验签） | 已完成（root+systemd 实装待环境） |
| resource-manager | TASK-005 | 资源管理器式内部应用（fnOS ResourceMonitor 风格） | 已完成（真机验收待环境） |
| resource-manager | TASK-008 | 资源管理器整合状态监控并移除状态监控应用 | 已完成（真机验收待环境） |
| app-build | TASK-006 | 内部应用清单与可配置裁剪编译 | 已完成 |
| app-build | TASK-007 | Kconfig 与 make menuconfig 构建配置 | 已完成（真实终端中操作菜单待人工验收） |
| app-auth | TASK-009 | app-key 签名原文纳入应用权限 | 已完成 |

### 按阶段

| 阶段 | 编号 | 标题 | 状态 |
| --- | --- | --- | --- |
| 实现 | TASK-001 | 实现 ffos Web 管理桌面第一版 | 已完成（QEMU/root 验收待环境） |
| 实现 | TASK-002 | 实现 SSH 终端应用（应用包） | 已完成（root+systemd/QEMU 验收待环境） |
| 实现 | TASK-003 | 独立应用工程模板与 ffos-app 开发 CLI | 已完成 |
| 实现 | TASK-004 | 应用安装授权 key（Ed25519 离线验签） | 已完成（root+systemd 实装待环境） |
| 实现 | TASK-005 | 资源管理器式内部应用（fnOS ResourceMonitor 风格） | 已完成（真机验收待环境） |
| 实现 | TASK-006 | 内部应用清单与可配置裁剪编译 | 已完成 |
| 实现 | TASK-007 | Kconfig 与 make menuconfig 构建配置 | 已完成（真实终端中操作菜单待人工验收） |
| 实现 | TASK-008 | 资源管理器整合状态监控并移除状态监控应用 | 已完成（真机验收待环境） |
| 实现 | TASK-009 | app-key 签名原文纳入应用权限 | 已完成 |
