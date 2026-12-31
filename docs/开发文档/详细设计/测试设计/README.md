# ffos 测试设计

更新日期：2026-12-31

## 分层与目录

测试分三层，各自有固定目录：

- 单元测试：Go 后端 `internal/**/*_test.go`、`cmd/**/*_test.go`（与本包同目录，按模块拆分，白盒验证函数级行为）；前端 `web/src/**/*.test.ts`、`web/build/*.test.ts`（Vitest，jsdom 环境）；`tools/kconfig/test_ffos_config.py`（Python 单元测试）；独立应用 `apps/ssh-terminal/server/*_test.go` 与 `apps/ssh-terminal/ui/app_test.mjs`（Node `node --test`）。
- 集成测试：`tests/integration/run.sh`（真实二进制 + 临时数据目录的端到端冒烟，具备 root + systemd 时额外覆盖服务应用生命周期与 loop 挂载）；`tests/qemu/run.sh`（Ubuntu Cloud Image 虚拟机上运行 `tests/integration/run.sh`）；`tests/build_selection_test.sh` 与 `tests/kconfig_test.sh`（构建期裁剪与 Kconfig 端到端验证）；`tests/pack_app_test.sh`（打包与授权 key 流程）。
- 上板测试：当前仓库没有独立的上板测试目录；目标硬件（ARM/嵌入式 Ubuntu）的验收作为待办记录在 `测试报告.md`「遗留问题与风险」，具备环境后使用 `tests/qemu/run.sh --arch aarch64` 与真机手工验收。

## 编写顺序

先写单元测试锁定函数行为，再补集成测试覆盖模块协作，最后按风险排定上板测试；每层先写失败用例，再写实现。

## 模块索引

用例文档按模块一份，放在 `用例/<模块>.md`；表格里的「用例文档」列填这个路径。用例「自动化」列的 Go 测试采用「包路径.测试名」简写（如 `internal/apps.TestVerifyAppKey` = `internal/apps` 包的 `TestVerifyAppKey`），前端测试写测试文件名。

| 模块 | 用例文档 | 状态 |
| --- | --- | --- |
| ffos | [用例/ffos.md](用例/ffos.md) | 已通过（TC-FFOS-008 loop 挂载与 TC-FFOS-010/012/013/015 的真实 root+systemd 路径待环境） |
| ssh-app | [用例/ssh-app.md](用例/ssh-app.md) | 已通过（TC-SSH-010 待环境） |
| app-sdk | [用例/app-sdk.md](用例/app-sdk.md) | 已通过 |
| app-auth | [用例/app-auth.md](用例/app-auth.md) | 已通过（root+systemd 实装待环境） |
| app-build | [用例/app-build.md](用例/app-build.md) | 已通过 |
| resource-manager | [用例/resource-manager.md](用例/resource-manager.md) | 已通过 |

新增模块时按下面的写法补一行：

```text
| <模块名> | <用例文档路径> | <状态> |
```

## 通过准则

一个套件在所有适用的构建与运行环境组合下全部通过才算套件通过；出现失败时先确认是否为预期失败。当前项目无内存检查/未定义行为检查构建，以 `go test ./...`、`npm --prefix web test -- --run`、`python3 -m unittest discover -s tools/kconfig -p 'test_*.py'`、`tests/build_selection_test.sh`、`tests/kconfig_test.sh`、`tests/pack_app_test.sh`、`tests/integration/run.sh` 与 `doc_lint` 全通过为准（无 root/systemd 环境时集成冒烟按脚本输出 SKIP 的项目除外）。

## 执行入口

统一入口为测试命令组（见 `测试记录/README.md`「测试入口」表）：`make test`、`npm --prefix web test -- --run`、`python3 -m unittest discover -s tools/kconfig -p 'test_*.py'`、`make test-kconfig`、`make test-build-selection`、`make test-integration`、`bash tests/pack_app_test.sh`、`make measure`、`tests/qemu/run.sh`；执行结果与失败日志记录到 `测试记录/`（日志放 `测试记录/证据/`）。
