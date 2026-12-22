# ffos 应用安装授权 key 设计

更新日期：2026-12-22

## 背景与目标

应用可以独立开发、独立打包后，任何结构合法的 `.opkg` 目前都可以被管理员上传安装。需要增加一道安装准入授权：开发者向平台方申请应用授权 key，只有 key 与目标应用匹配时才允许安装，否则拒绝安装。

已确认的目标：

- 离线验证：设备可不联网，ffos 本地完成授权校验，不依赖在线授权服务器。
- 仅允许已申请的应用安装：未携带 key、key 无效或 key 与应用不匹配时均拒绝安装。
- 使用平台签名方案：平台方持有私钥，ffos 只保存公钥；开发者拿到平台方签发的 key 文件。
- 每个应用一枚 key，绑定 `manifest.id` 与 `manifest.name`。
- key 长期有效；同一应用升级版本（`version` 变化）继续使用原 key；修改 `id` 或显示名称需重新申请 key。
- 第一版不做有效期、在线吊销列表与多发布者密钥。
- 不新增原地升级/覆盖安装能力：沿用当前“卸载后重新安装”流程；同一 `id/name` 的不同 `version` 使用同一 key 即通过校验，不要求按版本重签。
- 不追溯启用授权前已安装的应用：只在安装入口校验，升级 ffos 后已有应用继续保留/运行；其卸载后重装必须携带有效 key。

非目标：

- 本设计不保护应用包内容完整性，不防止持有合法 key 的人替换同 `id/name` 应用包内的文件或代码；若后续需要，再增加应用包签名/哈希校验。
- 不提供在线申请、自动审批、应用商店、付费授权或远程吊销能力。
- 不改变现有 `schemaVersion: 1` 的 `manifest.json` 字段约定。

## 现状与约束

- 应用入口 `apps.Manager.Install` 解压 `.opkg`、解析并校验 `manifest.json`，随后创建安装目录、应用专用用户、systemd 单元并写入数据库；当前没有任何开发者身份或授权检查。
- `ffos` 运行在离线/内网环境，二进制由 Go 静态编译，尽量不增加第三方依赖；Ed25519 可使用 Go 标准库 `crypto/ed25519`。
- 配置 `/etc/ffos/config.toml` 与运行数据由 root/ffos 管理，浏览器管理员不能通过设置接口修改；平台私钥不得出现在仓库、ffos 数据目录或日志中。
- 测试环境需要可注入临时密钥，不能依赖固定的生产私钥。

## 方案比较

### 方案 A：ffos 内置授权清单（未采用）

- ffos 配置或数据库维护 `(app id, name, key 哈希)` 清单；开发者申请后由平台方生成随机 key 并把记录加入设备配置。
- 优点：实现最简单、无需密码学。
- 未采用原因：新增或撤销应用都要更新每台设备的 ffos 配置/发版；key 与显示名称绑定时，明文 key 容易被复制到同名应用绕过。

### 方案 B：平台签名授权 key（采用）

- 平台方生成并离线保存 Ed25519 私钥，ffos 配置内置对应公钥。
- 开发者提交应用申请后，平台方使用私钥签发绑定 `appId + appName` 的 `app-key.json` 文件；开发者将其放入应用工程根目录并打进 `.opkg`。
- ffos 安装时在本地校验文件格式、Ed25519 签名及 `id/name` 是否与 `manifest.json` 完全一致。
- 优点：完全离线；新增应用只需平台方签发 key，不必频繁更新 ffos；开发者无法伪造授权 key；未申请应用无法安装。
- 缺点：比哈希清单多一点签名实现；单个 `app-key.json` 可被复制到同 `id/name` 的包中（符合“仅防未申请应用安装”的本期范围，不防包内容篡改）。

### 方案 C：在线授权服务器（未采用）

- ffos 安装时联网向平台服务器查询 key 与 app id 的合法性，支持集中吊销和审计。
- 未采用原因：依赖公网与在线服务，不符合离线设备与嵌入式场景，第一版不引入服务端基础设施。

## 详细设计

### 1. 平台密钥对与 ffos 配置

- 算法：Ed25519。
- 启动级配置新增字段：
  ```toml
  # 应用安装授权校验使用的平台公钥（Ed25519 原始 32 字节公钥的 Base64）
  app_public_key = "BASE64_32_BYTES_PUBLIC_KEY"
  ```
- 字段为空时 ffos 可以正常启动（便于未使用应用功能的部署），但安装任何应用都会拒绝并返回 `APP_KEY_UNCONFIGURED`。
- 字段非空但不是合法 Base64 或解码后不是 32 字节时，`config.Load` 返回配置错误，服务启动失败。
- `apps.ManagerOptions` 增加 `AppPublicKey` 承载该配置；`cmd/ffos serve` 与 `httpapi.NewServer` 从配置传入。公钥不是秘密，可放在配置文件。

### 2. 授权 key 文件格式

