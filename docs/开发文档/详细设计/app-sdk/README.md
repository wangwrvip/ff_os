# app-sdk 模块详细设计

更新日期：2026-12-22

## 模块概述

app-sdk 是 osdir 的独立应用开发配套模块，包含两部分：

1. **独立应用工程模板 `app-template/`**：可复制到 osdir 仓库外独立开发、构建、测试、打包的 Go 应用工程；
2. **`osdir-app` CLI**：单二进制开发工具，提供工程初始化、manifest/目录校验、`.opkg` 打包、本地开发代理（模拟 osdir 统一网关与身份头）。

本模块不改变 osdir 应用运行时契约（`docs/app-dev/guide.md` 的 `schemaVersion: 1`），应用运行时仍由 osdir 的 `internal/apps` 与 `internal/gateway` 管理；CLI 仅复用同一校验规则作为开发期工具。

需求见 `需求分析/REQ-003-app-sdk-template.md`。

## 职责与边界

- 负责：
  - 独立工程模板与示例（不 import osdir 内部包，只依赖公开契约）；
  - `osdir-app init/validate/pack/dev/version` 子命令；
  - 本地开发网关代理：`/apps/<id>/*` 前缀、静态托管/服务上游启动与代理、WebSocket、模拟身份头；
  - 开发文档与模板 README。
- 不负责：
  - osdir 应用安装/卸载、systemd 单元、应用授权、生产网关（由 osdir 负责）；
  - 应用市场、签名、在线分发；
  - 修改 `manifest.schema.json` 或运行时环境变量约定；
  - 不可信第三方应用隔离。

## 接口定义

### CLI 子命令（`osdir-app`，已实现）

```text
osdir-app version
osdir-app init <dir> --id <app-id> --name <display-name> [--kind service|static] [--port 18090]
osdir-app validate <app-dir>
osdir-app pack <app-dir> <output.opkg>
osdir-app dev <app-dir> [--listen 127.0.0.1:18090] [--user dev] [--role admin] [--no-browser]
```

- `init`：创建目录骨架；`--kind service`（默认）生成 manifest（含 `service.command: ["bin/server"]`、`upstream.kind: "unix"`）、`server/main.go`、`ui/`、`icon.svg`、`Makefile`、`scripts/pack-app.sh`、`go.mod`、`README.md`；`--kind static` 生成无 `service` 的静态 manifest 与 `ui/`。目标目录非空时拒绝（非 0 退出）。
- `validate`：解析 `<app-dir>/manifest.json`（复用与 `apps.ParseManifest` 相同规则）、检查 `icon` 相对路径存在、静态应用 `ui/index.html` 存在、服务应用 `service.command[0]` 存在且可执行、包内路径安全；合法退出 0，非法退出 1 并输出可读错误。
- `pack`：先执行 `validate`，再生成 tar.gz（manifest 在包根，成员路径相对包根，排除 `.git/`、`node_modules/`、`dist/`、`.osdir-dev/`、`*.opkg`）；输出路径不能位于包内被递归打包（或排除输出文件）；成功退出 0，失败非 0。
- `dev`：本地开发代理（见下节）；启动后打印访问 URL `http://<listen>/apps/<id>/`，Ctrl-C 退出并清理子进程与临时目录。
- `version`：打印 `osdir-app <version>`。

### 本地开发代理 `dev`（已实现）

- 静态应用（无 `service`）：在 `/apps/<id>/*` 下托管 `ui/`，支持 index 与无扩展名 SPA 回退，校验符号链接不逃出 `ui/`；拒绝 `..`/NUL 路径。
- 服务应用：为子进程准备临时/本地目录并注入 `OSDIR_APP_ID`、`OSDIR_APP_DATA_DIR`（默认 `<app>/.osdir-dev/data`）、`OSDIR_APP_CONFIG_DIR`（默认 `<app>/.osdir-dev/config`）、`OSDIR_APP_SOCKET`（默认 `<app>/.osdir-dev/run/app.sock`）或 `OSDIR_APP_PORT`；按 `manifest.service.command` 启动子进程，等待上游就绪后反向代理 `/apps/<id>/*` 到上游。
- 代理规则与 osdir 网关保持一致：
  - 重写路径：`/apps/<id>/rest` → 上游 `/rest`，保留 query；
  - 清洗入站 `Cookie`、`X-Osdir-*`、`X-Forwarded-*`、`Forwarded`；
  - 注入 `X-Osdir-User-Id`（默认 1）、`X-Osdir-User`（默认 `dev`）、`X-Osdir-Role`（默认 `admin`）、`X-Osdir-App-Id=<id>`、`X-Forwarded-Prefix=/apps/<id>`；
  - 支持 HTTP 与 WebSocket Upgrade、流式响应；上游失败返回 502 JSON 错误信封。
- 开发模式说明：`dev` 不做 osdir 登录/CSRF 校验，仅用于本机开发调试，不能用于生产。

### 独立应用工程模板（已实现）

```text
app-template/
├─ go.mod                    # 独立 module，例如 example.com/myapp
├─ manifest.json             # schemaVersion 1，entry iframe，service unix
├─ icon.svg
├─ ui/
│  ├─ index.html             # 独立可加载，使用相对路径；演示 Host Bridge
│  └─ app.js
├─ server/
│  ├─ main.go                # 监听 OSDIR_APP_SOCKET/OSDIR_APP_PORT，提供 / 与 /api/hello
│  └─ main_test.go
├─ Makefile                  # build / test / pack
├─ scripts/pack-app.sh       # 模板自带的独立打包脚本（不依赖 osdir 仓库）
└─ README.md                 # 开发、调试、打包、安装说明
```

