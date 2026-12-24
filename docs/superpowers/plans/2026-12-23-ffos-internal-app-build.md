# ffos 内部应用清单与可配置裁剪编译 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用一个构建参数 `APPS` 编译出只携带所选内部应用的 ffos：前端只打包选中应用的视图，后端只注册并启动选中应用的路由与后台任务；不传参数时包含全部 5 个内部应用，行为与改造前一致。

**Architecture:** 单一机器可读清单 `internal/internalapps/apps.json` 同时供 Go（`embed`）和 Vite（配置读取）使用；Makefile 把 `APPS` 去掉空白后，分别经环境变量 `FFOS_APPS`（前端）和 `-ldflags -X`（后端）注入同一条选择串。前端 Vite 插件据此生成虚拟模块 `virtual:ffos-internal-apps`（只 import 选中视图）并在产物根写入选择标记；后端 `httpapi` 按编译期选择分组注册路由，`ffos serve` 按选择装配后台组件，并在产生任何副作用之前校验选择合法、且与嵌入前端的选择标记一致。

**Tech Stack:** Go 1.22（标准库 `embed`、`net/http.ServeMux`、`go test`）；Vue 3 + TypeScript + Vite 5 + Vitest 1（jsdom）；Make；bash + curl + python3（端到端验证脚本）。

**Spec:** `docs/superpowers/specs/2026-12-23-ffos-internal-app-build-design.md`

**任务：** TASK-006（`docs/开发文档/任务列表/index.md`）

## 相对设计文档的补充（审阅时请确认）

设计文档没有写、但实现时必须定的两处，本计划按下面的方式处理：

1. **构建选择标记 + 启动期一致性自检**（Task 4、Task 6）。`web/dist` 是入库文件，裁剪构建会改写它；只要有人绕过 Makefile 直接 `go build`，就会得到「前端裁剪、后端全量」或反过来的二进制，而且症状很隐蔽。处理：Vite 插件在产物根写 `ffos-internal-apps.json`（`{"apps":[...]}`），`serve` 启动时比较它与 `-X` 注入的编译期选择，不一致就拒绝启动并提示重新 `make build`；产物里没有标记文件（本任务之前构建的旧前端）时不拦截。
2. **单元测试始终按全量应用运行**（Task 4）。vitest 启动时忽略环境变量 `FFOS_APPS`，保证 `make web-test` 的结果不受 shell 残留变量影响；裁剪行为由显式 mock 虚拟模块的测试和端到端脚本覆盖。

## Global Constraints

- 默认全量：`APPS` 为空或 `all` 时包含全部 5 个内部应用，行为与改造前一致；`go test ./...`、`make test`、`make web-test` 都不带 `APPS`。
- 选择语法：逗号分隔 ID；两端空白忽略；空项、未知 ID、重复 ID 一律报错，错误信息列出全部合法 ID。
- 清单约束：`id` 匹配 `^[a-z][a-z0-9-]*$` 且唯一；数组非空；顺序即桌面图标与开始菜单顺序；5 个条目的 `id`/`title`/`icon`/`width`/`height` 与改造前的 `web/src/apps/registry.ts` 完全一致。
- 被裁应用：不出现桌面图标与开始菜单入口；其 API 路由返回 404（未登录请求同样 404）；不启动其后台任务；`files` 未选时不创建 `<data_root>/files`。
- 始终保留：`/api/v1/setup/*`、`/api/v1/auth/{login,me,logout}`、`POST /api/v1/users/{id}/password`、静态资源与 SPA 回退、`audit.Logger` 与 `runAuditPrune`。
- `apps` 被裁时不改动已安装应用的 systemd 单元（不 stop、不 disable）。
- 不新增第三方依赖；不迁移现有图标、标题与 API 路径；不做 Go build tags；不做运行时白名单；保持 Node 18 兼容。
- 项目规则：代码写中文注释（函数、类型、全局变量、关键语句；函数注释含 用途/参数/返回/错误/注意）；Go 提交前 `gofmt -l internal cmd` 无输出。
- **git 提交必须用户允许。本计划每个任务末尾的「提交」步骤默认跳过**，全部任务完成、用户明确允许后再按任务分批提交。
- `web/dist` 是入库文件：任何改写了它的任务或脚本，结束前必须用全量 `make web-build` 恢复。
- 每完成一个任务，同步 `docs/开发文档/记忆/进度记忆.md`「正在执行」的进度行；临时产物只放 `build/`。

## Review Focus

设计文档隐含、但最容易坑人的几种输入或失效模式，以及钉住它们的测试：

1. 入库的 `web/dist` 与编译期选择不一致（绕过 Makefile 直接 `go build`，或裁剪构建后忘记恢复）→ 二进制拒绝启动并提示重新 `make build`。【Task 6 `TestCheckSelectionConsistency`；Task 7 脚本步骤 6】
2. 产物是本任务之前构建的旧前端（没有选择标记文件）→ 不拦截，保持原有启动行为。【Task 6 `TestCheckSelectionConsistency`】
3. `make build APPS="files, settings"`（含空格）或 `APPS=all` → 前后端拿到同一条规范串，不会出现前端解析成功而后端 `-X` 被 shell 拆词。【Task 7 步骤 1 的 `make -n` 断言】
4. shell 中残留 `FFOS_APPS`（包括非法值）时运行 `make web-test` → 单元测试仍按全量应用执行并通过。【Task 4「vitest 下忽略 FFOS_APPS」】
5. 源码新增一条路由但忘记归入某个内部应用 → 测试失败并点名该路由，而不是静默地无条件暴露。【Task 3 归属表与源码双向一致】
6. 未登录请求被裁应用的接口 → 404（与接口不存在一致），而不是 401 暴露接口存在。【Task 3 全程不带 Cookie】

## 任务依赖

Task 1 → Task 2 → { Task 3，Task 4 }；Task 4 → Task 5；Task 4 → Task 6；{ Task 3，Task 5，Task 6 } → Task 7 → Task 8。Task 3 与 Task 4 互不依赖，其余按编号顺序执行。

---

### Task 1: 文档基线（需求卡、设计、用例、计划与索引）

**Files:**
- Create: `docs/开发文档/需求分析/REQ-006-internal-app-build.md`
- Create: `docs/开发文档/详细设计/app-build/README.md`
- Create: `docs/开发文档/详细设计/测试设计/用例/app-build.md`
- Create: `docs/开发文档/任务列表/plans/TASK-006.md`
- Modify: `docs/开发文档/需求分析/index.md`（需求总表、变更记录）
- Modify: `docs/开发文档/index.md`（各模块详细设计表）
- Modify: `docs/开发文档/详细设计/测试设计/README.md`（模块索引）
- Modify: `docs/开发文档/任务列表/index.md`（总表与三张视图表）

**Interfaces:**
- Produces: 需求验收标准编号 `AC-1`～`AC-8`、用例编号 `TC-APPBUILD-001`～`TC-APPBUILD-019`（后续任务的测试名必须与用例表「自动化」列一致）。

- [ ] **Step 1: 按 `_模板_需求卡.md` 写 REQ-006，验收标准固定为下表**

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | 存在机器可读清单 `internal/internalapps/apps.json`，列出 5 个内部应用（`files`/`devices`/`metrics`/`apps`/`settings`）；桌面顺序、标题、图标、默认窗口尺寸与改造前一致 | 测试 |
| AC-2 | 不传 `APPS` 或 `APPS=all` 时包含全部内部应用，默认构建行为与改造前一致 | 测试 + 命令 |
| AC-3 | `make build APPS=<id,…>` 只携带所选应用：前端产物不含未选应用视图；未选应用的 API 路由返回 404、不启动其后台任务、不创建其目录（`files` 未选时不创建 `<data_root>/files`） | 命令（`tests/build_selection_test.sh`） |
| AC-4 | 核心能力不受裁剪影响：初始化、登录/登出、`/api/v1/auth/me`、本人改密、静态资源、审计记录与审计清理始终可用 | 测试 + 命令 |
| AC-5 | 跨应用页面按启用情况降级：`files` 未启用时系统设置不显示「文件空间」「用户授权」页签且不请求相关接口；`metrics` 未启用时不显示「监控设置」页签；`apps` 未启用时桌面不请求 `/api/v1/apps` | 测试 |
| AC-6 | 非法选择在构建期与启动期都被拒绝：空项、未知 ID、重复 ID 报错并列出全部合法 ID；`make build APPS=bogus` 失败；注入非法选择的二进制 `serve` 退出码为 1 | 测试 + 命令 |
| AC-7 | 前后端选择一致有保证：前端产物携带构建选择标记；嵌入前端与编译期选择不一致的二进制拒绝启动 | 测试 + 命令 |
| AC-8 | 文档同步：`docs/deploy.md` 有「按内部应用裁剪构建」说明；设计、用例、索引同步；`doc_lint` 0 error | 命令 |

