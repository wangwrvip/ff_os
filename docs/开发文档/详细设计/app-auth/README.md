# app-auth 模块详细设计

更新日期：2026-12-26

## 模块概述

app-auth 是 ffos 的应用安装授权模块：使用 Ed25519 离线签名 key 约束 `.opkg` 安装准入。平台方（ffos 所有者）离线保存私钥并用 `ffos-app keygen` / `ffos-app sign` 为应用签发 `app-key.json`；ffos 配置内置平台公钥 `app_public_key`，在 `apps.Manager.Install` 安装时校验签名与 `manifest.id`/`manifest.name`/`manifest.permissions` 绑定，未授权应用无法安装；权限列表纳入签名原文（`schemaVersion: 2`），持有无权限 key 的包不能通过篡改 manifest 声明 `root`/`docker`。

完整需求背景与方案比较见 `docs/superpowers/specs/2026-12-22-ffos-app-key-design.md`，需求卡见 `需求分析/REQ-004-app-key.md`。

## 职责与边界

- 负责：
  - 定义 `app-key.json` 文件格式、签名原文与校验规则；
  - 提供 Ed25519 密钥对生成/私钥编解码、签名与验签函数；
  - 在应用安装前执行授权校验并映射语义错误码；
  - `ffos-app keygen` / `ffos-app sign` 子命令与 `validate` 的 key 绑定检查；
  - 平台方密钥保管、开发者申请和放置 key 的使用说明。
- 不负责：
  - 应用包内容完整性与抗篡改（不保护持有同一 `id/name/permissions` 合法 key 的替换包）；
  - 在线授权服务器、应用商店、申请审批流、有效期与吊销；
  - 原地覆盖升级（沿用卸载后重装）；
  - 追溯启用前已安装的应用；
  - 修改 `manifest.json` 的 `schemaVersion: 1` 字段与 `manifest.schema.json`；
  - 平台私钥的生成之外的安全保管（由平台方离线负责，不入库、不进日志）。

## 接口定义

### 授权 key 结构

```go
// AppKey 是包根 app-key.json 的 JSON 结构。
type AppKey struct {
    SchemaVersion int      `json:"schemaVersion"` // 1（历史，仅无权限应用）或 2（绑定 permissions）
    Alg           string   `json:"alg"`           // 固定 "ed25519"
    AppID         string   `json:"appId"`         // 绑定 manifest.id
    AppName       string   `json:"appName"`       // 绑定 manifest.name（逐字节）
    Permissions   []string `json:"permissions"`   // 绑定 manifest.permissions（白名单子集，字典序，空为 []）
    Signature     string   `json:"signature"`     // Base64(64 字节 Ed25519 签名)
}
```

签名原文（新签发的 `schemaVersion: 2`）为 UTF-8 字节串：

```text
ffos-app-key:v2\n{"appId":"<id>","appName":"<name>","permissions":["docker","root"]}
```

其中 JSON 载荷由 `appKeySignedPayload` 固定字段序列化（关闭 HTML 转义，`permissions` 先按字典序排序，
空列表写 `[]`）。历史 `schemaVersion: 1` 签名原文为 `ffos-app-key:v1\n<appId>\n<appName>`，仅用于验签存量
无权限应用的 key（`key.Permissions` 必须为空，manifest 声明任何权限即拒绝）。

### Go 函数（`internal/apps/appkey.go`）

