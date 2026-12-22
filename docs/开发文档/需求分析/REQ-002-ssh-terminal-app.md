# REQ-002：ffos SSH 终端应用

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-002 |
| 状态 | 已完成（root+systemd/QEMU 验收待环境） |
| 涉及模块 | 详细设计/ssh-app/README.md |
| 关联任务 | TASK-002 |

## 背景

ffos 第一版已经提供 Web 管理桌面与应用开发接口（`docs/app-dev/guide.md`、`docs/app-dev/manifest.schema.json`），但桌面还没有终端类应用。管理员和运维人员需要从浏览器桌面直接连接本机设备或远程设备的 SSH 服务，进行命令行操作，而不必在本地另外安装 SSH 客户端或暴露额外端口。

本需求以 **ffos 应用包**形式交付 SSH 终端应用（用户确认），复用现有应用生命周期、统一网关与桌面 iframe 窗口，不修改 ffos 核心接口；应用面向受信应用边界。

## 目标

- 交付可安装的 `.opkg` 应用包 `com.example.ssh-terminal`：桌面图标打开后显示终端界面，经 ffos 统一网关 `/apps/com.example.ssh-terminal/*` 与 WebSocket 连接后端。
- 支持连接**本机设备**（默认 `127.0.0.1:22`）和**任意可达远程设备**（界面输入主机、端口、用户名）。
- 支持**密码认证**与**私钥认证**（私钥支持可选 passphrase）；凭据只在会话内使用，不写入日志、不持久化到磁盘。
- 支持终端交互（PTY、输入输出、窗口 resize、断开连接）、目标主机密钥校验（首次信任确认 + 已知主机校验）以及会话数量/空闲超时限制。
- 提供应用包、后端服务、前端页面、打包/构建脚本、测试与使用说明，遵循 `docs/app-dev/guide.md` 的 `schemaVersion: 1` 契约。

## 范围

- 包含：
  - 独立 Go 应用工程 `apps/ssh-terminal/`（自带 `go.mod`、`Makefile`、`scripts/pack-app.sh`，不 import ffos 内部包），及打包后的应用包结构：`manifest.json`、`icon.svg`、`ui/`（本地离线 xterm.js 资源与终端页面）、`bin/ssh-terminal` 服务程序；
  - 后端 Go 服务：监听 `FFOS_APP_SOCKET`（默认 Unix socket，支持 `FFOS_APP_PORT` 的 TCP 模式），提供静态页面、WebSocket `/ws`、SSH 客户端连接、PTY、窗口 resize、主机密钥校验与会话管理；
  - 前端终端页面：xterm.js 终端渲染、连接表单（本机/远程、主机、端口、用户名、密码/私钥/口令、保存主机密钥确认）、连接状态与错误提示、断开重连、Host Bridge 集成；
  - 应用内 WebSocket 消息协议（连接、输入、输出、resize、主机密钥确认、错误、关闭）；
  - 应用专用数据目录中的 `known_hosts` 持久化（只保存主机密钥记录，不保存登录凭据）；
  - 构建与打包：`make` 目标编译服务二进制、`scripts/pack-app.sh` 生成 `.opkg`；
  - 自动化测试：Go 单元测试（主机密钥、协议、SSH 桥接、会话限制、凭据不落日志/磁盘）与基于测试 SSH 服务器的集成测试；在具备 root + systemd 的 Ubuntu 环境验证安装、启动、网关 WebSocket 与卸载。
- 不包含：
  - 不修改 ffos 核心源码、manifest schema、统一网关或桌面壳（仅按现有应用开发接口对接）；
  - 不支持 SFTP/端口转发/多跳跳板机/SSH 配置文件解析；
  - 不保存会话历史、命令记录、密码或私钥；不提供 SSH Agent 转发；
  - 不面向不可信第三方应用或公开多租户场景；不提供 root 直连特权绕过。

## 对接接口（现有 ffos 契约摘要）

