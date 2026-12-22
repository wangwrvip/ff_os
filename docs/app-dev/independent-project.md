# 独立应用工程与 osdir-app CLI

更新日期：2026-12-22

本文说明如何在 osdir 源码仓库之外独立开发、测试、调试、打包和发布 osdir 应用。
运行时契约（`manifest.json`、`.opkg`、环境变量、统一网关、Host Bridge）见
[开发指南](guide.md) 与 [manifest schema](manifest.schema.json)，本页只讲独立工程与开发工具。

## 1. 两种获取工程的方式

### 1.1 复制模板

仓库根目录的 [`app-template/`](../../app-template/README.md) 是一个仅依赖 Go 标准库的独立服务应用模板，
可直接复制到任意目录：

```bash
cp -r app-template ~/my-osdir-app
cd ~/my-osdir-app
```

按需修改：

- `manifest.json` 的 `id`（小写字母数字点连字符，首尾字母数字）、`name`、`version`；
- `go.mod` 的 module 路径；
- `Makefile` 的 `APP_ID`。

### 1.2 使用 osdir-app 初始化

`osdir-app init` 生成同样结构的新工程（目标目录必须不存在或为空，拒绝覆盖非空目录）：

```bash
# 服务应用（默认 kind=service，生成独立 go.mod 与 server/main.go）
osdir-app init ~/my-osdir-app --id com.example.myapp --name "My App"

# 静态应用（无 service、无 Go 代码，仅 manifest/icon/ui 与打包脚本）
osdir-app init ~/my-static-app --id com.example.static --name "Static App" --kind static

# 服务应用指定默认 TCP 端口（不传则 manifest 使用 unix 上游）
osdir-app init ~/my-tcp-app --id com.example.tcp --name "TCP App" --port 18091
```

生成的工程不引用 `osdir/internal/*`，可单独复制、版本管理、构建和发布。

## 2. 工程结构

```text
my-osdir-app/
├─ go.mod                  # 独立 module，仅 Go 标准库
├─ manifest.json           # schemaVersion 1，entry iframe，service frontend unix/tcp
├─ icon.svg                # 应用图标
├─ ui/
│  ├─ index.html           # 使用相对路径资源，演示 Host Bridge
│  └─ app.js
├─ server/
│  ├─ main.go              # 监听 OSDIR_APP_SOCKET / OSDIR_APP_PORT，提供 / 与 /api/hello
│  └─ main_test.go
├─ bin/server              # 初始占位脚本；make build 后覆盖为真实二进制
├─ Makefile                # build / test / pack / clean
├─ scripts/pack-app.sh     # 独立打包脚本（不依赖 osdir 仓库）
├─ .gitignore
└─ README.md
```

- 服务程序的工作目录是应用安装目录，读取前端等文件请使用相对路径（如 `./ui/index.html`）。
- 前端位于 `/apps/<id>/` 子路径下，页面资源与 API 请求必须使用相对路径。
- 初始 `bin/server` 是为了让工程在未构建前也能通过目录校验的占位脚本；
  `osdir-app pack` 与模板打包脚本都会检测占位标记并在未执行 `make build` 时拒绝打包。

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

## 4. osdir-app CLI

构建 CLI（仓库内）：

```bash
make osdir-app        # 产物 build/osdir-app（静态单二进制，可脱离源码树分发）
build/osdir-app version
```

子命令：

```text
osdir-app version
osdir-app init <dir> --id <app-id> --name <display-name> [--kind service|static] [--port 18090]
osdir-app validate <app-dir>
osdir-app pack <app-dir> <output.opkg>
osdir-app dev <app-dir> [--listen 127.0.0.1:18090] [--user dev] [--role admin] [--no-browser]
```

### 4.1 validate 校验规则

`osdir-app validate <app-dir>` 与服务端使用同一套 manifest 规则（`apps.ParseManifest`/`ValidateManifest`）：

- `manifest.json` 存在且无未知字段，`schemaVersion` 必须为 1，`id`/`name`/`version`/`icon`/`entry`/`trust` 合法；
- `icon` 为包内相对路径且对应常规文件，解析符号链接后不得逃出应用目录；
- 静态应用（无 `service`）必须存在 `ui/index.html`；
- 服务应用 `service.command[0]` 必须是包内存在且具有执行权限的常规文件；
- `service.command` 不得是绝对路径或包含 `..`。

合法退出码 0；非法退出码 1，并在 stderr 输出可读错误。

### 4.2 pack 打包规则

`osdir-app pack <app-dir> <output.opkg>` 先校验目录，再生成 tar.gz 格式的 `.opkg`：

- `manifest.json` 位于包根，成员路径相对包根；
- 排除 `.git/`、`node_modules/`、`dist/`、`.osdir-dev/` 与 `*.opkg`；
- 跳过输出文件自身，输出路径可位于应用目录内；
- 拒绝符号链接等非常规文件（与服务端安全解压规则一致）；
- 服务二进制仍是占位脚本时失败并提示 `make build`；
- 先写临时文件再原子重命名；失败退出码 1。

