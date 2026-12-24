# ffos 资源监视器内置应用 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新增内置应用「资源监视器」：秒级的实时资源视图（主机、CPU、内存、网络、磁盘）与进程列表，采样按需进行，可被 `APPS` 裁剪。

**Architecture:** 后端在现有监控包内新增按需采样器（无后台协程），通过两条只读接口提供给前端；前端视图每 3 秒轮询，用 uPlot 画 60 点滑动窗口的实时曲线。应用登记到 `internal/internalapps/apps.json`，路由归属 `resource-manager`。

**Tech Stack:** Go 1.22（标准库，读 `/proc`）；Vue 3 + TypeScript + Vitest；uPlot（项目已有）；Vite 5。

**Spec:** `docs/superpowers/specs/2026-12-23-ffos-resource-monitor-design.md`

**任务：** TASK-005（`docs/开发文档/任务列表/index.md`）

## Global Constraints

- Go 语言版本以 `go.mod` 为准（1.22）：不使用更新的标准库 API；不新增任何 Go 依赖。前端不新增任何依赖。
- 只读应用：不提供任何写接口；进程信息只返回可执行文件名，不读取命令行参数。
- `GET /api/v1/resmon/summary` 登录即可；`GET /api/v1/resmon/processes` 仅管理员。
- 采样只在请求到来时进行，不启动后台协程。
- 项目规则：代码写中文注释（函数、类型、全局变量、关键语句；函数注释含 用途/参数/返回/错误/注意）；Go 提交前 `gofmt -l internal cmd` 无输出。
- **git 提交必须用户允许，本计划的提交步骤一律跳过。**
- `web/dist` 是入库文件：只由主会话在最后统一用 `make web-build` 重建；实现任务的执行者不要运行 `make build`、`make web-build`、`make build-linux-*`、`tests/build_selection_test.sh`、`tests/integration/run.sh`。
- 现有测试必须全部通过。清单多了一个应用后，唯一允许的行为变化是桌面图标从 5 个变成 6 个。
- 每个任务先写失败的测试再实现；每个函数的行为都要有测试钉住。

## Review Focus

设计文档隐含、但最可能坑人的几种情况，以及钉住它们的测试：

1. 首轮采样没有基线，后端把速率与占比填 0 → 前端必须显示「—」，不能把 0 当成真实值。【Task 4】
2. 页面切到后台超过 30 秒再回来，后端基线已失效，返回一次 `ratesValid=false` → 前端显示「—」且不把 0 画进曲线。【Task 4】
3. 进程名含空格或括号（如 `(sd-pam)`）时 `/proc/<pid>/stat` 的字段错位 → PID、状态、CPU 时间全部读错。【Task 3】
4. 普通用户打开「进程」分区 → 不应反复请求得到 403，而是直接提示无权限。【Task 4】
5. LVM、加密卷等在 `/proc/diskstats` 中找不到同名设备 → `tracked=false`，前端显示「—」而不是 0。【Task 3、Task 4】
6. 窗口关闭后轮询仍在继续 → 卸载组件后不再调用请求函数，uPlot 实例被销毁。【Task 4】

## 任务依赖

Task 1、Task 2 已由主会话完成。Task 3（后端）与 Task 4（前端）的文件集合互不重叠，可以并行。Task 5 依赖两者。

---

### Task 1: 文档基线（已完成）

需求卡 `需求分析/REQ-005-resource-manager-app.md`、`详细设计/resource-manager/README.md`、用例 `详细设计/测试设计/用例/resource-manager.md`、`任务列表/plans/TASK-005.md` 与四个索引。

### Task 2: 清单与裁剪集成（已完成）

- [x] `internal/internalapps/apps.json` 在 `metrics` 之后增加 `resource-manager` 条目（标题「资源监视器」，图标 `📊`，视图 `web/src/views/ResourceMonitorView.vue`，窗口 1120×700）。
- [x] 占位视图 `web/src/views/ResourceMonitorView.vue`（根元素带 `resource-monitor-view` 类名）。
- [x] 硬编码应用列表的测试与 `tests/build_selection_test.sh` 同步为 6 个应用。

---

### Task 3: 后端采样器与接口

