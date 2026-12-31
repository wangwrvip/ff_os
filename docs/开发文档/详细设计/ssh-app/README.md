# ssh-app 模块详细设计

更新日期：2026-12-31

## 模块概述

ssh-app 是 ffos 的一个独立应用工程与独立应用包（`com.example.ssh-terminal`）：源码位于 `apps/ssh-terminal/`，自带独立 `go.mod`、`Makefile` 与 `scripts/pack-app.sh`（不 import ffos 内部包，按 TASK-003 独立工程约定）；通过 ffos 现有应用开发接口安装到桌面，为已登录且获授权的用户提供浏览器内 SSH 终端，支持连接本机设备（默认 `127.0.0.1:22`）和远程设备。它不修改 ffos 核心代码，依赖 ffos 提供的应用生命周期、统一网关与 Host Bridge。

完整产品契约见 `docs/app-dev/guide.md` 与 `docs/app-dev/manifest.schema.json`；需求见 `需求分析/REQ-002-ssh-terminal-app.md`。

## 安装与运行位置

应用通过应用中心安装后，ffos 将文件与运行资源放在以下位置（与 `docs/app-dev/guide.md`、`docs/deploy.md` 一致）：

| 内容 | 位置 | 说明 |
| --- | --- | --- |
| 应用文件（解压后的 `manifest.json`、`ui/`、`bin/` 等） | `/userdata/ff_os/apps/<id>/` | root 拥有，应用只读；上传的 `.opkg` 压缩包安装后不保留 |
| 应用数据与 `known_hosts` | `/userdata/ff_os/data/apps/<id>/`（含 `config/` 子目录） | 专用用户可写，目录权限 0700；卸载默认保留，`deleteData=true` 时删除 |
| 运行时目录（Unix socket） | `/run/ff_os/apps/<id>/app.sock` | 由 ffos 创建并 chown 给应用专用用户 |
| systemd 单元 | `/etc/systemd/system/ffos-app-<id>.service` | 安装时生成，卸载时删除 |
| 专用系统用户 | `ffos-app-<id 前缀 15 位>-<sha256 前 6 位>` | 非特权用户，卸载时删除 |
| 应用元数据与授权 | `/userdata/ff_os/data/ffos.db`（`apps`、`app_access` 表） | SQLite 持久化 |

默认持久化根目录由 `config.toml` 的 `data_root` 控制（默认 `/userdata/ff_os`）；测试/本地开发可由 ffos 侧环境变量（不是本应用读取）`FFOS_APPS_DIR`、`FFOS_RUN_DIR`、`FFOS_UNIT_DIR` 覆盖 ffos 的安装/运行/单元目录（见 `docs/deploy.md` 第 9 节「测试/开发用环境变量」），集成测试把数据安装到临时目录。本应用自身只读取 `FFOS_APP_SOCKET`、`FFOS_APP_PORT`、`FFOS_APP_DATA_DIR`、`FFOS_APP_UI_DIR`、`FFOS_SSH_MAX_SESSIONS`、`FFOS_SSH_IDLE_TIMEOUT`。

## 职责与边界

- 负责：
  - 应用包清单与目录结构（`manifest.json`、`icon.svg`、`ui/`、`bin/ssh-terminal`）；
  - 应用服务进程：静态终端页面托管、WebSocket 会话端点、SSH 客户端连接（密码/私钥认证）、PTY 与窗口 resize、主机密钥校验（TOFU/known_hosts）、会话限制与清理；
  - 终端前端：xterm.js 离线资源、连接表单、主机密钥确认交互、终端输入输出、状态/错误提示、Host Bridge 消息；
  - 应用内 WebSocket 消息协议与 `known_hosts` 数据目录持久化。
