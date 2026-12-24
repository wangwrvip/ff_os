# ffos 内部应用清单与可配置裁剪编译设计

更新日期：2026-12-23
关联任务：TASK-006（需求 `需求分析/REQ-006-internal-app-build.md`）

## 背景与目标

ffos 的桌面内置应用（文件管理、设备管理、状态监控、应用中心、系统设置，以及后续 TASK-005 规划的资源管理器类内部应用）目前全部写死在 `web/src/apps/registry.ts` 与 `internal/httpapi/server.go` 中；每次构建都会把全部内置应用的前端视图、后端路由与后台任务打进同一个二进制。资源紧缺的设备不需要全部内置应用，希望只编译携带其中一部分；同时需要一张清晰的「内部应用清单」说明每个应用的边界与依赖。

已确认的目标：

- 列出一份内部应用清单，同时以机器可读清单文件与文档表格两种形式维护，作为桌面顺序、摘要、构建裁剪与后续扩展的单一来源。
- 通过一个构建参数（如 `make build APPS=files,settings`）编译不同的 ffos：前端只打包选中应用视图，后端只注册/初始化选中应用对应的路由与服务；不传参数时默认包含全部内部应用，行为与现状一致。
- 现有 5 个内置应用（`files` / `devices` / `metrics` / `apps` / `settings`）全部可裁剪，不区分「核心应用」。
- 选择结果在构建期确定；前端构建与 Go 构建使用同一份内部应用清单与同一个 `APPS` 参数，非法应用 ID 构建/启动时报错。
- 裁剪必须保持安全与一致：未被选中的内部应用不出现桌面图标/开始菜单入口，其后端 API 路由不存在（404），也不会启动对应的后台任务或初始化存储目录（核心基础设施审计日志与审计清理除外，见「补充决策」）。

非目标（本期不做）：

- 不做运行时 `config.toml` 白名单（单二进制多设备按配置开关）——见方案 B/C 对比。
- 不通过 Go build tags 做「把 Go 模块源码从编译中彻底剔除」级别的二进制瘦身；后端以注册/初始化级裁剪为主（原因见「现状与约束」）。
- 不裁 `.opkg` 独立应用及其安装/运行机制；`apps` 内部应用被裁掉时，应用中心与已安装应用网关一并不可用（数据库中的已安装记录保留）。
- 不引入按板卡命名的构建 profile 列表（如 `board-a` 映射表）；调用方自行传 `APPS`，后续如需可在 Makefile 外套封装。
- 不迁移现有 5 个应用的桌面图标、标题与后端 API 路径。

## 现状与约束

- 前端：`web/src/apps/registry.ts` 静态 import 5 个视图并导出 `BUILTIN_APPS`；`DesktopShell.vue`、`StartMenu.vue` 通过 `getApps()` 读取。`web/vite.config.ts` 输出单个 `web/dist`，`web/embed.go` 用 `//go:embed all:dist` 整体嵌入 Go 二进制。
- 后端：`internal/httpapi/server.go` 在 `NewServer` 中无条件构造 `files.Service`、`apps.Manager`、`internal/platform/ubuntu`、`internal/metrics` Collector/History/Hub 与 `dockerdaemon.Store`，并在 `routes()` 无条件注册全部路由；`cmd/ffos/main.go` 无条件启动 metrics 采集/清理协程与 `files.EnsureRoot`。
- 体积实测（2026-12-23）：`web/dist` 约 260 KB；`build/ffos` 约 12.3 MB，主要体积来自 Go 运行时与 `modernc.org/sqlite`，5 个内置应用的 Go 源码合计约 300 KB。因此只裁前端视图对二进制体积影响很小（约几十 KB 级），裁后端模块的收益也有限；真正有意义的是减少路由暴露面、避免未选应用的初始化副作用与后台任务。若未来有硬性体积指标，再单独评估 Go build tags 重构。
- `go test ./...`、`make test` 不经过 Makefile 的 `APPS` 参数，必须默认全量通过；`make build` 会先执行 `web-build` 再编译 Go。
- 现有前端测试（71 个）与集成测试 `tests/integration/run.sh` 按全量内置应用行为断言，裁剪后不得破坏默认路径。

