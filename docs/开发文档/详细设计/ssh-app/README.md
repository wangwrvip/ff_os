# ssh-app 模块详细设计

更新日期：2026-12-22

## 模块概述

ssh-app 是 osdir 的一个独立应用工程与独立应用包（`com.example.ssh-terminal`）：源码位于 `apps/ssh-terminal/`，自带独立 `go.mod`、`Makefile` 与 `scripts/pack-app.sh`（不 import osdir 内部包，按 TASK-003 独立工程约定）；通过 osdir 现有应用开发接口安装到桌面，为已登录且获授权的用户提供浏览器内 SSH 终端，支持连接本机设备（默认 `127.0.0.1:22`）和远程设备。它不修改 osdir 核心代码，依赖 osdir 提供的应用生命周期、统一网关与 Host Bridge。

完整产品契约见 `docs/app-dev/guide.md` 与 `docs/app-dev/manifest.schema.json`；需求见 `需求分析/REQ-002-ssh-terminal-app.md`。

## 安装与运行位置

应用通过应用中心安装后，osdir 将文件与运行资源放在以下位置（与 `docs/app-dev/guide.md`、`docs/deploy.md` 一致）：

| 内容 | 位置 | 说明 |
| --- | --- | --- |
| 应用文件（解压后的 `manifest.json`、`ui/`、`bin/` 等） | `/userdata/ff_os/apps/<id>/` | root 拥有，应用只读；上传的 `.opkg` 压缩包安装后不保留 |
| 应用数据与 `known_hosts` | `/userdata/ff_os/data/apps/<id>/`（含 `config/` 子目录） | 专用用户可写，目录权限 0700；卸载默认保留，`deleteData=true` 时删除 |
| 运行时目录（Unix socket） | `/run/ff_os/apps/<id>/app.sock` | 由 osdir 创建并 chown 给应用专用用户 |
| systemd 单元 | `/etc/systemd/system/osdir-app-<id>.service` | 安装时生成，卸载时删除 |
| 专用系统用户 | `osdir-app-<id 前缀 15 位>-<sha256 前 6 位>` | 非特权用户，卸载时删除 |
| 应用元数据与授权 | `/userdata/ff_os/data/osdir.db`（`apps`、`app_access` 表） | SQLite 持久化 |

默认持久化根目录由 `config.toml` 的 `data_root` 控制（默认 `/userdata/ff_os`）；测试/本地开发可通过 `data_root` 或环境变量 `OSDIR_APPS_DIR`、`OSDIR_RUN_DIR`、`OSDIR_UNIT_DIR` 覆盖，集成测试把数据安装到临时目录。

## 职责与边界

- 负责：
  - 应用包清单与目录结构（`manifest.json`、`icon.svg`、`ui/`、`bin/ssh-terminal`）；
  - 应用服务进程：静态终端页面托管、WebSocket 会话端点、SSH 客户端连接（密码/私钥认证）、PTY 与窗口 resize、主机密钥校验（TOFU/known_hosts）、会话限制与清理；
  - 终端前端：xterm.js 离线资源、连接表单、主机密钥确认交互、终端输入输出、状态/错误提示、Host Bridge 消息；
  - 应用内 WebSocket 消息协议与 `known_hosts` 数据目录持久化。
- 不负责：
  - 用户登录、会话 Cookie、应用授权、CSRF（由 osdir 网关与 `/api/v1` 负责）；
  - 应用安装/启停/卸载、systemd 单元与专用用户（由 osdir `apps.Manager` 负责）；
  - SFTP、端口转发、跳板机、SSH config、Agent 转发、终端录制与命令审计（第一版不做）；
  - 目标 SSH 服务端的部署与账号管理（由目标设备管理员负责）。

## 接口定义

### 应用包与清单

```text
apps/ssh-terminal/          # 独立 Go 工程（可单独复制/构建，不依赖 osdir 源码）
├─ go.mod / go.sum
├─ Makefile                 # build / test / pack
├─ scripts/pack-app.sh      # 独立打包脚本（或使用 osdir-app pack）
├─ manifest.json
├─ icon.svg
├─ ui/                      # 终端页面与离线 xterm.js 资源
│  ├─ index.html
│  ├─ app.js
│  └─ vendor/               # xterm.js / xterm.css 等本地静态资源
└─ server/                  # Go 服务源码；构建输出 bin/ssh-terminal
   └─ main.go

com.example.ssh-terminal.opkg（tar.gz，打包产物）
├─ manifest.json
├─ icon.svg
├─ ui/
└─ bin/ssh-terminal         # 服务可执行文件（manifest.service.command[0]）
```

manifest 关键字段（待实现示例）：

```json
{
  "schemaVersion": 1,
  "id": "com.example.ssh-terminal",
  "name": "SSH 终端",
  "version": "1.0.0",
  "description": "通过浏览器连接本机或远程设备的 SSH 终端",
  "icon": "icon.svg",
  "publisher": "osdir",
  "trust": "trusted",
  "entry": { "type": "iframe", "path": "/" },
  "service": {
    "command": ["bin/ssh-terminal"],
    "upstream": { "kind": "unix" }
  }
}
```