```text
DecodeAppPublicKey(encoded string) (ed25519.PublicKey, error)
  参数：encoded — 配置文件中的 Base64（标准编码）Ed25519 32 字节公钥；空字符串由调用方在调用前判断
  返回：成功返回公钥；失败返回包装 ErrAppKeyInvalid 的错误（空值/长度不为 32 字节同样返回 ErrAppKeyInvalid，不返回 ErrAppKeyUnconfigured）
  错误码：编码非法或长度不为 32 字节

AppKeySigningMessage(appID, appName string, permissions []string) []byte
  参数：appID — manifest.id；appName — manifest.name（逐字节保留）；permissions — 授权权限列表（顺序无关，内部排序）
  返回：v2 签名原文 UTF-8 字节串（前缀 + 规范化 JSON 载荷）
  错误码：无

CheckAppKeyPermissions(key AppKey, manifest Manifest) error
  参数：key — 已解析授权 key；manifest — 已解析 manifest
  返回：权限集合一致（顺序无关）返回 nil；否则包装 ErrAppKeyInvalid 的错误
  错误码：key/manifest 含未知或重复权限、权限集合不相等

ParseAppKey(data []byte) (AppKey, error)
  参数：data — app-key.json 字节，上限 16 KiB
  返回：成功返回解析后的 AppKey；失败返回包装 ErrAppKeyInvalid 的错误
  错误码：JSON 非法、未知字段、schemaVersion 非 1/2、alg 错误、appId/appName 为空、v1 携带 permissions/权限未知或重复、signature 非合法 Base64 或长度非 64
  注意：拒绝未知字段；不做与应用绑定校验

VerifyAppKey(key AppKey, manifest Manifest, publicKey ed25519.PublicKey) error
  参数：key — 已解析 key；manifest — 已校验 manifest；publicKey — 平台公钥（32 字节）
  返回：合法返回 nil；否则返回包装 ErrAppKeyInvalid 的错误
  错误码：alg/schema 错误、appId/appName/permissions 与 manifest 不一致、签名校验失败、公钥非法
  注意：只使用 Ed25519，无算法降级；v1 key 用 v1 签名原文且权限必须为空，v2 key 用含 permissions 的 v2 签名原文；错误信息不输出签名内容

VerifyAppKeyDir(dir string, manifest Manifest, publicKey ed25519.PublicKey) error
  参数：dir — 应用解压目录根；manifest — 已解析 manifest；publicKey — 平台公钥
  返回：成功 nil；失败必为 ErrAppKeyInvalid 哨兵包装
  错误码：app-key.json 缺失/非常规文件/超限/解析失败/绑定或签名不匹配
  注意：只读取 dir/app-key.json 常规文件；不跟随符号链接（解压层已拒绝符号链接成员）

GenerateAppKeyPair() (ed25519.PrivateKey, ed25519.PublicKey, error)
  参数：无
  返回：Ed25519 密钥对；随机源失败返回错误
  错误码：crypto/rand 读取失败

EncodeAppPrivateKeyPEM(key ed25519.PrivateKey) ([]byte, error)
ParseAppPrivateKeyPEM(data []byte) (ed25519.PrivateKey, error)
  参数：key/data — Ed25519 私钥/PKCS#8 PEM 字节
  返回：PEM 文本/解析后的私钥；失败返回错误
  错误码：非 Ed25519 PKCS#8 或 PEM 非法

SignAppKey(privateKey ed25519.PrivateKey, manifest Manifest) (AppKey, error)
  参数：privateKey — 平台私钥；manifest — 已通过校验的 manifest
  返回：包含绑定字段与签名的 AppKey；失败返回错误
  错误码：私钥长度/类型非法、manifest 非法
  注意：委托 SignAppKeyByIDName 签发 v2 key，绑定 id/name/permissions；不修改 manifest，不接触业务数据

SignAppKeyByIDName(privateKey ed25519.PrivateKey, appID, appName string, permissions []string) (AppKey, error)
  参数：privateKey — 平台私钥；appID — 符合 manifest id 正则的应用 id；appName — 非空白、不含 NUL 的显示名称；permissions — 授权的权限列表（可为空，白名单内、不重复）
  返回：包含绑定字段、排序后的 permissions 与签名的 schemaVersion 2 AppKey；失败返回错误
  错误码：私钥长度非法、appID 格式非法、appName 为空/全空白/含 NUL、权限未知或重复
  注意：不需要应用目录或完整 manifest；签名原文与 SignAppKey 完全一致，调用方保证 id/name/permissions 与最终 manifest 一致
```

### 配置项

`internal/config/config.go` 新增：

```toml
# 应用安装授权校验使用的平台公钥（Base64 原始 32 字节 Ed25519 公钥）
app_public_key = "BASE64_32_BYTES_PUBLIC_KEY"
```

- 空字符串合法（服务可启动，但安装应用时拒绝为 `APP_KEY_UNCONFIGURED`）；
- 非空必须是合法标准 Base64 且解码长度 32 字节，否则 `config.Load` 返回错误。

### CLI（`cmd/ffos-app`）

```text
ffos-app keygen --private <platform.key> --public <platform.pub>
ffos-app sign --key <platform.key> --id <app-id> --name <display-name> [--permissions root,docker] [--out app-key.json] [--list app-key-list.json]
ffos-app sign --key <platform.key> --manifest <manifest.json> [--out app-key.json] [--list app-key-list.json]
```