## 方案比较

### 方案 A：构建参数 + 单一清单，前后端联动裁剪（采用）

- 新增机器可读清单 `internal/internalapps/apps.json`（Go 侧 `embed` 读取，Vite 配置直接读取），描述每个内部应用的 `id`、`title`、`icon`、`view`、`width`、`height`、`adminOnly` 与顺序。
- Makefile 增加 `APPS` 参数（默认空 = 全量），同时传给前端构建（环境变量 `FFOS_APPS`）与 Go 构建（`-ldflags -X ffos/internal/internalapps.compileSelection=$(APPS)`），并支持 `OUTPUT` 指定产物路径。
- 前端：Vite 插件按 `FFOS_APPS` 生成虚拟模块，只 import 选中的应用视图并导出 `BUILTIN_APPS`；未选视图不进入模块图，不进入 `web/dist`。
- 后端：`internal/internalapps` 解析清单与编译期选择；`httpapi.Server` 按选择结果注册路由、按需构造服务；`cmd/ffos/main.go` 按选择启动后台任务。
- 优点：一份清单双端共用；构建期确定、默认全量；前端产物真实变小，后端路由/副作用按应用裁剪；改动范围可控，风险低于全量 Go 包重构。
- 缺点：Go 包仍被编译进二进制，后端体积节省有限；需要给 `SettingsView` 等跨应用页面加「依赖应用是否可用」的判断。

### 方案 B：只裁前端视图（未采用）

- 仅让 Vite 按参数打包选中视图，Go 后端与路由保持全量。
- 优点：改动最小。
- 未采用原因：未选应用的后端 API 仍暴露、metrics 采集等后台任务仍在运行，达不到「资源紧缺设备只安装部分应用」的意图；参数选择与后端行为不一致。

### 方案 C：运行时 `config.toml` 白名单（未采用）

- 单二进制，运行时读取配置决定显示哪些桌面应用、后端按白名单返回 404。
- 优点：一个产物适配多台设备，现场可调。
- 未采用原因：二进制与嵌入前端资源不缩小，只改变可见性；用户明确希望「配置编译不同的 ffos」，即构建期裁剪；后续如需现场开关可在方案 A 基础上另加，不冲突。

### 方案 D：Go build tags 全量剔除后端模块（本期不做）

- 每个内部应用的后端 wiring 用 build tag 包裹，裁剪构建真正不链接未选模块。
- 未采用原因：需要把 `Server` 上的应用字段与 handler 方法拆出或改为独立包/闭包注册，涉及约 2000+ 行 handler 与测试重构；在 12 MB 二进制主要被运行时与 SQLite 占据的前提下收益有限。设计上保留未来演进空间：`internalapps` 清单与选择解析可复用为后续 build tags 的裁剪配置来源。

## 用户已确认的决策

- 采用方案 A：构建参数裁剪前后端（`APPS` 构建参数，默认全量）。
- 现有 5 个内置应用（`files` / `devices` / `metrics` / `apps` / `settings`）全部纳入可裁剪清单，不设「核心应用」；后续 TASK-005 的资源管理器应用按同一机制登记。
- TASK-006 先于 TASK-005 实施。

## 详细设计

### 1. 内部应用清单（单一来源）

文件：`internal/internalapps/apps.json`（数组，顺序即桌面图标与开始菜单顺序）。

```json
[
  {
    "id": "files",
    "title": "文件管理",
    "icon": "📁",
    "view": "web/src/views/FilesView.vue",
    "width": 960,
    "height": 620,
    "adminOnly": false
  }
]
```

- 5 个现有条目：`files`/文件管理、`devices`/设备管理、`metrics`/状态监控、`apps`/应用中心、`settings`/系统设置，保持与现 `registry.ts` 一致的 `id`、`title`、`icon`、`width`、`height`。
- 约束：`id` 只允许 `^[a-z][a-z0-9-]*$` 且唯一；`view` 为相对仓库根的文件路径（Go 测试校验存在）；`icon` 为字符/emoji（与现有内置应用一致）；数组非空。
- Go 侧 `internal/internalapps` 用 `//go:embed apps.json` 读取并通过 `Apps()` 提供只读副本；文档 `详细设计/app-build/README.md` 同步一份人读表格，说明每个应用对应的前端视图、后端模块与 API 路由（见下表）。

