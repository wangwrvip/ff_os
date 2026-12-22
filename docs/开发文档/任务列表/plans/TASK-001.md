# TASK-001 计划：实现 osdir Web 管理桌面第一版

- 关联需求：`需求分析/REQ-001-osdir-web-desktop.md`
- 关联设计：`详细设计/osdir/README.md`（完整设计：`docs/superpowers/specs/2026-12-21-osdir-web-desktop-design.md`）
- 关联用例：`详细设计/测试设计/用例/osdir.md`
- 实施计划：`docs/superpowers/plans/2026-12-21-osdir-web-desktop.md`（17 个任务，含逐任务测试步骤）
- 档位：full
- 状态：已完成（本机自动化/集成/资源验证通过；QEMU/root 环境验收待补跑）

## 目标

在 Ubuntu 22.04/24.04（服务器与嵌入式设备）上交付第一版 osdir Web 管理桌面：单二进制 Go 后端（内嵌前端）+ Vue 3 SPA 桌面，完成账户与角色、桌面外壳与窗口管理、文件管理、本机设备管理、状态监控、应用管理（含统一网关）与应用开发接口。

## 范围

包含：REQ-001 全部范围（六块核心 + 应用开发接口）。

不包含：Docker、远程桌面、SMB/NFS、存储池/RAID、格式化分区、告警通知、文件预览/压缩/回收站/分享、多设备纳管、PAM/SSO、无法信第三方应用的隔离架构。

## 里程碑

1. **M1 基础与安全**：Go 模块、配置（`/etc/osdir/config.toml` + SQLite 业务配置）、SQLite 迁移、认证/会话/RBAC/CSRF/审计、systemd 单元、Makefile 与交叉编译（amd64/arm64）。
2. **M2 桌面壳与前端骨架**：Vue 3 + TS + Vite SPA、登录页、桌面、窗口管理器、任务栏、开始菜单、通知、API/WebSocket 客户端。
3. **M3 文件管理 + 本机设备管理**：授权根与路径安全、文件 CRUD/上传下载/搜索；系统信息、存储列表/挂载卸载、网络查看与 IPv4 配置、传感器、外设；platform 适配层与 fake 实现。
4. **M4 状态监控**：2 秒采集与 WebSocket 推送、1 分钟聚合历史、前端实时卡片与曲线。
5. **M5 应用管理与统一网关**：`.opkg` 校验与安装、systemd 单元生成、生命周期、日志、权限、`/apps/<id>/` HTTP+WebSocket 网关与请求头清洗。
6. **M6 应用开发接口**：manifest JSON Schema、纯静态/服务型两类应用、宿主 postMessage 协议、应用开发指南、两个示例应用与打包脚本。
7. **M7 集成验收与交付**：集成测试（含 systemd 重启、loop 挂载）、资源预算实测（TC-OSDIR-014）、QEMU 自动测试脚本（Ubuntu 22.04/24.04 冒烟 + arm64 构建/冒烟）、手工部署交付物（amd64/arm64 二进制、示例 systemd 单元、部署说明）。

## 决策记录

- 采用方案 1：自研薄壳 + Go 单二进制一体化（用户确认）。
- 第一版不引入 Docker（用户确认）。
- 应用开发接口第一版面向受信应用（用户确认）。
- 第一版交付方式：手工部署（二进制 + 示例 systemd 单元 + 部署说明），不做自动安装、升级与数据库迁移（用户确认）。
- 测试：本机 Ubuntu 跑测试，并交付 QEMU 自动测试脚本（Ubuntu 22.04/24.04 冒烟 + arm64 构建/冒烟）（用户确认）。
- 文件 copy/rename/move 第一版仅同一授权根内（用户确认）。
- 启动级配置在 `config.toml`，业务配置在 SQLite（设计决定）。
- 账户体系独立自建，不接 PAM。
- 目标最低 4 GB Flash / 512 MB RAM、无 Docker（设计文档批准确认）。

## 待用户确认

设计审查问题已按 2026-12-21 用户回复落定（见设计文档第 14 节）；目标硬件底线已随设计文档批准确认。设计文档已获批，下一步由 `superpowers:writing-plans` 生成细粒度实施计划并执行。

## 验收

按 `需求分析/REQ-001-osdir-web-desktop.md` 的 AC-1～AC-7 与设计文档第 11 节执行；测试记录写入 `测试记录/`；完成后运行 `doc-kit flow close` 收尾。
