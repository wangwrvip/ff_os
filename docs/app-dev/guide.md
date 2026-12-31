# ffos 应用开发指南（schemaVersion 1/2）

本文面向为 ffos Web 管理桌面开发应用的人员，说明如何把应用打包成 `.opkg`、安装到桌面、通过统一网关访问，并与桌面宿主（Host Bridge）集成。第一版接口面向**受信应用**（详见“信任边界”一节）。

## 1. 应用形态与目录约定

应用包是一个 tar.gz 文件（扩展名 `.opkg`），包根必须包含 `manifest.json`：

```text
myapp.opkg（tar.gz）
├─ manifest.json        # 必需：应用清单
├─ app-key.json         # 必需（启用授权安装的 ffos）：平台方签发的安装授权 key（绑定 manifest.id + manifest.name + manifest.permissions）；开发期可缺
├─ icon.svg / icon.png  # manifest.icon 指向的图标
├─ ui/                  # 纯静态应用必需：ui/index.html；服务应用可按需提供页面
├─ bin/                 # 服务应用必需：服务可执行文件（manifest.service.command[0]）
└─ 其他应用自有文件      # 仅运行时所需（开发仓库中的源码/文档/工具/构建脚本不打入包）
```

- **纯静态应用**：`manifest.json` 中不写 `service`，ffos 把 `ui/` 作为静态站点托管在 `/apps/<id>/`，要求存在 `ui/index.html`。
- **带服务应用**：声明 `service`，ffos 生成 systemd 单元 `ffos-app-<id>.service`，用专用非特权系统用户（`ffos-app-<id 前缀 15 位>-<sha256 前 6 位>`，总长不超过 32 字符）在安装目录 `/userdata/ff_os/apps/<id>/` 下启动 `service.command`，并把 `/apps/<id>/*` 反向代理到应用上游。
- 应用包默认不得要求 root 运行；官方应用与客户特殊需求应用可通过 `schemaVersion: 2` 的 `permissions: ["root"]` 声明以 root 运行（见 `permissions` 字段说明与第 7 节信任边界）。

## 2. manifest.json 字段

完整约束见 [manifest.schema.json](manifest.schema.json)（JSON Schema draft-07）。字段说明：

| 字段 | 必需 | 说明 |
| --- | --- | --- |
| `schemaVersion` | 是 | 清单版本，当前支持整数 `1`（基础契约）或 `2`（支持 `permissions`）。 |
| `id` | 是 | 应用唯一标识，小写反向域名风格（正则 `^[a-z0-9]([a-z0-9.-]{0,62}[a-z0-9])?$`），安装后不可修改。 |
| `name` | 是 | 桌面图标与窗口标题显示名。 |
| `version` | 是 | 应用版本号，如 `1.0.0`。 |
| `description` | 否 | 一句话说明。 |
| `icon` | 是 | 相对包根的图标路径，不得为绝对路径或包含 `..`。 |
| `publisher` | 否 | 发布者标识（团队/合作伙伴）。 |
| `homepage` | 否 | 可选主页地址。 |
| `trust` | 否 | 第一版仅支持 `"trusted"`（缺省即 `trusted`）。 |
| `entry` | 是 | `{ "type": "iframe" \| "url", "path": "/" }`。`iframe` 在桌面窗口打开 `/apps/<id><path>`；`url` 在新标签页打开。`path` 缺省 `/`，必须以 `/` 开头且不含 `..`。 |
| `service` | 否 | 存在即服务应用：`command` 为 argv 数组，首项是相对安装目录的可执行路径，参数不可包含空白或控制字符，可用 `${FFOS_APP_*}` 占位符；`upstream.kind` 为 `unix`（缺省）或 `tcp`。 |
| `permissions` | 否 | 非空权限仅 `schemaVersion: 2` 允许，且声明时必须同时提供 `service`。特权权限数组，元素不可重复，当前支持 `"docker"` 与 `"root"`：`"docker"` 声明后由 systemd 单元注入 `After=network.target docker.service` 与 `SupplementaryGroups=docker`（不修改系统用户组数据库），使应用进程获得 `/var/run/docker.sock` 访问权限，系统要求宿主机存在 `docker` 组且 `/var/run/docker.sock` 为可达的 Unix socket，否则安装返回 409 `APP_DOCKER_UNAVAILABLE`；`"root"` 声明后 systemd 单元不设置 `User=`，服务进程以 root 运行（官方应用或客户特殊需求应用，可创建 TUN 设备、配置路由与 DNS），安装前打开 `/dev/net/tun` 并以 `TUNSETIFF`（`IFF_TUN|IFF_NO_PI`，空接口名由内核分配临时 `tun%d` 后关闭即毁）验证当前进程确实能创建 TUN 设备（需 root 或 `CAP_NET_ADMIN`），失败返回 409 `APP_ROOT_UNAVAILABLE`；`schemaVersion: 1` 出现非空数组即非法；空数组视同未声明。 |

