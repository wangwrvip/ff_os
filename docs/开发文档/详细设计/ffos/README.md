# ffos 模块详细设计

更新日期：2026-12-31

## 模块概述

ffos 是运行在 Linux（第一版以 Ubuntu 22.04/24.04 LTS 为目标）上的浏览器 Web 管理桌面：管理员通过浏览器获得桌面式界面，管理本机的文件、设备、状态与应用，并允许后续应用以应用包形式接入桌面显示。

完整方案、范围、接口与验收见产品设计文档 `docs/superpowers/specs/2026-12-21-ffos-web-desktop-design.md`；本 README 是 ffos 主模块的设计入口，各接口的签名、参数、返回与错误码见对应模块详细设计（`详细设计/app-auth/README.md`、`app-sdk`、`app-build`、`resource-manager`、`ssh-app`）与设计文档第 6、7 节。

## 职责与边界

- 负责：账户与角色、桌面外壳与窗口管理、文件管理、本机设备管理、设备状态获取与监控、应用生命周期管理（应用包、systemd 托管、桌面入口、统一网关）、应用开发接口（应用包规范、运行契约、桌面宿主集成协议）、受信应用的 `docker` 权限声明与管理员 Docker 设置 API。
- 不负责（第一版非目标）：Docker/容器管理业务界面（由独立应用 `com.ffos.docker` 实现，平台仅提供权限与设置 API）、远程桌面串流、SMB/NFS 共享、存储池/RAID、格式化分区、告警通知、多设备纳管、公开第三方应用生态及其隔离架构。
- 上游/下游：直接调用本机 Linux 系统能力（`/proc`、`/sys`、`lsblk`、`ip`、NetworkManager/netplan、systemd 等），通过 `platform` 适配层隔离发行版差异。

## 接口定义

第一版对外接口包括：

- REST API：`/api/v1/*`（认证、用户、固定文件空间/文件、设备、资源管理器、应用、设置、审计）；
- 应用网关：`/apps/<id>/*`（HTTP + WebSocket 代理）；
- 桌面宿主消息协议：iframe 应用与桌面壳的 `postMessage` 消息（`ffos:context`、`ffos:window.setTitle`、`ffos:notify`、`ffos:resize`、`ffos:open`）。

完整接口清单见设计文档第 6、7 节；接口级签名、参数、返回与错误码分散在各模块详细设计（如 `详细设计/app-auth/README.md` 的 Go 函数、`详细设计/app-build/README.md` 的构建脚本约定、`详细设计/resource-manager/README.md` 的采样器与 HTTP 接口）。

Docker 能力扩展（与桌面主体解耦，仅管理员可用）：

- manifest v2（`schemaVersion: 2`）新增可选 `permissions` 字段，当前允许 `docker` 与 `root`；声明时必须同时提供 `service`，空数组视为未声明，重复或未知权限拒绝。`ValidateManifest` 负责校验；安装含 `docker` 权限的应用前检查宿主机存在 `docker` 组且 `/var/run/docker.sock` 存在且为 socket，失败返回 `409 APP_DOCKER_UNAVAILABLE` 且无安装副作用；systemd 单元追加 `After=... docker.service` 与 `SupplementaryGroups=docker`。安装含 `root` 权限的应用前打开 `/dev/net/tun` 并以 `TUNSETIFF`（`IFF_TUN|IFF_NO_PI`）验证当前进程可创建 TUN 设备，失败返回 `409 APP_ROOT_UNAVAILABLE` 且无安装副作用；且 `app-key.json` 授权签名绑定 `manifest.id + manifest.name + manifest.permissions`（`schemaVersion: 2`，旧 v1 key 仅兼容无权限应用），篡改 manifest 增加权限在安装时被拒；systemd 单元不设置 `User=`（以 root 运行，可创建 TUN 设备、配置路由与 DNS），仍保留 `WorkingDirectory`、`Environment=FFOS_APP_*` 与 `Restart=on-failure`。
- 管理员 Docker 设置 API：`GET /api/v1/docker/settings`（`requireAdmin`）与 `PATCH /api/v1/docker/settings`（`requireAdmin` + `requireCSRF`）。读写 `/etc/docker/daemon.json` 白名单字段 `registry-mirrors`、`proxies`、`data-root`、`live-restore`，保留未知键；写入采用临时文件 + `fsync` + `chmod 0644` + 原子重命名，原文件存在时写 `.bak` 备份（缺失时不生成）；仅在语义有变化（镜像源顺序不同视为变化）时执行 `systemctl restart docker`；重启失败先恢复旧文件，再尽力执行 `systemctl start docker` 恢复服务：`Store.Patch` 内部 `ErrRestartFailed` 错误区分“已恢复旧配置并已启动 docker”与“已恢复旧配置但重新启动 docker 失败（同时含 restart/start 错误）”，HTTP 响应不泄露内部错误细节，统一返回 `500 DOCKER_RESTART_FAILED`（消息 `failed to restart docker`）；`Store.Patch` 用互斥锁串行化并发读-改-写与重启；错误码 `400 DOCKER_SETTINGS_INVALID`、`500 DOCKER_SETTINGS_READ_FAILED`、`500 DOCKER_SETTINGS_APPLY_FAILED`、`500 DOCKER_RESTART_FAILED`；成功修改记录审计 `docker.settings.update`（detail 只含被修改键名）。实现位于 `internal/dockerdaemon` 与 `internal/httpapi/docker_handlers.go`。

