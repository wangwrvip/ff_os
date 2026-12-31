# ffos 手工部署说明（第一版）

适用系统：Ubuntu 22.04 / 24.04 LTS（amd64 / arm64，需 systemd）。第一版为手工部署：交付单二进制 `ffos`、示例配置与 systemd 单元，不提供 `.deb` 与自动升级/迁移。

> 说明：`ffos.service` 第一版以 root 运行（设备挂载/卸载、网络配置、创建应用专用用户与 `systemctl` 管理均需要特权）；请仅在内网或启用 TLS 后暴露管理端口。

## 1. 准备系统用户与目录

```bash
# 创建系统用户（兼容既有部署；ffos 服务本身按设计以 root 运行）
sudo useradd --system --no-create-home --shell /usr/sbin/nologin ffos || true

sudo install -d -m 0755 -o root -g root /etc/ffos
# 所有持久化数据默认放在 /userdata/ff_os 下：
#   /userdata/ff_os/data（SQLite、setup-token、审计/历史、应用数据）
#   /userdata/ff_os/apps（已安装应用文件）
#   /userdata/ff_os/files（文件管理唯一固定文件空间；ffos 启动时自动创建为 0755 root:root）
# 服务应用专用非特权用户需要穿越这些父目录到达自己的目录，因此根目录与 data 目录使用 0755 root:root；
# 每个应用自身的 data/apps/<id> 目录由 ffos 以 0700 + 专用用户创建，互不可读。
sudo install -d -m 0755 -o root -g root /userdata/ff_os /userdata/ff_os/data
sudo install -d -m 0755 -o root -g root /userdata/ff_os/apps /userdata/ff_os/files
sudo install -d -m 0755 -o root -g root /run/ff_os

# /run 为临时目录，重启后需重建 /run/ff_os；可交给 systemd-tmpfiles：
sudo tee /etc/tmpfiles.d/ffos.conf >/dev/null <<'EOF'
d /run/ff_os 0755 root root -
EOF
```

## 2. 安装二进制

从仓库 `build/` 选择对应架构的产物（或本机构建）：

```bash
# 本机架构构建（需要 Go 与 Node 构建前端）
make build

# 或使用交叉编译产物：
#   build/ffos-linux-amd64
#   build/ffos-linux-arm64
sudo install -m 0755 build/ffos /usr/bin/ffos
/usr/bin/ffos version
```

## 2.1 按内部应用裁剪构建（可选）

资源紧张的设备不需要全部内置应用时，可以在构建时只带上需要的几个。有三种做法，优先级从高到低：命令行 `APPS=…`（临时覆盖）；仓库根的 `.config`（用 `make menuconfig` 保存，不入库）；都不设置时包含全部内置应用。

| 应用 ID | 应用 | 被裁掉之后的影响 |
| --- | --- | --- |
| `files` | 文件管理 | 没有文件管理入口与文件接口；启动时不再创建 `<data_root>/files`；系统设置里的「文件空间」「用户授权」页签随之隐藏 |
| `devices` | 设备管理 | 没有设备管理入口；磁盘挂载、网络配置等接口不再提供 |
| `resource-manager` | 资源管理器 | 没有资源管理器入口，资源管理器接口（summary/processes/history）不再提供；不启动采样与历史清理；系统设置里的「监控设置」页签随之隐藏 |
| `apps` | 应用中心 | 没有应用中心与 `/apps/` 网关，不能安装和管理应用。已安装的服务应用按 systemd 自身的状态继续运行或自启，ffos 不会停止或禁用它们；换回带 `apps` 的版本即可恢复管理 |
| `settings` | 系统设置 | 没有系统设置入口（界面上无法修改密码，但改密接口仍可用）；没有用户管理与审计查询接口 |

```bash
# 用菜单选择：勾选后保存到仓库根的 .config；之后 make build 不带参数就按它裁剪
make menuconfig
make config-show     # 查看当前的选择与来源

# 或者在命令行直接指定（覆盖 .config）；OUTPUT 指定产物路径，不覆盖 build/ffos
make build APPS=files,settings OUTPUT=build/ffos-files-settings

# 交叉编译同样支持 APPS，输出名固定为 build/ffos-linux-amd64 / build/ffos-linux-arm64；
# 需要保留全量版本时请先把产物另存
make build-linux-arm64 APPS=files,settings
```

规则与注意事项：