- 文件名固定为应用包根目录下的 `app-key.json`，不加入 `manifest.json` 字段，不改动 `schemaVersion: 1` 的 manifest Schema。
- 内容：
  ```json
  {
    "schemaVersion": 1,
    "alg": "ed25519",
    "appId": "com.example.demo",
    "appName": "示例应用",
    "signature": "BASE64_64_BYTES_SIGNATURE"
  }
  ```
- 字段规则：
  - 拒绝未知字段（`DisallowUnknownFields`）；
  - `schemaVersion` 必须为 `1`；
  - `alg` 必须为 `"ed25519"`；
  - `appId` 必须等于 `manifest.id`；
  - `appName` 必须与 `manifest.name` 逐字节一致；
  - `signature` 为标准 Base64 编码的 64 字节 Ed25519 签名。
- 签名原文固定为 UTF-8 字节串：
  ```text
  ffos-app-key:v1\n<appId>\n<appName>
  ```
  其中 `appId` 由 manifest 规则保证不含换行，第二个换行符之后的全部字节属于 `appName`，编码无歧义。
- `app-key.json` 是公开文件，不是秘密；文件大小上限 16 KiB。应用包解压逻辑已拒绝符号链接与非常规文件，安装校验只从解压后的临时目录根读取常规文件，不跟随符号链接。

### 3. 平台方工具（ffos-app CLI 新增子命令）

新增两个子命令，供平台方生成密钥对与签发授权 key：

```text
ffos-app keygen --private <private-key-path> --public <public-key-path>
ffos-app sign --key <private-key-path> --manifest <manifest.json> --out <app-key.json>
```

- `keygen`：
  - 生成 Ed25519 密钥对（`crypto/rand`）；
  - 私钥以 PKCS#8 PEM（`PRIVATE KEY`）写入 `--private`，权限 `0600`，文件已存在时拒绝覆盖；
  - 公钥以标准 Base64 原始 32 字节写入 `--public`，权限 `0644`；
  - 标准输出打印可直接写入 `config.toml` 的 `app_public_key = "..."` 行（私钥内容绝不输出）。
- `sign`：
  - 读取平台私钥并确认是 Ed25519 私钥；
  - 读取 `--manifest` 指向的 `manifest.json`，使用与应用服务端一致规则解析校验，取得 `id` 与 `name`；
  - 按上述签名原文签名，生成 `app-key.json` 并原子写出（`0644`）；
  - 不修改 `manifest.json`，不私自在应用目录中覆盖其他文件；`--out` 可由平台方指定到开发者的应用目录；
  - 应用名称逐字节取自 manifest，不额外 trim；若开发者改过 id/name 但未重新申请，安装校验会失败。
- `ffos-app validate` 若发现应用根存在 `app-key.json`，校验格式、算法、签名长度、`appId/appName` 与 manifest 一致；无法离线验签（不知道平台公钥）不在此步验证签名。缺失 `app-key.json` 不阻止本地开发校验/打包。
- `ffos-app pack` 将 `app-key.json` 原样打入 `.opkg` 包根；即使缺失也可打包以支持开发阶段，但安装时会被服务端拒绝。
- `ffos-app dev` 为本地开发代理，不做授权校验，文档保持“仅限本机开发调试”。

### 4. 服务端安装校验

- 校验位置：`apps.Manager.Install` 解压 `.opkg` 并通过 manifest/结构校验之后，在创建安装目录、应用专用用户、systemd 单元或数据库记录之前。
- 校验步骤：
  1. 读取配置中的平台公钥；未配置返回 `ErrAppKeyUnconfigured`；
  2. 读取临时解压目录根的 `app-key.json`；缺失、非常规文件、超限、JSON 非法、未知字段、版本/算法错误返回 `ErrAppKeyInvalid`；
  3. 检查 `appId == manifest.id` 且 `appName == manifest.name`；
  4. 使用 Ed25519 公钥验证签名原文；验证失败返回 `ErrAppKeyInvalid`；
  5. 任一失败立即返回，临时目录由现有 defer 清理，不产生安装目录、用户、运行目录、unit 或数据库记录。
- 所有新安装（静态应用与服务应用）都必须通过该校验；同一 `id/name` 的不同 `version` 使用原 key 即可，`version` 任意变化不需换 key（当前版本无原地覆盖安装，升级通过卸载后重装或新设备安装完成）。
- 授权 key 不写入数据库，仅随应用文件保留在安装目录 `<data_root>/apps/<id>/app-key.json`；卸载应用不会保留在册授权缓存，重新安装仍需携带有效 key。
- 错误映射（`internal/httpapi/apps_handlers.go`）：
  - `ErrAppKeyUnconfigured` → HTTP 403，错误码 `APP_KEY_UNCONFIGURED`，消息 `app authorization key is not configured`；
  - `ErrAppKeyInvalid` → HTTP 403，错误码 `APP_KEY_INVALID`，消息 `app authorization key missing or invalid`；
  - 审计 `app.install` 记录失败结果与错误摘要，不记录任何私钥内容；`app-key.json` 本身为公开签名文件，日志仅记录 `appId/name` 或通用错误，不输出签名全文。

### 5. 开发者与平台方流程

