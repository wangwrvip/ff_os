# ffos Web 管理桌面设计（第一版）

- 日期：2026-12-21
- 状态：已批准（2026-12-21）
- 适用范围：ffos 第一版（MVP）

## 1. 背景与目标

### 1.1 要解决的问题

在 Linux（第一版以 Ubuntu 为基准）上提供一套**浏览器里的类飞牛 Web 管理桌面**：管理员通过浏览器登录后，得到一个桌面式界面（图标、任务栏、窗口），并在其中完成对这台机器的**文件管理、设备管理、设备状态获取、应用管理**。

它是产品的系统管理层，不是远程桌面：

- 不是把 Ubuntu 的 X11/Wayland 图形桌面串流到浏览器；
- 是纯 Web 前端 + 本机系统管理后端，由后端调用 Linux 系统能力（`/proc`、`/sys`、`lsblk`、`ip`、NetworkManager/netplan、systemd 等）。

### 1.2 目标

制作成可交付产品，安装目标为：

- **服务器**（x86_64 或 arm64 的 Ubuntu）；
- **嵌入式 Ubuntu 设备**（eMMC 存储、内存较小、硬件形态多样）。

使用者**以管理员为主**，需要支持**多用户**。

第一版的核心能力（六块）：

1. 账户与角色
2. 桌面外壳与窗口管理
3. 文件管理
4. 本机设备管理
5. 设备状态获取与监控（实时 + 曲线）
6. 应用生命周期管理（桌面入口 + 统一网关）

### 1.3 成功标准

- 在 Ubuntu 22.04/24.04 上安装后，用浏览器登录即可使用上述六块核心能力；
- 部署形态为「单二进制 + systemd 服务」，不依赖 Python/Node 运行时，离线可用；
- 多用户隔离：管理员可创建/禁用用户，为普通用户分配文件根目录和应用访问权限；
- 资源预算达标（见第 10 节）；
- 关键安全边界（认证、授权、路径逃逸、命令注入、网关头注入）有自动化测试覆盖。

## 2. 范围

### 2.1 第一版做（MVP）

| 模块 | 内容 |
| --- | --- |
| 账户与角色 | 自建账户库；管理员/普通用户两种角色；登录/注销/改密；用户管理页；会话管理；登录限速；操作审计 |
| 桌面外壳 | 登录后进入 SPA 桌面；壁纸、桌面图标、任务栏、开始菜单、窗口管理、通知；多窗口可同时打开，最小化/切换不销毁窗口与 iframe |
| 文件管理 | 授权根目录内的目录浏览、新建、重命名、复制、移动、删除、上传、下载；名称搜索；路径所在根由 `root_id` 标识 |
| 本机设备管理 | 系统概览、存储设备列表、挂载/卸载、网络查看与 IPv4 配置、传感器（温度/风扇）、USB 与串口列表；高风险操作仅管理员并二次确认 |
| 状态监控 | CPU/内存/负载/磁盘容量与 IO/网络速率/温度/运行时间；WebSocket 实时推送；1 分钟聚合历史曲线（默认保留 7 天） |
| 应用管理 | 应用包安装/卸载、启动/停止/重启、开机自启、状态与日志、权限分配；应用通过统一网关 `/apps/<id>/` 提供给桌面窗口（iframe）或新标签页；提供应用开发接口（应用包规范、运行契约、桌面宿主集成协议，见 6.7） |

### 2.2 第一版明确不做（非目标）

- Docker / 容器管理（用户已确认第一版不管 Docker）；
- 远程桌面串流、Web 终端；
- SMB/NFS/WebDAV 共享、存储池/RAID、备份/同步任务、媒体库；
- 纳管局域网里的其他设备（第一版只管理本机）；
- 在线应用商店/远程应用源、应用包签名、应用热升级（第一版为上传应用包安装）；
- 文件在线预览、压缩/解压、回收站、分享链接；
- 磁盘格式化/分区创建（高危，放到后续版本）；
- 告警通知渠道（邮件/Webhook，放到后续版本）；
- PAM/LDAP/SSO 登录（第一版为独立账户库）；
- 手机 App、移动端专门适配（桌面浏览器优先）；
- 高可用集群、多节点部署。

### 2.3 非目标（反目标）

- 不把浏览器桌面做成远程桌面画面传输；
- 不引入 Python/Node 运行时、不依赖外网服务；
- 不在第一版做多主机集中管理。

## 3. 约束

| 项 | 约束 |
| --- | --- |
| 操作系统 | Ubuntu 22.04 / 24.04 LTS，x86_64 与 arm64；要求存在 systemd。后续扩其他 Linux 发行版通过 `platform` 适配层 |
| 硬件预算 | 目标最低 **4 GB Flash / 512 MB RAM**，推荐 1 GB RAM；产品自身预算见第 10 节 |
| 用户 | 多用户，管理员为主；角色：`admin`、`user` |
| 部署 | 单个 Go 二进制 + systemd 单元 + 内嵌前端静态资源；离线可用；默认端口 8080（可配置）；第一版为手工部署（交付 amd64/arm64 二进制、示例 systemd 单元与部署说明），不做自动安装与升级迁移 |
| 开发栈 | 后端 Go（CGO 关闭，纯 Go SQLite 驱动）；前端 Vue 3 + TypeScript + Vite |
| 应用形态 | 第一版应用 = 应用包（`manifest` + 可选静态前端 `ui/` + 可选服务程序），服务由 systemd 托管、专用非特权用户运行；**不含 Docker**；应用开发接口见 6.7 |
| 网络 | 管理页面默认监听 `0.0.0.0:8080`；支持配置 TLS 证书；不内置 ACME |
| 安全 | 认证、RBAC、审计、危险操作二次确认、命令不经过 shell |

