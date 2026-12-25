# TASK-003 计划：独立应用工程模板与 ffos-app 开发 CLI

- 关联需求：`需求分析/REQ-003-app-sdk-template.md`
- 关联设计：`详细设计/app-sdk/README.md`
- 关联用例：`详细设计/测试设计/用例/app-sdk.md`
- 档位：full
- 状态：已完成

## 目标

让应用开发脱离 ffos 源码树独立进行：提供可复制/可初始化的独立 Go 应用工程模板 `app-template/` 与独立二进制 `ffos-app` CLI（init/validate/pack/dev/version），支持本地模拟 ffos 统一网关与身份头；TASK-002 SSH 应用作为第一个独立工程示例（`apps/ssh-terminal/` 自带 go.mod/Makefile/打包脚本）。

## 范围

包含：REQ-003 全部范围（独立模板、ffos-app CLI、本地开发代理、文档、测试；TASK-002 工程形态约定）。

不包含：应用市场/签名分发、多语言模板、ffos 核心运行时契约修改、不可信第三方应用隔离。

## 用户已确认决策

- 独立工程配套：**模板 + ffos-app CLI**（`init`/`validate`/`pack`/`dev`）。
- SSH 应用（TASK-002）：**作为第一个独立工程示例**，放在 `apps/ssh-terminal/`，自带独立 `go.mod`/Makefile/打包脚本，不依赖 ffos 内部包。
- 任务登记：**新建 TASK-003**，档位 **full**，与 TASK-002 分开追踪。

## 里程碑

1. **M1 校验与打包核心**：抽出/复用 manifest 与目录校验规则（`internal/apps` 与 CLI 一致）；实现 `validate`/`pack` 子命令与单元测试（TC-APPSDK-003/004）。
2. **M2 工程初始化与模板**：`init`（static/service）与 `app-template/`（独立 go.mod/Makefile/ui/server/scripts/pack-app.sh/README）；验证仓库外构建与打包（TC-APPSDK-001/002/007）。
3. **M3 本地开发代理**：`dev` 静态托管与服务上游启动/代理（前缀重写、头清洗/注入、WebSocket、502、退出清理）；测试 TC-APPSDK-005/006/009。
4. **M4 构建与文档**：`make ffos-app`、`version`；更新 `docs/app-dev/` 独立工程/CLI 文档与模板 README；文档自检（TC-APPSDK-008）。
5. **M5 与 TASK-002 衔接**：TASK-002 SSH 应用按独立工程结构实现并在其验收中执行 TC-APPSDK-010；更新 TASK-002 设计/计划引用。

## 实施顺序建议（待开工后细化）

1. 先写 CLI 校验/打包/代理的失败测试，再实现 `cmd/ffos-app` 与共享校验逻辑。
2. 独立模板与 `init` 可同时完成；用临时目录复制模板验证 `go test`/`make build`/`pack`。
3. 最后补文档与 `make ffos-app`，跑全量 `make test` 与文档检查。

## 验收

按 `需求分析/REQ-003-app-sdk-template.md` 的 AC-1～AC-8 与用例 `TC-APPSDK-001`～`TC-APPSDK-010` 执行；完成后更新需求/任务状态并运行 `doc-kit flow close` 收尾（需用户同意）。

## 实施结果（2026-12-22）

- **M1 完成**：`internal/appdev` 实现 `ValidateDir`（复用 `apps.ParseManifest`、检查 icon/ui/index/service 可执行与符号链接逃逸）与 `Pack`（tar.gz、manifest 在根、运行时白名单 `manifest.json`/`icon`/`ui/`/服务可执行/可选 `app-key.json`、白名单内排除 `.git`/`node_modules`/`dist`/`.ffos-dev`/`*.opkg`、跳过输出与临时包、拒绝未构建占位脚本、拒绝非常规文件、原子重命名）；2026-12-25 按用户要求把打包规则收紧为白名单。
- **M2 完成**：`InitProject` 支持 service/static；`app-template/` 为独立 Go module（仅标准库），含 manifest/icon/ui/server/Makefile/scripts/pack-app.sh/README，不引用 `ffos/internal`；`bin/server` 初始为可执行占位脚本并在 `make build` 后覆盖。
- **M3 完成**：`NewDev`/`RunDev` 支持静态托管（SPA 回退、路径/符号链接逃逸拒绝）与服务应用（注入 `FFOS_APP_*`、unix/tcp 上游、路径前缀重写、头清洗/注入、WebSocket、502 JSON、退出清理子进程与运行目录）。
- **M4 完成**：`cmd/ffos-app` 子命令 `version/init/validate/pack/dev`；根 Makefile 增加 `ffos-app` 目标（`build/ffos-app`）；新增 `docs/app-dev/independent-project.md` 并在 `guide.md` 链接；模板 README 可独立阅读。
- **M5 完成**：TASK-002 SSH 应用已按独立工程实现于 `apps/ssh-terminal/`（独立 `go.mod`/`go.sum`/Makefile/打包脚本，不 import `ffos/internal`），TASK-002 验收中执行 TC-APPSDK-010 并通过。
- 测试与证据：`make test`、`make ffos-app`、`make web-test`、`go vet ./...`、`gofmt -l internal cmd` 全部通过；`TestAppTemplateStandaloneBuild` 验证复制模板到仓库外 `make test/build/pack` 与 `ExtractPackage`；CLI 端到端冒烟（init/validate/build/pack、静态与服务 dev、伪造头清洗、退出清理 socket）通过；证据见 `测试记录/证据/task-003-*.log`。
- 遗留：无（TASK-003 已 `doc_flow close` 并提交；TASK-002 的 root+systemd/QEMU 验收另行跟踪）。
