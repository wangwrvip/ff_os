# app-auth 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | app-auth |
| 关联设计 | 详细设计/app-auth/README.md |
| 更新日期 | 2026-12-31 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-APPKEY-001 | REQ-004 | 已构建 ffos-app | 1. 执行 `ffos-app keygen --private p.key --public p.pub` 2. 检查文件与输出 3. 再次执行同名文件 | 私钥 0600 PKCS#8 PEM、公钥 Base64 32 字节、输出 `app_public_key` 行且无泄露私钥；重复写入被拒绝 | `cmd/ffos-app` `TestCLIKeygenSignValidatePack` + `internal/apps` `TestAppKeyGenerateSignVerify` + `internal/config` `TestAppPublicKeyValidation` |
| TC-APPKEY-002 | REQ-004 | 已生成平台密钥，存在应用 manifest 或已知 id/name | 1. `ffos-app sign --key ... --manifest manifest.json --out app-key.json` 2. `ffos-app sign --key ... --id <id> --name <name> [--permissions root,docker]` 3. 用服务端公钥验签 | 生成 `schemaVersion: 2` 的 `app-key.json`，`appId/appName/permissions` 与 manifest/给定值一致，签名通过；两种模式同一 id/name/permissions 结果一致；权限顺序无关 | `cmd/ffos-app` `TestCLIKeygenSignValidatePack`/`TestCLISignByIDNameAndList`/`TestCLISignWithPermissions` + `internal/apps` `TestVerifyAppKey`/`TestSignAppKeyByIDName` |
| TC-APPKEY-003 | REQ-004 | 配置合法 `app_public_key` | 1. 上传带有效 key 的静态应用 2. 上传带有效 key 的服务应用 | 均安装成功；安装目录含 `app-key.json`；服务应用生成 `ffos-app-*` unit/用户 | `internal/apps.TestInstallWithAppKey` + `internal/httpapi.TestInstallRequiresAppKey` |
| TC-APPKEY-004 | REQ-004 | 配置合法 `app_public_key` | 1. 上传缺失 key / 损坏 key / 错误 alg / 未知字段 / 签名错误 / appId、appName 或 permissions 不匹配的包 2. 用无权限 key 上传声明 `permissions: ["root"]` 的 manifest 3. 篡改 key 的 permissions 保留原签名 4. 用历史 v1 key 安装带权限应用 | 均返回 403 `APP_KEY_INVALID`；无安装目录、unit、用户、run 目录、DB 记录；v1 key 对无权限应用仍可安装 | `internal/apps.TestVerifyAppKey`、`TestInstallRejectsInvalidAppKey`、`TestLegacyV1AppKeyCompatibility`；`internal/httpapi.TestInstallRequiresAppKey`、`TestInstallRejectsPermissionEscalation` |
| TC-APPKEY-005 | REQ-004 | ffos 未配置 `app_public_key` | 1. 上传带任意 key 的合法包 | 返回 403 `APP_KEY_UNCONFIGURED`，无安装副作用 | `internal/apps.TestInstallWithoutAppPublicKey`、`internal/httpapi.TestInstallWithoutPublicKey` |
| TC-APPKEY-006 | REQ-004 | 配置合法公钥与已签发 key | 1. 卸载应用 2. 修改 manifest.version 但保持 id/name 不变并用同一 key 重新打包安装 | 安装成功（不同 version 共用 key）；原 key 无需重签 | `internal/apps.TestSameKeyAcrossVersions` |
| TC-APPKEY-007 | REQ-004 | 升级/启用授权前已有已安装应用记录 | 1. 不重新安装已有应用，直接查询列表/运行服务 2. 安装新应用需 key | 已有应用继续可见/运行；新安装无 key 被拒 | `internal/apps.TestExistingAppNotRetroactive` + HTTP 测试 |
| TC-APPKEY-008 | REQ-004 | 配置为空/非法 `app_public_key`、`ffos-app validate`/`pack` | 1. 启动配置空/非法公钥 2. 对含/不含/错误 key（含 permissions 与 manifest 不一致）的应用目录运行 validate 与 pack | 空值加载成功、非法值加载失败；validate 校验存在 key 的格式及 `appId/appName/permissions` 绑定，缺失不阻断；pack 缺失 key 可打包、存在 key 时原样包含 | `internal/config.TestAppPublicKeyValidation` + `internal/appdev.TestValidateDirAppKey` + `cmd/ffos-app.TestCLIKeygenSignValidatePack` |
| TC-APPKEY-009 | REQ-004 | `app-template` 与 `apps/ssh-terminal` 源码 | 1. 用临时平台密钥签发各自 manifest 得到 `app-key.json` 2. 验证 `ffos-app validate`/`make pack` 包含 key 3. 仓库搜索私钥 | 两工程可按流程签发并打包，包内包含 `app-key.json`；仓库无私钥/固定生产 key | `tests/pack_app_test.sh` + `apps/ssh-terminal` 测试/构建 |
| TC-APPKEY-010 | REQ-004 | 构建 `build/ffos` 与 `build/ffos-app` | 1. `bash tests/integration/run.sh` 2. 查看日志/审计 3. 运行全量回归与 `doc_lint` | 集成输出 `FFOS_SMOKE_OK`，覆盖签发成功安装、无 key/未配置公钥 403；`make test`、`make web-test`、`vet`、`gofmt`、`doc_lint` 通过 | `tests/integration/run.sh` + 验证证据日志 |
| TC-APPKEY-011 | REQ-004（AC-8） | 已生成平台密钥，不需要应用目录 | 1. `ffos-app sign --key p.key --id com.example.direct --name "直签应用"` 2. 检查当前目录 `app-key.json` 与私钥目录 `app-key-list.json` 3. 同 id/name 重签、再签第二个应用 4. 缺少 name、与 `--manifest` 混用、非法 id、损坏列表 | 默认生成 `app-key.json` 与 `app-key-list.json`（含 appId/appName/alg/keyFile/authorizedAt/signature，无私钥）；同 id/name 原地更新，新应用追加；参数错误退出 2、业务/列表错误退出 1 且不写输出；`--out`/`--list` 可覆盖 | `cmd/ffos-app` `TestCLISignByIDNameAndList`/`TestCLISignDefaultPaths` + `tests/pack_app_test.sh` + `tests/integration/run.sh` |
| TC-APPKEY-012 | REQ-004（AC-8） | 已生成平台密钥，目标输出目录不存在 | 1. `ffos-app sign --key p.key --id com.example.dir --name "目录应用" --out <不存在目录>/nested` 2. 检查 `<out>/<appId>/app-key.json` 与授权列表 3. 验证 key 与列表 `keyFile` 4. 验证 `--out` 以 `.json` 结尾仍按具体文件输出 | 自动递归创建输出目录并生成 `<out>/<appId>/app-key.json`；授权列表记录绝对 `keyFile`；`.json` 兼容路径行为保持；`--list` 父目录不存在时同样自动创建 | `cmd/ffos-app` `TestCLISignOutDirectoryAutoCreate` + `tests/integration/run.sh` |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果；Go 测试的「包.测试名」简写指「包路径 + 测试名」（如 `internal/apps.TestVerifyAppKey` 表示 `internal/apps` 包的 `TestVerifyAppKey`），前端测试写测试文件名（如 `registry.test.ts`）。
