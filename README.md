# ffos

ffos 是一个面向 Linux 设备的 Web 管理桌面：单个二进制程序，用浏览器访问，提供文件管理、设备管理、资源管理器、应用中心、系统设置等内置应用，还可以安装独立的 `.opkg` 应用来扩展功能。

- **单二进制**：Go 后端内嵌 Vue 3 前端，部署时只需一个可执行文件、一份配置和一个 systemd 单元。
- **开箱即用的管理功能**：文件、磁盘与网络、系统资源、用户与权限都在浏览器里完成。
- **可扩展**：应用以 `.opkg` 包安装，纯静态应用直接托管，带服务的应用由 systemd 以专用非特权用户运行。
- **有准入控制**：安装应用需要平台方签发的 Ed25519 授权 key。

适用环境：Ubuntu 22.04 / 24.04 LTS（amd64 / arm64，需要 systemd）。

> ffos 服务以 root 运行（磁盘挂载、网络配置、为应用创建专用用户和管理 systemd 单元都需要特权）。请只在内网使用，或配置 TLS 后再对外暴露管理端口。

## 内置应用

| 应用 | 功能 |
| --- | --- |
| 文件管理 | 浏览、上传、下载、搜索、新建目录、重命名、复制、移动、删除。只能访问 `<data_root>/files` 这一个固定空间，管理员按用户授予读写或只读权限 |
| 设备管理 | 查看系统信息、磁盘与挂载点、网络接口、传感器与外设；管理员可以挂载/卸载磁盘、修改网络配置 |
| 资源管理器 | 实时查看 CPU、内存、网络、磁盘的使用情况与每块磁盘的繁忙程度、1/5/15 分钟负载，以及每个进程的 CPU、内存、磁盘读写速率；各子标签曲线支持实时（3 秒轮询 60 点）与 1 小时 / 6 小时 / 24 小时 / 7 天历史切换；后台每 2 秒采样并保存 1 分钟聚合历史。进程列表仅管理员可见 |
| 应用中心 | 上传安装 `.opkg` 应用，启停、重启、卸载服务应用，查看应用日志 |
| 系统设置 | 用户管理、文件空间授权、资源管理器监控设置；普通用户在这里修改自己的密码 |

## 环境要求

- 构建机：Go 1.22 及以上、Node.js 18 及以上（含 npm）、make。
- 目标设备：Ubuntu 22.04 / 24.04 LTS，systemd。

## 快速开始

### 1. 构建

在仓库根目录执行：

```bash
make web-install   # 仅第一次需要：安装前端依赖
make build         # 产物：build/ffos（会先构建前端，再编译进二进制）
```

交叉编译其他架构：

```bash
make build-linux-amd64   # 产物：build/ffos-linux-amd64
make build-linux-arm64   # 产物：build/ffos-linux-arm64
```

### 2. 本机试跑

不部署到设备也可以先在本机看一眼效果（设备挂载、网络配置和服务应用相关功能需要 root 与 systemd）：

```bash
mkdir -p build/local
printf 'listen_addr = "127.0.0.1:8080"\ndata_root = "%s/build/local"\n' "$PWD" > build/local/config.toml
build/ffos serve --config build/local/config.toml
```

