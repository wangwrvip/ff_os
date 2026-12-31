# 独立应用工程与 ffos-app CLI

更新日期：2026-12-31

本文说明如何在 ffos 源码仓库之外独立开发、测试、调试、打包和发布 ffos 应用。
运行时契约（`manifest.json`、`.opkg`、环境变量、统一网关、Host Bridge）见
[开发指南](guide.md) 与 [manifest schema](manifest.schema.json)，本页只讲独立工程与开发工具。

## 1. 两种获取工程的方式

### 1.1 复制模板

仓库根目录的 [`app-template/`](../../app-template/README.md) 是一个仅依赖 Go 标准库的独立服务应用模板，
可直接复制到任意目录：

```bash
cp -r app-template ~/my-ffos-app
cd ~/my-ffos-app
```

按需修改：

- `manifest.json` 的 `id`（小写字母数字点连字符，首尾字母数字）、`name`、`version`；
- `go.mod` 的 module 路径；
- `Makefile` 的 `APP_ID`。

### 1.2 使用 ffos-app 初始化

`ffos-app init` 生成同样结构的新工程（目标目录必须不存在或为空，拒绝覆盖非空目录）：

```bash
# 服务应用（默认 kind=service，生成独立 go.mod 与 server/main.go）
ffos-app init ~/my-ffos-app --id com.example.myapp --name "My App"

# 静态应用（无 service、无 Go 代码，仅 manifest/icon/ui 与打包脚本）
ffos-app init ~/my-static-app --id com.example.static --name "Static App" --kind static

# 服务应用指定默认 TCP 端口（不传则 manifest 使用 unix 上游）
ffos-app init ~/my-tcp-app --id com.example.tcp --name "TCP App" --port 18091
```

生成的工程不引用 `ffos/internal/*`，可单独复制、版本管理、构建和发布。

## 2. 工程结构

```text
my-ffos-app/
├─ go.mod                  # 独立 module，仅 Go 标准库
├─ manifest.json           # schemaVersion 1 或 2（2 可声明 permissions），entry iframe，service（upstream.kind 为 unix 或 tcp）
├─ icon.svg                # 应用图标
├─ ui/
│  ├─ index.html           # 使用相对路径资源，演示 Host Bridge
│  └─ app.js
├─ server/
│  ├─ main.go              # 监听 FFOS_APP_SOCKET / FFOS_APP_PORT，提供 / 与 /api/hello
│  └─ main_test.go
├─ bin/server              # 初始占位脚本；make build 后覆盖为真实二进制
├─ Makefile                # build / test / pack / clean
├─ scripts/pack-app.sh     # 独立打包脚本（不依赖 ffos 仓库）
├─ .gitignore
└─ README.md
```

- 服务程序的工作目录是应用安装目录，读取前端等文件请使用相对路径（如 `./ui/index.html`）。
- 前端位于 `/apps/<id>/` 子路径下，页面资源与 API 请求必须使用相对路径。
- 初始 `bin/server` 是为了让工程在未构建前也能通过目录校验的占位脚本；
  `ffos-app pack` 与模板打包脚本都会检测占位标记并在未执行 `make build` 时拒绝打包。

## 3. 构建与测试

```bash
make test     # go test ./...
make build    # go build -trimpath -o bin/server ./server
```

也可以只用 Go 命令：

```bash
go test ./...
go build -trimpath -o bin/server ./server
```

## 4. ffos-app CLI

构建 CLI（仓库内）：

```bash
make ffos-app        # 产物 build/ffos-app（静态单二进制，可脱离源码树分发）
build/ffos-app version
```

子命令：

```text
ffos-app version
ffos-app init <dir> --id <app-id> --name <display-name> [--kind service|static] [--port 18090]
ffos-app validate <app-dir>
ffos-app pack <app-dir> <output.opkg>
ffos-app dev <app-dir> [--listen 127.0.0.1:18090] [--user dev] [--role admin] [--no-browser]
ffos-app keygen --private <platform.key> --public <platform.pub>
ffos-app sign --key <platform.key> --id <app-id> --name <display-name> [--permissions root,docker] [--out <dir|file.json>] [--list app-key-list.json]
ffos-app sign --key <platform.key> --manifest <manifest.json> [--out <dir|file.json>] [--list app-key-list.json]
```

