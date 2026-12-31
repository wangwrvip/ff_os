# app-sdk 模块详细设计

更新日期：2026-12-25

## 模块概述

app-sdk 是 ffos 的独立应用开发配套模块，包含两部分：

1. **独立应用工程模板 `app-template/`**：可复制到 ffos 仓库外独立开发、构建、测试、打包的 Go 应用工程；
2. **`ffos-app` CLI**：单二进制开发工具，提供工程初始化、manifest/目录校验、`.opkg` 打包、本地开发代理（模拟 ffos 统一网关与身份头），以及平台方离线签发应用授权 key 的 `keygen`/`sign` 子命令。

本模块不改变 ffos 应用运行时契约（`docs/app-dev/guide.md` 的 `schemaVersion: 1`），应用运行时仍由 ffos 的 `internal/apps` 与 `internal/gateway` 管理；CLI 仅复用同一校验规则作为开发期工具。

需求见 `需求分析/REQ-003-app-sdk-template.md`。

## 职责与边界

- 负责：
  - 独立工程模板与示例（不 import ffos 内部包，只依赖公开契约）；
  - `ffos-app init/validate/pack/dev/version` 子命令与 `keygen/sign` 平台签发子命令；
  - 本地开发网关代理：`/apps/<id>/*` 前缀、静态托管/服务上游启动与代理、WebSocket、模拟身份头；
  - 开发文档与模板 README。
- 不负责：
  - ffos 应用安装/卸载、systemd 单元、服务端应用授权验签与生产网关（由 ffos `app-auth`/`apps.Manager` 负责，CLI 仅签发 `app-key.json`）；
  - 应用市场、签名、在线分发；
  - 修改 `manifest.schema.json` 或运行时环境变量约定；
  - 不可信第三方应用隔离。

## 接口定义

### CLI 子命令（`ffos-app`，已实现）

```text
ffos-app version
ffos-app init <dir> --id <app-id> --name <display-name> [--kind service|static] [--port 18090]
ffos-app validate <app-dir>
ffos-app pack <app-dir> <output.opkg>
ffos-app dev <app-dir> [--listen 127.0.0.1:18090] [--user dev] [--role admin] [--no-browser]
ffos-app keygen --private <platform.key> --public <platform.pub>
ffos-app sign --key <platform.key> --id <app-id> --name <display-name> [--permissions root,docker] [--out app-key.json] [--list app-key-list.json]
ffos-app sign --key <platform.key> --manifest <manifest.json> [--out app-key.json] [--list app-key-list.json]
```

- `init`：创建目录骨架；`--kind service`（默认）生成 manifest（含 `service.command: ["bin/server"]`、`upstream.kind: "unix"`）、`server/main.go`、`ui/`、`icon.svg`、`Makefile`、`scripts/pack-app.sh`、`go.mod`、`README.md`；`--kind static` 生成无 `service` 的静态 manifest 与 `ui/`。目标目录非空时拒绝（非 0 退出）。
- `validate`：解析 `<app-dir>/manifest.json`（复用与 `apps.ParseManifest` 相同规则）、检查 `icon` 相对路径存在、静态应用 `ui/index.html` 存在、服务应用 `service.command[0]` 存在且可执行、包内路径安全；若根目录存在 `app-key.json`，校验其格式/签名长度及 `appId/appName/permissions` 与 manifest 绑定（不验签），缺失不报错；合法退出 0，非法退出 1 并输出可读错误。
- `pack`：先执行 `validate`，再生成 tar.gz（manifest 在包根，成员路径相对包根）；只打包运行时白名单：`manifest.json`、`manifest.icon` 指向的图标、可选 `app-key.json`、`ui/`（存在时）、服务应用 `manifest.service.command[0]`；源码、文档、工具、测试、构建脚本与本地文件不入包；白名单内跳过 `.git/`、`node_modules/`、`dist/`、`.ffos-dev/`、`*.opkg`、测试脚本与 `.DS_Store`；跳过输出文件与临时包自身，允许输出路径位于应用目录内；成功退出 0，失败非 0。
- `keygen`：生成平台 Ed25519 密钥对，私钥写 PKCS#8 PEM（0600，拒绝覆盖），公钥写 Base64 文本（0644），stdout 打印 `app_public_key = "..."`；不输出私钥内容。
- `sign`：`--manifest` 与 `--id/--name` 二选一；`--id/--name` 直签不需要应用目录/manifest（`apps.SignAppKeyByIDName` 校验 id 格式、name 非空与权限白名单；`--permissions` 逗号分隔，空表示无特权权限），`--manifest` 复用 `apps.ParseManifest` 从 manifest 读取 `permissions` 兼容旧流程（不能与 `--permissions` 同时指定）。`--out` 传目录时输出 `<out>/<appId>/app-key.json` 并自动递归创建目录（如 `--out /root/ffos-platform`），以 `.json` 结尾时按具体文件路径兼容，省略时默认当前目录 `app-key.json`；`--list` 默认平台私钥同目录 `app-key-list.json`（父目录自动创建）；生成 `schemaVersion: 2` 的 `app-key.json`（0644，末尾换行，原子写入，含 `permissions`）同时追加/更新公开授权列表（同一 `appId+appName` 原地更新，不同应用追加；列表含 `appId/appName/permissions/alg/keyFile/authorizedAt/signature`）。成功输出 key 路径、appId/appName 摘要与列表路径，不输出签名/私钥全文；列表损坏/超限/版本不兼容或参数非法时报错且不生成 key。
- `dev`：本地开发代理（见下节）；启动后打印访问 URL `http://<listen>/apps/<id>/`，Ctrl-C 退出并清理子进程与临时目录。
- `version`：打印 `ffos-app <version>`。

