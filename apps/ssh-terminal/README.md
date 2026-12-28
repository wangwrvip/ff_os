# SSH 终端应用（com.example.ssh-terminal）

ffos 的独立应用包：在桌面 iframe 窗口中提供浏览器内 SSH 终端，可连接本机设备
（默认 `127.0.0.1:22`）或任意可达远程设备；支持密码与私钥（含可选 passphrase）认证、
主机密钥校验（首次确认 + `known_hosts`）、PTY/输入输出/resize、会话上限与空闲超时，
并通过统一网关与 Host Bridge 集成到 ffos。

本工程是独立 Go module（不依赖 ffos 源码或 `internal/*`），只遵循
`docs/app-dev/guide.md` 的 `schemaVersion: 1` 应用契约。离线 xterm.js 资源已随包附带，
页面不引用 CDN。

## 目录

```text
apps/ssh-terminal/
├─ go.mod / go.sum
├─ Makefile                  # build / test / pack / clean
├─ scripts/pack-app.sh       # 独立打包脚本
├─ manifest.json             # com.example.ssh-terminal，service: bin/ssh-terminal (unix)
├─ app-key.json              # 平台方签发后放入根目录（仓库不预置/不提交真实私钥）
├─ icon.svg
├─ ui/
│  ├─ index.html             # 连接表单 + xterm 终端，资源使用相对路径
│  ├─ app.js                 # 前端逻辑、WebSocket 协议、Host Bridge
│  ├─ app_test.mjs           # Node 前端脚本测试（可选，需 node）
│  └─ vendor/                # xterm.js 5.5.0、addon-fit 0.10.0、CSS 与 LICENSE（MIT）
└─ server/
   ├─ main.go                # 入口：监听 FFOS_APP_SOCKET / FFOS_APP_PORT
   ├─ app.go                 # HTTP 路由、身份头校验、静态托管、WebSocket 升级
   ├─ protocol.go            # v1 消息协议、目标/认证校验、错误码
   ├─ hostkey.go             # known_hosts（JSON，0600，原子写入）
   ├─ session.go             # SSH 拨号、PTY/Shell、输入输出、resize、空闲超时、清理
   ├─ sshserver_test.go      # 测试用内存 SSH 服务器（密码/公钥/PTY/resize/回显）
   └─ app_test.go            # 后端单元与集成测试
```

## 构建、测试与打包

```bash
make test      # go test ./...（有 node 时附带前端脚本测试）
make build     # 生成 bin/ssh-terminal（静态链接）
make pack      # 生成 dist/com.example.ssh-terminal.opkg
```

也可以使用独立 CLI：

```bash
# 在仓库根先构建 ffos-app（仅开发机需要）
make ffos-app
# 在 apps/ssh-terminal 目录
../../build/ffos-app validate .
../../build/ffos-app pack . dist/com.example.ssh-terminal.opkg
```

打包产物 `.opkg` 为 tar.gz：包根只含运行时白名单 `manifest.json` + `app-key.json`（若已签发）+ `icon.svg` + `ui/` + `bin/ssh-terminal`；
`server/` 源码、`go.mod`/`go.sum`、`Makefile`、`scripts/`、`README.md` 等不会进入包内（`ui/` 内的 `app_test.mjs` 等测试脚本也会被排除），
可上传到 ffos 应用中心安装（默认仅管理员可见，管理员可在应用中心授权普通用户）。

## 应用授权 key（安装必需）

ffos 安装 `.opkg` 时要求包根存在与 `manifest.id = com.example.ssh-terminal`、
`manifest.name = SSH 终端` 绑定的 `app-key.json`。本仓库不预置固定 key，也不保存平台私钥。