- `keygen`：写 PKCS#8 PEM 私钥（`0600`，不覆盖已存在文件）、Base64 公钥（`0644`），标准输出打印 `app_public_key = "<base64>"` 配置行；任何输出不包含私钥内容。
- `sign`：一条命令完成签发与登记，`--manifest` 与 `--id/--name` 二选一互斥：
  - 直签模式 `--id <manifest.id> --name <manifest.name> [--permissions root,docker]` 不需要应用目录或 manifest 文件，仅按 id/name/permissions 签发（`SignAppKeyByIDName` 校验 id 格式、name 非空与权限白名单）；`--permissions` 逗号分隔，空表示无特权权限；
  - `--manifest` 模式复用 `apps.ParseManifest` 读取 manifest 后签发（`permissions` 取自 manifest，不能与 `--permissions` 同时指定），兼容已有流程；
  - `--out` 语义：传目录（不以 `.json` 结尾）时输出到 `<out>/<appId>/app-key.json`，目录不存在自动递归创建（如 `--out /root/ffos-platform` → `/root/ffos-platform/<appId>/app-key.json`）；以 `.json` 结尾时按具体文件路径兼容旧命令；省略时默认当前目录 `app-key.json`；授权 key 带末尾换行、原子写入、权限 `0644`；
  - `--list` 默认平台私钥同目录 `app-key-list.json`（父目录不存在自动创建，`--list` 可覆盖）；每次签发后追加/更新授权列表（同一 `appId+appName` 原地更新，不同应用追加），列表只含公开信息；记录含 `permissions`；
  - `--key`、`--out`（解析后的实际文件路径）、`--list` 不得指向同一文件；现有列表损坏/超限/版本不兼容时在写 key 文件前报错且不写输出；成功输出 key 路径、appId/appName 摘要与列表路径，不输出私钥或签名全文。
- `validate`：若 `<app-dir>/app-key.json` 存在，解析并校验其字段、签名长度与 `appId/appName/permissions` 是否匹配 manifest；不存在不报错；不验签（无平台公钥）。
- `pack`：规则不变，`app-key.json` 作为普通文件打入包根；缺失仍可打包（安装时由 ffos 拒绝）。
- `dev`：本地开发代理不校验 key。

### HTTP 安装接口错误映射

| 条件 | HTTP | 错误码 |
| --- | --- | --- |
| 平台公钥未配置 | 403 | `APP_KEY_UNCONFIGURED` |
| `app-key.json` 缺失/非法/签名或绑定不匹配 | 403 | `APP_KEY_INVALID` |

审计 `app.install` 失败记录错误摘要，不输出私钥或签名全文。

## 数据结构

- `AppKey`（不持久化到数据库；作为公开签名文件随安装目录/应用包存在）：
  - `schemaVersion int`：1（历史，仅无权限应用）或 2（当前签发格式，绑定 permissions）；
  - `alg string`：固定 `"ed25519"`；
  - `appId string`：应用唯一 id，必须等于 `manifest.id`；
  - `appName string`：应用显示名，必须与 `manifest.name` 逐字节一致；
  - `permissions []string`：授权的权限列表，必须与 `manifest.permissions` 集合相等（签发按字典序排序，空列表 `[]`；v1 必须为空）；
  - `signature string`：标准 Base64 编码的 Ed25519 签名（64 字节）。
- `ManagerOptions.AppPublicKey string`：启动配置注入（非持久化业务数据）。
- `config.Config.AppPublicKey string`（TOML `app_public_key`）：启动级配置，持久化于 `/etc/ffos/config.toml`。
- 错误哨兵：`ErrAppKeyInvalid`、`ErrAppKeyUnconfigured`（`internal/apps`）。
- 平台授权列表 `app-key-list.json`（CLI 侧平台管理文件，非 ffos 运行时数据，权限 `0644`，读取上限 4 MiB）：
  - 顶层 `schemaVersion int` 固定 1、`apps []entry`；
  - 每条记录：`appId`、`appName`、`permissions`（与 key 一致，空为 `[]`）、`alg`（固定 `ed25519`）、`keyFile`（本次输出 `app-key.json` 绝对路径）、`authorizedAt`（RFC3339 UTC）、`signature`（公开 Base64 签名）；
  - 同一 `appId+appName` 重签原地更新 `keyFile/authorizedAt/signature`，不同应用追加；只含公开信息，不含平台私钥。

## 流程