「范围」照设计文档「背景与目标」中的目标与非目标各条；状态填「进行中」，关联任务 `TASK-006`，涉及模块 `app-build`。

- [ ] **Step 2: 按 `_模板_模块README.md` 写 `app-build/README.md`**

各节内容：「模块概述」指向设计草案 `docs/superpowers/specs/2026-12-23-ffos-internal-app-build-design.md`；「接口定义」写 Task 2 的 Go 函数、Task 4 的 TS 函数、虚拟模块契约（`BUILTIN_APPS`、`ENABLED_INTERNAL_APP_IDS`）、构建参数（`APPS`、`OUTPUT`、`FFOS_APPS`）；「数据结构」写 `App` 逐字段、`apps.json` 示例、`Set`、选择标记文件格式；「流程」写构建流程（Makefile → `FFOS_APPS`/`-X`）与启动流程（校验选择 → 一致性自检 → 按选择装配），并附 Task 3 的「路由归属表」；「测试要点」指向用例文档；「修改日志」记一行。

- [ ] **Step 3: 按 `_模板_模块用例.md` 写用例文档，用例清单固定为下表**

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-APPBUILD-001 | REQ-006 AC-1 | 仓库源码 | 读取 `internal/internalapps/apps.json` | 5 个条目、顺序固定；视图文件存在 | `internalapps.TestManifest`、`internal-apps.test.ts`「loadManifest」 |
| TC-APPBUILD-002 | REQ-006 AC-6 | — | 用共享用例表逐条解析选择串 | 合法串得到对应 ID；空项/未知/重复报错 | `internalapps.TestParseSelectionCases`、`internal-apps.test.ts`「parseSelection」 |
| TC-APPBUILD-003 | REQ-006 AC-6 | — | 解析 `bogus` | 错误信息含 `bogus` 与全部合法 ID | `internalapps.TestParseSelectionErrorListsValidApps` |
| TC-APPBUILD-004 | REQ-006 AC-6 | Node 环境 | `make build APPS=bogus` | 前端构建失败、make 中止、不产生二进制、`web/dist` 不被清空 | `tests/build_selection_test.sh` |
| TC-APPBUILD-005 | REQ-006 AC-6 | 已构建二进制 | 注入 `compileSelection=bogus` 的二进制执行 `serve` | 退出码 1；错误含合法 ID；不创建数据目录 | `tests/build_selection_test.sh` |
| TC-APPBUILD-006 | REQ-006 AC-2、AC-4 | 临时 SQLite | 默认构造 `httpapi.NewServer` 后请求全部路由 | 全部已注册 | `httpapi.TestInternalAppRouteOwnership` |
| TC-APPBUILD-007 | REQ-006 AC-3、AC-4 | 临时 SQLite | 仅启用单个应用后逐条请求路由 | 仅核心与该应用的路由已注册，其余 404 | `httpapi.TestInternalAppRouteOwnership` |
| TC-APPBUILD-008 | REQ-006 AC-3 | — | 源码新增路由而不归类 | 测试失败并指出未归类路由 | `httpapi.TestInternalAppRouteOwnership` |
| TC-APPBUILD-009 | REQ-006 AC-1、AC-2 | — | vitest 下读取内置应用 | 5 个、与清单一致；`isInternalAppEnabled` 全为 true | `registry.test.ts` |
| TC-APPBUILD-010 | REQ-006 AC-3 | — | 按 `files,settings` 渲染虚拟模块 | 只 import 两个视图；标记为 `{"apps":["files","settings"]}` | `internal-apps.test.ts`「renderVirtualModule」「ffosInternalAppsPlugin」 |
| TC-APPBUILD-011 | REQ-006 AC-6 | — | `FFOS_APPS=bogus` 且 `VITEST=true` | 不报错，按全量启用 | `internal-apps.test.ts`「vitest 下忽略 FFOS_APPS」 |
| TC-APPBUILD-012 | REQ-006 AC-5 | — | 仅启用 `settings` 挂载 SettingsView | 只显示用户管理；不请求 `getFileRoots`/`getSettings` | `SettingsView.trimmed.test.ts` |
| TC-APPBUILD-013 | REQ-006 AC-5 | — | 启用 `settings,metrics` 与 `settings,files` | 监控设置页签与文件页签各自独立显示 | `SettingsView.trimmed.test.ts` |
| TC-APPBUILD-014 | REQ-006 AC-5 | — | 启用 `files,settings` 挂载 DesktopShell | 2 个图标；`listApps` 未被调用 | `DesktopShell.trimmed.test.ts` |
| TC-APPBUILD-015 | REQ-006 AC-3 | 临时 SQLite | 用不同选择调用 `startComponents` | 未启用应用的组件为 nil；`files` 未启用不创建 `<data_root>/files` | `cmd/ffos.TestStartComponentsSelection` |
| TC-APPBUILD-016 | REQ-006 AC-7 | — | 一致性自检：无标记/一致/不一致/损坏 | 仅不一致与损坏报错 | `cmd/ffos.TestCheckSelectionConsistency`、`internalapps.TestParseSelectionFile` |
| TC-APPBUILD-017 | REQ-006 AC-3、AC-4 | Node、Go 环境 | 运行 `tests/build_selection_test.sh` | 裁剪产物的路由、目录、前端产物符合预期 | `tests/build_selection_test.sh` |
| TC-APPBUILD-018 | REQ-006 AC-7 | 已构建 | 前端全量、后端 `files` 的二进制启动 | 拒绝启动，退出码 1 | `tests/build_selection_test.sh` |
| TC-APPBUILD-019 | REQ-006 AC-2 | 全部单测通过 | `make build` 后运行 `tests/integration/run.sh` | 输出 `FFOS_SMOKE_OK` | `tests/integration/run.sh` |

- [ ] **Step 4: 写 `任务列表/plans/TASK-006.md` 并登记索引**

`plans/TASK-006.md` 沿用 `plans/TASK-004.md` 的结构：关联需求/设计/用例（纯文本路径）、档位 `full`、状态「进行中」、目标、范围、用户已确认决策（方案 A；5 个应用均可裁剪；TASK-006 先于 TASK-005）、里程碑（本计划 Task 1～Task 8 各一条）、实施顺序（「实施计划：`docs/superpowers/plans/2026-12-23-ffos-internal-app-build.md`（8 个任务，含逐任务测试步骤）」，写法同 `plans/TASK-001.md`）、验收（AC-1～AC-8 与 TC-APPBUILD-001～019）。

索引登记：
- `需求分析/index.md`：需求总表加 `REQ-006 | 内部应用清单与可配置裁剪编译 | 进行中 | app-build | 见 … 的 AC-1～AC-8 | 链接`；变更记录加一行「新建需求卡…｜用户确认方案 A 并登记 TASK-006」；「更新日期」改 2026-12-23。
- `docs/开发文档/index.md`：各模块详细设计表加 `| [app-build](详细设计/app-build/README.md) | 内部应用清单与构建参数裁剪（APPS，默认全量） |`。
- `详细设计/测试设计/README.md`：模块索引加 `| app-build | [用例/app-build.md](用例/app-build.md) | 编写中 |`。
- `任务列表/index.md`：TASK-006 在总表与三张视图表中状态改「进行中」；总表与「按实施顺序」表的文档列改为 `[任务列表/plans/TASK-006.md](plans/TASK-006.md)`。

- [ ] **Step 5: 运行文档检查**

Run: `python3 tools/doc_kit/doc_lint.py`
Expected: 0 error（新增 4 份文档、4 个索引均无 error）

- [ ] **Step 6: 同步进度记忆「正在执行」**

进度行改为「文档基线已完成（Task 1/8），下一步 Task 2 清单与选择解析包」。

