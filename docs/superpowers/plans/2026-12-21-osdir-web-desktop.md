# osdir Web 管理桌面第一版 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 交付 osdir 第一版：运行在 Ubuntu 22.04/24.04（服务器与嵌入式）的浏览器 Web 管理桌面，六块核心能力 + 应用开发接口，单二进制 Go 后端内嵌 Vue 3 SPA。

**Architecture:** 单个 Go 进程 `osdir`（HTTP/WebSocket、SQLite、内嵌前端、统一网关 `/apps/<id>/`）+ systemd 托管应用；前端 Vue 3 SPA 桌面壳（窗口管理器 + 内置页面 + iframe 应用窗口 + postMessage Host Bridge）；通过 `internal/platform` 适配层读取 Linux 系统能力。

**Tech Stack:** Go 1.22+（`CGO_ENABLED=0`、`modernc.org/sqlite`、`github.com/gorilla/websocket`、`github.com/BurntSushi/toml`、`golang.org/x/crypto/argon2`）；Vue 3 + TypeScript + Vite 5（Node 18 兼容）+ Pinia + Vue Router 4 + uPlot + Vitest/@vue/test-utils；systemd；Bash 集成/QEMU 脚本。

**Spec:** `docs/superpowers/specs/2026-12-21-osdir-web-desktop-design.md`（需求：`docs/开发文档/需求分析/REQ-001-osdir-web-desktop.md`；任务级计划：`docs/开发文档/任务列表/plans/TASK-001.md`；用例：`docs/开发文档/详细设计/测试设计/用例/osdir.md`）

## 开工前置条件

- **Go 1.22+**：本机当前未安装；Task 1 开始前安装（`sudo apt-get install golang-go` 或官方 tarball），确认 `go version` ≥ go1.22。
- **Node.js 18+ / npm**：本机 v18.19.1 / 9.2.0 可用；前端依赖固定 Vite 5，不允许升级到要求 Node 20 的 Vite 7。
- **QEMU**：本机当前未安装；Task 18 执行 QEMU 脚本前安装 `qemu-system-x86_64`、`qemu-system-aarch64`、`qemu-img`、`cloud-image-utils`，并准备 Ubuntu 22.04/24.04 cloud 镜像（通过环境变量传入镜像路径）。
- **git**：项目目录尚未 `git init`；按 `AGENTS.md` 禁止自动提交，本计划所有任务**不执行** `git commit`。需要提交时先征得用户同意。每个任务以测试/构建验证收尾。
- 首次 `go mod tidy` 与 `npm install` 需要网络；运行期功能不依赖网络。

## Global Constraints

- 运行环境：Ubuntu 22.04/24.04 LTS（amd64/arm64），systemd；第一版不引入 Docker。
- 资源预算：二进制 ≤ 40 MB；前端 raw ≤ 15 MB / gzip ≤ 5 MB；运行数据默认上限 ≤ 200 MB；空闲 RSS ≤ 30 MB、常规 ≤ 60 MB、峰值 ≤ 128 MB（默认 `GOMEMLIMIT=128MiB`）；目标最低 4 GB Flash / 512 MB RAM。
- 后端：Go 1.22+，`CGO_ENABLED=0`，单二进制内嵌前端（`go:embed`），纯 Go SQLite 驱动 `modernc.org/sqlite`；所有系统命令用 `exec.Command` 传 argv，不经 shell；运行期不依赖 Python/Node。
- 前端：Vue 3 + TypeScript + Vite 5 + Pinia + Vue Router + uPlot（或同等轻量图表库）；不引入大型 UI 框架。
- 默认路径/端口：监听 `0.0.0.0:8080`；启动级配置 `/etc/osdir/config.toml`；SQLite `<data_root>/data/osdir.db`（默认 `/userdata/ff_os/data/osdir.db`）；应用安装 `<data_root>/apps/<id>/`，应用数据 `<data_root>/data/apps/<id>/`，运行目录 `/run/ff_os/apps/<id>/`，单元 `/etc/systemd/system/osdir-app-<id>.service`；主服务 systemd 单元 `osdir.service`。
- 认证/权限：Argon2id（`m=19456,t=2,p=1,salt=16,key=32`）；Cookie 名 `osdir_session`（HttpOnly、SameSite=Strict、HTTPS 时 Secure）；除 `/api/v1/auth/login`、`/api/v1/setup*` 外，所有非 GET 请求必须带 `X-CSRF-Token`；角色 `admin`/`user` 按设计 6.1 权限矩阵；写操作写审计。
- 文件：`copy`/`rename`/`move` 仅同一授权根内；所有路径经 `EvalSymlinks` 后的根前缀边界校验；请求永远使用 `rootId + 相对路径`。
- 应用：第一版仅受信应用；`.opkg`（tar.gz）+ `manifest.json`（`schemaVersion: 1`）；systemd 托管、专用非特权用户运行；同源 iframe；不做公开第三方隔离、不做 Docker。
- 配置分层：启动级配置在 `config.toml`（监听/TLS/数据目录/日志级别），业务配置在 SQLite；环境变量只用于测试/开发临时覆盖。
- 部署：第一版手工部署（amd64/arm64 二进制 + 示例 systemd 单元 + 部署说明），不做自动安装、升级与数据库迁移。
- 验收命令：`make test`、`make web-test`、`make build-linux-amd64`、`make build-linux-arm64`；测试记录写入 `docs/开发文档/测试记录/`；收尾执行 `python3 tools/doc_kit/doc_lint.py` 与 `python3 tools/doc_kit/doc_flow.py check`。

## Review Focus

1. **路径边界逃逸**：`..`、符号链接、前缀相似的根（`/data` 与 `/data2`）、静态应用/网关路径逃逸——期望一律拒绝且不触碰根外文件。测试落在 Task 9（`service_test.go`）与 Task 15（`gateway_test.go`）。
2. **身份、CSRF 与请求头伪造**：跨站写请求缺 `X-CSRF-Token`、已禁用用户的旧会话、客户端伪造 `X-Osdir-*`/`X-Forwarded-*`、Cookie 被转发给应用上游——期望 401/403 或清洗后拒绝。测试落在 Task 3、Task 4、Task 15。
3. **上传/下载异常输入**：中断或超大上传、同名覆盖、越界 Range、非 ASCII 文件名、空目录/非空目录非递归删除——期望临时文件清理、正确 4xx/206、不留半成品。测试落在 Task 9。
4. **系统接口缺失/输出异常**：无传感器、无 `smartctl`、`/proc`/`lsblk`/`ip` 输出缺字段、网卡不存在、挂载点忙——期望空列表或语义化错误而非崩溃。测试落在 Task 7、Task 12。
5. **应用包与上游故障**：损坏包、zip-slip、重复 id、静态应用无 service、上游 socket/端口不可用、应用崩溃后状态不一致——期望拒绝安装并清理临时文件、网关返回 502、列表状态准确。测试落在 Task 14、Task 15。

## 接口与数据契约（所有任务共同遵守）

- 错误响应：`{"error":{"code":"UPPER_SNAKE","message":"..."}}`；HTTP 状态语义化（400/401/403/404/409/413/500）。
- 认证响应：`{"user":{"id":1,"username":"admin","role":"admin"},"csrfToken":"..."}`；登录/初始化成功同时设置 `osdir_session` Cookie。
- 列表响应统一命名键：`users`、`roots`、`items`、`devices`、`sensors`、`apps`、`logs` 等。
- 时间戳：Unix 秒（UTC）；文件 `mtime`、审计 `ts`、会话时间同。
- `/api/v1` 前缀用于全部 REST API；WebSocket 为 `/api/v1/ws`；应用网关为 `/apps/<id>/*`（非 `/api` 前缀）。

---

### Task 1: Go 工程骨架、配置、CLI 与构建

**Files:**
- Create: `go.mod`、`cmd/osdir/main.go`、`internal/config/config.go`、`internal/config/config_test.go`、`Makefile`、`deploy/osdir.service.example`、`deploy/config.toml.example`

**Interfaces:**
- Produces: `config.Config{ListenAddr, DataDir, TLSCert, TLSKey, LogLevel string}`；`config.Load(path string) (config.Config, error)`；CLI 子命令 `osdir version`、`osdir serve [--config PATH]`、`osdir init-admin [--config PATH] [--username U] [--password P]`。

- [ ] **Step 1: 写失败测试** `internal/config/config_test.go`
  - `TestLoadDefaults`: 路径不存在时返回 `ListenAddr=="0.0.0.0:8080"`、`DataDir=="/userdata/ff_os/data"`、`LogLevel=="info"`。
  - `TestLoadTOML`: 临时文件写入 `listen_addr="127.0.0.1:18080"`、`data_dir="/tmp/osdir"`、`log_level="debug"`，断言读出对应值。
  - `TestTLSPairRequired`: 只给 `tls_cert` 不给 `tls_key` 时返回非 nil 错误。
  - `TestBadTOML`: 非法 TOML 返回错误。
- [ ] **Step 2: 运行测试确认失败**：`CGO_ENABLED=0 go test ./internal/config -v` → 编译/断言失败。
- [ ] **Step 3: 实现**
  - `go.mod`：`module osdir`、`go 1.22`；引入 `github.com/BurntSushi/toml`。
  - `internal/config/config.go`：`Load` 文件不存在返回默认值；`ListenAddr` 为空时补默认，校验 `TLSCert`/`TLSKey` 成对出现。
  - `cmd/osdir/main.go`：`func run(args []string, stdout, stderr io.Writer) int`；`version` 输出 `osdir <version>`（`var version = "dev"`，可 `-ldflags` 覆盖）；`run` 用 `flag.NewFlagSet` 解析子命令；`serve`/`init-admin` 先由后续任务实现占位（返回未实现错误，Task 3/5 替换）。
  - `Makefile`：`build`（`CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o build/osdir ./cmd/osdir`）、`build-linux-amd64`、`build-linux-arm64`、`test`（`go test ./...`）、`vet`。
  - `deploy/osdir.service.example`：`ExecStart=/usr/bin/osdir serve --config /etc/osdir/config.toml`、`Restart=on-failure`、`Environment=GOMEMLIMIT=128MiB`；`deploy/config.toml.example` 含全部启动级字段。
- [ ] **Step 4: 运行测试确认通过**：`CGO_ENABLED=0 go test ./... -v` 全 PASS。
- [ ] **Step 5: 构建验证**：`make build && ./build/osdir version` 输出 `osdir dev`。不提交 git。

---

### Task 2: SQLite 存储与迁移

**Files:**
- Create: `internal/store/store.go`、`internal/store/migrations.go`、`internal/store/migrations/001_init.sql`、`internal/store/store_test.go`

**Interfaces:**
- Produces: `store.Open(path string) (*sql.DB, error)`（DSN 开启 WAL、foreign_keys、busy_timeout=5000）；`store.Migrate(ctx context.Context, db *sql.DB) error`。表：`users`、`sessions`、`file_roots`、`user_file_roots`、`apps`、`app_access`、`metrics_history`、`audit_logs`、`settings`。