- `APPS` 的写法：逗号分隔的应用 ID，`files, settings` 这样的空格会被忽略；`all` 与不写等效。出现空项、未知 ID 或重复 ID 时构建直接失败；未知或重复的 ID 会在错误信息里列出全部合法 ID。`APPS` 与 `OUTPUT` 只认命令行传入，不读取 shell 环境变量。合法 ID 以仓库根的 `Kconfig` 与 `internal/internalapps/apps.json` 为准，两处必须一致：存在 `.config` 时 `make build` 会检查并在一处漏改时失败；没有 `.config` 时用 `make test-kconfig` 或 `make config-show` 检查（`config-show` 总是先校验两处一致）。
- `.config`（菜单保存的选择）：每个内置应用一行。在菜单里把应用全部取消是不允许的，构建会报错并提示至少选一个。`.config` 损坏，或里面引用了已经不存在的应用时，构建同样报错，不会被静默忽略。升级后旧的 `.config` 缺少新增应用的条目时，新应用按默认值编入；`make olddefconfig` 可以把 `.config` 补全。删除 `.config` 即恢复默认全部。
- `make menuconfig` 需要 python3 带 curses 模块和 ncurses 运行库（Ubuntu 上默认自带）；`make build` 读取 `.config` 只需要 python3。
- 被裁掉的应用没有桌面入口，后端接口返回 404，也不启动它的后台任务。初始化、登录、本人改密与审计日志不受影响。
- 带了 `resource-manager` 而没带 `settings` 时：采样间隔与历史保留期沿用数据库里已保存的值，没有保存过时用默认值（2 秒、7 天），运行期间没有调整入口。
- 换成裁剪版本时，数据库里被裁应用的数据（例如已安装应用的记录、文件授权）都会保留，换回包含该应用的版本即可继续使用。
- **`web/dist` 是入库文件**：裁剪构建会改写它。提交代码前执行 `make web-build APPS=all` 恢复为全量产物（有 `.config` 时单独执行 `make web-build` 仍会按它裁剪）；两个验证脚本成功结束时自动恢复，中途失败则保留现场。
- 前端与后端携带的应用是在构建时一起确定的。绕过 `make build`、直接用 `go build` 编译，可能得到前后端不一致的二进制；这种二进制启动时会拒绝运行，并提示重新执行 `make build`。

验证裁剪功能：

```bash
make test-kconfig           # 配置读取、来源优先级、菜单自动验证；通过时输出 FFOS_KCONFIG_OK
make test-build-selection   # 裁剪构建本身；通过时输出 FFOS_BUILD_SELECTION_OK
```

这两个脚本以及集成冒烟、QEMU、资源测量都会忽略你本地的 `.config`，始终按默认全量构建。新增一个内置应用时：在仓库根的 `Kconfig` 里加一段（名称、标题、说明、默认值），在 `internal/internalapps/apps.json` 里加一条（图标、视图、窗口尺寸），再编写功能本身；测试和验证脚本里不需要逐处修改。

## 3. 配置

```bash
sudo install -m 0644 deploy/config.toml.example /etc/ffos/config.toml
sudo editor /etc/ffos/config.toml
```

常用字段：

- `listen_addr`：监听地址，默认 `0.0.0.0:8080`；仅本机反代可改为 `127.0.0.1:8080`。
- `data_root`：持久化数据根目录，默认 `/userdata/ff_os`；SQLite/`setup-token`/应用数据放 `<data_root>/data`，已安装应用文件放 `<data_root>/apps`，文件管理固定根为 `<data_root>/files`（不提供任意宿主机路径根配置，历史任意根记录会在启动时清理）。
- `data_dir` / `apps_dir`：可选显式覆盖派生目录（默认 `<data_root>/data`、`<data_root>/apps`）。
- `run_dir`：应用运行时目录（Unix socket 等），默认 `/run/ff_os`。
- `app_public_key`：应用安装授权校验使用的平台 Ed25519 公钥（标准 Base64 编码的 32 字节原始公钥）。可留空启动，但此时安装应用会返回 403 `APP_KEY_UNCONFIGURED`；非空但 Base64/长度非法时 ffos 启动失败。配置方式见 5.1 节。
- `tls_cert` / `tls_key`：可选，启用 HTTPS 时必须成对配置。
- `log_level`：`debug` / `info` / `warn` / `error`。

## 4. 安装并启动 systemd 服务

