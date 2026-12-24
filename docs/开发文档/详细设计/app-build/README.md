# app-build 模块详细设计

更新日期：2026-12-23

## 模块概述

app-build 负责 ffos 内置（内部）应用的清单与构建期裁剪。一份机器可读的清单 `internal/internalapps/apps.json` 同时供 Go 后端与 Vite 前端使用；构建时通过 `APPS` 参数选出要携带的内部应用，前端只打包选中应用的视图，后端只注册并启动选中应用的路由、服务与后台任务。不传参数时包含全部内部应用，行为与引入本模块之前一致。

完整的需求背景、方案比较与非目标见 `docs/superpowers/specs/2026-12-23-ffos-internal-app-build-design.md`，需求卡见 `需求分析/REQ-006-internal-app-build.md`。

## 职责与边界

负责：

- 内部应用清单的读取、校验与只读访问。
- 应用选择串的解析与报错（构建期与启动期共用同一规则）。
- Makefile 构建参数到前后端的传递。
- 后端路由按应用分组注册、服务按需构造。
- `ffos serve` 启动时的选择校验、前后端一致性自检、后台组件按选择装配。
- 前端虚拟模块的生成与选择标记文件的输出。

不负责：

- 各内置应用自身的功能与接口（见 `详细设计/ffos/README.md`）。
- `.opkg` 独立应用的安装、运行与授权（见 `详细设计/app-sdk/README.md`、`详细设计/app-auth/README.md`）。
- 把未选应用的 Go 模块源码从二进制中剔除：本期不做 build tags，未选应用的 Go 包仍被编译进二进制，只是不注册路由、不构造服务、不启动后台任务。
- 运行时按配置开关应用。

## 接口定义

### 内部应用清单与选择（Go，`internal/internalapps`）

```text
[]App Apps()
  参数：无
  返回：清单条目的只读副本（每次返回新切片），顺序与 apps.json 一致
  错误码：无（清单在包初始化时校验，损坏即 panic，属于编程错误）

Set All()
  参数：无
  返回：包含清单中全部应用 ID 的集合
  错误码：无

bool ValidID(string id)
  参数：id — 待检查的应用 ID，可以为空
  返回：id 是否为清单中的合法应用 ID
  错误码：无

Set, error ParseSelection(string spec)
  参数：spec — 选择串；空串（或仅空白）与 "all" 表示全部；否则为逗号分隔的应用 ID，两端空白忽略
  返回：已启用应用的集合；出错时为 nil
  错误码：错误信息以 "internal apps selection: " 开头——空项为 empty item；未知 ID 为 unknown app "<id>" (valid: <全部合法 ID>)；重复 ID 为 duplicate app "<id>" (valid: <全部合法 ID>)

Set, error BuildSelection()
  参数：无
  返回：按包级变量 compileSelection 解析出的集合，等于 ParseSelection(compileSelection)
  错误码：同 ParseSelection；compileSelection 由构建命令的 -ldflags "-X ffos/internal/internalapps.compileSelection=<选择串>" 注入，未注入时为空串（全部）

bool (Set) Enabled(string id)
  参数：id — 应用 ID，可以为空
  返回：id 是否在集合中；nil 或空集合对任何 ID 都返回 false
  错误码：无

[]string (Set) IDs()
  参数：无
  返回：集合中的 ID，按清单顺序排列（与选择串的书写顺序无关）
  错误码：无

[]string, error ParseSelectionFile([]byte data)
  参数：data — 选择标记文件 ffos-internal-apps.json 的内容
  返回：标记文件中的应用 ID（保持文件中的顺序）；出错时为 nil
  错误码：错误信息以 "internal apps selection file: " 开头——JSON 非法、存在未知字段、apps 为空数组、含非法 ID、含重复 ID
```

### HTTP 服务选项（Go，`internal/httpapi`）

```text
ServerOption WithInternalApps(Set set)
  参数：set — 编译期启用的内部应用集合；传 nil 时忽略，保持默认的全量
  返回：注入到 NewServer 的选项
  错误码：无
  注意：未传该选项时 NewServer 等于全量；各应用的服务只在应用启用且未被其它选项注入时才构造
```

### 启动入口（Go，`cmd/ffos`，包内未导出）

