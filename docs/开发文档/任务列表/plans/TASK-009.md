# TASK-009 计划：app-key 签名原文纳入应用权限

- 关联需求：`需求分析/REQ-004-app-key.md`（增量 AC）
- 关联设计：`详细设计/app-auth/README.md`
- 关联用例：`详细设计/测试设计/用例/app-auth.md`
- 档位：tweak
- 状态：已完成

## 目标

把 `manifest.permissions` 纳入 `app-key.json` 的签名绑定：平台方签发时把授权的权限列表写入 key 并纳入签名原文，安装与 `validate` 校验 key 权限与 manifest 权限一致，防止持有无权限 key 的应用通过篡改 manifest 自行声明 `root`/`docker`。

## 范围

- `internal/apps/appkey.go`：`AppKey` 新增 `permissions` 字段；`schemaVersion: 2` 签名原文 `ffos-app-key:v2\n` + 规范化 JSON `{appId,appName,permissions}`（权限按字典序排序，顺序无关）；`ValidateAppKeyFields`/`VerifyAppKey`/`CheckAppKeyPermissions` 校验权限白名单、无重复与 manifest 一致；历史 `schemaVersion: 1` key 仅对无权限 manifest 兼容有效；`SignAppKeyByIDName` 增加 `permissions` 参数，`SignAppKey` 从 manifest 读取。
- `cmd/ffos-app`：`sign` 直签新增 `--permissions`（逗号分隔）；`--manifest` 模式读取 manifest.permissions（与 `--permissions` 互斥）；授权列表记录 `permissions`。
- `internal/appdev/validate.go`：已有 `app-key.json` 时校验 `permissions` 与 manifest 一致。
- 文档与测试：`docs/app-dev/{guide,independent-project}`、`docs/deploy.md`、`app-template/README.md`、`apps/ssh-terminal/README.md`、app-auth/app-sdk/ffos 详细设计、REQ-004、app-auth 用例、测试记录。
- 不包含：包内容防篡改签名、在线吊销、systemd 权限收敛（另议）。

## 验收

- 无权限 key + 声明 `["root"]` 的 manifest 安装返回 403 `APP_KEY_INVALID` 且无副作用。
- 带权限 key 的 `permissions` 被篡改（加权限/重复/未知）验签失败。
- `root, docker` 与 `docker, root` 顺序不同但集合相同可验签通过。
- 历史 v1 key 对无权限 manifest 安装成功、对带权限 manifest 拒绝。
- `ffos-app sign --permissions root,docker` 与 `--manifest` 模式均签发 `schemaVersion: 2` key 并记录授权列表；`validate` 校验权限一致。
- `go test ./internal/apps/... ./internal/httpapi/... ./internal/appdev/... ./cmd/ffos-app/...`、`tests/pack_app_test.sh`、`gofmt`、`go vet`、`doc_lint` 全部通过；证据 `测试记录/证据/task-009-verify.log`。