- [ ] **Step 7: 提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add docs/开发文档/需求分析 docs/开发文档/详细设计 docs/开发文档/index.md docs/开发文档/任务列表 docs/superpowers
git commit -m "docs(task-006): 登记内部应用裁剪构建的需求、设计、用例与计划"
```

---

### Task 2: 内部应用清单与后端选择解析包

**Files:**
- Create: `internal/internalapps/apps.json`
- Create: `internal/internalapps/internalapps.go`
- Create: `internal/internalapps/testdata/selection_cases.json`
- Test: `internal/internalapps/internalapps_test.go`（`package internalapps_test`）、`internal/internalapps/selection_ldflags_test.go`（`package internalapps`）

**Interfaces:**
- Produces（后续任务全部依赖这些名字）:

```go
type App struct { ID, Title, Icon, View string; Width, Height int; AdminOnly bool }  // json: id,title,icon,view,width,height,adminOnly
type Set map[string]struct{}
func Apps() []App                                   // 只读副本，顺序同清单
func All() Set
func ValidID(id string) bool
func ParseSelection(spec string) (Set, error)
func BuildSelection() (Set, error)                  // 等于 ParseSelection(包级变量 compileSelection)
func (s Set) Enabled(id string) bool                // nil 或空 Set 对任何 id 返回 false
func (s Set) IDs() []string                         // 按清单顺序
```

- 错误信息前缀固定为 `internal apps selection: `，三种错误分别为 `empty item`、`unknown app "<id>" (valid: <全部合法 ID，逗号+空格分隔>)`、`duplicate app "<id>"`。前端 Task 4 使用完全相同的文案。
- `testdata/selection_cases.json` 是前后端两个解析器共用的用例表（Task 4 的 TS 测试读取同一文件）。

- [ ] **Step 1: 写共享用例表 `testdata/selection_cases.json`**

```json
[
  { "spec": "", "ok": true, "ids": ["*"] },
  { "spec": "all", "ok": true, "ids": ["*"] },
  { "spec": "   ", "ok": true, "ids": ["*"] },
  { "spec": "files,settings", "ok": true, "ids": ["files", "settings"] },
  { "spec": " settings , files ", "ok": true, "ids": ["files", "settings"] },
  { "spec": "files,,settings", "ok": false },
  { "spec": "files,", "ok": false },
  { "spec": ",files", "ok": false },
  { "spec": "bogus", "ok": false },
  { "spec": "Files", "ok": false },
  { "spec": "all,files", "ok": false },
  { "spec": "files,files", "ok": false },
  { "spec": " files , files ", "ok": false }
]
```

`ids` 中的 `"*"` 表示清单里的全部应用（按清单顺序），这样以后新增应用（如 TASK-005）时用例表不用改。

- [ ] **Step 2: 写失败测试**

`internalapps_test.go`：

```go
func TestManifest(t *testing.T) {
	apps := internalapps.Apps()
	// 顺序即桌面顺序。
	wantIDs := []string{"files", "devices", "metrics", "apps", "settings"}
	// 期望值取自改造前的 web/src/apps/registry.ts。
	want := map[string]struct {
		title   string
		view    string
		w, h    int
	}{
		"files":   {"文件管理", "web/src/views/FilesView.vue", 960, 620},
		"devices": {"设备管理", "web/src/views/DeviceView.vue", 920, 640},
		"metrics": {"状态监控", "web/src/views/MetricsView.vue", 900, 620},
		"apps":    {"应用中心", "web/src/views/AppsView.vue", 900, 620},
		"settings": {"系统设置", "web/src/views/SettingsView.vue", 920, 640},
	}
	// 逐项断言：ID 顺序；Title/View/Width/Height 与 want 一致；Icon 非空；AdminOnly 为 false；ValidID(ID) 为 true；
	// view 指向的文件存在（清单路径相对仓库根，测试中为 "../../"+View）。
}

func TestParseSelectionCases(t *testing.T) {
	// 读取 testdata/selection_cases.json；ok 为 true 时 ParseSelection(spec).IDs() 等于期望（"*" 展开为 Apps() 的全部 ID），
	// ok 为 false 时返回错误且信息含 "internal apps selection: "。
}

func TestParseSelectionErrorListsValidApps(t *testing.T) {
	_, err := internalapps.ParseSelection("bogus")
	// err 非 nil；err.Error() 含 `unknown app "bogus"`，且含全部 5 个合法 ID。
}

func TestSetEnabledAndIDs(t *testing.T) {
	var nilSet internalapps.Set
	// nilSet.Enabled("files") 为 false。
	set, _ := internalapps.ParseSelection("settings,files")
	// set.Enabled("files")、set.Enabled("settings") 为 true；set.Enabled("devices")、set.Enabled("") 为 false；
	// set.IDs() 为 ["files", "settings"]（按清单顺序，而非输入顺序）；internalapps.All().IDs() 等于全部 5 个。
}
```

`selection_ldflags_test.go`（白盒）：

```go
func TestBuildSelectionUsesCompileSelection(t *testing.T) {
	old := compileSelection
	t.Cleanup(func() { compileSelection = old })

	compileSelection = ""
	// BuildSelection() 无错误，且结果等于 All()。
	compileSelection = "files,settings"
	// 无错误，IDs() 为 ["files", "settings"]。
	compileSelection = "bogus"
	// 返回错误，信息含 "bogus"。
}
```

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./internal/internalapps/`
Expected: FAIL（`no Go files` 或 `undefined: internalapps`）

- [ ] **Step 4: 写清单 `apps.json`**

```json
[
  { "id": "files", "title": "文件管理", "icon": "📁", "view": "web/src/views/FilesView.vue", "width": 960, "height": 620, "adminOnly": false },
  { "id": "devices", "title": "设备管理", "icon": "🖥", "view": "web/src/views/DeviceView.vue", "width": 920, "height": 640, "adminOnly": false },
  { "id": "metrics", "title": "状态监控", "icon": "📈", "view": "web/src/views/MetricsView.vue", "width": 900, "height": 620, "adminOnly": false },
  { "id": "apps", "title": "应用中心", "icon": "🧩", "view": "web/src/views/AppsView.vue", "width": 900, "height": 620, "adminOnly": false },
  { "id": "settings", "title": "系统设置", "icon": "⚙", "view": "web/src/views/SettingsView.vue", "width": 920, "height": 640, "adminOnly": false }
]
```

图标字符必须与改造前的 `registry.ts` 逐字节一致（emoji 可能带变体选择符），以 `git show HEAD:web/src/apps/registry.ts` 的输出为准复制，Step 7 会核对。

- [ ] **Step 5: 实现 `internalapps.go`**

- 包注释写明职责：维护内置（内部）应用清单与编译期选择，供 `httpapi` 与 `cmd/ffos` 按应用裁剪路由和后台任务。
- `//go:embed apps.json` 得到 `manifestJSON []byte`；`init()` 里用 `json.Decoder` + `DisallowUnknownFields` 解析为包级 `apps []App` 与 `appsByID map[string]App`，并校验：数组非空、`id` 匹配 `idPattern` 且唯一、`title`/`icon`/`view` 非空、`width`/`height` > 0；任何一项不满足即 `panic`（清单是编译期资产，损坏属于编程错误）。
- `var compileSelection string`：由构建命令 `-ldflags "-X ffos/internal/internalapps.compileSelection=<选择串>"` 注入，默认空串（全量）。
- `ParseSelection`：`strings.TrimSpace` 后为空或等于 `all` → `All()`；否则按 `,` 切分，每项 `TrimSpace`，空项报 `empty item`，`ValidID` 不通过报 `unknown app …`，已出现过报 `duplicate app …`。`TrimSpace` 只作用于整串和每一项的两端，不会把 `files,,settings` 这种空项变成合法输入。

- [ ] **Step 6: 运行测试确认通过**

Run: `go test ./internal/internalapps/ && gofmt -l internal/internalapps && go vet ./internal/internalapps/`
Expected: `ok`；`gofmt` 无输出；`vet` 无输出

- [ ] **Step 7: 核对清单与改造前的注册表完全一致**

Run（在仓库根执行）:

```bash
python3 - <<'EOF'
import json, re, subprocess
src = subprocess.check_output(["git", "show", "HEAD:web/src/apps/registry.ts"], text=True)
old = {}
for block in re.findall(r"\{[^{}]*\}", src):
    g = lambda k: re.search(k + r": '([^']*)'", block)
    old[g("id").group(1)] = (g("title").group(1), g("icon").group(1),
        int(re.search(r"defaultWidth: (\d+)", block).group(1)),
        int(re.search(r"defaultHeight: (\d+)", block).group(1)))
new = {a["id"]: (a["title"], a["icon"], a["width"], a["height"])
       for a in json.load(open("internal/internalapps/apps.json", encoding="utf-8"))}
assert list(old) == ["files", "devices", "metrics", "apps", "settings"], list(old)
assert old == new, (old, new)
print("manifest matches HEAD registry (5 apps)")
EOF
```

Expected: 输出 `manifest matches HEAD registry (5 apps)`