### 2. 构建参数与 Makefile

- Makefile 新增变量：`APPS ?=`（默认空 = 全部内部应用；支持 `all` 或逗号分隔 ID 列表，如 `APPS=files,settings`）、`OUTPUT ?= build/ffos`。
- 前端构建：`web-build` 目标向 npm 传入 `FFOS_APPS="$(APPS)"`。
- Go 构建：`LDFLAGS` 追加 `-X 'ffos/internal/internalapps.compileSelection=$(APPS)'`；`build` 目标使用 `-o $(OUTPUT)`，交叉编译目标同样支持 `APPS` 与各自的输出名（`build-linux-amd64` / `build-linux-arm64` 可继续固定输出名，通过 `FFOS_APPS`/`-X` 注入）。
- 选择语法（前后端共用同一规则，分别用 TS/Go 实现并有各自单测）：
  - 空字符串或 `all`：全部启用；
  - 逗号分隔 ID，两端空白忽略，空项（如 `files,,settings`）报错；
  - 任何未知 ID 或重复 ID 报错，错误信息列出合法 ID 列表。
- 合法性校验位置：
  - 前端：Vite 插件在 `configResolved`/虚拟模块加载时校验，非法 ID 让 `web-build` 失败（从而 `make build` 在编译前失败）；
  - 后端：`cmd/ffos serve` 启动时调用 `internalapps.BuildSelection()` 校验并缓存；非法选择打印错误并以退出码 1 拒绝启动；
  - 直接 `go build` 未注入选择时等同于空（全量），保证默认开发/测试路径不变。

### 3. 前端裁剪设计

- 新增 Vite 插件（在 `web/vite.config.ts` 内联或拆到 `web/build/`，由实现决定）：读取 `../internal/internalapps/apps.json` 与 `process.env.FFOS_APPS`，提供虚拟模块 `virtual:ffos-internal-apps`：
  - 仅对选中的应用生成 `import <Name>View from '.../<view>'`；
  - 导出 `BUILTIN_APPS: AppDef[]`（只含选中项，顺序照清单，元数据取自清单）；
  - 导出 `ENABLED_INTERNAL_APP_IDS: string[]` 供跨页面判断依赖；
  - 无 `FFOS_APPS` 时选择全部，`vitest`/开发服务器行为不变。
- `web/src/apps/registry.ts`：移除 5 个静态 import，改为从虚拟模块导入 `BUILTIN_APPS` 并 re-export；`AppDef`、`getApps()` 保持现有签名与过滤语义；新增 `isInternalAppEnabled(id: string): boolean`。
- TypeScript 声明：在 `web/src/env.d.ts`（或新增 `.d.ts`）声明 `virtual:ffos-internal-apps` 模块类型，避免 `vue-tsc --noEmit` 报错。
- 跨应用页面依赖处理：
  - `SettingsView.vue`：当 `files` 未启用时隐藏「文件空间」「用户授权」页签且不请求 `api/files` 相关接口；当 `metrics` 未启用时隐藏「状态监控」设置页签且不依赖其数据；`settings` 本身被裁时该视图不打包。
  - `DesktopShell.vue`：当 `apps` 未启用时不调用 `/api/v1/apps` 加载已安装应用（避免无意义 404），桌面只展示选中的内置应用。
  - `MetricsView`、`DeviceView`、`FilesView`、`AppsView` 的被裁场景由 Vite 不再打包对应视图天然覆盖，无需在页面内处理。
- 虚拟模块内容在构建期确定，未被选中的视图文件不在 Rollup 模块图中，不产出对应 chunk，也不把应用标题/图标写入 bundle。

### 4. 后端裁剪设计