## 4. 方案对比与选择

| 方案 | 做法 | 取舍 | 结论 |
| --- | --- | --- | --- |
| **方案 1：自研薄壳 + Go 单二进制一体化** | Go 后端（内嵌前端、SQLite、统一网关、系统管理 API）+ Vue 3 SPA 桌面壳 + 自研窗口管理 + 自研应用包 | 部署最简、跨架构静态编译、内存占用小、完全可控；代价是全部自研，工作量大 | **采用** |
| 方案 2：基于 CasaOS 二次开发 | 用其 Vue 桌面、文件管理、Docker 应用中心，再加设备/状态/多用户 | 起点快；但以 Docker 为中心、设备管理弱、多用户与嵌入式适配改造大、受上游约束 | 不采用 |
| 方案 3：自研桌面壳 + 嵌入 Cockpit | 设备/状态/日志/终端交给 Cockpit，iframe 或调接口 | 系统管理成熟；但镜像多一份 Cockpit 依赖、登录与权限模型需打通、产品控制力弱 | 不采用 |

**选择理由**：产品面向服务器与嵌入式 Ubuntu、以管理员多用户为核心，核心六块（尤其设备/状态/应用网关/权限）与系统层耦合深；Go 单二进制最贴合嵌入式与跨架构交付，且第一版不做 Docker，不需要 CasaOS 的容器假设。

## 5. 总体架构

```text
┌──────────────────────────── 浏览器（用户设备）────────────────────────────┐
│ Vue 3 + TS SPA 桌面壳                                                       │
│  ├─ 桌面 / 任务栏 / 开始菜单 / 通知                                         │
│  ├─ 窗口管理器（打开/关闭/最小化/最大化/拖拽/缩放/焦点/z-index）             │
│  ├─ 内置页面：文件管理、设备管理、状态监控、应用中心、系统设置、用户管理        │
│  └─ 应用窗口：iframe 加载同源 /apps/<id>/                                   │
└───────────────────────────────┬────────────────────────────────────────────┘
                                │ HTTP REST + WebSocket（同源）
┌───────────────────────────────▼────────────────────────────────────────────┐
│ 后端 ffos（单个 Go 二进制，systemd: ffos.service，root 运行）              │
│  ├─ HTTP 路由 / 中间件（会话、CSRF、RBAC、审计）                              │
│  ├─ 业务模块：auth/users / files / device / metrics / apps / settings       │
│  ├─ 统一网关：/apps/<id>/* → 应用 Unix socket 或 127.0.0.1 端口               │
│  ├─ platform 适配层（Ubuntu 实现）：system / storage / network / sensors      │
│  ├─ 指标采集器 + WebSocket 推送 Hub + 历史聚合写入                             │
│  └─ SQLite（users / sessions / roots / apps / metrics_history / audit / …） │
└───────────────────────────────┬────────────────────────────────────────────┘
                                │ systemd / 命令行（无 shell 拼接）/ 文件系统 / /proc / /sys
┌───────────────────────────────▼────────────────────────────────────────────┐
│ Ubuntu 系统：systemd、NetworkManager 或 netplan、文件系统、硬件、应用服务      │
│ 应用服务：ffos-app-<id>.service（每个应用一个专用非特权用户）                  │
└────────────────────────────────────────────────────────────────────────────┘
```

### 5.1 部署布局与进程模型

- 可执行文件：`/usr/bin/ffos`（单二进制，子命令：`ffos serve`、`ffos init-admin`、`ffos version`）。
- systemd 单元：`ffos.service`，`ExecStart=/usr/bin/ffos serve`；开机自启；失败自动重启。
- 配置分两层（设计决定）：
  - 启动级配置：`/etc/ffos/config.toml`（监听地址/端口、TLS 证书、数据目录、日志级别等），修改后需重启服务；
  - 业务配置：保存在 SQLite（`settings` 表、`file_roots` 表等），包括文件根、用户与授权、应用、指标采样/保留策略、审计保留等，由设置页/API 管理、立即生效。
  - 两层配置不互相覆盖；没有其他配置来源（环境变量仅用于开发/测试临时覆盖，不作为持久化来源）。
- 数据目录：`<data_root>/data/`（默认 `/userdata/ff_os/data/`；`data_root` 可在 `config.toml` 配置）
  - `ffos.db`（SQLite，WAL 模式）
  - `apps/<id>/`（应用数据目录）
