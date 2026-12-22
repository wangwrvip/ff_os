# osdir 独立应用模板

这是一个可在 osdir 仓库之外独立开发、构建、测试、打包的 Go 服务应用工程模板。
它只依赖 osdir 公开应用契约（`manifest.json`、`.opkg`、环境变量、统一网关与 Host Bridge），
不引用 osdir 内部 Go 包。

## 复制使用

```bash
cp -r app-template ~/my-osdir-app
cd ~/my-osdir-app
```

然后把 `manifest.json` 中的 `id`/`name`、`go.mod` 模块名与 `Makefile` 的 `APP_ID` 改成自己的值。
也可以直接使用 CLI 生成工程：

```bash
osdir-app init myapp --id com.example.myapp --name "My App" --kind service
```

## 目录结构

```text
.
├─ go.mod                  # 独立 Go module（仅标准库）
├─ manifest.json           # 应用清单 schemaVersion 1
├─ icon.svg                # 桌面图标
├─ ui/                     # 前端页面，使用相对路径加载资源
├─ server/                 # Go 服务入口（监听 Unix socket 或 127.0.0.1 端口）
├─ Makefile                # build / test / pack / clean
└─ scripts/pack-app.sh     # 独立打包脚本，不依赖 osdir 仓库
```

## 构建与测试

```bash
make test     # go test ./...
make build    # 生成 bin/server
```

`bin/server` 初始是占位脚本，执行 `make build` 后会被真实二进制覆盖；
`pack` 会拒绝打包仍是占位脚本的工程。

## 本地调试（osdir-app dev）

```bash
osdir-app dev . --listen 127.0.0.1:18090
# 浏览器访问 http://127.0.0.1:18090/apps/com.example.app/
```

`dev` 会：

1. 校验应用目录；
2. 启动 `bin/server`，注入 `OSDIR_APP_ID`、`OSDIR_APP_DATA_DIR`（默认 `.osdir-dev/data`）、
   `OSDIR_APP_CONFIG_DIR`（默认 `.osdir-dev/config`）、`OSDIR_APP_SOCKET`（默认 `.osdir-dev/run/app.sock`），
   或 TCP 模式下注入 `OSDIR_APP_PORT`；
3. 把 `/apps/<id>/*` 代理到上游（剥离前缀、保留 query），清洗客户端 `Cookie`/`X-Osdir-*`/`X-Forwarded-*`/`Forwarded`，
   注入模拟身份头 `X-Osdir-User-Id`、`X-Osdir-User`、`X-Osdir-Role`、`X-Osdir-App-Id` 与 `X-Forwarded-Prefix`；
4. 支持 HTTP 与 WebSocket；上游不可用返回 502 JSON 错误信封；Ctrl-C 退出并清理子进程与运行目录。

`osdir-app dev` 不做登录/CSRF 校验，仅限本机开发调试，不能用于生产。

## 打包与安装

```bash
make pack
# 等价于：osdir-app pack . dist/com.example.app.opkg
osdir-app validate .
```

把生成的 `.opkg` 上传到 osdir 应用中心安装，安装后访问 `/apps/<id>/`。
打包自动排除 `.git/`、`node_modules/`、`dist/`、`.osdir-dev/`、`*.opkg`。

静态应用（无 `server` 与 `service`）可直接用 `ui/` 目录实现页面：

```bash
osdir-app init mystatic --id com.example.static --name "Static App" --kind static
```

## 对接约定

- 服务应用只监听 `OSDIR_APP_SOCKET`（Unix socket）或 `127.0.0.1:$OSDIR_APP_PORT`，不要绑定公网地址。
- 工作目录是应用安装目录；读取前端文件请使用相对路径（如 `./ui/index.html`）。
- 页面与接口位于 `/apps/<id>/` 子路径下，前端资源与 API 请求必须使用相对路径。
- Host Bridge 消息（postMessage，`v: 1`）：
  - `osdir:context`（应用 → 桌面，请求上下文）；
  - `osdir:window.setTitle`、`osdir:notify`、`osdir:resize`、`osdir:open`（应用 → 桌面）。
- 应用数据写入 `OSDIR_APP_DATA_DIR`，配置写入 `OSDIR_APP_CONFIG_DIR`，不要写入程序目录。

## 常见错误

| 现象 | 处理 |
| --- | --- |
| `validate` 报 `ui/index.html` 缺失 | 静态应用必须有 `ui/index.html` |
| `validate` 报 `service.command[0]` 不可执行 | 先执行 `make build`，并保持 `bin/server` 可执行权限 |
| `pack` 报未构建占位脚本 | 先执行 `make build` |
| 页面样式/脚本/接口 404 | 使用相对路径（`./app.js`、`api/hello`），不要以 `/` 开头 |
| 上游 502 | 检查 `bin/server` 是否构建成功、日志是否有监听失败 |
