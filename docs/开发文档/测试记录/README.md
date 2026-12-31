# 测试记录

本目录记录测试过程与结果，按「过程、用例、问题、结论」分开保存，便于回溯与复现。

## 记录文件表

| 文件 | 说明 |
| --- | --- |
| [测试日志](测试日志.md) | 按时间顺序记录每次测试的操作与观察（核心记录）。 |
| [用例执行记录](用例执行记录.md) | 按用例编号记录执行矩阵与结论。 |
| [缺陷与异常](缺陷与异常.md) | 记录发现的问题：现象、复现、日志、定位与状态。 |
| [测试报告](测试报告.md) | 阶段性或总体测试报告与结论。 |

## 总体进展

各阶段结论见 [测试报告](测试报告.md)「阶段报告」与「总体结论」；按时间顺序的操作与观察见 [测试日志](测试日志.md)。

## 环境信息

- 主测试机：x86_64 Ubuntu 开发机（内核 6.8），以普通用户运行；Go 1.22+、Node 18+（实测 Node 22）、Python 3.12、make。
- 构建配置：默认全量内部应用（`internal/internalapps/apps.json` 5 个）；`tests/integration/run.sh` 等脚本通过 `KCONFIG_CONFIG` 忽略本地 `.config`。
- 已具备的环境：Go 单元/HTTP 测试、前端 vitest、kconfig 单元测试、本机非 root 集成冒烟（服务应用 systemd 生命周期与 loop 挂载输出 SKIP）。
- 未具备的环境：root + systemd 实装、QEMU（缺 `qemu-system-x86_64`、`qemu-img`、`cloud-localds` 与 Ubuntu cloud image）、ARM/嵌入式目标设备；`tests/qemu/run.sh` 仅验证了缺依赖退出码 2。
- 依赖服务：无外部网络依赖；应用网关与 systemd 生命周期用 fake/runner 测试替身覆盖。

## 测试入口

| 层 | 命令 |
| --- | --- |
| Go 单元/HTTP 测试 | `make test`（`CGO_ENABLED=0 go test ./...`） |
| 前端单元测试 | `npm --prefix web test -- --run` |
| kconfig 单元测试 | `python3 -m unittest discover -s tools/kconfig -p 'test_*.py'` |
| 构建配置端到端 | `make test-kconfig`（输出 `FFOS_KCONFIG_OK`） |
| 内部应用裁剪端到端 | `make test-build-selection`（输出 `FFOS_BUILD_SELECTION_OK`） |
| 集成冒烟 | `make test-integration`（非 root 自动 SKIP root 相关项，输出 `FFOS_SMOKE_OK`） |
| 应用打包/授权 | `bash tests/pack_app_test.sh`（输出 `pack_app_test: PASS`） |
| 资源测量 | `make measure`（`scripts/measure-resources.sh`） |
| QEMU 冒烟 | `tests/qemu/run.sh --arch x86_64 --image <image> --distro 24.04`（见 `tests/qemu/README.md`） |
| 文档检查 | `python3 tools/doc_kit/doc_lint.py`、`python3 tools/doc_kit/doc_symbols.py` |

执行结果与日志存放位置：`测试记录/证据/`（每次测试的日志与截图）。