- 应用安装目录：`<data_root>/apps/<id>/`（默认 `/userdata/ff_os/apps/<id>/`；应用包内容，只读语义，由 root 拥有）。
- 运行时目录：`/run/ff_os/`（应用 socket 等，可通过 `run_dir` 配置），`/run/ff_os/apps/<id>/`。
- 日志：业务日志写 stderr → journald（`journalctl -u ffos`）；审计日志写 SQLite。
- **交付与部署（第一版，用户确认）**：手工部署。交付物为 amd64/arm64 二进制、示例 systemd 单元（`ffos.service`）、部署说明（创建目录、初始化管理员、启动服务）。第一版不提供 `.deb`/安装脚本、自动升级与数据库/配置迁移流程；升级由管理员替换二进制并重启，配置/数据保持兼容是发布约定。
- **权限模型（设计决定）**：第一版 `ffos` 以 root 运行（需要挂载/卸载、网络配置、`systemctl`、读取 `/sys` 与任意授权根目录）。风险缓解：所有系统命令用 `exec.Command` 传 argv、不经过 shell；参数来自校验后的枚举/路径；危险操作仅管理员 + 二次确认 + 审计；默认只监听内网；文件访问受授权根白名单约束。**后续**可拆分非特权主进程 + 特权 helper，本版不做。
- **首启初始化**：首次启动若库里没有用户，生成一次性初始化码（写入 `<data_root>/data/setup-token`（默认 `/userdata/ff_os/data/setup-token`），root 可读；也可由管理员通过 `ffos init-admin` 命令行创建）；浏览器首次访问进入创建管理员向导。

### 5.2 后端模块划分

| 包 | 职责 |
| --- | --- |
| `cmd/ffos` | 子命令入口、参数解析、配置加载 |
| `internal/httpapi` | 路由、中间件（认证、CSRF、RBAC、审计、限流）、统一错误格式、静态资源与 SPA 回退 |
| `internal/auth` | 登录/注销、密码哈希（Argon2id）、会话存储与校验、登录限速 |
| `internal/users` | 用户与角色管理、文件根授权、应用访问授权 |
| `internal/files` | 授权根管理、路径解析与逃逸校验、目录/文件操作、上传下载、搜索 |
| `internal/device` | 设备管理领域逻辑（系统信息、存储、网络、传感器、外设） |
| `internal/platform` | 平台适配接口 + `ubuntu` 实现（`/proc`、`/sys`、`lsblk`、`ip`、NetworkManager/netplan 等）+ 测试用 fake 实现 |
| `internal/metrics` | 采集器、指标模型、WebSocket Hub、历史聚合与查询 |
| `internal/apps` | 应用包校验/安装/卸载、systemd 单元生成与生命周期、日志读取 |
| `internal/gateway` | `/apps/<id>/` 反向代理（HTTP + WebSocket），路径重写与请求头注入/清洗 |
| `internal/store` | SQLite 访问（迁移、查询） |
| `internal/audit` | 审计日志写入与查询 |

### 5.3 前端模块划分

| 目录 | 职责 |
| --- | --- |
| `src/shell` | 桌面布局、壁纸、图标、任务栏、开始菜单、通知中心 |
| `src/wm` | 窗口管理器：窗口状态 store（Pinia）、打开/关闭/最小化/最大化/拖拽/缩放/焦点/z-index、任务栏联动 |
| `src/api` | REST 客户端、统一错误处理、WebSocket 客户端（自动重连） |
| `src/views/files` | 文件管理页面（目录浏览、操作、上传进度） |
| `src/views/device` | 设备管理页面（存储、网络、传感器、外设、系统信息） |
| `src/views/metrics` | 状态监控页面（实时卡片 + 曲线） |
| `src/views/apps` | 应用中心（已安装列表、安装包上传、生命周期操作、日志） |
| `src/views/settings` | 用户管理、系统设置、授权管理 |
| `src/components` | 通用组件（对话框、表格、确认框、表单、图标） |

- 路由：`/login` 与 `/desktop`（history 模式）；非 `/api`、非 `/apps` 的 GET 请求返回 `index.html`。
- 窗口状态只保存在前端内存中（刷新后桌面重置）；窗口最小化/切换时不销毁组件与 iframe，保证会话与页面状态保留（类飞牛窗口保活）。
- 组件与图表保持轻量：不引入大型 UI 框架，图表用 uPlot 或同等体积的库。
- 第一版界面语言为中文。

## 6. 功能设计

### 6.1 账户、角色与会话

- 角色：`admin`（全部权限）、`user`（只读状态/设备信息 + 被授权根目录的文件操作 + 被授权应用的访问）。
- 权限矩阵：

| 能力 | admin | user |
| --- | --- | --- |
| 用户管理 | ✓ | ✗ |
| 文件管理 | 全部授权根 | 仅被授权的根（可读/可写） |
| 设备只读查看 | ✓ | ✓ |
| 设备变更（挂载/网络配置） | ✓ | ✗ |
| 状态监控查看 | ✓ | ✓ |
| 应用安装/卸载/启停/日志 | ✓ | ✗ |
| 应用访问 | 全部 | 仅被授权的应用 |
| 系统设置 | ✓ | ✗ |

- 密码哈希 Argon2id（随机盐 + 合理参数）；登录成功签发随机 256 bit 会话令牌，Cookie 名 `ffos_session`，`HttpOnly`、`SameSite=Strict`、HTTPS 时 `Secure`；服务端存令牌哈希与过期时间。
- 会话超时：默认空闲 30 分钟、绝对 12 小时（可配置）；管理员可查看并踢掉会话。
- 登录限速：同一用户名/IP 连续失败 5 次锁定 5 分钟（可配置）。
- CSRF：所有非 GET 接口要求自定义请求头 `X-CSRF-Token`（值来自 `/api/v1/auth/me`）并校验 `Origin`/`Referer`。
- 用户管理：创建、禁用/启用、改密、改角色、分配文件根与应用权限；禁用用户即时失效其全部会话；最后一个管理员不可删除/降级。