- 模板不引用 `osdir/internal/*`；`go.mod` 仅依赖标准库（需要时由应用作者自行添加第三方库）。
- 服务程序读取 `ui/index.html` 或内嵌资源时以安装目录为工作目录（与 osdir `WorkingDirectory=` 约定一致）。

### 文档（已实现）

- `docs/app-dev/guide.md` 增加“独立工程与 osdir-app CLI”章节，或在 `docs/app-dev/independent-project.md` 单独成篇（并在 guide 中链接）。
- 模板 README 可独立阅读：如何复制/初始化、构建、`osdir-app dev`、`osdir-app pack`、上传应用中心安装、常见错误。

## 数据结构

- `InitOptions`（已实现，替代设计期名称 TemplateOptions）：`Dir`、`ID`、`Name`、`Kind`（`service|static`）、`DefaultPort`；用于 `init` 生成文件。
- `ValidateResult`（已实现）：`Errors []string`、`Warnings []string`、`Manifest apps.Manifest`；用于 `validate` 输出。
- `DevOptions`（已实现）：`AppDir`、`Listen`、`UserID`、`Username`、`Role`、`Output`、`DevDir`、`NoBrowser`；`dev` 代理与子进程管理使用。
- `Pack(appDir, output string) error`（已实现；设计期 PackOptions 收敛为两参数并固定排除规则）。

### 实现文件

- `internal/appdev/validate.go`：`ValidateDir`、`ValidateResult`；
- `internal/appdev/pack.go`：`Pack`、排除规则与占位脚本检测；
- `internal/appdev/init.go`：`InitProject`、`InitOptions` 与模板内容；
- `internal/appdev/dev.go`：`NewDev`、`Dev`、`RunDev`、静态托管与服务反向代理；
- `cmd/osdir-app/main.go`：CLI 子命令与参数解析；
- `app-template/`：独立应用模板工程（含 README、Makefile、scripts/pack-app.sh）；
- 文档：`docs/app-dev/independent-project.md` 与 `docs/app-dev/guide.md` 5.3 节。

## 流程

1. 开发者在任意目录执行 `osdir-app init myapp --id com.example.myapp --kind service`（或复制 `app-template/`），得到独立工程。
2. 本地开发：`cd myapp && go test ./...`；`osdir-app dev .` 启动本地代理并打开 `http://127.0.0.1:18090/apps/com.example.myapp/`；浏览器通过子路径加载 UI，服务上游收到模拟身份头；WebSocket/接口调试完成后退出。
3. 构建与打包：`make build` 生成 `bin/server`；`osdir-app pack . dist/myapp.opkg`（或 `make pack`）校验 manifest 并生成 `.opkg`。
4. 发布/安装：管理员在 osdir 应用中心上传 `.opkg` 安装；osdir 按既有流程校验、解压、创建专用用户/systemd 单元并启动；访问 `/apps/<id>/`。
5. 校验一致性：`osdir-app validate` 与 osdir 服务端 `apps.ParseManifest`/`ValidateManifest` 共享同一规则集合，CLI 测试锁定两者一致。

## 依赖

- 后端：Go 标准库；`osdir-app` 复用 `internal/apps` 的 manifest 校验/安全解压逻辑（同仓库构建）或抽出共享校验包；不引入新的第三方依赖（WebSocket 代理可复用 `github.com/gorilla/websocket` 或 `httputil.ReverseProxy`）。
- 模板：仅 Go 标准库；`scripts/pack-app.sh` 为独立 bash 脚本（与 osdir `scripts/pack-app.sh` 行为一致）。
- 运行环境：CLI 为静态二进制（amd64/arm64）；`dev` 在开发机运行，不要求 root/systemd。

## 测试要点

- CLI 单元测试（待实现）：
  - `init` static/service 生成文件齐全、拒绝非空目录、manifest 通过校验；
  - `validate` 与 `apps.ParseManifest` 规则一致性（合法/非法字段、缺文件、路径穿越、服务二进制不可执行）；
  - `pack` 包内容、manifest 在根、排除 `.git`/`node_modules`、输出路径处理；
  - `dev` 静态托管子路径/SPA/符号链接逃逸；服务代理路径重写、头清洗/注入、WebSocket、上游失败 502、子进程退出清理。
- 独立工程测试：复制/生成模板到临时目录，执行 `go test ./...`、`make build`、`osdir-app pack` 成功；检查无 `osdir/internal` import（已由 `TestAppTemplateStandaloneBuild` 覆盖）。
- 实现补充：初始化生成的可执行 `bin/server` 是带 `osdir-app-unbuilt-placeholder` 标记的占位脚本（保证 `init` 后 `validate` 立即通过）；`make build` 覆盖为真实二进制；`pack` 与模板打包脚本检测到占位标记时拒绝打包并提示先构建。
- 回归测试：现有 `make test`、`make build`、集成冒烟保持通过。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-22 | v0.1 | 新建 app-sdk 模块详细设计：独立应用模板、osdir-app CLI 子命令、本地开发代理与校验一致性设计 |
| 2026-12-22 | v0.2 | 实现 app-template、internal/appdev、cmd/osdir-app 与 Makefile 目标；补充占位脚本、实现文件与测试结果 |