桌面与应用中心显示图标时由 ffos 通过 `GET /api/v1/apps/<id>/icon` 读取并返回安装目录中 `icon` 指向的文件（静态/服务应用均适用）；应用后端无需在自身 HTTP 服务中额外托管图标文件。

示例（带服务，schemaVersion 1）：

```json
{
  "schemaVersion": 1,
  "id": "com.example.myapp",
  "name": "我的应用",
  "version": "1.0.0",
  "description": "一句话说明",
  "icon": "icon.svg",
  "publisher": "my-team",
  "trust": "trusted",
  "entry": { "type": "iframe", "path": "/" },
  "service": {
    "command": ["bin/myapp", "--port", "${FFOS_APP_PORT}"],
    "upstream": { "kind": "unix" }
  }
}
```

示例（schemaVersion 2 声明 `docker` 权限，必须带服务）：

```json
{
  "schemaVersion": 2,
  "id": "com.ffos.docker",
  "name": "Docker 管理",
  "version": "0.1.0",
  "icon": "icon.svg",
  "publisher": "ffos",
  "trust": "trusted",
  "entry": { "type": "iframe", "path": "/" },
  "permissions": ["docker"],
  "service": {
    "command": ["bin/server"],
    "upstream": { "kind": "unix" }
  }
}
```

### 2.1 应用安装授权（app-key.json）

启用授权校验的 ffos 在安装应用前校验包根 `app-key.json`：文件由平台方使用**离线保管的
Ed25519 私钥**签发，绑定应用的 `manifest.id`、`manifest.name`（逐字节匹配）与
`manifest.permissions`（权限列表，按字典序规范化后参与签名，顺序无关），不修改
`manifest.json` 本身（`schemaVersion` 可保持为 `1` 或 `2`）。

`app-key.json` 当前格式为 `schemaVersion: 2`：`ffos-app sign` 新签发的 key 均把 `permissions`
写入 key 并纳入签名原文 `ffos-app-key:v2\n{"appId":"...","appName":"...","permissions":[...]}`；
历史 `schemaVersion: 1`（签名原文只含 id/name）取得兼容但只能用于无权限应用——manifest 声明任何
权限时旧 key 会被拒绝。

申请与开发流程：

1. 平台方初始化平台密钥对（仅一次），私钥离线保管，公钥写入 ffos 配置：

   ```bash
   ffos-app keygen --private /root/ffos-platform.key --public /root/ffos-platform.pub
   # 输出：app_public_key = "BASE64_32_BYTES_PUBLIC_KEY"
   # 写入 ffos 配置 /etc/ffos/config.toml 的 app_public_key 后重启
   ```

2. 开发者提交应用 manifest 的 `id`、`name` 与 `permissions` 申请授权；平台方签发并交付 `app-key.json`：

   ```bash
   # 直接填 manifest.id 与 manifest.name 与权限列表，一条命令生成 app-key.json（无需应用目录/manifest 文件）
   ffos-app sign --key /root/ffos-platform.key --id <manifest.id> --name "<manifest.name>" --permissions root,docker --out /root/ffos-platform
   # --permissions 逗号分隔，空表示无特权权限（与 manifest 未声明 permissions 等价）
   # --out 传目录：输出 /root/ffos-platform/<manifest.id>/app-key.json，目录不存在自动创建
   # 同时追加/更新 /root/ffos-platform/app-key-list.json 授权列表（记录含 permissions）
   # 不传 --out 默认当前目录 app-key.json；--out 以 .json 结尾时按具体文件路径；
   # 可指定 --list app-key-list.json；也兼容 --manifest manifest.json 模式（从 manifest 读取 permissions，不能同时给 --permissions）
   ```