### 6.2 文件管理

- **固定文件空间**（root）：文件管理只允许访问配置文件 `data_root` 下的 `<data_root>/files` 子目录（ffos 启动时自动创建并清理历史任意路径根记录），不提供任意宿主机路径根配置；`file_roots` 仅保留唯一固定根，管理员默认 `rw`，普通用户默认无文件权限，管理员可按用户授予 `rw` / `ro`。`data/`（数据库、setup-token、应用私有数据）、`apps/`（已安装应用）与 `run_dir` 不暴露给文件管理。
- 请求永远携带 `root_id` + 相对路径，服务端：
  1. 校验 `root_id` 存在于用户授权列表；
  2. 拼接 `root.path + 相对路径` 并 `Clean`；
  3. `filepath.EvalSymlinks` 解析真实路径（目标不存在时解析父目录）；
  4. 确认真实路径仍位于 `root` 真实路径之下（含边界分隔符判断），否则拒绝；
  5. 拒绝 NUL 字节与非法文件名；所有文件操作只在解析后的安全路径上进行。
- 操作：
  - 列目录：名称、类型（文件/目录/符号链接）、大小、修改时间；支持排序与分页（默认每页 500 项）；单目录超过 5000 项返回截断标记。
  - `mkdir`、`rename`（同根内）、`copy`（文件/目录递归，限制并发与总量）、`move`、`delete`（目录需 `recursive=true`，前端二次确认）。（设计决定：第一版 copy/rename/move 仅支持同一授权根内，不支持跨根复制/移动；跨根需求后续版本再做。）
  - 上传：`multipart` 流式写入临时文件，完成后原子 `rename` 到目标；单文件大小上限可配置（默认 2 GB）；限制并发上传数。
  - 下载：支持 `Range`（`http.ServeContent`），正确处理中文文件名（`Content-Disposition` 的 `filename*`）。
  - 搜索：在指定根/子目录内按名称匹配，限制最多扫描 10000 项或 3 秒超时，超限返回截断标记。
- 所有写操作记录审计（用户、操作、路径、结果）。
- 不做：回收站、预览、压缩解压、分享（后续版本）。

### 6.3 设备管理

platform 适配层定义接口，Ubuntu 实现第一版：

| 能力 | 数据来源 / 做法 | 说明 |
| --- | --- | --- |
| 系统信息 | `/etc/os-release`、`uname`、`/proc/cpuinfo`、`/proc/meminfo`、`/sys/class/dmi/id/*`，ARM 嵌入式回退 `/proc/device-tree/model` | 主机名、系统版本、内核、架构、CPU 型号/核数、内存总量、序列号、运行时间 |
| 存储设备 | `lsblk --json -b`（名称、类型、大小、文件系统、UUID、挂载点、型号、序列号），`df -B1` | 列出磁盘/分区/挂载点/使用率 |
| 挂载/卸载 | `mount(8)` / `umount(8)`（通过 `exec.Command` 传校验后的设备与目录） | 仅 admin；目标挂载点限制在配置的挂载基目录（默认 `/mnt`、`/media`）；仅 `/dev` 下的块设备；失败返回系统错误摘要 |
| SMART | 若存在 `smartctl` 则读取健康与温度，否则返回「不支持」 | 可选依赖，不阻塞其他功能 |
| 网络查看 | `ip -j addr`、`ip -j link`、`ip -j route`，`/etc/resolv.conf` | 网卡、MAC、链路状态、IPv4/IPv6、网关、DNS |
| 网络配置 | 优先 NetworkManager（`nmcli`/D-Bus）；否则 netplan（写 `/etc/netplan/90-ffos-<iface>.yaml` 后 `netplan apply`） | 第一版支持以太网 IPv4 静态/DHCP 与 DNS；Wi-Fi/VLAN/bond 仅查看；仅 admin |
| 传感器 | `/sys/class/thermal/thermal_zone*`、`/sys/class/hwmon/*` | 温度（毫摄氏度转摄氏度）、风扇转速；缺失时返回空列表 |
| 外设 | `/sys/bus/usb/devices/*`、`/sys/class/tty/*` | USB 设备（VID/PID/产品/厂商）、串口设备 |

- 设备变更操作（挂载/卸载/网络配置）全部仅 admin、二次确认、写审计日志。
- 第一版不做格式化、分区、RAID、电源控制。

### 6.4 状态监控

- 指标集合（每次采样一个快照）：
  - CPU：总使用率（两次 `/proc/stat` 差值）、loadavg（`/proc/loadavg`）；
  - 内存：total / used / available / swap（`/proc/meminfo`）；
  - 磁盘：每个挂载点用量（`statfs`）与每块盘读写速率（`/proc/diskstats` 差值）；
  - 网络：每块网卡 rx/tx 速率与累计值（`/proc/net/dev` 差值）；
  - 温度/风扇：复用传感器模块；
  - 系统：运行时间、进程数。