### 本地开发代理 `dev`（已实现）

- 静态应用（无 `service`）：在 `/apps/<id>/*` 下托管 `ui/`，支持 index 与无扩展名 SPA 回退，校验符号链接不逃出 `ui/`；拒绝 `..`/NUL 路径。
- 服务应用：为子进程准备临时/本地目录并注入 `FFOS_APP_ID`、`FFOS_APP_DATA_DIR`（默认 `<app>/.ffos-dev/data`）、`FFOS_APP_CONFIG_DIR`（默认 `<app>/.ffos-dev/config`）、`FFOS_APP_SOCKET`（默认 `<app>/.ffos-dev/run/app.sock`）或 `FFOS_APP_PORT`；按 `manifest.service.command` 启动子进程，等待上游就绪后反向代理 `/apps/<id>/*` 到上游。
- 代理规则与 ffos 网关保持一致：
  - 重写路径：`/apps/<id>/rest` → 上游 `/rest`，保留 query；
  - 清洗入站 `Cookie`、`X-Ffos-*`、`X-Forwarded-*`、`Forwarded`；
  - 注入 `X-Ffos-User-Id`（默认 1）、`X-Ffos-User`（默认 `dev`）、`X-Ffos-Role`（默认 `admin`）、`X-Ffos-App-Id=<id>`、`X-Forwarded-Prefix=/apps/<id>`；
  - 支持 HTTP 与 WebSocket Upgrade、流式响应；上游失败返回 502 JSON 错误信封。