3. 开发者将 `app-key.json` 放到应用工程根目录，`ffos-app validate` 会校验其格式及
   `appId/appName` 绑定；`ffos-app pack` 或 `scripts/pack-app.sh` 会将其原样打入 `.opkg` 包根。
4. 管理员上传 `.opkg`，ffos 安装解压后校验签名与绑定，通过后才创建安装目录、专用用户、
   systemd 单元与数据库记录。

规则与错误：

- 一个应用一枚 key，长期有效；仅修改 `version` 的升级沿用原 key，修改 `id`、`name` 或 `permissions` 需重签。
- `app-key.json` 是公开签名文件（可随工程/包分发）；**平台私钥绝不能放入应用工程、仓库或发给开发者**。
- 平台方签发后自动在 `app-key-list.json`（默认平台私钥同目录，`--list` 可覆盖）追加/更新授权记录，字段含 `appId/appName/permissions/alg/keyFile/authorizedAt/signature`；同一 `appId+appName` 原地更新，不重复。
- 未配置公钥：ffos 可启动，但安装返回 403 `APP_KEY_UNCONFIGURED`；
  key 缺失/格式非法/签名错误/绑定不匹配返回 403 `APP_KEY_INVALID`，且不产生安装副作用。
- `ffos-app validate`/`pack` 在缺少 `app-key.json` 时仍可用（便于开发期），但产物不能通过启用授权的 ffos 安装。
- 授权只控制安装准入（已绑定 id/name/permissions），不对包内容做防篡改签名；持有同一 `id/name/permissions` 合法 key 的替换包不在本期防护范围。
- 篡改 manifest 的 `permissions`（例如在无权限 key 下自行加上 `"root"`）会在安装时被权限比对与签名校验拒绝，返回 403 `APP_KEY_INVALID`。
- 启用授权前已安装的应用不会被追溯；卸载后重装或新设备安装需要有效 key。

## 3. 运行契约

### 3.1 注入的环境变量

带服务应用启动时由 ffos 注入：

| 变量 | 含义 |
| --- | --- |
| `FFOS_APP_ID` | 应用 manifest id。 |
| `FFOS_APP_DATA_DIR` | 应用持久化数据目录（专用用户可写）。 |
| `FFOS_APP_CONFIG_DIR` | 应用配置目录。 |
| `FFOS_APP_PORT` | `upstream.kind: "tcp"` 时分配的 `127.0.0.1` 端口。 |
| `FFOS_APP_SOCKET` | `upstream.kind: "unix"` 时监听的 Unix socket 路径（`/run/ff_os/apps/<id>/app.sock`）。 |

应用必须只监听 `FFOS_APP_SOCKET` 的 Unix socket，或 `127.0.0.1:${FFOS_APP_PORT}`；不要监听公网地址，浏览器只能经 ffos 网关访问。

### 3.2 统一网关与子路径

所有应用统一通过 `/apps/<id>/*` 暴露：

- 网关完成会话认证与用户应用访问授权检查后，把前缀 `/apps/<id>` 重写为 `/` 再转发到应用上游；
- 注入 `X-Forwarded-Prefix: /apps/<id>`；
- **清洗**客户端传入的全部 `X-Ffos-*`、`X-Forwarded-*`、`Forwarded` 头，防止伪造身份；
- 注入身份头：`X-Ffos-User-Id`、`X-Ffos-User`、`X-Ffos-Role`、`X-Ffos-App-Id`；
- 支持 HTTP 与 WebSocket 升级（长连接）。