- [ ] **Step 1: 写失败测试** `internal/store/store_test.go`
  - `TestMigrateCreatesSchema`：`Open(t.TempDir()+"/osdir.db")` + `Migrate` 后查询 `sqlite_master`，断言包含全部 9 张表与索引 `idx_metrics_history_metric_ts`。
  - `TestMigrateIdempotent`：连续调用两次 `Migrate` 均成功。
  - `TestUsersUnique`：插入重复 `username` 报错。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/store -v` FAIL。
- [ ] **Step 3: 实现**
  - 依赖 `modernc.org/sqlite`；`Open` DSN 形如 `file:<path>?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`。
  - `001_init.sql` 精确结构：
    ```sql
    CREATE TABLE users (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      username TEXT NOT NULL UNIQUE,
      password_hash TEXT NOT NULL,
      role TEXT NOT NULL CHECK(role IN ('admin','user')),
      disabled INTEGER NOT NULL DEFAULT 0,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL
    );
    CREATE TABLE sessions (
      token_hash TEXT PRIMARY KEY,
      user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
      csrf_token TEXT NOT NULL,
      created_at INTEGER NOT NULL,
      expires_at INTEGER NOT NULL,
      last_seen_at INTEGER NOT NULL,
      ip TEXT NOT NULL DEFAULT '',
      user_agent TEXT NOT NULL DEFAULT ''
    );
    CREATE TABLE file_roots (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      name TEXT NOT NULL,
      path TEXT NOT NULL UNIQUE,
      created_at INTEGER NOT NULL
    );
    CREATE TABLE user_file_roots (
      user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
      root_id INTEGER NOT NULL REFERENCES file_roots(id) ON DELETE CASCADE,
      access TEXT NOT NULL CHECK(access IN ('rw','ro')),
      PRIMARY KEY (user_id, root_id)
    );
    CREATE TABLE apps (
      id TEXT PRIMARY KEY,
      name TEXT NOT NULL,
      version TEXT NOT NULL,
      manifest_json TEXT NOT NULL,
      upstream_kind TEXT NOT NULL DEFAULT '',
      upstream_addr TEXT NOT NULL DEFAULT '',
      installed_at INTEGER NOT NULL,
      autostart INTEGER NOT NULL DEFAULT 1,
      created_by INTEGER REFERENCES users(id) ON DELETE SET NULL
    );
    CREATE TABLE app_access (
      app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
      user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
      PRIMARY KEY (app_id, user_id)
    );
    CREATE TABLE metrics_history (
      ts INTEGER NOT NULL,
      metric TEXT NOT NULL,
      label TEXT NOT NULL DEFAULT '',
      avg REAL NOT NULL,
      max REAL NOT NULL,
      PRIMARY KEY (ts, metric, label)
    );
    CREATE INDEX idx_metrics_history_metric_ts ON metrics_history(metric, ts);
    CREATE TABLE audit_logs (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      ts INTEGER NOT NULL,
      user_id INTEGER,
      username TEXT NOT NULL DEFAULT '',
      action TEXT NOT NULL,
      target TEXT NOT NULL DEFAULT '',
      result TEXT NOT NULL DEFAULT '',
      detail TEXT NOT NULL DEFAULT ''
    );
    CREATE TABLE settings (
      key TEXT PRIMARY KEY,
      value TEXT NOT NULL
    );
    ```
  - `Migrate` 用 `schema_migrations(version INTEGER PRIMARY KEY)` 记录已应用版本；迁移 SQL 用 `//go:embed migrations/*.sql` 嵌入，按版本号排序执行。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/store -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./...` PASS；`go vet ./...` 无输出。不提交 git。

---

### Task 3: 认证、会话、CSRF、限速、初始管理员与审计（后端）

**Files:**
- Create: `internal/auth/password.go`、`internal/auth/token.go`、`internal/auth/rate_limit.go`、`internal/auth/setup_token.go`、`internal/auth/auth_test.go`、`internal/audit/audit.go`、`internal/audit/audit_test.go`、`internal/httpapi/server.go`、`internal/httpapi/errors.go`、`internal/httpapi/auth_handlers.go`、`internal/httpapi/auth_handlers_test.go`

**Interfaces:**
- Produces:
  - `auth.RoleAdmin = "admin"`、`auth.RoleUser = "user"`；`auth.User{ID int64; Username, PasswordHash, Role string; Disabled bool; CreatedAt, UpdatedAt int64}`。
  - `auth.HashPassword(string) (string, error)`、`auth.VerifyPassword(encoded, password string) bool`、`auth.NewToken() (raw, hash string, err error)`、`auth.HashToken(raw string) string`。
  - `auth.NewRateLimiter(maxFailures int, window time.Duration, now func() time.Time) *RateLimiter`，方法 `Allowed(key string) bool`、`Fail(key string)`、`Reset(key string)`。
  - `auth.EnsureSetupToken(dataDir string) (string, error)`（文件 `<dataDir>/setup-token`，0600，已存在则复用）。
  - `audit.NewLogger(db *sql.DB, now func() time.Time) *Logger`、`(*Logger).Log(ctx, Entry) error`、`(*Logger).Prune(ctx context.Context, olderThan time.Time) error`、`audit.Entry{UserID *int64; Username, Action, Target, Result, Detail string}`。
  - `httpapi.NewServer(db *sql.DB, cfg config.Config, opts ...ServerOption) *Server`、`(*Server).Handler() http.Handler`；`httpapi.SessionUser{UserID int64; Username, Role, CSRFToken string}`、`httpapi.UserFromContext(ctx) (SessionUser, bool)`、中间件 `(*Server).requireUser/requireAdmin/requireCSRF(next http.HandlerFunc) http.HandlerFunc`。
- [ ] **Step 1: 写失败测试**
  - `auth_test.go`：`HashPassword` 同密码两次哈希不同、`VerifyPassword` 正确密码 true/错误密码 false；`NewToken` 长度非零且 `HashToken(raw)==hash`；`RateLimiter` 第 5 次失败后 `Allowed==false`，窗口过后恢复；`EnsureSetupToken` 二次调用返回相同 token 且文件权限 0600。
  - `auth_handlers_test.go`（用 `httptest` + 临时 SQLite，写 setup-token 文件；Server 注入固定时钟 `SetNow`）：
    - `GET /api/v1/setup/status` → `{"needsSetup":true}`（无用户时）。
    - `POST /api/v1/setup` 用错 token → 403；用对 token 建管理员 → 200、响应含 `user`/`csrfToken`、Set-Cookie 含 `osdir_session`、`HttpOnly`、`SameSite=Strict`；再次调用返回 409。
    - `POST /api/v1/auth/login` 正确凭证 → 200 + Cookie；错误密码 5 次 → 423；正确密码在锁定期内也 423；`GET /api/v1/auth/me` 带 Cookie → 200 同结构；无 Cookie → 401。
    - `POST /api/v1/auth/logout` 缺 `X-CSRF-Token` → 403，带正确头 → 204 且旧 Cookie 失效。
    - 会话空闲 31 分钟 → 401（总时长 12 小时 → 401）。
    - 登录成功/失败各写一条 `audit_logs.action IN ('auth.login','auth.login_failed')`。
    - `cfg.TLSCert` 非空时会话 Cookie 含 `Secure`。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/auth ./internal/audit ./internal/httpapi -v` FAIL。
- [ ] **Step 3: 实现**
  - Argon2id 参数固定 `time=2, memory=19456, threads=1, keyLen=32, salt=16`；编码格式 `$argon2id$v=19$m=19456,t=2,p=1$<b64salt>$<b64hash>`。
  - 会话：令牌 32 随机字节 base64url；DB 存 `token_hash`；默认空闲 1800s、绝对 43200s；`requireUser` 读取 Cookie → 查 `sessions`（未过期且用户未禁用）→ 更新时间（节流：距上次 >60s 才写）→ 写入 context。
  - CSRF：`sessions.csrf_token` 随机 32 字节 base64url；中间件仅在非 GET/HEAD/OPTIONS 时校验 `X-CSRF-Token` 常量时间比较，并把 `Origin`/`Referer` 的主机与 `Host` 校验（有则校验）。
  - 路由：Go 1.22 `http.ServeMux` 方法模式：`POST /api/v1/setup`、`GET /api/v1/setup/status`、`POST /api/v1/auth/login`、`GET /api/v1/auth/me`、`POST /api/v1/auth/logout`。`requireUser` 的直接用法见 Task 4 的写法说明；`/auth/me` 用 `requireUser`，`/auth/logout` 用 `requireUser(requireCSRF(...))`。
  - 会话创建后写 Cookie `Path=/`、`HttpOnly`、`SameSite=Strict`；`Secure` 仅当 TLS 配置非空。
  - `Server` 结构预留 `now func() time.Time`（默认 `time.Now`）与 `SetNow` 测试钩子；`ServerOption` 类型预留给后续 `WithPlatform`/`WithMetrics`/`WithApps`。
  - 审计写 `audit_logs`；登录成功/失败均记录（失败 `user_id=NULL`，`username` 填尝试值）。
  - `cmd/osdir` 中 `serve` 启动时若用户表为空，调用 `auth.EnsureSetupToken` 生成 token（不打印到 stdout）。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/auth ./internal/audit ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./... && go vet ./...` PASS。不提交 git。

---

### Task 4: 用户管理、审计查询与设置 API

**Files:**
- Create: `internal/httpapi/users_handlers.go`、`internal/httpapi/audit_handlers.go`、`internal/httpapi/settings_handlers.go`、`internal/httpapi/users_handlers_test.go`、`internal/httpapi/audit_handlers_test.go`、`internal/httpapi/settings_handlers_test.go`
- Modify: `internal/httpapi/server.go`（注册路由）

**Interfaces:**
- Consumes: Task 3 的 `Server`、`requireAdmin`、`requireCSRF`、`SessionUser`。
- Produces 路由：
  - `GET /api/v1/users` → `{"users":[{id,username,role,disabled,createdAt,updatedAt}]}`（admin）
  - `POST /api/v1/users` `{username,password,role}` → 201 `{user}`（admin）
  - `PATCH /api/v1/users/{id}` `{role?:"admin"|"user", disabled?:bool}` → 200 `{user}`（admin）
  - `DELETE /api/v1/users/{id}` → 204（admin）
  - `POST /api/v1/users/{id}/password` `{currentPassword?, newPassword}` → 204
  - `GET /api/v1/audit/logs?limit=100` → `{"logs":[{id,ts,userId,username,action,target,result,detail}]}`（admin）
  - `GET /api/v1/settings` → `{"settings":{"metrics.sample_interval_seconds":"2","metrics.retention_days":"7"}}`（admin）
  - `PATCH /api/v1/settings` `{settings:{key:value}}` → 200 同 GET（admin；只接受白名单键，值做类型/范围校验）

- [ ] **Step 1: 写失败测试**
  - `users_handlers_test.go`：admin 创建 `alice`（role user）201；用户名非法 `"bad name"` 400；密码少于 8 位 400；普通用户调用 `GET /users` 403；管理员将最后一个管理员降级或禁用、删除自身 → 409 `USER_LAST_ADMIN`；禁用 alice 后其旧 Cookie 调 `/auth/me` → 401；admin 重置 alice 密码后旧密码登录 401、新密码 200；alice 自改密码缺 `currentPassword` → 400、带正确旧密码 → 204；普通用户修改他人密码 403。
  - `audit_handlers_test.go`：admin 查询返回至少包含 `auth.login` 与 `user.create` 记录；非 admin 403；`audit.Prune(now-30d)` 删除更早记录、保留 29 天内记录。
  - `settings_handlers_test.go`：admin GET 返回两个默认键；PATCH `{"metrics.retention_days":"14"}` → 200 且回读为 `"14"`；未知键或非整数/越界值（如 `metrics.retention_days:"0"`）→ 400 `SETTINGS_INVALID`；非 admin 403。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/httpapi -run 'TestUsers|TestAudit|TestSettings' -v` FAIL。
- [ ] **Step 3: 实现**
  - 用户名正则 `^[a-zA-Z0-9_.-]{1,32}$`；密码长度 ≥8；`role` 默认 `user`，只允许 `admin`/`user`。
  - 最后一个管理员保护的判定：若目标用户当前是启用中的 admin，且禁用/降级/删除后启用中 admin 数为 0 → 409 `USER_LAST_ADMIN`。
  - 禁用用户时删除其全部 `sessions`；删除用户时级联会话/授权。
  - 自改密码：`id == 当前用户` 时必须校验 `currentPassword` 并 `VerifyPassword`；admin 改别人不需要 `currentPassword`。
  - 所有变更写审计：`user.create`、`user.update`、`user.delete`、`user.password`；`settings.*` 变更写 `settings.update`。
  - 路由包装：管理员写接口使用 `s.requireAdmin(s.requireCSRF(handler))`；管理员读接口 `s.requireAdmin(handler)`。
  - 设置白名单：`metrics.sample_interval_seconds`（整数 1–5，默认 2）、`metrics.retention_days`（整数 1–90，默认 7）；存取 `settings` 表。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./...` PASS。不提交 git。