- 新增包 `internal/internalapps`：
  - `App` 结构体与 `Apps()`；`ValidID(id)`；`ParseSelection(spec string) (Set, error)`；`Set.Enabled(id)`；
  - 包级变量 `compileSelection string`（默认 `""`，通过 `-ldflags -X` 注入）；`BuildSelection()` 调用 `ParseSelection(compileSelection)` 并返回错误；
  - 不引入第三方依赖，使用标准库 `embed`/`encoding/json`。
- `httpapi.Server` 增加 `internalApps internalapps.Set` 字段与 `WithInternalApps(set internalapps.Set)` 选项；`NewServer` 未传选项时默认全量（保证现有测试/构造行为不变）。
- 路由注册按应用分组（`routes()` 内用 `if s.internalApps.Enabled("xxx")` 包裹）；应用与后端路由/服务的归属如下：

| 内部应用 | 前端视图 | 后端模块/服务 | 归属路由与副作用 |
| --- | --- | --- | --- |
| `files` 文件管理 | `web/src/views/FilesView.vue` | `internal/files` | `GET /api/v1/files/roots`、`GET/PUT /api/v1/file-roots`、`GET/PUT /api/v1/users/{id}/file-roots`、`/api/v1/files/{list,stat,mkdir,rename,copy,move,delete,upload,download,search}`；启动时 `files.Service.EnsureRoot` |
| `devices` 设备管理 | `web/src/views/DeviceView.vue` | `internal/platform/ubuntu`（`platform.Provider`） | `/api/v1/device/{info,storage,network,sensors,peripherals}`、`/api/v1/device/storage/{mount,unmount}`、`/api/v1/device/network/{iface}` |
| `metrics` 状态监控 | `web/src/views/MetricsView.vue` | `internal/metrics` | `GET /api/v1/metrics/current`、`GET /api/v1/metrics/history`、`GET /api/v1/ws`；采集协程、历史清理协程、Hub |
| `apps` 应用中心 | `web/src/views/AppsView.vue` | `internal/apps`、`internal/gateway` | `/api/v1/apps*`（列表/安装/卸载/启停/更新/日志/图标）、`/apps/` 网关；`apps.Manager` 与网关；未启用时桌面不加载已安装应用 |
| `settings` 系统设置 | `web/src/views/SettingsView.vue` | `settings/users/audit/docker` | `/api/v1/settings`、`/api/v1/docker/settings`、用户管理 `/api/v1/users`（GET/POST/PATCH/DELETE）、`GET /api/v1/audit/logs`；`dockerdaemon.Store` |

- 核心路由（始终注册，不属于任何内部应用）：`/api/v1/setup/*`、`/api/v1/auth/{login,me,logout}`、`POST /api/v1/users/{id}/password`（账户自身改密能力，保留为认证核心；其界面入口随 `settings` 视图存在与否变化）、静态资源与 SPA 回退。
- 核心基础设施（始终构造与运行）：`audit.Logger` 与每日 `runAuditPrune` 清理（核心认证路由会产生审计记录，不能因 `settings` 被裁而停止记录或无上限增长）；仅审计查询路由 `GET /api/v1/audit/logs` 归属 `settings`。
- `metrics` 启动时直接读数据库 `settings` 表（不存在或非法时用默认 2 秒 / 7 天），不依赖 `settings` 应用；`GET/PATCH /api/v1/settings` 路由归属 `settings`，因此 `metrics` 启用而 `settings` 未启用时，采样间隔/保留期沿用库中值或默认值，运行期无调参接口与设置页入口（可在配置时直接写库或重新编译含 `settings` 的版本）。
- 服务初始化按需：
  - `NewServer`：仅当对应应用启用时构造 `files.Service`、`apps.Manager`、`gateway`、metrics `Collector/History/Hub`、`dockerdaemon.Store`、`ubuntu.Provider`；字段保持 nil 时对应路由未注册，不会访问 nil。
  - `cmd/ffos/main.go`：仅当 `metrics` 启用时创建/启动采集与清理协程并在退出时 `history.Flush`；仅当 `files` 启用时执行 `EnsureRoot` 并注入文件服务；仅当 `apps` 启用时创建应用管理器并注入；其余按同一规则取值。
  - 未启用应用不产生后台协程、不创建对应应用目录（例如 `files` 未启用时不创建 `<data_root>/files`）。