**应用必须支持挂在子路径下**：前端资源使用相对路径（如 `./app.js`、`api/hello`），或从 `X-Forwarded-Prefix` 读取前缀拼出绝对路径；不要在 HTML/JS 中硬编码 `/api/...` 或 `/assets/...` 根路径。

**信任边界与 socket 权限**：应用后端只能通过 ffos 网关注入的 `X-Ffos-*` 头识别用户与管理员角色（网关在注入前已清洗客户端自带头）。为保证网关是唯一客户端，服务应用应把 `FFOS_APP_SOCKET` 的 Unix socket 权限收紧为 `0600`（仅属主可连接）；`ffos` 网关以同一属主或 root 连接不受影响。

### 3.3 日志与生命周期

- 日志：`journalctl -u ffos-app-<id>`，应用中心“日志”按钮查看最近行（上限 500 行），请把日志输出到 stdout/stderr。
- 启停/重启/自启由应用中心或 systemd 管理；应用进程崩溃后 systemd 按 `Restart=on-failure` 重启。
- 应用数据默认保存在 `FFOS_APP_DATA_DIR`（`/userdata/ff_os/data/apps/<id>/`）；卸载时默认保留，管理员可选择同时删除。

## 4. 桌面宿主集成（Host Bridge）

iframe 应用与桌面壳同源，通过 `postMessage` 通信。所有消息都是对象，必须携带协议版本 `v: 1` 与 `type`；未知消息必须忽略。

### 4.1 壳 → 应用

iframe `load` 完成后，桌面发送 `ffos:context`：

```json
{
  "type": "ffos:context",
  "v": 1,
  "appId": "com.example.static-hello",
  "user": { "name": "admin", "role": "admin" },
  "theme": "light",
  "locale": "zh-CN"
}
```

### 4.2 应用 → 壳

| 消息 | 字段 | 作用 |
| --- | --- | --- |
| `ffos:window.setTitle` | `title` | 修改当前应用窗口标题。 |
| `ffos:notify` | `text`（兼容 `message`） | 发送桌面通知。 |
| `ffos:resize` | `width`, `height` | 建议窗口尺寸（最小 320×200）。 |
| `ffos:open` | `url` 或 `appId`（可带 `title`） | 打开 http(s)/站内 URL，或打开另一已安装应用。 |

建议携带 `appId`（manifest id）以便多窗口时精确定位：

```js
// 监听宿主上下文
window.addEventListener('message', (event) => {
  const msg = event.data;
  if (!msg || msg.v !== 1) return;
  if (msg.type === 'ffos:context') {
    console.log('当前用户', msg.user.name, msg.user.role);
  }
});

// 修改窗口标题
window.parent.postMessage(
  { type: 'ffos:window.setTitle', v: 1, appId: 'com.example.myapp', title: '新标题' },
  '*',
);

// 发送通知
window.parent.postMessage(
  { type: 'ffos:notify', v: 1, appId: 'com.example.myapp', text: '任务完成' },
  '*',
);

// 请求调整窗口大小
window.parent.postMessage(
  { type: 'ffos:resize', v: 1, appId: 'com.example.myapp', width: 1000, height: 680 },
  '*',
);
```

应用页面必须可独立加载，不依赖宿主注入的上下文才能渲染。

**原生对话框限制**：桌面 iframe 的 sandbox 为 `allow-scripts allow-same-origin allow-forms allow-downloads`（不含 `allow-modals`），浏览器会禁用应用内的 `alert()`、`confirm()`、`prompt()`（其中 `confirm()` 恒返回 `false`）。应用不要依赖这些原生对话框，应在页面内实现自定义确认/提示弹窗（如 Vue/原生 DOM 模态框），并支持取消、ESC 与遮罩点击。

## 5. 两条开发路径

### 5.1 纯静态应用

参考 [`examples/apps/static-hello`](../../examples/apps/static-hello)：

- 只写 `manifest.json`（无 `service`）、`icon.svg` 和 `ui/index.html`；
- 入口 `entry.type` 为 `iframe`、`path` 为 `/`；
- 静态资源用相对路径；通过 Host Bridge 接收上下文和发通知。