```bash
sudo install -m 0644 deploy/ffos.service.example /etc/systemd/system/ffos.service
sudo systemctl daemon-reload
sudo systemctl enable --now ffos
sudo systemctl status ffos --no-pager
```

查看日志：

```bash
sudo journalctl -u ffos -f
```

## 5. 初始化管理员

首次启动且数据库无用户时，ffos 生成一次性初始化码到 `<data_root>/data/setup-token`（默认 `/userdata/ff_os/data/setup-token`，root 可读），删除前一直有效。两种初始化方式任选其一：

1. **浏览器向导**：访问 `http://<服务器地址>:8080`，按页面提示填写 `/userdata/ff_os/data/setup-token` 内容创建管理员；初始化成功后 token 自动删除。
2. **命令行**：

```bash
sudo cat /userdata/ff_os/data/setup-token   # 若走浏览器向导则需要
sudo /usr/bin/ffos init-admin --config /etc/ffos/config.toml --username admin
# 密码从 stdin 读取一行（至少 8 位）；也可使用 --password 参数（注意 shell 历史泄露）
```

验证：

```bash
curl -sS http://127.0.0.1:8080/api/v1/setup/status
# 初始化前：{"needsSetup":true}；初始化后：{"needsSetup":false}
```

## 5.1 应用安装授权公钥（app_public_key）

ffos 使用 Ed25519 离线验签控制应用安装准入：平台方离线保管私钥，ffos 只内置公钥；应用包根必须带有与 `manifest.id + manifest.name + manifest.permissions` 绑定的 `app-key.json`（新签发的 key 为 `schemaVersion: 2`，权限纳入签名原文；历史 `schemaVersion: 1` key 仅对无权限 manifest 兼容有效）。

1. 在平台方离线机器生成平台密钥对（只需一次，使用与目标架构匹配的 `ffos-app`）：

   ```bash
   build/ffos-app keygen --private /root/ffos-platform.key --public /root/ffos-platform.pub
   ```

   - `ffos-platform.key` 为 PKCS#8 PEM 私钥（0600），必须离线备份保管，**不得**提交 git、放进应用工程或发给开发者；
   - 命令输出的 `app_public_key = "..."` 行可直接追加到 ffos 的 `/etc/ffos/config.toml`，然后重启 ffos；
   - 命令拒绝覆盖已存在的同名密钥文件；`ffos-platform.pub` 的内容即标准 Base64 公钥字符串。
2. 开发者提交应用 `manifest.json` 的 `id`、`name` 与 `permissions` 申请授权；平台方直接填 id/name/permissions，一条命令签发并交付 `app-key.json`（无需应用目录或 manifest 文件）：

   ```bash
   build/ffos-app sign --key /root/ffos-platform.key \
     --id <manifest.id> --name "<manifest.name>" --permissions root --out /root/ffos-platform
   ```

   `--out` 传目录时输出到 `<目录>/<appId>/app-key.json`（如 `/root/ffos-platform/<manifest.id>/app-key.json`），目录不存在会自动递归创建；`--out` 以 `.json` 结尾时按具体文件路径处理（兼容旧命令），省略时默认当前目录 `app-key.json`。`--permissions` 为逗号分隔的授权权限列表（空表示无特权权限）；命令同时把公开授权记录追加/更新到平台授权列表 `app-key-list.json`（默认在平台私钥同目录，可用 `--list` 指定；记录 `appId/appName/permissions/alg/keyFile/authorizedAt/signature`，同一 `appId+appName` 原地更新）；`--manifest <manifest.json>` 模式仍兼容（从 manifest 读取 `permissions`）。

3. 开发者将 `app-key.json` 放在应用工程根目录后打包（`scripts/pack-app.sh`、`ffos-app pack` 或 `make pack` 会原样打入 `.opkg` 包根）；管理员上传安装时 ffos 离线验签。

规则与故障排查：

- 同一 `id/name/permissions` 的 `version` 升级沿用原 key；修改 `id`、`name` 或 `permissions` 需重新申请签发。
- 未携带/损坏/签名错误/`id`/`name`/`permissions` 绑定不匹配（含在无权限 key 下篡改 manifest 增加 `permissions`，或用旧 v1 key 安装声明权限的应用）返回 403 `APP_KEY_INVALID`，不创建安装目录、专用用户、unit 或数据库记录。
- 未配置 `app_public_key` 时 ffos 仍可启动，但安装返回 403 `APP_KEY_UNCONFIGURED`；检查 `/etc/ffos/config.toml` 是否写入了 `keygen` 输出的配置行并已重启。
- 启用授权前已安装的应用不被追溯，可继续列出/运行；卸载后重装或新设备安装必须携带有效 `app-key.json`。
- 授权只防未申请应用被安装，不对应用包内容做防篡改签名。