生成的包与 `scripts/pack-app.sh` 兼容，可被 osdir `apps.ExtractPackage` 解压校验。

### 4.3 dev 本地开发代理

`osdir-app dev <app-dir>` 在本机模拟 osdir 统一网关，**仅用于本地调试**：
不做登录/CSRF 校验，不能用于生产。

```bash
osdir-app dev . --listen 127.0.0.1:18090 --user dev --role admin
# 输出：osdir-app dev: http://127.0.0.1:18090/apps/<id>/ (Ctrl-C 退出)
```

行为：

- **静态应用**：在 `/apps/<id>/*` 下托管 `ui/`；目录/无扩展名路径回退 `ui/index.html`（SPA）；
  拒绝含 `..`/NUL 的路径，拒绝符号链接逃出 `ui/`。
- **服务应用**：
  - 创建 `<app>/.osdir-dev/{data,config,run}`；
  - 注入 `OSDIR_APP_ID`、`OSDIR_APP_DATA_DIR`、`OSDIR_APP_CONFIG_DIR`，
    以及 `OSDIR_APP_SOCKET`（unix，默认 `.osdir-dev/run/app.sock`）或 `OSDIR_APP_PORT`（tcp，自动选择空闲本地端口）；
  - 按 `manifest.service.command` 启动子进程，等待上游就绪（最多 5 秒）；
  - 请求路径 `/apps/<id>/rest` 重写为上游 `/rest`，保留 query；
  - 清洗客户端 `Cookie`、`X-Osdir-*`、`X-Forwarded-*`、`Forwarded`；
  - 注入 `X-Osdir-User-Id`（默认 `1`）、`X-Osdir-User`（默认 `dev`）、`X-Osdir-Role`（默认 `admin`）、
    `X-Osdir-App-Id=<id>`、`X-Forwarded-Prefix=/apps/<id>`；
  - 支持 HTTP 与 WebSocket Upgrade、流式响应；
  - 上游不可用返回 502 与 JSON 错误信封 `{"error":{"code":"GATEWAY_UPSTREAM","message":"upstream unavailable"}}`；
  - Ctrl-C/SIGTERM 时优雅关闭 HTTP 服务、停止子进程并清理 `.osdir-dev/run`（保留 data/config）。

## 5. 打包、安装与发布流程

```bash
# 1. 单元测试
make test

# 2. 构建服务二进制
make build

# 3. 校验与打包（任选其一）
osdir-app validate .
osdir-app pack . dist/com.example.myapp.opkg
make pack

# 4. 管理员在 osdir 桌面 → 应用中心 → 上传 .opkg 安装
```

安装后入口为 `/apps/<id>/`（或 manifest `entry.path`）；应用文件安装到
`<data_root>/apps/<id>/`，数据目录位于 `<data_root>/data/apps/<id>/`（默认 `data_root=/userdata/ff_os`）。
发布前可用 `tar -tzf dist/<id>.opkg` 检查包内容不含开发垃圾与占位脚本。

## 6. 契约版本与兼容性

- 当前契约固定为 `schemaVersion: 1`；`osdir-app` 的 `validate`/`pack` 不改变服务端运行时契约。
- 不修改 `manifest.schema.json` 字段；如未来新增字段或命令，需先升级 schema 版本并同步 CLI 与服务端。
- 服务应用只监听 `OSDIR_APP_SOCKET` 或 `127.0.0.1:$OSDIR_APP_PORT`，不得绑定公网地址。
- 独立工程只依赖公开契约与自身依赖；不要复制或 import `osdir/internal/*`。
- TASK-002 SSH 终端应用是按本方式实现的第一个独立工程示例：`apps/ssh-terminal/` 自带
  `go.mod`、`Makefile`、`scripts/pack-app.sh` 与 `manifest.json`。

## 7. 常见错误

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `init` 报目录非空 | 目标目录已有文件 | 换新目录或清空后重试 |
| `validate` 报 `service.command[0]` 不存在/不可执行 | 未构建或权限位丢失 | 执行 `make build`，确认 `bin/server` 为可执行文件 |
| `validate` 报 `ui/index.html` 缺失 | 静态应用缺少入口页 | 增加 `ui/index.html` |
| `pack` 报未构建占位脚本 | `bin/server` 仍是 init 生成的占位脚本 | 先 `make build` 再打包 |
| `dev` 报 `service did not become ready` | 服务未监听注入的 socket/端口或启动崩溃 | 查看子进程日志，检查是否正确读取 `OSDIR_APP_SOCKET`/`OSDIR_APP_PORT` |
| `dev` 请求返回 502 `GATEWAY_UPSTREAM` | 上游未启动、已退出或崩溃 | 查看终端日志并重新 `make build` |
| 页面资源/接口 404 | 前端使用绝对根路径 | 改为相对路径（`./app.js`、`api/hello`） |