- 不负责：
  - 用户登录、会话 Cookie、应用授权、CSRF（由 ffos 网关与 `/api/v1` 负责）；
  - 应用安装/启停/卸载、systemd 单元与专用用户（由 ffos `apps.Manager` 负责）；
  - SFTP、端口转发、跳板机、SSH config、Agent 转发、终端录制与命令审计（第一版不做）；
  - 目标 SSH 服务端的部署与账号管理（由目标设备管理员负责）。

## 接口定义

### 应用包与清单

```text
apps/ssh-terminal/          # 独立 Go 工程（可单独复制/构建，不依赖 ffos 源码）
├─ go.mod / go.sum
├─ Makefile                 # build / test / pack
├─ scripts/pack-app.sh      # 独立打包脚本（或使用 ffos-app pack）
├─ manifest.json
├─ app-key.json             # 平台方签发的安装授权 key（不预置在仓库，签发后放入根目录）
├─ icon.svg
├─ ui/                      # 终端页面与离线 xterm.js 资源
│  ├─ index.html
│  ├─ app.js
│  └─ vendor/               # xterm.js / xterm.css 等本地静态资源
└─ server/                  # Go 服务源码；构建输出 bin/ssh-terminal
   └─ main.go

com.example.ssh-terminal.opkg（tar.gz，打包产物）
├─ manifest.json
├─ app-key.json             # 安装授权 key（绑定 id + name；启用授权的 ffos 安装必需）
├─ icon.svg
├─ ui/
└─ bin/ssh-terminal         # 服务可执行文件（manifest.service.command[0]）
```

manifest 关键字段（已实现）：

```json
{
  "schemaVersion": 1,
  "id": "com.example.ssh-terminal",
  "name": "SSH 终端",
  "version": "1.0.0",
  "description": "通过浏览器连接本机或远程设备的 SSH 终端",
  "icon": "icon.svg",
  "publisher": "ffos",
  "trust": "trusted",
  "entry": { "type": "iframe", "path": "/" },
  "service": {
    "command": ["bin/ssh-terminal"],
    "upstream": { "kind": "unix" }
  }
}
```

### 环境变量与上游监听

- 监听 `FFOS_APP_SOCKET` 指定的 Unix socket（默认 `upstream.kind: unix`）；若设置 `FFOS_APP_PORT` 则监听 `127.0.0.1:${FFOS_APP_PORT}`；两者都未设置时仅用于本地开发，监听 `127.0.0.1:18090`（不用于生产）。
- 使用 `FFOS_APP_DATA_DIR` 保存 `known_hosts`（JSON 数组格式，文件权限 0600，原子写入；目录由 ffos 创建为 0700）。
- 本地开发/测试可用 `FFOS_APP_UI_DIR` 指定前端目录（默认 `ui`）；可选 `FFOS_SSH_MAX_SESSIONS`（1–64，默认 8）与 `FFOS_SSH_IDLE_TIMEOUT`（默认 `30m`）。
- 不读取也不写入 `FFOS_APP_CONFIG_DIR` 中的凭据；凭据只在内存会话中存在。

### HTTP / WebSocket 端点（应用内）

| 方法与路径 | 说明 | 认证 |
| --- | --- | --- |
| `GET /` | 返回 `ui/index.html`；静态资源使用相对路径或 `X-Forwarded-Prefix`，支持挂在 `/apps/<id>/` 子路径 | 经 ffos 网关会话认证 |
| `GET /vendor/*` | 返回离线 xterm.js 等静态资源 | 同上 |
| `GET /ws` | WebSocket 升级；浏览器经 `/apps/<id>/ws` 访问，网关重写为 `/ws` | 网关认证 + 应用授权；握手请求必须包含 `X-Ffos-User-Id` 与 `X-Ffos-User`，否则 401 |

