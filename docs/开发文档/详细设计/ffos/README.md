# ffos 模块详细设计

更新日期：2026-12-22

## 模块概述

ffos 是运行在 Linux（第一版以 Ubuntu 22.04/24.04 LTS 为目标）上的浏览器 Web 管理桌面：管理员通过浏览器获得桌面式界面，管理本机的文件、设备、状态与应用，并允许后续应用以应用包形式接入桌面显示。

完整方案、范围、接口与验收见产品设计文档 `docs/superpowers/specs/2026-12-21-ffos-web-desktop-design.md`；本 README 是 doc-kit 模块设计入口，实现阶段在此补充接口级细节。

## 职责与边界

- 负责：账户与角色、桌面外壳与窗口管理、文件管理、本机设备管理、设备状态获取与监控、应用生命周期管理（应用包、systemd 托管、桌面入口、统一网关）、应用开发接口（应用包规范、运行契约、桌面宿主集成协议）。
- 不负责（第一版非目标）：远程桌面串流、Docker/容器管理、SMB/NFS 共享、存储池/RAID、格式化分区、告警通知、多设备纳管、公开第三方应用生态及其隔离架构。
- 上游/下游：直接调用本机 Linux 系统能力（`/proc`、`/sys`、`lsblk`、`ip`、NetworkManager/netplan、systemd 等），通过 `platform` 适配层隔离发行版差异。

## 接口定义

第一版对外接口包括：

- REST API：`/api/v1/*`（认证、用户、固定文件空间/文件、设备、监控、应用、设置、审计）；
- WebSocket：`/api/v1/ws`（指标订阅推送）；
- 应用网关：`/apps/<id>/*`（HTTP + WebSocket 代理）；
- 桌面宿主消息协议：iframe 应用与桌面壳的 `postMessage` 消息（`ffos:context`、`ffos:window.setTitle`、`ffos:notify`、`ffos:resize`、`ffos:open`）。

完整接口清单见设计文档第 6、7 节。实现阶段按 `_模板_模块README.md` 要求补充每个函数/接口的签名、参数、返回与错误码。

## 数据结构

SQLite 数据表（详见设计文档第 8 节）：

- `users`、`sessions`：账户与会话；
- `file_roots`、`user_file_roots`：唯一固定文件空间（`<data_root>/files`，名称为「文件空间」）与用户 `rw`/`ro` 授权；普通用户默认无文件权限；历史任意路径根由 `files.Service.EnsureRoot` 启动时清理；
- `apps`、`app_access`：应用元数据与用户授权；
- `metrics_history`：1 分钟聚合指标历史；
- `audit_logs`、`settings`：审计日志与业务配置。

启动级配置位于 `/etc/ffos/config.toml`（含应用安装授权校验公钥 `app_public_key`）；应用数据位于 `/userdata/ff_os/data/apps/<id>/`（`data_root`、`data/apps`、`apps`、`run_dir` 及安装目录 0755 对专用用户可遍历；每个应用数据目录 0700 归属专用用户）。文件管理固定根位于 `<data_root>/files`（0755 root:root，自动创建），不暴露 `data/` 与 `apps/`；`/api/v1/file-roots` 仅保留管理员只读查询与用户授权，不再提供新增/修改/删除任意路径根接口。

## 流程

- 登录 → 进入桌面 → 打开内置页面或应用窗口；
- 文件浏览、上传（流式临时文件 + 原子重命名）、下载（Range）；
- 设备信息读取、存储挂载/卸载、网络配置（仅 admin）；
- 指标 2 秒采样 → WebSocket 推送；1 分钟聚合写 SQLite；
- 应用包安装 → 校验 manifest → 解压 → 校验 `app-key.json` 授权（Ed25519 离线验签 + `id/name` 绑定，失败 403 且无副作用）→ 创建专用用户与目录 → 生成 systemd 单元 → 启动 → 注册桌面入口；点击入口经 `/apps/<id>/` 网关加载。

详细流程与异常处理见设计文档第 6 节。

## 依赖

