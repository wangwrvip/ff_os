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

## 6. 安装示例应用（可选）

```bash
# 纯静态示例
scripts/pack-app.sh examples/apps/static-hello build/static-hello.opkg

# 带服务示例（需先编译 bin/server）
make examples
scripts/pack-app.sh examples/apps/service-demo build/service-demo.opkg
```

管理员登录桌面 → “应用中心” → “安装应用（.opkg）” 上传；服务应用会生成 `/etc/systemd/system/ffos-app-<id>.service` 与专用用户 `ffos-app-<id前缀15位>-<sha256前6位>`，通过 `/apps/<id>/` 统一网关访问。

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