所有 HTTP/WS 响应在应用侧不返回 ffos Cookie；应用仅信任网关注入的 `X-Ffos-*` 头。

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
- 消息限制：单帧文本 ≤64 KiB（输入/输出分块），连接请求只能发送一次；会话默认空闲超时 30 分钟（可配置上限），单应用实例最多 8 个并发会话（可配置，超过返回 `SSH_SESSION_LIMIT`）。
- 错误码：`SSH_INVALID_REQUEST`、`SSH_INVALID_TARGET`、`SSH_INVALID_AUTH`、`SSH_HOST_KEY_CHANGED`、`SSH_HOST_KEY_REJECTED`、`SSH_DIAL_FAILED`、`SSH_AUTH_FAILED`、`SSH_SESSION_LIMIT`、`SSH_SESSION_TIMEOUT`、`SSH_INTERNAL`。

### 前端与 Host Bridge

- 页面加载后立即渲染连接表单与终端容器，不依赖宿主注入；收到 `ffos:context` 后仅用于展示当前用户/角色。
- 连接成功发送 `{ type: "ffos:window.setTitle", v: 1, appId: "com.example.ssh-terminal", title: "SSH: user@host" }`；连接/断开/失败/主机密钥待确认发送 `{ type: "ffos:notify", v: 1, appId: "com.example.ssh-terminal", text: "..." }`（与 `docs/app-dev/guide.md` 顶层字段约定一致）。
- 页面独立渲染，不等待宿主注入；收到 `ffos:context` 仅更新用户信息展示。发送 `connect` 后立即清空表单中的密码、私钥与 passphrase。
- WebSocket URL 从当前 iframe 路径推导（例如 `window.location.pathname` 以 `/apps/com.example.ssh-terminal/` 为前缀时连接到同前缀的 `ws`），兼容 ffos 网关前缀重写；不使用硬编码根路径。

## 实现结构

实现文件（独立 Go module `example.com/ffos-ssh-terminal`，位于 `apps/ssh-terminal/`）：

| 文件 | 职责 |
| --- | --- |
| `server/main.go` | 读取 `FFOS_APP_SOCKET`/`FFOS_APP_PORT`、`FFOS_APP_DATA_DIR`、`FFOS_APP_UI_DIR`、`FFOS_SSH_MAX_SESSIONS`、`FFOS_SSH_IDLE_TIMEOUT` 并启动 HTTP 服务 |
| `server/app.go` | `Config`/`App`/`NewApp`/`Handler`；`/ws` 身份头校验与升级、静态资源托管与路径安全、`wsConn` 串行写 |
| `server/protocol.go` | v1 客户端/服务端消息结构、`normalizeTarget`/`normalizeHost`/`normalizeSize`/`buildAuthMethod`、错误码与分类 |
| `server/hostkey.go` | `HostKeyRecord`、`HostKeyStore`（`known_hosts` 加载/查询/新增、0600 原子写入）、密钥变化哨兵错误 |
| `server/session.go` | `connState`/`activeSession`/`sessionOutput`；后台拨号与认证、TOFU 确认、PTY/Shell、输入输出、resize、空闲监控、清理与通知 |
| `ui/index.html` / `ui/app.js` | 连接表单、xterm.js 终端、主机密钥确认、Host Bridge 顶层字段消息 |
| `ui/vendor/` | xterm.js 5.5.0、addon-fit 0.10.0、CSS 与 MIT LICENSE（离线本地资源） |
| `ui/app_test.mjs` | Node 前端脚本测试（独立渲染、Host Bridge、连接/确认/断开流程） |
| `server/sshserver_test.go` / `server/app_test.go` | 内存测试 SSH 服务器与后端单元/集成测试 |

### 数据结构