**Files:**
- Create: `internal/metrics/detail.go`、`internal/metrics/detail_test.go`
- Create: `internal/httpapi/resmon_handlers.go`、`internal/httpapi/resmon_handlers_test.go`
- Modify: `internal/httpapi/server.go`、`internal/httpapi/internal_apps_test.go`、`internal/httpapi/internal_apps_probe_test.go`、`cmd/ffos/serve_selection_test.go`
- 不要修改：`web/`、`docs/`、`Makefile`、`tests/`、`internal/internalapps/apps.json`、`internal/metrics/collector.go` 与 `history.go` 的既有行为

**Interfaces:**
- Consumes: `metrics.Options{Root, Interval, Now}`（现有，测试用 `Root` 指向假的 `/proc` 根目录）、包内已有的解析函数（`readMeminfo`、`readLoadavg`、`readUptime`、`isTrackedFSType`、`parseDiskstats`、`readTemperatures`、`readTextFile`、`firstLineFields`）；`httpapi.Server` 的 `internalApps`、`register*Routes` 结构；测试环境 `newEnv`、`newEnvWithOpts`、`(*testEnv).request`、`setupAdmin`（`internal/httpapi/auth_handlers_test.go`）。
- Produces（签名以设计文档第 2 节为准，JSON 字段用 camelCase）:

```go
// internal/metrics
type CPUInfo struct { Model string `json:"model"`; Sockets int `json:"sockets"`; Cores int `json:"cores"`; Threads int `json:"threads"` }
type CPUTimes struct { Usage, User, System, IOWait, Other float64 }            // json: usage,user,system,iowait,other
type Memory struct { Total, Used, Free, Available, Cached, Buffers, SwapTotal, SwapUsed, SwapFree uint64 }
type Disk struct { Device, Mount string; Total, Used uint64; ReadBps, WriteBps, BusyPct float64; Tracked bool }
type NIC struct { Name string; Receive, Transmit float64; RxBytes, TxBytes uint64 }
type Detail struct { Hostname string; UptimeSec uint64; RatesValid bool; CPU CPUInfo; CPUTimes CPUTimes; Load1, Load5, Load15 float64; Mem Memory; Disks []Disk; Networks []NIC; Temperatures []Temperature }
type Process struct { PID int32; Name, User, State string; CPU float64; Memory uint64; ReadBps, WriteBps float64 }
type ProcessList struct { Valid bool; Processes []Process }
func NewDetailSampler(opts Options) *DetailSampler
func (s *DetailSampler) Sample(ctx context.Context) (Detail, error)
func (s *DetailSampler) Processes(ctx context.Context) (ProcessList, error)
// internal/httpapi
func WithResmon(s *metrics.DetailSampler) ServerOption   // nil 时忽略
```

- [ ] **Step 1: 写采样器的失败测试 `detail_test.go`**