- 开发模式说明：`dev` 不做 ffos 登录/CSRF 校验，仅用于本机开发调试，不能用于生产。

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
│  ├─ main.go                # 监听 FFOS_APP_SOCKET/FFOS_APP_PORT，提供 / 与 /api/hello
│  └─ main_test.go
├─ Makefile                  # build / test / pack
├─ scripts/pack-app.sh       # 模板自带的独立打包脚本（不依赖 ffos 仓库）
└─ README.md                 # 开发、调试、打包、安装说明
```

- 模板不引用 `ffos/internal/*`；`go.mod` 仅依赖标准库（需要时由应用作者自行添加第三方库）。
- 服务程序读取 `ui/index.html` 或内嵌资源时以安装目录为工作目录（与 ffos `WorkingDirectory=` 约定一致）。

### 文档（已实现）

- `docs/app-dev/guide.md` 增加“独立工程与 ffos-app CLI”章节，或在 `docs/app-dev/independent-project.md` 单独成篇（并在 guide 中链接）。
- 模板 README 可独立阅读：如何复制/初始化、构建、`ffos-app dev`、`ffos-app pack`、上传应用中心安装、常见错误。

## 数据结构

- `InitOptions`（已实现，替代设计期名称 TemplateOptions）：`Dir`、`ID`、`Name`、`Kind`（`service|static`）、`DefaultPort`；用于 `init` 生成文件。
- `ValidateResult`（已实现）：`Errors []string`、`Warnings []string`、`Manifest apps.Manifest`；用于 `validate` 输出。
- `DevOptions`（已实现）：`AppDir`、`Listen`、`UserID`、`Username`、`Role`、`Output`、`DevDir`、`NoBrowser`；`dev` 代理与子进程管理使用。
- `Pack(appDir, output string) error`（已实现；设计期 PackOptions 收敛为两参数并固定排除规则）。

### 实现文件

- `internal/appdev/validate.go`：`ValidateDir`、`ValidateResult`；
- `internal/appdev/pack.go`：`Pack`、运行时白名单（`runtimePackEntries`）与排除规则、占位脚本检测；
- `internal/appdev/init.go`：`InitProject`、`InitOptions` 与模板内容；
- `internal/appdev/dev.go`：`NewDev`、`Dev`、`RunDev`、静态托管与服务反向代理；
- `cmd/ffos-app/main.go`：CLI 子命令与参数解析；
- `app-template/`：独立应用模板工程（含 README、Makefile、scripts/pack-app.sh）；
- 文档：`docs/app-dev/independent-project.md` 与 `docs/app-dev/guide.md` 5.3 节。

## 流程

1. 开发者在任意目录执行 `ffos-app init myapp --id com.example.myapp --kind service`（或复制 `app-template/`），得到独立工程。
2. 本地开发：`cd myapp && go test ./...`；`ffos-app dev .` 启动本地代理并打开 `http://127.0.0.1:18090/apps/com.example.myapp/`；浏览器通过子路径加载 UI，服务上游收到模拟身份头；WebSocket/接口调试完成后退出。
3. 构建与打包：`make build` 生成 `bin/server`；`ffos-app pack . dist/myapp.opkg`（或 `make pack`）校验 manifest 并生成 `.opkg`。
4. 发布/安装：管理员在 ffos 应用中心上传 `.opkg` 安装；ffos 按既有流程校验、解压、创建专用用户/systemd 单元并启动；访问 `/apps/<id>/`。
5. 校验一致性：`ffos-app validate` 与 ffos 服务端 `apps.ParseManifest`/`ValidateManifest` 共享同一规则集合，CLI 测试锁定两者一致。

## 依赖

- 后端：Go 标准库；`ffos-app` 复用 `internal/apps` 的 manifest 校验/安全解压逻辑（同仓库构建）或抽出共享校验包；不引入新的第三方依赖（WebSocket 代理可复用 `github.com/gorilla/websocket` 或 `httputil.ReverseProxy`）。
- 模板：仅 Go 标准库；`scripts/pack-app.sh` 为独立 bash 脚本（与 ffos `scripts/pack-app.sh` 行为一致）。
- 运行环境：CLI 为静态二进制（amd64/arm64）；`dev` 在开发机运行，不要求 root/systemd。

## 测试要点

- CLI 单元测试（已实现）：
  - `init` static/service 生成文件齐全、拒绝非空目录、manifest 通过校验；
  - `validate` 与 `apps.ParseManifest` 规则一致性（合法/非法字段、缺文件、路径穿越、服务二进制不可执行）；
  - `pack` 运行时白名单包内容（源码/文档/工具/构建脚本不入包）、manifest 在根、白名单内排除 `.git`/`node_modules`、输出路径处理；
  - `dev` 静态托管子路径/SPA/符号链接逃逸；服务代理路径重写、头清洗/注入、WebSocket、上游失败 502、子进程退出清理。
- 独立工程测试：复制/生成模板到临时目录，执行 `go test ./...`、`make build`、`ffos-app pack` 成功；检查无 `ffos/internal` import（已由 `TestAppTemplateStandaloneBuild` 覆盖）。
- 实现补充：初始化生成的可执行 `bin/server` 是带 `ffos-app-unbuilt-placeholder` 标记的占位脚本（保证 `init` 后 `validate` 立即通过）；`make build` 覆盖为真实二进制；`pack` 与模板打包脚本检测到占位标记时拒绝打包并提示先构建。
- 授权 key（TASK-004）：`TestCLIKeygenSignValidatePack` 覆盖 keygen/sign/validate/pack 与重复写入拒绝；`TestCLISignByIDNameAndList`/`TestCLISignDefaultPaths`/`TestCLISignOutDirectoryAutoCreate` 覆盖 `--id/--name` 直签、授权列表追加/同应用更新/默认路径、`--out` 目录输出与自动建目录及错误路径；`TestValidateDirAppKey`、`TestPackIncludesAppKey` 覆盖 key 校验与打包；`tests/pack_app_test.sh` 用临时密钥直签 `app-template`/`apps/ssh-terminal`、验包并检查授权列表。
- 回归测试：现有 `make test`、`make build`、集成冒烟保持通过。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-22 | v0.1 | 新建 app-sdk 模块详细设计：独立应用模板、ffos-app CLI 子命令、本地开发代理与校验一致性设计 |
| 2026-12-22 | v0.2 | 实现 app-template、internal/appdev、cmd/ffos-app 与 Makefile 目标；补充占位脚本、实现文件与测试结果 |
| 2026-12-22 | v0.3 | TASK-004：CLI 新增 `keygen`/`sign`，`validate` 校验已有 `app-key.json` 格式与绑定，`pack` 原样包含；模板/SSH 文档与临时签发打包测试同步 |
| 2026-12-22 | v0.4 | `sign` 简化：支持 `--id/--name` 直签（无需应用目录/manifest），默认输出 `app-key.json` 并自动追加/更新授权列表 `app-key-list.json`；保留 `--manifest` 兼容模式 |
| 2026-12-22 | v0.5 | `--out` 支持输出目录：`--out <dir>` 输出 `<dir>/<appId>/app-key.json` 并自动递归建目录；`.json` 文件路径兼容；`--list` 父目录自动创建 |
| 2026-12-25 | v0.6 | pack 收紧为运行时白名单：`ffos-app pack`、`scripts/pack-app.sh`、模板/SSH 打包脚本只打包 `manifest.json`、manifest.icon 指向的图标、可选 `app-key.json`、`ui/` 与服务应用 `manifest.service.command[0]`，源码/文档/工具/构建脚本不入包 |
| 2026-12-26 | v0.7 | TASK-009：`validate` 补 `permissions` 与 manifest 一致校验（`apps.CheckAppKeyPermissions`）；`sign` 生成 `schemaVersion: 2` key（签名原文含 `permissions`）；测试要点去掉「待实现」字样并补充 `TestCLISignWithPermissions` |