`keygen` 与 `sign` 供**平台方**离线生成平台 Ed25519 密钥对并签发应用授权 key，私钥不得提交仓库或交给开发者。`sign` 支持直接填 `--id/--name/--permissions`（不需要应用目录）：`--out` 传目录时输出 `<目录>/<appId>/app-key.json` 并自动递归创建目录，不传时默认当前目录 `app-key.json`，以 `.json` 结尾时按具体文件路径兼容；同时把公开授权记录追加/更新到平台私钥同目录 `app-key-list.json`（`--list` 可覆盖，记录含 `permissions`）；`--manifest` 模式保持兼容（从 manifest 读取 `permissions`，不能同时指定 `--permissions`）。

### 4.1 validate 校验规则

`ffos-app validate <app-dir>` 与服务端使用同一套 manifest 规则（`apps.ParseManifest`/`ValidateManifest`）：

- `manifest.json` 存在且无未知字段，`schemaVersion` 必须为 `1` 或 `2`，`id`/`name`/`version`/`icon`/`entry`/`trust` 合法；
- 权限规则：`schemaVersion: 1` 不允许非空 `permissions`；`schemaVersion: 2` 的 `permissions` 仅支持 `["docker"]` 与 `["root"]`，不可重复，且声明时必须同时带 `service`；空数组视同未声明（v1/v2 均允许，不触发 `service` 要求）；
- `icon` 为包内相对路径且对应常规文件，解析符号链接后不得逃出应用目录；
- 静态应用（无 `service`）必须存在 `ui/index.html`；
- 服务应用 `service.command[0]` 必须是包内存在且具有执行权限的常规文件；
- `service.command` 不得是绝对路径或包含 `..`；
- 若根目录存在 `app-key.json`，校验其大小/格式（schemaVersion 1/2、alg/appId/appName/permissions/签名长度）及 `appId/appName/permissions` 与 manifest 一致；缺失不报错（`validate` 不持有平台公钥，不验签）。

合法退出码 0；非法退出码 1，并在 stderr 输出可读错误。

### 4.2 pack 打包规则

`ffos-app pack <app-dir> <output.opkg>` 先校验目录，再生成 tar.gz 格式的 `.opkg`：

- 只打包运行时白名单，包根成员固定为：`manifest.json`、`manifest.icon` 指向的图标、`ui/`（存在时）、服务应用 `manifest.service.command[0]`，以及根目录存在时的 `app-key.json`（缺失仍可打包，但启用授权的 ffos 安装会拒绝）；`ffos-app pack` 按 4.1 节同一规则校验 manifest（含 schemaVersion 1/2 与 `permissions` 约束），不通过则不生成包；
- 源码、文档、工具、测试、构建脚本与本地文件（如 `server/`、`docs/`、`scripts/`、`tools/`、`Makefile`、`go.mod`、`README.md`、`fnos.host`）不会进入 `.opkg`；白名单目录范围内仍跳过 `.git/`、`node_modules/`、`dist/`、`.ffos-dev/`、`*.opkg`、测试脚本（`*_test.*`/`*.test.*`/`*.spec.*`）与 `.DS_Store`；
- 跳过输出文件自身，输出路径可位于应用目录内；
- 拒绝符号链接等非常规文件（与服务端安全解压规则一致）；
- 服务二进制仍是占位脚本或缺失时失败并提示 `make build`；静态应用缺 `ui/index.html` 时失败；
- 先写临时文件再原子重命名；失败退出码 1。

生成的包与 `scripts/pack-app.sh` 兼容，可被 ffos `apps.ExtractPackage` 解压校验。

> `ffos-app pack` 的白名单固定为基础运行时文件，不含应用自定义的额外运行时（例如 `bin/frpc`、
> `bin/tailscaled`、资源目录等）。需要随包分发额外文件的应用应在自己的 `scripts/pack-app.sh` 中
> 扩展白名单并用 `make pack` 打包；`ffos-app validate` 仍可用于校验 manifest 与目录。