### 环境变量与上游监听

- 监听 `OSDIR_APP_SOCKET` 指定的 Unix socket（默认 `upstream.kind: unix`）；若设置 `OSDIR_APP_PORT` 则监听 `127.0.0.1:${OSDIR_APP_PORT}`；两者都未设置时仅用于本地开发，监听 `127.0.0.1:18090`（不用于生产）。
- 使用 `OSDIR_APP_DATA_DIR` 保存 `known_hosts`（文件权限 0600，目录由 osdir 创建为 0700）。
- 不读取也不写入 `OSDIR_APP_CONFIG_DIR` 中的凭据；凭据只在内存会话中存在。

### HTTP / WebSocket 端点（应用内）

| 方法与路径 | 说明 | 认证 |
| --- | --- | --- |
| `GET /` | 返回 `ui/index.html`；静态资源使用相对路径或 `X-Forwarded-Prefix`，支持挂在 `/apps/<id>/` 子路径 | 经 osdir 网关会话认证 |
| `GET /vendor/*` | 返回离线 xterm.js 等静态资源 | 同上 |
| `GET /ws` | WebSocket 升级；浏览器经 `/apps/<id>/ws` 访问，网关重写为 `/ws` | 网关认证 + 应用授权；握手请求必须包含 `X-Osdir-User-Id` 与 `X-Osdir-User`，否则 401 |

所有 HTTP/WS 响应在应用侧不返回 osdir Cookie；应用仅信任网关注入的 `X-Osdir-*` 头。

### 应用内 WebSocket 消息协议（v1）

消息为 UTF-8 JSON 文本帧；字段 `type` 必填，`v` 固定为 1。

客户端 → 服务端：

```json
{ "type": "connect", "v": 1, "target": { "mode": "local", "host": "127.0.0.1", "port": 22, "username": "root" },
  "auth": { "method": "password", "password": "..." }, "cols": 120, "rows": 32 }
{ "type": "connect", "v": 1, "target": { "mode": "remote", "host": "192.168.1.10", "port": 22, "username": "ops" },
  "auth": { "method": "privateKey", "privateKey": "-----BEGIN ...", "passphrase": "" }, "cols": 120, "rows": 32 }
{ "type": "hostkey-confirm", "v": 1, "fingerprint": "SHA256:...", "accept": true }
{ "type": "input", "v": 1, "data": "ls -l\r" }
{ "type": "resize", "v": 1, "cols": 120, "rows": 40 }
{ "type": "disconnect", "v": 1 }
```

服务端 → 客户端：

```json
{ "type": "hostkey-challenge", "v": 1, "host": "127.0.0.1", "port": 22, "algorithm": "ssh-ed25519", "fingerprint": "SHA256:...", "changed": false }
{ "type": "ready", "v": 1, "sessionId": "s-1", "host": "127.0.0.1", "port": 22, "username": "root" }
{ "type": "output", "v": 1, "data": "..." }
{ "type": "error", "v": 1, "code": "SSH_AUTH_FAILED", "message": "..." }
{ "type": "closed", "v": 1, "reason": "remote-exit" }
```

- 连接目标校验：`host` 仅允许主机名/IP 字面量（不含空白、NUL、`/`），`port` 为 1–65535 整数；`mode=local` 时默认 `127.0.0.1:22`，仍允许用户显式填写（由前端表单约束）；`username` 长度 ≤64 且不含控制字符。
- 主机密钥：连接时用 `golang.org/x/crypto/ssh` 的 `HostKeyCallback` 校验 `known_hosts`；未知主机发送 `hostkey-challenge`（`changed=false`），用户确认后追加记录并继续；已知主机密钥不匹配时发送 `error`（`SSH_HOST_KEY_CHANGED`）并拒绝，不提供忽略选项。
- 消息限制：单帧文本 ≤64 KiB（输入/输出分块），连接请求只能发送一次；会话默认空闲超时 30 分钟（可配置上限），单应用实例最多 8 个并发会话（可配置，超过返回 `SSH_TOO_MANY_SESSIONS`）。
- 错误码：`SSH_INVALID_REQUEST`、`SSH_INVALID_TARGET`、`SSH_INVALID_AUTH`、`SSH_HOST_KEY_CHANGED`、`SSH_HOST_KEY_REJECTED`、`SSH_DIAL_FAILED`、`SSH_AUTH_FAILED`、`SSH_SESSION_LIMIT`、`SSH_SESSION_TIMEOUT`、`SSH_INTERNAL`。

### 前端与 Host Bridge

- 页面加载后立即渲染连接表单与终端容器，不依赖宿主注入；收到 `osdir:context` 后仅用于展示当前用户/角色。
- 连接成功发送 `{ type: "osdir:window.setTitle", v: 1, appId: "com.example.ssh-terminal", title: "SSH: user@host" }`；连接/断开/失败可发送 `osdir:notify`。
- WebSocket URL 从当前 iframe 路径推导（例如 `window.location.pathname` 以 `/apps/com.example.ssh-terminal/` 为前缀时连接到同前缀的 `ws`），兼容 osdir 网关前缀重写；不使用硬编码根路径。

