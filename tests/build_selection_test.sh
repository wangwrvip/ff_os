#!/usr/bin/env bash
# ffos 内部应用裁剪构建的端到端验证脚本。
# 验证四件事：Makefile 的 APPS/OUTPUT 参数如何展开、真实的裁剪构建产物、裁剪二进制的路由与启动副作用、
# 非法选择与前后端不一致的二进制拒绝启动。任何失败以非 0 退出；全部通过时最后一行输出 FFOS_BUILD_SELECTION_OK。
#
# 注意：脚本会用裁剪选择多次重建 web/dist（入库文件），结束时把它恢复为全量。
#       中途失败时保留现场以便排查，可手动执行 make web-build APPS=all 恢复。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 忽略开发者本地的 .config（make menuconfig 保存的裁剪选择）：本脚本始终按默认全量构建。
export KCONFIG_CONFIG="$ROOT/build/ignore-local-config"
ADDR="${FFOS_SEL_TEST_ADDR:-127.0.0.1:18090}"
BASE="http://$ADDR"
TMP="$(mktemp -d)"
COOKIE=""
CSRF=""
HTTP_CODE=""
PID=""
# 测试用管理员密码（仅存在于临时实例中）。
ADMIN_PW="Sel-test-passw0rd"
# 全部内部应用，按清单顺序。
# 全部内部应用，逗号分隔，按清单顺序（新增应用时不需要改这里）。
ALL_APPS="$(python3 -c 'import json,sys; print(",".join(a["id"] for a in json.load(open(sys.argv[1], encoding="utf-8"))))' "$ROOT/internal/internalapps/apps.json")"
# 错误信息里合法 ID 的列表：逗号加空格分隔。
ALL_APPS_TEXT="$(printf '%s' "$ALL_APPS" | sed 's/,/, /g')"

log() { printf '[build-selection] %s\n' "$*"; }
fail() { printf '[build-selection] FAIL: %s\n' "$*" >&2; exit 1; }

