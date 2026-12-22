# ssh-app 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | ssh-app |
| 关联设计 | 详细设计/ssh-app/README.md |
| 更新日期 | 2026-12-22 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-SSH-001 | REQ-002 | 已构建应用包 | 1. 运行 `scripts/pack-app.sh apps/ssh-terminal <out>.opkg` 2. 校验 manifest 与包内容 | 退出码 0；包含 `manifest.json`、`icon.svg`、`ui/index.html`、`ui/app.js`、`ui/vendor/*`、`bin/ssh-terminal`；manifest 通过 `ParseManifest`/`ValidateManifest` | 单元测试（待实现） |
| TC-SSH-002 | REQ-002 | 应用服务已启动 | 1. 经 `/apps/com.example.ssh-terminal/` 请求首页与静态资源 2. 断开外网 | 返回 200 且资源可加载；无外网/CDN 依赖；资源在子路径下正常解析 | 集成测试 + 手工（待实现） |
| TC-SSH-003 | REQ-002 | 测试 SSH 服务器（密码认证）运行 | 1. 发送 `connect`（local，密码认证）2. 输入命令 3. resize 4. 断开 | 收到 `ready`；终端输入输出正确；resize 生效；断开后会话与 goroutine 清理 | 集成测试（待实现） |
| TC-SSH-004 | REQ-002 | 测试 SSH 服务器（公钥认证）运行 | 1. 使用私钥（含/不含 passphrase）发送 `connect` 2. 校验认证结果 | 正确私钥认证成功；错误私钥/口令返回 `SSH_AUTH_FAILED`，不泄露密钥内容 | 单元/集成测试（待实现） |
| TC-SSH-005 | REQ-002 | 测试 SSH 服务器运行 | 1. 首次连接未知主机 2. 用户确认指纹 3. 再次连接 4. 修改服务器主机密钥后连接 | 首次收到 `hostkey-challenge`；确认后写入 `known_hosts`；二次连接无需挑战；密钥变化返回 `SSH_HOST_KEY_CHANGED` 并拒绝 | 单元/集成测试（待实现） |
| TC-SSH-006 | REQ-002 | 应用已安装并授权 | 1. 未登录访问 `/apps/com.example.ssh-terminal/ws` 2. 未授权普通用户访问 3. 授权用户访问 4. 客户端伪造 `X-Osdir-User` 头 | 401 / 403 / 正常升级；伪造头被网关清洗，应用只收到网关注入身份 | 现有 gateway 测试 + 应用握手测试（待实现） |
| TC-SSH-007 | REQ-002 | 应用服务已启动 | 1. 发送非法主机/端口/用户名/超大消息 2. 同时建立超过上限会话 | 返回对应 `SSH_*` 错误码；超过上限返回 `SSH_SESSION_LIMIT`；服务不崩溃、不泄漏资源 | 单元测试（待实现） |
| TC-SSH-008 | REQ-002 | 测试 SSH 服务器运行 | 1. 建立连接后静置超过空闲超时 2. 检查日志与数据目录 | 会话被关闭；日志与 `OSDIR_APP_DATA_DIR` 不包含密码/私钥/口令；`known_hosts` 权限 0600 | 单元测试 + 静态检查（待实现） |
| TC-SSH-009 | REQ-002 | 桌面窗口打开应用 | 1. 观察 `osdir:context` 2. 连接后观察窗口标题与通知 | 页面独立渲染；收到上下文；标题显示目标 `SSH: user@host`；连接/断开通知出现 | 前端/协议测试 + 手工（待实现） |
| TC-SSH-010 | REQ-002 | root + systemd（QEMU 或 Ubuntu） | 1. 应用中心安装 `.opkg` 2. 启动/访问/重启/卸载 3. 检查 unit 与专用用户清理 | 应用启动并监听 Unix socket；网关访问正常；卸载移除 unit/安装目录/用户并保留数据（除非 deleteData） | 集成/QEMU（待实现） |
| TC-SSH-011 | REQ-002 | 应用服务已启动 | 1. 连接远程主机（`mode: remote`，主机/端口/用户名不同）2. 验证与 local 模式行为一致 | 远程连接成功；本机与远程目标均按同一协议处理 | 集成测试 + 手工（待实现） |
| TC-SSH-012 | REQ-002 | 测试 SSH 服务器运行 | 1. 建立多个并发连接 2. 检查内存与 goroutine 数 3. 断开后复查 | 并发连接互不干扰；断开后 goroutine/连接数回到基线；无明显泄漏 | 单元/集成测试（待实现） |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果。
