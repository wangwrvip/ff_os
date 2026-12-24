<!-- doc-kit:claude begin -->
@AGENTS.md

> 上面一行把 `AGENTS.md` 的规则引进本文件；这个块由 doc-kit 维护，安装后不再改动。下面是这个项目自己的补充内容。
<!-- doc-kit:claude end -->

# ffos

本文件只放这个项目的补充内容。通用规则在 `AGENTS.md`，不要在这里重复。

## 构建与测试速查

- 前端安装依赖：`make web-install`；前端构建：`make web-build`；前端测试：`make web-test`
- 后端测试：`make test`（`go test ./...`）；静态检查：`make vet`、`gofmt -l internal cmd`
- 本机构建：`make build`（产物 `build/ffos`）；交叉编译：`make build-linux-amd64`、`make build-linux-arm64`
- 选择内置应用：`make menuconfig`（保存到不入库的 `.config`，`make build` 不带参数时按它裁剪）；查看：`make config-show`；验证：`make test-kconfig`
- 示例服务编译：`make examples`；集成冒烟：`make test-integration`；资源测量：`make measure`
- 临时产物与本地运行数据统一放项目根 `build/`（已加入 `.gitignore`）。

## 架构速览

- 后端：Go 单二进制 `cmd/ffos`，`internal/{config,store,auth,audit,httpapi,platform/ubuntu,files,metrics,apps,gateway}`；内嵌 `web/dist` 前端资源。
- 前端：Vue 3 + TypeScript + Vite + Pinia + Vue Router + uPlot，位于 `web/src`。
- 应用接口与示例：`docs/app-dev/`、`examples/apps/`、`scripts/pack-app.sh`。
- 测试与部署：`tests/integration/run.sh`、`tests/qemu/run.sh`、`scripts/measure-resources.sh`、`docs/deploy.md`。

## 最容易违反的硬约束

项目尚无业务代码，暂无项目特有硬约束；技术栈、构建、格式化与版本约定目前均未确定，待项目落地后在此补充。