- 采集：单个采集协程按固定周期（默认 2 秒，可配置 1–5 秒）采集；一次采样广播给所有已订阅的 WebSocket 客户端；不按客户端重复采集。
- 实时推送：`/api/v1/ws`，客户端发送 `{"type":"subscribe","topic":"metrics"}` 后按周期收到 `{"type":"metrics","data":{...}}`；心跳 ping/pong；客户端断开自动重连；限制最大并发连接数（默认 32）。
- 历史：后台聚合器每 1 分钟把平均/最大值写入 `metrics_history`（按指标名 + 标签如网卡/挂载点）；默认保留 7 天（可配置），定期清理；设置容量上限（默认 50 MB）。
- API：`GET /api/v1/metrics/current`、`GET /api/v1/metrics/history?metric=&from=&to=&step=`。
- 前端状态页：顶部卡片（CPU/内存/磁盘/网络/温度），底部折线图（1 小时 / 6 小时 / 24 小时 / 7 天）。
- 第一版不做告警与通知渠道。

### 6.5 应用管理

**内置应用**（文件、设备、状态、应用中心、系统设置、用户管理）是 SPA 内置页面，不走应用包。

**应用（含后续由应用开发者提供的应用）= 应用包（`.opkg`，tar.gz）**，管理员通过应用中心上传安装。

应用包结构：

```text
myapp.opkg（tar.gz）
├─ manifest.json
├─ icon.png（manifest.icon 指向）
├─ ui/（可选：纯静态前端；manifest 无 service 时由 ffos 直接托管）
└─ bin/ 等应用文件（服务程序与静态资源由应用自己提供）
```

`manifest.json` 最小字段（版本号 `schemaVersion: 1`）：

```json
{
  "schemaVersion": 1,
  "id": "com.example.myapp",
  "name": "示例应用",
  "version": "1.0.0",
  "description": "一句话说明",
  "icon": "icon.png",
  "entry": { "type": "iframe", "path": "/" },
  "service": {
    "command": ["bin/myapp", "--port", "${FFOS_APP_PORT}"],
    "upstream": { "kind": "unix" }
  }
}
```

- `id`：小写反向域名风格，唯一，安装后不可改；`entry.type`：`iframe`（桌面窗口内打开 `/apps/<id><path>`）或 `url`（新标签打开）；`upstream.kind`：`unix`（默认，生成 `/run/ff_os/apps/<id>/app.sock`）或 `tcp`（由 ffos 分配 127.0.0.1 上的空闲端口）。
- `service` 可选：缺省时表示纯静态应用，ffos 将 `ui/` 作为静态站点挂载在 `/apps/<id>/`（`entry.path` 默认 `/`）；存在 `service` 时按下面的运行环境启动。
- 应用运行环境：
  - 安装目录 `/userdata/ff_os/apps/<id>/`（root 拥有，应用只读可用）；
  - 数据目录 `/userdata/ff_os/data/apps/<id>/`，创建专用非特权系统用户 `ffos-app-<id>` 拥有该目录；
  - ffos 生成 systemd 单元 `/etc/systemd/system/ffos-app-<id>.service`（`User=ffos-app-<id>`、`WorkingDirectory=` 安装目录、`Restart=on-failure`），注入环境变量：`FFOS_APP_ID`、`FFOS_APP_DATA_DIR`、`FFOS_APP_CONFIG_DIR`、`FFOS_APP_PORT`、`FFOS_APP_SOCKET`；
  - 应用包不得要求 root 运行（第一版不支持特权应用）。
- 生命周期：
  - 安装：校验包名/大小/manifest 字段/id 唯一性 → 解压到安装目录（防止路径穿越）→ 创建用户与数据目录 → 写 systemd 单元 → `daemon-reload` → `enable --now` → 写入数据库。
  - 启动 / 停止 / 重启 / 启用或禁用开机自启：通过 `systemctl` 子命令（只会是固定动作）。
  - 卸载：停止、disable、删单元与安装目录，删除用户；数据目录默认保留（卸载请求可指定删除数据）。
  - 状态：`systemctl is-active`/`show` 实时查询并与数据库对账；启动时做一次对账。
  - 日志：`journalctl -u ffos-app-<id>` 最近 N 行（上限 500 行）。
  - 权限：应用默认仅 admin 可见可用；admin 可把应用授权给指定 user。
- **统一网关**：
  - 路由 `/apps/<id>/*`：先做会话认证与用户应用访问授权检查，再代理到应用上游。
  - 去掉或重写前缀为 `/`，注入 `X-Forwarded-Prefix: /apps/<id>`、`X-Ffos-User`、`X-Ffos-Role`；**清洗客户端传入的所有 `X-Ffos-*` / `X-Forwarded-*` 头**（防止伪造身份）。
  - 支持 WebSocket 升级与长连接；应用上游只监听 Unix socket 或 `127.0.0.1`，浏览器只能经网关访问。
  - 应用入口（图标、名称、窗口 URL）来自 manifest，注册到桌面与开始菜单。

### 6.6 桌面外壳与窗口管理

- 桌面元素：壁纸、桌面图标（内置应用 + 已安装且当前用户可见的应用）、任务栏（打开窗口列表、开始菜单、用户菜单/注销、时间）、通知（toast + 通知中心）。
- 窗口管理：打开、关闭、最小化、最大化/还原、拖拽、缩放（四边/四角）、焦点与 z-index 递增、多窗口并存；窗口最小化时保留 DOM/iframe 不卸载。
- 应用窗口：内置页面直接渲染 Vue 组件；应用用 iframe 指向 `/apps/<id>/`，`sandbox` 按 6.7 的信任模型配置（第一版受信应用使用 `allow-scripts allow-same-origin allow-forms allow-downloads`；若开放不可信应用必须先完成源隔离）。
- 右键菜单（可选）：桌面/图标刷新；第一版保持最小。
- 状态：桌面布局（图标位置、窗口位置）只在当前页面内存里保存；刷新后重置到默认布局。