```text
*serveComponents, error startComponents(context.Context ctx, config.Config cfg, *sql.DB db, Set selection)
  用途：按选择创建并启动后台组件（metrics 采集与历史清理协程、apps 管理器、files 固定根初始化）
  返回：已创建的组件；未启用的应用对应字段为 nil。组件的 serverOptions() 固定带上应用选择，
        httpapi.NewServer 据此只注册启用应用的路由
  错误码：files 启用但固定根初始化失败时返回 ensure files root 错误

error checkSelectionConsistency(fs.FS assets, Set selection)
  用途：比较嵌入前端的选择标记与编译期选择
  返回：一致、或产物中没有标记文件时返回 nil
  错误码：标记文件读取或解析失败；两侧应用 ID 列表不一致（提示重新执行 make build）
```

### 前端构建插件（TypeScript，`web/build/internal-apps.ts`）

```text
InternalApp[] loadManifest(string repoRoot)
  参数：repoRoot — 仓库根目录的绝对路径
  返回：清单条目，顺序与 apps.json 一致
  错误码：抛出 Error，信息以 "internal apps manifest: " 开头——文件无法读取、JSON 非法、存在未知字段、字段类型或取值不合法、id 重复或不合法、view 不在 web/ 下或文件不存在

string[] parseSelection(string | undefined spec, InternalApp[] manifest)
  参数：spec — 环境变量 FFOS_APPS 的值，undefined 表示未设置；manifest — loadManifest 的结果
  返回：启用的应用 ID，按清单顺序
  错误码：抛出 Error，规则与错误文案同 Go 的 ParseSelection

string renderVirtualModule(InternalApp[] manifest, string[] enabledIds, string repoRoot)
  参数：manifest — 清单；enabledIds — 启用的应用 ID；repoRoot — 仓库根目录
  返回：虚拟模块 virtual:ffos-internal-apps 的 JavaScript 源码
  错误码：无

Plugin ffosInternalAppsPlugin({ string repoRoot, Record<string, string | undefined> env })
  用途：Vite 插件。configResolved 阶段读取清单并解析 FFOS_APPS（非法即抛错，此时尚未清空输出目录）；
        resolveId/load 提供虚拟模块；generateBundle 在产物根写入 ffos-internal-apps.json
  参数：env — 环境变量来源，默认 process.env；其中 VITEST 为 "true" 时忽略 FFOS_APPS，始终按全量处理
  错误码：FFOS_APPS 非法时在 configResolved 抛错，构建失败
```

### 虚拟模块与注册表（TypeScript，`web/src`）

```text
virtual:ffos-internal-apps 模块导出
  BUILTIN_APPS: AppDef[]               本次构建启用的内置应用，元数据取自清单，顺序与清单一致
  ENABLED_INTERNAL_APP_IDS: string[]   本次构建启用的内部应用 ID

boolean isInternalAppEnabled(string id)        // web/src/apps/registry.ts
  参数：id — 内部应用 ID
  返回：该应用是否编入了本次构建
  错误码：无
```

### 构建参数（Makefile）

| 变量 | 取值 | 说明 |
| --- | --- | --- |
| `APPS` | 空、`all` 或逗号分隔的应用 ID，如 `files,settings` | 要携带的内部应用；空与 `all` 表示全部。其中的空格会被忽略，保证前端与后端拿到同一条选择串。不继承 shell 环境变量，只在命令行传入时生效 |
| `OUTPUT` | 文件路径，默认 `build/ffos` | `make build` 的产物路径 |

`APPS` 经环境变量 `FFOS_APPS` 传给前端构建，经 `-ldflags -X` 传给后端编译；`build`、`build-linux-amd64`、`build-linux-arm64` 都支持 `APPS`。

### 构建配置（Kconfig 与 `tools/kconfig/ffos_config.py`）

`Kconfig`（仓库根）为每个内置应用登记一个布尔符号：名字为 `APP_<ID 的大写形式，- 换成 _>`，提示文字等于 `apps.json` 的 `title`，`default y`，顺序与清单一致。`make menuconfig` 把选择保存到仓库根的 `.config`（不入库；环境变量 `KCONFIG_CONFIG` 可指定别的路径）。