要在本机试装 `.opkg` 应用，还需按下文「[配置应用授权公钥](#配置应用授权公钥安装-opkg-应用前必做)」把 `app_public_key` 追加到 `build/local/config.toml` 后重启。

打开 <http://127.0.0.1:8080>，按页面提示填写初始化码创建第一个管理员账号（数据库和初始化码在 `data_root` 下的 `data/` 目录里）：

```bash
cat build/local/data/setup-token
```

### 3. 部署到设备

把 `build/ffos`（或对应架构的交叉编译产物）和 `deploy/` 目录下的两个示例文件复制到设备上的同一个目录，在这个目录里执行：

```bash
# 系统用户与目录
sudo useradd --system --no-create-home --shell /usr/sbin/nologin ffos || true
sudo install -d -m 0755 -o root -g root /etc/ffos
sudo install -d -m 0755 -o root -g root /userdata/ff_os /userdata/ff_os/data
sudo install -d -m 0755 -o root -g root /userdata/ff_os/apps /userdata/ff_os/files
sudo install -d -m 0755 -o root -g root /run/ff_os

# 二进制、配置与 systemd 服务
sudo install -m 0755 ffos /usr/bin/ffos
sudo install -m 0644 config.toml.example /etc/ffos/config.toml
sudo install -m 0644 ffos.service.example /etc/systemd/system/ffos.service
sudo systemctl daemon-reload
sudo systemctl enable --now ffos
sudo systemctl status ffos --no-pager
```

按需编辑 `/etc/ffos/config.toml`（监听地址、数据目录、TLS、应用授权公钥等，字段说明见文件内注释），修改后执行 `sudo systemctl restart ffos`。查看日志用 `sudo journalctl -u ffos -f`。

默认路径：

| 路径 | 内容 |
| --- | --- |
| `/etc/ffos/config.toml` | 启动配置 |
| `/userdata/ff_os/data` | SQLite 数据库、初始化码、应用数据 |
| `/userdata/ff_os/apps` | 已安装应用的文件 |
| `/userdata/ff_os/files` | 文件管理使用的固定空间 |
| `/run/ff_os` | 应用运行时目录（Unix socket），重启后清空 |

#### 配置应用授权公钥（安装 `.opkg` 应用前必做）

> 本机试跑要试装 `.opkg` 应用也走这一节，把公钥写进 `build/local/config.toml` 即可。

ffos 用 Ed25519 离线验签控制应用安装准入：平台方离线保管**私钥**，ffos 配置里只放**公钥** `app_public_key`。未配置时服务仍可启动，但安装应用会返回 403 `APP_KEY_UNCONFIGURED`。

1. 构建应用开发 CLI：

   ```bash
   make ffos-app        # 产物：build/ffos-app
   ```

2. 在平台方离线机器生成平台密钥对（只需一次；已有密钥时不重复生成）：

   ```bash
   build/ffos-app keygen --private ~/ffos-platform.key --public ~/ffos-platform.pub
   # 终端输出类似：app_public_key = "<标准 Base64 编码的 32 字节 Ed25519 公钥>"
   ```

   - `ffos-platform.key`：PKCS#8 PEM 私钥（权限 0600），必须离线备份保管，**严禁**提交 git、放进应用工程或发给应用开发者；
   - `ffos-platform.pub`：公钥文件（权限 0644，内容即 Base64 公钥字符串）；
   - 命令拒绝覆盖已存在的同名文件；`--private` 与 `--public` 不能是同一路径。

3. 把 `keygen` 打印的 `app_public_key = "..."` 一行写入配置文件：

   - 部署到设备：追加到 `/etc/ffos/config.toml`，执行 `sudo systemctl restart ffos`；
   - 本机试跑：追加到 `build/local/config.toml`，重启 `build/ffos serve`。

   非空值必须是合法 Base64 且解码为 32 字节，否则 ffos 启动失败。

4. 之后给应用签发 `app-key.json` 时也用同一把私钥，例如：

   ```bash
   build/ffos-app sign --key ~/ffos-platform.key --id com.example.myapp --name "My App" --permissions root --out ~/ffos-keys
   ```

   签发规则、`--out`/`--manifest` 用法与故障排查见 [部署说明 5.1 节](docs/deploy.md#51-应用安装授权公钥app_public_key) 和 [独立应用工程与 ffos-app CLI](docs/app-dev/independent-project.md#44-应用授权-key-流程)。

### 4. 初始化管理员

首次启动时 ffos 会生成一个一次性初始化码，保存在 `<data_root>/data/setup-token`。两种方式任选其一：

- **浏览器**：访问 `http://<设备地址>:8080`，填写初始化码并创建管理员。
- **命令行**：

  ```bash
  sudo /usr/bin/ffos init-admin --config /etc/ffos/config.toml --username admin
  # 密码从标准输入读取一行，至少 8 位
  ```

初始化完成后用管理员账号登录桌面。

完整的部署说明（目录权限、`/run` 的 tmpfiles 配置、TLS、升级、卸载）见 [docs/deploy.md](docs/deploy.md)。

## 按需裁剪内置应用

资源紧张的设备不需要全部内置应用时，可以在构建时只带上需要的几个。用菜单选择：

```bash
make menuconfig      # 勾选要编入的内置应用，保存到仓库根的 .config（不入库）
make build           # 按 .config 裁剪；开头会打印本次带了哪些应用、选择来自哪里
make config-show     # 查看当前的选择与来源
```

也可以在命令行直接指定，临时覆盖菜单里的选择：

```bash
make build APPS=files,settings OUTPUT=build/ffos-files-settings
```

选择的优先级是命令行 `APPS` > `.config` > 默认全部；既没有 `.config` 也不传 `APPS` 时包含全部内置应用。`APPS` 是逗号分隔的应用 ID：

| 应用 ID | 应用 |
| --- | --- |
| `files` | 文件管理 |
| `devices` | 设备管理 |
| `resource-manager` | 资源管理器 |
| `apps` | 应用中心 |
| `settings` | 系统设置 |

几点注意：

- 被裁掉的应用没有桌面入口，后端接口返回 404，也不启动它的后台任务；登录、初始化和修改密码不受影响。应用 ID 写错时构建会直接失败，并列出全部合法 ID。
- 想恢复默认全部：删除 `.config`，或在菜单里全部勾选。
- 新增或修改内置应用之后，执行 `make olddefconfig` 把 `.config` 补全，或者直接重新打开菜单。
- 裁剪构建会改写入库的 `web/dist`，提交代码前用 `make web-build APPS=all` 恢复为全量产物。
- 想验证这一功能是否正常，运行 `make test-kconfig`（全部通过时输出 `FFOS_KCONFIG_OK`）和 `make test-build-selection`（输出 `FFOS_BUILD_SELECTION_OK`）。
- 新增一个内置应用时，在仓库根的 `Kconfig` 里加一段、在 `internal/internalapps/apps.json` 里加一条。存在 `.config` 时构建（`make build`）会检查两处是否一致，不一致就失败；没有 `.config` 时用 `make test-kconfig` 或 `make config-show` 也可以检查（`config-show` 任何时候都会校验两处一致）。

各应用被裁掉后的具体影响见 [部署说明](docs/deploy.md) 的「按内部应用裁剪构建」一节。

## 本地开发与测试

| 命令 | 作用 |
| --- | --- |
| `make web-install` | 安装前端依赖 |
| `make web-build` | 构建前端到 `web/dist` |
| `make web-test` | 运行前端单元测试 |
| `make test` | 运行 Go 单元测试 |
| `make vet` | Go 静态检查 |
| `make menuconfig` | 用菜单选择要编入的内置应用，保存到不入库的 `.config` |
| `make config-show` | 查看当前的内置应用选择与来源 |
| `make build` | 构建本机 ffos 到 `build/ffos`；不带 `APPS` 时按 `.config` 裁剪 |
| `make build-linux-amd64` / `make build-linux-arm64` | 交叉编译 |
| `make ffos-app` | 构建应用开发 CLI 到 `build/ffos-app` |
| `make examples` | 编译示例服务应用 |
| `make test-integration` | 端到端集成冒烟（没有 root 与 systemd 时自动跳过相关检查） |
| `make test-build-selection` | 端到端验证内置应用裁剪构建（会多次重建 `web/dist`，结束时恢复为全量） |
| `make test-kconfig` | 构建配置的单元测试、端到端验证与菜单自动验证（会重建 `web/dist`，结束时恢复为全量） |
| `make measure` | 测量二进制大小与进程内存 |

全部通过时 `make test-integration` 输出 `FFOS_SMOKE_OK`。构建产物和本地运行数据统一放在 `build/` 目录（已被 git 忽略）。

想在干净的系统（root + systemd）里验证完整流程，见 [QEMU 集成冒烟说明](tests/qemu/README.md)。

## 安装与开发应用

应用是一个 tar.gz 包（扩展名 `.opkg`），包根包含 `manifest.json` 和平台方签发的授权文件 `app-key.json`。

- **纯静态应用**：ffos 直接把包里的 `ui/` 目录托管在 `/apps/<id>/`。
- **带服务的应用**：ffos 为它创建 systemd 单元和专用非特权用户，并把 `/apps/<id>/*` 反向代理到应用自己的服务。

安装方式：管理员登录桌面，打开「应用中心」，上传 `.opkg` 文件。ffos 需要先在配置里设置 `app_public_key`（生成与配置方法见上文[配置应用授权公钥](#配置应用授权公钥安装-opkg-应用前必做)），否则会拒绝安装。

开发一个新应用：

```bash
make ffos-app        # 构建应用开发 CLI
build/ffos-app init ~/my-ffos-app --id com.example.myapp --name "My App"
build/ffos-app dev ~/my-ffos-app      # 在本机模拟 ffos 网关，调试应用
build/ffos-app validate ~/my-ffos-app # 校验应用目录
build/ffos-app pack ~/my-ffos-app ~/my-ffos-app.opkg
```

生成的工程不依赖 ffos 源码，可以单独构建和发布。也可以直接复制 [app-template/](app-template/README.md) 作为起点。

参考文档与示例：

- [应用开发指南](docs/app-dev/guide.md)：`manifest.json` 字段、运行契约、Host Bridge（与桌面宿主交互）、打包与调试。
- [独立应用工程与 ffos-app CLI](docs/app-dev/independent-project.md)：工程结构、CLI 子命令、授权 key 的签发流程。
- 示例应用：[examples/apps/](examples/apps/) 里的静态示例与服务示例；[apps/ssh-terminal/](apps/ssh-terminal/README.md) 是一个完整的独立应用。

## 目录结构

```text
ffos/
├─ cmd/             # 命令行入口：ffos（主服务）、ffos-app（应用开发 CLI）
├─ internal/        # Go 后端：配置、存储、认证、审计、HTTP API、文件、监控、应用管理、网关等
├─ web/             # Vue 3 前端，构建产物 web/dist 内嵌进二进制
├─ app-template/    # 独立应用工程模板
├─ apps/            # 独立应用示例工程
├─ examples/apps/   # 静态与服务示例应用
├─ deploy/          # 配置文件与 systemd 单元示例
├─ scripts/         # 打包与资源测量脚本
├─ tests/           # 集成冒烟与 QEMU 测试
├─ tools/           # 文档工具
├─ docs/            # 部署、应用开发与开发文档
└─ Makefile
```

## 文档

- [部署说明](docs/deploy.md)
- [应用开发指南](docs/app-dev/guide.md)、[独立应用工程与 ffos-app CLI](docs/app-dev/independent-project.md)、[manifest schema](docs/app-dev/manifest.schema.json)
- [开发文档](docs/开发文档/index.md)：需求、详细设计、任务与测试记录