测试名与断言（fixture 写法参照 `collector_test.go`：`root := t.TempDir()`，用 `Options{Root: root, Now: …}` 注入时钟）：
- `TestDetailSamplerCPUTimes`：写入两份 `/proc/stat`（第二次各字段递增已知量），采样两次。断言 `User`、`System`、`IOWait`、`Other` 等于手算的百分比，四者之和等于 `Usage`，且 `Usage = 100 − Δidle/Δtotal×100`。
- `TestDetailSamplerMemory`：`/proc/meminfo` 写入已知值。断言 `Used = Total − Available`、`Cached = Cached + SReclaimable`、`SwapUsed = SwapTotal − SwapFree`，单位为字节。`/proc/cpuinfo` 写入两个 `processor` 条目（含 `model name`、`cpu cores`、`physical id`），断言 `CPU.Model`、`Threads = 2`、`Cores`、`Sockets = 1`。
- `TestDetailSamplerRates`：两份 `/proc/net/dev`（含 `lo`）与 `/proc/mounts`、两份 `/proc/diskstats`。断言：`lo` 不在结果中；网卡速率为差分值；能在 diskstats 找到的设备 `Tracked = true` 且 `ReadBps`、`WriteBps`、`BusyPct` 为手算值；找不到的设备（如 `/dev/mapper/vg-lv`）`Tracked = false` 且三个速率为 0。
- `TestDetailSamplerBaseline`：首次采样 `RatesValid = false` 且速率为 0；第二次为 true；把时钟拨到 31 秒后 `RatesValid` 再次为 false。
- `TestDetailSamplerProcesses`：在假根下建 `proc/<pid>/stat` 与 `proc/<pid>/io`，其中至少一个进程名含空格与括号（`(sd-pam)`、`Worker Pool`）。两次采样后断言：`Name`、`PID`、`State` 正确；`CPU` 等于 Δ(utime+stime)/Δtotal×100，且全部进程的 `CPU` 之和约等于同区间总使用率；`Memory = rss × 页大小`；`ReadBps`、`WriteBps` 为差分值；缺少 `io` 文件的进程速率为 0 且不报错；首次 `Valid = false`。用户名通过包内的可替换查找函数注入（测试设为返回固定值），断言传入的 uid 正确。
- `TestDetailSamplerProcessesThrottle`：同一秒内连续调用两次，第二次不重新读 `/proc`（可通过替换时钟或修改假文件后断言结果不变来证明）；间隔 1 秒以上则重新采样。
- `TestDetailSamplerMissingFiles`：根目录下什么都没有时，`Sample` 与 `Processes` 都不返回错误，返回零值与空切片（切片不为 nil）。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/metrics/ -run 'TestDetailSampler' -count=1`
Expected: FAIL（`undefined: NewDetailSampler`）

- [ ] **Step 3: 实现 `detail.go`**

按设计文档第 2 节的口径实现。要求：
- 所有导出类型、函数与关键语句写中文注释；JSON 标签用 camelCase，与上面的接口一致。
- 返回的切片在无数据时是空切片而不是 nil（JSON 为 `[]`）。
- `Disks` 与 `Networks` 按名称排序，保证输出稳定。
- 遍历 `/proc` 时忽略非数字目录；读单个进程失败时跳过。
- 进程属主：uid 取目录的 owner；用户名查找放在一个未导出的包级或实例级函数变量里，默认实现用 `os/user.LookupId` 并缓存，查不到时返回数字字符串。
- 现有的 `cpuSample`、`diskSample` 等类型与函数可以复用或新增并行的类型，但不要改变它们的含义，不要改动 `Collector` 的行为。

- [ ] **Step 4: 运行采样器测试确认通过**

Run: `go test ./internal/metrics/ -count=1`
Expected: `ok`（含既有的采集器与历史测试）

- [ ] **Step 5: 写接口与路由的失败测试 `resmon_handlers_test.go`**

- `TestResmonSummary`：`newEnvWithOpts(t, nil, httpapi.WithInternalApps(ParseSelection("resource-manager")), httpapi.WithResmon(metrics.NewDetailSampler(metrics.Options{Root: t.TempDir()})))`；`setupAdmin` 后 `GET /api/v1/resmon/summary` 为 200，响应能解码出 `hostname`、`ratesValid`、`mem`、`disks`（数组）等字段；未登录为 401。
- `TestResmonProcessesAdminOnly`：未登录 401；普通用户 403；管理员 200，响应含 `valid` 与 `processes`（数组）。
- 同步更新守护表（它们会因为新路由而失败，更新后转绿）：`internal_apps_test.go` 的 `routeOwners` 增加 `"GET /api/v1/resmon/summary": "resource-manager"` 与 `"GET /api/v1/resmon/processes": "resource-manager"`；`internal_apps_probe_test.go` 的 `appProbe` 增加 `"resource-manager": "/api/v1/resmon/summary"`；`cmd/ffos/serve_selection_test.go` 的探针数组增加 `{"resource-manager", "/api/v1/resmon/summary"}`。

- [ ] **Step 6: 运行测试确认失败**

Run: `go test ./internal/httpapi/ ./cmd/ffos/ -run 'TestResmon|TestInternalApp' -count=1`
Expected: FAIL（路由不存在，状态码 404）

- [ ] **Step 7: 实现接口与路由**

- `resmon_handlers.go`：`handleResmonSummary`（`requireUser`）与 `handleResmonProcesses`（`requireAdmin`）。响应信封与 `/api/v1/metrics/current` 保持一致（先读 `metrics_handlers.go`）。采样出错时返回 500 与 `INTERNAL` 错误码，写法与现有 handler 一致。
- `server.go`：`Server` 增加 `resmon *metrics.DetailSampler` 字段；`WithResmon` 选项（nil 时忽略）；`initAppServices` 中当 `resource-manager` 启用且 `s.resmon == nil` 时构造默认实例（`metrics.NewDetailSampler(metrics.Options{})`）；新增 `registerResmonRoutes()`，并在 `routes()` 里按启用情况调用。

- [ ] **Step 8: 运行测试与静态检查**

Run: `go test ./internal/metrics/ ./internal/httpapi/ ./cmd/ffos/ ./internal/internalapps/ -count=1 && gofmt -l internal cmd && go vet ./...`
Expected: 全部 `ok`；`gofmt`、`vet` 无输出

- [ ] **Step 9: 提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add internal/metrics internal/httpapi cmd/ffos
git commit -m "feat(resmon): 新增资源监视器的按需采样器与只读接口"
```