## 数据结构

（以下为规划结构，实现时落在 `apps/ssh-terminal/server`；标注「待实现」的符号不属于现有 osdir 核心接口。）

- `ConnectRequest`（待实现）：`Target{Mode, Host, Port, Username}`、`Auth{Method, Password, PrivateKey, Passphrase}`、`Cols/Rows`；仅在内存中使用，序列化时不落盘、不写日志。
- `ClientMessage` / `ServerMessage`（待实现）：对应上述 WebSocket JSON 协议；`Type` 决定分支，未知 `type` 忽略并返回 `SSH_INVALID_REQUEST`。
- `HostKeyRecord`（待实现，持久化）：`host`、`port`、`algorithm`、`publicKey`（base64）、`fingerprint`、`addedAt`；保存于 `$OSDIR_APP_DATA_DIR/known_hosts`，文件权限 0600。
- `Session`（待实现，内存）：`id`、`userID`、`username`、`target`、`sshClient`、`sshSession`、`stdin/stdout`、`createdAt`、`lastActiveAt`、`cols/rows`；断开/超时/进程退出时关闭全部资源。

## 流程

1. 管理员在应用中心安装 `com.example.ssh-terminal.opkg`；osdir 创建专用用户/数据目录/运行目录、写 systemd 单元并启动 `bin/ssh-terminal`。
2. 用户打开桌面图标；桌面通过 `/apps/com.example.ssh-terminal/` 加载 iframe，页面加载 xterm.js 并建立 `ws(s)://<host>/apps/com.example.ssh-terminal/ws`。
3. osdir 网关校验会话 Cookie、应用授权与 Upgrade；清洗客户端头并注入 `X-Osdir-*` / `X-Forwarded-Prefix` 后代理到应用 Unix socket。
4. 应用读取身份头；客户端发送 `connect`；应用校验目标与认证字段，解析私钥（如需 passphrase），建立 SSH 连接并校验主机密钥。
5. 未知主机：发送 `hostkey-challenge`，等待用户确认；确认后保存 `known_hosts` 并继续；拒绝/密钥变化则返回错误并关闭。
6. 建立 SSH session，请求 PTY（`xterm-256color`）与 shell；双向桥接 WebSocket 文本消息与 SSH 输入输出；`resize` 转发 `window-change`。
7. 用户断开、WebSocket 关闭、SSH 退出、空闲超时或达到会话上限时清理 goroutine/SSH 连接/会话；不记录凭据。

## 依赖

- 后端：Go 标准库、`github.com/gorilla/websocket`、`golang.org/x/crypto/ssh`（仓库 `go.mod` 已有相关依赖；实现时确认版本与静态编译）。
- 前端：xterm.js 及 fit 插件（静态资源随应用包本地打包，离线可用，不引用 CDN）。
- 构建/打包：在 `apps/ssh-terminal/` 内执行 `make build` 编译 `bin/ssh-terminal`、`make test` 运行独立模块测试、`make pack`（调用自带 `scripts/pack-app.sh` 或 `osdir-app pack`）生成 `.opkg`；不依赖 osdir 根 module 或 `internal/*`。
- 运行环境：osdir 第一版应用运行时（Ubuntu 22.04/24.04，root + systemd）；目标 SSH 服务可网络可达。

## 测试要点

- 单元测试（待实现）：
  - manifest 校验与打包内容；静态资源相对路径与子路径兼容；
  - 目标地址/端口/用户名/认证字段校验；非法输入错误码；
  - 私钥解析（带/不带 passphrase）、密码认证字段校验、凭据不进入日志/错误消息/磁盘；
  - `known_hosts` 首次记录、匹配、密钥变化拒绝、文件权限；
  - 会话数上限、空闲超时、WebSocket 断开/SSH 断开清理。
- 集成测试（待实现）：
  - 使用 `golang.org/x/crypto/ssh` 搭建内存测试 SSH 服务器（密码/公钥认证、PTY、回显），经应用 WebSocket 桥接验证输入输出、resize、退出；
  - 使用 `httptest` + 应用处理器验证未带身份头返回 401、带身份头可建立连接；
  - 现有 gateway 测试验证 `/apps/<id>/ws` 升级、头清洗/注入与未授权 403；在 root+systemd/QEMU 环境验证真实安装、启动、访问、卸载。
- 手工验收：桌面窗口打开、本机/远程连接、主机密钥首次确认、断开重连、错误提示、Host Bridge 标题/通知。
- 用例文档见 `详细设计/测试设计/用例/ssh-app.md`。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-22 | v0.1 | 新建 ssh-app 模块详细设计：应用包结构、网关/身份头对接、WebSocket 协议、主机密钥、会话限制与测试要点 |
| 2026-12-22 | v0.2 | 明确 SSH 应用为独立 Go 工程（`apps/ssh-terminal/`，独立 go.mod/Makefile/打包脚本），与 TASK-003 独立工程模板/CLI 约定对齐 |