### 6.7 应用开发接口（面向后续应用开发者）

目标：后续应用（内部团队或经认证的合作伙伴）按统一规范开发，无需修改 ffos 即可安装到桌面并显示、运行。第一版对外契约为 `schemaVersion: 1`：

1. **应用包与清单（manifest）**：`.opkg`（tar.gz）+ `manifest.json`（字段见 6.5），提供 JSON Schema 与校验结果（缺字段、版本不支持、id 重复等在安装时拒绝）。建议 manifest 记录 `publisher`（发布者标识）与 `homepage`（可选）。
2. **运行契约**：
   - 纯静态应用：无 `service`，前端文件放 `ui/`，由 ffos 在 `/apps/<id>/` 下托管；
   - 带服务应用：有 `service`，ffos 生成 systemd 单元并注入 `FFOS_APP_ID`、`FFOS_APP_PORT`、`FFOS_APP_SOCKET`、`FFOS_APP_DATA_DIR`、`FFOS_APP_CONFIG_DIR`；应用只监听 Unix socket 或 `127.0.0.1`；
   - 统一通过网关暴露：`/apps/<id>/*`；应用必须支持挂在子路径下（资源用相对路径或读取 `X-Forwarded-Prefix`）；
   - 身份传递：网关完成会话认证与用户应用访问授权校验后，向应用上游注入 `X-Ffos-User-Id`、`X-Ffos-User`、`X-Ffos-Role`、`X-Ffos-App-Id`；清洗客户端传入的 `X-Ffos-*`/`X-Forwarded-*` 头。
3. **桌面宿主集成（Host Bridge）**：
   - 入口注册：manifest 的 `entry` 决定桌面/开始菜单图标与打开方式（`iframe` 在桌面窗口显示，`url` 新标签打开）；窗口标题与图标来自 manifest。
   - 窗口内消息协议：桌面壳与 iframe 应用通过 `postMessage` 通信，消息体使用 `ffos` 命名空间并携带协议版本；第一版提供：
     - 壳 → 应用：`ffos:context`（appId、当前用户显示名/角色、主题、语言）；
     - 应用 → 壳：`ffos:window.setTitle`、`ffos:notify`（桌面通知）、`ffos:resize`（建议窗口尺寸）、`ffos:open`（请求打开 URL/其他应用入口，可选）。
   - 应用页面必须可独立加载，不依赖宿主注入；未知消息忽略。
4. **开发、调试与发布流程**：
   - 交付物：应用开发指南、manifest JSON Schema、两个示例应用（纯静态 UI 型、带后端服务型）；
   - 打包：按目录约定生成 `.opkg`（第一版可用脚本/tar，后续提供 `ffos-app` 打包 CLI）；
   - 调试：管理员先安装应用，通过 `/apps/<id>/` 访问；本地开发可用任意代理模拟 `X-Ffos-*` 请求头（文档说明只用于开发）；
   - 发布：第一版由管理员在应用中心上传 `.opkg` 安装。

**信任与隔离边界（设计决定）**：

- 桌面窗口中的 iframe 应用与 ffos 同源（`/apps/<id>/`），同源脚本拥有与桌面页相同的 Cookie 与 API 访问能力；`sandbox` 属性挡不住恶意同源脚本读取会话或调用 `/api/v1`。
- 因此第一版应用开发接口**面向受信应用**（我方应用、内部团队或经认证的合作伙伴，由管理员安装即视为信任），manifest 中标记 `trust: "trusted"`（缺省为 `trusted`，未来不可信应用需显式声明并配套隔离）。
- **不把第一版开放给任意不可信第三方代码**。若未来要做公开应用生态，必须先增加源隔离（独立子域或等价机制 + 短时启动票据/应用级身份），再扩展 manifest 与网关；这属于后续版本设计。
- 用户已确认：第一版应用开发接口面向**受信应用**（我方应用、内部团队或经认证的合作伙伴，由管理员安装即视为信任），不做公开第三方应用生态。如果未来要做公开生态，必须先增加源隔离（独立子域或等价机制 + 短时启动票据/应用级身份），再扩展 manifest 与网关；这属于后续版本设计。

## 7. API 概览

统一前缀 `/api/v1`，请求/响应 JSON；错误格式：

```json
{ "error": { "code": "FILES_PATH_ESCAPE", "message": "human readable" } }
```