1. 开发者向平台方提交本应用 manifest 的 `id` 与显示名称，申请签发；
2. 平台方使用离线保管的平台私钥签发并交付 `app-key.json`：

   ```bash
   # 平台方：平台密钥对初始化（仅首次，私钥 0600 离线保管）
   ffos-app keygen --private /root/ffos-platform.key --public /root/ffos-platform.pub
   # 将输出的 app_public_key = "..." 写入 ffos 的 /etc/ffos/config.toml 并重启

   # 平台方：一条命令为 SSH 终端签发 app-key.json（直接填 id 与 name，无需应用目录/manifest）
   ffos-app sign --key /root/ffos-platform.key \
     --id com.example.ssh-terminal --name "SSH 终端" \
     --out /root/ffos-platform
   # 权限列表：本应用未声明 permissions，按空列表签发（schemaVersion 2 key）
   # --out 传目录：生成 /root/ffos-platform/com.example.ssh-terminal/app-key.json（目录自动创建）
   # 同时追加/更新 /root/ffos-platform/app-key-list.json 授权列表
   # 也可 --out 指定 .json 文件路径或省略（当前目录 app-key.json）
   ```

3. 开发者把收到的 `app-key.json` 放到本工程根目录，再执行：

   ```bash
   ffos-app validate .
   make pack
   ```

- 同一 `id/name/permissions` 的版本升级（修改 `version`）继续使用原 key；修改 `id`、`name` 或 `permissions` 必须重新申请。
- 缺失/非法/绑定不匹配的 key 会导致安装返回 403 `APP_KEY_INVALID`；ffos 未配置
  `app_public_key` 时安装返回 403 `APP_KEY_UNCONFIGURED`。`validate`/`pack` 在缺少 key 时仍可运行，
  但产物不能通过启用授权的 ffos 安装。
- `app-key.json` 是公开签名文件，可随包分发；平台私钥（`platform.key`）绝不能提交到仓库或发给开发者。
- 平台授权列表 `app-key-list.json` 默认保存在平台私钥同目录（`--list` 可覆盖），仅记录公开信息与签发时间，不保存私钥。
- 本期授权只防未申请应用被安装，不对包内容防篡改；同 `id/name` 合法 key 的包替换不在防护范围。

## 本地开发调试

```bash
make build
../../build/ffos-app dev . --listen 127.0.0.1:18090 --user dev --role admin --no-browser
# 浏览器访问 http://127.0.0.1:18090/apps/com.example.ssh-terminal/
```

开发代理会模拟 ffos 网关注入 `X-Ffos-User-Id`、`X-Ffos-User`、`X-Ffos-Role` 等身份头；
`ffos-app dev` 不做登录/CSRF 校验，仅限本机开发调试。

## 安装与运行

1. 管理员在 ffos 应用中心上传 `com.example.ssh-terminal.opkg` 安装。
2. ffos 创建专用非特权用户、数据目录 `/userdata/ff_os/data/apps/com.example.ssh-terminal/`、
   运行目录 `/run/ff_os/apps/com.example.ssh-terminal/` 与 systemd 单元并启动 `bin/ssh-terminal`。
3. 打开桌面 SSH 终端图标，填写目标与认证信息连接：
   - 本机：`127.0.0.1:22`（默认）；
   - 远程：目标主机/IP、端口、用户名；
   - 认证：密码，或粘贴 PEM/OpenSSH 私钥（可填私钥口令）。
4. 首次连接未知主机时会显示主机密钥指纹（SHA256），用户需点击“接受并继续”或“拒绝”；
   接受后记录到 `known_hosts`，后续连接直接校验；若主机密钥变化则拒绝连接并提示
   `SSH_HOST_KEY_CHANGED`。

## 环境变量与配置

| 变量 | 说明 | 默认 |
| --- | --- | --- |
| `FFOS_APP_SOCKET` | Unix socket 监听路径（生产由 ffos 注入） | — |
| `FFOS_APP_PORT` | TCP 模式端口（仅当未设置 SOCKET 时使用） | 本地开发 18090 |
| `FFOS_APP_DATA_DIR` | 数据目录，保存 `known_hosts` | `.ffos-dev/data`（本地） |
| `FFOS_APP_UI_DIR` | 前端静态目录 | `ui` |
| `FFOS_SSH_MAX_SESSIONS` | 并发会话上限（1–64） | 8 |
| `FFOS_SSH_IDLE_TIMEOUT` | 会话空闲超时（Go duration，≥1s） | `30m` |