```text
make menuconfig
  用途：打开全屏菜单勾选内置应用
  参数：无
  返回：保存后的 .config
  错误码：python3 缺少 curses 模块时给出安装提示并非 0 退出

python3 tools/kconfig/ffos_config.py apps
  用途：输出启用的内置应用 ID（逗号分隔，顺序同 Kconfig），供 Makefile 使用
  参数：无
  返回：没有 .config 时输出空串；否则先检查 Kconfig 与清单一致，再输出启用的 ID
  错误码：.config 损坏、Kconfig 与清单不一致（仅有 .config 时检查）、一个应用都没启用时退出码 1，原因在标准错误

python3 tools/kconfig/ffos_config.py source
  用途：输出选择来源
  参数：无
  返回："config"（.config 存在）或 "default"

python3 tools/kconfig/ffos_config.py show
  用途：打印每个应用是否启用及选择来源
  参数：无
  返回：人读的列表
  错误码：同 apps

python3 tools/kconfig/ffos_config.py olddefconfig
  用途：用 Kconfig 的默认值补全 .config 中缺失的条目
  参数：无
  返回：补全后写回 .config，并打印补全后的文件路径
  错误码：.config 不存在或损坏时退出码 1

python3 tools/kconfig/ffos_config.py check
  用途：校验 Kconfig 与 apps.json 一致（ID 集合、顺序、标题、均为 bool、默认 y）；.config 存在时一并校验
  参数：无
  返回：一致时无输出
  错误码：任何不一致退出码 1，信息指明是哪一项
```

解析 Kconfig 或加载 `.config` 时 kconfiglib 产生的任何警告都当作错误，避免半损坏的配置被静默接受。符号名与 ID 的映射只在这一个脚本里实现，Go 与 TypeScript 不需要解析 Kconfig。

## 数据结构

`App`（清单条目，不持久化，属于编译期资产）：

| 字段 | 类型 | 含义与约束 |
| --- | --- | --- |
| `id` | string | 应用唯一标识，匹配 `^[a-z][a-z0-9-]*$` 且清单内唯一；也是选择串里使用的 ID |
| `title` | string | 桌面图标与窗口标题 |
| `icon` | string | 图标字符 |
| `view` | string | 前端视图文件路径，相对仓库根，必须位于 `web/` 下且文件存在 |
| `width`、`height` | int | 新窗口默认宽、高（像素），必须大于 0 |
| `adminOnly` | bool | 仅管理员可见 |

`Set`：`map[string]struct{}`，已启用的应用 ID 集合。

选择标记文件 `web/dist/ffos-internal-apps.json`：前端构建时由插件输出，内容为 `{"apps":["files","settings"]}`（按清单顺序）。`ffos serve` 启动时读取它，与编译期选择比较。

共享用例表 `internal/internalapps/testdata/selection_cases.json`：前后端两个选择解析器共用的测试数据，每条包含 `spec`（选择串）、`ok`（是否合法）、`ids`（合法时的期望 ID；`"*"` 表示清单中的全部应用）。

选择标记之外的另一个构建期文件：仓库根的 `.config`（不入库），kconfiglib 的标准格式，例如 `CONFIG_APP_FILES=y` 与 `# CONFIG_APP_SETTINGS is not set`。菜单的「另存为」「保存最小配置」与备份产生的 `*.config`、`defconfig`、`.config.old` 同样不入库。

## 流程

### 选择内置应用

1. 执行 `make menuconfig`，在「内置应用」子菜单里勾选，退出时保存到仓库根的 `.config`。
2. 选择来源的优先级：命令行 `APPS` > `.config` > 默认全部。没有 `.config` 时 Makefile 不调用任何脚本，行为与引入 `.config` 之前一致。
3. `.config` 存在时，Makefile 调用 `ffos_config.py apps` 得到启用的 ID，并入 `APPS` 的通路（`FFOS_APPS` 与 `-ldflags -X`）。构建开始时打印本次携带的应用与来源。
4. `.config` 损坏、Kconfig 与清单不一致（仅在存在 `.config` 时检查）或一个应用都没启用时，构建目标打印原因并以非 0 退出。
5. 升级或新增应用后旧的 `.config` 缺少新条目：新应用按默认值编入；`make olddefconfig` 可补全。
6. 仓库里会触发 `make build` 的脚本（集成冒烟、QEMU、资源测量、裁剪验证）都把 `KCONFIG_CONFIG` 指向一个不存在的路径，始终按默认全量构建。

