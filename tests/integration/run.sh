#!/usr/bin/env bash
# ffos 端到端集成冒烟脚本。
# 在 Ubuntu 22.04/24.04 上运行：构建或使用 build/ffos，启动临时服务实例，
# 覆盖初始化、用户/文件、设备/监控、示例应用安装与统一网关；
# 具备 root + systemd 时额外覆盖服务应用生命周期、systemd 单元与 loop 挂载，否则输出 SKIP。
# 任何失败以非 0 退出；全部通过时输出 FFOS_SMOKE_OK。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# 忽略开发者本地的 .config（make menuconfig 保存的裁剪选择）：本脚本始终按默认全量构建。
export KCONFIG_CONFIG="$ROOT/build/ignore-local-config"
BIN="${FFOS_BIN:-$ROOT/build/ffos}"
ADDR="${FFOS_TEST_ADDR:-127.0.0.1:18080}"
BASE="http://$ADDR"
TMP="$(mktemp -d)"
COOKIE="$TMP/cookies.txt"
CSRF=""
HTTP_CODE=""
PID=""
LOOPDEV=""
MNTDIR=""

log() { printf '[integration] %s\n' "$*"; }
skip() { printf '[integration] SKIP: %s\n' "$*"; }
fail() { printf '[integration] FAIL: %s\n' "$*" >&2; exit 1; }

