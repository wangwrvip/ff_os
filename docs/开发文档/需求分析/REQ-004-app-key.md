# REQ-004：ffos 应用安装授权 key

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-004 |
| 状态 | 已完成（root+systemd 实装待环境） |
| 涉及模块 | app-auth（详细设计/app-auth/README.md） |
| 关联任务 | TASK-004 |

## 背景

应用可以独立开发、独立打包为 `.opkg`，当前 ffos 只校验 manifest 与包结构，管理员上传任何结构合法的 `.opkg` 都能安装。需要增加安装准入授权：开发者向平台方申请应用授权 key，只有 key 与目标应用匹配才允许安装，否则拒绝安装。

本需求面向离线/内网设备：ffos 本地完成校验，不依赖在线授权服务器。详细技术方案见 `docs/superpowers/specs/2026-12-22-ffos-app-key-design.md`。

## 目标

- 平台方离线保管 Ed25519 私钥，ffos 配置内置 Base64 公钥 `app_public_key`。
- 开发者通过 `ffos-app keygen` / `ffos-app sign` 流程获得绑定 `manifest.id + manifest.name + manifest.permissions` 的 `app-key.json`；平台方可直接填 `--id/--name/--permissions` 一条命令签发并自动追加授权列表，无需应用目录或 manifest 文件。
- ffos 安装 `.opkg` 时离线验签并校验 `id/name/permissions` 匹配（`permissions` 纳入 v2 签名原文）；缺失、无效或不匹配拒绝安装，失败不产生任何安装副作用。
- 每个应用一枚 key，长期有效；同一 `id/name/permissions` 的不同 `version` 共用原 key，修改 `id`、显示名称或权限列表需重签。
- 同步更新 `app-template` 与 `apps/ssh-terminal` 的申请/放置 key 流程与文档；不提交真实平台私钥。

## 范围

- 包含：
  - Ed25519 授权 key 文件格式、签名原文、解析与验签；
  - `ffos` 配置 `app_public_key`、`apps.Manager` 安装前离线校验与错误映射；
  - `ffos-app keygen` / `ffos-app sign` 平台方工具（`--id/--name` 直签与 `--manifest` 兼容模式，签发同时维护平台授权列表 `app-key-list.json`），`validate` 检查已有 `app-key.json`，`pack` 原样打包；
  - `app-template`、`examples/`、`apps/ssh-terminal/` 的授权 key 使用说明与测试签发流程；
  - 单元测试、集成冒烟、部署与开发文档、需求/设计/用例记录。
- 不包含：
  - 应用包内容完整性签名/防篡改（持有合法 key 的同 `id/name/permissions` 恶意包不在本期防护范围）；
  - 在线申请/审批服务器、有效期、吊销列表、多发布者密钥；
  - 原地覆盖升级（沿用卸载后重装）；
  - 追溯启用授权前已安装的应用（只在安装入口校验，已有应用继续运行，卸载重装需有效 key）；
  - 修改 `manifest.schema.json` 的 `schemaVersion: 1` 字段约定。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | `ffos-app keygen` 生成 Ed25519 密钥对：私钥 PKCS#8 PEM 0600 且拒绝覆盖，公钥输出 Base64 原始 32 字节与 `app_public_key` 配置行；`config.Load` 空值放行、非法 Base64/长度报错 | `cmd/ffos-app` 与 `internal/config` 单元测试 |