### 构建

1. 执行 `make build APPS=<选择>`。Makefile 去掉 `APPS` 中的空格，得到前后端共用的选择串。
2. `web-build` 以 `FFOS_APPS=<选择串>` 运行前端构建。Vite 插件在 `configResolved` 阶段校验选择：非法时构建失败，此时输出目录尚未被清空。
3. 插件生成虚拟模块，只为启用的应用生成视图 import；未启用应用的视图不进入模块图，也不进入产物。
4. 前端构建在产物根写入选择标记文件。
5. Go 编译通过 `-X` 注入同一条选择串。

### 启动

1. `ffos serve` 调用 `BuildSelection()`：选择非法时立即退出，退出码 1，此时尚未创建任何目录或数据库。
2. `checkSelectionConsistency` 比较嵌入前端的选择标记与编译期选择：不一致时退出，退出码 1，并提示重新执行 `make build`；产物中没有标记文件（本功能上线之前构建的前端）时不拦截。
3. 创建数据目录、打开并迁移数据库、初始化 token，启动审计清理（核心基础设施，始终运行）。
4. `startComponents` 按选择创建并启动后台组件；`httpapi.NewServer` 按选择构造服务并注册路由。

### 路由归属

每一条路由必须归属一个内部应用，或者属于始终注册的核心路由。新增路由时必须同步 `internal/httpapi/internal_apps_test.go` 中的归属表，否则测试失败。

| 归属 | 前端视图 | 后端模块 | 路由与启动期动作 |
| --- | --- | --- | --- |
| 核心（始终） | — | `auth`、`audit` | `GET /api/v1/setup/status`、`POST /api/v1/setup`、`POST /api/v1/auth/login`、`GET /api/v1/auth/me`、`POST /api/v1/auth/logout`、`POST /api/v1/users/{id}/password`；静态资源与 SPA 回退；审计记录与每日审计清理 |
| `files` 文件管理 | `web/src/views/FilesView.vue` | `internal/files` | `GET /api/v1/files/roots`、`GET /api/v1/file-roots`、`GET`/`PUT /api/v1/users/{id}/file-roots`、`/api/v1/files/{list,stat,mkdir,rename,copy,move,delete,upload,download,search}`；启动时创建固定根 `<data_root>/files` |
| `devices` 设备管理 | `web/src/views/DeviceView.vue` | `internal/platform/ubuntu` | `GET /api/v1/device/{info,storage,network,sensors,peripherals}`、`POST /api/v1/device/storage/{mount,unmount}`、`PATCH /api/v1/device/network/{iface}` |
| `metrics` 状态监控 | `web/src/views/MetricsView.vue` | `internal/metrics` | `GET /api/v1/metrics/current`、`GET /api/v1/metrics/history`、`GET /api/v1/ws`；采样协程、历史清理协程、推送 Hub。采样间隔与保留期直接读数据库 `settings` 表，不依赖 `settings` 应用 |
| `resource-manager` 资源管理器 | `web/src/views/ResourceMonitorView.vue` | `internal/metrics`（按需采样器） | `GET /api/v1/resmon/summary`、`GET /api/v1/resmon/processes`；没有后台任务，请求到来时才采样 |
| `apps` 应用中心 | `web/src/views/AppsView.vue` | `internal/apps`、`internal/gateway` | `GET /api/v1/apps`、`POST /api/v1/apps/install`、`DELETE`/`PATCH /api/v1/apps/{id}`、`POST /api/v1/apps/{id}/{start,stop,restart}`、`GET /api/v1/apps/{id}/{logs,icon}`、`/apps/` 网关；应用管理器与网关。未启用时 ffos 不改动已安装应用的 systemd 单元 |
| `settings` 系统设置 | `web/src/views/SettingsView.vue` | 设置、用户、审计查询、`internal/dockerdaemon` | `GET`/`POST /api/v1/users`、`PATCH`/`DELETE /api/v1/users/{id}`、`GET /api/v1/audit/logs`、`GET`/`PATCH /api/v1/settings`、`GET`/`PATCH /api/v1/docker/settings`；Docker 设置存储 |

跨应用的页面依赖由前端按 `isInternalAppEnabled` 处理：`files` 未启用时系统设置隐藏「文件空间」「用户授权」页签；`metrics` 未启用时隐藏「监控设置」页签；`apps` 未启用时桌面不请求应用列表。