1. 平台方初始化（只需一次）：
   ```bash
   ffos-app keygen --private /root/ffos-platform.key --public /root/ffos-platform.pub
   # 将输出的 app_public_key = "..." 写入 /etc/ffos/config.toml
   ```
   私钥仅平台方离线保管（权限 `0600`），不进入 git、镜像与 ffos 运行配置。
2. 开发者本地开发：使用 `ffos-app init` / 模板开发，用 `ffos-app dev` 调试；提交 `manifest.id` 与 `manifest.name` 向平台方申请 key。
3. 平台方签发：`ffos-app sign --key /root/ffos-platform.key --manifest <开发者manifest.json> --out <开发者app目录>/app-key.json`，把签发结果交给开发者。
4. 开发者把 `app-key.json` 放在应用工程根目录，运行 `ffos-app validate`（若存在会检查绑定）与 `ffos-app pack` 生成 `.opkg`；提交管理员上传安装。
5. 应用改名或改 id 后需重新申请；版本升级沿用原 `app-key.json`。

### 6. 涉及文件（设计边界）

- 后端：
  - 新增 `internal/apps/appkey.go`：授权 key 结构、解析/校验、Ed25519 签名与验签、密钥对生成/编解码；
  - 修改 `internal/apps/manager.go`（`ManagerOptions`、`Install` 校验与错误哨兵）、`internal/apps/manager_test.go`；
  - 修改 `internal/config/config.go`（`app_public_key` 校验）、`cmd/ffos/main.go`、`internal/httpapi/server.go`、`internal/httpapi/apps_handlers.go`、对应测试；
  - 修改 `internal/appdev/{validate.go,validate_test 或 appdev_test.go}`（若已有 `app-key.json` 校验绑定）、`cmd/ffos-app/main.go`、`cmd/ffos-app/main_test.go`（`keygen`/`sign`）。
- 前端：应用中心上传失败时展示后端返回的 `APP_KEY_INVALID` / `APP_KEY_UNCONFIGURED` 文案；无需新增管理页面或数据库字段。
- 应用/工具：
  - `app-template/`、`examples/`、`apps/ssh-terminal/` 不内置真实私钥或固定生产 key；文档说明开发者拿到 `app-key.json` 后放入工程根目录；
  - `apps/ssh-terminal/README.md` 与 `docs/app-dev/{guide.md,independent-project.md}` 增加申请、签发、放置 key 与错误码说明。
- 部署与文档：
  - `docs/deploy.md` 增加 `app_public_key` 配置、平台私钥保管与签发流程；
  - 需求/任务/测试设计/测试记录按 doc-kit 流程新增对应 REQ/任务/用例与证据（本次设计文档只描述技术方案）。

### 7. 测试与验收

- 单元测试：
  - 密钥生成/编解码、签名/验签正反例；固定随机源或测试密钥便于确定性测试；
  - `app-key.json` 缺失、JSON 损坏、未知字段、非法 schemaVersion/alg、签名 Base64 非法/长度错误、签名错误、`appId` 不匹配、`appName` 不匹配、公钥未配置均被拒绝；
  - 静态应用与服务应用均需有效 key；同一应用不同 `version` 但同 `id/name` 使用同一 key 仍通过校验（卸载重装或全新安装场景）；拒绝安装后无安装目录、unit、用户或 DB 记录副作用；已有应用在启用授权后列表/运行不受影响；
  - `config.Load` 对空值放行、非法 `app_public_key` 报错；`writeAppError` 映射 403 与错误码；
  - `ffos-app keygen/sign/validate/pack` 测试：生成的 key 文件可被服务端校验；改 manifest 名称后校验失败；模板无 key 仍可 `validate`/`pack`。
- 集成冒烟：测试脚本临时生成密钥对，把公钥写入测试 config，签发静态/服务示例包后安装成功；无 key 或被篡改绑定信息的包返回 403 `APP_KEY_INVALID`；未配置公钥的服务返回 403 `APP_KEY_UNCONFIGURED`。
- 回归：`make test`、`make web-test`、`go vet ./...`、`gofmt -l internal cmd`、`make build`、`tests/pack_app_test.sh`、`tests/integration/run.sh`、`doc_lint` 全部通过。

## 决策摘要（请确认）

| 项目 | 决定 |
| --- | --- |
| 校验算法 | Ed25519，平台私钥离线保管，ffos 配置内置 Base64 公钥 `app_public_key` |
| 绑定字段 | `manifest.id` + `manifest.name`，逐字节一致 |
| key 文件 | 包根 `app-key.json`，独立于 manifest Schema |
| 有效期 | 长期有效；升级版本不换 key；改 id/name 需重签 |
| 签发工具 | `ffos-app keygen`、`ffos-app sign` |
| 未配置公钥 | ffos 可启动，但安装应用返回 403 `APP_KEY_UNCONFIGURED` |
| 防护边界 | 只阻止未授权应用安装，不防同 id/name 包内容篡改；不实现在线吊销；不追溯已安装应用 |
| 升级语义 | 不新增原地覆盖安装；沿用卸载重装；同 id/name 不同 version 共用原 key |