cleanup() {
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

# json_path 从 stdin 读取 JSON，按点分路径取值并打印（不存在打印空串）。
json_path() {
  python3 -c '
import json, sys
d = json.load(sys.stdin)
for key in sys.argv[1].split("."):
    if isinstance(d, list):
        d = d[int(key)]
    else:
        d = d.get(key)
    if d is None:
        break
print("" if d is None else d)
' "$1"
}

# req <METHOD> <PATH> <JSON_BODY|"">；结果写入 $TMP/body，状态码写入 HTTP_CODE。
req() {
  local method="$1" path="$2" body="${3-}"
  local args=(-sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X "$method" "$BASE$path")
  if [ -n "$body" ]; then
    args+=(-H 'Content-Type: application/json' --data "$body")
  fi
  if [ "$method" != "GET" ] && [ -n "$CSRF" ]; then
    args+=(-H "X-CSRF-Token: $CSRF" -H "Origin: $BASE")
  fi
  HTTP_CODE="$(curl "${args[@]}")"
}

expect() {
  local want="$1" what="$2"
  if [ "$HTTP_CODE" != "$want" ]; then
    fail "$what: HTTP $HTTP_CODE (want $want) body=$(cat "$TMP/body" 2>/dev/null || true)"
  fi
}

# dist_apps 打印当前 web/dist 选择标记中的应用（逗号分隔）。
dist_apps() {
  python3 -c 'import json,sys; print(",".join(json.load(open(sys.argv[1]))["apps"]))' "$ROOT/web/dist/ffos-internal-apps.json"
}

# asset_has 判断前端产物（JS 与 CSS）中是否出现指定内容。
asset_has() { grep -q -E -- "$1" "$ROOT"/web/dist/assets/*; }
asset_lacks() { ! asset_has "$1"; }

# write_config <配置文件> <data_root> 写一份只含监听地址与数据根目录的配置。
write_config() {
  mkdir -p "$2"
  chmod 0755 "$TMP" "$2"
  printf 'listen_addr = "%s"\ndata_root = "%s"\nlog_level = "info"\n' "$ADDR" "$2" > "$1"
}

# start_ffos <二进制> <配置文件> <名字> 启动一个 ffos 实例并等待就绪。
start_ffos() {
  local bin="$1" config="$2" name="$3"
  COOKIE="$TMP/cookies-$name.txt"
  CSRF=""
  rm -f "$COOKIE"
  "$bin" serve --config "$config" > "$TMP/server-$name.log" 2>&1 &
  PID=$!
  local ready=0 code
  for _ in $(seq 1 100); do
    code="$(curl -sS -o /dev/null -w '%{http_code}' "$BASE/api/v1/setup/status" 2>/dev/null || true)"
    if [ "$code" = "200" ]; then ready=1; break; fi
    if ! kill -0 "$PID" 2>/dev/null; then
      cat "$TMP/server-$name.log" >&2 || true
      fail "ffos 进程提前退出"
    fi
    sleep 0.1
  done
  [ "$ready" -eq 1 ] || { cat "$TMP/server-$name.log" >&2 || true; fail "ffos 未在预期时间内就绪"; }
}

stop_ffos() {
  kill "$PID" 2>/dev/null || true
  wait "$PID" 2>/dev/null || true
  PID=""
}

# init_admin <data_root> 用初始化码创建管理员，并记录会话 Cookie 与 CSRF token。
init_admin() {
  local token body
  token="$(cat "$1/data/setup-token")"
  body="$(python3 -c 'import json,sys; print(json.dumps({"token":sys.argv[1],"username":"admin","password":sys.argv[2]}))' "$token" "$ADMIN_PW")"
  req POST /api/v1/setup "$body"
  expect 200 "setup admin"
  CSRF="$(json_path csrfToken < "$TMP/body")"
  [ -n "$CSRF" ] || fail "setup 响应缺少 csrfToken"
}

# 1) 构建参数如何展开（make -n，不实际构建）。
log "1) 构建参数展开"
EXPAND="$(make -C "$ROOT" -n build APPS="files, settings" OUTPUT="$TMP/expand-a")"
echo "$EXPAND" | grep -q -F 'FFOS_APPS="files,settings"' || fail "APPS 含空格时，前端应收到去掉空格的选择串"
echo "$EXPAND" | grep -q -F -- '-X ffos/internal/internalapps.compileSelection=files,settings' || fail "APPS 含空格时，后端应收到与前端相同的选择串"
make -C "$ROOT" -n build APPS=all OUTPUT="$TMP/expand-all" | grep -q -F -- 'compileSelection=all' || fail "APPS=all 应注入 all"
if make -C "$ROOT" -n build OUTPUT="$TMP/expand-default" | grep -q -F 'compileSelection'; then
  fail "不传 APPS 时不应注入选择（等同全量）"
fi
if make -C "$ROOT" -n ffos-app | grep -q -F 'compileSelection'; then
  fail "ffos-app CLI 不应带应用选择"
fi
make -C "$ROOT" -n build-linux-arm64 APPS=settings | grep -q -F -- 'compileSelection=settings' || fail "交叉编译应支持 APPS"
# APPS 与 OUTPUT 不继承 shell 环境：残留的 export APPS=… 会让之后的每次构建静默裁剪并改写入库的 web/dist，
# 而且前后端一致，启动自检也发现不了。只有命令行显式传入才生效。
ENV_EXPAND="$(APPS=files OUTPUT="$TMP/expand-env" make -C "$ROOT" -n build)"
echo "$ENV_EXPAND" | grep -q -F 'FFOS_APPS=""' || fail "环境变量 APPS 不应被继承"
if echo "$ENV_EXPAND" | grep -q -F 'compileSelection'; then
  fail "环境变量 APPS 不应被继承，实际注入了编译期选择"
fi
echo "$ENV_EXPAND" | grep -q -F -- '-o build/ffos ' || fail "环境变量 OUTPUT 不应被继承"
log "构建参数展开 OK"

# 2) 非法选择：构建失败、不产生二进制，也不破坏 web/dist。
log "2) 非法选择 APPS=bogus"
DIST_HASH_BEFORE="$(sha256sum "$ROOT/web/dist/index.html" | cut -d' ' -f1)"
if make -C "$ROOT" build APPS=bogus OUTPUT="$TMP/should-not-exist" > "$TMP/bogus-build.log" 2>&1; then
  fail "APPS=bogus 的构建应当失败"
fi
grep -q 'unknown app "bogus"' "$TMP/bogus-build.log" || fail "构建日志应点名未知应用：$(tail -5 "$TMP/bogus-build.log")"
grep -q -F "valid: $ALL_APPS_TEXT" "$TMP/bogus-build.log" || fail "构建日志应列出全部合法 ID"
[ ! -e "$TMP/should-not-exist" ] || fail "构建失败时不应产生二进制"
[ "$(sha256sum "$ROOT/web/dist/index.html" | cut -d' ' -f1)" = "$DIST_HASH_BEFORE" ] || fail "非法选择不应清空或改写 web/dist"
log "非法选择被拒绝 OK"

# 3) 真实的裁剪构建 A：只带文件管理与系统设置。
log "3) 裁剪构建 APPS=files,settings"
if ! make -C "$ROOT" build APPS="files, settings" OUTPUT=build/ffos-files-settings > "$TMP/build-a.log" 2>&1; then
  tail -20 "$TMP/build-a.log" >&2 || true
  fail "裁剪构建失败"
fi
BIN_A="$ROOT/build/ffos-files-settings"
[ -x "$BIN_A" ] || fail "缺少裁剪产物 $BIN_A"
[ "$(dist_apps)" = "files,settings" ] || fail "前端选择标记应为 files,settings，实际 $(dist_apps)"
asset_has 'files-view' && asset_has 'settings-view' || fail "裁剪产物缺少选中应用的视图"
asset_lacks 'device-view' && asset_lacks 'metrics-view' && asset_lacks 'apps-view' || fail "裁剪产物不应包含未选应用的视图"
asset_lacks '设备管理' && asset_lacks '应用中心' || fail "裁剪产物不应包含未选应用的标题"
asset_lacks 'resource-monitor-view' || fail "裁剪产物不应包含资源监视器"
log "裁剪构建产物 OK"

# 4) 启动裁剪产物 A：核心与选中应用的路由可用，其余应用的路由不存在。
log "4) 裁剪产物 A 的路由"
ROOT_A="$TMP/root-a"
write_config "$TMP/config-a.toml" "$ROOT_A"
start_ffos "$BIN_A" "$TMP/config-a.toml" a
init_admin "$ROOT_A"

req GET /api/v1/setup/status ""
expect 200 "core setup status"
req GET /api/v1/auth/me ""
expect 200 "core auth me"
ADMIN_ID="$(json_path user.id < "$TMP/body")"
[ -n "$ADMIN_ID" ] || fail "auth/me 缺少用户 id"
req POST "/api/v1/users/$ADMIN_ID/password" \
  "{\"currentPassword\":\"$ADMIN_PW\",\"newPassword\":\"$ADMIN_PW\"}"
expect 204 "core self password change"

req GET /api/v1/files/roots ""
expect 200 "files roots"
req GET /api/v1/settings ""
expect 200 "settings"
req GET /api/v1/users ""
expect 200 "users"
[ -d "$ROOT_A/files" ] || fail "files 启用时固定根目录应被创建"

for path in /api/v1/device/info /api/v1/device/storage /api/v1/metrics/current \
  /api/v1/metrics/history /api/v1/apps /api/v1/ws /api/v1/resmon/summary /apps/com.example.static-hello/; do
  req GET "$path" ""
  expect 404 "被裁应用的路由 $path"
done
req POST /api/v1/apps/install ""
expect 404 "被裁应用的写接口 apps/install"
req PATCH /api/v1/device/network/eth0 '{}'
expect 404 "被裁应用的写接口 device network"
HTTP_CODE="$(curl -sS -o "$TMP/anon" -w '%{http_code}' "$BASE/api/v1/apps")"
[ "$HTTP_CODE" = "404" ] || fail "未登录请求被裁应用的接口应为 404，实际 $HTTP_CODE"
stop_ffos
log "裁剪产物 A 的路由 OK"

# 5) 真实的裁剪构建 B：只带系统设置，验证 files 未启用时没有启动副作用。
log "5) 裁剪构建 APPS=settings"
if ! make -C "$ROOT" build APPS=settings OUTPUT=build/ffos-settings > "$TMP/build-b.log" 2>&1; then
  tail -20 "$TMP/build-b.log" >&2 || true
  fail "裁剪构建失败"
fi
[ "$(dist_apps)" = "settings" ] || fail "前端选择标记应为 settings，实际 $(dist_apps)"
ROOT_B="$TMP/root-b"
write_config "$TMP/config-b.toml" "$ROOT_B"
start_ffos "$ROOT/build/ffos-settings" "$TMP/config-b.toml" b
init_admin "$ROOT_B"
[ ! -e "$ROOT_B/files" ] || fail "files 未启用时不应创建固定根目录"
req GET /api/v1/files/roots ""
expect 404 "files 未启用时文件接口应不存在"
req GET /api/v1/users ""
expect 200 "settings 启用时用户管理可用"
req GET /api/v1/settings ""
expect 200 "settings 启用时设置接口可用"
stop_ffos
log "裁剪产物 B 的路由与启动副作用 OK"

# 6) 编译期注入非法选择的二进制：拒绝启动，且不产生任何副作用。
log "6) 编译期非法选择 compileSelection=bogus"
(cd "$ROOT" && CGO_ENABLED=0 go build -trimpath \
  -ldflags "-X ffos/internal/internalapps.compileSelection=bogus" -o build/ffos-bogus ./cmd/ffos) \
  || fail "构建非法选择的二进制失败"
ROOT_C="$TMP/root-c"
write_config "$TMP/config-c.toml" "$ROOT_C"
set +e
timeout 10 "$ROOT/build/ffos-bogus" serve --config "$TMP/config-c.toml" > "$TMP/bogus-serve.log" 2>&1
RC=$?
set -e
[ "$RC" -eq 1 ] || fail "非法选择的二进制应以退出码 1 拒绝启动，实际退出码 $RC"
grep -q 'unknown app "bogus"' "$TMP/bogus-serve.log" || fail "启动日志应点名未知应用：$(cat "$TMP/bogus-serve.log")"
grep -q -F "valid: $ALL_APPS_TEXT" "$TMP/bogus-serve.log" || fail "启动日志应列出全部合法 ID"
[ ! -e "$ROOT_C/data" ] || fail "非法选择被拒绝时不应创建数据目录"
log "编译期非法选择被拒绝 OK"

# 7) 前后端选择不一致的二进制：全量前端 + 只编译 files 的后端，应拒绝启动。
log "7) 前后端选择不一致"
if ! make -C "$ROOT" web-build > "$TMP/web-build.log" 2>&1; then
  tail -20 "$TMP/web-build.log" >&2 || true
  fail "恢复全量前端失败"
fi
[ "$(dist_apps)" = "$ALL_APPS" ] || fail "全量前端的选择标记应为全部应用，实际 $(dist_apps)"
(cd "$ROOT" && CGO_ENABLED=0 go build -trimpath \
  -ldflags "-X ffos/internal/internalapps.compileSelection=files" -o build/ffos-mismatch ./cmd/ffos) \
  || fail "构建前后端不一致的二进制失败"
ROOT_D="$TMP/root-d"
write_config "$TMP/config-d.toml" "$ROOT_D"
set +e
timeout 10 "$ROOT/build/ffos-mismatch" serve --config "$TMP/config-d.toml" > "$TMP/mismatch-serve.log" 2>&1
RC=$?
set -e
[ "$RC" -eq 1 ] || fail "前后端不一致的二进制应以退出码 1 拒绝启动，实际退出码 $RC"
grep -q -F 'make build' "$TMP/mismatch-serve.log" || fail "启动日志应提示重新构建：$(cat "$TMP/mismatch-serve.log")"
[ ! -e "$ROOT_D/data" ] || fail "不一致被拒绝时不应创建数据目录"
log "前后端不一致被拒绝 OK"

# 8) 收尾：入库的 web/dist 必须回到全量产物。
log "8) 收尾检查"
[ "$(dist_apps)" = "$ALL_APPS" ] || fail "脚本结束时 web/dist 应为全量产物，实际 $(dist_apps)"
asset_has 'device-view' && asset_has 'metrics-view' && asset_has 'apps-view' && asset_has 'resource-monitor-view' || \
  fail "全量产物应包含全部内置应用的视图"
log "全部内部应用裁剪检查通过"
echo "FFOS_BUILD_SELECTION_OK"