- 跨应用依赖处理：`SettingsView` 的「文件空间/用户授权」依赖 `files` 路由、「状态监控」设置依赖 `settings` 与 `metrics`，由前端按 `isInternalAppEnabled` 隐藏不可用页签；后端仍保留 `settings` 的 `/api/v1/settings` 白名单（即使 `metrics` 未启用，读写设置返回默认值/允许保存，不应用采集器配置）。
- `apps` 被裁时已安装 `.opkg` 服务应用的 systemd 单元保持现状：ffos 不主动 stop/disable 已有单元，也不启动新单元；这些应用继续按 systemd 自身状态运行/自启，只是 ffos 的应用中心、管理 API 与 `/apps/` 网关不再提供，重新编译包含 `apps` 的版本即可恢复管理。此行为不引入启动副作用。

### 5. 文档与索引

实现时同步新增/更新：

- 需求：`需求分析/REQ-006-internal-app-build.md`，`需求分析/index.md` 登记。
- 设计：`详细设计/app-build/README.md`（含内部应用清单表格、构建参数与本设计摘要）。
- 用例：`详细设计/测试设计/用例/app-build.md`。
- 计划：`任务列表/plans/TASK-006.md`；`任务列表/index.md` 回填文档链接与状态。
- 使用说明：`docs/deploy.md` 增加「按内部应用裁剪构建」一节（示例：`make build APPS=files,settings OUTPUT=build/ffos-files-settings`，说明默认全量、非法 ID 报错、`apps` 被裁的影响）；`详细设计/ffos/README.md` 补充内部应用清单与裁剪说明。
- 文档索引：`docs/开发文档/index.md` 增加 `app-build` 模块行。

## 验收方式

- `make test`（Go 全量，含 `internal/internalapps` 新单测与 `httpapi` 裁剪路由测试）、`go vet ./...`、`gofmt -l internal cmd` 通过。
- `make web-test` 全量通过（默认全量应用），新增的选择解析/依赖隐藏测试通过；`vue-tsc --noEmit` 通过。
- 默认构建 `make build` 成功，产物行为与现状一致；`tests/integration/run.sh` 输出 `FFOS_SMOKE_OK`。
- 裁剪构建 `make build APPS=files,settings OUTPUT=build/ffos-files-settings` 成功：
  - `web/dist` 只包含选中的应用，未选应用（`devices`/`metrics`/`apps`）的视图代码/标题不出现在产物中；
  - 启动裁剪产物后：`/api/v1/files/roots` 等选中路由存在，`/api/v1/device/info`、`/api/v1/metrics/current`、`/api/v1/apps`、`/api/v1/ws` 返回 404；`SettingsView` 不显示被裁依赖的页签；
  - 不产生未选应用相关后台任务/目录（例如 metrics 无采集协程、`<data_root>/files` 不被创建，若 `files` 未选）。
- 非法选择：`FFOS_APPS=bogus make web-build` 失败；`APPS=bogus make build` 因前端构建失败而中止；直接注入非法选择启动二进制时 `serve` 报错退出 1。
- 文档检查：`python3 tools/doc_kit/doc_lint.py` 0 error；证据日志写入 `测试记录/证据/task-006-*.log`。

## 留给实现者决定/补充

- Vite 插件放 `web/vite.config.ts` 内联或独立模块，以及虚拟模块命名细节（只要遵守上文导出契约）。
- `apps.json` 中是否额外保存 `description` 等展示字段（不改变裁剪语义）。
- 裁剪构建的集成验证脚本放 `tests/` 下独立脚本还是并入 `tests/integration/run.sh`；建议独立 `tests/build_selection_test.sh` 并在 Makefile 增加对应目标。
- 后端是否保留 `settings` 中被裁 `metrics` 相关的设置键（当前设计保留，不做数据清理）。