---

### Task 5: 前端骨架、登录/初始化、内嵌资源与 `osdir serve`

**Files:**
- Create: `web/package.json`、`web/vite.config.ts`、`web/tsconfig.json`、`web/index.html`、`web/src/env.d.ts`、`web/src/main.ts`、`web/src/App.vue`、`web/src/router/index.ts`、`web/src/api/client.ts`、`web/src/stores/auth.ts`、`web/src/views/LoginView.vue`、`web/src/views/DesktopView.vue`、`web/src/api/client.test.ts`、`web/src/stores/auth.test.ts`、`web/src/views/LoginView.test.ts`
- Create: `web/embed.go`（`package web`，`//go:embed all:dist`）、`web/dist/index.html`（占位）、`internal/httpapi/static.go`、`internal/httpapi/static_test.go`
- Modify: `cmd/osdir/main.go`（`serve` 真正启动：config → store.Open/Migrate → EnsureSetupToken → NewServer → net/http Server → 优雅退出）、`Makefile`（加 `web-install`、`web-build`、`web-test`；`build` 依赖 `web-build`）

**Interfaces:**
- Produces 前端：
  - `web/src/api/client.ts`: `export class ApiError extends Error { status:number; code:string }`；`export function setCsrfToken(token: string): void`；`export async function api<T>(method: string, path: string, body?: unknown, init?: RequestInit): Promise<T>`（自动 `Content-Type: application/json`、非 GET 自动加 `X-CSRF-Token`、解析错误信封抛 `ApiError`）。
  - `web/src/stores/auth.ts`: `useAuthStore`，state `user: AuthUser|null`、`csrfToken: string`、`needsSetup: boolean`、`initialized: boolean`；actions `init()`、`login(username,password)`、`setup(token,username,password)`、`logout()`。
  - 路由：`/login`（未登录/需初始化时）与 `/desktop`（需登录）。
- Produces 后端：`GET /api/v1/setup/status`、SPA 静态资源回退（非 `/api/` 且非 `/apps/` 的 GET 优先匹配嵌入文件，否则返回 `index.html`）。

- [ ] **Step 1: 写失败前端测试**
  - `client.test.ts`：`setCsrfToken('t')` 后 POST 请求头含 `X-CSRF-Token: t`；`fetch` 返回 400 + `{"error":{"code":"BAD","message":"x"}}` 时抛出 `ApiError`，`status==400`、`code=="BAD"`。
  - `auth.test.ts`：mock `fetch`：`init()` 时 `/setup/status` 返回 `needsSetup:true` → `needsSetup===true` 且 `initialized`；`login` 成功设置 `user` 与 `csrfToken` 并调用 `setCsrfToken`；登录 401 抛错且 `user===null`。
  - `LoginView.test.ts`：`needsSetup=true` 时渲染初始化表单（含 token/username/password 输入与提交按钮）；提交调用 store.setup。
- [ ] **Step 2: 运行测试确认失败**：`npm --prefix web test` FAIL（先做 `npm install`：vue@^3.4、vue-router@^4.3、pinia@^2.1、vite@^5、@vitejs/plugin-vue@^5、typescript@~5.4、vue-tsc@^2、vitest@^1.6、@vue/test-utils@^2、jsdom）。
- [ ] **Step 3: 实现**
  - `vite.config.ts`：`base: '/'`、`build.outDir: 'dist'`、`build.emptyOutDir: true`、test 环境 `jsdom`；`tsconfig` 严格模式；`npm run build` 先 `vue-tsc --noEmit` 再 `vite build`；`npm test` 为 `vitest run`（package.json 中 `"test": "vitest run"` 以便非交互）。
  - `router/index.ts`：全局前置守卫调用 `auth.init()`；访问 `/desktop` 未登录跳 `/login`；已登录访问 `/login` 跳 `/desktop`。
  - `LoginView.vue`：按 `needsSetup` 切换表单；错误显示 `err.message`。
  - `DesktopView.vue`：占位显示当前用户名与注销按钮（Task 6 替换为桌面壳）。
  - `web/dist/index.html` 写最小 HTML 占位，保证未构建前端时 Go 也能编译。
  - `internal/httpapi/static.go`：`Handler()` 最外层包装 mux：API/网关路径外，先尝试 `web.Assets.Open(strings.TrimPrefix(path,"/"))`（拒绝 `..`），命中则 `http.ServeContent`；否则 GET 返回 `web.Assets` 的 `index.html`；`static_test.go` 验证 `/desktop` 返回 index、`/api/v1/setup/status` 不被静态回退吞掉。
  - `cmd/osdir/main.go`：`serve` 构建 `http.Server`（`ReadHeaderTimeout: 10s`、`IdleTimeout: 120s`），支持 `cfg.TLSCert/TLSKey` 时 `ListenAndServeTLS`；收到 SIGINT/SIGTERM 调用 `Shutdown`；启动后台每日任务调用 `audit.NewLogger(db, time.Now).Prune(ctx, time.Now().Add(-30*24*time.Hour))`；`init-admin` 若尚无用户则创建 admin（用 `auth.HashPassword`，密码可来自 `--password` 或 stdin 一行；至少 8 位）。
- [ ] **Step 4: 运行测试确认通过**：`npm --prefix web test` 全 PASS；`npm --prefix web run build` 生成 `web/dist`。
- [ ] **Step 5: 端到端冒烟**：`make build` 后临时目录写 config（`listen_addr="127.0.0.1:18080"`、`data_dir=<tmp>`），后台运行 `./build/osdir serve --config <tmp>/config.toml`；`curl -s http://127.0.0.1:18080/api/v1/setup/status` 返回 `{"needsSetup":true}`；`curl -s http://127.0.0.1:18080/login` 返回 index HTML；停止进程。不提交 git。

---

### Task 6: 桌面外壳、窗口管理器与 Host Bridge（前端）

**Files:**
- Create: `web/src/apps/registry.ts`、`web/src/wm/windowStore.ts`、`web/src/wm/protocol.ts`、`web/src/wm/WindowFrame.vue`、`web/src/wm/AppSurface.vue`、`web/src/shell/DesktopShell.vue`、`web/src/shell/Taskbar.vue`、`web/src/shell/StartMenu.vue`、`web/src/shell/NotificationCenter.vue`、`web/src/stores/notifications.ts`、`web/src/components/ConfirmDialog.vue`、`web/src/views/PlaceholderView.vue`、`web/src/views/FilesView.vue`、`web/src/views/DeviceView.vue`、`web/src/views/MetricsView.vue`、`web/src/views/AppsView.vue`、`web/src/views/SettingsView.vue`（后五个为最小占位组件）
- Create tests: `web/src/wm/windowStore.test.ts`、`web/src/wm/protocol.test.ts`、`web/src/shell/DesktopShell.test.ts`
- Modify: `web/src/views/DesktopView.vue` 渲染 `DesktopShell`

**Interfaces:**
- Produces:
  - `web/src/apps/registry.ts`：`interface AppDef { id, title, icon, kind: 'native'|'iframe', component?: Component, url?: string, defaultWidth?: number, defaultHeight?: number, adminOnly?: boolean }`；`BUILTIN_APPS`（files/devices/metrics/apps/settings 五个）、`getApps(role: string, installed: AppDef[] = []): AppDef[]`（内置 + 传入的已安装应用，按角色过滤 `adminOnly`）。
  - `web/src/wm/windowStore.ts`：`useWindowStore`：state `windows: WindowState[]`、`activeId: string`；actions `open(app: AppDef, extra?: { url?: string; title?: string }): string`（同 appId 已开则聚焦）、`close(id)`、`focus(id)`、`minimize(id)`、`toggleMaximize(id)`、`move(id, x, y)`、`resize(id, width, height)`、`setTitle(id, title)`、`restore(id)`。`WindowState { id, appId, kind, title, icon, url?, x, y, width, height, zIndex, minimized, maximized }`。
  - `web/src/wm/protocol.ts`：`VERSION = 1`；`type HostBridgeMessage`；`handleAppMessage(sourceWindow: Window | null, event: MessageEvent, wm: ReturnType<typeof useWindowStore>, notify: (msg: string) => void): boolean`（只接受 `event.source === sourceWindow`、`event.data.v===1` 的消息；支持 `osdir:window.setTitle`、`osdir:notify`、`osdir:resize`、`osdir:open`，未知忽略返回 false）。
  - `web/src/shell/DesktopShell.vue`：渲染桌面图标、任务栏、开始菜单、通知中心、窗口层；iframe 应用窗口渲染 `AppSurface`（`sandbox="allow-scripts allow-same-origin allow-forms allow-downloads"`，加载时向 iframe `postMessage({type:'osdir:context', v:1, appId, user:{name,role}, theme:'light', locale:'zh-CN'}, '*')`）。
- [ ] **Step 1: 写失败测试**
  - `windowStore.test.ts`：`open(app)` 创建窗口默认尺寸并聚焦；重复 `open` 同一 appId 不新增窗口且提升 zIndex；`minimize` 后 `minimized===true`，`focus` 后 `!minimized`；`toggleMaximize` 切换 `maximized`；`move`/`resize` 更新坐标尺寸且矩形下限 320x200；`close` 移除窗口并更新 `activeId`。
  - `protocol.test.ts`：来源匹配、`v:1`、`type:'osdir:window.setTitle'` → `wm.setTitle` 被调用且返回 true；`osdir:notify` → notify 收到文本；`osdir:resize` 更新窗口尺寸并限制最小 320x200；来源不匹配或版本错误或未知类型返回 false 且无副作用。
  - `DesktopShell.test.ts`：渲染 5 个内置图标；点击「文件管理」生成窗口；最小化后窗口元素仍在 DOM（`v-show`）。
- [ ] **Step 2: 运行测试确认失败**：`npm --prefix web test` FAIL。
- [ ] **Step 3: 实现**
  - 窗口拖拽：标题栏 `pointerdown` → `setPointerCapture` → `pointermove` 更新 `move`；右下角/边把手更新 `resize`；所有事件解绑清理。`WindowFrame.vue` 提供最小化、最大化、关闭按钮。
  - z-index：每次聚焦 `zIndex = maxZ + 1`；新窗口居中并带小幅偏移。
  - 任务栏：显示已打开窗口（最小化的显示为可恢复），点击聚焦/恢复；开始菜单列出 `getApps`；右上显示用户名与注销。
  - 通知：`useNotificationsStore` 最多保留 50 条，`notify` 添加并自动 5 秒移除。
  - 窗口最小化用 `v-show` 保持组件/iframe 挂载（切换不丢状态）。
  - `PlaceholderView.vue` 显示「待实现」标题供当前占位视图复用；`ConfirmDialog.vue` 提供 `props: { title, message, confirmText }`、`emits: ['confirm','cancel']`、`data-testid="confirm-dialog"`。
- [ ] **Step 4: 运行测试确认通过**：`npm --prefix web test` PASS；`npm --prefix web run build` PASS。
- [ ] **Step 5: 全量验证**：`make build && go test ./...` PASS。不提交 git。

---

### Task 7: 平台适配层与设备管理 API