### 5.2 带服务应用

参考 [`examples/apps/service-demo`](../../examples/apps/service-demo)：

- `manifest.json` 声明 `service.command: ["bin/server"]`、`upstream.kind: "unix"`；
- `server/main.go` 读取 `FFOS_APP_SOCKET` 监听 Unix socket，`/` 返回页面（读取 `X-Ffos-User` 显示当前用户），`/api/hello` 返回 JSON `{"app":"service-demo","user":"..."}`；
- 页面通过相对路径 `fetch('api/hello')` 访问接口，自动适配 `/apps/<id>/` 子路径。

本地开发时可在应用目录直接运行（未设置 `FFOS_APP_SOCKET` 时示例默认监听 `127.0.0.1:8080` 或 `FFOS_APP_PORT`），并用代理模拟网关注入身份头——**此方式仅用于本地开发，生产环境由 ffos 网关注入**。

### 5.3 独立工程与 ffos-app CLI

在 ffos 仓库外开发应用，可复制根目录的 [`app-template/`](../../app-template/README.md) 或运行
`ffos-app init <dir> --id <id> --name <name> [--kind service|static]` 生成独立工程；
使用 `ffos-app validate`、`ffos-app pack` 与 `ffos-app dev` 完成校验、打包和本地网关代理调试。
完整说明见 [独立应用工程与 ffos-app CLI](independent-project.md)。

## 6. 打包、安装与调试

### 6.1 打包

```bash
# 纯静态示例
scripts/pack-app.sh examples/apps/static-hello build/static-hello.opkg

# 服务示例（先编译服务可执行文件）
make examples
scripts/pack-app.sh examples/apps/service-demo build/service-demo.opkg
```

脚本要求目录存在且包含 `manifest.json`，输出 tar.gz，`manifest.json` 位于包根；
只打包运行时白名单：`manifest.json`、`manifest.icon` 指向的图标、`ui/`（存在时）、服务应用
`manifest.service.command[0]`，以及工程根存在时平台方签发的 `app-key.json`（正式安装前需先按 2.1 节
申请并放入）。源码、文档、工具、测试、构建脚本与本地文件不会进入 `.opkg`。失败退出码非 0。

> 基础白名单不包含随包分发的额外运行时文件（如其他子进程二进制 `bin/frpc`、`bin/tailscaled` 或资源目录）。
> 这类应用应在自己的 `scripts/pack-app.sh` 中扩展白名单并以本应用脚本（`make pack`）打包；平台
> `ffos-app pack` 只打基础白名单，不识别应用级扩展文件。

### 6.2 安装

管理员登录桌面 → 打开“应用中心” → 点击“安装应用（.opkg）”选择包上传。安装时校验 manifest、安全解压（拒绝路径穿越/链接/设备文件/超限）、校验 `app-key.json` 授权签名与 `id/name/permissions` 绑定、检查 id 唯一性，然后才创建安装目录、专用用户与数据目录、写 systemd 单元并启动（服务应用）。授权校验失败返回 403，不产生任何安装副作用。普通用户默认不可见，管理员在应用中心编辑“允许用户”（用户 ID 逗号分隔）授权。

### 6.3 调试

- 安装后从桌面图标或开始菜单打开，窗口 URL 为 `/apps/<id>/`（或 `entry.path`）。
- 浏览器开发者工具可查看 `postMessage`、网络请求（应全部位于 `/apps/<id>/` 前缀下）。
- 服务应用在应用中心查看日志；本地可运行 `journalctl -u ffos-app-<id> -f`。
- 修改后重新打包并卸载/安装（或直接覆盖安装前先卸载旧版本）。

## 7. 信任边界与安全说明

