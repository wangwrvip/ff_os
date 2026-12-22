# TASK-004 计划：应用安装授权 key（Ed25519 离线验签）

- 关联需求：`需求分析/REQ-004-app-key.md`
- 关联设计：`详细设计/app-auth/README.md`
- 关联用例：`详细设计/测试设计/用例/app-auth.md`
- 档位：full
- 状态：已完成（root+systemd 实装待环境）

## 目标

为独立应用安装增加离线准入授权：平台方用 Ed25519 私钥签发绑定 `manifest.id + manifest.name` 的 `app-key.json`；ffos 配置 `app_public_key` 公钥并在安装前验签，未携带/无效/不匹配时返回 403 拒绝安装；同步更新 `app-template`、`apps/ssh-terminal`、示例与测试流程。

## 范围

包含：`internal/apps/appkey.go`、`apps.Manager.Install` 校验与错误哨兵、`internal/config` 的 `app_public_key`、`httpapi` 错误映射、`ffos-app keygen/sign/validate/pack` 行为（`sign` 支持 `--id/--name` 直签并追加/更新授权列表 `app-key-list.json`）、模板/SSH 工程与示例文档、集成冒烟与全量回归。

不包含：应用包内容签名防篡改、在线授权/审批服务、有效期与吊销、原地覆盖升级、追溯已有应用、修改 `manifest.schema.json`。

## 用户已确认决策

- 方案 B：Ed25519 平台签名 key，私钥平台方离线保管，ffos 内置 Base64 公钥 `app_public_key`。
- 每个应用一枚 key，绑定 `manifest.id + manifest.name`，长期有效；`version` 变化不换 key，`id/name` 变化需重签。
- key 文件固定为包根 `app-key.json`，独立于 manifest Schema。
- 未配置公钥时 ffos 可启动，但安装返回 403 `APP_KEY_UNCONFIGURED`；key 缺失/无效/不匹配返回 403 `APP_KEY_INVALID`。
- 不新增原地升级；不追溯启用前已安装应用。
- 同时让 `app-template` 与 `apps/ssh-terminal` 按授权 key 流程更新文档/打包说明与测试签发；不提交真实平台私钥。

## 里程碑

1. **M1 授权 key 核心**：`internal/apps/appkey.go`（格式/签名原文/解析/验签/密钥生成/私钥 PEM 编解码）与单元测试。
2. **M2 配置与安装校验**：`internal/config` 新增 `app_public_key` 校验；`ManagerOptions` 与 `ffos` 启动接线；`Manager.Install` 安装前校验、错误哨兵与 HTTP 403 映射；测试覆盖无副作用与未配置公钥。
3. **M3 CLI 与开发校验**：`cmd/ffos-app` 新增 `keygen`/`sign`；`sign` 支持直接 `--id/--name` 一条命令签发（默认输出 `app-key.json`）并自动追加/更新授权列表 `app-key-list.json`，同时保留 `--manifest` 兼容模式；`internal/appdev.ValidateDir` 检查已存在 `app-key.json` 格式与绑定；`pack`/`dev` 行为验证与测试。
4. **M4 模板/示例/SSH 与集成**：更新 `app-template/README.md` 与 `apps/ssh-terminal/README.md`、`examples` 说明；`tests/integration/run.sh` 使用临时密钥签发并验证成功/拒绝/未配置；`tests/pack_app_test.sh` 验证模板/SSH 打包 key 流程；更新 `docs/deploy.md`、`docs/app-dev/{guide.md,independent-project.md}`。
5. **M5 文档收尾与全量验证**：更新需求/任务/设计/测试记录、进度与经验记忆；运行 `make test`、`make web-test`、`go vet`、`gofmt`、`make build`、`tests/pack_app_test.sh`、`tests/integration/run.sh`、`doc_lint`，记录证据后更新任务状态并等待用户确认提交/收尾。

## 实施顺序

1. 先写 key 核心与 CLI/配置/安装失败的测试（TDD），逐层实现。
2. 再更新应用安装测试辅助（测试内生成固定测试密钥并签发包），保持原有功能测试覆盖。
3. 最后更新模板/SSH/示例文档、集成脚本与部署文档，跑全量回归与文档检查。

## 验收

按 `需求分析/REQ-004-app-key.md` 的 AC-1～AC-8 与 `TC-APPKEY-001`～`TC-APPKEY-011` 执行；完成后更新 `任务列表/index.md`、`需求分析/index.md`、测试记录与进度记忆。