## 依赖

- 构建配置：python3（Ubuntu 默认自带）与随仓库自带的 kconfiglib 14.1.0（ISC 许可，`tools/kconfig/`，不修改）；只有存在 `.config` 或运行 `make menuconfig` 时才需要，后者还需要 ncurses 运行库。
- Go 标准库：`embed`、`encoding/json`。
- Vite 插件接口（`Plugin` 的 `configResolved`、`resolveId`、`load`、`generateBundle` 钩子）与 Node 的 `fs`、`path`。
- 开发依赖 `@types/node`：只用于让 `vue-tsc --noEmit` 检查 `web/build/` 与 `web/vite.config.ts`，不进入产物。
- Make；构建机上的 Node 与 npm。

降级行为：嵌入的前端产物没有选择标记文件时，启动期一致性自检不拦截，按编译期选择运行。

## 测试要点

- 构建配置：没有 `.config` 时输出为空；启用顺序同 Kconfig；全部取消、半损坏的 `.config` 报错；缺失条目取默认值；Kconfig 与清单的 ID 集合、顺序、标题、类型、默认值一致；第三方文件未被改动（哈希）；Makefile 的来源优先级（含在别的目录用 `-C` 调用）；真实构建的选择标记；触发构建的脚本忽略本地 `.config`；菜单在伪终端里可被驱动并保存。
- 清单约束：条目顺序、ID 合法且唯一、视图文件存在、字段齐全。
- 选择语法：合法串、空项、未知 ID、重复 ID、两端空白、`all`；前后端两个解析器使用同一份用例表。
- 路由归属：源码中的每条路由都已归类；默认构造为全量；仅启用单个应用时其余应用的路由全部 404（未登录请求同样 404）。
- 服务已构造：仅启用单个应用时，以管理员会话访问该应用的只读接口不能返回 5xx。未登录的探针只能看到 401，发现不了「路由已注册但服务为 nil」。
- 前端裁剪：虚拟模块只导入启用应用的视图；产物含选择标记；vitest 下不受 `FFOS_APPS` 影响。
- 页面降级：系统设置的页签、桌面的应用列表请求随启用应用变化。
- 启动装配：未启用应用的组件为 nil，`files` 未启用时不创建固定根目录。
- 一致性自检：无标记、一致、不一致、标记损坏四种输入。
- 端到端：`tests/build_selection_test.sh` 覆盖真实构建、裁剪产物的路由与目录、非法选择、前后端不一致。

对应用例见 `详细设计/测试设计/用例/app-build.md`。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-23 | 未定 | 新建：内部应用清单、构建参数 `APPS`、前后端裁剪、启动期选择校验与一致性自检 |
| 2026-12-23 | 未定 | 实现完成（TASK-006）：`internal/internalapps`、`httpapi` 路由分组与按需构造、Vite 裁剪插件、页面降级、`serve` 装配与一致性自检、Makefile `APPS`/`OUTPUT`、端到端验证脚本；接口签名已与实现核对 |
| 2026-12-23 | 未定 | 独立审查后的修复：`APPS`/`OUTPUT` 不继承 shell 环境变量；构建插件纳入 `vue-tsc` 类型检查；重复 ID 的错误信息也列出全部合法 ID |
| 2026-12-23 | 未定 | TASK-005：清单新增 `resource-manager`（资源管理器），路由归属表与端到端验证脚本同步为 6 个应用 |
| 2026-12-24 | 未定 | TASK-007：新增 Kconfig 与 `make menuconfig`——kconfiglib 随仓库自带，选择保存到不入库的 `.config`，`make build` 按「命令行 APPS > .config > 默认全部」生效；`ffos_config.py` 负责读取选择与一致性检查 |
| 2026-12-24 | 未定 | TASK-007 实现完成：kconfiglib 14.1.0 随仓库自带（`tools/kconfig/`），`ffos_config.py` 读取选择并检查 Kconfig 与清单一致；Makefile 新增 `menuconfig`、`config-show`、`olddefconfig`、`test-kconfig`，按「命令行 APPS > .config > 默认全部」生效；触发构建的四个脚本忽略本地 `.config`；测试与验证脚本里的应用列表改为取自清单 |