---

### Task 4: 前端视图

**Files:**
- Create: `web/src/api/resmon.ts`、`web/src/views/resmon/useResmonPolling.ts`、`web/src/views/resmon/useResmonPolling.test.ts`、`web/src/views/resmon/ResmonLineChart.vue`、`web/src/views/resmon/ResmonOverview.vue`、`web/src/views/resmon/ResmonOverview.test.ts`、`web/src/views/resmon/ResmonCpu.vue`、`web/src/views/resmon/ResmonMemory.vue`、`web/src/views/resmon/ResmonNetwork.vue`、`web/src/views/resmon/ResmonProcesses.vue`、`web/src/views/resmon/ResmonProcesses.test.ts`
- Modify: `web/src/views/ResourceMonitorView.vue`（用完整实现替换占位内容）
- 不要修改：`web/` 之外的任何文件；`web/build/`、`web/vite.config.ts`、`web/tsconfig.json`、`web/package.json`、`web/package-lock.json`、`web/src/apps/registry.ts`、`web/dist/`

**Interfaces:**
- Consumes: 后端两条接口（Task 3 的 JSON 形状）；`web/src/api/client.ts` 的请求封装（用法见 `web/src/api/metrics.ts`）；`web/src/stores/metrics.ts` 导出的 `formatBytes`；`useAuthStore().user?.role`；uPlot（用法见 `web/src/views/MetricsView.vue`）。
- Produces:

```ts
// web/src/api/resmon.ts
export interface ResmonDetail { /* 与后端 Detail 的 JSON 一一对应，字段名相同 */ }
export interface ResmonProcess { /* 与后端 Process 的 JSON 一一对应 */ }
export interface ResmonProcessList { valid: boolean; processes: ResmonProcess[] }
export function getResmonSummary(signal?: AbortSignal): Promise<ResmonDetail>
export function getResmonProcesses(signal?: AbortSignal): Promise<ResmonProcessList>
// web/src/views/resmon/useResmonPolling.ts
export function useResmonPolling<T>(options: {
  fetcher: (signal?: AbortSignal) => Promise<T>
  onData: (data: T) => void
  intervalMs?: number            // 默认 3000
  enabled?: () => boolean        // 默认 () => true；返回 false 时不请求
}): { start: () => void; stop: () => void; error: Ref<string>; started: Ref<boolean> }
```

- [ ] **Step 1: 写轮询的失败测试 `useResmonPolling.test.ts`**

用 `vi.useFakeTimers()`。断言：
- `start()` 后立即调用一次 `fetcher`，之后每 3000 毫秒调用一次；`stop()` 后不再调用。
- `fetcher` 拒绝一次：`error` 变为可读文案，之后仍按间隔继续调用；成功后 `error` 清空。
- `document.visibilityState` 为 `hidden` 时不请求；改回 `visible` 并派发 `visibilitychange` 后立即请求一次。
- `enabled()` 返回 false 时不请求。
- 调用 `start()` 时把清理函数交给 `onScopeDispose`（在组件的 `setup` 内使用时，组件卸载后不再请求）。

- [ ] **Step 2: 运行测试确认失败**

Run: `npm --prefix web test -- useResmonPolling`
Expected: FAIL（模块不存在）

- [ ] **Step 3: 实现轮询**

定时器用 `setInterval`；请求携带 `AbortSignal`，`stop()` 与作用域销毁时中止进行中的请求；同一时刻只有一个进行中的请求（上一次未返回时跳过本次）。错误文案取 `err instanceof Error ? err.message : String(err)`。

- [ ] **Step 4: 运行测试确认通过**

Run: `npm --prefix web test -- useResmonPolling`
Expected: PASS

- [ ] **Step 5: 写面板的失败测试**

