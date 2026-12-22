# TASK-002 计划：实现 SSH 终端应用（应用包）

- 关联需求：`需求分析/REQ-002-ssh-terminal-app.md`
- 关联设计：`详细设计/ssh-app/README.md`
- 关联用例：`详细设计/测试设计/用例/ssh-app.md`
- 档位：full
- 状态：待开始
- 关联配套：TASK-003（独立应用工程模板与 osdir-app CLI；SSH 应用作为第一个独立工程示例）

## 目标

按 osdir 应用开发接口交付 SSH 终端应用包 `com.example.ssh-terminal`：在桌面 iframe 窗口中通过 xterm.js 连接本机或远程 SSH 服务，后端 Go 服务经 `OSDIR_APP_SOCKET` 接收 WebSocket 并桥接 SSH 会话；支持密码与私钥认证、主机密钥校验、会话限制、Host Bridge 集成，不修改 osdir 核心。

## 范围

包含：REQ-002 全部范围（应用包、后端服务、前端终端、打包构建、测试与使用说明）。

不包含：SFTP/端口转发/跳板机/SSH config/Agent、凭据持久化、终端录制、osdir 核心修改、不可信第三方应用隔离。

## 用户已确认决策

- 连接目标：**本机设备与任意远程设备都支持**（默认本机 `127.0.0.1:22`，可输入远程主机/端口/用户名）。
- 交付形态：**osdir 应用包**（独立 `.opkg`，通过应用中心安装，不改 osdir 核心）。
- 认证方式：**密码 + 私钥**（私钥支持可选 passphrase；凭据不落盘/不写日志）。
- 档位：**full**（需求、设计、用例、计划、审核与测试记录完整追溯）。
- 工程形态：**独立 Go 工程**放在 `apps/ssh-terminal/`，自带 `go.mod`/`Makefile`/`scripts/pack-app.sh`，不 import osdir 内部包；按 TASK-003 模板/CLI 约定开发与打包。

## 里程碑

1. **M1 独立工程骨架与清单**：新增 `apps/ssh-terminal/`（独立 `go.mod`、`Makefile`、`scripts/pack-app.sh`、`manifest.json`、`icon.svg`、`ui/`、`server/`）；实现静态页面托管与子路径兼容；工程内 `make build`/`make pack`。
2. **M2 后端 SSH 桥接**：在 `apps/ssh-terminal/server` 独立模块中监听 `OSDIR_APP_SOCKET`/`OSDIR_APP_PORT`；WebSocket `/ws`；读取网关身份头；目标/认证参数校验；`golang.org/x/crypto/ssh` 连接、密码/私钥解析、PTY、shell、输入输出与 resize 桥接、断开清理。
3. **M3 主机密钥与会话安全**：`known_hosts` 持久化（0600）、首次 TOFU 挑战确认、密钥变化拒绝、会话并发上限、空闲超时、消息大小限制、凭据脱敏日志。
4. **M4 终端前端**：离线 vendored xterm.js 页面、连接表单（本机/远程、密码/私钥/口令）、主机密钥确认、终端交互、错误提示、Host Bridge（context/setTitle/notify）。
5. **M5 测试与集成**：Go 单元测试与内存测试 SSH 服务器集成测试；扩展集成/QEMU 脚本验证 root+systemd 安装与网关 WebSocket；资源记录。
6. **M6 文档与交付**：应用使用说明/开发说明（补充到 `docs/app-dev/` 或 `apps/ssh-terminal/README.md`）、更新测试记录/报告、执行设计审核并收尾。

## 实施顺序建议（待开工后细化）

1. 先写 manifest/协议/参数校验/主机密钥单元测试（RED），再实现 M1/M2/M3。
2. 后端可独立用 `httptest` + 内存 SSH 服务器测试，不依赖 root/systemd；随后接入前端页面。
3. 前端完成后再跑工程自带打包脚本/`osdir-app pack`、集成测试；root+systemd/QEMU 环境验证安装/启动/卸载。

## 验收

按 `需求分析/REQ-002-ssh-terminal-app.md` 的 AC-1～AC-8 与用例 `TC-SSH-001`～`TC-SSH-012` 执行；测试记录写入 `测试记录/`；完成后更新需求/任务状态并运行 `doc-kit flow close` 收尾（需用户同意）。

## 待确认/开工

当前仅完成需求与设计登记；确认开工后再运行 `doc-kit flow start --task 2` 并进入实现。