1. **manifest**：`schemaVersion: 1`、`id: "com.example.ssh-terminal"`、`name`、`version`、`icon`、`entry: { "type": "iframe", "path": "/" }`、`service: { "command": ["bin/ssh-terminal"], "upstream": { "kind": "unix" } }`、`trust: "trusted"`。
2. **运行环境**：systemd 以专用非特权用户启动服务，注入 `FFOS_APP_ID`、`FFOS_APP_SOCKET`、`FFOS_APP_PORT`、`FFOS_APP_DATA_DIR`、`FFOS_APP_CONFIG_DIR`；服务只监听 socket 或 `127.0.0.1`，不得监听公网地址。
3. **统一网关**：浏览器访问 `/apps/com.example.ssh-terminal/*`，ffos 完成会话认证与应用授权后代理到应用上游，支持 WebSocket Upgrade；重写前缀为 `/`；清洗客户端 `Cookie`、`X-Ffos-*`、`X-Forwarded-*`、`Forwarded` 头；注入 `X-Ffos-User-Id`、`X-Ffos-User`、`X-Ffos-Role`、`X-Ffos-App-Id`、`X-Forwarded-Prefix`。
4. **应用身份**：应用在 WebSocket 握手请求中读取 `X-Ffos-User-Id` / `X-Ffos-User` / `X-Ffos-Role` 作为当前用户身份；缺少身份头（非经网关访问）时拒绝连接，防止绕过 ffos 认证。
5. **Host Bridge**：`postMessage` 协议 `v: 1`；接收 `ffos:context`，发送 `ffos:window.setTitle`（显示终端目标）、`ffos:notify`（连接/断开/错误通知）。
6. **应用访问控制**：应用默认仅管理员可用；管理员可在应用中心将应用授权给普通用户（`app_access`）。SSH 目标连接范围（本机/远程）由应用内表单控制，第一版不新增 ffos 后端接口。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | 独立工程 `apps/ssh-terminal/` 可独立构建/测试/打包，应用包符合 manifest schema，可在应用中心安装、卸载 | `cd apps/ssh-terminal && go test ./... && make build && make pack`、`bash tests/pack_app_test.sh`（扩展）、root+systemd 集成 |
| AC-2 | 打开桌面窗口显示终端页面；静态资源经 `/apps/com.example.ssh-terminal/` 加载且不依赖外网/CDN | 网关集成测试、页面资源检查、手工验收 |
| AC-3 | 使用密码和私钥（含可选 passphrase）连接本机 `127.0.0.1:22` 与远程 SSH 服务，PTY 输入输出与 resize 正常，断开后资源释放 | Go 集成测试（内置测试 SSH 服务器）、手工/root 环境验证 |
| AC-4 | 首次连接未知主机需用户确认指纹并写入 `known_hosts`；主机密钥变化时拒绝连接并提示 | Go 单元/集成测试覆盖 TOFU、匹配、变化拒绝 |
| AC-5 | 未登录访问网关返回 401，未授权普通用户返回 403；客户端伪造 `X-Ffos-*` 头被清洗，应用只信任网关注入身份 | 现有 gateway/httpapi 测试 + SSH 应用握手测试 |
| AC-6 | 凭据不写日志、不落盘；超过并发会话上限或空闲超时被拒绝/关闭；非法主机/端口/超大消息返回语义化错误 | Go 单元测试、静态检查 |
| AC-7 | Host Bridge `ffos:context`、`window.setTitle`、`notify` 生效；应用页面可独立加载（不依赖宿主注入才渲染） | 前端/协议测试、手工验收 |
| AC-8 | 本机自动化测试与资源预算（应用自身不显著增加 ffos 进程内存；服务空闲内存有记录）通过；提供使用说明 | `go test ./...`、`scripts/measure-resources.sh`、文档检查 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-22 | 新建需求卡：SSH 终端应用（本机+远程，应用包形态，密码+私钥认证，full 档位） | 用户提出需求并确认四项决策 |
| 2026-12-22 | 明确 SSH 应用作为独立 Go 工程示例（`apps/ssh-terminal/`），依赖 TASK-003 模板/CLI 约定 | 用户要求应用可独立工程化，便于后续他人开发 |
| 2026-12-22 | 实现独立工程 `apps/ssh-terminal/`（后端 SSH 桥接/TOFU known_hosts/会话限制、前端离线 xterm.js 与 Host Bridge、测试与 README）；本机自动化、打包与冒烟通过；AC-1～AC-8 中 root+systemd/QEMU 安装卸载待环境补跑 | TASK-002 实施与测试记录 |