`ResmonOverview.test.ts`（mock `../../api/resmon`）：
- 渲染 `detail`（`ratesValid: true`）：出现主机名、格式化的运行时间、CPU 百分比、内存已用与总量、网络发送与接收速率、磁盘读与写速率；磁盘表每个磁盘一行，含挂载点、已用/容量、读速、写速、繁忙百分比。
- `ratesValid: false`：上述速率与占比显示「—」，而不是 0。
- 磁盘 `tracked: false`：该行的读速、写速、繁忙显示「—」。
- CPU 温度 66°C 使用警告类名、76°C 使用危险类名；磁盘繁忙 75% 警告、95% 危险。

`ResmonProcesses.test.ts`（mock `../../api/resmon`）：
- 默认按 CPU 降序渲染；点击「内存」列头后按内存降序；再点一次变升序；排序方式写入 `localStorage`（键 `ffos.resmon.processSort`），重新挂载后沿用。
- 状态 `R`/`S`/`D`/`T`/`Z`/`I` 显示为中文，未知状态原样显示。
- `valid: false` 时 CPU 与读写速率显示「—」。
- 表格中没有任何操作按钮（没有「结束进程」之类的按钮）。

- [ ] **Step 6: 运行测试确认失败**

Run: `npm --prefix web test -- ResmonOverview ResmonProcesses`
Expected: FAIL

- [ ] **Step 7: 实现各面板与主视图**

- 布局按设计文档第 4 节。主视图管理两个顶层分区（「性能」默认、「进程」）与四个子标签（概览默认、CPU、内存、网络）。
- 「性能」分区激活时启动一个共享的 `summary` 轮询，数据通过 props 传给子面板；「进程」分区激活时才启动 `processes` 轮询。
- 当前用户不是管理员时，「进程」分区直接显示「仅管理员可查看进程列表」，不发起请求。
- `ResmonLineChart.vue`：接收若干命名序列（`{ label, color }[]`）与二维数据点，内部维护 60 点窗口；`ratesValid` 为 false 的那一拍沿用上一个点；组件卸载时销毁 uPlot 实例。
- CPU、内存、网络面板的曲线与指标按设计文档第 4 节；网络面板提供「全部合计 + 每张网卡」的选择。
- 视图根元素保留 `resource-monitor-view` 类名与 `data-testid="resource-monitor-view"`。
- 所有组件、函数与关键语句写中文注释；样式为 scoped，风格与 `MetricsView.vue` 一致。

- [ ] **Step 8: 运行前端测试与类型检查**

Run: `npm --prefix web test && (cd web && npx vue-tsc --noEmit)`
Expected: 全部 PASS（既有 103 个测试 + 新增）；类型检查无输出

- [ ] **Step 9: 提交（仅在用户已允许提交时执行，否则跳过）**

```bash
git add web/src/api/resmon.ts web/src/views/ResourceMonitorView.vue web/src/views/resmon
git commit -m "feat(web): 新增资源监视器视图"
```

---

### Task 5: 文档收尾与全量验证

**Files:**
- Modify: `README.md`（内置应用表、裁剪的应用 ID 表）、`docs/deploy.md`（应用表）、`docs/开发文档/详细设计/app-build/README.md`（清单与路由归属表）、`docs/开发文档/详细设计/ffos/README.md`（依赖与修改日志）
- Modify: REQ-005 状态、`需求分析/index.md`、用例文档（核对自动化列）、`详细设计/测试设计/README.md`、`任务列表/plans/TASK-005.md`、`任务列表/index.md`、`测试记录/{测试日志,用例执行记录,测试报告}.md`、证据 `task-005-*.log`、`记忆/{进度记忆,经验记忆}.md`

- [ ] **Step 1**: 主会话执行 `make web-build` 重建入库的前端产物，确认选择标记为 6 个应用。
- [ ] **Step 2**: 依次运行 `gofmt -l internal cmd`、`go vet ./...`、`make test`、`make web-test`、`make build`、`bash tests/integration/run.sh`、`bash tests/build_selection_test.sh`、`python3 tools/doc_kit/doc_lint.py`，保存证据。
- [ ] **Step 3**: 整分支独立审查，修复严重与重要问题。
- [ ] **Step 4**: 回填文档与记忆；向用户汇报，并列出 TASK-005 中替用户做的决策。