**Files:**
- Create: `internal/platform/platform.go`、`internal/platform/ubuntu/runner.go`、`internal/platform/ubuntu/ubuntu.go`、`internal/platform/ubuntu/storage.go`、`internal/platform/ubuntu/network.go`、`internal/platform/ubuntu/sensors.go`、`internal/platform/ubuntu/system.go`、`internal/platform/ubuntu/peripherals.go`、对应 `*_test.go`
- Create: `internal/httpapi/device_handlers.go`、`internal/httpapi/device_handlers_test.go`
- Modify: `internal/httpapi/server.go`（`Server` 增加 `platform platform.Provider`，默认 `ubuntu.New(ubuntu.Options{})`）

**Interfaces:**
- Produces `internal/platform/platform.go`：
  ```go
  type Provider interface {
      SystemInfo(ctx context.Context) (SystemInfo, error)
      StorageDevices(ctx context.Context) ([]StorageDevice, error)
      Mount(ctx context.Context, device, mountpoint string) error
      Unmount(ctx context.Context, mountpoint string) error
      NetworkInfo(ctx context.Context) (NetworkInfo, error)
      ConfigureNetwork(ctx context.Context, iface string, cfg NetworkConfig) error
      Sensors(ctx context.Context) ([]SensorReading, error)
      Peripherals(ctx context.Context) (Peripherals, error)
  }
  type SystemInfo struct { Hostname, OSName, OSVersion, Kernel, Arch, CPUModel, Serial string; CPUCores int; MemTotal, UptimeSec uint64 }
  type StorageDevice struct { Name, KName, Path, Type, FSType, Mountpoint, Model, Serial string; Size uint64; UsagePercent int }
  type NetworkInterface struct { Name, MAC string; Up bool; IPv4, IPv6 []string }
  type NetworkInfo struct { Interfaces []NetworkInterface; Gateway string; DNS []string }
  type NetworkConfig struct { Mode, Address, Gateway string; DNS []string } // Mode: "dhcp"|"static"
  type SensorReading struct { Name, Kind, Unit string; Value float64 }
  type USBDevice struct { Bus, Address, VendorID, ProductID, Product, Manufacturer string }
  type SerialDevice struct { Name, Path string }
  type Peripherals struct { USB []USBDevice; Serial []SerialDevice }
  ```
- Produces `ubuntu.Options{Runner CommandRunner; FSRoot string; MountBases []string; Now func() time.Time}`、`ubuntu.New(Options) *Provider`（实现 `platform.Provider`）；`CommandRunner interface { Run(ctx, name string, args ...string) ([]byte, error) }`。
- Produces HTTP 路由（读取接口 `requireUser`，变更接口 `requireAdmin(requireCSRF(...))`）：
  - `GET /api/v1/device/info`、`GET /api/v1/device/storage`、`GET /api/v1/device/network`、`GET /api/v1/device/sensors`、`GET /api/v1/device/peripherals`
  - `POST /api/v1/device/storage/mount` `{device,mountpoint}` → 204
  - `POST /api/v1/device/storage/unmount` `{mountpoint}` → 204
  - `PATCH /api/v1/device/network/{iface}` `{mode, address?, gateway?, dns?}` → 204