- [ ] **Step 8: 同步进度记忆，然后提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add internal/internalapps
git commit -m "feat(internalapps): 新增内部应用清单与编译期选择解析"
```

---

### Task 3: 后端按应用分组注册路由

**Files:**
- Modify: `internal/httpapi/server.go`（`Server` 字段、`ServerOption`、`NewServer`、`routes()`）
- Test: `internal/httpapi/internal_apps_test.go`（`package httpapi_test`）

**Interfaces:**
- Consumes: `internalapps.Set`、`Set.Enabled(id string) bool`、`internalapps.ParseSelection(spec string) (Set, error)`、`internalapps.Apps() []App`、`internalapps.All() Set`（Task 2）；测试环境 `newEnv`、`newEnvWithOpts`、`(*testEnv).request`（`auth_handlers_test.go`）。
- Produces: `func WithInternalApps(set internalapps.Set) ServerOption`（传 `nil` 时忽略，保持默认全量）；`NewServer` 不带该选项时等于全量，现有测试与调用方不需要改动。

- [ ] **Step 1: 写失败测试 `internal_apps_test.go`**

```go
package httpapi_test

// routeOwners 列出 httpapi 注册的每一条路由及其归属的内部应用；"" 表示核心路由，始终注册。
// 新增或删除路由而未同步本表时，TestInternalAppRouteOwnership 会失败。
var routeOwners = map[string]string{
	// 核心：初始化、登录会话、本人改密。
	"GET /api/v1/setup/status":            "",
	"POST /api/v1/setup":                  "",
	"POST /api/v1/auth/login":             "",
	"GET /api/v1/auth/me":                 "",
	"POST /api/v1/auth/logout":            "",
	"POST /api/v1/users/{id}/password":    "",
	// settings：用户管理、审计查询、系统设置、Docker 设置。
	"GET /api/v1/users":                   "settings",
	"POST /api/v1/users":                  "settings",
	"PATCH /api/v1/users/{id}":            "settings",
	"DELETE /api/v1/users/{id}":           "settings",
	"GET /api/v1/audit/logs":              "settings",
	"GET /api/v1/settings":                "settings",
	"PATCH /api/v1/settings":              "settings",
	"GET /api/v1/docker/settings":         "settings",
	"PATCH /api/v1/docker/settings":       "settings",
	// devices：设备信息与挂载/网络变更。
	"GET /api/v1/device/info":             "devices",
	"GET /api/v1/device/storage":          "devices",
	"GET /api/v1/device/network":          "devices",
	"GET /api/v1/device/sensors":          "devices",
	"GET /api/v1/device/peripherals":      "devices",
	"POST /api/v1/device/storage/mount":   "devices",
	"POST /api/v1/device/storage/unmount": "devices",
	"PATCH /api/v1/device/network/{iface}": "devices",
	// files：文件根授权与文件操作。
	"GET /api/v1/files/roots":                "files",
	"GET /api/v1/file-roots":                 "files",
	"GET /api/v1/users/{id}/file-roots":      "files",
	"PUT /api/v1/users/{id}/file-roots":      "files",
	"GET /api/v1/files/list":                 "files",
	"GET /api/v1/files/stat":                 "files",
	"POST /api/v1/files/mkdir":               "files",
	"POST /api/v1/files/rename":              "files",
	"POST /api/v1/files/copy":                "files",
	"POST /api/v1/files/move":                "files",
	"POST /api/v1/files/delete":              "files",
	"POST /api/v1/files/upload":              "files",
	"GET /api/v1/files/download":             "files",
	"GET /api/v1/files/search":               "files",
	// apps：应用中心与统一网关（/apps/ 由 s.mux.Handle 注册，模式不带方法前缀）。
	"GET /api/v1/apps":             "apps",
	"POST /api/v1/apps/install":    "apps",
	"DELETE /api/v1/apps/{id}":     "apps",
	"POST /api/v1/apps/{id}/start": "apps",
	"POST /api/v1/apps/{id}/stop":  "apps",
	"POST /api/v1/apps/{id}/restart": "apps",
	"PATCH /api/v1/apps/{id}":      "apps",
	"GET /api/v1/apps/{id}/logs":   "apps",
	"GET /api/v1/apps/{id}/icon":   "apps",
	"/apps/":                       "apps",
	// metrics：当前快照、历史与 WebSocket。
	"GET /api/v1/metrics/current": "metrics",
	"GET /api/v1/metrics/history": "metrics",
	"GET /api/v1/ws":              "metrics",
}

// muxPattern 匹配 s.mux.Handle / s.mux.HandleFunc 的第一个字符串字面量参数。
var muxPattern = regexp.MustCompile(`s\.mux\.Handle(?:Func)?\(\s*"([^"]+)"`)

// sourceRoutes 从包内非测试源码抽取全部已注册的 mux 模式。
func sourceRoutes(t *testing.T) map[string]bool { /* filepath.Glob("*.go")，跳过 _test.go，逐文件 FindAllStringSubmatch */ }

// requestPath 把路由模式转成可直接请求的方法与路径（填充路径参数；网关前缀补一段探测路径）。
func requestPath(pattern string) (method, path string) { /* "/apps/" → ("GET", "/apps/probe/")；{id}→1；{iface}→eth0 */ }