- 第一版 iframe 应用与 ffos 同源（`/apps/<id>/`），同源脚本拥有与桌面页相同的 Cookie 与 API 访问能力；`sandbox="allow-scripts allow-same-origin allow-forms allow-downloads"` 无法阻止恶意同源脚本读取会话或调用 `/api/v1`。该 sandbox 也不含 `allow-modals`，应用内原生 `alert/confirm/prompt` 被禁用（`confirm` 恒返回 `false`），请使用应用内自定义弹窗。
- 应用信任边界依赖“网关是唯一客户端”：`X-Ffos-*` 身份头只在网关清洗并注入后可信。服务应用必须把监听用的 Unix socket 权限收紧为 `0600`（仅属主可连接），避免本机其他用户绕过网关直接连接并伪造管理员身份头。
- 因此应用开发接口只面向**受信应用**（我方应用、内部团队或经认证的合作伙伴，管理员安装即视为信任），manifest 标记 `trust: "trusted"`；`app-key.json` 安装授权用于确认应用（含其声明的权限）已经平台方签发，不改变应用在运行时受信边界的定位，也不提供包内容防篡改。
- **不要**把第一版用于任意不可信第三方代码。未来公开生态需要先增加源隔离（独立子域或等价机制 + 短时启动票据/应用级身份），再扩展 manifest 与网关。
- **root 权限**（`permissions: ["root"]`）：仅官方应用与客户特殊需求应用使用；声明后 systemd 单元不设置 `User=`，服务进程以 root 运行（可创建 TUN 设备、配置路由与 DNS），安装前打开 `/dev/net/tun` 并执行 `TUNSETIFF` 校验能否创建 TUN 设备，失败返回 409 `APP_ROOT_UNAVAILABLE`。root 权限不改变应用受信边界，仍受 `app-key.json`（`permissions` 必须由平台方签入 key）与管理员安装授权约束。

## 8. 常见错误排查

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 页面样式/接口 404 | 硬编码 `/assets/...` 或 `/api/...`，挂在 `/apps/<id>/` 子路径后丢失前缀 | 使用相对路径或读取 `X-Forwarded-Prefix`。 |
| 服务应用启动失败或网关 502 | 未监听 `FFOS_APP_SOCKET` 指定的 Unix socket，或监听地址/端口不对 | 检查 `FFOS_APP_SOCKET` / `FFOS_APP_PORT` 环境变量与日志。 |
| 安装被拒 `APP_PACKAGE_INVALID` | 包缺 `manifest.json`、静态应用缺 `ui/index.html`、含 `..`/绝对路径/符号链接或超过 200 MiB | 用 `scripts/pack-app.sh` 重新打包，检查包内容。 |
| 安装被拒 `APP_KEY_UNCONFIGURED` | ffos 未配置 `app_public_key` | 平台方用 `ffos-app keygen` 生成密钥对并把公钥配置写入后重启。 |
| 安装被拒 `APP_KEY_INVALID` | 包根缺少 `app-key.json`，或格式非法、签名错误、`appId/appName/permissions` 与 manifest 不一致（含旧 v1 key 用于带权限的 manifest） | 按 2.1 节向平台方申请（重新）签发，放到应用根目录后重新打包。 |
| 安装被拒 `APP_COMMAND_INVALID` | `service.command` 为空、首项为绝对路径或含 `..`，参数含空白/控制字符 | 使用相对路径，复杂参数拆成 argv 元素。 |
| 安装被拒 `APP_DOCKER_UNAVAILABLE` | 应用声明了 `docker` 权限，但宿主机缺少 `docker` 组，或 `/var/run/docker.sock` 不存在/不是 socket | 确认已安装并启动 Docker，`docker` 组存在且 `/var/run/docker.sock` 可达后重试。 |
| 安装被拒 `APP_ROOT_UNAVAILABLE` | 应用声明了 `root` 权限，但宿主机 `/dev/net/tun` 不可打开或当前进程无法创建 TUN 设备（非 root 且无 `CAP_NET_ADMIN`） | 确认内核加载 `tun` 模块、`/dev/net/tun` 存在，并以 root/具备 `CAP_NET_ADMIN` 的身份运行 ffos 后再重试安装。 |
| `ffos:notify`/`setTitle` 无效 | 未带 `v: 1`，或 `appId` 与 manifest id 不一致 | 按第 4 节格式发送消息。 |
| 普通用户看不到应用 | 未授权 | 管理员在应用中心“允许用户”填写用户 ID。 |