### 4.3 dev 本地开发代理

`ffos-app dev <app-dir>` 在本机模拟 ffos 统一网关，**仅用于本地调试**：
不做登录/CSRF 校验，不能用于生产。

```bash
ffos-app dev . --listen 127.0.0.1:18090 --user dev --role admin
# 输出：ffos-app dev: http://127.0.0.1:18090/apps/<id>/ (Ctrl-C 退出)
```

行为：

- **静态应用**：在 `/apps/<id>/*` 下托管 `ui/`；目录/无扩展名路径回退 `ui/index.html`（SPA）；
  拒绝含 `..`/NUL 的路径，拒绝符号链接逃出 `ui/`。
- **服务应用**：
  - 创建 `<app>/.ffos-dev/{data,config,run}`；
  - 注入 `FFOS_APP_ID`、`FFOS_APP_DATA_DIR`、`FFOS_APP_CONFIG_DIR`，
    以及 `FFOS_APP_SOCKET`（unix，默认 `.ffos-dev/run/app.sock`）或 `FFOS_APP_PORT`（tcp，自动选择空闲本地端口）；
  - 按 `manifest.service.command` 启动子进程，等待上游就绪（最多 5 秒）；
  - 请求路径 `/apps/<id>/rest` 重写为上游 `/rest`，保留 query；
  - 清洗客户端 `Cookie`、`X-Ffos-*`、`X-Forwarded-*`、`Forwarded`；
  - 注入 `X-Ffos-User-Id`（默认 `1`）、`X-Ffos-User`（默认 `dev`）、`X-Ffos-Role`（默认 `admin`）、
    `X-Ffos-App-Id=<id>`、`X-Forwarded-Prefix=/apps/<id>`；
  - 支持 HTTP 与 WebSocket Upgrade、流式响应；
  - 上游不可用返回 502 与 JSON 错误信封 `{"error":{"code":"GATEWAY_UPSTREAM","message":"upstream unavailable"}}`；
  - Ctrl-C/SIGTERM 时优雅关闭 HTTP 服务、停止子进程并清理 `.ffos-dev/run`（保留 data/config）。

## 4.4 应用授权 key 流程

启用授权校验的 ffos 安装应用要求包根带平台方签发的 `app-key.json`（Ed25519 离线签名，绑定 `manifest.id + manifest.name + manifest.permissions`）：

```bash
# 平台方（离线保管私钥）：首次初始化平台密钥对
ffos-app keygen --private /root/ffos-platform.key --public /root/ffos-platform.pub
# 将输出的 app_public_key = "..." 写入 ffos /etc/ffos/config.toml 并重启

# 平台方：一条命令填 id/name 直签授权 key（无需应用目录）
ffos-app sign --key /root/ffos-platform.key --id <manifest.id> --name "<manifest.name>" --permissions root --out /root/ffos-platform
# --permissions 逗号分隔的权限列表（空表示无特权权限）；与 manifest.permissions 必须一致
# --out 传目录生成 /root/ffos-platform/<manifest.id>/app-key.json（目录自动创建）
# 同时自动追加/更新 /root/ffos-platform/app-key-list.json 授权列表（--list 可覆盖）
# 不传 --out 默认 ./app-key.json；以 .json 结尾按具体文件路径；--manifest 模式仍兼容

# 开发者：拿到 app-key.json 放到应用工程根目录后校验与打包（app-key.json 随包进入 .opkg）
ffos-app validate <app-dir>
ffos-app pack <app-dir> <output.opkg>
```

- 模板 `app-template/` 与 `apps/ssh-terminal/` 不预置 key；拿到 `app-key.json` 放到工程根目录后 `make pack`/`scripts/pack-app.sh` 自动打入包根。
- 同一 `id/name/permissions` 的 `version` 升级复用原 key；修改 `id`、`name` 或 `permissions` 需重新申请。缺少/无效/不匹配返回 403 `APP_KEY_INVALID`；ffos 未配置公钥返回 403 `APP_KEY_UNCONFIGURED`。新签发的 key 为 `schemaVersion: 2`（权限纳入签名原文）；历史 `schemaVersion: 1` key 仅对无权限 manifest 有效，manifest 声明权限时会被拒绝。
- `app-key.json` 是公开签名文件；平台私钥必须离线保管，禁止提交仓库。授权只防未申请应用安装与权限篡改，不防同 `id/name/permissions` 包内容篡改。