## 数据结构

SQLite 数据表（详见设计文档第 8 节）：

- `users`、`sessions`：账户与会话；
- `file_roots`、`user_file_roots`：唯一固定文件空间（`<data_root>/files`，名称为「文件空间」）与用户 `rw`/`ro` 授权；普通用户默认无文件权限；历史任意路径根由 `files.Service.EnsureRoot` 启动时清理；
- `apps`、`app_access`：应用元数据（含 manifest v2 的 `permissions`）与用户授权；
- `metrics_history`：1 分钟聚合指标历史（由资源管理器维护）；
- `audit_logs`、`settings`：审计日志与业务配置；Docker daemon 配置不落 SQLite，持久化在 `/etc/docker/daemon.json`。

启动级配置位于 `/etc/ffos/config.toml`（含应用安装授权校验公钥 `app_public_key`）；应用数据位于 `/userdata/ff_os/data/apps/<id>/`（`data_root`、`data/apps`、`apps`、`run_dir` 及安装目录 0755 对专用用户可遍历；每个应用数据目录 0700 归属专用用户）。文件管理固定根位于 `<data_root>/files`（0755 root:root，自动创建），不暴露 `data/` 与 `apps/`；`/api/v1/file-roots` 仅保留管理员只读查询与用户授权，不再提供新增/修改/删除任意路径根接口。

## 流程

- 登录 → 进入桌面 → 打开内置页面或应用窗口；
- 文件浏览、上传（流式临时文件 + 原子重命名）、下载（Range）；
- 设备信息读取、存储挂载/卸载、网络配置（仅 admin）；
- 资源管理器：实时数据由前端 3 秒轮询 `/api/v1/resmon/summary` 按需采样；后台每 2 秒采样并写 1 分钟聚合历史，供 `/api/v1/resmon/history` 查询；
- 应用包安装 → 校验 manifest → 解压 → 校验 `app-key.json` 授权（Ed25519 离线验签 + `id/name/permissions` 绑定，失败 403 且无副作用）→ 若声明 `docker` 权限则校验 `docker` 组与 `/var/run/docker.sock`，若声明 `root` 权限则打开 `/dev/net/tun` 并执行 `TUNSETIFF` 校验 → 创建专用用户与目录 → 生成 systemd 单元（docker 权限含 `SupplementaryGroups=docker`，root 权限不设置 `User=`）→ 启动 → 注册桌面入口；点击入口经 `/apps/<id>/` 网关加载；
- Docker 设置读写 → 管理员 `GET/PATCH /api/v1/docker/settings`（PATCH 带 CSRF）→ `dockerdaemon` 校验并原子写 `/etc/docker/daemon.json`（保留未知键）→ 有变化时 `systemctl restart docker`，失败回滚旧文件并尽力 `systemctl start docker` 恢复服务 → 写审计。