| AC-2 | `ffos-app sign` 按 manifest 的 `id/name/permissions` 签发 `app-key.json`；`appId/appName/permissions` 与 manifest 任一不一致、权限被篡改（含无权限 key 搭配声明 `permissions` 的 manifest）、签名错误、文件缺失或非法格式均校验失败；历史 v1 key 仅对无权限 manifest 兼容有效 | `internal/apps` 授权 key 单元测试 + `cmd/ffos-app` 测试 + `internal/httpapi` 权限提升拒绝测试 |
| AC-3 | ffos 安装静态与服务应用均校验 key：未配置公钥返回 403 `APP_KEY_UNCONFIGURED`；缺失/无效/不匹配（含 `id`/`name`/`permissions` 任一不一致或权限被篡改）返回 403 `APP_KEY_INVALID`；拒绝时无安装目录、systemd 单元、专用用户、运行目录或 DB 记录副作用 | `internal/apps` + `internal/httpapi` 回归测试 |
| AC-4 | 同一 `id/name/permissions` 不同 `version` 可使用同一 key 通过校验（卸载重装/全新安装）；权限顺序无关；不新增原地覆盖升级；启用前已有应用不被追溯 | 单元测试 + 集成冒烟 |
| AC-5 | `ffos-app validate` 发现根目录 `app-key.json` 时校验格式与绑定；缺失时不阻断校验/打包；`pack` 将 `app-key.json` 打入包根；`dev` 保持本地不验签 | `internal/appdev` + `cmd/ffos-app` 测试 |
| AC-6 | `app-template/` 与 `apps/ssh-terminal/` 文档和流程说明如何申请/放置 `app-key.json`，打包自动包含；测试用临时密钥签发这些工程产物，仓库不出现真实私钥或固定生产 key | 测试脚本 + 文档检查 |
| AC-7 | `tests/integration/run.sh` 使用临时平台密钥签发静态/服务示例包并安装成功；无 key 或错误绑定包被 403 拒绝；未配置公钥服务返回 403；`make test`、`make web-test`、`go vet ./...`、`gofmt -l internal cmd`、`make build`、`tests/pack_app_test.sh`、`doc_lint` 全部通过 | 自动化命令与证据日志 |
| AC-8 | 一条命令 `ffos-app sign --key <priv> --id <manifest.id> --name <manifest.name> [--permissions root,docker]`（无需应用目录/manifest）生成 `app-key.json`（含 permissions）并追加/更新授权列表 `app-key-list.json`（默认平台私钥同目录，`--list` 可覆盖；记录 appId/appName/算法/输出文件/时间/公开签名；同 appId+appName 原地更新、不同应用追加）；`--out` 传目录时输出 `<out>/<appId>/app-key.json` 且不存在时自动递归创建目录（如 `--out /root/ffos-platform` → `/root/ffos-platform/<id>/app-key.json`），以 `.json` 结尾保留文件路径兼容，省略默认当前目录 `app-key.json`；保留 `--manifest` 兼容模式；非法 id/name/损坏列表报错且不写输出 | `cmd/ffos-app` 单元测试 + 模板/SSH 打包与集成脚本 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-22 | 新建需求卡：REQ-004 应用安装授权 key（full 档位） | 用户确认方案 B 并登记 TASK-004 开始实施 |
| 2026-12-22 | 实现完成：key 核心、配置/安装验签、403 映射、CLI keygen/sign、validate/pack、模板/SSH 文档与临时签发流程、集成冒烟与全量验证通过；AC-1～AC-7 自动化验证通过，root+systemd 服务应用实装待环境 | TASK-004 实施与测试记录 |
| 2026-12-22 | 签发流程简化（AC-8）：`ffos-app sign` 支持 `--id/--name` 直签无需应用目录，默认输出 `app-key.json`，自动追加/更新平台授权列表 `app-key-list.json`；保留 `--manifest` 模式并同步模板/SSH/集成/文档 | 用户反馈生成 app-key.json 太麻烦，希望一条命令填写 id/name 并登记列表 |
| 2026-12-22 | 补充 `--out` 目录语义：`--out <dir>` 输出 `<dir>/<appId>/app-key.json` 并自动递归创建目录（无目录自动创建），`.json` 后缀按文件路径兼容 | 用户要求 `--out /root/ffos-platform` 输出到 `/root/ffos-platform/$id/app-key.json` |
| 2026-12-26 | **权限纳入签名原文**：`app-key.json` 增加 `permissions` 字段，签发格式升为 `schemaVersion: 2`（签名原文含规范化 `{appId,appName,permissions}`）；`ffos-app sign` 直签新增 `--permissions`、manifest 模式读取 `permissions`；`validate` 与安装校验 `permissions` 一致；v1 key 仅兼容无权限应用；授权列表记录 `permissions` | 用户要求「把权限纳入 app-key 签名原文」，防止用无权限 key 篡改 manifest 声明 root/docker |