- 后端：Go（CGO 关闭）、纯 Go SQLite 驱动、单二进制内嵌前端；systemd。
- 前端：Vue 3 + TypeScript + Vite、Pinia、Vue Router、轻量图表库（uPlot 或同等）。
- 运行环境：Ubuntu 22.04/24.04 LTS（amd64/arm64）、systemd、`iproute2`/`util-linux`；NetworkManager 或 netplan；`smartmontools` 可选。

## 测试要点

- 单元测试：路径逃逸（`..`、符号链接、前缀混淆）、密码与会话、CSRF、RBAC 矩阵、manifest 校验、应用包解压防逃逸、指标差值计算、网关头清洗与路径重写、文件搜索限流。
- 集成测试：登录与权限、文件 CRUD/上传下载/搜索、设备信息与 loop 挂载、WebSocket 指标与历史、应用安装/生命周期/网关代理、示例应用与宿主协议、服务重启。
- 资源验收：二进制大小、空闲/峰值 RSS、数据目录上限。
- 用例文档见 `详细设计/测试设计/用例/ffos.md`。
- 应用安装授权：Ed25519 离线验签与 `app-key.json` 绑定由 `app-auth` 模块实现，覆盖配置校验、缺失/无效/未配置公钥 403、无安装副作用、版本共用 key 与不追溯存量应用（`internal/apps/appkey*_test.go`、`internal/httpapi/appkey_handlers_test.go`、`internal/config/config_test.go`）。
- 文件管理安全：固定根 `<data_root>/files`、路径与符号链接逃逸拒绝、普通用户默认无文件权限仅管理员可按用户授予 `rw`/`ro`、历史任意根清理与接口不可用均有 Go 回归测试（`internal/files/service_test.go`、`internal/httpapi/files_handlers_test.go`）与前端测试（`FilesView.test.ts`、`SettingsView.test.ts`）。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-21 | v0.1 | 建立模块详细设计入口，登记第一版范围、接口与测试要点 |
| 2026-12-21 | v0.2 | TASK-001 第一版实现完成；补充应用开发接口交付位置、测试入口（`tests/integration/run.sh`、`tests/qemu/run.sh`、`scripts/measure-resources.sh`）与部署文档 `docs/deploy.md` |
| 2026-12-21 | v0.3 | 最终代码审查修复：服务应用运行目录权限/卸载删用户/回滚保留数据、符号链接操作、权限审计与限流、流式上传、监控设置热更新与历史多标签曲线、设置/授权界面完善、systemd 转义与 manifest 对齐等 |
| 2026-12-22 | v0.4 | 文件管理安全收敛（D-008）：固定根改为 `<data_root>/files`，移除任意路径根增改删接口；普通用户默认无文件权限；启动自动创建目录并清理历史任意根；前端设置页只读展示、文件页空状态提示 |
| 2026-12-22 | v0.6 | TASK-004：应用安装增加平台 Ed25519 授权 key 校验（`app_public_key` 配置、`app-key.json` 绑定与 403 错误），安装失败无副作用；补充授权测试与文档 |
| 2026-12-22 | v0.5 | 全局品牌重命名：执行程序 `ffos`/`ffos-app`、模块 `ffos`、环境变量 `FFOS_*`、身份头 `X-Ffos-*`、Host Bridge `ffos:*`、systemd/专用用户前缀 `ffos-app-`、数据库 `ffos.db` 与全部设计/需求/测试/部署文档统一更新 |

## 应用开发接口交付位置

应用开发对外契约（`schemaVersion: 1`）的交付物：

- 开发指南：[docs/app-dev/guide.md](../../../app-dev/guide.md)（manifest、包结构、环境变量、网关/身份头、Host Bridge、调试与信任边界）。
- manifest JSON Schema：[docs/app-dev/manifest.schema.json](../../../app-dev/manifest.schema.json)。
- 打包脚本：[scripts/pack-app.sh](../../../../scripts/pack-app.sh)（`scripts/pack-app.sh <app-dir> <output.opkg>`）。
- 示例应用：
  - 纯静态：[examples/apps/static-hello](../../../../examples/apps/static-hello)；
  - 带服务（Go Unix socket）：[examples/apps/service-demo](../../../../examples/apps/service-demo)，`make examples` 编译 `bin/server`。
- 校验测试：`internal/apps/examples_test.go`、`tests/pack_app_test.sh`。