| 资源 | 接口 |
| --- | --- |
| 认证 | `POST /auth/login`、`POST /auth/logout`、`GET /auth/me` |
| 用户 | `GET/POST /users`、`PATCH/DELETE /users/{id}`、`POST /users/{id}/password` |
| 文件空间/授权 | `GET /files/roots`、`GET /file-roots`（只读）、`GET/PUT /users/{id}/file-roots`（固定根 `rw`/`ro`） |
| 文件 | `GET /files/list?root=&path=`、`GET /files/stat`、`POST /files/mkdir`、`POST /files/rename`、`POST /files/copy`、`POST /files/move`、`POST /files/delete`、`POST /files/upload`、`GET /files/download`、`GET /files/search?root=&path=&q=` |
| 设备 | `GET /device/info`、`GET /device/storage`、`POST /device/storage/mount`、`POST /device/storage/unmount`、`GET /device/network`、`PATCH /device/network/{iface}`、`GET /device/sensors`、`GET /device/peripherals` |
| 监控 | `GET /metrics/current`、`GET /metrics/history`、`GET /ws`（WebSocket） |
| 应用 | `GET /apps`、`POST /apps/install`（上传 .opkg）、`DELETE /apps/{id}`、`POST /apps/{id}/start|stop|restart`、`PATCH /apps/{id}`（自启/授权）、`GET /apps/{id}/logs` |
| 设置 | `GET/PATCH /settings` |
| 审计 | `GET /audit/logs`（admin） |
| 网关 | `/apps/{id}/*`（非 `/api` 前缀） |

所有写接口要求 `X-CSRF-Token`；所有接口按 6.1 权限矩阵校验；错误码语义化并可在前端映射提示。

## 8. 数据模型（SQLite）

| 表 | 关键字段 | 说明 |
| --- | --- | --- |
| `users` | id, username UNIQUE, password_hash, role, disabled, created_at, updated_at | 角色 `admin`/`user` |
| `sessions` | token_hash PK, user_id, created_at, expires_at, last_seen_at, ip, user_agent | 可撤销会话 |
| `file_roots` | id, name, path UNIQUE, created_at | 唯一固定根（`<data_root>/files`，名称「文件空间」） |
| `user_file_roots` | user_id, root_id, access (`rw`/`ro`) | 用户与根授权 |
| `apps` | id PK, name, version, manifest_json, installed_at, autostart, created_by | 应用元数据（状态实时查 systemd） |
| `app_access` | app_id, user_id | 普通用户的应用授权 |
| `metrics_history` | ts, metric, label, value | 1 分钟聚合样本，建 `(metric, ts)` 索引 |
| `audit_logs` | id, ts, user_id, username, action, target, result, detail | 保留策略可配置 |
| `settings` | key PK, value | 系统设置（非敏感） |

- 所有时间用 UTC Unix 秒；数据库开启 WAL；启动时自动迁移。

## 9. 安全设计

- 认证与授权：见 6.1；所有接口默认拒绝，路由显式声明所需角色。
- 路径安全：只用 `root_id` + 相对路径，`EvalSymlinks` 后做前缀边界校验；拒绝越界、NUL、超长名称。
- 命令执行：统一 `exec.Command(name, args...)`，不经 shell；参数来自校验后的枚举/路径/数值范围；不拼接用户输入进命令字符串。
- 网关：只允许白名单路径；清洗入站 `X-Ffos-*`/`X-Forwarded-*`；上游仅本机 socket/localhost；访问前校验用户对应用的授权。
- 上传：大小限制、写入临时文件后原子替换、限制并发；解压 `.opkg` 与 tar 包时校验目标路径不逃出目录（防 zip-slip）。
- 危险操作：挂载/卸载、网络配置、卸载应用删除数据等需要前端二次确认 + 后端审计；默认拒绝未知动作。
- 传输：默认 HTTP（内网）；可配置 TLS 证书；Cookie 在 HTTPS 下加 `Secure`；登录和敏感操作建议启用 HTTPS。
- 审计：登录成功/失败、用户变更、文件写操作、设备变更、应用安装/生命周期操作、权限变更均记录；默认保留 30 天且限制大小。
- 错误返回：不向客户端泄露堆栈与内部路径；详细错误进日志。

## 10. 资源预算与性能目标

以 Ubuntu 22.04/24.04、低配嵌入式设备为基准：

| 项 | 预算 |
| --- | --- |
| 二进制大小（含内嵌前端） | ≤ 40 MB |
| 前端构建产物（原始/压缩） | ≤ 15 MB / ≤ 5 MB |
| 运行数据占用（DB + 日志 + 历史 + 审计） | 默认总上限 ≤ 200 MB（各项可配置，定期清理） |
| 进程内存 | 空闲 RSS ≤ 30 MB；常规 ≤ 60 MB；峰值 ≤ 128 MB（默认设置 `GOMEMLIMIT=128MiB`） |
| 产品自身 Flash 预留 | ≤ 200 MB（不含 Ubuntu 底子） |
| 目标整机 | 最低 Flash 4 GB / RAM 512 MB；推荐 RAM 1 GB |
| 实时推送 | 采样周期默认 2 秒，单实例支持 ≥ 32 个 WebSocket 客户端 |
| 文件流式传输 | 上传/下载不整文件入内存，按固定缓冲流式处理 |
| 首屏加载 | 局域网内 ≤ 1 秒（本地无外网依赖） |

实现要求：Idle/常规内存与二进制大小作为验收项实测；禁止引入会显著增加体积/内存的依赖。

## 11. 测试与验收

### 11.1 自动化测试