- `ConnectMessage`：`Type/V`、`Target{Mode, Host, Port, Username}`、`Auth{Method, Password, PrivateKey, Passphrase}`、`Cols/Rows`；校验后转为 `normalizedTarget`（IPv6 去掉方括号、local 默认 `127.0.0.1:22`）；仅在内存中使用，不落盘、不写日志。
- `ServerMessage`：对应上述 WebSocket JSON 协议（`changed` 为 `*bool`，挑战消息序列化 `changed:false`）；未知 `type` 或版本不为 1 返回 `SSH_INVALID_REQUEST`。
- `HostKeyRecord`（持久化）：`host`、`port`、`algorithm`、`publicKey`（base64 公钥 wire 格式）、`fingerprint`（`SHA256:...`）、`addedAt`（RFC3339 UTC）；保存于 `$FFOS_APP_DATA_DIR/known_hosts`（JSON 数组、排序、0600、临时文件原子重命名）。
- `HostKeyStore`：并发安全；`Lookup` 查询，`Add` 仅在不存在时新增；已有不同公钥返回 `errHostKeyChanged` 且绝不覆盖。
- `activeSession`（内存）：`id`（`s-<n>`）、`client`/`sshSession`、`stdin`、输入队列、`done`、`lastActive`；断开/超时/远端退出/连接关闭时由 `finishSession` 幂等关闭全部资源并释放并发槽位。

## 流程

1. 管理员在应用中心安装 `com.example.ssh-terminal.opkg`；ffos 先校验包根 `app-key.json` 的 Ed25519 签名与 `manifest.id/name` 绑定（缺失/无效返回 403 `APP_KEY_INVALID`，未配置平台公钥返回 403 `APP_KEY_UNCONFIGURED`），通过后创建专用用户/数据目录/运行目录、写 systemd 单元并启动 `bin/ssh-terminal`。
2. 用户打开桌面图标；桌面通过 `/apps/com.example.ssh-terminal/` 加载 iframe，页面加载 xterm.js 并建立 `ws(s)://<host>/apps/com.example.ssh-terminal/ws`。
3. ffos 网关校验会话 Cookie、应用授权与 Upgrade；清洗客户端头并注入 `X-Ffos-*` / `X-Forwarded-Prefix` 后代理到应用 Unix socket。
4. 应用读取身份头；客户端发送 `connect`；应用校验目标与认证字段，解析私钥（如需 passphrase），建立 SSH 连接并校验主机密钥。
5. 未知主机：发送 `hostkey-challenge`，等待用户确认；确认后保存 `known_hosts` 并继续；拒绝/密钥变化则返回错误并关闭。
6. 建立 SSH session，请求 PTY（`xterm-256color`）与 shell；双向桥接 WebSocket 文本消息与 SSH 输入输出；`resize` 转发 `window-change`。
7. 用户断开、WebSocket 关闭、SSH 退出、空闲超时或达到会话上限时清理 goroutine/SSH 连接/会话；不记录凭据。

## 依赖

- 后端：Go 标准库、`github.com/gorilla/websocket`、`golang.org/x/crypto/ssh`（仓库 `go.mod` 已有相关依赖；实现时确认版本与静态编译）。
- 前端：xterm.js 及 fit 插件（静态资源随应用包本地打包，离线可用，不引用 CDN）。
- 构建/打包：在 `apps/ssh-terminal/` 内执行 `make build` 编译 `bin/ssh-terminal`、`make test` 运行独立模块测试、`make pack`（调用自带 `scripts/pack-app.sh` 或 `ffos-app pack`）生成 `.opkg`；打包只含运行时白名单（`manifest.json`、`app-key.json`（若存在）、`icon.svg`、`ui/`、`bin/ssh-terminal`），`server/` 源码、`go.mod`/`go.sum`、`Makefile`、`scripts/`、`README.md` 与 `ui/app_test.mjs` 等测试脚本不入包；不依赖 ffos 根 module 或 `internal/*`。
- 运行环境：ffos 第一版应用运行时（Ubuntu 22.04/24.04，root + systemd）；目标 SSH 服务可网络可达。

## 测试要点（已实现）

