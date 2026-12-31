# app-sdk 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | app-sdk |
| 关联设计 | 详细设计/app-sdk/README.md |
| 更新日期 | 2026-12-31 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-APPSDK-001 | REQ-003 | 已构建 ffos-app | 1. `ffos-app init tmp/app --id com.example.demo --name Demo --kind service` 2. 检查生成文件 3. `ffos-app validate tmp/app` | 生成 manifest/ui/server/go.mod/Makefile/scripts/pack-app.sh/README；validate 退出 0 | `internal/appdev.TestInitProject` + `cmd/ffos-app.TestCLIInitValidatePack`（通过） |
| TC-APPSDK-002 | REQ-003 | 已构建 ffos-app | 1. `ffos-app init tmp/static --id com.example.static --name Static --kind static` 2. 检查 manifest 无 service 且存在 ui/index.html | 静态工程合法；validate 退出 0 | `internal/appdev.TestInitProject` + `cmd/ffos-app.TestCLIInitStatic`（通过） |
| TC-APPSDK-003 | REQ-003 | 构造合法/非法应用目录 | 1. 运行 `ffos-app validate`：合法、schemaVersion 错误、id 非法、icon 缺失、静态缺 ui/index.html、服务二进制缺失/不可执行、含 `..` 路径 | 合法退出 0；非法退出 1 并输出对应错误；与 ffos `apps.ParseManifest` 判定一致 | `internal/appdev.TestValidateDir` + `cmd/ffos-app.TestCLIValidateErrors`（通过） |
| TC-APPSDK-004 | REQ-003 | 合法应用目录含 `.git`、`node_modules`、`dist`、`bin/server`、`server/main.go`、`docs/`、`scripts/`、`Makefile` | 1. `ffos-app pack app out.opkg` 2. `tar -tzf out.opkg` | 退出 0；只含运行时白名单（manifest.json/icon/ui/bin/server）；不含 `.git/`、`node_modules/`、`dist/`、旧 `.opkg`、源码/文档/工具/构建脚本与 `ui` 下测试脚本 | `internal/appdev.TestPack`（含 ExtractPackage、输出在应用目录内与白名单外文件断言）+ `cmd/ffos-app.TestCLIInitValidatePack`（通过） |
| TC-APPSDK-005 | REQ-003 | 静态应用目录 | 1. `ffos-app dev app --listen 127.0.0.1:0` 2. 请求 `/apps/<id>/`、静态资源、不存在路径、符号链接逃逸 | 页面 200；SPA 回退；符号链接逃逸拒绝；不依赖 ffos 进程 | `internal/appdev.TestDevStatic`（含符号链接/`..` 拒绝）+ CLI 冒烟（通过） |
| TC-APPSDK-006 | REQ-003 | 服务应用（测试上游） | 1. `ffos-app dev app` 2. 请求 `/apps/<id>/api/hello` 3. 发送 WebSocket 请求 4. 携带伪造 `X-Ffos-User`/`Cookie` | 上游收到正确重写路径、模拟身份头、`X-Forwarded-Prefix`；伪造头被清洗；WebSocket 正常；上游退出后返回 502 错误信封 | `internal/appdev.TestDevServiceProxy`（含头清洗/注入、WebSocket、502）+ CLI 冒烟（通过） |
| TC-APPSDK-007 | REQ-003 | 复制 `app-template/` 到临时目录（ffos 仓库外） | 1. `make build` 2. `make test` 3. `ffos-app pack . out.opkg` 或 `make pack` | 全部成功；工程不 import `ffos/internal`；产物 `.opkg` 可被 ffos `ExtractPackage` 解压校验 | `internal/appdev.TestAppTemplateStandaloneBuild` + 模板 `make pack` 冒烟（通过） |
| TC-APPSDK-008 | REQ-003 | 已构建 ffos-app | 1. `ffos-app version` 2. 检查二进制静态链接与退出码 | 输出 `ffos-app <version>`；退出 0；可独立运行 | `cmd/ffos-app.TestVersionCommand` + `build/ffos-app version`/`file`（通过，静态 ELF） |
| TC-APPSDK-009 | REQ-003 | 已构建 ffos-app | 1. `ffos-app dev` 启动服务应用后 Ctrl-C/发送中断信号 | 子进程与监听端口被清理，无残留 socket/临时目录 | `internal/appdev.TestDevServiceProxy`（Close 后 502 与 socket 清理）+ CLI SIGINT 冒烟（通过） |
| TC-APPSDK-010 | REQ-003 | TASK-002 SSH 应用按独立工程实现 | 1. 进入 `apps/ssh-terminal` 2. 执行其 `go test ./...`、`make build`、打包 | 独立模块构建/测试/打包成功，不依赖 ffos 内部包 | 通过：`apps/ssh-terminal` 独立模块 `go test ./...`、`make build`/`make pack` 与 `tests/pack_app_test.sh` 扩展校验通过，无 `ffos/internal` import |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果；Go 测试的「包.测试名」简写指「包路径 + 测试名」（如 `internal/apps.TestVerifyAppKey` 表示 `internal/apps` 包的 `TestVerifyAppKey`），前端测试写测试文件名（如 `registry.test.ts`）。