## 6. 安装示例应用（可选）

示例源码不预置 `app-key.json`；先用 5.1 节的平台私钥为示例 manifest 签发再打包（复制到 `build/` 下以免污染源码目录）：

```bash
# 纯静态示例
mkdir -p build/app-src
cp -R examples/apps/static-hello build/app-src/static-hello
build/ffos-app sign --key /root/ffos-platform.key --id com.example.static-hello --name "静态示例" --out build/keys
cp build/keys/com.example.static-hello/app-key.json build/app-src/static-hello/app-key.json
scripts/pack-app.sh build/app-src/static-hello build/static-hello.opkg

# 带服务示例（需先编译 bin/server）
make examples
cp -R examples/apps/service-demo build/app-src/service-demo
build/ffos-app sign --key /root/ffos-platform.key --id com.example.service-demo --name "服务示例" --out build/keys
cp build/keys/com.example.service-demo/app-key.json build/app-src/service-demo/app-key.json
scripts/pack-app.sh build/app-src/service-demo build/service-demo.opkg
```

管理员登录桌面 → “应用中心” → “安装应用（.opkg）” 上传；ffos 先校验 `app-key.json` 授权，再创建安装目录/专用用户/systemd 单元（`/etc/systemd/system/ffos-app-<id>.service`，用户 `ffos-app-<id前缀15位>-<sha256前6位>`）并启动，通过 `/apps/<id>/` 统一网关访问。

## 7. 升级

第一版没有自动数据库/配置迁移；升级前先备份：

```bash
sudo systemctl stop ffos
sudo cp -a /userdata/ff_os/data/ffos.db /userdata/ff_os/data/ffos.db.bak-$(date +%Y%m%d%H%M%S)
sudo install -m 0755 <新版本 ffos 二进制> /usr/bin/ffos
sudo systemctl start ffos
sudo systemctl status ffos --no-pager
```

- 配置 `/etc/ffos/config.toml` 与数据根目录 `/userdata/ff_os` 保留；启动时 SQLite 自动执行当前版本内置迁移。
- 若升级失败需回滚：停止服务，恢复旧二进制与 `ffos.db` 备份后重启。
- 升级/重启前建议先在应用中心确认服务应用状态，重启后检查 `systemctl status ffos-app-*`。

## 8. 卸载

```bash
# 1) 停止并禁用主服务
sudo systemctl disable --now ffos

# 2) 若安装过服务应用，先通过应用中心卸载，或手工清理：
#    systemctl disable --now ffos-app-<id>
#    rm -f /etc/systemd/system/ffos-app-<id>.service
#    rm -rf /userdata/ff_os/apps/<id> /userdata/ff_os/data/apps/<id> /run/ff_os/apps/<id>
#    userdel ffos-app-<id前缀15位>-<sha256前6位> 2>/dev/null || true

# 3) 移除主服务与文件
sudo rm -f /etc/systemd/system/ffos.service
sudo systemctl daemon-reload
sudo rm -f /usr/bin/ffos
sudo rm -rf /etc/ffos /run/ff_os
# 数据目录按需保留或删除（含数据库、审计日志与应用数据）：
# sudo rm -rf /userdata/ff_os
sudo userdel ffos 2>/dev/null || true
```

## 9. 测试/开发用环境变量

以下环境变量只用于集成测试或本地开发隔离（生产部署不要设置，使用默认系统路径）：

| 变量 | 作用 | 默认值 |
| --- | --- | --- |
| `FFOS_APPS_DIR` | 应用安装目录 | `<data_root>/apps`（默认 `/userdata/ff_os/apps`） |
| `FFOS_RUN_DIR` | 应用运行目录（Unix socket 等） | `/run/ff_os` |
| `FFOS_UNIT_DIR` | 应用 systemd 单元目录 | `/etc/systemd/system` |

集成冒烟脚本见 `tests/integration/run.sh`，QEMU 冒烟见 `tests/qemu/README.md`，资源测量见 `scripts/measure-resources.sh`。
