# REQ-003：独立应用工程模板与 ffos-app 开发 CLI

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-003 |
| 状态 | 已完成 |
| 涉及模块 | 详细设计/app-sdk/README.md |
| 关联任务 | TASK-003 |

## 背景

ffos 第一版已经提供应用开发接口（`docs/app-dev/guide.md`、`docs/app-dev/manifest.schema.json`）和两个示例应用，但示例源码位于 ffos 仓库内并共享根 Go module，打包脚本也在 ffos 仓库中。后续其他团队或合作伙伴要在 ffos 仓库之外独立开发、测试、打包和发布应用，需要一个可复制/可初始化的独立工程模板、一个不依赖 ffos 源码树的开发 CLI，以及模拟统一网关的本地开发方式。

本需求不改变现有应用契约（`schemaVersion: 1`），只补齐独立应用开发工程化配套；TASK-002 的 SSH 终端应用将作为第一个按独立工程实现的示例。

## 目标

- 提供独立应用工程模板：放到 ffos 仓库外也能独立 `go.mod`/构建/测试/打包，不 import ffos 内部包，只依赖公开应用契约。
- 提供 `ffos-app` CLI（单二进制、可独立分发）：支持创建工程、离线校验 manifest/包结构、打包 `.opkg`、本地开发代理（模拟 ffos 网关与身份头、WebSocket 支持）。
- 提供本地开发方式：不安装到 ffos 也能在浏览器以 `/apps/<id>/` 子路径调试应用；支持模拟 `X-Ffos-*` / `X-Forwarded-Prefix` 头与 Host Bridge 上下文（开发模式）。
- 文档清楚说明独立工程目录结构、CLI 用法、本地调试、打包、上传安装、契约版本与兼容性约束。
- SSH 终端应用（TASK-002）按独立 Go 工程放在 `apps/ssh-terminal/`，自带 `go.mod`、`Makefile`、打包脚本，作为独立应用范例。

## 范围

- 包含：
  - `app-template/` 独立应用模板（service 类型示例：独立 `go.mod`、`manifest.json`、`icon.svg`、`ui/`、`server/`、`Makefile`、`scripts/pack-app.sh`、`README.md`）；
  - `cmd/ffos-app` + `internal/appdev` CLI：`init`（static/service 工程骨架）、`validate`（与 ffos 服务端一致的 manifest/目录校验）、`pack`（生成 `.opkg`）、`dev`（本地网关代理与上游启动）、`version`；
  - `make ffos-app` 构建目标与独立二进制 `build/ffos-app`；
  - 本地开发代理：静态应用直接托管 `ui/`；服务应用启动 `service.command` 并反向代理（含 WebSocket、头清洗/注入、子路径前缀、`X-Ffos-*` 模拟身份）；
  - 更新 `docs/app-dev/` 文档与示例说明，补充独立工程/CLI 用法；
  - 测试：CLI 单元测试（manifest 校验、pack 内容、init 模板、dev 代理头与 WebSocket）、与 ffos `apps.ParseManifest` 规则一致性测试、独立模板在临时目录构建/打包验证。
- 不包含：
  - 应用市场/在线发布平台、签名与证书体系；
  - 多语言模板（第一版模板以 Go 为例，但契约允许任意语言实现静态/服务应用）；
  - 修改 ffos 核心网关/应用管理器行为或 manifest schema 字段；
  - 不可信第三方应用隔离架构（仍为受信应用边界）。

## 对接接口（保持不变）

独立应用仍遵守 `docs/app-dev/guide.md` 的 `schemaVersion: 1` 契约：

1. 应用包 `.opkg`（tar.gz）：包根 `manifest.json` + `icon` + 可选 `ui/` + 服务应用 `bin/...`。
2. 服务应用环境变量：`FFOS_APP_ID`、`FFOS_APP_SOCKET`、`FFOS_APP_PORT`、`FFOS_APP_DATA_DIR`、`FFOS_APP_CONFIG_DIR`；只监听 Unix socket 或 `127.0.0.1`。
3. 统一网关：`/apps/<id>/*`，前缀重写、WebSocket Upgrade、清洗 `Cookie`/`X-Ffos-*`/`X-Forwarded-*`，注入 `X-Ffos-User-Id/User/Role/App-Id` 与 `X-Forwarded-Prefix`。
4. Host Bridge：`v: 1` 的 `ffos:context` / `ffos:window.setTitle` / `ffos:notify` / `ffos:resize` / `ffos:open`。

`ffos-app` CLI 是开发工具，不引入新的运行时接口；其 `validate`/`pack` 规则与 ffos 服务端 `internal/apps.ParseManifest` / `ValidateManifest` / `ExtractPackage` 保持一致。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | 复制 `app-template/` 到 ffos 仓库外，执行模板 `make build` 与 `make pack` 成功生成可安装 `.opkg`，不引用 ffos 源码 | 独立目录构建测试/命令验证 |
| AC-2 | `ffos-app init <dir> --kind static|service --id ...` 生成独立工程骨架，含 manifest/ui/构建与打包脚本 | CLI 单元测试 + 手工验证 |
| AC-3 | `ffos-app validate <app-dir>` 对合法/非法 manifest、缺失图标、静态缺 `ui/index.html`、服务缺可执行文件、路径穿越等返回正确退出码与错误信息 | CLI 单元测试（与服务端规则一致性） |
| AC-4 | `ffos-app pack <app-dir> <out.opkg>` 生成的包与 `scripts/pack-app.sh` 一致，manifest 在包根；只含运行时白名单（manifest/icon/ui/服务可执行/可选 app-key），源码、文档、工具、构建脚本与 `.git`/`node_modules` 等开发垃圾不入包 | CLI 单元测试 + `tar -tzf` 检查 |
| AC-5 | `ffos-app dev <app-dir>` 本地以 `/apps/<id>/` 前缀访问应用；服务应用自动启动上游并代理 HTTP/WebSocket，注入模拟 `X-Ffos-*` 与 `X-Forwarded-Prefix` 并清洗客户端伪造头 | CLI 集成测试（httptest/本地端口） |
| AC-6 | 开发文档说明独立工程结构、CLI 命令、本地调试、打包与安装；模板自带 README 可独立使用 | 文档检查 + 手工走查 |
| AC-7 | TASK-002 SSH 应用按独立 Go 工程实现（`apps/ssh-terminal/` 自带 `go.mod`/Makefile/打包脚本），可单独构建打包且不依赖 ffos 内部包 | TASK-002 验收时检查 + 构建命令 |
| AC-8 | `make test`、`make ffos-app` 与现有 ffos 测试全部通过，CLI 产物可独立运行 | 命令验证 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-22 | 新建需求卡：独立应用工程模板与 ffos-app 开发 CLI（full 档位） | 用户要求应用可独立工程化、方便后续他人开发；用户确认模板+CLI、SSH 应用作为独立工程示例、新建 TASK-003 |
| 2026-12-25 | AC-4 改为运行时白名单：打包只含 `manifest.json`、manifest.icon 指向的图标、可选 `app-key.json`、`ui/` 与服务应用 `manifest.service.command[0]`，源码/文档/工具/构建脚本不入包 | 用户要求打包限制为运行时必需内容 |