详细流程与异常处理见设计文档第 6 节。

## 依赖

- 后端：Go（CGO 关闭）、纯 Go SQLite 驱动、单二进制内嵌前端；systemd。
- 前端：Vue 3 + TypeScript + Vite、Pinia、Vue Router、uPlot（`web/package.json` 固定 `uplot ^1.6.31`）。
- 内部应用清单与裁剪：内置应用由 `internal/internalapps/apps.json` 定义，可用构建参数 `APPS` 只携带其中一部分（见 `详细设计/app-build/README.md`）。
- 资源管理器：实时资源视图、进程列表与历史曲线，由 `internal/metrics` 的按需采样器与历史采集器提供数据（见 `详细设计/resource-manager/README.md`）。
- 运行环境：Ubuntu 22.04/24.04 LTS（amd64/arm64）、systemd、`iproute2`/`util-linux`；NetworkManager 或 netplan；`smartmontools` 可选。

## 测试要点

- 单元测试：路径逃逸（`..`、符号链接、前缀混淆）、密码与会话、CSRF、RBAC 矩阵、manifest 校验、应用包解压防逃逸、指标差值计算、网关头清洗与路径重写、文件搜索限流。
- 集成测试：登录与权限、文件 CRUD/上传下载/搜索、设备信息与 loop 挂载、资源管理器快照与历史、应用安装/生命周期/网关代理、示例应用与宿主协议、服务重启。
- 资源验收：二进制大小、空闲/峰值 RSS、数据目录上限。
- 用例文档见 `详细设计/测试设计/用例/ffos.md`。
- 应用安装授权：Ed25519 离线验签与 `app-key.json` 绑定由 `app-auth` 模块实现，覆盖配置校验、缺失/无效/未配置公钥 403、无安装副作用、版本共用 key 与不追溯存量应用（`internal/apps/appkey*_test.go`、`internal/httpapi/appkey_handlers_test.go`、`internal/config/config_test.go`）。
- 文件管理安全：固定根 `<data_root>/files`、路径与符号链接逃逸拒绝、普通用户默认无文件权限仅管理员可按用户授予 `rw`/`ro`、历史任意根清理与接口不可用均有 Go 回归测试（`internal/files/service_test.go`、`internal/httpapi/files_handlers_test.go`）与前端测试（`FilesView.test.ts`、`SettingsView.test.ts`）。
- Docker 权限与设置：manifest v2 `permissions` 校验（v1 禁止、白名单、重复、静态应用、未知权限）、安装前置 `docker` 组/socket 校验与 systemd `SupplementaryGroups=docker`（`internal/apps/docker_permission_test.go`、`internal/apps/manifest_test.go`）；root 权限：白名单与 v1/静态/重复拒绝、安装前置 `/dev/net/tun` 打开与 `TUNSETIFF` 校验（`internal/apps/root_permission_test.go`）、systemd 单元不设置 `User=`、HTTP `409 APP_ROOT_UNAVAILABLE`（`internal/httpapi/apps_handlers_test.go`）、`appdev` validate 支持；daemon.json 白名单读写/未知键保留/原子写/重启失败回滚+恢复启动（成功与失败分支）/并发 Patch 串行化（`internal/dockerdaemon/daemon_test.go`）；设置 API 管理员与 CSRF、字段边界、无变化不重启、审计（`internal/httpapi/docker_handlers_test.go`）；运行 `go test ./internal/apps/... ./internal/httpapi/... ./internal/dockerdaemon/...` 验证。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-21 | v0.1 | 建立模块详细设计入口，登记第一版范围、接口与测试要点 |
| 2026-12-21 | v0.2 | TASK-001 第一版实现完成；补充应用开发接口交付位置、测试入口（`tests/integration/run.sh`、`tests/qemu/run.sh`、`scripts/measure-resources.sh`）与部署文档 `docs/deploy.md` |
| 2026-12-21 | v0.3 | 最终代码审查修复：服务应用运行目录权限/卸载删用户/回滚保留数据、符号链接操作、权限审计与限流、流式上传、监控设置热更新与历史多标签曲线、设置/授权界面完善、systemd 转义与 manifest 对齐等 |
| 2026-12-22 | v0.4 | 文件管理安全收敛（D-008）：固定根改为 `<data_root>/files`，移除任意路径根增改删接口；普通用户默认无文件权限；启动自动创建目录并清理历史任意根；前端设置页只读展示、文件页空状态提示 |
| 2026-12-22 | v0.5 | 全局品牌重命名：执行程序 `ffos`/`ffos-app`、模块 `ffos`、环境变量 `FFOS_*`、身份头 `X-Ffos-*`、Host Bridge `ffos:*`、systemd/专用用户前缀 `ffos-app-`、数据库 `ffos.db` 与全部设计/需求/测试/部署文档统一更新 |
| 2026-12-22 | v0.6 | TASK-004：应用安装增加平台 Ed25519 授权 key 校验（`app_public_key` 配置、`app-key.json` 绑定与 403 错误），安装失败无副作用；补充授权测试与文档 |
| 2026-12-23 | v0.7 | 新增 Docker 能力扩展说明：manifest v2 `permissions:["docker"]` 校验与安装前置检查、systemd `SupplementaryGroups=docker`、管理员 `GET/PATCH /api/v1/docker/settings`（daemon.json 白名单原子写、重启回滚与审计） |
| 2026-12-23 | v0.8 | 最终审查修复：Daemon 重启失败回滚后尽力 `systemctl start docker` 恢复服务并在错误中区分恢复结果；`Store.Patch` 加互斥锁防并发丢失更新；开发指南更正 docker 权限注入机制、schemaVersion 说明，并补充 sandbox 原生对话框限制与 Unix socket 权限要求 |
| 2026-12-23 | v0.9 | TASK-006：内置应用改由清单 `internal/internalapps/apps.json` 定义，并支持用构建参数 `APPS` 裁剪。`httpapi` 按应用分组注册路由、按需构造服务；`serve` 按编译期选择启动后台组件，并自检与嵌入前端一致；系统设置与桌面按启用的应用隐藏依赖入口 |
| 2026-12-23 | v0.10 | TASK-005：新增内置应用「资源管理器」——秒级实时资源视图与进程列表，按需采样（该阶段无后台任务；后台历史采集在 TASK-008 并入） |
| 2026-12-25 | v0.12 | 新增 `root` 权限说明：`permissions: ["root"]` 校验、安装前置 `/dev/net/tun` 校验、systemd 单元不设置 `User=`、`409 APP_ROOT_UNAVAILABLE`、`ffos-app validate` 与开发指南同步 |
| 2026-12-26 | v0.13 | `app-key.json` 权限绑定（`schemaVersion: 2`）：`permissions` 纳入签名原文，`ffos-app sign --permissions`/manifest 模式签发，安装与 `validate` 校验权限一致；历史 v1 key 仅兼容无权限应用 |

## 应用开发接口交付位置

应用开发对外契约（`schemaVersion: 1`，可选 v2 `permissions`）的交付物：

- 开发指南：[docs/app-dev/guide.md](../../../app-dev/guide.md)（manifest、包结构、环境变量、网关/身份头、Host Bridge、调试与信任边界）。
- manifest JSON Schema：[docs/app-dev/manifest.schema.json](../../../app-dev/manifest.schema.json)。
- 打包脚本：[scripts/pack-app.sh](../../../../scripts/pack-app.sh)（`scripts/pack-app.sh <app-dir> <output.opkg>`；只打包运行时白名单 `manifest.json`、manifest.icon 指向的图标、可选 `app-key.json`、`ui/` 与服务应用 `manifest.service.command[0]`）。
- 示例应用：
  - 纯静态：[examples/apps/static-hello](../../../../examples/apps/static-hello)；
  - 带服务（Go Unix socket）：[examples/apps/service-demo](../../../../examples/apps/service-demo)，`make examples` 编译 `bin/server`。
- 校验测试：`internal/apps/examples_test.go`、`tests/pack_app_test.sh`。