服务只监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`，不绑定公网地址。
WebSocket 握手必须携带网关注入的 `X-Ffos-User-Id`（正整数）与 `X-Ffos-User`，
否则返回 401；应用不信任客户端伪造的身份头（由 ffos 网关统一清洗并重新注入）。

## WebSocket 协议（v1）

路径 `/ws`（经网关为 `/apps/com.example.ssh-terminal/ws`），消息为 JSON 文本帧：

- 客户端 → 服务端：`connect`、`hostkey-confirm`、`input`、`resize`、`disconnect`；
- 服务端 → 客户端：`hostkey-challenge`、`ready`、`output`、`error`、`closed`。

限制与错误码：

- 单条消息上限 64 KiB（超过返回 `SSH_INVALID_REQUEST`）；
- 错误码：`SSH_INVALID_REQUEST`、`SSH_INVALID_TARGET`、`SSH_INVALID_AUTH`、
  `SSH_HOST_KEY_CHANGED`、`SSH_HOST_KEY_REJECTED`、`SSH_DIAL_FAILED`、`SSH_AUTH_FAILED`、
  `SSH_SESSION_LIMIT`、`SSH_SESSION_TIMEOUT`、`SSH_INTERNAL`；
- 会话上限默认 8，空闲超时默认 30 分钟；触发后清理 SSH 会话与并发槽位并通知客户端。

## 安全与隐私

- 页面不使用内联 CDN 或外部网络资源；xterm.js 与 fit 插件为本地 vendored 文件（MIT）。
- **凭据仅存在于内存会话**：密码、私钥与 passphrase 不写入磁盘、不写入日志、不进入
  `known_hosts`；前端在发送 `connect` 后清空表单中的明文。
- `known_hosts` 仅保存主机公钥（base64）、指纹、算法与时间，文件权限 0600，原子写入；
  已知主机密钥变化时拒绝连接且不覆盖原记录。
- 应用运行在 ffos 专用非特权用户下，不修改 ffos 核心；第一版仍按受信应用边界交付。
- 不提供 SFTP、端口转发、跳板机、SSH config/Agent、会话录制与命令审计。

## 常见错误

| 错误码/现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 握手 401 `UNAUTHORIZED` | 未通过 ffos 网关访问或身份头缺失 | 经桌面/网关访问 `/apps/com.example.ssh-terminal/`，不要直连上游 |
| `SSH_INVALID_TARGET` | 主机名/端口/用户名非法；remote 模式缺少 host/port | 修正目标（端口 1–65535，用户名 ≤64 字节） |
| `SSH_INVALID_AUTH` / `SSH_AUTH_FAILED` | 认证方式/密码/私钥为空或非法；密码错误、私钥口令错误或未授权 | 检查认证方式与凭据（错误信息不会回显密钥内容） |
| `SSH_HOST_KEY_REJECTED` | 首次连接主机密钥被拒绝或确认超时 | 核对指纹后重新连接并接受 |
| `SSH_HOST_KEY_CHANGED` | 已知主机密钥与当前服务端不一致 | 确认中间人风险；如需更新需管理员清理对应 `known_hosts` 记录 |
| `SSH_DIAL_FAILED` | 网络不可达、端口未监听或 SSH 服务异常 | 检查目标网络与 sshd 状态 |
| `SSH_SESSION_LIMIT` | 并发会话数达到上限 | 断开闲置会话或调整 `FFOS_SSH_MAX_SESSIONS` |
| `SSH_SESSION_TIMEOUT` | 会话空闲超时 | 重新连接 |
| 安装返回 403 `APP_KEY_INVALID` | 包根缺少 `app-key.json`，或 `appId/appName` 与 manifest 不一致、签名无效 | 按“应用授权 key”流程重新申请签发并打包 |
| 安装返回 403 `APP_KEY_UNCONFIGURED` | ffos 未配置 `app_public_key` | 平台方运行 `ffos-app keygen` 并把配置行写入 `/etc/ffos/config.toml` 后重启 |
| 页面样式或脚本 404 | 被放到非 `/apps/<id>/` 路径或静态资源缺失 | 确认经网关访问且 `ui/vendor/*` 已打包 |