cleanup() {
  if [ -n "$LOOPDEV" ]; then
    if [ -n "$MNTDIR" ]; then umount "$MNTDIR" 2>/dev/null || true; rmdir "$MNTDIR" 2>/dev/null || true; fi
    losetup -d "$LOOPDEV" 2>/dev/null || true
  fi
  if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  if [ -n "${PID2:-}" ] && kill -0 "$PID2" 2>/dev/null; then
    kill "$PID2" 2>/dev/null || true
    wait "$PID2" 2>/dev/null || true
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

json_path() {
  # 从 stdin 读取 JSON，按点分路径取值并打印（不存在打印空串）。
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

req() {
  # req <METHOD> <PATH> <JSON_BODY|""> [额外 curl 参数...]；结果写入 $TMP/body，状态码写入 HTTP_CODE。
  local method="$1" path="$2" body="${3-}"
  shift 3 || true
  local args=(-sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X "$method" "$BASE$path")
  if [ -n "$body" ]; then
    args+=(-H 'Content-Type: application/json' --data "$body")
  fi
  if [ "$method" != "GET" ] && [ -n "$CSRF" ]; then
    args+=(-H "X-CSRF-Token: $CSRF" -H "Origin: $BASE")
  fi
  HTTP_CODE="$(curl "${args[@]}" "$@")"
}

expect() {
  local want="$1" what="$2"
  if [ "$HTTP_CODE" != "$want" ]; then
    fail "$what: HTTP $HTTP_CODE (want $want) body=$(cat "$TMP/body" 2>/dev/null || true)"
  fi
}

# 判断是否具备 root + systemd 运行环境（决定是否执行服务应用/单元/挂载相关检查）。
FULL=0
if [ "$(id -u)" -eq 0 ] && [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
  FULL=1
fi

# 准备二进制与配置。
if [ ! -x "$BIN" ]; then
  log "未找到 $BIN，执行 make build"
  make -C "$ROOT" build
fi
APP_CLI="${FFOS_APP_BIN:-$ROOT/build/ffos-app}"
if [ ! -x "$APP_CLI" ]; then
  log "未找到 $APP_CLI，执行 make ffos-app"
  make -C "$ROOT" ffos-app
fi
# 每次集成测试生成临时平台密钥对，私钥只放临时目录，绝不写入仓库。
mkdir -p "$TMP/keys"
"$APP_CLI" keygen --private "$TMP/keys/platform.key" --public "$TMP/keys/platform.pub" > "$TMP/keys/keygen.out"
grep -q '^app_public_key = "' "$TMP/keys/keygen.out" || fail "ffos-app keygen 未输出 app_public_key 配置行"
APP_PUBLIC_KEY="$(tr -d '\r\n' < "$TMP/keys/platform.pub")"
[ -n "$APP_PUBLIC_KEY" ] || fail "平台公钥为空"

cat > "$TMP/config.toml" <<CONF
listen_addr = "$ADDR"
data_root = "$TMP/root"
log_level = "info"
app_public_key = "$APP_PUBLIC_KEY"
CONF
mkdir -p "$TMP/root"
# 临时根目录需可被应用专用用户穿越（root + systemd 环境执行安装目录中的服务程序）。
chmod 0755 "$TMP" "$TMP/root"

if [ "$FULL" -eq 0 ]; then
  # 非 root：应用运行目录/单元目录重定向到临时目录，仅测试静态应用；应用文件仍在 data_root/apps 下。
  mkdir -p "$TMP/run" "$TMP/units"
  export FFOS_RUN_DIR="$TMP/run"
  export FFOS_UNIT_DIR="$TMP/units"
  skip "root + systemd 环境不可用：服务应用安装/启停、systemd 单元与 loop 挂载将被跳过"
fi

log "启动 ffos：$BIN serve --config $TMP/config.toml"
"$BIN" serve --config "$TMP/config.toml" > "$TMP/server.log" 2>&1 &
PID=$!

READY=0
for _ in $(seq 1 100); do
  code="$(curl -sS -o "$TMP/status" -w '%{http_code}' "$BASE/api/v1/setup/status" 2>/dev/null || true)"
  if [ "$code" = "200" ]; then READY=1; break; fi
  if ! kill -0 "$PID" 2>/dev/null; then
    cat "$TMP/server.log" >&2 || true
    fail "ffos 进程提前退出"
  fi
  sleep 0.1
done
[ "$READY" -eq 1 ] || { cat "$TMP/server.log" >&2 || true; fail "ffos 未在预期时间内就绪"; }

# 1) 初始化状态与创建管理员。
req GET /api/v1/setup/status ""
expect 200 "setup status"
[ "$(json_path needsSetup < "$TMP/body")" = "True" ] || fail "初始 needsSetup 应为 true"

[ -f "$TMP/root/data/setup-token" ] || fail "缺少 setup-token 文件"
TOKEN="$(cat "$TMP/root/data/setup-token")"
SETUP_BODY="$(python3 -c 'import json,sys; print(json.dumps({"token":sys.argv[1],"username":"admin","password":"password123"}))' "$TOKEN")"
req POST /api/v1/setup "$SETUP_BODY"
expect 200 "setup admin"
CSRF="$(json_path csrfToken < "$TMP/body")"
[ -n "$CSRF" ] || fail "setup 响应缺少 csrfToken"
[ -f "$TMP/root/data/setup-token" ] && fail "初始化完成后 setup-token 应被删除"

req GET /api/v1/setup/status ""
expect 200 "setup status after setup"
[ "$(json_path needsSetup < "$TMP/body")" = "False" ] || fail "初始化后 needsSetup 应为 false"
log "初始化与管理员会话 OK"

# 2) 创建普通用户；验证文件管理固定根为 <data_root>/files，不接受任意路径根配置；
#    验证上传/列表/下载（含 Range）/删除。
req POST /api/v1/users '{"username":"alice","password":"password123","role":"user"}'
expect 201 "create user alice"
ALICE_ID="$(json_path user.id < "$TMP/body")"
[ -n "$ALICE_ID" ] || fail "创建用户响应缺少 id"

# 任意路径文件根新增接口已移除（405）；固定根由启动流程自动创建。
req POST /api/v1/file-roots "{\"name\":\"bad\",\"path\":\"$TMP\"}"
expect 405 "arbitrary file root creation disabled"
req GET /api/v1/files/roots ""
expect 200 "get fixed file root"
RID="$(json_path roots.0.id < "$TMP/body")"
ROOT_PATH="$(json_path roots.0.path < "$TMP/body")"
[ -n "$RID" ] || fail "固定文件根响应缺少 id"
[ "$ROOT_PATH" = "$TMP/root/files" ] || fail "固定文件根路径应为 $TMP/root/files，实际 $ROOT_PATH"
[ -d "$ROOT_PATH" ] || fail "固定文件空间目录未自动创建"

req PUT "/api/v1/users/$ALICE_ID/file-roots" "{\"roots\":[{\"rootId\":$RID,\"access\":\"rw\"}]}"
expect 204 "grant fixed file root to alice"

printf 'hello ffos range test\n' > "$TMP/upload.txt"
HTTP_CODE="$(curl -sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X POST \
  -H "X-CSRF-Token: $CSRF" -H "Origin: $BASE" \
  -F "file=@$TMP/upload.txt;filename=hello.txt" \
  "$BASE/api/v1/files/upload?rootId=$RID&path=")"
expect 204 "upload file"

req GET "/api/v1/files/list?rootId=$RID&path=" ""
expect 200 "list files"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert any(i["name"]=="hello.txt" for i in d["items"]), d' "$TMP/body" || fail "列表缺少 hello.txt"
[ -f "$ROOT_PATH/hello.txt" ] || fail "上传文件应落在固定文件空间 $ROOT_PATH"

HTTP_CODE="$(curl -sS -b "$COOKIE" -o "$TMP/downloaded" -w '%{http_code}' "$BASE/api/v1/files/download?rootId=$RID&path=hello.txt")"
expect 200 "download file"
cmp -s "$TMP/upload.txt" "$TMP/downloaded" || fail "下载内容与上传不一致"

HTTP_CODE="$(curl -sS -b "$COOKIE" -D "$TMP/headers" -o "$TMP/range" -w '%{http_code}' -H 'Range: bytes=0-4' "$BASE/api/v1/files/download?rootId=$RID&path=hello.txt")"
expect 206 "download range"
[ "$(cat "$TMP/range")" = "hello" ] || fail "Range 下载内容错误：$(cat "$TMP/range")"
grep -qi '^content-range: bytes 0-4/' "$TMP/headers" || fail "缺少 Content-Range 响应头"

req GET "/api/v1/files/list?rootId=$RID&path=..%2F..%2Fetc" ""
expect 400 "path escape rejected"

req POST /api/v1/files/delete "{\"rootId\":$RID,\"path\":\"hello.txt\",\"recursive\":false}"
expect 204 "delete file"
[ -e "$ROOT_PATH/hello.txt" ] && fail "删除后文件仍存在"
log "文件上传/列表/下载（含 Range）/越界拒绝/删除 OK"

# 3) 设备与监控只读接口。
req GET /api/v1/device/info ""
expect 200 "device info"
[ -n "$(json_path hostname < "$TMP/body")" ] || fail "device info 缺少 hostname"
req GET /api/v1/device/storage ""
expect 200 "device storage"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert isinstance(d.get("devices"), list)' "$TMP/body" || fail "device storage 缺少 devices 列表"
req GET /api/v1/device/sensors ""
expect 200 "device sensors"
req GET /api/v1/resmon/summary ""
expect 200 "resmon summary"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d.get("mem",{}).get("total",0) > 0 and "cpuTimes" in d, d' "$TMP/body" || fail "resmon summary 字段不完整"
req GET "/api/v1/resmon/history?metric=cpu.usage" ""
expect 200 "resmon history"
log "设备信息与资源管理器快照/历史 OK"

# 4) 静态示例应用：无授权 key 拒绝；用临时平台私钥签发 app-key.json 后打包安装、网关访问、卸载。
scripts/pack-app.sh "$ROOT/examples/apps/static-hello" "$TMP/static-no-key.opkg" >/dev/null
HTTP_CODE="$(curl -sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X POST \
  -H "X-CSRF-Token: $CSRF" -H "Origin: $BASE" \
  -F "package=@$TMP/static-no-key.opkg" "$BASE/api/v1/apps/install")"
expect 403 "install static without app key"
[ "$(json_path error.code < "$TMP/body")" = "APP_KEY_INVALID" ] || fail "缺少 app-key.json 应返回 APP_KEY_INVALID"
[ -d "$TMP/root/apps/com.example.static-hello" ] && fail "未授权应用不应创建安装目录"

SIGNED_STATIC="$TMP/signed-static-src"
cp -R "$ROOT/examples/apps/static-hello" "$SIGNED_STATIC"
# --out 传目录：输出到 <目录>/<appId>/app-key.json，目录不存在时自动创建。
ISSUED_ROOT="$TMP/issued-keys/nested"
"$APP_CLI" sign --key "$TMP/keys/platform.key" --id "com.example.static-hello" --name "静态示例" --out "$ISSUED_ROOT" >/dev/null
[ -f "$ISSUED_ROOT/com.example.static-hello/app-key.json" ] || fail "--out 传目录时应生成 <目录>/<appId>/app-key.json"
cp "$ISSUED_ROOT/com.example.static-hello/app-key.json" "$SIGNED_STATIC/app-key.json"
"$APP_CLI" validate "$SIGNED_STATIC" >/dev/null
scripts/pack-app.sh "$SIGNED_STATIC" "$TMP/static-hello.opkg" >/dev/null
HTTP_CODE="$(curl -sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X POST \
  -H "X-CSRF-Token: $CSRF" -H "Origin: $BASE" \
  -F "package=@$TMP/static-hello.opkg" "$BASE/api/v1/apps/install")"
expect 201 "install static-hello"
[ "$(json_path app.id < "$TMP/body")" = "com.example.static-hello" ] || fail "静态应用 id 不符"
[ -d "$TMP/root/apps/com.example.static-hello" ] || fail "应用应安装到 <data_root>/apps/<id>"
[ -f "$TMP/root/apps/com.example.static-hello/app-key.json" ] || fail "安装目录应保留 app-key.json"
[ -f "$TMP/root/data/ffos.db" ] || fail "SQLite 应位于 <data_root>/data/ffos.db"

HTTP_CODE="$(curl -sS -b "$COOKIE" -o "$TMP/page" -w '%{http_code}' "$BASE/apps/com.example.static-hello/")"
expect 200 "static app gateway"
grep -q '静态示例应用' "$TMP/page" || fail "静态应用页面内容不符"
HTTP_CODE="$(curl -sS -o "$TMP/body" -w '%{http_code}' "$BASE/apps/com.example.static-hello/")"
expect 401 "static app gateway requires login"

req GET /api/v1/apps ""
expect 200 "list apps"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); a=[x for x in d["apps"] if x["id"]=="com.example.static-hello"]; assert a and a[0]["status"]=="static", d' "$TMP/body" || fail "应用列表缺少静态应用或状态错误"

req POST /api/v1/apps/com.example.static-hello/start ""
expect 409 "static app start returns APP_NO_SERVICE"

req DELETE "/api/v1/apps/com.example.static-hello?deleteData=false" ""
expect 204 "uninstall static-hello"
log "静态示例应用安装/网关/卸载 OK"

# 5) 服务示例应用：构建并打包；完整环境安装并验证生命周期与网关身份头。
SVC_SRC="$TMP/service-demo-src"
cp -R "$ROOT/examples/apps/service-demo" "$SVC_SRC"
mkdir -p "$SVC_SRC/bin"
if [ -n "${FFOS_SERVICE_SERVER_BIN:-}" ] && [ -x "${FFOS_SERVICE_SERVER_BIN:-}" ]; then
  cp "$FFOS_SERVICE_SERVER_BIN" "$SVC_SRC/bin/server"
elif [ -x "$ROOT/examples/apps/service-demo/bin/server" ]; then
  cp "$ROOT/examples/apps/service-demo/bin/server" "$SVC_SRC/bin/server"
elif command -v go >/dev/null 2>&1; then
  # 在临时目录编译示例服务，避免在源码树中留下构建产物。
  (cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$SVC_SRC/bin/server" ./examples/apps/service-demo/server)
else
  make -C "$ROOT" examples >/dev/null
  cp "$ROOT/examples/apps/service-demo/bin/server" "$SVC_SRC/bin/server"
fi
"$APP_CLI" sign --key "$TMP/keys/platform.key" --manifest "$SVC_SRC/manifest.json" --out "$SVC_SRC/app-key.json" >/dev/null
"$APP_CLI" validate "$SVC_SRC" >/dev/null
scripts/pack-app.sh "$SVC_SRC" "$TMP/service-demo.opkg" >/dev/null

if [ "$FULL" -eq 1 ]; then
  HTTP_CODE="$(curl -sS -b "$COOKIE" -c "$COOKIE" -o "$TMP/body" -w '%{http_code}' -X POST \
    -H "X-CSRF-Token: $CSRF" -H "Origin: $BASE" \
    -F "package=@$TMP/service-demo.opkg" "$BASE/api/v1/apps/install")"
  expect 201 "install service-demo"
  [ "$(json_path app.id < "$TMP/body")" = "com.example.service-demo" ] || fail "服务应用 id 不符"
  [ -f "$TMP/root/apps/com.example.service-demo/app-key.json" ] || fail "服务应用安装目录应保留 app-key.json"

  # 等待 systemd 拉起应用并监听 Unix socket，再经网关访问页面与 API。
  SVC_OK=0
  for _ in $(seq 1 80); do
    code="$(curl -sS -b "$COOKIE" -o "$TMP/page" -w '%{http_code}' "$BASE/apps/com.example.service-demo/" 2>/dev/null || true)"
    if [ "$code" = "200" ] && grep -q '服务端识别用户：admin' "$TMP/page"; then SVC_OK=1; break; fi
    sleep 0.25
  done
  [ "$SVC_OK" -eq 1 ] || { cat "$TMP/server.log" >&2 || true; fail "服务应用网关页面未就绪或未注入 admin 用户"; }

  HTTP_CODE="$(curl -sS -b "$COOKIE" -o "$TMP/body" -w '%{http_code}' -H 'X-Ffos-User: evil' "$BASE/apps/com.example.service-demo/api/hello")"
  expect 200 "service app api/hello"
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d.get("app")=="service-demo" and d.get("user")=="admin", d' "$TMP/body" || fail "网关身份头错误或伪造头未被清洗"

  [ -f /etc/systemd/system/ffos-app-com.example.service-demo.service ] || fail "缺少应用 systemd 单元"

  req GET /api/v1/apps ""
  expect 200 "list apps after service install"
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); a=[x for x in d["apps"] if x["id"]=="com.example.service-demo"]; assert a and a[0]["status"]=="running", d' "$TMP/body" || fail "服务应用状态应为 running"

  req POST /api/v1/apps/com.example.service-demo/stop ""
  expect 204 "stop service-demo"
  sleep 0.5
  req GET /api/v1/apps ""
  expect 200 "list apps after stop"
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); a=[x for x in d["apps"] if x["id"]=="com.example.service-demo"]; assert a and a[0]["status"]=="stopped", d' "$TMP/body" || fail "停止后状态应为 stopped"

  req POST /api/v1/apps/com.example.service-demo/start ""
  expect 204 "start service-demo"
  req POST /api/v1/apps/com.example.service-demo/restart ""
  expect 204 "restart service-demo"
  req GET /api/v1/apps/com.example.service-demo/logs?lines=20 ""
  expect 200 "service-demo logs"

  req DELETE "/api/v1/apps/com.example.service-demo?deleteData=false" ""
  expect 204 "uninstall service-demo"
  [ -f /etc/systemd/system/ffos-app-com.example.service-demo.service ] && fail "卸载后 systemd 单元仍存在"
  [ -d "$TMP/root/apps/com.example.service-demo" ] && fail "卸载后安装目录仍存在"
  log "服务示例应用安装/网关/身份头清洗/启停重启/日志/卸载 OK"
else
  skip "跳过服务应用安装与生命周期（非 root 或 systemd 不可用）；已验证打包：$TMP/service-demo.opkg"
fi

# 5.1) 授权列表：直接 id/name 签发与 manifest 签发都应追加记录到私钥同目录 app-key-list.json。
python3 - "$TMP/keys/app-key-list.json" <<'PY'
import json, sys
with open(sys.argv[1], 'r', encoding='utf-8') as f:
    data = json.load(f)
assert data['schemaVersion'] == 1, data
apps = {a['appId']: a for a in data['apps']}
assert set(apps) == {'com.example.static-hello', 'com.example.service-demo'}, apps
assert apps['com.example.static-hello']['appName'] == '静态示例', apps
assert apps['com.example.service-demo']['appName'] == '服务示例', apps
PY
log "授权列表（直签 + manifest 签发）记录 OK"

# 6) root + systemd：ffos.service 单元语法与 loop 挂载/卸载。
if [ "$FULL" -eq 1 ]; then
  if command -v systemd-analyze >/dev/null 2>&1 && [ -x /usr/bin/ffos ]; then
    cp "$ROOT/deploy/ffos.service.example" "$TMP/ffos.service"
    systemd-analyze verify "$TMP/ffos.service" || fail "ffos.service 单元语法校验失败"
    log "ffos.service 单元语法 OK"
  else
    skip "跳过 ffos.service 语法校验（需要 systemd-analyze 且 /usr/bin/ffos 存在）"
  fi

  if command -v losetup >/dev/null 2>&1 && command -v mkfs.ext4 >/dev/null 2>&1 && [ -e /dev/loop-control ] && [ -d /mnt ]; then
    truncate -s 16M "$TMP/loop.img"
    mkfs.ext4 -q -F "$TMP/loop.img"
    LOOPDEV="$(losetup -f --show "$TMP/loop.img")"
    MNTDIR="/mnt/ffos-smoke-$$"
    mkdir -p "$MNTDIR"
    req POST /api/v1/device/storage/mount "{\"device\":\"$LOOPDEV\",\"mountpoint\":\"$MNTDIR\"}"
    expect 204 "mount loop device"
    req GET /api/v1/device/storage ""
    expect 200 "storage after mount"
    python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert any(x.get("mountpoint")==sys.argv[2] for x in d["devices"]), d' "$TMP/body" "$MNTDIR" || fail "挂载后设备列表未出现挂载点"
    req POST /api/v1/device/storage/unmount "{\"mountpoint\":\"$MNTDIR\"}"
    expect 204 "unmount loop device"
    rmdir "$MNTDIR"
    MNTDIR=""
    losetup -d "$LOOPDEV"
    LOOPDEV=""
    log "loop 设备挂载/卸载 OK"
  else
    skip "跳过 loop 挂载（缺少 losetup/mkfs.ext4 或 /dev/loop-control）"
  fi
fi

# 7) 未配置 app_public_key 的 ffos 实例可启动，但安装带有效 key 的包必须返回 403 APP_KEY_UNCONFIGURED。
NOKEY_ADDR="${FFOS_TEST_NOKEY_ADDR:-127.0.0.1:18081}"
NOKEY_BASE="http://$NOKEY_ADDR"
NOKEY_ROOT="$TMP/nokey-root"
mkdir -p "$NOKEY_ROOT"
cat > "$TMP/nokey-config.toml" <<CONF
listen_addr = "$NOKEY_ADDR"
data_root = "$NOKEY_ROOT"
log_level = "info"
CONF
chmod 0755 "$NOKEY_ROOT"
log "启动未配置 app_public_key 的 ffos：$BIN serve --config $TMP/nokey-config.toml"
FFOS_RUN_DIR="$TMP/nokey-run" FFOS_UNIT_DIR="$TMP/nokey-units" \
  "$BIN" serve --config "$TMP/nokey-config.toml" > "$TMP/nokey-server.log" 2>&1 &
PID2=$!
NOKEY_READY=0
for _ in $(seq 1 100); do
  code="$(curl -sS -o "$TMP/nokey-status" -w '%{http_code}' "$NOKEY_BASE/api/v1/setup/status" 2>/dev/null || true)"
  if [ "$code" = "200" ]; then NOKEY_READY=1; break; fi
  if ! kill -0 "$PID2" 2>/dev/null; then
    cat "$TMP/nokey-server.log" >&2 || true
    fail "未配置公钥的 ffos 进程提前退出"
  fi
  sleep 0.1
done
[ "$NOKEY_READY" -eq 1 ] || { cat "$TMP/nokey-server.log" >&2 || true; fail "未配置公钥的 ffos 未就绪"; }
TOKEN2="$(cat "$NOKEY_ROOT/data/setup-token")"
SETUP2="$(python3 -c 'import json,sys; print(json.dumps({"token":sys.argv[1],"username":"admin","password":"password123"}))' "$TOKEN2")"
NOKEY_CODE="$(curl -sS -c "$TMP/nokey-cookies" -o "$TMP/nokey-body" -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data "$SETUP2" "$NOKEY_BASE/api/v1/setup")"
[ "$NOKEY_CODE" = "200" ] || fail "未配置公钥实例初始化失败：HTTP $NOKEY_CODE $(cat "$TMP/nokey-body" 2>/dev/null || true)"
CSRF2="$(json_path csrfToken < "$TMP/nokey-body")"
NOKEY_CODE="$(curl -sS -b "$TMP/nokey-cookies" -c "$TMP/nokey-cookies" -o "$TMP/nokey-body" -w '%{http_code}' -X POST \
  -H "X-CSRF-Token: $CSRF2" -H "Origin: $NOKEY_BASE" \
  -F "package=@$TMP/static-hello.opkg" "$NOKEY_BASE/api/v1/apps/install")"
[ "$NOKEY_CODE" = "403" ] || fail "未配置公钥安装应返回 403：HTTP $NOKEY_CODE $(cat "$TMP/nokey-body" 2>/dev/null || true)"
[ "$(json_path error.code < "$TMP/nokey-body")" = "APP_KEY_UNCONFIGURED" ] || fail "未配置公钥应返回 APP_KEY_UNCONFIGURED"
[ -d "$NOKEY_ROOT/apps/com.example.static-hello" ] && fail "未配置公钥拒绝后不应创建安装目录"
kill "$PID2" 2>/dev/null || true
wait "$PID2" 2>/dev/null || true
PID2=""
log "未配置 app_public_key 时 403 APP_KEY_UNCONFIGURED OK"

log "全部集成检查通过"
echo "FFOS_SMOKE_OK"
