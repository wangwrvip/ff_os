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

- 技术栈：Go 1.22+（`CGO_ENABLED=0`，纯 Go SQLite 驱动）+ Vue 3 / TypeScript / Vite / Pinia / Vue Router / uPlot 前端；前端产物 `web/dist` **是入库文件**，只能通过 `make web-build`（或 `make build`）重建。
- 格式化与静态检查：Go 提交前跑 `gofmt -l internal cmd`（应无输出）与 `make vet`；前端类型检查由 `make web-build` / `npm --prefix web run build` 的 `vue-tsc --noEmit` 完成；规范见 `docs/开发文档/规范/代码规范.md`。
- 运行身份与路径：`ffos` 以 root 运行（挂载/网络/systemd 管理需要）；文件管理固定根只有 `<data_root>/files`，不提供任意宿主机路径根配置；`config.toml` / `app_public_key` 之外不新增启动配置来源。
- 应用授权：平台私钥绝不入库、不进日志、不发开发者；`app-key.json` 只放公钥签名的公开文件；仓库禁止提交真实平台私钥或固定生产 key。
- 构建期裁剪：`APPS`/`.config` 的前后端选择必须一致（`make build` 注入并做启动自检）；提交前用 `make web-build APPS=all` 恢复全量 `web/dist`，不要用 `go build` 绕过 Makefile 产出二进制。
- 文档与注释：代码改动同步更新注释、`docs/开发文档/` 相关设计与记录（规则见 `AGENTS.md`）；`docs/开发文档/` 的索引（`index.md`）与目录索引需随新增/删除/重命名同步。
- 版本：仓库暂无版本号文件；二进制版本由 `-ldflags="-X main.version=$(VERSION)"` 注入（默认 `dev`），升版前必须先征求用户确认，一次提交内版本只升一次。