- [ ] **Step 1: 写失败测试**
  - `ubuntu/*_test.go`：fixture 解析：`lsblk --json -b` JSON（含 disk/part/lvm 与 `fstype`、`mountpoint`、`serial`、`model`）→ `StorageDevice` 列表，`Size` 与 `UsagePercent`（0–100，整数）；`ip -j addr`/`-j route` JSON → `NetworkInfo`；`/proc/meminfo`、`/proc/cpuinfo`、`/proc/uptime`、`/sys/class/thermal/thermal_zone*/temp`、`/sys/class/hwmon/hwmon*/` 温度/风扇 → 对应结构；无传感器/空目录 → 空切片无错误；USB sysfs 与 `/sys/class/tty` → 外设列表；网络配置：检测到 `nmcli` 时调用 `nmcli connection modify ...` 与 `nmcli connection up ...` 的 argv 正确；无 `nmcli` 时写 `90-osdir-<iface>.yaml` 并调用 `netplan apply`（FSRoot 指向临时目录）。`Mount` 拒绝设备不以 `/dev/` 开头、挂载点不在 `MountBases` 内、挂载点含 `..`/符号链接逃逸；`Unmount` 对不在 MountBases 的路径拒绝。`ConfigureNetwork` 校验 interface 名正则 `^[a-zA-Z0-9_.:-]{1,15}$`，static 必须有合法 IPv4 地址。
  - `device_handlers_test.go`（fake Provider）：普通用户 GET `/device/info` 200；普通用户 POST mount 403；admin POST mount 204 且 fake 收到参数；invalid device → 400 `DEVICE_INVALID`；provider 返回错误 → 500 但响应不含内部命令细节；PATCH network 非 admin 403、合法 admin 204。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/platform/... ./internal/httpapi -v` FAIL。
- [ ] **Step 3: 实现**
  - 系统信息：读 `/etc/os-release`、`uname -m`（或 `runtime.GOARCH`）、`/proc/cpuinfo` 的 `model name`（ARM 回退 `Hardware`）、`/proc/meminfo` 的 `MemTotal`、`/proc/uptime`、`/sys/class/dmi/id/product_serial`（读不到则 `/proc/device-tree/model` 或空）；`Hostname` 用 `os.Hostname`。
  - 存储：`lsblk --json -b -o NAME,KNAME,PATH,TYPE,SIZE,FSTYPE,MOUNTPOINT,MODEL,SERIAL,LABEL,UUID`；`UsagePercent` 用 `unix.Statfs`（`/proc/mounts` 中 mountpoint）；读不到为 0。
  - 传感器：`/sys/class/thermal/thermal_zone*/temp` 除以 1000；`/sys/class/hwmon/hwmon*/name` + `temp*_input`（÷1000）/`fan*_input`（rpm）；`Kind` 取 `temperature`/`fan`/`voltage`，`Unit` 取 `celsius`/`rpm`/`volt`。
  - 外设：读取 `/sys/bus/usb/devices/*/`（`idVendor`、`idProduct`、`product`、`manufacturer`、`busnum`、`devnum`）；串口取 `/sys/class/tty` 中存在 `device` 子目录的项，`Path=/dev/<name>`。
  - `Runner` 执行 `exec.CommandContext(ctx, name, args...)`（禁止 shell）；`FSRoot` 仅用于读取 `/proc` 等 fixture 文件时拼接前缀。
  - 网络配置：`exec.LookPath("nmcli")` 存在则用 nmcli（`connection modify <iface> ipv4.method manual|auto ...`），否则写 `<FSRoot>/etc/netplan/90-osdir-<iface>.yaml`（权限 0600）并执行 `netplan apply`。
  - `Server` 新增 `WithPlatform(p platform.Provider) ServerOption`（默认 `ubuntu.New(ubuntu.Options{})`），HTTP 层校验错误映射：参数非法 400、非 admin 403、provider 错误 500（日志记录详情）。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/platform/... ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./... && go vet ./...` PASS。不提交 git。

---

### Task 8: 设备管理前端（存储、网络、传感器、外设）

**Files:**
- Create: `web/src/api/device.ts`
- Modify: `web/src/views/DeviceView.vue`（替换占位）
- Create tests: `web/src/views/DeviceView.test.ts`

**Interfaces:**
- Consumes: Task 7 的 `/api/v1/device/*` 接口；Task 6 的 `ConfirmDialog`、`useNotificationsStore`、auth store 的 `user.role`。
- Produces: `web/src/api/device.ts` 导出 `getDeviceInfo()`、`getStorage()`、`mountStorage(device, mountpoint)`、`unmountStorage(mountpoint)`、`getNetwork()`、`updateNetwork(iface, cfg)`、`getSensors()`、`getPeripherals()` 及对应 TypeScript 类型（与后端 JSON 字段一致）。

- [ ] **Step 1: 写失败测试** `DeviceView.test.ts`
  - mock API：渲染系统信息卡片（主机名、内核、CPU 型号）与存储设备行（容量格式化为可读字符串）。
  - admin 角色显示「挂载」「卸载」按钮；点击卸载弹出 ConfirmDialog，确认后调用 `unmountStorage('/mnt/usb')`。
  - user 角色不显示挂载/卸载按钮、不显示网络配置表单。
  - admin 提交静态 IP 表单（mode=static、address=192.168.1.10/24、gateway=192.168.1.1、dns=1.1.1.1）调用 `updateNetwork(iface, cfg)`，成功后提示。
  - API 报错显示错误提示且不崩溃。
- [ ] **Step 2: 运行测试确认失败**：`npm --prefix web test` FAIL。
- [ ] **Step 3: 实现**
  - 页面分 tabs：概览、存储、网络、传感器、外设；加载时并行请求，失败显示单块错误信息。
  - 存储表列：设备、类型、文件系统、容量、挂载点、使用率；admin 可挂载（输入或选择挂载点，默认 `/mnt/<device basename>`）与卸载；所有变更前 `ConfirmDialog`。
  - 网络：显示网卡列表/地址/网关/DNS；admin 可编辑以太网 IPv4（DHCP/静态、地址、网关、DNS 每行或逗号分隔）；校验 address 格式前端提示但以后端为准。
  - 容量格式化：1024 进制显示 `B/KB/MB/GB/TB`，保留 1 位小数。
- [ ] **Step 4: 运行测试确认通过**：`npm --prefix web test` PASS；`npm --prefix web run build` PASS。
- [ ] **Step 5: 全量验证**：`make build && go test ./...` PASS。不提交 git。

---

### Task 9: 文件管理后端（授权根、路径安全、文件操作、上传下载、搜索）

**Files:**
- Create: `internal/files/service.go`、`internal/files/path.go`、`internal/files/search.go`、`internal/files/service_test.go`
- Create: `internal/httpapi/files_handlers.go`、`internal/httpapi/files_handlers_test.go`
- Modify: `internal/httpapi/server.go`（注册路由）

**Interfaces:**
- Produces 服务端：
  - 错误哨兵：`files.ErrNotFound`、`files.ErrAlreadyExists`、`files.ErrPathEscape`、`files.ErrForbidden`、`files.ErrInvalid`、`files.ErrDirectoryNotEmpty`。
  - `files.NewService(db *sql.DB) *Service`；核心方法：`RootsForUser(ctx, userID int64, role string) ([]Root, error)`、`Resolve(ctx, userID int64, role string, rootID int64, rel string, write bool) (abs, rootAbs string, err error)`、`List/Stat/Mkdir/Rename/Copy/Move/Delete/Search`（签名以 HTTP 语义为准，测试覆盖行为）。
  - `Root{ID int64; Name, Path, Access string}`（`Access` 为 `rw`/`ro`；admin 对所有根 `rw`）。
- Produces HTTP 路由（全部 `requireUser`，变更需 `requireCSRF`；roots 管理仅 admin）：
  - `GET /api/v1/files/roots` → `{"roots":[{id,name,path,access}]}`
  - 管理：`GET/POST /api/v1/file-roots`、`PATCH/DELETE /api/v1/file-roots/{id}`、`PUT /api/v1/users/{id}/file-roots` `{roots:[{rootId,access}]}`（admin）
  - `GET /api/v1/files/list?rootId=&path=&page=&pageSize=` → `{"items":[{name,type,size,mtime}],"truncated":false}`（`type`: `file`|`dir`|`symlink`；按「目录优先、再按名称」排序；默认 pageSize 500、上限 1000）
  - `GET /api/v1/files/stat?rootId=&path=` → Item
  - `POST /api/v1/files/mkdir` `{rootId,path}`；`POST /api/v1/files/rename` `{rootId,path,newName}`；`POST /api/v1/files/copy` `{rootId,src,dst}`；`POST /api/v1/files/move` `{rootId,src,dst}`；`POST /api/v1/files/delete` `{rootId,path,recursive}`
  - `POST /api/v1/files/upload?rootId=&path=`（multipart 字段 `file`，`path` 为目标目录相对路径，文件名取上传 basename）
  - `GET /api/v1/files/download?rootId=&path=`（支持 `Range`、`Content-Disposition` 含 `filename*`）
  - `GET /api/v1/files/search?rootId=&path=&q=` → `{"items":[...],"truncated":bool}`（默认最多扫描 10000 项或 3 秒）

- [ ] **Step 1: 写失败测试**
  - `service_test.go`：
    - 路径安全：根 `/tmp/root-a`；`Resolve(rel="../../etc/passwd")` → `ErrPathEscape`；根内指向根外的符号链接 → `ErrPathEscape`；前缀相似目录 `/tmp/root-ab` 不被误判为根内；`rel=""`/`"."` 合法指向根自身。
    - 授权：用户仅被分配 `root-a ro` 时 `Mkdir` → `ErrForbidden`；未分配根 → `ErrForbidden`；admin 对任意根 `rw`。
    - CRUD：`Mkdir("sub")`、上传文件、`List` 排序、`Rename`、`Copy` 目录递归、`Move`、`Delete` 非空目录且 `recursive=false` → `ErrDirectoryNotEmpty`、`recursive=true` 成功；删除根自身（`path=""` 或 `"."`）→ `ErrInvalid`；`Copy`/`Move` 到自身子路径 → `ErrInvalid`。
    - 上传：写临时文件后原子重命名；模拟写入失败（不可写目录）不留下 `.osdir-upload-*` 文件；同名上传覆盖（原子替换）；上传文件名取 `filepath.Base`（`../evil.txt` → 写入目标目录的 `evil.txt`）。
    - 下载：Range 请求 `bytes=0-3` 返回 206 与正确 4 字节；越界 Range 416；中文文件名 `Content-Disposition` 含 `filename*=`。
    - 搜索：`List` 子目录搜索按名称包含匹配；`SearchOptions{MaxEntries: 3, Timeout: time.Second}` 对 10 个匹配目录返回 `truncated=true`。
    - 管理：admin 创建根（绝对路径+存在目录），普通用户调 `/file-roots` 403；`PUT /users/{id}/file-roots` 校验 rootId 存在、access 为 `rw`/`ro`。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/files ./internal/httpapi -v` FAIL。
- [ ] **Step 3: 实现**
  - 路径解析流程：查根 → 校验访问权（`write` 需 `rw` 或 admin）→ `filepath.Join(root.Path, rel)` → 拒绝绝对 `rel`（Clean 后若以 `/` 开头或包含 NUL）→ `filepath.EvalSymlinks` 解析（不存在时解析父目录）→ 用 `filepath.Rel` 校验结果不以 `..` 开头 → 返回解析后的绝对路径与根绝对路径。
  - 所有文件操作使用解析后的绝对路径；写操作前检查父目录存在；`rename`/`move`/`copy` 仅接收单个 `rootId`（同根）且目标在根内；`copy` 递归复制目录，限制并发为 1（顺序复制）。
  - 上传：`http.MaxBytesReader` 限制 2 GiB（`2<<30`，常量 `MaxUploadBytes`）；用 `os.CreateTemp(targetDir, ".osdir-upload-*")` 流式 `io.Copy`，`Sync` 后 `Rename` 到最终路径，出错 `defer os.Remove(tmp)`；目标文件名用 `filepath.Base(header.Filename)` 并拒绝空/`.`/`..`。
  - 下载：打开文件 `os.Open` 后 `http.ServeContent(w, r, name, modTime, f)`；`Content-Disposition` 用 `mime.FormatMediaType("attachment", map[string]string{"filename": name})`。
  - 搜索：`filepath.WalkDir` 递归，受 `context.WithTimeout` 与条目计数约束；返回 `truncated`。
  - 审计：`mkdir/rename/copy/move/delete/upload` 写 `audit_logs`（action `file.<op>`，target 根+相对路径，result `ok|error`）。
  - 根管理：`POST /file-roots` 校验绝对路径、`os.Stat` 为目录、路径唯一；`DELETE` 删除根同时级联用户授权；`PUT /users/{id}/file-roots` 校验 `access in (rw,ro)`。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/files ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./... && go vet ./...` PASS。不提交 git。

---

### Task 10: 文件管理前端与用户/文件根管理页面

**Files:**
- Create: `web/src/api/files.ts`、`web/src/api/users.ts`
- Modify: `web/src/views/FilesView.vue`、`web/src/views/SettingsView.vue`（替换占位）
- Create tests: `web/src/views/FilesView.test.ts`、`web/src/views/SettingsView.test.ts`

**Interfaces:**
- Consumes: Task 4 的 users/audit API、Task 9 的 files/file-roots API。
- Produces:
  - `web/src/api/files.ts`：`getMyRoots()`、`listFiles(rootId,path,page?)`、`statFile`、`mkdir`、`renameFile`、`copyFile`、`moveFile`、`deleteFile`、`uploadFile(rootId, path, file, onProgress?)`（fetch FormData）、`searchFiles(rootId,path,q)`、`downloadUrl(rootId,path)`；根管理：`getFileRoots()`、`createFileRoot`、`updateFileRoot`、`deleteFileRoot`、`setUserFileRoots(userId, roots)`。
  - `web/src/api/users.ts`：`listUsers()`、`createUser`、`updateUser`、`deleteUser`、`changePassword(userId, body)`。

- [ ] **Step 1: 写失败测试**
  - `FilesView.test.ts`：mock API：渲染 roots 选择器与目录项；点击目录更新路径前缀（面包屑）；点击返回上级；删除触发 ConfirmDialog，确认后调用 `deleteFile` 并刷新列表；上传调用 `uploadFile` 后在列表中出现新文件（mock 刷新）；搜索调用 `searchFiles` 并展示结果与截断提示。
  - `SettingsView.test.ts`：admin 角色显示「用户管理」「文件根」页签；创建用户表单提交调用 `createUser`；用户行禁用开关调用 `updateUser(userId,{disabled:true})`；重置密码弹窗调用 `changePassword`；文件根页签新增根调用 `createFileRoot`，删除根先确认；普通用户不显示管理页签，仅显示「修改密码」并校验当前密码。
- [ ] **Step 2: 运行测试确认失败**：`npm --prefix web test` FAIL。
- [ ] **Step 3: 实现**
  - `FilesView`：左侧根选择 + 面包屑 + 操作栏（新建文件夹、上传、搜索）；列表列：名称（目录可点击进入）、大小、修改时间、操作（重命名、复制到同一根内路径、移动到同一根内路径、删除、下载）；复制/移动/重命名使用小型表单输入目标相对路径（同根）；`delete` 使用 ConfirmDialog；`ro` 根隐藏写操作按钮。
  - `SettingsView`：admin 页签：用户列表（创建、启用/禁用、改角色、重置密码、删除）、文件根（新增/编辑/删除）、用户授权（选择用户 + 勾选根与 rw/ro 保存 `PUT /users/{id}/file-roots`）；普通用户仅「修改密码」表单（当前密码、新密码）。
  - 权限判断用 `useAuthStore().user?.role === 'admin'`；所有 API 错误通过通知/行内提示显示。
- [ ] **Step 4: 运行测试确认通过**：`npm --prefix web test` PASS；`npm --prefix web run build` PASS。
- [ ] **Step 5: 全量验证**：`make build && go test ./...` PASS。不提交 git。

---

### Task 11: 状态监控后端（采集、WebSocket、历史聚合）

**Files:**
- Create: `internal/metrics/types.go`、`internal/metrics/collector.go`、`internal/metrics/hub.go`、`internal/metrics/history.go`、`internal/metrics/collector_test.go`、`internal/metrics/history_test.go`
- Create: `internal/httpapi/metrics_handlers.go`、`internal/httpapi/ws.go`、`internal/httpapi/ws_test.go`
- Modify: `internal/httpapi/server.go`（`WithMetrics` 选项）、`cmd/osdir/main.go`（`serve` 启动 collector 与 history，Shutdown 时 flush）

**Interfaces:**
- Produces `internal/metrics`：
  ```go
  type Snapshot struct {
      Ts           int64         `json:"ts"`
      CPUUsage     float64       `json:"cpuUsage"`
      Load1        float64       `json:"load1"`
      Load5        float64       `json:"load5"`
      Load15       float64       `json:"load15"`
      MemTotal     uint64        `json:"memTotal"`
      MemUsed      uint64        `json:"memUsed"`
      MemAvailable uint64        `json:"memAvailable"`
      SwapTotal    uint64        `json:"swapTotal"`
      SwapUsed     uint64        `json:"swapUsed"`
      Disks        []DiskUsage   `json:"disks"`
      Networks     []NetUsage    `json:"networks"`
      Temperatures []Temperature `json:"temperatures"`
      UptimeSec    uint64        `json:"uptimeSec"`
      ProcessCount int           `json:"processCount"`
  }
  type DiskUsage struct { Device, Mount string; Total, Used uint64; ReadBps, WriteBps float64 }
  type NetUsage struct { Name string; RxBps, TxBps float64 }
  type Temperature struct { Name string; Celsius float64 }
  ```
  - `metrics.Options{Root string; Interval time.Duration; Now func() time.Time}`；`NewCollector(Options) *Collector`；`(*Collector).Start(ctx context.Context, publish func(Snapshot))`；`(*Collector).Snapshot(ctx) (Snapshot, error)`；默认 Interval 2s，Root 默认 `/`。
  - `NewHub() *Hub`；`(*Hub).Subscribe() (<-chan Snapshot, func())`（缓冲 1，满则丢弃旧值/非阻塞）；`(*Hub).Publish(Snapshot)`；`(*Hub).SubscriberCount() int`。
  - `NewHistory(db *sql.DB, retention time.Duration, now func() time.Time) *History`；`(*History).Record(ctx, Snapshot)`（按分钟聚合 avg/max）；`(*History).Flush(ctx)`；`(*History).Query(ctx, metric string, from, to int64) ([]Point, error)`；`Point{Ts int64; Avg, Max float64}`；`(*History).Cleanup(ctx) error`（默认保留 7 天）。历史指标命名：`cpu.usage`、`load.1`、`memory.used`、`memory.total`、`disk.used`（label=mount）、`disk.read_bps`（label=device）、`disk.write_bps`（label=device）、`net.rx_bps`（label=iface）、`net.tx_bps`（label=iface）、`temp.celsius`（label=name）。
- Produces HTTP：
  - `GET /api/v1/metrics/current`（requireUser）→ Snapshot
  - `GET /api/v1/metrics/history?metric=&from=&to=`（requireUser）→ `{"points":[{ts,avg,max}]}`
  - `GET /api/v1/ws`（requireUser，WebSocket）：客户端发送 `{"type":"subscribe","topic":"metrics"}` 后，每个采样周期收到 `{"type":"metrics","data":Snapshot}`；30s ping/pong；最大并发 32（超过返回 503）。
- [ ] **Step 1: 写失败测试**
  - `collector_test.go`（fixture `Root` 临时目录写 `/proc/stat` 两次采样、`/proc/meminfo`、`/proc/loadavg`、`/proc/uptime`、`/proc/net/dev`、`/proc/diskstats`、`/sys/class/thermal/thermal_zone0/temp`）：两次采样计算 CPU 使用率 25.0%（第二个采样 idle 差值/总差值=75%）；内存已用 = total - available；网络 rx/tx 速率正确；温度 42.5°C；缺失磁盘/网卡/传感器文件时不报错且对应切片为空。
  - `history_test.go`：固定时钟，同一分钟 `Record` 3 个快照后 `Flush` → 查询 `cpu.usage` 返回单点 `avg` 为平均、`max` 为最大；跨分钟产生两点；`Cleanup` 删除 8 天前记录、保留 6 天前记录。
  - `ws_test.go`：未登录连接 `/api/v1/ws` → HTTP 401；登录后升级成功，发送 `{"type":"subscribe","topic":"metrics"}` 后收到 `type=="metrics"` 且含 `cpuUsage` 字段；客户端超过 32 连接时第 33 个返回 503；无订阅时收不到广播；断开后 Hub 订阅数归零。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/metrics ./internal/httpapi -v` FAIL；先 `go get github.com/gorilla/websocket`。
- [ ] **Step 3: 实现**
  - CPU 使用率：读取 `/proc/stat` 第一行 `cpu ...`，按 tick 差值算 `1 - idleDelta/totalDelta`（`idle+iowait` 视为 idle）；
  - 内存取 `/proc/meminfo`；load 取 `/proc/loadavg` 前三数；uptime 取 `/proc/uptime` 第一个数；进程数统计 `/proc` 下纯数字目录。
  - 磁盘：`/proc/mounts` 中 `ext4|ext3|xfs|btrfs|vfat|ntfs|fuse.*` 类型挂载点用 `unix.Statfs` 算 used/total；`/proc/diskstats` 字段 3(fields[2]) read sectors*512 / fields[6] write sectors*512 差值 ÷ 时间；映射设备名去 `/dev/` 前缀。
  - 网络：`/proc/net/dev` 解析每行 rx bytes/tx bytes 差值 ÷ 时间。
  - Collector ≈ 每秒 tick？按 Options.Interval 定时；`Snapshot()` 现场计算一次（用固定 Root/Now）不依赖后台运行；`Start` 在每个周期计算并调用 `publish`；内部保存上一采样用于差值。
  - Hub：map[chan Snapshot]struct{} + mutex；`Publish` 对每个 subscriber 非阻塞发送（缓冲满则丢弃当前值）；退订函数关闭 channel 并从 map 删除。
  - WS handler：gorilla/websocket `Upgrader{CheckOrigin: 同 Host 或空}`；为每个连接单独 goroutine 读消息；订阅后从 Hub 取 Snapshot 写 `{"type":"metrics","data":...}`；写 ping 30s；并发计数用 `atomic.Int32`，>=32 时 `http.Error(w, ..., 503)`；退出时候选取消订阅并计数减一。
  - History：`Record` 按 `ts/60` 分组累加各 metric+label 的 sum/count/max；分钟切换或 `Flush` 时写 `INSERT ... ON CONFLICT(ts,metric,label) DO UPDATE SET avg=excluded.avg,max=excluded.max`；`Cleanup` 删除 `ts < now - retention.Seconds()`；`Query` 按 `(metric, ts range)` 升序返回。
  - `WithMetrics(collector, history, hub) ServerOption`；`serve` 创建 `history := metrics.NewHistory(db, 7*24*time.Hour, time.Now)`、`hub := metrics.NewHub()`、`collector := metrics.NewCollector(metrics.Options{Interval: 2*time.Second})`，`go collector.Start(ctx, func(s){ hub.Publish(s); history.Record(ctx, s) })`；另起每日 Cleanup ticker。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/metrics ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./... && go vet ./...` PASS。不提交 git。

---

### Task 12: 状态监控前端（实时卡片 + 曲线）

**Files:**
- Create: `web/src/api/metrics.ts`、`web/src/api/ws.ts`、`web/src/stores/metrics.ts`、`web/src/stores/metrics.test.ts`、`web/src/views/MetricsView.test.ts`
- Modify: `web/src/views/MetricsView.vue`（替换占位）、`web/package.json`（加入 `uplot`）

**Interfaces:**
- Consumes: Task 11 的 `/api/v1/metrics/current`、`/api/v1/metrics/history`、`/api/v1/ws`。
- Produces:
  - `web/src/api/metrics.ts`：`getCurrentMetrics()`、`getMetricsHistory(metric, from, to)` 与 `Snapshot`/`Point` 类型。
  - `web/src/api/ws.ts`：`connectMetricsSocket(onSnapshot: (s: Snapshot) => void): { close(): void }`；连接 `/api/v1/ws`（同源 ws(s)://），打开后发送 `{"type":"subscribe","topic":"metrics"}`；断线 3 秒后重连；关闭旗标后不再重连。
  - `web/src/stores/metrics.ts`：`useMetricsStore`：state `current: Snapshot|null`、`history: Record<string, Point[]>`；actions `applySnapshot(s)`、`loadHistory(metric, range)`；getter/格式化工具 `formatBytes(n)`。
  - `MetricsView.vue`：顶部卡片（CPU 使用率、内存已用/总量、负载、运行时间、温度）与 4 个 uPlot 折线图（CPU、内存、网络、磁盘，范围 1h/6h/24h/7d 切换）。

- [ ] **Step 1: 写失败测试**
  - `metrics.test.ts`：`applySnapshot` 更新 `current`；`loadHistory('cpu.usage', {from,to})` mock API 后写入 `history['cpu.usage']`；`formatBytes(1536)` 返回 `"1.5 KB"`（1024 进制）。
  - `MetricsView.test.ts`：mock metrics store 与 ws，渲染 CPU 卡片显示 `25%`；切换范围触发 `loadHistory('cpu.usage', ...)`；mock web socket 推送快照后卡片更新。
- [ ] **Step 2: 运行测试确认失败**：`npm --prefix web test` FAIL（`npm --prefix web install uplot`）。
- [ ] **Step 3: 实现**
  - 卡片/图表使用轻量自绘布局；uPlot 在 `onMounted` 初始化并在 `watch` 中 `setData`；组件卸载 `destroy`；jsdom 测试中 mock `uplot` 模块。
  - WS 客户端封装重连与清理；`MetricsView` `onUnmounted` 关闭连接。
  - 历史范围映射：1h/6h/24h/7d → `[now - 3600, now]` 等；步长由后端按数据点返回。
- [ ] **Step 4: 运行测试确认通过**：`npm --prefix web test` PASS；`npm --prefix web run build` PASS。
- [ ] **Step 5: 全量验证**：`make build && go test ./...` PASS。不提交 git。

---

### Task 13: 应用包、manifest 与生命周期管理（后端）

**Files:**
- Create: `internal/apps/manifest.go`、`internal/apps/package.go`、`internal/apps/lifecycle.go`、`internal/apps/manager.go`、`internal/apps/manifest_test.go`、`internal/apps/package_test.go`、`internal/apps/manager_test.go`
- Create: `internal/httpapi/apps_handlers.go`、`internal/httpapi/apps_handlers_test.go`
- Modify: `internal/httpapi/server.go`（`WithApps`）

**Interfaces:**
- Produces `internal/apps`：
  - `Manifest{SchemaVersion int; ID, Name, Version, Description, Icon, Publisher, Trust string; Entry Entry; Service *Service}`、`Entry{Type, Path string}`、`Service{Command []string; Upstream Upstream}`、`Upstream{Kind string}`；`ParseManifest(data []byte) (Manifest, error)`、`ValidateManifest(m Manifest) error`。
  - `ExtractPackage(r io.Reader, maxBytes int64, destDir string) (Manifest, error)`（拒绝绝对路径、`..`、符号链接、设备文件、超过 `maxBytes`；包内必须有 `manifest.json`；静态应用必须存在 `ui/index.html`）。
  - `type Lifecycle interface { DaemonReload(ctx) error; Enable(ctx, unit string) error; Start(ctx, unit string) error; Stop(ctx, unit string) error; Restart(ctx, unit string) error; Disable(ctx, unit string) error; IsActive(ctx, unit string) (bool, error); Logs(ctx, unit string, lines int) (string, error) }`；`NewSystemdLifecycle(runner Runner) Lifecycle`；`type Runner interface { Run(ctx, name string, args ...string) ([]byte, error) }`（`OSRunner` 用 `exec.CommandContext`）。
  - `ManagerOptions{DB *sql.DB; AppsDir, DataDir, RunDir, UnitDir string; Lifecycle Lifecycle; Runner Runner; Now func() time.Time}`；`NewManager(ManagerOptions) *Manager`；`(*Manager).List(ctx, userID int64, role string) ([]AppView, error)`、`Install(ctx, r io.Reader, installedBy int64) (AppView, error)`、`Start/Stop/Restart(ctx, id string) error`、`Uninstall(ctx, id string, deleteData bool) error`、`UpdateSettings(ctx, id string, autostart *bool, allowedUserIDs *[]int64) error`、`Logs(ctx, id string, lines int) ([]string, error)`、`Target(ctx, userID int64, role, id string) (Target, error)`（`Target{ID, Kind, UpstreamAddr, UIDir string}`，`Kind` 为 `static|unix|tcp`；未授权 `ErrForbidden`、不存在 `ErrNotFound`）。
  - `AppView{ID, Name, Version, Description, Icon, Publisher string; Entry Entry; Status string; Autostart bool; AllowedUserIDs []int64}`。
- Produces HTTP（全部 `requireUser`，变更 admin + CSRF）：
  - `GET /api/v1/apps` → `{"apps":[AppView...]}`（admin 全部；普通用户仅被授权的）
  - `POST /api/v1/apps/install`（multipart `package`）→ 201 `{"app":AppView}`
  - `DELETE /api/v1/apps/{id}?deleteData=true|false` → 204
  - `POST /api/v1/apps/{id}/start|stop|restart` → 204
  - `PATCH /api/v1/apps/{id}` `{autostart?:bool, allowedUserIds?:[]int64}` → 200 `{"app":AppView}`
  - `GET /api/v1/apps/{id}/logs?lines=200` → `{"lines":["..."]}`

- [ ] **Step 1: 写失败测试**
  - `manifest_test.go`：合法静态 manifest（无 service，含 `ui/index.html`）通过；合法服务 manifest（`service.command:["bin/app"]`、`upstream.kind:"unix"`）通过；`id:"Bad_ID"`、`schemaVersion:2`、`entry.type:"popup"`、`entry.path:"../x"`、`command` 为空、`upstream.kind:"bogus"`、`trust:"untrusted"` 均报错；`id` 重复由 Manager 报 `ErrAlreadyExists`。
  - `package_test.go`：构造 tar.gz（manifest + ui/index.html）→ 解压成功；含 `../evil` 成员 → 报错且不在目标外产生文件；含符号链接成员 → 报错；缺 `manifest.json` 或静态应用缺 `ui/index.html` → 报错；超过 maxBytes → 报错。
  - `manager_test.go`（临时 AppsDir/DataDir/RunDir/UnitDir + fake Lifecycle + fake Runner）：安装服务应用生成 `osdir-app-<id>.service` 文件，含 `ExecStart=` 且占位符 `${OSDIR_APP_SOCKET}` 被替换为 `<RunDir>/apps/<id>/app.sock`、`Environment=OSDIR_APP_ID=<id>`；调用 fake lifecycle 的 `Enable`/`Start`/`DaemonReload`；安装静态应用不调用 lifecycle、不写 unit，`Target.Kind=="static"`；`Stop/Start/Restart/Uninstall` 调用正确 lifecycle 方法与 unit 名；`Uninstall(deleteData=false)` 保留数据目录，`true` 删除；`List` 对普通用户只返回已授权应用；`Target` 对未授权普通用户返回 `ErrForbidden`；`UpdateSettings` 更新 autostart 与 app_access；`Logs` 调用 lifecycle.Logs。
  - `apps_handlers_test.go`：admin 上传合法 `.opkg` → 201；普通用户调 install → 403；GET `/apps` 过滤；PATCH 非 admin 403；上传损坏包 → 400 `APP_PACKAGE_INVALID`。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/apps ./internal/httpapi -v` FAIL。
- [ ] **Step 3: 实现**
  - 校验规则：`schemaVersion==1`；`id` 正则 `^[a-z0-9]([a-z0-9.-]{0,62}[a-z0-9])?$`；`name`/`version`/`icon` 非空（icon 为相对路径且不含 `..`）；`entry.type in (iframe,url)`，`entry.path` 为空时默认 `/`，必须以 `/` 开头且不含 `..`；`trust` 为空或 `trusted`；`service!=nil` 时 `command` 非空、`command[0]` 为包内相对可执行路径（不含绝对路径/`..`），`upstream.kind` 为 `""`/`unix`/`tcp`（空按 `unix`）；`service==nil` 时必须有 `ui/index.html`。
  - 包解压：`archive/tar` + `compress/gzip`，循环校验每个 header 的 `Name`（`filepath.Clean` 后不得以 `..` 开头、不得绝对路径、不得以 `/` 结尾以外的类型）、`Typeflag` 仅允许 `TypeDir`/`TypeReg`（以及普通文件），限制总字节数；解压写入 `destDir` 临时目录，成功后由 Manager 重命名。
  - 安装：校验 id 不存在 → 解压到 `<AppsDir>/.tmp-<rand>` → 计算 upstream（unix 固定 `<RunDir>/apps/<id>/app.sock`；tcp 通过 `net.Listen("tcp","127.0.0.1:0")` 取端口后关闭；static 无 upstream）→ 创建目录 `<AppsDir>/<id>`、`<DataDir>/apps/<id>`（数据目录权限 0700）、`<RunDir>/apps/<id>`；服务应用创建系统用户 `appUserName(id)`（`osdir-app-<前20位 [a-z0-9-] 字符>-<sha256(id)前6位 hex>`）调用 `useradd --system --no-create-home --shell /usr/sbin/nologin <user>`，`chown -R <user> <dataDir>`；生成 systemd unit（内容如下）并写 `<UnitDir>/osdir-app-<id>.service`；调用 `DaemonReload` → `Enable` → `Start`；写入 `apps` 表（`manifest_json`、`upstream_kind`、`upstream_addr`、`autostart=1`、`created_by`）；失败时回滚清理临时目录/已建目录/用户并返回错误。
  - unit 模板：
    ```ini
    [Unit]
    Description=osdir app <id>
    After=network.target

    [Service]
    User=<appUser>
    WorkingDirectory=<AppsDir>/<id>
    ExecStart=<command... 占位符替换后的 argv>
    Environment=OSDIR_APP_ID=<id>
    Environment=OSDIR_APP_DATA_DIR=<DataDir>/apps/<id>
    Environment=OSDIR_APP_CONFIG_DIR=<DataDir>/apps/<id>/config
    Environment=OSDIR_APP_PORT=<port>
    Environment=OSDIR_APP_SOCKET=<socket>
    Restart=on-failure

    [Install]
    WantedBy=multi-user.target
    ```
    占位符替换（command 参数中）：`${OSDIR_APP_PORT}`、`${OSDIR_APP_SOCKET}`、`${OSDIR_APP_DATA_DIR}`、`${OSDIR_APP_CONFIG_DIR}`；argv 用空格拼接时参数含空格的需用双引号包裹（或简单规则：unit 用 `ExecStart=` 直接拼接并拒绝含空白/换行的参数；实现为校验 command 每个参数不含空白/控制字符，否则安装报错 `APP_COMMAND_INVALID`）。
  - 生命周期方法调用 `systemctl`（`daemon-reload`、`enable --now`、`start`、`stop`、`restart`、`disable --now`、`is-active`、`journalctl -u <unit> -n <lines> --no-pager`）；`UpdateSettings` 修改 `autostart` 时同步调用 `Enable`/`Disable`；静态应用调用 `Start/Stop/Restart` 返回 409 `APP_NO_SERVICE`，`Logs` 返回空列表。
  - `Target`：查 `apps` 表 → admin 或 `app_access` 存在 → 根据 `upstream_kind/addr` 与 install 目录返回 Target（static 的 `UIDir=<AppsDir>/<id>/ui`）。
  - 审计：`app.install`、`app.uninstall`、`app.start`、`app.stop`、`app.restart`、`app.update`。
  - 上传 handler 用 `http.MaxBytesReader` 限制 200 MiB 并传 `io.LimitReader` 给 Manager。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/apps ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./... && go vet ./...` PASS。不提交 git。

---

### Task 14: 统一网关 `/apps/<id>/`（HTTP + WebSocket + 静态应用 + 头清洗）

**Files:**
- Create: `internal/gateway/gateway.go`、`internal/gateway/gateway_test.go`
- Modify: `internal/httpapi/server.go`（注册 `/apps/` 路由，读取 `SessionUser` 后调用 gateway）

**Interfaces:**
- Consumes: Task 13 的 `apps.Manager.Target(ctx, userID, role, id) (apps.Target, error)`。
- Produces: `gateway.New(checker TargetChecker) *Handler`（`type TargetChecker interface { Target(ctx context.Context, userID int64, role, appID string) (apps.Target, error) }`）；`(*Handler).Serve(w http.ResponseWriter, r *http.Request, userID int64, role string)`；HTTP 路由 `mux.Handle("/apps/", s.requireUser(http.HandlerFunc(s.handleAppGateway)))`。

- [ ] **Step 1: 写失败测试** `gateway_test.go`（httptest 上游 + fake TargetChecker 或真实 Manager）
  - 服务应用代理：上游 httptest server 记录收到的 `r.Header`、`r.URL.Path`、`r.Host`；请求 `/apps/foo/assets/a.js?x=1` 带 Cookie/伪造 `X-Osdir-User: evil`/`X-Forwarded-For: 1.2.3.4` → 上游看到路径 `/assets/a.js`、query `x=1`、`X-Osdir-User` 为当前登录用户名（不是 evil）、`X-Osdir-Role` 为 `admin`、`X-Osdir-User-Id` 正确、`X-Osdir-App-Id: foo`、`X-Forwarded-Prefix: /apps/foo`，且**不含 `Cookie`**、不含伪造的 `X-Forwarded-For`（或由 Proxy 重写为真实客户端 IP，测试断言不是 `1.2.3.4`）。
  - 权限：未认证（handler 外层 requireUser 返回 401）；`Target` 返回 `ErrForbidden` → 403 `APP_FORBIDDEN`；不存在 → 404 `APP_NOT_FOUND`。
  - 静态应用：`Target{Kind:"static", UIDir: tmp/ui}`，`/apps/foo/index.html` 返回 200 内容；`/apps/foo/../secret`/`%2e%2e` → 404/403 且不读到 `tmp/secret`；不存在路径时 SPA 回退返回 `index.html`。
  - WebSocket：上游 httptest WebSocket echo（gorilla Upgrader）；通过 gateway dial `/apps/foo/ws` 带登录 Cookie（httptest.Server 包装整个 httpapi Server handler）；收到回显 `ping`；确认上游可见 `X-Osdir-User`。
  - 上游不可用：Target 指向不存在的 unix socket → 502 `GATEWAY_UPSTREAM`，JSON 错误信封。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/gateway -v` FAIL。
- [ ] **Step 3: 实现**
  - 解析路径：`/apps/` 后第一段为 appID，其余为转发路径（保留 query）；appID 需匹配 manifest id 正则；空 path 视为 `/`。
  - 静态：用 `os.Open` 打开 `filepath.Join(UIDir, cleanRel)`，校验 `EvalSymlinks` 后仍在 UIDir 下；不存在且请求无扩展名（或非文件）时返回 `index.html`（200）；目录请求查找其 `index.html`；设置 `Content-Type` 用 `mime.TypeByExtension` 或 `http.ServeContent`。
  - 代理：
    - `unix`：`http.Transport{DialContext: ... net.Dial("unix", addr)}`，目标 URL `http://app`；
    - `tcp`：目标 `http://<addr>`；
    - `httputil.ReverseProxy` 用 `Rewrite`（Go 1.20+）：`out.SetURL(target)`（保留 path 已剥离前缀）、删除 `X-Osdir-*`/`X-Forwarded-*`/`Cookie`、设置 `X-Forwarded-Prefix: /apps/<id>`、`X-Osdir-User-Id`、`X-Osdir-User`、`X-Osdir-Role`、`X-Osdir-App-Id`；`ErrorHandler` 写 502 JSON 错误并记录日志。
    - `FlushInterval: -1` 支持流式/WebSocket；确认 `ReverseProxy` 对 `Upgrade` 头工作（gorilla 测试覆盖）。
  - 在 `httpapi.Server` 中加 `WithApps(m *apps.Manager)` 并在 `serve` 注入 `apps.NewManager(...)`（用默认目录与 `NewSystemdLifecycle` 的 `OSRunner`）；`Handler()` 中 `mux.Handle("/apps/", s.requireUser(http.HandlerFunc(s.handleAppGateway)))`；`handleAppGateway` 取 `UserFromContext` 并调用 gateway `Serve`。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/gateway ./internal/httpapi -v` PASS。
- [ ] **Step 5: 全量验证**：`go test ./... && go vet ./...` PASS。不提交 git。

---

### Task 15: 应用中心前端、桌面应用入口与宿主集成

**Files:**
- Create: `web/src/api/apps.ts`、`web/src/stores/apps.ts`、`web/src/stores/apps.test.ts`、`web/src/views/AppsView.test.ts`
- Modify: `web/src/views/AppsView.vue`（替换占位）、`web/src/shell/DesktopShell.vue`、`web/src/shell/StartMenu.vue`、`web/src/apps/registry.ts`（接入已安装应用与 Host Bridge 上下文）
- Create: `web/src/shell/appBridge.ts`（或复用 `wm/protocol.ts`）并把 iframe 应用上下文与消息接线

**Interfaces:**
- Consumes: Task 13/14 的 `/api/v1/apps*` 与 `/apps/<id>/*`；Task 6 的 windowStore、protocol、notifications。
- Produces:
  - `web/src/api/apps.ts`：`listApps()`、`installApp(file: File)`（FormData `package`）、`uninstallApp(id, deleteData?)`、`startApp/stopApp/restartApp(id)`、`updateApp(id, {autostart?, allowedUserIds?})`、`getAppLogs(id, lines?)`；类型 `AppView`。
  - `web/src/stores/apps.ts`：`useAppsStore`：`apps: AppView[]`、`loaded`；actions `load()`、`install(file)`、`uninstall(id, deleteData)`、`start/stop/restart(id)`、`update(id, patch)`、`logs(id)`；`getIframeAppDef(app: AppView): AppDef`（`id: 'app:'+app.id`、`kind:'iframe'`、`url:'/apps/'+app.id + (app.entry.path==='/'?'':app.entry.path)`、title/icon 来自 manifest）。
  - 桌面壳启动时 `apps.load()`，开始菜单/桌面图标显示内置 + 已安装且当前用户可见的应用；点击 iframe 应用打开窗口并加载 `AppSurface`；`DesktopShell` 将 `osdir:context` 与 `handleAppMessage` 接入窗口。
- [ ] **Step 1: 写失败测试**
  - `apps.test.ts`：mock API：`load()` 写入 apps；`install(file)` 调用 `installApp` 后刷新列表；`getIframeAppDef` 生成正确 URL（entry.path `/` 与 `/ui` 两种情况）；`uninstall` 调用 delete 并刷新。
  - `AppsView.test.ts`：mock store：渲染应用列表与状态标签；admin 上传 `.opkg` 触发 install；点击停止调用 stop；删除打开 ConfirmDialog 后调用 uninstall；普通用户看不到启停/卸载/上传按钮；点击「日志」调用 logs 并展示行。
  - `DesktopShell.test.ts`（追加或新测试）：已安装 iframe 应用出现在开始菜单，点击后打开窗口，`AppSurface` iframe `src` 为 `/apps/<id>/`；Host Bridge 收到 `osdir:window.setTitle` 更新窗口标题（可 mock AppSurface）。
- [ ] **Step 2: 运行测试确认失败**：`npm --prefix web test` FAIL。
- [ ] **Step 3: 实现**
  - `AppsView`：表格列：图标/名称/版本/状态/自启/允许用户（admin 可编辑）/操作（安装上传、启动、停止、重启、卸载、日志）；上传 input `accept=".opkg,.tar.gz"`；`ConfirmDialog` 用于卸载；日志弹窗显示 `<pre>`。
  - `DesktopShell` 加载 `useAppsStore().load()` 并传给 `getApps(user.role, apps)`；`open` 时将 iframe app 的 `url` 传入 windowStore；`AppSurface` 加载完成后发送 `osdir:context`；`window.addEventListener('message')` 只在 `event.source === iframe.contentWindow` 时调用 `handleAppMessage`。
  - 权限：普通用户只看到被授权应用；上传/启停/卸载/编辑仅 admin 显示。
- [ ] **Step 4: 运行测试确认通过**：`npm --prefix web test` PASS；`npm --prefix web run build` PASS。
- [ ] **Step 5: 全量验证**：`make build && go test ./...` PASS。不提交 git。

---

### Task 16: 应用开发接口交付物（manifest schema、示例应用、打包脚本、指南）

**Files:**
- Create: `docs/app-dev/manifest.schema.json`、`docs/app-dev/guide.md`、`scripts/pack-app.sh`、`examples/apps/static-hello/manifest.json`、`examples/apps/static-hello/icon.svg`、`examples/apps/static-hello/ui/index.html`、`examples/apps/service-demo/manifest.json`、`examples/apps/service-demo/icon.svg`、`examples/apps/service-demo/server/main.go`、`examples/apps/service-demo/ui/index.html`（service 应用也可以有静态页面？入口由 service 提供；保留 ui 可选）
- Create tests: `internal/apps/examples_test.go`、`tests/pack_app_test.sh`（或 Go 测试 `internal/apps/examples_test.go` 同时校验打包脚本输出）
- Modify: `docs/开发文档/详细设计/osdir/README.md`（补充应用开发接口交付位置）

**Interfaces:**
- Consumes: Task 13 的 `apps.ParseManifest`/`ExtractPackage`。
- Produces:
  - `scripts/pack-app.sh <app-dir> <output.opkg>`：校验 `manifest.json` 存在，按目录内容打包 tar.gz（保持 manifest.json 在包根），退出码 0/1；输出为 `tar -czf`。
  - `examples/apps/static-hello`：manifest（`schemaVersion:1`、id `com.example.static-hello`、entry iframe `/`、无 service、`trust:"trusted"`）。
  - `examples/apps/service-demo`：manifest（id `com.example.service-demo`、entry iframe `/`、`service.command:["bin/server"]`、`upstream.kind:"unix"`）；`server/main.go`：Go 程序，读取 `OSDIR_APP_SOCKET`，监听 Unix socket，HTTP `/` 返回 HTML（显示 `X-Osdir-User`），`/api/hello` 返回 JSON `{"app":"service-demo","user":"<X-Osdir-User>"}`；打包前由 `Makefile` 或测试编译到 `bin/server`。
  - `docs/app-dev/guide.md`：按设计 6.7 写全四层契约：manifest 字段与示例、应用包目录、环境变量、运行契约（子路径、网关、身份头）、Host Bridge 消息（含版本 `v:1` 与示例代码）、两条开发路径（静态/服务）、`pack-app.sh` 用法、应用中心安装与调试方法、受信应用信任边界说明、常见错误（如未读 `X-Forwarded-Prefix`、未监听 socket）。
  - `docs/app-dev/manifest.schema.json`：JSON Schema（draft-07）覆盖全部字段与约束，`schemaVersion`、`id`、`name`、`version`、`description`、`icon`、`publisher`、`trust`、`entry`、`service`。
- [ ] **Step 1: 写失败测试**
  - `internal/apps/examples_test.go`：读取两个示例的 `manifest.json`，`ParseManifest` + `ValidateManifest` 均通过；读取 `docs/app-dev/manifest.schema.json` 断言是合法 JSON 且含 `"$schema"`、`"properties"` 内包含 `schemaVersion`/`id`/`name`/`version`/`entry`/`service`；用 `ExtractPackage` 逻辑校验静态示例包可被解压（用 `archive/tar` 临时构造或调用脚本）。
  - `tests/pack_app_test.sh`：调用 `scripts/pack-app.sh examples/apps/static-hello <tmp>/static.opkg` → 退出 0，`tar -tzf` 输出含 `manifest.json` 与 `ui/index.html`；`scripts/pack-app.sh <不存在目录> <tmp>/x.opkg` → 非 0。
- [ ] **Step 2: 运行测试确认失败**：`go test ./internal/apps -run TestExamples -v` FAIL；`bash tests/pack_app_test.sh` FAIL。
- [ ] **Step 3: 实现**（按 Interfaces 写文件；`service-demo/server/main.go` 使用 `net.Listen("unix", socket)` 并 `http.Serve`；Makefile 加 `examples` 目标将 server 编译到 `examples/apps/service-demo/bin/server`（git 忽略编译产物？不需要提交时清理，测试用临时构建））。
- [ ] **Step 4: 运行测试确认通过**：`go test ./internal/apps -run TestExamples -v` PASS；`bash tests/pack_app_test.sh` PASS；`bash -n scripts/pack-app.sh` 通过。
- [ ] **Step 5: 构建验证**：`make examples` 成功生成 `examples/apps/service-demo/bin/server`，`scripts/pack-app.sh examples/apps/service-demo <tmp>/service.opkg` 成功。不提交 git。

---

### Task 17: 集成验收、QEMU 测试脚本、资源实测与手工部署交付

**Files:**
- Create: `tests/integration/run.sh`、`tests/qemu/run.sh`、`tests/qemu/README.md`、`scripts/measure-resources.sh`、`docs/deploy.md`
- Modify: `deploy/osdir.service.example`、`deploy/config.toml.example`（如需要）、`Makefile`（`test-integration`、`measure`、`qemu-smoke` 目标可选）、`docs/开发文档/详细设计/osdir/README.md`、`docs/开发文档/测试记录/用例执行记录.md`、`测试日志.md`、`测试报告.md`

**Interfaces:**
- Consumes: 前面所有任务的可执行产物与示例应用。
- Produces:
  - `tests/integration/run.sh`：在 Ubuntu 22.04/24.04 上（需 root 可选；非 root 跳过挂载/systemd 部分并输出 SKIP）执行端到端冒烟：
    1. `make build` / 使用 `build/osdir`；创建临时 `data_dir` 与配置 `listen_addr=127.0.0.1:18080`；
    2. 启动 `osdir serve`，检查 `/api/v1/setup/status` → `needsSetup:true`；
    3. 读取 `<data_dir>/setup-token`，`POST /api/v1/setup` 建 admin，保存 Cookie 与 CSRF；
    4. 创建用户、文件根（指向临时目录）、上传/列表/下载（含 Range）/删除；校验文件；
    5. `GET /api/v1/device/info`、`/api/v1/device/storage`、`/api/v1/metrics/current` 返回 200 且字段非空（可容忍传感器空）；
    6. 用 `scripts/pack-app.sh` 打静态示例并安装，访问 `/apps/com.example.static-hello/` 返回 200；构建 service-demo、打包、安装并访问 `/apps/com.example.service-demo/` 返回含当前用户名的页面；启动/停止/重启/卸载（非 root 环境用 fake? 注意真实 systemd 需要 root/systemd 运行；非 root 跳过并以 SKIP 记录）；
    7. 若 root + systemctl 可用：验证 `osdir.service` 单元语法与 `osdir-app-*` 单元存在；loop 设备挂载/卸载（`losetup`/`mkfs.ext4`，需要 root）；
    8. 结束 kill 进程并清理临时目录；任何失败非 0 退出。
  - `tests/qemu/run.sh`：参数/环境：`--arch x86_64|aarch64 --image <ubuntu-cloud-image> [--distro 22.04|24.04]`；检查 `qemu-system-*`、`qemu-img`、`cloud-localds` 是否存在，缺失输出明确错误退出 2；生成 cloud-init seed（user-data 通过共享目录/cloud-init 执行 `tests/integration/run.sh` 或安装 osdir 并冒烟），用 `-nographic`/串口收集输出，成功标志字符串 `OSDIR_SMOKE_OK` 时退出 0，否则非 0 并打印串口日志；arm64 使用 `-machine virt -cpu max` 与 UEFI 固件路径（可用 `QEMU_EFI` 环境变量指定）。
  - `scripts/measure-resources.sh`：构建 `/usr/bin` 产物测量 `stat -c%s build/osdir`、启动服务后 `/proc/<pid>/status` 的 `VmRSS`，断言二进制 ≤ 40 MB、空闲 RSS ≤ 30 MB；输出结果表格；可用 `--json` 输出。任一超限退出 1。
  - `docs/deploy.md`：手工部署步骤：创建系统用户/目录（`/etc/osdir`、`/userdata/ff_os`、`/run/ff_os`）、复制二进制到 `/usr/bin/osdir`、复制示例配置到 `/etc/osdir/config.toml`、安装 `osdir.service` 到 `/etc/systemd/system/`、`systemctl daemon-reload && systemctl enable --now osdir`、初始化管理员（`/api/v1/setup` 或 `osdir init-admin`）、升级说明（替换二进制并重启；第一版无自动迁移）；卸载步骤。
- [ ] **Step 1: 写脚本失败/语法测试**
  - `bash -n tests/integration/run.sh tests/qemu/run.sh scripts/measure-resources.sh scripts/pack-app.sh` 通过。
  - `scripts/measure-resources.sh --check-binary`（或直接运行时）对 `build/osdir` 输出大小；先在未实现前运行预期失败/缺失（记录失败）。
- [ ] **Step 2: 运行脚本相关检查确认失败**：`bash -n` 或目标脚本缺席导致失败。
- [ ] **Step 3: 实现**（按 Interfaces 写；脚本用 `set -euo pipefail`、临时目录 `mktemp -d` 与 `trap` 清理；`curl` 失败时输出响应体）。
- [ ] **Step 4: 本机执行集成冒烟（非 root 至少跑 API/示例/静态网关部分）**：`bash tests/integration/run.sh`；记录结果到 `docs/开发文档/测试记录/`；`bash scripts/measure-resources.sh` 验证资源预算。
- [ ] **Step 5: 测试文档与收尾**：
  - 按实际结果更新 `docs/开发文档/测试记录/测试日志.md`、`用例执行记录.md`、`测试报告.md`（含 `TASK-001` 与日期 2026-12-21 之后的记录；`测试报告.md` 的「阶段报告」章节提到 TASK-001）；
  - 更新 `docs/开发文档/需求分析/index.md`、`任务列表/index.md`、`详细设计/osdir/README.md` 状态与修改日志；
  - 运行 `python3 tools/doc_kit/doc_lint.py`（0 error）与 `python3 tools/doc_kit/doc_flow.py check`（在完成证据与「已执行」后通过）；
  - 不自动提交 git；`doc_flow.py close` 仅在测试证据齐全且用户同意收尾时执行。
- [ ] **Step 6: 验证全部验收命令**：`make test`、`make web-test`、`make build-linux-amd64`、`make build-linux-arm64` 全部成功；`QEMU` 脚本在具备 QEMU 与镜像的环境执行并通过（本机缺 QEMU 时记录未跑原因与安装说明）。

---

## 自检记录（计划编写时）

- 规格覆盖：设计 1–15 节逐节映射到 Task 1–17（架构/存储 Task 1-2；认证/账户 Task 3-4；前端壳 Task 5-6；设备 Task 7-8；文件 Task 9-10；监控 Task 11-12；应用/网关 Task 13-14；应用中心 Task 15；应用开发接口 Task 16；部署/测试/资源 Task 17）。
- 类型/名称一致性：`config.Config`、`auth`、`httpapi.Server`、`files.Service`、`metrics`、`apps.Manager`、`apps.Target`、`gateway.Handler`、`web/src/api/client.ts`、`wm/windowStore.ts`、`wm/protocol.ts` 在各任务间一致。
- 已注明不自动 git 提交，与项目 AGENTS 规则一致。