func TestInternalAppRouteOwnership(t *testing.T) {
	// 1) 归属表与源码双向一致：每条已注册路由都必须归类，表中不得有源码里已不存在的路由。
	// 2) 默认构造（newEnv(t, nil)，不传 WithInternalApps）等于全量：逐条请求 routeOwners，状态码都不是 404。
	// 3) 对 internalapps.Apps() 的每个应用 A：newEnvWithOpts(t, nil, httpapi.WithInternalApps(ParseSelection(A.ID)))，
	//    逐条请求 routeOwners：归属为 "" 或 A 的路由状态码不是 404；其余应用的路由状态码必须是 404。
	// 全程不带 Cookie：已注册的受保护接口返回 401（非 404），未注册的直接 404。
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/httpapi/ -run TestInternalAppRouteOwnership`
Expected: 构建失败 `undefined: httpapi.WithInternalApps`

- [ ] **Step 3: 改造 `server.go`**

- `Server` 增加字段 `internalApps internalapps.Set`（注释写明：编译期启用的内部应用集合，决定注册哪些应用的路由、构造哪些服务）。
- 新增 `WithInternalApps`（写法与 `WithPlatform` 一致：`nil` 时忽略）。
- `NewServer`：结构体字面量只保留 `db`、`cfg`、`now`、`internalApps: internalapps.All()`；`audit`/`limiter`/`ipLimiter` 的创建位置不变；**选项循环移到服务构造之前**；随后按需构造——仅当应用启用且未被选项注入时创建默认实例（`devices` → `ubuntu.New`，`files` → `files.NewService`，`apps` → `apps.NewManager`，`settings` → `dockerdaemon.New`，`metrics` → `Collector`/`History`/`Hub` 三者）；`s.gateway = gateway.New(s.appsMgr)` 改为仅当 `apps` 启用时构造；未启用应用的字段保持 nil，对应路由不注册，不会访问 nil。
- `routes()` 改为：先 `s.registerCoreRoutes()`，再对 `settings`/`devices`/`files`/`apps`/`metrics` 各判断一次 `s.internalApps.Enabled(<id>)` 后调用对应的 `register<Name>Routes()`。六个 `register*Routes` 方法按 `routeOwners` 的分组原样搬移现有的 `HandleFunc`/`Handle` 调用与中文注释，不增不减。
- 同步 `NewServer` 的文档注释：未传 `WithInternalApps` 时默认全量；各服务按启用的应用构造。
- 原结构体字面量里 `dataRoot` 的回退逻辑（`cfg.DataRoot` 为空时用 `cfg.DataDir`）与 `apps.ManagerOptions` 的取值保持不变。

- [ ] **Step 4: 运行测试确认通过，并确认既有测试不受影响**

Run: `go test ./internal/httpapi/ && gofmt -l internal/httpapi && go vet ./internal/httpapi/`
Expected: `ok`；`gofmt`、`vet` 无输出（含既有的 12 个测试文件与 `TestInternalAppRouteOwnership`）

- [ ] **Step 5: 同步进度记忆，然后提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add internal/httpapi/server.go internal/httpapi/internal_apps_test.go
git commit -m "refactor(httpapi): 按内部应用分组注册路由并按需构造服务"
```

---

### Task 4: 前端裁剪（Vite 插件、虚拟模块与注册表接入）

**Files:**
- Create: `web/build/internal-apps.ts`（构建期插件，不放 `src/`；与项目根的临时产物目录 `build/` 无关）
- Test: `web/build/internal-apps.test.ts`、`web/src/apps/registry.test.ts`（追加用例）
- Modify: `web/vite.config.ts`、`web/src/env.d.ts`、`web/src/apps/registry.ts`

**Interfaces:**
- Consumes: `internal/internalapps/apps.json`、`internal/internalapps/testdata/selection_cases.json`（Task 2）。
- Produces:

```ts
// web/build/internal-apps.ts
export interface InternalApp { id: string; title: string; icon: string; view: string; width: number; height: number; adminOnly: boolean }
export const VIRTUAL_MODULE_ID = 'virtual:ffos-internal-apps'
export const SELECTION_FILE = 'ffos-internal-apps.json'
export function loadManifest(repoRoot: string): InternalApp[]
export function parseSelection(spec: string | undefined, manifest: readonly InternalApp[]): string[]  // 按清单顺序；非法时 throw Error
export function renderVirtualModule(manifest: readonly InternalApp[], enabledIds: readonly string[], repoRoot: string): string
export function ffosInternalAppsPlugin(options: { repoRoot: string; env?: Record<string, string | undefined> }): Plugin  // 具名导出
```

```ts
// 虚拟模块 virtual:ffos-internal-apps（构建期生成）
export const BUILTIN_APPS: AppDef[]              // 只含启用项，顺序同清单，元数据取自清单
export const ENABLED_INTERNAL_APP_IDS: string[]  // 启用的内部应用 ID
// web/src/apps/registry.ts 新增
export function isInternalAppEnabled(id: string): boolean
```

- 构建输入：环境变量 `FFOS_APPS`（未设置或空 = 全部）。构建输出：`web/dist/ffos-internal-apps.json`，内容 `{"apps":[…]}`（按清单顺序）。Task 6 的自检与 Task 7 的脚本读取该文件。

- [ ] **Step 1: 写失败测试 `web/build/internal-apps.test.ts`**

文件首行 `// @vitest-environment node`。用例：
- 「loadManifest」：`loadManifest(REPO_ROOT)` 的 ID 顺序为 `['files','devices','metrics','apps','settings']`，每个 `view` 以 `web/src/views/` 开头。
- 「loadManifest 拒绝坏清单」：在 `os.tmpdir()` 下建临时仓库（`internal/internalapps/apps.json` + `web/src/views/A.vue` 空文件），四种坏清单各断言 `toThrow`：未知字段、重复 `id`、`id` 不匹配 `^[a-z][a-z0-9-]*$`、`view` 指向不存在的文件；结束后删除临时目录。
- 「parseSelection」：`it.each(共享用例表)`，`ok` 为 true 时返回值等于期望（`"*"` 展开为清单全部 ID），为 false 时 `toThrow(/internal apps selection:/)`。
- 「未知 ID 的错误信息列出全部合法 ID」：`parseSelection('bogus', apps)` 抛出的信息匹配 `/unknown app "bogus".*files, devices, metrics, apps, settings/`（与 Go 端文案一致）。
- 「renderVirtualModule」：对 `['files','settings']`，代码包含 `<REPO_ROOT>/web/src/views/FilesView.vue` 与 `…/SettingsView.vue`，不匹配 `/DeviceView|MetricsView|AppsView/`，并包含 `export const ENABLED_INTERNAL_APP_IDS = ["files", "settings"]`；对 `['files']`，包含 `"title": "文件管理"`、`"defaultWidth": 960`、`"defaultHeight": 620`、`"kind": "native"`；`adminOnly` 为 true 的条目包含 `"adminOnly": true`。
- 「ffosInternalAppsPlugin」：
  - 先调用 `configResolved`，再断言 `resolveId(VIRTUAL_MODULE_ID)` 返回 `'\0virtual:ffos-internal-apps'`，`load(该 id)` 返回渲染代码。
  - `env = { FFOS_APPS: 'bogus' }` 时 `configResolved` 抛出的信息匹配 `/unknown app "bogus".*files, devices, metrics, apps, settings/`。
  - 「vitest 下忽略 FFOS_APPS」：`env = { VITEST: 'true', FFOS_APPS: 'bogus' }` 时 `configResolved` 不抛错，渲染代码包含全部 5 个 ID。
  - `env = { FFOS_APPS: 'files,settings' }` 时，用 `this = { emitFile }`（`vi.fn()`）调用 `generateBundle`，断言 `emitFile` 被以 `{ type: 'asset', fileName: 'ffos-internal-apps.json', source: '{"apps":["files","settings"]}' }` 调用。

- [ ] **Step 2: 运行测试确认失败**

Run: `npm --prefix web test -- build/internal-apps`
Expected: FAIL（`Failed to load url ./internal-apps` 或 `Failed to resolve import`）

- [ ] **Step 3: 实现 `web/build/internal-apps.ts`**

- `loadManifest`：`readFileSync(path.join(repoRoot, 'internal/internalapps/apps.json'))` + `JSON.parse`；逐条校验键集合恰为 7 个字段、类型正确、`id` 合法且唯一、`view` 以 `web/` 开头且文件存在、`width`/`height` > 0；不满足即 `throw new Error('internal apps manifest: …')`。
- `parseSelection`：规则与错误文案同 Task 2（前缀 `internal apps selection: `）；`undefined`、空串、`all` 返回清单全部 ID；`settings,files` 返回 `['files','settings']`（按清单顺序）。
- `renderVirtualModule`：每个启用应用生成一行 `import __ffos_view_<序号> from '<repoRoot>/<view 的绝对路径>'`；`BUILTIN_APPS` 的每个对象用 `JSON.stringify({ id, title, icon, kind: 'native', component: 占位符, defaultWidth, defaultHeight, adminOnly }, null, 2)` 生成后再把 `"component": "<占位符>"` 替换为导入的变量名（`adminOnly` 为 false 时不输出该键，与改造前的对象形状一致）；最后一行 `export const ENABLED_INTERNAL_APP_IDS = <JSON.stringify(enabledIds)>`。
- 插件钩子：
  - `configResolved`：`loadManifest` 并解析选择；`env.VITEST === 'true'` 时强制按空串（全量）解析。此时构建尚未清空输出目录，校验失败不会破坏 `web/dist`。
  - `resolveId`/`load`：虚拟模块的标准写法（`\0` 前缀）。
  - `generateBundle`：`this.emitFile` 写入选择标记。
- 函数、导出常量与钩子都写中文注释（用途/参数/返回/错误/注意）。

- [ ] **Step 4: 运行测试确认通过**

Run: `npm --prefix web test -- build/internal-apps`
Expected: 全部 PASS

- [ ] **Step 5: 给 `registry.test.ts` 追加失败用例**

```ts
import manifest from '../../../internal/internalapps/apps.json'
// …
it('内置应用与 internal/internalapps/apps.json 一致：顺序、标题、图标与窗口尺寸', () => {
  expect(BUILTIN_APPS.map((app) => app.id)).toEqual(manifest.map((app) => app.id))
  manifest.forEach((entry, i) => {
    expect(BUILTIN_APPS[i]).toMatchObject({ title: entry.title, icon: entry.icon, defaultWidth: entry.width, defaultHeight: entry.height, kind: 'native' })
  })
})
it('未设置 FFOS_APPS 时启用全部内部应用', () => {
  for (const entry of manifest) expect(isInternalAppEnabled(entry.id)).toBe(true)
  expect(isInternalAppEnabled('not-an-app')).toBe(false)
})
```

Run: `npm --prefix web test -- src/apps/registry`
Expected: FAIL（`isInternalAppEnabled` 未导出）

- [ ] **Step 6: 接入虚拟模块**

`web/src/apps/registry.ts`：删除 5 个视图的静态 import；`import { BUILTIN_APPS as ENABLED_BUILTIN_APPS, ENABLED_INTERNAL_APP_IDS } from 'virtual:ffos-internal-apps'`；`export const BUILTIN_APPS: AppDef[] = ENABLED_BUILTIN_APPS`；新增 `isInternalAppEnabled`（每次调用都读 `ENABLED_INTERNAL_APP_IDS.includes(id)`，不要在模块顶层缓存）；`AppDef`、`getApps` 不变。

`web/src/env.d.ts` 追加：

```ts
declare module 'virtual:ffos-internal-apps' {
  import type { AppDef } from './apps/registry'
  /** 本次构建启用的内置应用（只含启用项，顺序与 internal/internalapps/apps.json 一致）。 */
  export const BUILTIN_APPS: AppDef[]
  /** 本次构建启用的内部应用 ID。 */
  export const ENABLED_INTERNAL_APP_IDS: string[]
}
```

`web/vite.config.ts`：

```ts
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { ffosInternalAppsPlugin } from './build/internal-apps'

// Vite 构建与 Vitest 测试配置（Node 18 兼容：固定 Vite 5）。

// 本文件位于 web/，仓库根是上一级；内部应用清单与视图路径都相对仓库根解析。
const repoRoot = fileURLToPath(new URL('..', import.meta.url))

export default defineConfig({
  // 内部应用裁剪：按环境变量 FFOS_APPS 只打包选中的内置应用视图（规则见 build/internal-apps.ts）。
  plugins: [vue(), ffosInternalAppsPlugin({ repoRoot })],
  base: '/',
  build: { outDir: 'dist', emptyOutDir: true },
  test: { environment: 'jsdom', globals: true, setupFiles: ['./src/test/setup.ts'] },
})
```

- [ ] **Step 7: 运行前端测试与类型检查**

Run: `make web-test`
Expected: 全部 PASS（既有用例含「渲染 5 个内置桌面图标」不变）

Run: `(cd web && npx vue-tsc --noEmit)`
Expected: 无输出，退出码 0

- [ ] **Step 8: 验证真实裁剪构建，然后恢复入库产物**

Run: `(cd web && FFOS_APPS=files,settings npx vite build --outDir ../build/web-dist-trim --emptyOutDir)`
Expected: 构建成功；`build/web-dist-trim/ffos-internal-apps.json` 内容为 `{"apps":["files","settings"]}`；`grep -l -E 'device-view|metrics-view|apps-view' build/web-dist-trim/assets/*` 无输出；`grep -l 'files-view' build/web-dist-trim/assets/*` 命中文件；`grep -l -E '设备管理|应用中心' build/web-dist-trim/assets/*` 无输出（未选应用的标题不进产物；「状态监控」是「状态监控设置」的子串，不作断言）

Run: `make web-build`
Expected: 成功；`web/dist/ffos-internal-apps.json` 的 `apps` 为全部 5 个（恢复入库产物为全量基线）

- [ ] **Step 9: 同步进度记忆，然后提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add web/build web/vite.config.ts web/src/env.d.ts web/src/apps web/dist
git commit -m "feat(web): 按构建参数裁剪内置应用视图"
```

---

### Task 5: 跨应用页面按启用情况降级

**Files:**
- Modify: `web/src/views/SettingsView.vue`、`web/src/shell/DesktopShell.vue`
- Test: `web/src/views/SettingsView.trimmed.test.ts`、`web/src/shell/DesktopShell.trimmed.test.ts`

**Interfaces:**
- Consumes: `isInternalAppEnabled(id: string): boolean`（`web/src/apps/registry.ts`，Task 4）；虚拟模块 `virtual:ffos-internal-apps` 的两个导出。

- [ ] **Step 1: 写失败测试 `SettingsView.trimmed.test.ts`**

- 三个 `api/users`、`api/files`、`api/settings` 的 `vi.mock` 与默认返回值照抄 `SettingsView.test.ts`。
- 用可原地修改的数组控制「本构建启用的应用」：

```ts
const trimmed = vi.hoisted(() => ({ enabled: [] as string[] }))

vi.mock('virtual:ffos-internal-apps', async (importOriginal) => {
  const actual = await importOriginal<typeof import('virtual:ffos-internal-apps')>()
  return { ...actual, ENABLED_INTERNAL_APP_IDS: trimmed.enabled }
})
```

- `beforeEach` 里 `trimmed.enabled.length = 0`。用例：
  - 「仅启用 settings：只显示用户管理，不请求文件空间与监控设置接口」：`enabled = ['settings']`；`tab-users` 存在；`tab-roots`、`tab-grants`、`tab-metrics` 不存在；`getFileRoots`、`getSettings` 未被调用；`listUsers` 调用 1 次。
  - 「启用 settings 与 metrics：显示监控设置，不显示文件页签」：`['settings','metrics']`；`tab-metrics` 存在；`tab-roots`、`tab-grants` 不存在；`getSettings` 调用 1 次；`getFileRoots` 未被调用。
  - 「启用 settings 与 files：显示文件页签，不显示监控设置」：`['settings','files']`；`tab-roots`、`tab-grants` 存在；`tab-metrics` 不存在；`getFileRoots` 被调用；`getSettings` 未被调用。

- [ ] **Step 2: 写失败测试 `DesktopShell.trimmed.test.ts`**

- `vi.mock('../api/apps', …)`、`mountShell()` 照抄 `DesktopShell.test.ts`。
- 虚拟模块 mock 为静态值：`enabled = ['files','settings']`，返回 `{ ...actual, BUILTIN_APPS: actual.BUILTIN_APPS.filter((app) => enabled.includes(app.id)), ENABLED_INTERNAL_APP_IDS: enabled }`。
- 用例「apps 未编入本构建：桌面只显示启用的内置应用且不请求应用列表」：`listApps` 未被调用；`[data-testid^="app-icon-"]` 的 `data-testid` 列表为 `['app-icon-files', 'app-icon-settings']`。

- [ ] **Step 3: 运行测试确认失败**

Run: `npm --prefix web test -- SettingsView.trimmed DesktopShell.trimmed`
Expected: FAIL（SettingsView 仍渲染被裁应用的页签；DesktopShell 仍调用 `listApps`）

- [ ] **Step 4: 改造两个组件**

`SettingsView.vue`（`<script setup>` 内）：

```ts
import { isInternalAppEnabled } from '../apps/registry'
/** 文件管理是否编入本构建：「文件空间」「用户授权」页签依赖文件根接口，未编入时隐藏。 */
const filesEnabled = isInternalAppEnabled('files')
/** 状态监控是否编入本构建：「监控设置」页签在监控未编入时没有意义，隐藏。 */
const metricsEnabled = isInternalAppEnabled('metrics')
```

- `tab-roots`、`tab-grants` 两个页签按钮与 `panel-roots`、`panel-grants` 两个面板加 `v-if="filesEnabled"`；`tab-metrics` 按钮与 `panel-metrics` 面板加 `v-if="metricsEnabled"`（面板保留原有的 `v-show`）。
- `onMounted` 只加载已编入应用依赖的数据：`loadUsers()` 始终执行；`loadRoots()` 仅当 `filesEnabled`；`loadMetricsSettings()` 仅当 `metricsEnabled`。

`DesktopShell.vue` 的 `onMounted`：

```ts
onMounted(() => {
  // 应用中心未编入本构建时后端不提供 /api/v1/apps，跳过加载，避免无意义的 404。
  if (!isInternalAppEnabled('apps')) return
  // 加载已安装应用；失败时桌面仍可展示内置应用。
  void appsStore.load().catch(() => {})
})
```

- [ ] **Step 5: 运行测试确认通过**

Run: `make web-test && (cd web && npx vue-tsc --noEmit)`
Expected: 全部 PASS；类型检查无输出（`SettingsView.test.ts`、`DesktopShell.test.ts` 的全量用例不变）

- [ ] **Step 6: 重建入库产物**

Run: `make web-build`
Expected: 成功；`web/dist/ffos-internal-apps.json` 的 `apps` 为全部 5 个

- [ ] **Step 7: 同步进度记忆，然后提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add web/src/views/SettingsView.vue web/src/shell/DesktopShell.vue web/src/views/SettingsView.trimmed.test.ts web/src/shell/DesktopShell.trimmed.test.ts web/dist
git commit -m "feat(web): 跨应用页面按启用应用隐藏依赖页签"
```

---

### Task 6: 启动入口按选择装配并自检前后端一致

**Files:**
- Create: `internal/internalapps/selection_file.go`（`ParseSelectionFile`）、测试并入 `internalapps_test.go`
- Modify: `web/embed.go`（常量）、`cmd/ffos/main.go`
- Test: `cmd/ffos/serve_selection_test.go`（`package main`）

**Interfaces:**
- Consumes: `internalapps.BuildSelection() (Set, error)`、`Set.Enabled(id)`、`Set.IDs() []string`、`ValidID(id)`（Task 2）；选择标记文件 `web/dist/ffos-internal-apps.json`（Task 4）。
- Produces:

```go
// internal/internalapps
func ParseSelectionFile(data []byte) ([]string, error)   // 解析 {"apps":[…]}；空数组、非法 ID、重复 ID、未知字段均报错
// web
const InternalAppsSelectionFile = "dist/ffos-internal-apps.json"
// cmd/ffos
type serveComponents struct { fileSvc *files.Service; manager *apps.Manager; hub *metrics.Hub; history *metrics.History; collector *metrics.Collector }
func (c *serveComponents) serverOptions() []httpapi.ServerOption
func (c *serveComponents) flushHistory(ctx context.Context) error   // history 为 nil 时返回 nil
func startComponents(ctx context.Context, cfg config.Config, db *sql.DB, selection internalapps.Set) (*serveComponents, error)
func checkSelectionConsistency(assets fs.FS, selection internalapps.Set) error
```

- `ffos serve` 的启动顺序固定为：① `BuildSelection()` 非法 → 退出 1；② `checkSelectionConsistency(web.Assets, selection)` 不一致 → 退出 1；③ 创建数据目录、打开并迁移数据库、初始化 token、启动 `runAuditPrune`（始终）；④ `startComponents` 失败 → 退出 1。①② 在任何目录或数据库副作用之前。

- [ ] **Step 1: 写失败测试**

`cmd/ffos/serve_selection_test.go`：

```go
// newSelectionDB 建临时 SQLite 并迁移。
func newSelectionDB(t *testing.T) *sql.DB

func TestStartComponentsSelection(t *testing.T) {
	db := newSelectionDB(t)
	cases := []struct {
		spec                 string
		files, apps, metrics bool
	}{
		{spec: "settings"},
		{spec: "files,metrics", files: true, metrics: true},
		{spec: "files,apps", files: true, apps: true},
	}
	// 每个用例：cfg 的 DataRoot/DataDir/AppsDir/RunDir 都指向独立的 t.TempDir()；
	// 调用 startComponents(ctx, cfg, db, ParseSelection(spec))；
	// 断言 (fileSvc != nil) == files、(manager != nil) == apps、(collector != nil) == metrics（history、hub 与 collector 同态）；
	// files 为 true 时 <DataRoot>/files 目录存在，为 false 时 stat 返回 fs.ErrNotExist；最后 cancel()。
}

func TestStartComponentsEnsureRootFailure(t *testing.T) {
	// cfg.DataRoot 指向一个已存在的普通文件；选择含 files；startComponents 返回错误，错误信息含 "ensure files root"。
}

func TestCheckSelectionConsistency(t *testing.T) {
	files, _ := internalapps.ParseSelection("files")
	// 无标记文件（fstest.MapFS{}）→ nil
	// 标记 {"apps":["files"]} → nil
	// 标记 {"apps":["files","settings"]}（全量 dist + 仅 files 的编译选择）→ 错误，信息含 "files, settings" 与 "make build"
	// 标记 {"apps":"files"}（损坏）→ 错误
}
```

`internalapps_test.go` 追加：

```go
func TestParseSelectionFile(t *testing.T) {
	// []byte(`{"apps":["files","settings"]}`) → ["files","settings"]
	// {"apps":[]}、{"apps":["files","files"]}、{"apps":["bogus"]}、{"apps":["files"],"x":1} → 均返回错误
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/internalapps/ ./cmd/ffos/`
Expected: FAIL（`undefined: ParseSelectionFile`、`undefined: startComponents` 等）

- [ ] **Step 3: 实现**

- `selection_file.go`：`json.Decoder` + `DisallowUnknownFields` 解析到 `struct { Apps []string \`json:"apps"\` }`；空数组、`!ValidID`、重复分别报错（前缀 `internal apps selection file: `）。
- `web/embed.go`：新增常量 `InternalAppsSelectionFile`（注释写明由 Vite 插件生成、`serve` 启动时读取）。
- `cmd/ffos/main.go`：
  - `checkSelectionConsistency`：`fs.ReadFile(assets, web.InternalAppsSelectionFile)`；`errors.Is(err, fs.ErrNotExist)` → 返回 nil（旧产物无标记，不拦截）；其它读错误与解析错误原样包装返回；`ParseSelectionFile` 的结果与 `selection.IDs()` 逐项比较，不一致时返回错误 `embedded frontend apps <嵌入侧 ID> do not match compiled apps <编译侧 ID>; rebuild with "make build"`（ID 列表用 `, ` 连接，如 `files, settings`）。
  - `serveComponents`/`startComponents`：把 `runServe` 里 metrics、apps、files 三段初始化代码原样搬进对应的 `if selection.Enabled(<id>)` 分支（`loadMetricsSettings`、`runHistoryCleanup` 与 `FFOS_APPS_DIR`/`FFOS_RUN_DIR`/`FFOS_UNIT_DIR` 环境变量覆盖逻辑保持不变）；`EnsureRoot` 失败时返回 `fmt.Errorf("ensure files root: %w", err)`。
  - `serverOptions()`：按非 nil 字段追加 `httpapi.WithFiles`、`httpapi.WithMetrics`、`httpapi.WithApps`。
  - `runServe` 按上面「启动顺序」改写；`NewServer(db, cfg, comps.serverOptions()...)`；退出时的 `history.Flush` 改为 `comps.flushHistory(shutdownCtx)`；错误输出前缀保持 `serve: `。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/internalapps/ ./cmd/ffos/ ./web/ && gofmt -l internal cmd && go vet ./internal/internalapps/ ./cmd/ffos/`
Expected: `ok`；`gofmt`、`vet` 无输出

- [ ] **Step 5: 同步进度记忆，然后提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add internal/internalapps cmd/ffos web/embed.go
git commit -m "feat(ffos): serve 按编译期选择装配后台组件并自检前后端一致"
```

---

### Task 7: 构建参数与端到端裁剪验证

**Files:**
- Modify: `Makefile`
- Create: `tests/build_selection_test.sh`

**Interfaces:**
- Consumes: Task 2～Task 6 的全部产出。
- Produces: `make build APPS=<选择> OUTPUT=<路径>`、`make build-linux-amd64|arm64 APPS=<选择>`、`make test-build-selection`；脚本全部通过时最后一行输出 `FFOS_BUILD_SELECTION_OK`；监听地址可用 `FFOS_SEL_TEST_ADDR` 覆盖（默认 `127.0.0.1:18090`）。

- [ ] **Step 1: 写验证脚本 `tests/build_selection_test.sh`，先确认它在旧 Makefile 上失败**

脚本结构照 `tests/integration/run.sh`（`set -euo pipefail`、`log`/`fail`、`trap cleanup EXIT`、`req`/`expect`/`json_path`；初始化流程为读 `<data_root>/data/setup-token` → `POST /api/v1/setup` → 取 Cookie 与 CSRF）。密码用脚本内变量，不写进仓库其它文件。步骤：

1. **构建参数展开**（`make -n`，不实际构建）：
   - `make -n build APPS="files, settings" OUTPUT=build/x` 的输出同时包含 `FFOS_APPS="files,settings"` 与 `-X ffos/internal/internalapps.compileSelection=files,settings`（含空格的选择被规范化为同一条串）。
   - `make -n build APPS=all` 的输出包含 `compileSelection=all`；`make -n build` 与 `make -n ffos-app` 的输出都不包含 `compileSelection`。
   - `make -n build-linux-arm64 APPS=settings` 的输出包含 `compileSelection=settings`。
2. **非法选择**：`make build APPS=bogus OUTPUT="$TMP/should-not-exist"` 失败；输出含 `unknown app "bogus"` 与 5 个合法 ID；`$TMP/should-not-exist` 不存在；`web/dist/index.html` 的 sha256 与执行前相同（校验发生在清空输出目录之前）。
3. **裁剪构建 A**：`make build APPS="files, settings" OUTPUT=build/ffos-files-settings` 成功；`web/dist/ffos-internal-apps.json` 的 `apps` 为 `["files","settings"]`；`web/dist/assets/*` 含 `files-view`、`settings-view`，不含 `device-view`、`metrics-view`、`apps-view`，也不含 `设备管理`、`应用中心`（未选应用的标题）。
4. **启动 A 并断言路由**（临时 `data_root`，`listen_addr` 指向测试地址）：
   - 核心：`GET /api/v1/setup/status` 200；`GET /api/v1/auth/me` 200；`POST /api/v1/users/<admin id>/password` 204。
   - 选中：`GET /api/v1/files/roots` 200、`GET /api/v1/settings` 200、`GET /api/v1/users` 200；`<data_root>/files` 目录存在。
   - 未选（全部 404）：`GET /api/v1/device/info`、`/api/v1/device/storage`、`/api/v1/metrics/current`、`/api/v1/metrics/history`、`/api/v1/apps`、`/api/v1/ws`、`/apps/com.example.static-hello/`；`POST /api/v1/apps/install`（带 Cookie 与 CSRF）；未登录的 `GET /api/v1/apps`。
5. **裁剪构建 B**：`make build APPS=settings OUTPUT=build/ffos-settings` 成功；启动后 `<data_root>/files` 不存在；`GET /api/v1/files/roots` 404；`GET /api/v1/users` 200、`GET /api/v1/settings` 200。
6. **注入非法选择的二进制**：`CGO_ENABLED=0 go build -trimpath -ldflags "-X ffos/internal/internalapps.compileSelection=bogus" -o build/ffos-bogus ./cmd/ffos`；执行 `serve --config <指向全新 data_root>` 退出码为 1，错误输出含 `bogus` 与 5 个合法 ID；该 `data_root` 下的 `data` 目录不存在（校验先于副作用）。
7. **前后端不一致**：`make web-build` 恢复全量前端后，`CGO_ENABLED=0 go build -trimpath -ldflags "-X ffos/internal/internalapps.compileSelection=files" -o build/ffos-mismatch ./cmd/ffos`；`serve` 退出码为 1，错误输出含 `make build`。
8. **收尾**：`web/dist/ffos-internal-apps.json` 的 `apps` 为全部 5 个；输出 `FFOS_BUILD_SELECTION_OK`。

脚本结束时 `web/dist` 必须是全量产物。脚本中途失败时不恢复（保留现场），因此本任务及文档里都要写明用 `make web-build` 恢复。

Run: `bash tests/build_selection_test.sh`
Expected: FAIL（步骤 1：`make -n build APPS=…` 的输出不含 `FFOS_APPS` 与 `compileSelection`）

- [ ] **Step 2: 改 Makefile**

```make
VERSION ?= dev
GO ?= go
# 内部应用裁剪：留空或 all 表示全部内部应用；否则为逗号分隔的应用 ID
# （合法 ID 见 internal/internalapps/apps.json）。前后端共用同一条选择串。
APPS ?=
# ffos 二进制输出路径（交叉编译目标使用各自的固定输出名）。
OUTPUT ?= build/ffos

empty :=
space := $(empty) $(empty)
# 去掉 APPS 中的全部空格：前端环境变量与后端 -ldflags 必须拿到完全相同的选择串，
# 否则 "files, settings" 会被 -ldflags 处的 shell 拆词。
APPS_ARG := $(subst $(space),,$(APPS))
VERSION_LDFLAGS = -s -w -X main.version=$(VERSION)
LDFLAGS = $(VERSION_LDFLAGS) $(if $(APPS_ARG),-X ffos/internal/internalapps.compileSelection=$(APPS_ARG))
```

- `web-build`：`FFOS_APPS="$(APPS_ARG)" npm --prefix web run build`。
- `build`：`web-build` 之后 `mkdir -p $(dir $(OUTPUT))`，再 `go build … -ldflags="$(LDFLAGS)" -o $(OUTPUT) ./cmd/ffos`（其余参数不变）。
- `build-linux-amd64`、`build-linux-arm64`：不变（递归展开的 `LDFLAGS` 已带上选择）。
- `ffos-app`：改用 `-ldflags="$(VERSION_LDFLAGS)"`（CLI 不链接 `internalapps`，行为与改造前一致）。
- `.PHONY` 与目标列表增加 `test-build-selection: bash tests/build_selection_test.sh`，注释写「端到端验证内部应用裁剪构建（会临时改写 web/dist，结束时恢复为全量）」。

- [ ] **Step 3: 运行验证脚本确认通过**

Run: `bash tests/build_selection_test.sh 2>&1 | tee build/task-006-build-selection.log`
Expected: 最后一行 `FFOS_BUILD_SELECTION_OK`

- [ ] **Step 4: 同步进度记忆，然后提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add Makefile tests/build_selection_test.sh
git commit -m "build(make): 支持 APPS/OUTPUT 裁剪构建参数并增加端到端验证脚本"
```

---

### Task 8: 文档回填与全量验证

**Files:**
- Modify: `docs/deploy.md`（「2. 安装二进制」之后新增「2.1 按内部应用裁剪构建（可选）」）
- Modify: `README.md`（「快速开始」的「1. 构建」之后新增「按需裁剪内置应用」小节；「本地开发与测试」的目标表增加 `make test-build-selection`）
- Modify: `docs/开发文档/详细设计/ffos/README.md`、`docs/开发文档/详细设计/app-build/README.md`
- Modify: `docs/开发文档/需求分析/REQ-006-internal-app-build.md`、`docs/开发文档/需求分析/index.md`
- Modify: `docs/开发文档/详细设计/测试设计/用例/app-build.md`、`docs/开发文档/详细设计/测试设计/README.md`
- Modify: `docs/开发文档/任务列表/plans/TASK-006.md`、`docs/开发文档/任务列表/index.md`
- Modify: `docs/开发文档/测试记录/{测试日志,用例执行记录,测试报告}.md`；Create: `docs/开发文档/测试记录/证据/task-006-{unit,full-validation,integration,build-selection}.log`
- Modify: `docs/开发文档/记忆/进度记忆.md`、`docs/开发文档/记忆/经验记忆.md`

**Interfaces:**
- Consumes: Task 1～Task 7 的全部产出与验证结果。

- [ ] **Step 1: 写部署说明**

`docs/deploy.md` 新增小节，内容：内部应用清单表（5 个应用及对应功能）；示例 `make build APPS=files,settings OUTPUT=build/ffos-files-settings` 与交叉编译写法；不传 `APPS` 即全量；`APPS` 的合法写法与报错行为；裁剪的影响（未选应用没有桌面入口、接口 404、不启动后台任务；`settings` 被裁时界面无法改密码但接口仍可用；`apps` 被裁时应用中心、管理接口与 `/apps/` 网关不可用，已安装的服务应用按 systemd 自身状态继续运行；`metrics` 启用而 `settings` 未启用时采样参数沿用库中值或默认值）；`web/dist` 是入库文件，裁剪构建会改写它，提交前用 `make web-build` 恢复；前后端选择不一致时 `serve` 拒绝启动并提示重新 `make build`。

`README.md` 的新增小节是同样内容的精简版：内部应用清单表、一条示例命令、默认全量、`web/dist` 恢复提示；详细影响说明链接到 `docs/deploy.md`，两处不要各写一套。

- [ ] **Step 2: 回填设计与索引**

- `详细设计/ffos/README.md`：「依赖」处补一句内部应用清单与裁剪入口（指向 `详细设计/app-build/README.md`）；「修改日志」加一行。
- `app-build/README.md`：核对接口签名与实现一致（尤其 `startComponents`、`checkSelectionConsistency`）；「修改日志」记「实现完成」。
- `REQ-006`：状态改「已完成」，变更记录加一行；`需求分析/index.md` 同步状态与变更记录。
- 用例文档：核对「自动化」列与实际测试名一致；`测试设计/README.md` 模块索引状态改「已通过」。
- `plans/TASK-006.md` 状态改「已完成」；`任务列表/index.md` 四处状态改「已完成」。

- [ ] **Step 3: 全量验证并保存证据**

依次运行，全部通过后把输出保存到对应证据文件：

| 命令 | 期望 | 证据 |
| --- | --- | --- |
| `gofmt -l internal cmd` | 无输出 | `task-006-unit.log` |
| `go vet ./...` | 无输出 | `task-006-unit.log` |
| `go test ./internal/internalapps/ ./internal/httpapi/ ./cmd/ffos/ -count=1` | `ok`（3 个包） | `task-006-unit.log` |
| `make test` | 全部 `ok` | `task-006-full-validation.log` |
| `make web-test` | 全部 PASS | `task-006-full-validation.log` |
| `make build` | 成功 | `task-006-full-validation.log` |
| `bash tests/integration/run.sh` | `FFOS_SMOKE_OK` | `task-006-integration.log` |
| `bash tests/build_selection_test.sh` | `FFOS_BUILD_SELECTION_OK` | `task-006-build-selection.log` |
| `python3 tools/doc_kit/doc_lint.py` | 0 error | `task-006-full-validation.log` |

`tests/build_selection_test.sh` 跑完后确认 `git status --short web/dist` 只包含预期变化（全量基线），没有残留裁剪产物。

- [ ] **Step 4: 写测试记录与记忆**

- `测试记录/测试日志.md`、`用例执行记录.md`、`测试报告.md`：按 TASK-004 条目的格式追加 TASK-006 一节，逐条列出 TC-APPBUILD-001～019 的结果与证据文件。
- `经验记忆.md`「工程经验」追加两条（各含日期与判据）：`web/dist` 入库时构建期裁剪必须在产物中写选择标记并在启动时自检；Vite 虚拟模块承载构建期常量时，单测用 `vi.mock('<虚拟 id>')` + `vi.hoisted` 控制取值、vitest 启动忽略构建环境变量。
- `进度记忆.md`：新增「已执行」条目 17（按统一格式：用户指令、结论、新增/修改、验证、未做），「正在执行」改为等待用户确认提交与收尾。

- [ ] **Step 5: 文档检查与流程检查**

Run: `python3 tools/doc_kit/doc_lint.py && doc-kit flow check`
Expected: lint 0 error；`flow check` 无阻塞项

- [ ] **Step 6: 向用户汇报并等待提交许可**

列出全部改动、验证结果与证据位置；**未经用户允许不提交、不执行 `doc-kit flow close`**。用户允许后按 Task 1～Task 7 各自的提交信息分批提交，文档类改动用：

```bash
git add docs
git commit -m "docs(task-006): 补充裁剪构建部署说明、测试记录与进度记忆"
```