- 单元测试：路径解析与逃逸（`..`、符号链接、前缀混淆）、密码与会话、CSRF、RBAC 矩阵、manifest 校验、应用包解压防逃逸、指标差值计算、网关头清洗与路径重写、文件搜索限流。
- 集成测试（Ubuntu 22.04 与 24.04；arm64 至少构建验证，条件允许 QEMU 跑）：
  - 登录/注销/会话失效/登录限速；
  - 文件 CRUD、上传下载（含 Range）、搜索、越权访问拒绝；
  - 设备信息、存储列表、loop 设备挂载/卸载；网络模块使用 fake 适配器或跳过写配置；
  - WebSocket 指标推送与历史查询；
  - 安装示例应用包（Unix socket 与 TCP 两种上游）、启动/停止/重启/卸载、iframe 菜单与 `/apps/<id>/` 代理（HTTP + WebSocket）、非授权用户访问被拒；
  - 按 6.7 的示例应用（静态型与服务型）安装后在桌面窗口显示，`ffos:context`/`ffos:notify` 等 postMessage 生效，`X-Ffos-*` 身份头正确注入且客户端伪造头被清洗；
  - 打包产物真实重启（systemd 单元可拉起）。
- 验收命令：`make test`、`make build`（交叉编译 amd64/arm64）。
- 测试交付（用户确认）：本机 Ubuntu 上跑单元/集成测试；本次同时交付 QEMU 自动测试脚本，覆盖 Ubuntu 22.04/24.04 环境的冒烟测试与 arm64 构建 + 启动冒烟（无 KVM 时可用 TCG，脚本注明耗时）。

### 11.2 验收标准

1. 能在干净的 Ubuntu 22.04/24.04 上安装并启动 `ffos.service`，浏览器打开默认端口出现登录页。
2. 管理员可创建普通用户并分配文件根与应用；普通用户登录后看不到未授权内容且无法调用管理接口。
3. 六块核心功能按第 6 节可用；窗口最小化/切换不丢状态。
4. 权限矩阵、路径逃逸、网关头伪造、未登录访问均有测试且通过。
5. 资源实测满足第 10 节预算（二进制大小、空闲/峰值 RSS、数据目录上限策略）。
6. 无 Docker、无外部网络依赖即可完成全部第一版功能。
7. 应用开发接口（6.7）齐备：manifest 规范与校验、运行契约、宿主消息协议、应用开发指南与两个示例应用；示例应用可通过管理员上传 `.opkg` 安装并在桌面窗口显示、运行。

## 12. 留给实现者的设计空间

- 前端具体视觉风格、布局细节、组件拆分；图表库在 uPlot 或同等轻量库中选择。
- `go.mod` 依赖选择（SQLite 纯 Go 驱动、WebSocket 库、路由库、日志库等），只需满足静态编译、体积和内存预算。
- 指标历史表的具体结构、索引与聚合 SQL 写法。
- 上传并发数、复制/搜索等操作的内部限流参数（在预算与验收范围内调优）。
- systemd 单元模板细节、首次初始化向导的交互细节。
- 应用包打包工具（第一版可先手动打 tar.gz，配套 CLI 可后补）。
- 设备/网络适配的具体命令输出解析细节与错误信息整理。

## 13. 后续版本候选（不在第一版）

Docker/容器应用、文件预览与压缩、回收站/分享、SMB/NFS 共享、存储池/RAID、格式化、告警通知、应用商店与升级、Web 终端、多设备纳管、PAM/LDAP/SSO、特权 helper 拆分、移动端适配。

## 14. 决策记录

### 用户已确认

- 方向：路线 A（Web 管理桌面壳），不是远程桌面。
- 第一版范围：账户与角色、桌面外壳与窗口管理、文件管理、本机设备管理、状态监控、应用管理（含入口与统一网关）。
- 形态：产品，装在服务器与嵌入式 Ubuntu 上；多用户，主要管理员使用。
- 第一版不引入 Docker。
- 采纳方案 1（自研薄壳 + Go 单二进制一体化）。
- 需要开放应用开发接口，让后续应用按规范开发并能显示在桌面上（第一版交付契约与示例，见 6.7）。
- 应用开放边界：第一版面向受信应用（内部团队 / 经认证的合作伙伴，管理员安装即信任），不做公开第三方生态。
- 第一版交付方式：手工部署（二进制 + 示例 systemd 单元 + 部署说明），不做自动安装与升级/数据库迁移流程。
- 测试环境与范围：本机 Ubuntu 跑测试，并交付 QEMU 自动测试脚本（Ubuntu 22.04/24.04 冒烟 + arm64 构建/冒烟）。
- 文件 copy/rename/move 第一版仅限同一授权根内，不支持跨根操作。

### 设计者提议（待用户在批准时确认或纠正）

- 目标最低硬件 4 GB Flash / 512 MB RAM，推荐 1 GB RAM；产品自身预算见第 10 节。
- 技术栈：Go 后端（CGO 关闭、纯 Go SQLite、单二进制内嵌前端）+ Vue 3 + TypeScript + Vite。
- `ffos` 第一版以 root 运行，后续再考虑特权 helper 拆分。
- 账户体系独立自建（不接 PAM/系统账号）。
- 应用包方案：`.opkg` + manifest + systemd 服务 + 专用非特权用户；第一版不提供应用包内安装脚本，不做应用热升级。
- 第一版设备管理不做格式化/分区，网络配置仅支持以太网 IPv4 静态/DHCP。
- 文件管理不做预览/压缩/回收站/分享。
- 启动级配置在 `/etc/ffos/config.toml`，业务配置在 SQLite（见 5.1）。

## 15. 确认记录

设计文档已于 2026-12-21 经用户批准；目标硬件底线按 4 GB Flash / 512 MB RAM（推荐 1 GB RAM）、无 Docker 执行。设计审查提出的问题已全部按用户确认更新至第 14 节。