1. 平台方初始化：`ffos-app keygen` 生成密钥对 → 私钥离线保存 → 公钥 `app_public_key` 写入 ffos 配置。
2. 开发者开发应用 → 提交 manifest `id/name/permissions` 申请 → 平台方在任意目录执行 `ffos-app sign --key <priv> --id <id> --name <name> [--permissions root,docker] [--out <app-key.json>]` 一条命令签发 `app-key.json` 并把公开授权记录追加到 `app-key-list.json` → 开发者将文件放到应用工程根目录（如 `app-template` / `apps/ssh-terminal`）→ `ffos-app validate`/`ffos-app pack`（key 随包进入 `.opkg`）。
3. 管理员上传 `.opkg` → `apps.Manager.Install` 解压并解析 manifest → 读取配置公钥（未配置则 `ErrAppKeyUnconfigured`）→ 读取临时目录根 `app-key.json` → 校验格式、`id/name/permissions` 与 manifest 一致性与 Ed25519 签名（失败 `ErrAppKeyInvalid`；权限不一致或篡改权限必然失败）→ 通过后继续原安装流程（创建安装目录/用户/unit/DB）。
4. 校验失败直接返回，临时目录清理，无安装目录、系统用户、运行目录、unit、DB 记录。
5. 卸载后重装或新设备安装同 `id/name/permissions` 的不同 `version` 继续使用同一 key；修改 id/name/permissions 需重新签发；启用前已安装应用不追溯。历史 v1（仅 id/name）key 只能用于 manifest 无权限的应用。

## 依赖

- Go 标准库 `crypto/ed25519`、`crypto/rand`、`crypto/x509`、`encoding/pem`、`encoding/base64`、`encoding/json`；不新增第三方依赖。
- 配置加载：`github.com/BurntSushi/toml`（现有）。
- CLI 与模板：`ffos-app` 复用 `internal/apps` 的 key 解析/签名函数与 `apps.ParseManifest`；应用工程模板/SSH 应用不依赖 `ffos/internal`，只接收公开的 `app-key.json` 文件。
- 运行环境：离线，无外部服务依赖。

## 测试要点

- 正常路径：`keygen` → `sign`（直签 `--id/--name` 与 `--manifest` 两种模式）→ 安装静态/服务应用成功；`validate`/`pack` 含 key；授权列表追加/同应用更新/默认路径；`--out` 传目录生成 `<out>/<appId>/app-key.json` 并自动创建多级目录；SSH/模板工程使用临时密钥签发后可安装。
- 边界与错误：公钥未配置、配置 Base64/长度非法；`app-key.json` 缺失、JSON 损坏、未知字段、schemaVersion/alg 错误、v1 携带权限、权限未知或重复、签名非法、签名错误、`appId`/`appName`/`permissions` 不匹配（含在无权限 key 下篡改 manifest 声明权限、用 v1 key 安装带权限应用）；`sign` 缺少 id/name、与 manifest/`--permissions` 混用、非法 id、非法权限、损坏列表不生成输出；拒绝安装无副作用。
- 生命周期：同 `id/name/permissions` 不同 `version` 共用 key；权限顺序无关（manifest 写 `docker,root` 与 `root,docker` 验签一致）；历史 v1 key 对无权限应用兼容、对带权限应用拒绝；不追溯已有应用；卸载后重装需 key；重复安装/版本号变化验证。
- 安全：错误信息与日志不含私钥/签名全文；授权 key 文件按常规文件读取；真实私钥不入库；`ffos-app` 无泄露私钥的输出。
- 集成：`tests/integration/run.sh` 临时签发静态/服务示例，验证 201/403 与 `FFOS_SMOKE_OK`；`tests/pack_app_test.sh` 覆盖 app-template 与 ssh-terminal 打包含 key 流程（临时密钥）。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-22 | v0.1 | 新建 app-auth 模块详细设计：授权 key 格式、Ed25519 校验、配置/CLI/HTTP 接口、流程与测试要点 |
| 2026-12-22 | v0.2 | 简化签发：`sign` 支持直接填 `--id/--name` 无需应用目录，`--out` 默认 `app-key.json`，自动追加/更新平台授权列表 `app-key-list.json`（`--list` 可覆盖）；补充列表格式、错误与测试要点 |
| 2026-12-22 | v0.3 | `--out` 支持输出目录：`--out <dir>` 生成 `<dir>/<appId>/app-key.json` 且自动递归创建目录；以 `.json` 结尾保留文件路径兼容；`--list` 父目录自动创建 |
| 2026-12-26 | v0.4 | **权限纳入签名原文**：`app-key.json` 新增 `permissions` 字段并升级为 `schemaVersion: 2`（签名原文 `ffos-app-key:v2\n` + 规范化 JSON `{appId,appName,permissions}`）；`ffos-app sign` 直签新增 `--permissions`（`--manifest` 模式读取 manifest.permissions）；`validate` 校验权限一致；历史 v1 key 仅兼容无权限应用；授权列表记录 `permissions` |