- 后端单元/集成测试（`server/*_test.go`，使用内存 SSH 服务器）：
  - `TestHostKeyStorePersistenceAndChanged`：`known_hosts` 0600、持久化重载、幂等新增、密钥变化拒绝且不覆盖；
  - `TestStaticAssetsAndTraversal`：静态页面与离线 vendor 资源、无外链、缺失 404、符号链接逃逸与 `..` 拒绝；
  - `TestWSAuthRequired`：缺少/非法 `X-Ffos-User-Id`/`X-Ffos-User` 返回 401，合法头可升级；
  - `TestPasswordConnectTOFUResizeDisconnect`：local 默认目标、首次主机密钥挑战（`changed:false`）、确认写入 `known_hosts`、ready、输入回显、resize 通知、断开清理、二次连接免挑战、服务端换密钥返回 `SSH_HOST_KEY_CHANGED`、数据目录无密码；
  - `TestHostKeyRejected`：拒绝确认返回 `SSH_HOST_KEY_REJECTED` 且不写 `known_hosts`；
  - `TestPrivateKeyAuth`：明文/带 passphrase 私钥认证成功、错误 passphrase/未授权密钥返回 `SSH_AUTH_FAILED`、错误消息与数据目录不泄露密钥/口令；
  - `TestRemoteMode`：`mode: remote` 与 local 行为一致；
  - `TestInvalidRequestsAndSessionLimit`：非法 target/auth、版本/未知类型、超过 64 KiB 消息、并发上限 `SSH_SESSION_LIMIT` 与槽位释放后重连；
  - `TestIdleTimeout`：空闲超时返回 `SSH_SESSION_TIMEOUT` 与 `closed(idle-timeout)` 并清理；
  - `TestConcurrentSessionsCleanup`：多会话互不干扰、断开后槽位/SSH 连接/goroutine 回落。
- 前端脚本测试（`ui/app_test.mjs`，`node --test`）：独立渲染、`ffos:context`、WebSocket 子路径推导、连接消息、清空密码、主机密钥接受/拒绝、`ready` 后顶层字段 `ffos:window.setTitle`/`ffos:notify`、输入/resize/断开。需 Node 18+；`make test` 在有 node 时执行。
- 打包/安装：`tests/pack_app_test.sh`（扩展）校验独立工程构建、临时平台密钥按 `--id/--name` 直签 `app-key.json` 并记录授权列表、`.opkg` 成员与 manifest；`apps/ssh-terminal/README.md` 说明一条命令申请/放置 key、授权列表与错误码；现有 gateway 测试验证 `/apps/<id>/*` 代理、头清洗/注入与未授权 403；真实 root+systemd/QEMU 安装/卸载/WebSocket 经网关路径（TC-SSH-010）待具备环境补跑。
- 手工验收：桌面窗口打开、本机/远程连接、主机密钥首次确认、断开重连、错误提示、Host Bridge 标题/通知。
- 用例文档见 `详细设计/测试设计/用例/ssh-app.md`。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-22 | v0.1 | 新建 ssh-app 模块详细设计：应用包结构、网关/身份头对接、WebSocket 协议、主机密钥、会话限制与测试要点 |
| 2026-12-22 | v0.2 | 明确 SSH 应用为独立 Go 工程（`apps/ssh-terminal/`，独立 go.mod/Makefile/打包脚本），与 TASK-003 独立工程模板/CLI 约定对齐 |
| 2026-12-22 | v0.3 | 按实现同步后端/前端结构、known_hosts JSON 格式、Host Bridge 顶层字段、`SSH_SESSION_LIMIT` 错误码、测试文件与覆盖说明 |
| 2026-12-22 | v0.4 | TASK-004：应用包需携带平台方签发的 `app-key.json`（不在仓库预置私钥/key）；安装流程增加授权验签；README 与打包测试同步 |
| 2026-12-22 | v0.5 | 签发简化：README 改为 `ffos-app sign --key ... --id com.example.ssh-terminal --name "SSH 终端"` 一条命令直接签发，自动登记授权列表 `app-key-list.json` |