## 5. 打包、安装与发布流程

```bash
# 1. 单元测试
make test

# 2. 构建服务二进制
make build

# 3. 取得平台方签发的 app-key.json 放到工程根后，校验与打包（任选其一）
ffos-app validate .
ffos-app pack . dist/com.example.myapp.opkg
make pack

# 4. 管理员在 ffos 桌面 → 应用中心 → 上传 .opkg 安装
```

安装后入口为 `/apps/<id>/`（或 manifest `entry.path`）；应用文件安装到
`<data_root>/apps/<id>/`，数据目录位于 `<data_root>/data/apps/<id>/`（默认 `data_root=/userdata/ff_os`）。
发布前可用 `tar -tzf dist/<id>.opkg` 检查包内容不含开发垃圾与占位脚本。

## 6. 契约版本与兼容性

- 当前契约支持 `schemaVersion: 1`（基础）与 `schemaVersion: 2`（允许 `permissions`，当前支持 `docker` 与 `root`）；`app-key.json` 绑定 `id + name + permissions`（签发新 key 为 `schemaVersion: 2`）；`ffos-app` 的 `validate`/`pack` 与服务端使用同一校验规则。
- 新增字段或命令需先升级 schema 版本并同步 CLI、服务端与 `manifest.schema.json`。
- 服务应用只监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`，不得绑定公网地址。
- 服务应用应把 `FFOS_APP_SOCKET` 的 Unix socket 权限收紧为 `0600`（仅属主可连接）；应用只信任网关注入的 `X-Ffos-*` 身份头，避免本机其他用户绕过网关伪造管理员身份。
- iframe 应用的桌面 sandbox 不含 `allow-modals`，原生 `alert/confirm/prompt` 被禁用（`confirm` 恒返回 `false`）；确认类交互请使用应用内自定义弹窗。
- 独立工程只依赖公开契约与自身依赖；不要复制或 import `ffos/internal/*`。
- TASK-002 SSH 终端应用是按本方式实现的第一个独立工程示例：`apps/ssh-terminal/` 自带
  `go.mod`、`Makefile`、`scripts/pack-app.sh` 与 `manifest.json`。

## 7. 常见错误

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `init` 报目录非空 | 目标目录已有文件 | 换新目录或清空后重试 |
| `validate` 报 `service.command[0]` 不存在/不可执行 | 未构建或权限位丢失 | 执行 `make build`，确认 `bin/server` 为可执行文件 |
| `validate` 报 `ui/index.html` 缺失 | 静态应用缺少入口页 | 增加 `ui/index.html` |
| `pack` 报未构建占位脚本 | `bin/server` 仍是 init 生成的占位脚本 | 先 `make build` 再打包 |
| 安装返回 403 `APP_KEY_INVALID` | 缺少 `app-key.json`，或格式/绑定/签名/权限不一致 | 向平台方申请签发（含所需 `--permissions`），放到工程根后重新打包 |
| 安装返回 403 `APP_KEY_UNCONFIGURED` | ffos 未配置 `app_public_key` | 平台方用 `ffos-app keygen` 生成并配置公钥后重启 |
| `validate` 报 `app-key.json` 绑定不一致 | `appId/appName` 与 manifest 不匹配或 key 文件损坏 | 确认 manifest 未被改名后重新申请签发 |
| `dev` 报 `service did not become ready` | 服务未监听注入的 socket/端口或启动崩溃 | 查看子进程日志，检查是否正确读取 `FFOS_APP_SOCKET`/`FFOS_APP_PORT` |
| `dev` 请求返回 502 `GATEWAY_UPSTREAM` | 上游未启动、已退出或崩溃 | 查看终端日志并重新 `make build` |
| 页面资源/接口 404 | 前端使用绝对根路径 | 改为相对路径（`./app.js`、`api/hello`） |
